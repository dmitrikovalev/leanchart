import type { ClientMessage, ServerMessage } from "./protocol";

// DOM-free on purpose: this file moves into the Worker with the engine (plan
// D8, §4.5).

export type SocketStatus = "connecting" | "open" | "reconnecting";

export interface SocketOptions {
  url: string;
  onMessage(msg: ServerMessage): void;
  onStatus(status: SocketStatus): void;
  /** Called on every (re)connect once the server has greeted: attach here. */
  onReady?(): void;
}

const BACKOFF_FIRST_MS = 250;
const BACKOFF_MAX_MS = 5000;
/** The server answers every ping, so a connection quiet for longer is dead. */
export const PING_EVERY_MS = 5000;
export const SILENCE_LIMIT_MS = 12000;

/**
 * Delay before reconnect attempt number `attempt` (0-based): exponential,
 * capped, with jitter in the upper half so that clients dropped by the same
 * deploy do not return in one burst.
 */
export function backoffMs(
  attempt: number,
  random: () => number = Math.random,
): number {
  const ceiling = Math.min(BACKOFF_MAX_MS, BACKOFF_FIRST_MS * 2 ** attempt);
  return ceiling / 2 + (random() * ceiling) / 2;
}

/** Clock offset and round trip from ping/pong (plan D15). */
export interface ClockSample {
  rttMs: number;
  /** server clock − client clock, in ms. */
  offsetMs: number;
}

/**
 * A WebSocket that reconnects by itself. Every deploy restarts the server and
 * drops the connection, so this is the normal path, not an error path.
 *
 * - The backoff resets only after the server has greeted, so a server that
 *   accepts and then closes at once is not hammered.
 * - A ping every 5 s doubles as a watchdog: a half-open connection (sleep,
 *   network change) never fires "close", so 12 s without any message closes
 *   it and reconnects.
 */
export class Socket {
  private ws: WebSocket | null = null;
  private attempt = 0;
  private retry: ReturnType<typeof setTimeout> | undefined;
  private pinger: ReturnType<typeof setInterval> | undefined;
  private lastHeard = 0;
  private stopped = false;
  clock: ClockSample | null = null;

  constructor(private readonly options: SocketOptions) {}

  connect(): void {
    if (this.stopped || this.ws) return;
    const ws = new WebSocket(this.options.url);
    this.ws = ws;
    this.options.onStatus(this.attempt === 0 ? "connecting" : "reconnecting");

    ws.onopen = () => {
      this.lastHeard = performance.now();
      this.pinger = setInterval(() => this.tick(ws), PING_EVERY_MS);
    };
    ws.onmessage = (event) => {
      if (this.ws !== ws || typeof event.data !== "string") return;
      this.lastHeard = performance.now();
      let msgs: ServerMessage[];
      try {
        const parsed = JSON.parse(event.data) as
          ServerMessage | ServerMessage[];
        msgs = Array.isArray(parsed) ? parsed : [parsed];
      } catch {
        return;
      }
      for (const msg of msgs) {
        if (msg.t === "hello") {
          this.attempt = 0;
          this.options.onStatus("open");
          this.ping();
          this.options.onReady?.();
        } else if (msg.t === "pong") {
          const now = Date.now();
          const rttMs = now - msg.c;
          this.clock = { rttMs, offsetMs: msg.srv - (msg.c + rttMs / 2) };
        }
        this.options.onMessage(msg);
      }
    };
    ws.onclose = () => {
      if (this.ws !== ws) return;
      this.drop();
      if (this.stopped) return;
      this.options.onStatus("reconnecting");
      this.retry = setTimeout(() => this.connect(), backoffMs(this.attempt++));
    };
  }

  /** Sends a message if the socket is open. Reports whether it was sent. */
  send(msg: ClientMessage): boolean {
    if (this.ws?.readyState !== WebSocket.OPEN) return false;
    this.ws.send(JSON.stringify(msg));
    return true;
  }

  /** Closes for good: no reconnect, no further callbacks. */
  close(): void {
    this.stopped = true;
    clearTimeout(this.retry);
    const ws = this.ws;
    this.drop();
    ws?.close();
  }

  private tick(ws: WebSocket): void {
    if (this.ws !== ws) return;
    if (performance.now() - this.lastHeard > SILENCE_LIMIT_MS) {
      // Dead but not closed: force the close path (onclose reconnects).
      ws.close();
      ws.onclose?.(new CloseEvent("close"));
      return;
    }
    this.ping();
  }

  private ping(): void {
    this.send({ op: "ping", c: Date.now() });
  }

  private drop(): void {
    clearInterval(this.pinger);
    this.pinger = undefined;
    this.ws = null;
  }
}
