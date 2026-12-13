// Data types of the library core. Pure data: no DOM, no clock.
//
// All times are Unix seconds (UTC). A tick's time may be fractional; a bar's
// time is the open time of its bucket.

/** One candle. `volume` is NaN when the source has no volume. */
export interface Bar {
  time: number;
  open: number;
  high: number;
  low: number;
  close: number;
  volume: number;
}

/** A bar as a host supplies it: volume may be missing. */
export interface BarInput {
  time: number;
  open: number;
  high: number;
  low: number;
  close: number;
  volume?: number | null;
}

/** Bars as columns, oldest first; `v` holds NaN where there is no volume. */
export interface BarColumns {
  t: ArrayLike<number>;
  o: ArrayLike<number>;
  h: ArrayLike<number>;
  l: ArrayLike<number>;
  c: ArrayLike<number>;
  v?: ArrayLike<number>;
  /** Number of bars used; defaults to `t.length`. */
  n?: number;
}

/**
 * One trade or price event. `volume` is the size of this event; `dayVolume`
 * is a running total for the session (Twelve Data's `day_volume`), from
 * which the bar takes the positive difference.
 */
export interface Tick {
  time: number;
  price: number;
  volume?: number;
  dayVolume?: number;
}

/**
 * What a tick did (lib/core/ticks.ts):
 * - `forming`: it changed the forming bar;
 * - `opened`: it opened a new bar (the previous forming bar is now closed);
 * - `revised`: it changed one of the last closed bars (a late tick);
 * - `duplicate`: equal to the last applied tick; ignored;
 * - `dropped`: older than the late window; ignored.
 * `outOfOrder` is true when the tick's time is before the latest time
 * already applied to its bar.
 */
export type TickOutcome =
  | {
      status: "forming" | "opened" | "revised";
      bar: Bar;
      outOfOrder: boolean;
    }
  | { status: "duplicate" | "dropped"; bar: null; outOfOrder: boolean };

/** Per-bar flags of the honest-data layer (lib/core/bars.ts). */
export const enum BarFlag {
  /** A closed bar whose values changed after it closed. */
  Revised = 1,
  /** A bar inserted behind the last one: it filled a gap. */
  Backfilled = 2,
}

/** Counters of what the feed did (ChartApi.integrity()). */
export interface Integrity {
  /** Bars or ticks equal to what was already held. */
  duplicates: number;
  /** Ticks older than the latest tick of their bar, still applied. */
  outOfOrder: number;
  /** Ticks older than the late window: ignored. */
  lateDropped: number;
  /** Missing intervals now present in the shown timeframe. */
  gaps: number;
  /** Closed bars changed after closing. */
  revised: number;
  /** Bars inserted behind the last one. */
  backfilled: number;
  /** Times the host reported a reconnect. */
  reconnects: number;
}
