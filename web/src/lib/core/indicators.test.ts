import { describe, expect, it } from "vitest";
import candles from "../../../../testdata/indicators/BTC-USD_1h.candles.json";
import ref from "../../../../testdata/indicators/BTC-USD_1h.indicators.json";
import { Indicator, parseIndicator, type Bars } from "./indicators";

// The same reference vectors server/internal/indicators is tested against,
// rounded to 6 decimals.
const bars: Bars = {
  t: Float64Array.from(candles.t),
  h: Float64Array.from(candles.h),
  l: Float64Array.from(candles.l),
  c: Float64Array.from(candles.c),
  v: Float64Array.from(candles.v as number[]),
  n: candles.t.length,
};
const R = ref as unknown as Record<string, (number | null)[]>;

function check(got: Float64Array, want: (number | null)[], name: string) {
  for (let i = 0; i < want.length; i++) {
    const w = want[i] ?? null;
    if (w === null)
      expect(Number.isNaN(got[i]!), `${name}[${i}] should be undefined`).toBe(
        true,
      );
    else
      expect(Math.abs(got[i]! - w), `${name}[${i}]`).toBeLessThan(
        1e-6 * Math.max(1, Math.abs(w)),
      );
  }
}

describe("indicators match the reference vectors", () => {
  const cases: [string, string, string][] = [
    ["EMA 20", "value", "ema20"],
    ["EMA 50", "value", "ema50"],
    ["RSI 14", "rsi", "rsi14"],
    ["ATR 14", "atr", "atr14"],
    ["MACD", "macd", "macd"],
    ["MACD", "signal", "macd_signal"],
    ["MACD", "hist", "macd_hist"],
    ["BB 20", "basis", "bb_basis"],
    ["BB 20", "upper", "bb_upper"],
    ["BB 20", "lower", "bb_lower"],
  ];
  for (const [label, col, key] of cases) {
    it(`${label} ${col}`, () => {
      const ind = new Indicator(parseIndicator(label)!);
      ind.compute(bars);
      check(ind.col(col), R[key]!, key);
    });
  }

  it("resumes from any bar with the same result (a tick recomputes one bar)", () => {
    for (const label of [
      "EMA 20",
      "RSI 14",
      "MACD",
      "BB 20",
      "ATR 14",
      "VWAP",
      "SMA 10",
    ]) {
      const full = new Indicator(parseIndicator(label)!);
      full.compute(bars);
      const step = new Indicator(parseIndicator(label)!);
      for (let n = 1; n <= bars.n; n++) step.compute({ ...bars, n }, n - 1);
      for (const line of full.lines) {
        const a = full.col(line);
        const b = step.col(line);
        for (let i = 0; i < bars.n; i++) {
          if (Number.isNaN(a[i]!))
            expect(Number.isNaN(b[i]!), `${label} ${line}[${i}]`).toBe(true);
          else expect(b[i], `${label} ${line}[${i}]`).toBeCloseTo(a[i]!, 9);
        }
      }
    }
  });

  it("leaves VWAP undefined without volume", () => {
    const ind = new Indicator({ kind: "vwap" });
    ind.compute({ ...bars, v: new Float64Array(bars.n).fill(NaN) });
    expect(
      Array.from(ind.col("vwap").subarray(0, bars.n)).every(Number.isNaN),
    ).toBe(true);
  });
});
