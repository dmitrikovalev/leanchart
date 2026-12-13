// The reference: the bars a correct chart must show, built from the clean,
// time-ordered stream with the simplest possible fold (chart-library-plan
// §4.7). It deliberately shares no code with lib/core/ticks.ts, so a bug in
// the builder cannot hide in the reference.

import { tfStart, type TF } from "../lib/core/timeframe";
import type { Bar, Tick } from "../lib/core/types";

/**
 * Folds ordered ticks into bars of `tf`: open from the first tick, close
 * from the last, high and low over all; volume is the sum of `volume`, or
 * the rise of `dayVolume` from the previous tick (the first reading is the
 * base), or NaN when ticks carry neither. Empty buckets produce no bar.
 */
export function referenceBars(
  ticks: readonly Tick[],
  tf: TF,
  /**
   * Times after which the first `dayVolume` reading is a new base (a
   * reconnect with a backfill: the chart cannot know the volume between the
   * reconnect and that reading).
   */
  dayVolumeResets: readonly number[] = [],
): Bar[] {
  const out: Bar[] = [];
  let prevDay = NaN;
  const resets = [...dayVolumeResets].sort((a, b) => a - b);
  let r = 0;
  for (const t of ticks) {
    while (r < resets.length && t.time >= resets[r]!) {
      prevDay = NaN;
      r++;
    }
    let v = NaN;
    if (t.dayVolume !== undefined) {
      v = Number.isNaN(prevDay) ? 0 : Math.max(0, t.dayVolume - prevDay);
      prevDay = Math.max(
        Number.isNaN(prevDay) ? -Infinity : prevDay,
        t.dayVolume,
      );
    } else if (t.volume !== undefined) {
      v = t.volume;
    }
    const open = tfStart(tf, t.time);
    const last = out[out.length - 1];
    if (last && last.time === open) {
      last.high = Math.max(last.high, t.price);
      last.low = Math.min(last.low, t.price);
      last.close = t.price;
      if (!Number.isNaN(v))
        last.volume = Number.isNaN(last.volume) ? v : last.volume + v;
      continue;
    }
    if (last && open < last.time)
      throw new Error("referenceBars: ticks must be in time order");
    out.push({
      time: open,
      open: t.price,
      high: t.price,
      low: t.price,
      close: t.price,
      volume: v,
    });
  }
  return out;
}

export interface Mismatch {
  time: number;
  field: keyof Bar | "missing" | "extra";
  expected: number | null;
  actual: number | null;
}

/**
 * Compares two bar lists by open time. Prices must be equal; volume within
 * `eps` (sums of decimals), NaN equal to NaN. Returns at most `limit`
 * mismatches, oldest first.
 */
export function compareBars(
  actual: readonly Bar[],
  expected: readonly Bar[],
  /** Volume tolerance: a number, or one per bar open time. */
  eps: number | ((time: number) => number) = 1e-6,
  limit = 20,
  /** Skip per-bar volume (dayVolume with reordering: see lib/core/ticks.ts). */
  skipVolume = false,
): Mismatch[] {
  const out: Mismatch[] = [];
  const byTime = new Map(actual.map((b) => [b.time, b]));
  const seen = new Set<number>();
  for (const e of expected) {
    if (out.length >= limit) return out;
    const a = byTime.get(e.time);
    seen.add(e.time);
    if (!a) {
      out.push({
        time: e.time,
        field: "missing",
        expected: e.close,
        actual: null,
      });
      continue;
    }
    for (const f of ["open", "high", "low", "close"] as const) {
      if (a[f] !== e[f])
        out.push({ time: e.time, field: f, expected: e[f], actual: a[f] });
    }
    const bothNaN = Number.isNaN(a.volume) && Number.isNaN(e.volume);
    const tol = typeof eps === "function" ? eps(e.time) : eps;
    if (!skipVolume && !bothNaN && !(Math.abs(a.volume - e.volume) <= tol)) {
      out.push({
        time: e.time,
        field: "volume",
        expected: e.volume,
        actual: a.volume,
      });
    }
  }
  for (const a of actual) {
    if (out.length >= limit) break;
    if (!seen.has(a.time))
      out.push({
        time: a.time,
        field: "extra",
        expected: null,
        actual: a.close,
      });
  }
  return out;
}
