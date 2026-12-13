// Package insight describes a chart for agents, deterministically and
// without a model: layers 2 (structure) and 3 (summary) of plan §4.6, in the
// shape of the fixtures in testdata/insight.
//
// Rules (plan §4.6, D23), with the thresholds of Params:
//
//   - swings: a zigzag over highs and lows; a pivot is confirmed by a reversal
//     of ZigzagK·ATR(14) (1.5). The last, still moving pivot is kept too;
//   - levels: swing prices within ClusterK·ATR (0.5) form one level, added in
//     the order the swings were confirmed. A level of several touches sits
//     at their median moved to the roundest number within 0.1·ATR (46,498 →
//     46,500); strength grows with touches and decays with the bars since the
//     last one. Support is below the last price, resistance above;
//   - trend: the last two swing highs and lows (structure), the EMA 20 slope
//     and the close against EMA 20; "since" is the first lower high
//     (downtrend) or higher low (uptrend) of the current run;
//   - events, on closed bars only, against the levels known before the bar
//     (at least 2 touches):
//     breakout, a close beyond a level by more than BreakK·ATR (0.25);
//     false breakout, wick form, a bar beyond by more than BreakK·ATR that
//     closes back on its side; close form, a breakout followed by a close
//     back within FalseBars bars (3), which replaces the breakout;
//     volume spike, a z-score above SpikeZ (2.5) against the previous
//     SpikeWindow bars (20), population σ; without volume, a range spike, the
//     same rule over the true range;
//     divergence, RSI(14) against consecutive swing highs or lows;
//   - multi-timeframe: TrendOf per timeframe, MultiTimeframe and Align;
//   - summary: one sentence from a template.
//
// Indicators follow docs/indicators.md through package indicators. Every
// structural claim carries evidence with times and prices. Prices are
// rounded to the symbol's precision only in the output.
package insight
