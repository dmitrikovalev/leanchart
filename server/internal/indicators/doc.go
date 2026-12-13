// Package indicators computes the chart indicators on the server, which is
// authoritative for them (plan D3).
//
// The formulas follow docs/indicators.md exactly; each type cites its section:
//
//   - SMA, EMA, RMA: "Moving averages" (EMA and RMA are seeded with the SMA of
//     their first n defined inputs);
//   - RSI: "RSI(14)" (Wilder smoothing of gains and losses; 100 when there is
//     no loss, 0 when there is no gain);
//   - MACD: "MACD(12, 26, 9)" (the signal is seeded with the SMA of the first
//     9 defined MACD values);
//   - Bollinger: "Bollinger Bands(20, 2)" (population σ);
//   - ATR and TrueRange: "ATR(14)" (the first true range is h − l);
//   - VWAP: "VWAP (session)" (hlc3, reset at the session start);
//   - VolumeSMA: "Volume SMA(20)".
//
// Conventions ("General" in docs/indicators.md):
//
//   - float64 throughout, no rounding here;
//   - NaN means undefined (JSON null): before enough bars exist, and wherever
//     an input is undefined. A bar without volume has V = NaN
//     (market.NoVolume), so volume-based indicators are NaN, never zero;
//   - the source is the close unless stated otherwise.
//
// Every indicator has two forms that agree within 1e-9 on every bar:
//
//   - batch, the ...Series and ...Of functions, over a history slice. They
//     write into dst when it has the capacity, so a caller can reuse buffers;
//     dst must not overlap the input;
//   - incremental, the types. Close(bar) appends a closed bar and returns the
//     final value at it; Update(bar) returns the provisional value for the
//     forming bar from the state as of the last closed bar, without changing
//     that state, so it may be called on every tick. Both are O(1) (SMA and
//     Bollinger re-sum their window once every n bars, amortised O(1), to stop
//     rounding drift) and allocate nothing. Reset forgets all bars, for a
//     replay after a late tick changed a closed bar.
//
// Warm-up: recursive values (EMA, RMA and what is built on them) depend on the
// first bar. Run them over at least WarmupBars(n) bars before the first bar
// served ("General", warm-up rule).
package indicators

// WarmupBars is the number of bars a recursive indicator of period n needs
// before its values no longer depend on where the series started
// (docs/indicators.md, "General").
func WarmupBars(n int) int { return 20 * n }
