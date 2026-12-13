# LeanChart

A small charting library for live market data, written from scratch in TypeScript with no runtime dependencies and no framework. It draws candlesticks, volume and indicators on Canvas, takes history and live updates through one small API, and tells you what it knows about its own data: missing intervals, bars revised after they closed, bars backfilled after a reconnect, duplicates and late ticks.

Built in one day for the Twelve Data full-stack hackathon (Dubai, 2026-12-13). Market data in the demo is provided by [Twelve Data](https://twelvedata.com).

- **Demo:** https://charts.sheddiboat.com — the live Twelve Data feed (BTC/USD, ETH/USD) through our Go server, plus synthetic symbols for the stress test.
- **Size:** zero runtime dependencies. `leanchart.iife.js` (script tag) 55 KB, 19 KB gzipped; `leanchart.js` (ES module) 71 KB, 21 KB gzipped (`npm run build:lib`, measured 15:20).
- **Harness:** https://charts.sheddiboat.com/harness.html — no server: seeded ticks, chaos controls, an invariant against a reference, a leak panel.
- **Examples:** `/examples/vanilla.html` (script tag, no build) and `/examples/twelvedata.html` (your own Twelve Data key, straight from the browser); sources in `web/public/examples/`.

## Quick start

### Script tag, no build

To try it without building anything, the bundle is served by the demo: `https://charts.sheddiboat.com/lib/leanchart.iife.js` for a script tag (a `LeanChart` global), `https://charts.sheddiboat.com/lib/leanchart.js` as an ES module. `npm run build:lib` makes the same files.

```html
<div id="chart" style="height: 420px"></div>
<script src="lib/leanchart.iife.js"></script>
<script>
  const chart = LeanChart.createChart(document.getElementById("chart"), { timeframe: "1m", precision: 2 });
  chart.setHistory([
    { time: 1797163200, open: 46500, high: 46620, low: 46480, close: 46590, volume: 12.5 },
    // … oldest first, times in Unix seconds (UTC)
  ]);
  chart.pushTick({ time: 1797163261.4, price: 46593.1 });
  // later: chart.destroy();
</script>
```

### TypeScript / ES modules

```ts
import { createChart } from "leanchart";

const chart = createChart(container, { timeframe: "1m", precision: 2, volume: true, continuous: true });
chart.setHistory(bars);                      // array of bars, or typed-array columns { t, o, h, l, c, v }
socket.onmessage = (e) => chart.pushTick(JSON.parse(e.data)); // or pushBar(bar) for whole bars
chart.on("needHistory", ({ timeframe, before }) => loadOlder(timeframe, before).then((b) => chart.mergeHistory(b, { timeframe })));
```

### Embedded view (a WebView, an iframe, a dashboard tile)

The chart fills its container and follows its size (`autoSize`, a `ResizeObserver`), or you call `chart.resize(width, height)` yourself when the host owns layout (`autoSize: false`). It binds nothing on `window` or `document`: no global keys, no global listeners, so it cannot take input from the page around it. By default the mouse wheel zooms the chart and the page does not scroll under it; in a long page pass `wheel: "none"` to leave the wheel to the page (ctrl+wheel, the trackpad pinch and the keys still zoom). `destroy()` removes everything it created.

**Keyboard.** The chart's root is one focusable element (role `application`, described as a chart, with its keys in its accessible name). While it has focus: ← and → pan, ↑ and ↓ (or + and −) zoom, End goes to the live bar, Home resets the view. Without focus it takes no keys.

### Twelve Data, straight from a browser

`web/src/lib/adapters/twelvedata.ts` turns Twelve Data's formats into the chart's, with no network code of its own:

```ts
import { twelveData as td } from "leanchart"; // LeanChart.twelveData with the script tag
const { parseTimeSeries, parsePriceEvent, timeSeriesUrl, priceSocketUrl, subscribeMessage } = td;

chart.setHistory(parseTimeSeries(await (await fetch(timeSeriesUrl({ symbol: "BTC/USD", timeframe: "1m", apikey }))).json(), "1m"));
const ws = new WebSocket(priceSocketUrl(apikey));
ws.onopen = () => ws.send(subscribeMessage(["BTC/USD"]));
ws.onmessage = (e) => { const t = parsePriceEvent(e.data, "BTC/USD"); if (t) chart.pushTick(t); };
```

A key used in a browser is visible to that browser's user. Keep production keys on a server, as our demo does. Data from Twelve Data must be shown with "Data provided by Twelve Data".

## API

The whole surface is `createChart` and the object it returns (`web/src/lib/index.ts`).

```ts
const chart = createChart(container, {
  timeframe: "1m",       // base timeframe of the data you supply (default "1m")
  timeframes: ["1m"],    // timeframes you can supply; others are derived from finer bars
  precision: 2,          // price decimals
  volume: true,
  continuous: true,      // 24/7 instrument: every missing bucket is a data gap
  theme: "dark",         // "dark" | "light" | your own colours
  autoTimeframe: false,  // semantic zoom: the timeframe follows the zoom
  autoSize: true,        // ResizeObserver; false when the host calls resize()
  wheel: "zoom",         // "none": the plain wheel scrolls the page, not the chart
  title: "BTC/USD",      // legend heading and accessible name
  watermark: "",         // e.g. "Synthetic data"
  indicators: ["EMA 20", "RSI 14"], // also MACD, BB 20, VWAP, ATR 14, SMA n
  maxBars: 200_000,      // bars kept per timeframe
  staleAfterMs: 15_000,  // grey out after this long without an update; 0 never
});

chart.setHistory(bars, { timeframe?, keepOlder?, lastIsForming? }); // replaces a timeframe's bars
chart.mergeHistory(bars, { timeframe? }); // an older page, or an outage backfill; idempotent by open time
chart.pushTick({ time, price, volume?, dayVolume? });
chart.pushBar(bar, { timeframe? });       // upsert by open time; idempotent
chart.setTimeframe("5m");
chart.setAutoTimeframe(true);
chart.setIndicators(["EMA 20", "MACD"]);
chart.setConnection("live" | "reconnecting" | "offline");
chart.setTheme("light");
chart.setOptions({ title, watermark, precision, volume, continuous, staleAfterMs });
chart.clear();                            // all data, for a new symbol
chart.resize(width, height);              // CSS pixels, both or neither
chart.resize();                           // measure the container again and follow it
chart.showRange(from, to); chart.fit(); chart.goLive();
chart.timeframe;                          // the timeframe on screen
chart.viewState();  // { timeframe, from, to, following, barWidth }, never the series
chart.integrity();  // { duplicates, outOfOrder, lateDropped, gaps, revised, backfilled, reconnects }
chart.stats();      // { frames, frameMs, drawMs, pushToPixelMs, firstBarMs }
const off = chart.on("range" | "crosshair" | "timeframe" | "needHistory" | "integrity" | "zoomLimit", cb);
chart.destroy();    // afterwards every method does nothing; chart.destroyed === true
```

- **All times are Unix seconds, UTC.** Fractional seconds are allowed (Twelve Data's `timestamp` is in seconds). A time above 10^11 is taken as milliseconds and divided, so a `Date.now()` passed by mistake still lands in the right bar.
- Bars: `{ time, open, high, low, close, volume? }[]` in any order, or columns `{ t, o, h, l, c, v? }` of typed arrays (no copy per bar).
- `timeframe` event: `{ timeframe, derived, auto }`. `derived: true` means the chart shows bars aggregated from finer data it has; supply authoritative ones with `setHistory(bars, { timeframe })` if you have them.
- `needHistory` event: `{ timeframe, before }`, when the view nears the oldest bar; asked once per position, and again after 3 s if no older bars arrived (a failed page is retried).
- An event handler that throws does not stop the chart or the other handlers; its error is rethrown outside the frame, so it still reaches the console.
- `twelveData.parseTimeSeries(body, timeframe?)`: with a timeframe, daily and longer bars are moved to the chart's buckets (weeks from Monday 00:00 UTC), as our server does.
- `createChart(el, { debug: true })` adds `chart.debugBars(timeframe?)` for tests and harnesses; it is off by default, so the series stays private.

## Update rules

The rules are explicit, in `web/src/lib/core/`, and tested; the Go server applies the same ones to the bars it sends (`server/internal/market/series.go`).

**Bars** (`pushBar`, `mergeHistory`), keyed by open time:
- same time, same values: nothing changes and nothing is redrawn; `pushBar` counts it as a duplicate, `mergeHistory` does not (history pages overlap by design);
- same time, other values: replaces the bar. A bar is closed once a newer bar exists, and changing a closed bar marks it revised. A live update of the last bar continues it instead (history often ends with the bucket that is still open; Twelve Data's REST returns it), so it becomes the forming bar without a mark;
- a new time after the last bar: with `pushBar` it is appended and becomes the forming bar; with `mergeHistory` it is appended as a closed bar and marked backfilled (see Reconnects);
- a new time before the last bar: inserted in order and marked backfilled; the gap it was in shrinks or closes;
- with `mergeHistory`, bars older than the first one (a history page) are added unmarked.

**Ticks** (`pushTick`, `lib/core/ticks.ts`, a port of the server's rules). Candles are built from ticks only in the timeframes you feed; a derived timeframe follows its source by aggregation, so it never holds a tick the source dropped and looks the same before and after a timeframe switch:
- a bar opens at the start of the tick's bucket; a tick exactly on a boundary opens the next bar; an empty bucket produces no bar (a gap, never a flat bar);
- high and low take every tick; **close takes the tick with the latest time and open the tick with the earliest**, so a tick that arrives out of order lands where it belongs instead of moving the close back;
- a tick for one of the last 2 closed bars revises that bar; an older one is dropped and counted;
- a tick equal to the last applied tick (time, price, volume, day volume) is a duplicate, counted and ignored;
- volume: with `volume` the bar adds it; with `dayVolume` (a running session total, as Twelve Data sends for equities) the bar adds only the rise over the highest total seen, so a replayed or late message adds nothing; a fall on a later day starts a new session.

**Stated limits** (what no client can know):
- Twelve Data stamps ticks with whole seconds and no id. Two identical trades in one second cannot be told from a replay, and the order of ticks within one second is the order they arrive in. With `dayVolume` a lost duplicate costs no volume; with per-tick `volume` it can.
- The duplicate counter cannot tell a re-delivered update from one that changed nothing, and counts both. On our live feed most of them are the second kind: the server sends the forming bar on every tick, and a tick at the bar's current close (crypto has no volume) sends the same bar again. The demo's footer calls them "repeats ignored".
- With `dayVolume`, a total that arrives after a later one adds nothing, so out-of-order delivery across a bar boundary can move volume into the later bar (the total is kept).
- With `dayVolume`, after a backfill the first live total is the new base: the volume traded between the end of the backfill and that first tick is counted in neither, so the bar of each reconnect can be short by at most one tick's volume. Keeping the old base instead would count the whole outage twice.

**Reconnects:** `setConnection("reconnecting")` switches to the stale palette at once. After the reconnect, send the outage window with `mergeHistory`: the gaps close, and every bar it adds inside or after the data, and the forming bar it completes, is marked backfilled (a closed bar it changes is marked revised; bars older than the first one, a history page, are not marked). Our server does this for its clients: when the upstream Twelve Data socket comes back it fetches the silent window over REST, up to the minute before the current one (the current minute stays the live bar), and sends those bars marked as a backfill (`"bf":1` in the bar message); the demo merges them with `mergeHistory`, so they are marked whatever arrives first, the backfill or the first live bar. Twelve Data's REST publishes a minute some seconds after it closes, so 75 s after the last silent minute closes the server fetches that window once more; it does the same for the minutes between its startup history and the first live tick.

**Missing intervals:** the time axis has one slot per bar, so nights and weekends of equities take no space; a missing bucket is drawn as a seam with a mark on the time axis and named in the legend. With `continuous: true` (24/7 markets) every missing bucket is a data gap; otherwise a gap across a day boundary is a session break.

## Measured

Headless Chrome on a MacBook, local server, 1440×900 at DPR 2, 2026-12-13. Not verified: Safari, a real phone, a 120 Hz display.

| What | Measured |
|---|---|
| First bars drawn after navigation (local server) | 69 ms |
| ~1000 ticks/s upstream (`SYNTH:FIREHOSE`, conflated by the server to ~160 bar updates/s), four indicators, 10 s | 60 fps; frame interval p99 18.8 ms; draw p50 0.3 / p99 1.3 ms; update to pixel p50 9.3 / p99 18.1 ms |
| Timeframe switch | in the next frame (call 0.1–1.3 ms) |
| Resize storm: the container's width changed every frame for 60 frames | 0 blank frames |
| 100 × create, data, switch, resize, destroy | every listener, timer, frame, observer and media query back at baseline |
| Embedded | draws inside an `<iframe>`; a chart created in a `display:none` container draws once shown; after `destroy()` the container is empty |
| Touch (CDP touch events) | one-finger pan with fling; two-finger pinch; long press shows the crosshair without panning; double tap resets |

## Two things TradingView does not do

1. **Semantic zoom.** The timeframe follows the zoom along a trading ladder (1m … 1M, calendar weeks and months), switching instantly from data already loaded, with the view anchored where you were looking. A live forming bar is kept for every timeframe, and bars derived on the client can be replaced by authoritative ones from the host. Measured on the library in headless Chrome (3000 1m bars, derived 5m … 1D, 2026-12-13): `setTimeframe()` takes 0.1–1.3 ms and the new bars are on screen in the next animation frame (0.4–18.7 ms after the call, depending on where in the frame it lands). TradingView took 265–491 ms per switch, with a server round trip every time (`docs/plans/realtime-charts-plan.md` §2.4).
2. **Honest data.** The chart shows missing intervals, bars revised after they closed, bars backfilled after a reconnect and the stale state, and counts duplicates, out-of-order and dropped late ticks (`chart.integrity()`, the footer of the demo).

How other tools handle these is in [DECISIONS.md](DECISIONS.md), with links to their documentation.

## Architecture

```
            ┌───────────────────────────── web/src/lib ──────────────────────────────┐
host  ───▶  │ index.ts   createChart: the public API                                 │
 page       │   │                                                                    │
            │   ▼                                                                    │
            │ core/      pure TypeScript: bars, ticks, timeframes, scales, view,     │
            │            indicators, integrity. No DOM, no canvas, no clock.         │
            │   │  read by                                                           │
            │   ▼                                                                    │
            │ render/    draws the model through Painter, the small subset of        │
            │            Canvas2D it uses; steps the view each frame (inertia,       │
            │            stale state, ranges). It changes no data.                   │
            │   ▲  driven by                                                         │
            │ dom/       the only browser code: canvases, pointer and wheel          │
            │            gestures, size, pixel ratio, frames, timers, cleanup.       │
            └────────────────────────────────────────────────────────────────────────┘
```

- **State** (bars, view, integrity counters) lives in `core`; **math** (time and price scales, aggregation, indicators) in `core`; **drawing** in `render`; **the browser** in `dom`.
- The renderer reads the model and drives its per-frame steps (inertia and the stale state, layout, indicator and range preparation, events at the end of a frame). Those steps change view state only, never the bars.
- `core` takes the current time from its caller, so it can be replayed and tested without a browser.

### Porting to Flutter

- `core`: transliterate to Dart. It has no DOM and no clock, so it ports line by line; the test vectors in `testdata/` and the tests in `web/src/lib/core/*.test.ts` port with it.
- `render`: implement `Painter` (`web/src/lib/render/painter.ts`) over `dart:ui` `Canvas` and `TextPainter`; the renderer then ports unchanged in structure.
- `dom`: replace with a widget: a `CustomPainter` per layer, `GestureDetector` / `ScaleGestureRecognizer` for pan and pinch, `LayoutBuilder` for size, a `Ticker` for frames.

## Cleanup

Every listener, observer, media query, timer and animation frame the chart takes goes through one registry (`web/src/lib/dom/disposables.ts`); `destroy()` releases them all, removes the canvases and restores the container. The harness checks it: it wraps `addEventListener`, `setTimeout`, `setInterval`, `requestAnimationFrame`, `ResizeObserver` and `matchMedia` before the library loads, creates and destroys charts 100 times, and shows the live counts, which must return to the baseline (`web/src/harness/leaks.ts`). Measured in headless Chrome on the library (15:00): after 100 cycles of create, history, a tick, a timeframe switch, a resize and destroy, every count was back at its baseline.

## Data hygiene

- Series live in private fields of the chart; nothing is written to `window`, to `data-` attributes or to hidden DOM. The script build adds one global, `LeanChart` (`createChart`, `TIMEFRAMES`, `parseTimeframe`, the two themes, the `twelveData` helpers), and no data on it.
- Two opt-in exceptions, both for testing: the demo's `window.__bench` exists only with `?bench=1` and returns counters, not bars; the harness passes `{ debug: true }` to get `chart.debugBars()` and, with `?debug=1`, exposes its own state on `window.__harness`. Without them nothing exposes a series.
- Only the visible range is drawn and scaled.
- What cannot be protected: anything sent to a browser can be read by its user (the network tab, memory, the canvas pixels). So the API key stays on the server, the browser gets only bars it may show, and limits and entitlements belong on the server. The library does not obfuscate and does not claim to.

## Testing

- `web`: `npm test` — 102 tests in 11 files: the update rules (ticks, the bar store, the model's merges and backfill flags), scales, indicators against reference vectors, the Twelve Data adapter, the harness invariant (chaotic streams through the candle builder must equal the reference built from the clean stream), the leak probe, and the demo's feed client.
- `server`: `go test -race ./...`.
- In the browser: `/harness.html` — seeded feed, chaos controls (duplicates, reordering, drops, an outage with a backfill, bursts of 1000 ticks a second, random resizes and timeframe switches), the invariant against the reference, and the leak panel.

## Run it locally

```
./build.sh
```
```
DATA_DIR=./data ./build/charts
```

Then open http://127.0.0.1:8080: the demo with synthetic symbols, `/harness.html`, `/examples/vanilla.html` and `/examples/twelvedata.html`. It needs Node and Go and no key; without `TWELVE_DATA_API_KEY` and `TD_SYMBOLS` the server never connects to Twelve Data. For the library alone: `cd web && npm run build:lib` (output in `web/dist-lib/` and `web/public/lib/`).

## Left out, on purpose

A Worker renderer, drawing tools, a scripting language, multi-chart layouts and multiple windows. They are not what the task judged, and each would have cost the time the update rules and the cleanup needed.

**A note on `server/`.** Besides the feed, candles, history tiles and the outage backfill the demo uses, the Go server holds an agent API built before the task was known (shared views, scoped keys, MCP and REST tools: `internal/views`, `tools`, `watch`, `insight`, `/mcp`). It is not part of the library or the demo; we froze it when the task turned out to be a library, and left it in rather than cut code the server still compiles against.

## Credits

Market data: [Twelve Data](https://twelvedata.com). Built with Claude Code in BB.
