# Research

How we studied the tools the task names, in what order, and what it changed. Claims about other tools link to their source; "measured" means we ran it ourselves (scripts and raw results in `tools/bench/`, kept out of the public repository; the numbers are below).

## 1. Method and dates

Our research came in two rounds, and the order matters for reading it honestly.

- **Round 1, Fri–Sat 2026-12-11/12, before the task text.** The event page announced a charting task "with TradingView as the bar", so we measured the TradingView web app and Lightweight Charts in headless Chrome: load, JavaScript weight, streaming CPU, zoom and pan frames, the chart's update interval, the timeframe switch. This was done for the task we expected (a charting app), not for the task that was released; its numbers still stand, and they are in [DECISIONS.md](../DECISIONS.md) §1.
- **Round 2a, 2026-12-13 after 12:30, documentation.** Once the task text was out: Lightweight Charts, Highcharts Stock, amCharts 5, ECharts, uPlot and D3 on the questions the task grades (live updates, missing intervals, aggregation). Also in DECISIONS.md §1.
- **Round 2b, 2026-12-13 16:00–16:30, this file.** What rounds 1 and 2a did not cover: evidence of user friction, a side-by-side table on the task's own checklist, empirical checks where the documentation is silent, and the Flutter landscape.

Limits: one browser (headless Chrome 158), one run of each empirical check, documentation read on one day. Our search of forums and Reddit for friction was thin; we cite only what we could link and quote.

## 2. Where users hit friction

| Evidence | What it shows | Our answer |
|---|---|---|
| TradingView Charting Library, datafeed issues: "If the datafeed provides no bars for a certain period, the library leaves a gap on the chart." The documented fix is `has_empty_bars` (filled bars). ([docs](https://www.tradingview.com/charting-library-docs/latest/connecting_data/Datafeed-Issues/)) | A missing period becomes either a gap or filler bars; the user is not told which. | A seam, an axis notch and a legend line at every missing interval; no filler bars (they invent prices). |
| A community script on TradingView, Lost Bar Locator: it "helps you locate missing data on your chart" by "looking for consecutive bars that have a delta time greater than the current interval". ([scripts](https://www.tradingview.com/scripts/missing/)) | Users write their own detectors for missing bars. | Built in: `integrity().gaps`, drawn on the chart. |
| Same TradingView page: "You update only the last bar on a chart or add a new one using the subsсribeBars method." ([docs](https://www.tradingview.com/charting-library-docs/latest/connecting_data/Datafeed-Issues/)) | A late correction of an older bar has no live path. | `pushBar`/`pushTick` revise the last closed bars and mark them; `mergeHistory` backfills and marks. |
| Same page: "The library may mutate the values of some Bar objects that you provide. You can make a copy of your data to avoid potential issues." | The host's data is not safe inside the chart. | We copy into our own columns and never write to the host's objects. |
| Lightweight Charts discussion #1341, a user loading older bars while streaming: "inserting a new bar that is older than the last bar in the series is not possible." The maintainer's advice: keep your own copy of all the data and re-send it with `setData`. ([discussion](https://github.com/tradingview/lightweight-charts/discussions/1341)) | Out-of-order and history-plus-live is left to the host. | Merge by open time inside the chart, idempotent; the host never re-sends everything. |
| Lightweight Charts `update()`: "Time of the new item must be greater or equal to the latest existing time point." ([API](https://tradingview.github.io/lightweight-charts/docs/api/interfaces/ISeriesApi)) Measured: an older bar throws `Cannot update oldest data` (§4). | The common live API rejects the most common feed fault. | Same as above. |
| TradingView support, "My chart/cursor is slow": the causes named are the browser's tabs and extensions. ([support](https://in.tradingview.com/support/solutions/43000501863)) | Speed is a known complaint. Our round 1 measured the timeframe switch at 265–491 ms with a server round trip every time. | Semantic zoom and instant switches from loaded data. |

**Friction we do not address:** drawing tools, alerts, several charts in one layout, saved layouts, scripting. They are real needs; they were not what the task graded, and each is a product of its own (DECISIONS.md §7).

## 3. The task's checklist, side by side

"doc" = from documentation (linked); "measured" = our run in §4; "—" = not documented and not measured.

| | Lightweight Charts 5 | Highcharts Stock 12 | amCharts 5 | ECharts 5 | uPlot 1.6 | LeanChart |
|---|---|---|---|---|---|---|
| Live update of an older bar | throws without `historicalUpdate` (measured; [doc](https://tradingview.github.io/lightweight-charts/docs/api/interfaces/ISeriesApi)) | `addPoint` inserts it in x order (measured) | — | `appendData` stores it after the last point (measured) | `setData` keeps it where given, no sorting (measured) | replaced in place, marked revised (measured) |
| Exact duplicate | accepted, no change in count (measured) | added as a second point (measured) | — | added as a second point (measured) | added as a second point (measured) | ignored and counted (measured) |
| Missing interval | squashed: one slot per bar (measured) | ordinal axis by default, squashed (doc, round 2a) | — | time axis: space; category axis: squashed (doc, round 2a) | time-proportional: space (measured); `distr: 2` squashes (doc) | one slot per bar plus a visible seam and counter (measured) |
| Timeframe change | host re-supplies data | pixel-width grouping (doc, round 2a) | `groupData` by interval count (doc, round 2a) | host re-supplies data | host re-supplies data | trading ladder from loaded data, semantic zoom |
| Cleanup call | `chart.remove()`: "Removes the chart object including all DOM elements." ([doc](https://tradingview.github.io/lightweight-charts/docs/api/interfaces/IChartApi#remove)) | `chart.destroy()`: "Remove the chart and purge memory." ([doc](https://api.highcharts.com/class-reference/Highcharts.Chart#destroy)) | `root.dispose()` (doc) | `dispose()`: "Disposes instance." ([doc](https://echarts.apache.org/en/llms-documents/api-parts/api.echartsInstance.md)) | `destroy()` (doc) | `destroy()` |
| Left after 100 create/destroy (measured) | nothing on the page; 24 listeners per chart stay on removed nodes | **2 listeners per chart on `document`** (`mouseup`, `touchend`) and 1 `ResizeObserver` target per chart | not measured | nothing | nothing on the page; 7 listeners per chart on removed nodes | nothing |
| Where the series can be read | `series.data()` returns copies ([doc](https://tradingview.github.io/lightweight-charts/docs/api/interfaces/ISeriesApi#data)) | global `Highcharts.charts`: "An array containing the current chart objects in the page." ([doc](https://api.highcharts.com/class-reference/Highcharts#.charts)) | global `am5.registry.rootElements` (doc) | `echarts.getInstanceByDom(el).getOption()` returns the data ([doc](https://echarts.apache.org/en/llms-documents/api-parts/api.echarts.md)) | `u.data` on the instance | nothing, unless the host opts into `debug: true` |
| Size, script build (measured, min / gzip) | 180 KB / 56 KB | 377 KB / 134 KB | 731 KB / 202 KB (`index.js` + `xy.js`) | 1031 KB / 334 KB (full build) | 50 KB / 22 KB | 56 KB / 19 KB |
| License | Apache-2.0 ([LICENSE](https://github.com/tradingview/lightweight-charts/blob/master/LICENSE)) | commercial; non-commercial use under separate terms ([license](https://shop.highcharts.com/license)) | commercial, per developer ([license](https://www.amcharts.com/licenses/amcharts-20250624/)) | Apache-2.0 ([LICENSE](https://github.com/apache/echarts/blob/master/LICENSE)) | MIT ([LICENSE](https://github.com/leeoniya/uPlot/blob/master/LICENSE)) | ours |

Notes on the table:
- Sizes are the builds we loaded, not tree-shaken bundles; ECharts and amCharts can be imported in parts.
- "Nothing on the page" means no listener left on `window`, `document` or a node still in the page, no timer, no animation frame and no observer. Listeners left on nodes that were removed from the page go away with those nodes.
- The Highcharts result is one run of a Stock chart (with its navigator) in headless Chrome; we did not check whether the listeners keep the destroyed charts in memory.

## 4. Empirical checks (measured)

Page: `tools/bench/research/compare.html` (private repository; it loads the libraries from a CDN, which our solution must not do). Raw output: `tools/bench/research/results-2026-12-13.json`. Versions: lightweight-charts 5.0.8, uPlot 1.6.31, ECharts 5.5.1, Highcharts Stock 12.1.2, LeanChart from production. Headless Chrome 158, 2026-12-13 16:03 Dubai time. Each library: 10 one-minute bars, then:

1. **An older bar through the live update call** (4 minutes before the last):
   - Lightweight Charts `series.update()`: throws `Cannot update oldest data, last time=…, new time=…`. With `historicalUpdate = true` it updates the bar.
   - Highcharts `addPoint`: accepted; the point ends up in x order (11 points).
   - ECharts `appendData`: accepted and stored after the last point (11 points).
   - uPlot `setData` with the point appended: kept where given; uPlot does not sort.
   - LeanChart `pushBar`: the bar is replaced in place, flagged revised, `integrity().revised` = 1.
2. **An exact duplicate of the last bar:** Lightweight Charts keeps 10 bars; Highcharts, ECharts and uPlot add a second point; LeanChart keeps 10 bars and counts it.
3. **A missing minute:** Lightweight Charts puts the bars on either side 6 px apart, the same as any two bars (squashed). uPlot puts them 116.7 px apart against 58.3 px for neighbours (space). LeanChart keeps one slot per bar, draws a seam and counts the gap.
4. **100 × create, data, destroy**, with the probe of our harness wrapped around the browser APIs before any library loaded: see the table in §3.

## 5. Flutter

Candlestick packages on pub.dev today include `candlesticks` (3.0.1; its example streams from an exchange API with timeframe selection, zoom and pan), `ohlcv_chart` (built on `CustomPainter`, its core derived from `k_chart`) and `market_chart` (candles, indicators, crosshair, zoom, live updates) ([candlesticks](https://pub.dev/packages/candlesticks), [ohlcv_chart](https://pub.dev/packages/ohlcv_chart), [market_chart](https://pub.dev/packages/market_chart)). We did not run them, and their pages do not say how they treat out-of-order updates, duplicates or missing intervals.

So the part of LeanChart worth porting is not the drawing, which every package has, but `core`: the update rules, the merge by open time, the integrity flags, the scales and the semantic-zoom ladder. It has no DOM and no clock, so it transliterates to Dart. `render` needs `Painter` over `dart:ui` `Canvas` and `TextPainter`; `dom` becomes a widget with a `CustomPainter` per layer, a `GestureDetector` and a `Ticker`.

## 6. What this changes

- **Keep** the two capabilities: users build their own gap detectors, and the documented live APIs reject or misplace the most common feed faults (§2, §4).
- **Keep** merge by open time and the flags: of the five libraries only Highcharts places an older point correctly, and none marks it.
- **Keep** "nothing bound on the page" and one cleanup registry: one of the five leaves listeners on `document` after its own cleanup call.
- **Keep** the size: the smallest script build of the five is uPlot at 22 KB gzipped; ours is 19 KB with candles, indicators and the update rules.
- **Add to "Left out"** (already there): drawing tools, alerts and layouts, with the friction they answer named in §2.
- **Change nothing** in the code because of this round; it came after the build, and it confirmed the choices rather than reversing them. That is stated as it happened.
