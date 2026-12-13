# Indicator conventions

One definition for the Go server (`server/internal/indicators`) and anything that recomputes on the client. The conventions follow TradingView's Pine Script built-ins (`ta.sma`, `ta.ema`, `ta.rma`, `ta.rsi`, `ta.macd`, `ta.bb`, `ta.atr`, `ta.vwap`), so our values match what traders see there.

## General

- **Precision:** `float64` throughout. Rounding to the instrument's price precision happens only in the API and UI layers.
- **Undefined values:** a value is undefined (JSON `null`) until enough bars exist. Undefined inputs propagate as undefined.
- **Input:** bars in time order, each `t, o, h, l, c, v`. "Source" means the close unless stated otherwise.
- **Forming bar:** values on the forming (incomplete) bar are provisional. They are recomputed on every update from the state as of the last *closed* bar, and become final on close. The incremental API therefore keeps the closed-bar state separate from the forming-bar result.
- **Batch equals incremental:** for every indicator, batch over history and incremental `Close()` per bar must agree within `1e-9` on every bar. This is the main property test.
- **Warm-up:** a recursive value (EMA, RMA and everything built on them) depends on where the series starts. The server therefore runs every indicator over at least `20·n` bars before the first bar it serves (fewer only at the very start of a symbol's history). After `20·n` bars the influence of the starting point is below `1e-8` of its initial size, so a value does not depend on which history tiles happen to be loaded.
- **Missing volume:** some symbols have no volume (crypto and FX on Twelve Data). Their volume-based indicators are undefined on every bar, and the UI does not offer them. A missing volume is never treated as zero.

## Moving averages

| Name | Definition | Defined from bar |
|---|---|---|
| `SMA(n)` | mean of the last `n` sources | `n − 1` (0-based) |
| `EMA(n)` | `α = 2 / (n + 1)`; seed = `SMA(n)` at bar `n − 1`; then `EMA_t = α·x_t + (1 − α)·EMA_{t−1}` | `n − 1` |
| `RMA(n)` (Wilder) | `α = 1 / n`; seed = `SMA(n)` at bar `n − 1`; then `RMA_t = (RMA_{t−1}·(n − 1) + x_t) / n` | `n − 1` |

**To verify on Sunday.** The Pine reference manual shows `ta.ema` seeded with the first source value, not with `SMA(n)` as in the table above; `ta.rma` is seeded with the SMA. This note comes from memory and was not checked against TradingView. The two seedings differ only on the first bars, and the warm-up rule hides them. Settle it with the spot-check under "Test vectors", and change the EMA row and the vectors together if needed.

## RSI(14)

- `change_t = c_t − c_{t−1}`, defined from bar 1.
- `up = RMA(max(change, 0), n)`, `down = RMA(max(−change, 0), n)`, both over the change series, so they are defined from bar `n`.
- `RSI = down == 0 ? 100 : up == 0 ? 0 : 100 − 100 / (1 + up / down)`.

## MACD(12, 26, 9)

- `macd = EMA(12) − EMA(26)`, defined from bar 25.
- `signal = EMA(9)` over the `macd` series, seeded with the SMA of its first 9 defined values, so it is defined from bar 33.
- `histogram = macd − signal`.

## Bollinger Bands(20, 2)

- `basis = SMA(20)`.
- `dev = 2 · σ`, where `σ` is the **population** standard deviation of the last 20 sources (divide by `n`, not `n − 1`; Pine's default).
- `upper = basis + dev`, `lower = basis − dev`.
- Width, if shown: `(upper − lower) / basis`.

## ATR(14)

- True range:
  - first bar: `TR_0 = h_0 − l_0`;
  - then `TR_t = max(h_t − l_t, |h_t − c_{t−1}|, |l_t − c_{t−1}|)`.
- `ATR = RMA(TR, 14)`, defined from bar 13.

## VWAP (session)

- **Source:** typical price `hlc3 = (h + l + c) / 3`.
- **Formula:** `VWAP = Σ(hlc3 · v) / Σ(v)`, accumulated within a session.
- **Session reset:**
  - crypto and FX: 00:00 UTC;
  - equities: the start of the trading day in the exchange's timezone (from the symbol metadata).
- **Zero volume:** if `Σ(v) == 0` in the session so far, VWAP is undefined.
- **Intraday only:** on timeframes of 1D and above, VWAP is not offered.

## Volume SMA(20)

`SMA(20)` over volume. It is used by the volume-spike rule in insight: z-score above 2.5 against the last 20 bars, with the population σ.

For a symbol without volume, insight uses a **range spike** instead: the same z-score rule over the true range (as defined under ATR). It is reported under its own event type, never as a volume spike.

## Test vectors

- `testdata/indicators/` holds input series and expected outputs (JSON).
- **Reference vectors exist already:** `tools/llm-eval/fixtures/indicators/BTC-USD_1h.json` (EMA 20 and 50, RSI, ATR, MACD, Bollinger over `fixtures/candles/BTC-USD_1h.json`), computed by `tools/llm-eval/generate.py` from this document. They are rounded to 6 decimals, so compare at `1e-6`. They are copied into `testdata/indicators/` in Phase 1. SMA, VWAP and the volume SMA have no vectors yet: cover them with hand-checked cases.
- Hand-checked short cases cover each formula, including the first defined bar and the zero-loss RSI cases.
- A 5,000-bar random-walk series is used for the batch-equals-incremental property.
- Optional: spot-check a few values against TradingView on the same symbol and timeframe, and note the source.
