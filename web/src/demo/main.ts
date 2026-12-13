import "../styles/tokens.css";
import "../styles/chrome.css";
import {
  createChart,
  parseTimeframe,
  TIMEFRAMES,
  type Integrity,
  type TF,
} from "../lib/index";
import { installBench } from "./bench";
import { Chaos } from "./chaos";
import { Feed } from "./feed/feed";
import type { SymbolInfo } from "./feed/protocol";

// The demo page: a toolbar, one chart, a footer. Plain DOM, no framework.
// It uses the library only through createChart and the returned object, the
// way any host page would; the feed adapter (./feed) is the application's
// own code for our server.

const $ = <T extends HTMLElement = HTMLElement>(id: string) =>
  document.getElementById(id) as T;

/** Buttons of the timeframe bar; 30m and 1M stay on the keyboard. */
const BAR_TFS: TF[] = ["1m", "5m", "15m", "1h", "4h", "1D", "1W"];
const TF_LABEL: Partial<Record<TF, string>> = { "1D": "D", "1W": "W", "1M": "M" };
const OFFERED = [
  "EMA 20",
  "EMA 50",
  "SMA 200",
  "BB 20 2",
  "VWAP",
  "RSI 14",
  "MACD 12 26 9",
  "ATR 14",
];
const ATTRIBUTION =
  'Data provided by <a href="https://twelvedata.com" target="_blank" rel="noreferrer">Twelve Data</a>';
const CRYPTO = /^(BTC|ETH|SOL|XRP|DOGE|ADA|BNB|LTC|AVAX|DOT)\//;

const query = new URLSearchParams(location.search);
const state = {
  symbol: query.get("s"),
  tf: parseTimeframe(query.get("tf") ?? "") ?? ("1m" as TF),
  auto: query.get("auto") === "1",
  indicators: query.has("ind")
    ? (query.get("ind") ?? "").split(",").filter((l) => OFFERED.includes(l))
    : ["EMA 20", "EMA 50"],
  info: undefined as SymbolInfo | undefined,
  stressFrom: null as string | null,
};

const themeName = (): "dark" | "light" =>
  document.documentElement.dataset.theme === "light" ? "light" : "dark";

const chart = createChart($("chart"), {
  timeframe: "1m",
  // Our server can serve every rung of the ladder.
  timeframes: TIMEFRAMES,
  autoTimeframe: state.auto,
  theme: themeName(),
});
if (state.tf !== "1m") chart.setTimeframe(state.tf);

const chaos = new Chaos();
const scheme = location.protocol === "https:" ? "wss:" : "ws:";
const feed = new Feed(`${scheme}//${location.host}/ws`, chart, chaos);
installBench(chart, feed);

// ------------------------------------------------------------- the chart

chart.on("timeframe", (e) => {
  state.tf = e.timeframe;
  if (state.info) feed.attach(state.info.symbol, e.timeframe);
  renderTimeframes();
  applyIndicators();
  syncUrl();
});
chart.on("needHistory", (e) => void feed.loadOlder(e.timeframe, e.before));
chart.on("integrity", renderIntegrity);

let hintTimer: ReturnType<typeof setTimeout> | undefined;
chart.on("zoomLimit", () => {
  $("hint").hidden = false;
  clearTimeout(hintTimer);
  hintTimer = setTimeout(() => ($("hint").hidden = true), 2000);
});

function selectSymbol(symbol: string | null): void {
  const info =
    feed.symbols.find((s) => s.symbol === symbol) ?? feed.symbols[0];
  if (!info || info === state.info) return;
  state.info = info;
  state.symbol = info.symbol;
  chart.clear();
  chart.setOptions({
    title: info.symbol,
    precision: info.precision,
    volume: info.has_volume,
    watermark:
      info.kind === "synthetic"
        ? "Synthetic data"
        : info.kind === "replay"
          ? "Replay"
          : "",
    // Crypto and our synthetic symbols trade around the clock.
    continuous: info.kind === "synthetic" || CRYPTO.test(info.symbol),
  });
  feed.attach(info.symbol, state.tf);
  applyIndicators();
  $<HTMLSelectElement>("symbol").value = info.symbol;
  $("stress").setAttribute(
    "aria-pressed",
    String(info.symbol === "SYNTH:FIREHOSE"),
  );
  $("attrib").innerHTML = info.attribution
    ? ATTRIBUTION
    : "Synthetic data, not market data";
  $("pane").setAttribute("aria-label", `Chart ${info.symbol}`);
  syncUrl();
}

function applyIndicators(): void {
  // VWAP is intraday only and needs volume.
  const vwapOK =
    !!state.info?.has_volume &&
    TIMEFRAMES.indexOf(state.tf) < TIMEFRAMES.indexOf("1D");
  chart.setIndicators(
    state.indicators.filter((l) => l !== "VWAP" || vwapOK),
  );
  renderMenu(vwapOK);
}

function syncUrl(): void {
  const q = new URLSearchParams(location.search);
  if (state.symbol) q.set("s", state.symbol);
  q.set("tf", state.tf);
  q.set("ind", state.indicators.join(","));
  if (state.auto) q.set("auto", "1");
  else q.delete("auto");
  history.replaceState(null, "", `?${q}`);
}

// --------------------------------------------------------------- toolbar

const tfButtons = new Map<TF, HTMLButtonElement>();
for (const tf of BAR_TFS) {
  const b = document.createElement("button");
  b.className = `seg__item${TIMEFRAMES.indexOf(tf) >= 4 ? " wide-only" : ""}`;
  b.textContent = TF_LABEL[tf] ?? tf;
  b.addEventListener("click", () => switchTo(tf));
  $("tfs").appendChild(b);
  tfButtons.set(tf, b);
}

function renderTimeframes(): void {
  for (const [tf, b] of tfButtons)
    b.setAttribute("aria-pressed", String(!state.auto && tf === state.tf));
  $("auto").setAttribute("aria-pressed", String(state.auto));
  $("auto-tf").textContent = TF_LABEL[state.tf] ?? state.tf;
}

/** A fixed timeframe, chosen by hand: Auto turns off. */
function switchTo(tf: TF): void {
  if (state.auto) setAuto(false);
  if (tf === state.tf) return;
  chart.setTimeframe(tf);
}

function setAuto(on: boolean): void {
  state.auto = on;
  chart.setAutoTimeframe(on);
  renderTimeframes();
  syncUrl();
}

$("auto").addEventListener("click", () => setAuto(!state.auto));

$<HTMLSelectElement>("symbol").addEventListener("change", (e) =>
  selectSymbol((e.target as HTMLSelectElement).value),
);

$("stress").addEventListener("click", () => {
  if (state.info?.symbol === "SYNTH:FIREHOSE") {
    selectSymbol(state.stressFrom);
  } else {
    state.stressFrom = state.info?.symbol ?? null;
    selectSymbol("SYNTH:FIREHOSE");
  }
});

$("dup").addEventListener("click", () => {
  chaos.duplicates = !chaos.duplicates;
  $("dup").setAttribute("aria-pressed", String(chaos.duplicates));
  // Say what it does: every update now arrives twice (the footer counts the copies).
  $("dup").textContent = chaos.duplicates ? "Duplicates ×2" : "Duplicates";
});

$("outage").addEventListener("click", () => {
  if (chaos.down) return;
  const button = $<HTMLButtonElement>("outage");
  let left = 75;
  button.disabled = true;
  button.textContent = `Outage ${left} s`;
  const tick = setInterval(() => {
    left--;
    button.textContent = `Outage ${Math.max(0, left)} s`;
  }, 1000);
  chaos.outage(left, () => {
    clearInterval(tick);
    button.disabled = false;
    button.textContent = "Outage";
  });
});

$("theme").addEventListener("click", () => {
  const next = themeName() === "light" ? "dark" : "light";
  document.documentElement.dataset.theme = next;
  try {
    localStorage.setItem("theme", next);
  } catch {
    // Storage can be blocked; the theme still applies to this page.
  }
  chart.setTheme(next);
});

// ------------------------------------------------------- indicators menu

const menu = $("ind-menu");
function renderMenu(vwapOK: boolean): void {
  menu.replaceChildren();
  for (const label of OFFERED) {
    const disabled = label === "VWAP" && !vwapOK;
    const on = state.indicators.includes(label);
    const item = document.createElement("div");
    item.className = "item";
    item.setAttribute("role", "menuitemcheckbox");
    item.setAttribute("aria-checked", String(on));
    item.setAttribute("aria-disabled", String(disabled));
    item.tabIndex = 0;
    if (disabled) item.style.cssText = "color:var(--text-3);cursor:default";
    const check = document.createElement("span");
    check.style.width = "14px";
    check.textContent = on ? "✓" : "";
    item.append(check, label);
    if (disabled) {
      const hint = document.createElement("span");
      hint.className = "item__hint";
      hint.textContent = "needs volume, intraday";
      item.append(hint);
    }
    const toggle = () => {
      if (disabled) return;
      state.indicators = on
        ? state.indicators.filter((x) => x !== label)
        : [...state.indicators, label];
      applyIndicators();
      syncUrl();
    };
    item.addEventListener("click", toggle);
    item.addEventListener("keydown", (e) => {
      if (e.key === "Enter" || e.key === " ") {
        e.preventDefault();
        e.stopPropagation();
        toggle();
      }
    });
    menu.append(item);
  }
}

let menuOpen = false;
function setMenu(open: boolean): void {
  menuOpen = open;
  if (open) {
    const r = $("ind").getBoundingClientRect();
    menu.style.top = `${Math.round(r.bottom + 4)}px`;
    menu.style.left = `${Math.round(r.left)}px`;
  }
  menu.hidden = !open;
  $("ind").setAttribute("aria-expanded", String(open));
  if (open) menu.querySelector<HTMLElement>("[role=menuitemcheckbox]")?.focus();
}
$("ind").addEventListener("click", () => setMenu(!menuOpen));
// The menu is placed under its button when it opens; a resize would leave it behind.
window.addEventListener("resize", () => menuOpen && setMenu(false));
window.addEventListener("pointerdown", (e) => {
  if (!menuOpen) return;
  const target = e.target as Node;
  if (!menu.contains(target) && !$("ind").contains(target)) setMenu(false);
});

// -------------------------------------------------------------- keyboard

/** TradingView-style typed timeframes: "5" is 5m, "1h", "4h", "D", "W", "M". */
function typedTF(input: string): TF | null {
  const s = input.trim();
  if (/^\d+$/.test(s)) {
    const n = Number(s);
    if (n === 60) return "1h";
    if (n === 240) return "4h";
    return parseTimeframe(`${n}m`);
  }
  const m = /^(\d+)([hHdDwW])$/.exec(s);
  if (m)
    return parseTimeframe(
      `${m[1]}${m[2]!.toLowerCase() === "h" ? "h" : m[2]!.toUpperCase()}`,
    );
  return parseTimeframe(s.toUpperCase()) ?? parseTimeframe(s);
}

// Keyboard shortcuts belong to the page, not to the library: an embedded
// chart must not take keys from its host.
let buffer = "";
let bufferTimer: ReturnType<typeof setTimeout> | undefined;
function setBuffer(text: string): void {
  buffer = text;
  $("typed").hidden = !text;
  $("typed").textContent = text ? `${text} ↵` : "";
}
window.addEventListener("keydown", (e) => {
  const target = e.target as HTMLElement | null;
  if (target && /^(INPUT|SELECT|TEXTAREA)$/.test(target.tagName)) return;
  if (e.metaKey || e.ctrlKey || e.altKey) return;
  if (e.key === "," || e.key === ".") {
    const r = TIMEFRAMES.indexOf(state.tf) + (e.key === "," ? -1 : 1);
    const next = TIMEFRAMES[Math.max(0, Math.min(TIMEFRAMES.length - 1, r))]!;
    switchTo(next);
    e.preventDefault();
  } else if (e.key === "Enter" && buffer) {
    const next = typedTF(buffer);
    setBuffer("");
    if (next) switchTo(next);
    e.preventDefault();
  } else if (e.key === "Escape") {
    setBuffer("");
    setMenu(false);
  } else if ((e.key === "a" || e.key === "A") && !buffer) {
    setAuto(!state.auto);
    e.preventDefault();
  } else if ((e.key === "i" || e.key === "I") && !buffer) {
    setMenu(!menuOpen);
    e.preventDefault();
  } else if (e.key === "Backspace" && buffer) {
    setBuffer(buffer.slice(0, -1));
  } else if (
    e.key.length === 1 &&
    /[0-9hdwmHDWM]/.test(e.key) &&
    buffer.length < 4
  ) {
    setBuffer(buffer + e.key);
    clearTimeout(bufferTimer);
    bufferTimer = setTimeout(() => setBuffer(""), 3000);
  }
});

// ---------------------------------------------------------------- footer

const STATUS_LABEL = {
  connecting: "Connecting",
  open: "Live",
  reconnecting: "Reconnecting",
};

function renderIntegrity(i: Integrity): void {
  const parts = [
    `${i.gaps} ${i.gaps === 1 ? "gap" : "gaps"}`,
    `${i.revised} revised`,
    `${i.backfilled} backfilled`,
    `${i.duplicates} repeats ignored`,
  ];
  if (i.outOfOrder) parts.push(`${i.outOfOrder} out of order`);
  if (i.lateDropped) parts.push(`${i.lateDropped} too late`);
  if (i.reconnects) parts.push(`${i.reconnects} reconnects`);
  $("integrity").textContent = `Feed: ${parts.join(" · ")}`;
}
renderIntegrity(chart.integrity());

feed.onChange(() => {
  const s = feed.stats.status;
  $("status").textContent = chaos.down ? "Simulated outage" : STATUS_LABEL[s];
  $("lamp").className = s === "open" && !chaos.down ? "lamp" : "lamp lamp--off";
});

// DOM text at most 4 times a second; the chart itself draws per frame.
const priceFormats = new Map<number, Intl.NumberFormat>();
function formatPrice(p: number, precision: number): string {
  let f = priceFormats.get(precision);
  if (!f) {
    f = new Intl.NumberFormat("en-US", {
      minimumFractionDigits: precision,
      maximumFractionDigits: precision,
    });
    priceFormats.set(precision, f);
  }
  return f.format(p);
}
// The update rate over the last 5 s: a live market sends about one update
// a second, which a 250 ms window would show as 0 or 4.
const rateWindow: { at: number; bars: number }[] = [];
const hudCells = $("hud").querySelectorAll<HTMLElement>("[data-v]");
setInterval(() => {
  const now = performance.now();
  rateWindow.push({ at: now, bars: feed.stats.bars });
  while (rateWindow.length > 1 && now - rateWindow[0]!.at > 5000) rateWindow.shift();
  const first = rateWindow[0]!;
  const rate =
    now > first.at ? ((feed.stats.bars - first.bars) / (now - first.at)) * 1000 : 0;
  $("rate").textContent = `${rate.toFixed(rate < 10 ? 1 : 0)} updates/s`;
  $("status").textContent = chaos.down
    ? "Simulated outage"
    : STATUS_LABEL[feed.stats.status];
  $("lamp").className =
    feed.stats.status === "open" && !chaos.down ? "lamp" : "lamp lamp--off";
  // A repeated update changes nothing on screen, so it draws no frame and
  // fires no event: read the counters here too.
  renderIntegrity(chart.integrity());
  if (state.info && Number.isFinite(feed.stats.lastPrice))
    $("price").textContent = formatPrice(
      feed.stats.lastPrice,
      state.info.precision,
    );
  const st = chart.stats();
  const ms = (x: number, digits: number) =>
    Number.isNaN(x) ? "–" : `${x.toFixed(digits)} ms`;
  hudCells[0]!.textContent = ms(st.pushToPixelMs.p50, 1);
  hudCells[1]!.textContent = ms(st.frameMs.p99, 1);
  hudCells[2]!.textContent =
    st.frameMs.p50 > 0
      ? `${Math.min(240, 1000 / st.frameMs.p50).toFixed(0)} fps`
      : "idle";
}, 250);

// ----------------------------------------------------------------- start

renderTimeframes();
applyIndicators();
feed.start();
void (async () => {
  for (let attempt = 0; ; attempt++) {
    try {
      const symbols = await feed.loadSymbols();
      const select = $<HTMLSelectElement>("symbol");
      // REPLAY:* symbols replay the server's own recording of the feed: a
      // failover for when the live feed is down, not part of the demo. They
      // are listed with ?replay=1, or when the URL names one.
      const listed = symbols.filter(
        (s) =>
          s.kind !== "replay" ||
          query.get("replay") === "1" ||
          s.symbol === state.symbol,
      );
      select.replaceChildren(
        ...listed.map((s) => {
          const o = document.createElement("option");
          o.value = o.textContent = s.symbol;
          return o;
        }),
      );
      $("foot-attrib").innerHTML = symbols.some((s) => s.attribution)
        ? ATTRIBUTION
        : "Synthetic data: no market data on this page";
      selectSymbol(state.symbol);
      return;
    } catch {
      await new Promise((r) =>
        setTimeout(r, Math.min(5000, 250 * 2 ** attempt)),
      );
    }
  }
})();
