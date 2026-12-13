import type { BarColumns, BarInput, ChartApi, TF } from "../../lib/index";
import type { Chaos } from "../chaos";
import type { BarTuple, ServerMessage, SymbolInfo } from "./protocol";
import { Socket, type SocketStatus } from "./socket";
import { fetchTileBefore } from "./tiles";

// The demo's data source: our Go server, which holds the Twelve Data key,
// builds the candles and serves history. It talks to the chart only through
// the library's public API, like any other host would.
//
//   attach (symbol, timeframe)  -> snapshot    -> chart.setHistory
//   every update of a bar       -> bar message -> chart.pushBar
//   the view nears the old end  -> history tile-> chart.mergeHistory
//   the socket drops            -> chart.setConnection("reconnecting")
//   it returns                  -> new snapshot-> chart.mergeHistory (backfill)

export interface FeedStats {
  status: SocketStatus;
  serverVersion: string;
  msgs: number;
  bars: number;
  rttMs: number | null;
  /** The last close seen for the attached symbol. */
  lastPrice: number;
}

const toBar = (b: BarTuple): BarInput => ({
  time: b[0],
  open: b[1],
  high: b[2],
  low: b[3],
  close: b[4],
  volume: b[5],
});

export class Feed {
  private socket: Socket;
  private attached: { symbol: string; tf: TF; id: number } | null = null;
  private nextID = 1;
  /** Keys (symbol|tf) that have a snapshot in the chart already. */
  private loaded = new Set<string>();
  /**
   * The feed was lost since the last snapshot, so the next one is a backfill:
   * "socket" for a real disconnect, "simulated" for the Outage button.
   */
  private lost: "socket" | "simulated" | null = null;
  private exhausted = new Set<string>();
  private loadingOlder = false;
  /** Before the first connection there is nothing to be stale about. */
  private everOpen = false;
  private listeners = new Set<() => void>();
  symbols: SymbolInfo[] = [];
  stats: FeedStats = {
    status: "connecting",
    serverVersion: "",
    msgs: 0,
    bars: 0,
    rttMs: null,
    lastPrice: NaN,
  };

  constructor(
    url: string,
    private readonly chart: ChartApi,
    private readonly chaos: Chaos,
  ) {
    this.socket = new Socket({
      url,
      onStatus: (s) => {
        if (s !== "open" && this.stats.status === "open") this.lost = "socket";
        this.stats.status = s;
        if (s === "open") this.everOpen = true;
        if (this.everOpen)
          chart.setConnection(s === "open" ? "live" : "reconnecting");
        this.notify();
      },
      onReady: () => this.sendAttach(),
      onMessage: (m) => this.onMessage(m),
    });
    chaos.onOutage = (down) => {
      // A simulated outage: bars are dropped, then the snapshot is asked again.
      if (down) {
        this.lost ??= "simulated";
        chart.setConnection("reconnecting");
      } else {
        chart.setConnection(this.stats.status === "open" ? "live" : "reconnecting");
        this.sendAttach();
      }
    };
    chaos.deliver = (bar, tf) => chart.pushBar(bar, { timeframe: tf });
  }

  start(): void {
    this.socket.connect();
  }

  stop(): void {
    this.socket.close();
    this.chaos.stop();
    this.listeners.clear();
  }

  onChange(f: () => void): () => void {
    this.listeners.add(f);
    return () => this.listeners.delete(f);
  }

  async loadSymbols(): Promise<SymbolInfo[]> {
    const res = await fetch("/api/symbols");
    if (!res.ok) throw new Error(`symbols: HTTP ${res.status}`);
    const body = (await res.json()) as { symbols: SymbolInfo[] };
    this.symbols = body.symbols;
    this.notify();
    return this.symbols;
  }

  /** Streams (symbol, tf) into the chart; the previous stream stops. */
  attach(symbol: string, tf: TF): void {
    const prev = this.attached;
    if (prev && prev.symbol === symbol && prev.tf === tf) return;
    if (prev) this.socket.send({ op: "detach", s: prev.symbol, tf: prev.tf });
    if (prev && prev.symbol !== symbol) {
      this.loaded.clear();
      this.exhausted.clear();
      this.stats.lastPrice = NaN;
    }
    this.attached = { symbol, tf, id: this.nextID++ };
    this.sendAttach();
  }

  /** Loads the history tile before `before` into the chart. */
  async loadOlder(tf: TF, before: number): Promise<void> {
    const a = this.attached;
    if (!a || a.tf !== tf || this.loadingOlder) return;
    const key = `${a.symbol}|${tf}`;
    if (this.exhausted.has(key)) return;
    // Until the server's snapshot is in, the chart shows bars it derived from
    // a finer timeframe, and their first bar is recent: a page older than it
    // would overlap the snapshot and could overwrite fresh bars with cached
    // ones. The chart asks again once the snapshot has moved its first bar.
    if (!this.loaded.has(key)) return;
    this.loadingOlder = true;
    try {
      const tile = await fetchTileBefore(a.symbol, tf, before);
      if (this.attached !== a) return;
      // Only bars older than what the chart holds: the tile may overlap it.
      let k = 0;
      while (k < tile.n && tile.t[k]! < before) k++;
      if (k === 0) {
        this.exhausted.add(key);
        return;
      }
      const cols: BarColumns = {
        t: tile.t.subarray(0, k),
        o: tile.o.subarray(0, k),
        h: tile.h.subarray(0, k),
        l: tile.l.subarray(0, k),
        c: tile.c.subarray(0, k),
        v: tile.v.subarray(0, k),
      };
      this.chart.mergeHistory(cols, { timeframe: tf });
    } catch {
      // The chart asks for the same page again after a few seconds
      // (needHistory retries a position); nothing to show meanwhile.
    } finally {
      this.loadingOlder = false;
    }
  }

  private sendAttach(): void {
    const a = this.attached;
    if (!a) return;
    this.socket.send({ op: "attach", id: a.id, s: a.symbol, tf: a.tf, n: 1000 });
  }

  private onMessage(m: ServerMessage): void {
    this.stats.msgs++;
    const a = this.attached;
    switch (m.t) {
      case "hello":
        this.stats.serverVersion = m.version;
        this.notify();
        return;
      case "snap": {
        if (!a || m.id !== a.id || m.s !== a.symbol || m.tf !== a.tf) return;
        const key = `${a.symbol}|${a.tf}`;
        const cols: BarColumns = {
          t: m.bars.t,
          o: m.bars.o,
          h: m.bars.h,
          l: m.bars.l,
          c: m.bars.c,
          v: m.bars.v.map((x) => x ?? NaN),
        };
        // A synthetic series is generated anew when the server restarts, so
        // after a real disconnect its history is not the one shown before:
        // replace it. Market data is the same data: merge it.
        const synthetic =
          this.symbols.find((x) => x.symbol === a.symbol)?.kind === "synthetic";
        const backfill =
          this.lost !== null &&
          this.loaded.has(key) &&
          !(synthetic && this.lost === "socket");
        if (backfill) {
          // After an outage: merge, so the chart can mark what it had missed.
          // The forming bar is merged too: its updates during the outage
          // were lost, so it is partly filled in from history as well.
          this.chart.mergeHistory(cols, { timeframe: a.tf });
          if (m.f) this.chart.mergeHistory([toBar(m.f)], { timeframe: a.tf });
        } else {
          this.chart.setHistory(cols, { timeframe: a.tf, keepOlder: true });
          if (m.f) this.chart.pushBar(toBar(m.f), { timeframe: a.tf });
        }
        this.lost = null;
        this.loaded.add(key);
        const n = m.bars.c.length;
        this.stats.lastPrice = m.f ? m.f[4] : n > 0 ? m.bars.c[n - 1]! : NaN;
        return;
      }
      case "bar": {
        if (!a || m.s !== a.symbol || m.tf !== a.tf) return;
        this.stats.bars++;
        if (m.bf) {
          // The server filled an upstream outage from REST: merge it as
          // history, so the chart marks what it had missed.
          if (!this.chaos.down)
            this.chart.mergeHistory([toBar(m.b)], { timeframe: a.tf });
          return;
        }
        // During a simulated outage the page must not show prices either.
        if (!this.chaos.down) this.stats.lastPrice = m.b[4];
        this.chaos.push(toBar(m.b), a.tf);
        return;
      }
      case "pong":
        this.stats.rttMs = this.socket.clock?.rttMs ?? null;
        return;
      case "error":
        console.warn("server:", m.error, "for request", m.id);
        return;
    }
  }

  private notify(): void {
    for (const f of this.listeners) f();
  }
}
