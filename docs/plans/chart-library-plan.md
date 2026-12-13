# Charting library for the released task — plan

Date: 2026-12-13, 14:30 Dubai time. Trigger: the task text was released at 12:30 ([mnvx/hackathon-frontend](https://github.com/mnvx/hackathon-frontend), `README.md`). It asks for a framework-agnostic charting **library**, not the app for people and agents that `realtime-charts-plan.md` prepared. The user asked for a plan to close the gaps and deliver by 19:12.

> **Status (2026-12-13, 15:30):** production runs `9e66b17` with every fix found on the live feed; the public repository matches it (`75a9e46` there). All phases done except the checks on a real phone and in Safari. Left for the user: the video, the transcripts zip, the submission. Details in §11.
>
> **Status (2026-12-13, 15:25):** deployed to production at 15:16 with the real Twelve Data feed (BTC/USD, ETH/USD); the public repository is up at https://github.com/dmitrikovalev/leanchart. Fixes found on the live feed are committed and wait for the next deploy together with the server's first-connect backfill. Details in §11.
>
> **Status (2026-12-13, 15:20):** Phases 1–5 done except the checks on real devices; Phase 6 partly done (README and DECISIONS drafts, the public export script). 102 tests green. Not deployed and no public repository yet: both wait for the user's word. Details in §11.
>
> **Status (2026-12-13, 15:00):** Phases 1–3 done and committed (`8f74492`): the library with its three layers and `createChart`, the vanilla demo, React removed, 100 tests green. The 17:05 checkpoint is reached early. Not deployed: the key push and the deploy wait for the user's word. Phase 4 (harness page) is in progress in the parallel thread. Details in §11.
>
> **Status (2026-12-13, 14:35):** the user confirmed L1–L10 and answered §9 (Q1–Q6). Phase 1 started.

This plan supersedes Phases 3–6 of `realtime-charts-plan.md` (§6 there). Its infrastructure, deploy tooling, feed rules (D4, D5, D20) and measurements (§2.3, §2.4) stay valid.

## 1. Problem

The task (quotes from the organizers' README):

- "Build a lean, flexible charting library from scratch… drops into any web context today and ports cleanly to mobile (e.g. Flutter) later."
- "Skip React, Vue, Angular, and bloated build chains."
- "Expose a self-contained interface for init, setting series and history, pushing live updates, resizing, and destroying cleanly."
- "Keep chart state, data and time-scale math, and rendering in separate layers."
- "Build at least two genuinely useful capabilities that are missing or awkward in tools like TradingView."
- Judged on: live feed and edge cases (reconnects, duplicates, out-of-order, missing intervals), API and cleanup (`destroy()`, touch, vanilla JS, embedded views), architecture and portability, product judgment, decision-making, data hygiene.

Deliverables: a **public GitHub repository by 19:12**, a 2-minute video between 19:12 and 20:12, a zip of AI transcripts by 19:12 (not in the repo). Winners are named within a week and the judges want "full access to test your solution", so production must stay up for a week.

What is wrong today, in order of weight:

1. **The chart cannot be used without React.** Canvas creation, pointer and wheel input, `ResizeObserver`, pixel-ratio tracking, the stale timer and all cleanup live in a React component (`web/src/ui/ChartPane.tsx:63-255`). The shell is React (`App.tsx`, `Dock.tsx`, `IndicatorMenu.tsx`, `main.tsx`); `web/package.json` depends on `react`, `react-dom`, `@vitejs/plugin-react`.
2. **There is no library API.** `Chart` (`web/src/engine/chart.ts:95`) takes a `Series` that only `DataHub` (`web/src/data/hub.ts`) fills, over our Go server's protocol. A judge cannot wire it to a harness without our server. No `<script>` build, no examples.
3. **Layers are not separated.** `chart.ts` (1476 lines) holds view state (`spacing`, `rightOffset`, `chart.ts:123-124`), scale math (`x()`, `indexAtX`, `y()`, `clampView`, `chart.ts:436-478`), frame scheduling and every draw call.
4. **`destroy()` is incomplete.** `Chart.destroy()` (`chart.ts:390`) does not clear `staleTimer` (`chart.ts:589`), cancel the pending frame or remove canvases.
5. **Touch is partial.** One-finger drag works; there is no two-finger pinch (zoom exists only as `ctrlKey` wheel, `ChartPane.tsx:196`), and on touch the same gesture pans and moves the crosshair.
6. **The browser cannot take ticks.** Candles are built from ticks only in Go (`server/internal/market/series.go:51`, `Apply`).
7. **Missing intervals are invisible.** The x axis is index-based (`chart.ts:450`), so a missing minute disappears. The server reconnects to Twelve Data (`server/internal/feed/twelvedata.go:70`) but does not backfill the outage from REST.
8. **Resize likely flickers.** `resize()` clears the canvases at once and draws in the next animation frame (`chart.ts:253-267`); a `ResizeObserver` callback runs after that frame's animation callbacks, so one blank frame can be painted. To verify in the harness.
9. **The price axis can jump.** Its width is re-measured every frame from the current price range (`chart.ts:599-615`).
10. **Nothing is deployed** (production answers 503 "starting soon"), the Twelve Data key is not in `.env`, the real feed is unchecked.
11. **No public repository, no library README, no decisions document.** `docs/how-we-built.md` is ignored by git; 12 tracked files carry private infrastructure details (server addresses, another project's server, incident notes).

## 2. Current state

Commit `686dfa3` (14:11), working tree clean. `tsc`, vitest (18 tests), `go vet`, `go test ./...` pass.

**Reusable as is (DOM-free, no React):**

| File | Holds | Goes to |
|---|---|---|
| `web/src/data/series.ts` | column store (`Float64Array`), `upsert` by open time (idempotent, inserts an older bar in place), `applySnapshot`, `prepend`, `lowerBound` | `lib/core/bars.ts` |
| `web/src/data/market.ts` | timeframe ladder, `tfStart`, `tfNext`, `aggregate`; also tile addressing | `lib/core/timeframe.ts` (tiles stay in the demo) |
| `web/src/data/indicators.ts` | SMA, EMA, RSI, MACD, Bollinger, ATR, VWAP, resumable per bar; checked against `testdata/indicators` | `lib/core/indicators.ts` |
| `web/src/engine/scale.ts` | `niceStep`, `priceTicks`, `stepDecimals`, `boundaryMark` | `lib/core/pricescale.ts`, `lib/core/timeaxis.ts` |
| `web/src/engine/format.ts`, `theme.ts`, `stats.ts` | number and time formats, `DigitGrid`, theme object, frame statistics | `lib/render/` |
| `web/src/engine/chart.ts` | four layers (back, bars, live, cross), dirty flags, candles, volume, overlays, panes, crosshair, legend, stale palette, annotations | split: `lib/core/timescale.ts`, `pricescale.ts`, `model.ts`; `lib/render/renderer.ts` |
| `web/src/data/socket.ts`, `hub.ts`, `tiles.ts`, `protocol.ts` | our server's protocol: reconnect with backoff, ping, 12 s silence watchdog, attach and snapshot, binary tiles | `web/src/demo/feed/` (application code, not library) |

**Server (`server/`, Go).** Candles from ticks with explicit rules (`market/series.go:51-80`: a tick on a boundary opens the next bar; no bar for an empty minute; close takes the latest-time tick; late ticks update the last 2 closed bars, older ones are dropped and counted), fan-out with conflation, history tiles from REST with a disk cache, synthetic and replay feeds, the Twelve Data adapter and recorder. It also holds the agent API (`views`, `tools`, `watch`, `insight`, `api/agent.go`), wired in `cmd/server/main.go:80-103`.

**Already built and relevant to "beyond TradingView":** instant timeframe switch from local aggregation with the view anchored (1–16 ms locally; TradingView measured at 265–491 ms with a server round trip on every switch, `realtime-charts-plan.md` §2.4), and Auto mode where the timeframe follows the zoom (hysteresis in `ChartPane.tsx:87-96`).

**Twelve Data live format** (`docs/twelvedata-api.md`): `{"event":"price","symbol","price","timestamp" (Unix seconds),"day_volume"?}`; no per-trade volume, no event id.

## 3. Decisions

All decided by the user on 2026-12-13 at 14:35, as proposed ("Proposed" below reads "Decided"). L8: a fresh public repository.

- **L1 — React.** Proposed: remove it completely; the demo shell is vanilla TypeScript. Rejected: keep React for the shell only — defensible on a narrow reading ("Skip React" sits under "Framework-agnostic core"), but "No heavy frontend framework" is general and the judges see `package.json` first.
- **L2 — Layout.** Proposed: the library lives in `web/src/lib/` with three layers (`core`, `render`, `dom`) and one entry `index.ts`; the demo in `web/src/demo/` imports only that entry. Rejected: a separate top-level package with its own `package.json` — cleaner to look at, but it moves the build that `deploy/build.sh` depends on, for no gain in five hours.
- **L3 — Layer contract.** Proposed:
  - `core` is pure TypeScript: no DOM, no canvas, no timers, no `Date.now()` or `performance.now()` (the caller passes the time). It owns data, update rules, scale math and view state.
  - `render` draws through a `Painter` interface: the subset of Canvas2D the renderer uses (about a dozen members). `CanvasRenderingContext2D` and `OffscreenCanvasRenderingContext2D` satisfy it structurally; the compiler then proves the renderer uses nothing else. A Flutter port implements `Painter` over `dart:ui` `Canvas` and transliterates `core`.
  - `dom` is the only layer that touches the browser: canvases, input, size, pixel ratio, frames, timers.
  - Rejected: a display list (core emits primitives, the renderer replays them) — the cleanest port, but it means rewriting ~900 lines of drawing and allocating per frame. Rejected: leave `chart.ts` whole and wrap it — fails the architecture criterion.
- **L4 — Live input.** Proposed: the library accepts both ticks (`pushTick`) and whole bars (`pushBar`). Ticks use a TypeScript port of the Go rules, tested on the same cases. Our production demo keeps server-built bars (D3: the server is authoritative); the harness and the Twelve Data example use ticks. Rejected: bars only — a judge with raw `price` events would have to write the aggregation.
- **L5 — The two capabilities beyond TradingView.**
  1. **Semantic zoom.** The timeframe follows the zoom along a trading ladder (1m … 1M), switching instantly from data already loaded, with the view anchored. Evidence: §2.4 of the old plan. Honest note for the defence: Highcharts Stock (`dataGrouping`) and amCharts (`groupData`) group points by pixel width; TradingView and Lightweight Charts do not. Ours uses exact trading buckets (calendar weeks and months), keeps a live forming bar per timeframe and lets the host replace derived bars with authoritative ones.
  2. **Honest data.** The chart shows what it knows about its own data: missing intervals, bars revised after they closed, bars backfilled after a reconnect, the stale state, and counters of duplicates and dropped late ticks. TradingView and Lightweight Charts hide gaps (index axis) and corrections. Claim to verify in Phase 6: Lightweight Charts' `update()` rejects a bar older than the last one unless the caller opts in.
  - Rejected as a headline: the agent API. It is built, but it is not in the task, needs the server and an external agent, and pulls the story away from the library.
- **L6 — Missing intervals on the axis.** Proposed: the x axis stays index-based (one slot per existing bar), and a gap is drawn as a seam between two slots with a mark on the time axis and text in the legend. Rejected: a time-proportional axis — honest for crypto, but it wastes most of the width on nights and weekends for equities, and changes every scale formula today. Rejected: flat filler bars — they invent data.
- **L7 — Agent code.** Proposed: freeze it. It stays in `server/` and out of the demo UI and the README's main story. Trimming it from the public repository is a stretch item (Phase 7). Rejected: delete now — `cmd/server/main.go` and the hub reference it; the cut risks the build for no score.
- **L8 — Public repository.** Decided (user, 14:35): a fresh public repository with selected paths (`web/`, `server/`, `testdata/`, library docs, this plan), because the current history has infrastructure details from the first commit. The alternative, publishing this repository as it is, makes the address of another project's server, routing notes and incident notes public.
- **L9 — Dropped from the old plan.** Proposed: Worker (D8), built-in chat (D16), grid (D19), multiple windows (D22), PNG snapshots. None is in the task.
- **L10 — Global keys.** Proposed: the library binds nothing on `window` or `document`. Keyboard shortcuts stay in the demo. Reason: an embedded chart must not take keys from its host page.

## 4. Design

### 4.1 Layout

```
web/
  index.html              demo (vanilla)
  harness.html            edge-case harness, no server needed
  examples/
    vanilla.html          <script src="leanchart.iife.js">, 30 lines
    twelvedata.html       direct Twelve Data feed with the visitor's own key
  src/
    lib/
      index.ts            createChart, public types
      core/               bars.ts ticks.ts timeframe.ts timescale.ts pricescale.ts
                          timeaxis.ts indicators.ts integrity.ts model.ts
      render/             painter.ts renderer.ts format.ts theme.ts stats.ts
      dom/                host.ts gestures.ts disposables.ts
      adapters/           twelvedata.ts   (pure: REST values and price events to bars and ticks)
    demo/                 main.ts toolbar.ts menu.ts feed/{socket,hub,tiles,protocol}.ts chaos.ts
    harness/              main.ts generator.ts reference.ts leaks.ts
```

Working name `LeanChart` (the IIFE global and the bundle name). Zero runtime dependencies.

### 4.2 Public API (the contract between threads)

```ts
import { createChart } from "leanchart";

const chart = createChart(container, {
  timeframe: "1m",          // base timeframe of the data the host supplies
  precision: 2,
  volume: true,
  continuous: true,         // 24/7 instrument: every missing bucket is a gap
  theme: "dark",            // "dark" | "light" | Theme
  autoTimeframe: false,     // semantic zoom (L5.1)
  autoSize: true,           // ResizeObserver; false for hosts that call resize()
});

chart.setHistory(bars, { timeframe? });   // replaces that timeframe's bars
chart.mergeHistory(bars, { timeframe? }); // older page or outage backfill; idempotent by open time
chart.pushTick({ time, price, volume?, dayVolume? });
chart.pushBar(bar, { timeframe? });       // upsert by open time; idempotent
chart.setTimeframe("5m");
chart.setIndicators(["EMA 20", "RSI 14"]);
chart.setConnection("live" | "reconnecting" | "offline");
chart.setTheme(theme);
chart.resize(width?, height?);            // CSS pixels; no arguments re-measures the container
chart.fit(); chart.goLive();
chart.integrity();                        // { duplicates, outOfOrder, lateDropped, gaps, revised, backfilled, reconnects }
chart.viewState();                        // { timeframe, from, to, following, barWidth } — no series
const off = chart.on("range" | "crosshair" | "timeframe" | "needHistory" | "integrity", cb);
chart.destroy();                          // afterwards every method is a no-op; chart.destroyed === true
```

- `bars`: `{ time, open, high, low, close, volume? }[]` or columns `{ t, o, h, l, c, v? }` of typed arrays (no copy per bar).
- **All times are Unix seconds, UTC**, fractional allowed (Twelve Data's `timestamp` is in seconds). One unit everywhere.
- `timeframe` event: `{ timeframe, derived }`. `derived: true` means the chart shows bars aggregated from finer loaded data and the host may supply authoritative ones with `setHistory(…, { timeframe })`.
- `needHistory` event: `{ timeframe, before }`, when the view nears the oldest bar.

### 4.3 Update rules (core, explicit, tested)

Per timeframe one store. Rules, in the order they are checked:

1. **Bar upsert** (`pushBar`, `mergeHistory`): the key is the open time.
   - same key, same values: a duplicate; counted, no redraw;
   - same key, other values: replaces the bar; if the bar was closed, it is flagged `Revised`;
   - new key after the last bar: appended, becomes the forming bar;
   - new key before the last bar: inserted in order; flagged `Backfilled`; the gap that contained it shrinks or closes.
2. **Tick** (`pushTick`), port of `market.Series.Apply`:
   - the bar opens at `tfStart(time)`; a tick exactly on a boundary opens the next bar;
   - high and low take every tick; close takes the tick with the latest time, so an out-of-order tick never moves the close back (counted as `outOfOrder`);
   - open takes the tick with the earliest time, the mirror of the close rule (found by the harness on 2026-12-13: the first tick to arrive is not always the earliest); a bar seeded from history or a backfill keeps the host's open;
   - a tick for one of the last 2 closed bars updates it (`Revised`); an older one is dropped and counted (`lateDropped`);
   - volume: with `dayVolume` (cumulative) the bar takes the positive delta, which makes replays harmless; with `volume` it is added;
   - a tick equal to the last applied tick in time, price and volume is a duplicate: counted and ignored.
   - Stated limit: Twelve Data ticks carry a 1-second timestamp and no id, so two real identical trades in one second cannot be told from a replay. With `dayVolume` this costs nothing; with per-tick `volume` one trade's volume may be lost.
3. **Empty buckets produce no bar** (a gap, not a flat bar). A gap is `t[i] > tfNext(t[i−1])`. With `continuous: true` it is a data gap; otherwise a gap that crosses a day boundary is a session break and is drawn as a plain separator.
4. **Derived timeframes.** `setTimeframe(tf)` with no host data for `tf` aggregates the finest loaded store (exact over the loaded range; the first, partial bucket is dropped). Ticks are applied to every store that exists. A host snapshot for `tf` replaces the derived bars from its first bar on.
5. **Reconnect.** `setConnection("reconnecting")` switches to the stale palette at once. After the reconnect the host sends `mergeHistory` with bars for the outage window: gaps close, the bars are flagged `Backfilled`, and the host's forming bar replaces ours.
6. **Memory.** `maxBars` per store (default 200,000); beyond it the oldest bars are dropped while the view is not near them.

### 4.4 Scales and view (core)

- `TimeScale`: `spacing` (pixels per bar), `rightOffset` (bars between the last bar and the right edge), `width`. Pure functions `indexToX`, `xToIndex`, `visibleRange`, `panBy`, `zoomAt(factor, x)`, `clamp`, `following`, `fitRange`, `anchorForTimeframe`. Moved from `chart.ts:318-464` with the formulas unchanged.
- `PriceScale`: autoscale over the visible bars and overlays, `priceToY`, `yToPrice`, nice ticks. The price axis width only grows while the symbol and precision stay the same (fixes §1 item 9).
- `ChartModel`: the stores, both scales, crosshair, indicators, integrity, dirty flags. It takes commands and the current time, and exposes a read-only view to the renderer. Inertia is integrated here from a `dt` the host passes.
- Semantic zoom: the hysteresis of `ChartPane.tsx:87-96` moves into the model (coarser below 4 px per bar; finer when the finer timeframe would get at least 6 px).

### 4.5 Renderer

- Same four layers and dirty flags as today. It reads the model, draws through `Painter`, mutates nothing.
- `drawNow()` for a synchronous frame; `dom` calls it inside the `ResizeObserver` callback so a resize never paints a blank frame (§1 item 8).
- Integrity drawing: a hatched seam with an axis mark at each data gap; a 2-pixel lane at the bottom of the price area (plain: as received; accent: revised or backfilled; hatched: missing); the legend names the gap or the revision under the crosshair.

### 4.6 DOM host

- Creates a positioned wrapper with four canvases inside the container; sets `touch-action: none` and `user-select: none` on the wrapper only; restores the container on destroy.
- **Gestures** (Pointer Events, one code path for mouse, touch and pen):
  - mouse: move = crosshair, drag = pan with inertia, wheel = zoom at the cursor, horizontal wheel = pan, `ctrl`+wheel = trackpad pinch, double click = reset;
  - touch: one finger = pan with inertia; two fingers = pinch around the midpoint, and the midpoint's movement pans; long press (350 ms, under 8 px of movement) = inspect mode, where the finger moves the crosshair and does not pan, until release; double tap = reset.
- **Disposables.** Every listener, observer, media query, timer and frame request is registered through one object; `destroy()` runs them all, removes the canvases, drops the model. Nothing in `dom` calls `addEventListener`, `setTimeout` or `requestAnimationFrame` directly.
- Honours `prefers-reduced-motion` (no inertia).

### 4.7 Demo, harness, examples

- **Demo** (`/`): vanilla TypeScript. Toolbar (symbol, timeframes, Auto, indicators menu, theme, Stress, Chaos), footer (connection state, integrity counters, HUD, attribution per D20). The feed adapter wraps the existing socket and tiles and talks to the chart only through §4.2. Chaos wraps the adapter: duplicates, reordering, dropped bars and a forced disconnect on the real feed.
- **Harness** (`/harness.html`), no server:
  - a seeded generator and a **reference**: the candles built from the clean, ordered stream;
  - chaos controls: duplicate rate, reorder window, drop rate, disconnect for N seconds followed by a backfill, bursts of 1000 ticks per second, random resizes and timeframe switches;
  - an invariant line: the chart's bars equal the reference (after late ticks inside the 2-bar window and after the backfill);
  - **leak panel**: it wraps `addEventListener`, `setTimeout`, `setInterval`, `requestAnimationFrame`, `ResizeObserver` and `matchMedia` before the library loads, runs create and destroy 100 times, and shows live counts that must return to the baseline.
- **Examples:** `vanilla.html` (script tag, no build); `twelvedata.html` (REST `time_series` for history, WebSocket `price` events into `pushTick`, the key typed by the visitor and kept in memory, with a warning that a key in a browser is visible to that browser's user). We never open it with our key (D5).
- **Build:** Vite without plugins. `npm run build` builds the demo and harness; `npm run build:lib` emits `leanchart.js` (ESM), `leanchart.iife.js` and type declarations.

### 4.8 Data hygiene (to state in the README)

- Series live in private fields of the model; nothing is written to `window`, to `data-` attributes or to hidden DOM. The IIFE build exposes one factory. `window.__bench` exists only with `?bench=1` and returns counters.
- Only the visible index range is drawn and autoscaled (`chart.ts:626-650`).
- What cannot be protected: anything sent to a browser can be read by its user (network tab, memory, canvas pixels). So the API key stays on the server, the browser gets only bars it may show, and limits and entitlements belong on the server. The library does not obfuscate and does not claim to.

### 4.9 Server

- Keep as is: the key holder and Twelve Data proxy, candle builder, tiles, synthetic and replay feeds.
- Add: after the upstream WebSocket reconnects, fetch `time_series` for the outage window and upsert those bars (within `TD_CREDITS_PER_MIN`), so clients receive them as late bars.
- Agent API: frozen (L7).

## 5. What explicitly does not change

- Feed rules: only production connects to Twelve Data (D5); synthetic and replay symbols stay separate and labelled (D4); attribution in every data-bearing section (D20).
- Deploy tooling and the app contract (`deploy/README.md`).
- The wire protocol between our server and the demo.
- Indicator formulas and their vectors.
- Drawing rules of `docs/design.md` (colours, layers, type).
- The agent API code (frozen, not removed).

## 6. Phases

Times are Dubai time. Every phase ends with `npm run typecheck`, `npm test` and a commit.

### Phase 1 — Core (14:45–15:35, ~50 min)

- Move `data/market.ts` → `lib/core/timeframe.ts` (tile functions to `demo/feed/tiles.ts`), `data/indicators.ts` → `lib/core/indicators.ts`.
- `lib/core/bars.ts` from `data/series.ts`: add `merge`, per-bar flags, duplicate detection, `maxBars`; remove `performance.now()` and `pendingSrv` (latency statistics move to the demo).
- `lib/core/ticks.ts`: port of `Apply`; tests port `TestSeriesBoundaryGapAndLateTicks` and `TestSeriesWithoutVolumeStaysNaN` (`server/internal/market/market_test.go:91`, `:146`).
- `lib/core/timescale.ts`, `pricescale.ts`, `timeaxis.ts`, `integrity.ts` with unit tests: round trips `indexToX`/`xToIndex`, zoom keeps the anchor, clamp limits, gap detection, session breaks.
- Done when: `core` imports nothing outside itself and compiles with `lib: ["ES2023"]` only (no DOM types), checked by a second `tsconfig`.

### Phase 2 — Renderer, model, host, API (15:35–16:25, ~50 min)

- `lib/core/model.ts`; `lib/render/renderer.ts` from the draw methods of `chart.ts`, typed against `Painter`; `drawNow()`.
- `lib/dom/host.ts`, `gestures.ts`, `disposables.ts` from `ChartPane.tsx:63-255`, plus pinch, long press and double tap.
- `lib/index.ts`: `createChart` and the types of §4.2.
- Fixes: complete `destroy()`, synchronous draw on resize, monotonic axis width.
- Done when: a 20-line vanilla page shows history, takes `pushTick`, pans, zooms and destroys.

### Phase 3 — Vanilla demo, React removed (16:25–17:05, ~40 min)

- `demo/main.ts`, `toolbar.ts`, `menu.ts`; `demo/feed/*` from `data/socket.ts`, `hub.ts`, `tiles.ts`, `protocol.ts` (view and agent messages removed from the client).
- Delete `ui/*.tsx`, `main.tsx`; drop `react`, `react-dom`, `@types/react*`, `@vitejs/plugin-react`; `tsconfig.json` without `jsx`; `vite.config.ts` without plugins, with `harness.html` as a second entry.
- `deploy/build.sh` must still produce the embedded build.
- **Checkpoint 17:05 — minimum submission:** library with layers and API, vanilla demo, clean `destroy()`. **Deploy 1** here (needs the key and the user's word, §10).

### Phase 4 — Harness, examples, library build (17:05–17:40, ~35 min)

- `harness/` as in §4.7; `examples/vanilla.html`, `examples/twelvedata.html`; `lib/adapters/twelvedata.ts` with tests on the documented JSON.
- `npm run build:lib`.
- Done when: the invariant line holds under chaos, and the leak panel returns to the baseline after 100 create and destroy cycles.

### Phase 5 — Honest data and touch (17:40–18:15, ~35 min)

- Draw gap seams, the integrity lane and the legend text; `setConnection`; counters in the demo footer; Chaos on the real feed.
- Server: REST backfill after an upstream reconnect (§4.9).
- Touch check on a real phone: pan, pinch, long-press inspect, rotation.

### Phase 6 — Documents, public repository, final deploy (18:15–18:50, ~35 min)

- `README.md`: what it is, quick start in three contexts (script tag, TypeScript, embedded view), API, layer diagram, update rules, porting notes for Flutter, data hygiene, what was left out.
- `DECISIONS.md`: research table (TradingView, Lightweight Charts, Highcharts Stock, amCharts, ECharts, uPlot, D3: what works, where users hit friction), every choice with what was tried and rejected, measurements. Verify each claim about another tool against its documentation before writing it.
- Public repository (L8), final deploy, real-feed check.

### Phase 7 — Freeze buffer (18:50–19:12)

- Final checks, push, video outline, transcripts.
- Stretch, only with time left: trim the agent packages from the public repository; a 20-line React example that proves the library is not tied to a framework.

### Cut order if late

Drop from the bottom first: agent trim and React example; type declarations; `examples/twelvedata.html`; server REST backfill; the integrity lane (keep seams and counters); `maxBars` trimming. Never cut: Phases 1–3, the leak panel, README and DECISIONS.

### Parallel thread (optional)

The peer session `twelvedatahackathon-b1` is idle. The contract between threads is §4.2 and §4.3. It can own, without touching the main thread's files:

- `lib/core/ticks.ts` with tests, `lib/adapters/twelvedata.ts` with tests;
- `harness/generator.ts`, `reference.ts`, `leaks.ts`;
- the server backfill (§4.9);
- research checks and drafts of `README.md` and `DECISIONS.md`.

The main thread owns `chart.ts` and its split, `lib/dom`, the demo and the build configuration.

## 7. Testing

- **Unit (vitest, node):** `core` only: tick rules, upsert and merge, duplicates, gaps and session breaks, aggregation against `testdata/aggregation/ladder.json`, indicators against `testdata/indicators`, scale round trips, zoom anchor, semantic-zoom hysteresis.
- **Layer rule:** `core` compiles without DOM types; the demo imports only `lib/index.ts` (a test greps the imports).
- **Harness in headless Chrome** (`bb browser-automation`): invariant line under chaos; leak panel after 100 cycles; resize storm with no blank frame; timeframe switches during a burst; `?bench=1` numbers against the earlier 60 fps on `SYNTH:FIREHOSE`.
- **Server:** `go vet ./...`, `go test -race ./...`.
- **By hand:** a real phone (Safari on iOS, Chrome on Android) for pan, pinch, long press and rotation; Safari on desktop; the vanilla example opened from `file://`; an `<iframe>` embed.
- **Production:** `deploy/health.sh`, the real Twelve Data feed for 10 minutes, a forced upstream reconnect.

## 8. Risks

- The split of `chart.ts` breaks drawing — medium / high — move formulas unchanged, keep the layer and dirty-flag structure, compare screenshots of `SYNTH:WALK` before and after each step; commit per step.
- Five hours do not fit seven phases — high / high — the 17:05 checkpoint is a complete submission; the cut order is fixed above; the parallel thread takes independent files.
- Two sessions edit one tree — medium / medium — file ownership above; check `ListAgents` and recent mtimes before editing; re-read before each edit.
- The Twelve Data key allows one connection — medium / high — only production connects (D5); start the recorder first; the harness and examples need no key of ours.
- The real feed differs from the documentation (fields, heartbeat, volume) — medium / medium — the adapter's tests use recorded frames as soon as the recorder has them.
- Touch behaves differently on iOS Safari — medium / medium — Pointer Events with `touch-action: none`; test on a phone in Phase 5, not at 19:00.
- A claim about another tool is wrong — medium / medium — verify against documentation in Phase 6; state only what was checked or measured.
- Publishing leaks infrastructure details or secrets — medium / high — L8; scan the export for addresses and key patterns before the push.

## 9. Open questions

Answered by the user on 2026-12-13 at 14:35:

- **Q1.** L1–L10 confirmed.
- **Q2.** The Twelve Data key arrived. It goes into **`.env.prod`** (ignored by git, mode 600) through the BB `secrets` skill, next to `TD_SYMBOLS`; push it with `deploy/env-push.sh --file .env.prod`. `.env` is left alone: it is not in `KEY=VALUE` form, so `env-push.sh` would stop on it, and it holds another token that was printed into a session on 2026-12-13 and must be rotated.
- **Q3.** A fresh public repository (L8).
- **Q4.** The parallel thread takes the list in §6.
- **Q5.** `TD_SYMBOLS=BTC/USD,ETH/USD`.
- **Q6.** The preparation sessions of 11–12 December do not go into the transcripts zip. **Changed by the user at 15:50:** they do go in, because they hold the first round of research (TradingView and Lightweight Charts measurements); collect with `--since "2026-12-11 00:00"`. A second round of research covers what the first did not (`prompts/research-gaps.md`).

## 10. Rollout

Each step that leaves this machine needs the user's word.

1. **Key and recorder (as soon as the key is in `.env.prod`):** `deploy/env-push.sh --file .env.prod`, then the first deploy starts the recorder (D5).
2. **Deploy 1 at the 17:05 checkpoint, final deploy in Phase 6:**

   ```bash
   deploy/build.sh
   deploy/deploy.sh
   deploy/health.sh --ws
   ```

   Rollback: `deploy/rollback.sh`.
3. **Public repository (Phase 6).** For a fresh one: export the selected paths into a new directory, scan it, create the repository, push.

   ```bash
   grep -rnE '<private-address-prefixes>|sk-ant-|apikey=' <export-dir>
   gh repo create <name> --public --source <export-dir> --push
   ```

4. **Transcripts (by 19:12, the user):** copy the task sessions from `~/.claude/projects/-Users-dkovalev-Documents-work-React-TwelveDataHackathon/` into `ai-transcripts/` as `claude-code-N.jsonl`, replace secrets with `REDACTED`, zip, upload.

   ```bash
   grep -rnE "apikey|api_key|Bearer|token|sk-ant-" ai-transcripts/
   ```

5. **Video (19:12–20:12):** two minutes: the vanilla example (10 s), live feed with pan, pinch and crosshair (25 s), semantic zoom against the measured TradingView switch (25 s), chaos with the invariant line and honest-data marks (35 s), the leak panel (15 s), layers and the Flutter path (10 s).
6. **After the event:** production stays up for a week.

## 11. Implementation status

**2026-12-13, 15:30:** deployed `db04d4e` (15:24) and `9e66b17` (15:30).

- The server's startup backfill (`a322d4d`, parallel thread) closed the gap at the live edge: at 15:24:46 the BTC/USD 1m snapshot missed 15:23; at 15:25:40 neither BTC/USD nor ETH/USD had a gap.
- Checked on production (headless Chrome): the harness with 20 % duplicates and an 8 s reorder window, "Invariant holds: 180 bars equal the reference"; "Create and destroy 100 charts" back at baseline; both examples load; no console errors.
- `REPLAY:*` symbols are listed only with `?replay=1` or when the URL names one (`9e66b17`): right after a restart the newest recording is a few minutes long.
- The public repository was updated twice (`1441643`, `75a9e46` there), each time from a fresh export and scan.

**2026-12-13, 15:25:** deployed and published.

- **Deploy** (user's word at 15:15): `deploy/env-push.sh --file .env.prod` (the server's env now has `TWELVE_DATA_API_KEY`, `TD_SYMBOLS`), then `deploy/deploy.sh`: version `2ecfbfc` on both entrances in 4.8 s. Upstream connected, BTC/USD and ETH/USD subscribed, about one tick a second each; Twelve Data sends no volume for them. Checked in headless Chrome against production: live chart, attribution in the pane and the footer, timeframe switches 1m → W and semantic zoom on real history, no console errors.
- **Public repository** (user's word at 15:15, name `leanchart`): https://github.com/dmitrikovalev/leanchart, created from `tools/export-public.sh` at `60befe5` (141 files, `--check` passed: install, typecheck, 102 tests, build, go vet, go test; the scan found only `apikey` as a parameter name). Commits there use the GitHub noreply address. The working copy is `../leanchart`; updates are a new export synced into it, a commit and a push.
- **Found on the live feed and fixed** (not deployed yet):
  - a data-gap seam at the live edge after a server start: the REST seed did not yet hold the minute that had just closed, and the server backfilled only on an upstream reconnect (server, parallel thread, in progress);
  - a false "revised" bar after a timeframe switch: the demo asked for older history for the derived bars before the snapshot arrived, and the cached page overwrote fresh bars (`a29ed1e`);
  - the footer's update rate over 250 ms showed 0 or 4 updates/s on a one-tick-a-second market (`c8d0ba3`); its counters lagged because a repeated update draws no frame (`a29ed1e`); "duplicates" reads "repeats" there, since on a live market they are mostly ticks that did not change the bar.
- **Also since 15:20:** the millisecond guard for column input (`f9d8e72`), keyboard pan and zoom on the focused chart (`e51ad8b`), the legend wraps and the toolbar scrolls on phones (`238c012`), the harness stacks on phones (`5ea7114`, parallel thread), `tools/collect-transcripts.py` (not exported), `docs/demo-video.md` (not exported).

**2026-12-13, 15:20:** Phases 1–4 done; Phase 5 done except the checks on a real phone and in Safari; Phase 6 partly done. Commits up to `630affb` on `main`. Nothing deployed, no public repository.

Since 15:00:
- **Harness page** (`web/harness.html`, `web/src/harness/main.ts`, `probe.ts`; parallel thread, `7fa9357`, `7451089`): live chaos (duplicates, reordering, drops, an outage with a backfill) into the public API, the invariant against a reference, and the leak panel. The invariant held for per-tick volume and no volume; with `dayVolume` the reconnect bucket may differ by one tick's increment (stated limit). 100 create/destroy cycles returned every probe count to its baseline.
- **Examples** (`web/public/examples/vanilla.html`, `twelvedata.html`; `abcf93b`), the Twelve Data adapter (`web/src/lib/adapters/twelvedata.ts`, `e1b9eda`), exported as `LeanChart.twelveData` (`c3b6871`). The build copies the library bundles to `/lib/`.
- **Server** (`8cb77d6`): REST backfill of an upstream outage, sent to clients as late bars; open from the earliest tick, as in the library.
- **Core** (`93e941f`, `c01b0a6`): a history merge flags what it adds after the last bar, and the forming bar it completes, as backfilled; the list of push times is bounded.
- **Demo** (`bef9af3`, `630affb`): a synthetic series is replaced, not merged, after a real disconnect (the server generates it anew); the price and the lamp freeze during a simulated outage.
- **Public export** (`5d34e42`, parallel thread): `build.sh` at the root, `tools/export-public.sh` (paths at HEAD, a scan for private details, `--check` builds and tests the export). Dry run: 141 files, all checks pass.
- **Drafts:** `README.md`, `DECISIONS.md` (`e24d576`, parallel thread), with the research on Lightweight Charts, Highcharts Stock, amCharts 5, ECharts, uPlot and D3 from their documentation.

**Measured on the final build** (headless Chrome, local server, synthetic feed):
- `setTimeframe()`: 0.1–1.3 ms synchronous; the new bars are drawn in the next animation frame.
- `SYNTH:FIREHOSE` with four indicators at 1440×900, ratio 2, 10 s: 60 fps, frame interval p99 18.8 ms, draw p50 0.3 / p99 1.3 ms, push-to-pixel p50 9.3 / p99 18.1 ms. First bar 69 ms after navigation start.
- Embedding: inside an `<iframe>`; in a container that starts `display: none` (drawn once shown); a resize storm of 60 frames gave 0 blank frames; after `destroy()` the container is empty.
- Touch (CDP touch events): one-finger pan with fling, pinch, long-press inspect without panning, double-tap reset.
- Simulated outage (75 s): stale palette and the "Reconnecting" label during it; afterwards live, 1 bar backfilled, 1 reconnect, no gap. A real server restart: the demo reconnects and replaces the synthetic series.

**2026-12-13, 15:00:** Phases 1–3 done, commits `0853c46` … `8f74492` on `main`. Phase 4 partly done (parallel thread). Phases 5–7 not started, except the drawing of the honest-data marks, which landed with the renderer. Nothing is deployed.

### Files

- **Core** (`web/src/lib/core`, compiles without DOM types: `tsconfig.core.json`): `types.ts`, `timeframe.ts` (from `data/market.ts`), `bars.ts` (from `data/series.ts`; flags, merge, gaps, duplicates), `ticks.ts` (parallel thread, port of `market.Series.Apply`), `timescale.ts`, `pricescale.ts`, `timeaxis.ts`, `indicators.ts` (moved), `model.ts`.
- **Render** (`web/src/lib/render`): `painter.ts` (the `Painter`, `Surface`, `Layers` interfaces), `renderer.ts` (the draw code of the old `engine/chart.ts`, plus gap seams, the integrity lane, legend notes, the stale label, the empty state), `format.ts`, `stats.ts`, `theme.ts` (built-in dark and light themes).
- **DOM** (`web/src/lib/dom`): `host.ts`, `gestures.ts`, `disposables.ts`.
- **API** (`web/src/lib/index.ts`): `createChart`, `ChartApi`.
- **Demo** (`web/index.html`, `web/src/demo`): `main.ts`, `chaos.ts`, `bench.ts`, `feed/` (`feed.ts` new; `socket.ts`, `protocol.ts`, `tiles.ts` moved from `data/`).
- **Harness** (`web/src/harness`, parallel thread): `generator.ts`, `reference.ts`, `chaos.ts`, `leaks.ts` with tests; the page is in progress.
- **Build:** `web/package.json` without React; `vite.config.ts` without plugins, two pages; `vite.lib.config.ts`, `tsconfig.lib.json` (`npm run build:lib`: ESM 67 KB, IIFE 52 KB, 18 KB gzipped, type declarations).
- **Removed:** `web/src/ui`, `web/src/engine`, `web/src/data`, `web/src/main.tsx`.
- **Tests:** 100 in vitest (11 files).

**Checked in headless Chrome against a local server without keys (synthetic feed):** history, live bars, fixed timeframe switches, older history on pan, semantic zoom from 5m to 1W and back, duplicates (counted and ignored), both themes, no console errors. On the library's smoke page (`web/examples/dev.html`, ticks): a gap seam, a late tick (revised, out of order), derived 5m.

### Deviations from the plan above

- **Agent annotations and the "agent is reading" band are not in the new renderer.** They belonged to the frozen agent feature (L7); the server still has the API.
- **API additions to §4.2:** `setHistory(…, { keepOlder, lastIsForming })`, `setAutoTimeframe`, `setOptions`, `clear`, `showRange`, `stats`, `resetStats`, the `timeframes` option (which timeframes the host can serve), `debug: true` with `debugBars()` for the harness, the `zoomLimit` event. A time above 1e11 is read as milliseconds.
- **Demo chaos has no reordering.** Our server sends whole bars over one ordered connection and a bar has no sequence number, so a reordered copy cannot be told from a newer one; the harness shows out-of-order handling on ticks.
- **The key is in `.env.prod`,** not `.env` (§9 Q2).
- **Push-to-pixel replaces tick-to-pixel** in the HUD and `window.__bench`: the library measures from `pushTick`/`pushBar` to the frame; the network part is the host's to add.

### Known differences, by design

- A history merge does not count overlapping bars as duplicates; only the live stream does.
- Without host data for a timeframe the chart shows bars aggregated from finer data and says so in the `timeframe` event (`derived: true`).
- The library binds no keys and nothing on `window` (L10).

### Rollout (operator)

Waiting for the user's word: `deploy/env-push.sh --file .env.prod`, then `deploy/build.sh`, `deploy/deploy.sh`, `deploy/health.sh --ws`.

### Not done

- **Next deploy and repository update:** the fixes above with the server's first-connect backfill.
- README and DECISIONS: final numbers and `TODO(verify)` marks (parallel thread).
- Not verified: Safari, a real phone, a 120 Hz display.
- The video (19:12–20:12) and the transcripts zip (by 19:12) are the user's.
