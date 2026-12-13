# Decisions

> Claims about other tools are quoted or paraphrased from their documentation, read on 2026-12-13 at the pages linked next to each claim. Where the documentation did not answer, this file says so instead of guessing.

The task asked for a lean charting library, written from scratch, that survives a real feed (reconnects, duplicates, out-of-order updates, missing intervals), has a clean API with a clean `destroy()`, keeps state, math and rendering apart so the core ports to Flutter, and adds at least two capabilities that are missing or awkward in tools like TradingView. Third-party charting libraries were not allowed. This file is why we built what we built, and what we tried and dropped.

## 1. Research: what the tools do

Two rounds, in this order: round 1 (Fri–Sat, before the task text) measured TradingView and Lightweight Charts for the task we expected; round 2 (after the task text) read the documentation of every tool the task names and then ran the same checks on five libraries side by side. The full write-up, with friction evidence, the comparison table and the raw numbers, is [docs/research.md](docs/research.md).

### TradingView (the web app)

Measured by us on 2026-12-11 in headless Chrome (MacBook, 1440×900 at DPR 2, cold cache), `BINANCE:BTCUSDT` 1m, anonymous user. Scripts in `tools/bench/`, method and caveats in `docs/plans/realtime-charts-plan.md` §2.3–2.4.

| What | Measured |
|---|---|
| Candles visible after navigation | 1.6–1.9 s (3 runs) |
| JavaScript transferred | 5.7 MB in 369 files, ~760 requests |
| Wheel zoom-out and drag pan into history | one 217 ms frame |
| Chart update interval while streaming | median 1.1 s (anonymous user; paid accounts not checked) |
| Timeframe switch, Enter to new candles | 265–491 ms, median ~300 ms; a server round trip on every switch, repeats included; the old timeframe stays on screen until the data arrives |

Caveats: few runs, one network, and TradingView is a whole application, not a bare chart.

### Lightweight Charts (TradingView's open-source library, 5.4)

- **Live updates go to the end only.** `update()` "Adds new data item to the existing set (or updates the latest item if times of the passed/latest items are equal)", and "Time of the new item must be greater or equal to the latest existing time point." Since 5.0 a `historicalUpdate` flag "allows updating an existing data point that is not the latest bar", and the docs warn it "will be slower than updating the most recent data point". The 4.2 docs have no such flag. The docs do not say what happens to an older bar without the flag. ([ISeriesApi, 5.4](https://tradingview.github.io/lightweight-charts/docs/api/interfaces/ISeriesApi#update), [4.2](https://tradingview.github.io/lightweight-charts/docs/4.2/api/interfaces/ISeriesApi#update))
- **One slot per data point.** "The library allocates specific width for each data point", and positions are "logical indices" ([time scale](https://tradingview.github.io/lightweight-charts/docs/time-scale)). The docs do not say in so many words that a missing interval takes no space; that follows from the slot model and is our reading. A gap is shown by adding "whitespace" items, "a data point without a value" ([WhitespaceData](https://tradingview.github.io/lightweight-charts/docs/api/interfaces/WhitespaceData)).
- **No aggregation into coarser timeframes** in the pages we checked (ISeriesApi for 5.4, 5.0 and 4.2; time scale; WhitespaceData). The host must supply every timeframe.

### Highcharts Stock

- **Grouping by pixel width, on by default for candles.** "Data grouping is enabled by default in Highcharts Stock … for the series types listed below", including `candlestick` and `ohlc` ([guide](https://www.highcharts.com/docs/stock/data-grouping)). Grouping is "done based on the pixel width of the horizontal axis"; `groupPixelWidth` is "The approximate pixel width of each group" ([API](https://api.highcharts.com/highstock/plotOptions.series.dataGrouping.groupPixelWidth)).
- **Units** are a list of allowed intervals; the default includes minutes 1, 2, 5, 10, 15, 30; hours 1, 2, 3, 4, 6, 8, 12; day; week; months 1, 3, 6 ([units](https://api.highcharts.com/highstock/series.line.dataGrouping.units)). The exact rule for picking a unit from the pixel width is not documented beyond groups "more or less two pixels wide".
- **OHLC approximation:** "For OHLC and candlestick series the approximation is "ohlc" by default, which finds the open, high, low and close values within all the grouped data" ([approximation](https://api.highcharts.com/highstock/plotOptions.series.dataGrouping.approximation)).
- **Only the visible range is grouped by default** (`groupAll: false`), and the guide warns that points outside it "might have an impact on the values of the visible groups" ([guide](https://www.highcharts.com/docs/stock/data-grouping)).
- Not documented: how an incomplete last group is shown, and how gaps are treated.

### amCharts 5

- **Grouping is off by default** (`groupData` default `false`) and, when on, starts when the number of intervals in view is above `groupCount` (500 by default): "Please note that this is number of intervals, not actual data items." The default intervals are minute 1 and 10, hour, day, week, month, year ([DateAxis guide](https://docs.amcharts.com/v5/charts/xy-chart/axes/date-axis/), [reference](https://docs.amcharts.com/v5/reference/dateaxis/)).
- **Aggregation is configured per field** (`valueYGrouped`, `openValueYGrouped`, …) with "open", "close", "low", "high", "average", "sum", "extreme". By default the group takes the last item's value and the first item's open ([guide](https://docs.amcharts.com/v5/charts/xy-chart/axes/date-axis/)).

### Apache ECharts

- **Candlestick has rendering optimisations, not aggregation:** `large` ("optimization of large-scale data", default on, at the cost that "the style of single data item can't be customized"), `largeThreshold` 600, `progressive` rendering ([option.series-candlestick](https://echarts.apache.org/en/llms-documents/option-parts/option.series-candlestick.md), read in part). We found no option that groups candles into coarser time buckets.
- **Zoom filters, it does not resample:** `dataZoom` works "through data filtering"; with `filterMode: 'filter'` data outside the window is "filtered out" ([option.dataZoom-inside](https://echarts.apache.org/en/llms-documents/option-parts/option.dataZoom-inside.md)).
- Line series have a `sampling` option (downsampling such as LTTB). We read it through a summary of the option page only, so we do not quote it.

### uPlot

- Small and fast by its own account: "A small (~50 KB min…), fast chart for time series, lines, areas, ohlc & bars", "you can live-stream data with uPlot at 60fps, though it may begin to struggle beyond 100k in-view points" ([README](https://github.com/leeoniya/uPlot)).
- **No aggregation by design:** "No general-purpose data parsing, aggregation, or statistical processing." ([README](https://github.com/leeoniya/uPlot))
- **Gaps are explicit:** a value can be "`null` for explicit gaps, or `undefined` for missing samples", and `distr: 2` (an indexed x scale) is "useful when you'd like to squash periods with no data, such as weekends" ([docs](https://github.com/leeoniya/uPlot/tree/master/docs)).
- Whether candlesticks are built in or come from demos is not stated in the pages we read.

### D3

"D3 is not a charting library in the traditional sense. It has no concept of “charts”" — "a low-level toolbox" ([What is D3?](https://d3js.org/what-is-d3)). Not a model to copy, but the reason our core keeps scales and data structures explicit: they are the part that ports.

### What this told us

- **Aggregation exists where it is generic and pixel-driven** (Highcharts groups to a pixel width, amCharts to a count of intervals) **or not at all** (Lightweight Charts, uPlot, ECharts' candlesticks). TradingView switches timeframes on the server, ~300 ms each time. Nobody in this list follows the zoom along a trading ladder with calendar weeks and months, keeps a live forming bar on every level, and lets the host replace client-made bars with authoritative ones.
- **Live feeds are assumed to be clean.** Lightweight Charts' `update()` is built for appending to the end (older bars need an opt-in flag since 5.0); none of the documentation we read describes how a chart should show a bar that changed after it closed, a bar filled in after a reconnect, or a missing interval in a 24/7 market. Gaps are either squashed (one slot per point) or left to the host (whitespace items, `null`).
- **Measured side by side** ([docs/research.md](docs/research.md) §4): an older bar through the live call throws in Lightweight Charts, lands after the last point in ECharts and uPlot, and is placed in order only by Highcharts; none of them marks it. An exact duplicate becomes a second point in three of the four. After 100 create/destroy cycles, Highcharts Stock left two listeners per chart on `document`; the others left nothing on the page.
- **Users feel it:** a community script on TradingView exists only to find missing bars, and TradingView's datafeed documentation says a period without bars "leaves a gap on the chart" (links in docs/research.md §2).
- **The friction is where data meets time:** timeframe switches that wait on a server, and a picture that silently differs from what the feed delivered. That is where we put our two capabilities.

## 2. The two capabilities

### Semantic zoom

The timeframe follows the zoom along 1m … 1M (calendar weeks from Monday, calendar months), switching from bars already loaded, with the view anchored where you were looking. Hysteresis: up below 4 px per bar, down only when the finer timeframe would have at least 6 px, so it does not flicker at a threshold. Each timeframe keeps its own forming bar fed by the same ticks. Derived bars are announced (`timeframe` event, `derived: true`) so the host can send authoritative ones.

- **Tried and kept:** local aggregation, exact over the loaded range; the first, partial bucket is dropped rather than shown wrong.
- **Rejected:** pixel-width grouping (Highcharts' approach). A trader reads "5m", not "about two pixels"; a group that spans a session boundary or half a week is not a bar anyone trades on.
- **Planned and dropped:** a 150 ms cross-fade between levels (in our first plan). It would look good, but it costs a frame budget we would rather spend on staying at one frame per update, and we ran out of time to build it well.
- **Measured** on the library (headless Chrome, local, 3000 1m bars): `setTimeframe()` takes 0.1–1.3 ms and the new bars are drawn in the next animation frame; TradingView 265–491 ms with a server round trip every time.

### Honest data

The chart shows what it knows about its own data instead of a clean-looking picture:
- a missing interval is a seam on the chart with a mark on the time axis, named in the legend (not squashed, not filled with flat bars);
- bars revised after they closed and bars backfilled after a reconnect are marked;
- the stale state turns the chart grey;
- counters for duplicates, out-of-order ticks, dropped late ticks, gaps, revisions, backfills and reconnects (`chart.integrity()`).

- **Rejected:** a time-proportional axis. Honest for crypto, but nights and weekends of equities would take most of the width, and every scale formula would change. A slot per bar plus a visible seam keeps both.
- **Rejected:** flat filler bars in gaps: they invent prices.

## 3. Update rules, and what the tests changed

The rules are in `web/src/lib/core/ticks.ts` (ticks) and the bar store (bars), ported from the server's Go code and tested on the same cases (`server/internal/market/series.go`).

- **Close from the latest tick, open from the earliest.** We started with the server's rule set, where only the close looked at time and the open was the first tick to arrive. The harness (`web/src/harness/`) found it: with reordering, the reference built from the clean stream disagreed on `open`. Both the TypeScript and the Go code now take the open from the earliest tick; a bar loaded from the host keeps the host's open.
- **Late ticks revise the last 2 closed bars, older ones are dropped and counted.** Two bars cover a Twelve Data feed (whole-second stamps, ~1 event per second per symbol) with margin; more would let a delayed message rewrite history the user has already read. The harness shows the trade-off: a 200 s reorder window on 1m bars breaks the invariant, and the counter says how many ticks it cost.
- **Duplicates:** a tick equal to the last applied one (time, price, volume, day volume) is ignored; a bar equal to the stored one is counted and not redrawn. On the live feed the counter climbed far faster than any re-delivery could explain: our server sends the forming bar on every tick, and a tick that leaves the bar as it was arrives as an equal bar. The library cannot tell the two apart, so the demo's footer says "repeats ignored" rather than "duplicates".
- **Day volume** (Twelve Data's `day_volume`, a running session total): the bar adds the rise over the highest total seen. We first took the delta from the previous reading; a replayed or late message then reset the base and the next tick counted volume twice. With the high-water mark a replay adds nothing; a fall on a later UTC day starts a new session.
- **Stated limits, because no client can know:** with whole-second stamps and no event id, two identical trades in one second look like a replay, and the order of ticks inside one second is their arrival order; with day volume, out-of-order delivery across a bar boundary can move volume to the later bar (the total is kept), and after a backfill the first total is the new base.
- **A false "revised" on the live feed, and what it was.** The demo marked a BTC/USD bar as revised that nobody had revised. Until the server's snapshot for a timeframe arrived, the chart drew bars derived from a finer timeframe, whose first bar is recent, and asked for history before it. That page overlapped the snapshot, and its cached bars overwrote fresher ones, which the chart rightly marked. The demo now asks for older history only after the snapshot is in. The mark showed a bug in the host, not in the market, which is what it is for.
- **Reconnects:** the host marks the connection, then sends the outage window with `mergeHistory`. Our server does it for its clients: when the upstream Twelve Data socket comes back it requests `time_series` for the silent window (one credit per symbol, within the key's per-minute budget) and sends the bars as late bars, so gaps close on every open chart. REST publishes a minute some seconds after it closes: at startup our first live tick came a minute after the newest bar REST had, and the minute between was missing. So the server fetches the last silent minutes again 75 s after they close, after a reconnect and after startup alike.

## 4. Architecture and portability

- **Three layers.** `core` is pure TypeScript: data, update rules, scale math, view state, no DOM, no canvas, no clock (the caller passes the time). `render` draws through `Painter` (`web/src/lib/render/painter.ts`), the small subset of Canvas2D it uses, so the compiler proves it uses nothing else. `dom` is the only browser code: canvases, gestures, size, pixel ratio, frames, timers.
- **Rejected:** a display list (core emits primitives, a backend replays them). The cleanest port, but it meant rewriting ~900 lines of drawing and allocating every frame.
- **Rejected:** wrapping our previous chart class as it was. It mixed view state, scale math and drawing in one 1,476-line file.
- **React removed.** Our first build had a React shell; the task says no heavy frontend framework, so the library and the demo are plain TypeScript.
- **No global keys or listeners.** An embedded chart must not take keys from the page around it. The chart's own keys work only while it has focus: its root is one focusable element (role `application`, described as a chart, the keys in its accessible name), and ←/→ pan, ↑/↓ or +/− zoom, End goes to the live bar, Home resets the view. Page shortcuts, such as A for semantic zoom, live in the demo.

## 5. Cleanup

Every listener, observer, media query, timer and frame request goes through one registry; `destroy()` releases them all, removes the canvases and drops the data. The harness wraps the browser APIs before the library loads and creates and destroys 100 charts: in headless Chrome every count returned to its baseline (2026-12-13, 15:00, the library build). A resize storm (the container's width changed every frame for 60 frames) showed no blank frame, and a chart created in a hidden container draws once shown.

## 6. Data hygiene

Series live in private fields; nothing goes to globals, `data-` attributes or hidden DOM; only the visible range is drawn. What cannot be protected: anything sent to a browser can be read by its user. The Twelve Data key stays on our server; the example that takes a visitor's own key says so.

## 7. Left out

- **A Worker renderer.** Built into our plan from the start, dropped today: on the main thread the library draws a frame in 1.3 ms p99 with ~1000 ticks a second upstream and four indicators (60 fps, headless Chrome), and a Worker adds an asynchronous boundary to every API call.
- **The agent API** (MCP and REST tools that let an AI read and annotate the chart) and a built-in chat. Built before the task was known; not what the task judges, so it stays on the server and out of the library and its story.
- **Drawing tools, scripting, multi-chart layouts, multiple windows.** Each is a product of its own; the time went into the update rules and the cleanup.
