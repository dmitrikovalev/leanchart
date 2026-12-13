// Candles from ticks: the TypeScript port of Apply in
// server/internal/market/series.go, with the rules of
// docs/plans/chart-library-plan.md §4.3 item 2. Pure: no DOM, no clock.
//
// The builder holds only what a tick can still change: the forming bar and
// the last LATE_BARS closed bars. The store keeps everything else; the model
// upserts the bar each outcome returns.

import { tfStart, type TF } from "./timeframe";
import type { Bar, Tick, TickOutcome } from "./types";

/** How many closed bars a late tick may still revise. Older ticks are dropped. */
export const LATE_BARS = 2;

interface Slot {
  bar: Bar;
  /** Time of the latest tick applied to this bar; 0 for a seeded bar (unknown). */
  last: number;
  /**
   * Time of the earliest tick applied; -Infinity for a seeded bar, whose
   * open came from the host and is never replaced.
   */
  first: number;
}

const DAY = 86400;

/**
 * Builds the bars of one timeframe from ticks. Rules, in order:
 * 1. a tick equal to the last applied tick (time, price, volume, dayVolume)
 *    is a `duplicate` and changes nothing;
 * 2. the bar opens at `tfStart(tf, time)`; a tick exactly on a boundary
 *    opens the next bar; an empty bucket produces no bar (a gap);
 * 3. high and low take every tick; close takes the tick with the latest
 *    time, so an older tick never moves it back (`outOfOrder`); open takes
 *    the tick with the earliest time, so a tick that arrives late but
 *    happened first becomes the open (a seeded bar keeps the host's open);
 * 4. a tick for one of the last LATE_BARS closed bars revises it; an older
 *    tick, or one for a bucket with no bar, is `dropped`;
 * 5. volume: with `dayVolume` the bar takes the rise over the highest
 *    `dayVolume` seen (so a replayed or late tick adds nothing); a fall on a
 *    later UTC day is a new session: the tick adds 0 and the new total is
 *    the base; with `volume` the bar adds it; with neither the bar's
 *    volume stays as it is (NaN for a bar that never had volume).
 *
 * Stated limits of a cumulative `dayVolume`: the first reading, and the
 * first after `seed()` (a backfill), only set the base, because the volume
 * before them is in the host's bars already; and a reading that arrives
 * after a later one adds nothing, so out-of-order delivery across a bar
 * boundary can move volume into the later bar. The total is kept.
 *
 * Every outcome returns a fresh Bar object; the builder never hands out its
 * own state.
 */
export class CandleBuilder {
  private closed: Slot[] = []; // oldest first, at most LATE_BARS
  private forming: Slot | null = null;
  private lastTick: Tick | null = null;
  /** Highest dayVolume seen, and the UTC day of the tick that set it. */
  private dayHigh = NaN;
  private dayHighDay = NaN;

  constructor(readonly tf: TF) {}

  /**
   * Starts from the last bars of the store, oldest first: up to LATE_BARS
   * closed bars and, if `lastIsForming`, the forming one. Their latest tick
   * time is unknown (0), as for loaded bars on the server, so the next tick
   * in a seeded bar always sets its close.
   */
  seed(tail: Bar[], lastIsForming: boolean): void {
    this.reset();
    const bars = tail.map((b) => ({ ...b }));
    if (lastIsForming && bars.length > 0)
      this.forming = { bar: bars.pop()!, last: 0, first: -Infinity };
    this.closed = bars
      .slice(-LATE_BARS)
      .map((bar) => ({ bar, last: 0, first: -Infinity }));
  }

  reset(): void {
    this.closed = [];
    this.forming = null;
    this.lastTick = null;
    this.dayHigh = NaN;
    this.dayHighDay = NaN;
  }

  apply(tick: Tick): TickOutcome {
    if (this.lastTick && sameTick(this.lastTick, tick)) {
      return { status: "duplicate", bar: null, outOfOrder: false };
    }
    const open = tfStart(this.tf, tick.time);
    const f = this.forming;
    const newest = f
      ? f.bar.time
      : this.closed.length > 0
        ? this.closed[this.closed.length - 1]!.bar.time
        : -Infinity;

    if (f && open === f.bar.time) {
      const outOfOrder = this.merge(f, tick);
      this.lastTick = { ...tick };
      return { status: "forming", bar: { ...f.bar }, outOfOrder };
    }
    if (open > newest) {
      if (f) {
        this.closed.push(f);
        if (this.closed.length > LATE_BARS) this.closed.shift();
      }
      const v = this.volumeOf(tick);
      this.forming = {
        bar: {
          time: open,
          open: tick.price,
          high: tick.price,
          low: tick.price,
          close: tick.price,
          volume: v,
        },
        last: tick.time,
        first: tick.time,
      };
      this.lastTick = { ...tick };
      return {
        status: "opened",
        bar: { ...this.forming.bar },
        outOfOrder: false,
      };
    }
    const slot = this.closed.find((s) => s.bar.time === open);
    if (!slot) return { status: "dropped", bar: null, outOfOrder: false };
    const outOfOrder = this.merge(slot, tick);
    this.lastTick = { ...tick };
    return { status: "revised", bar: { ...slot.bar }, outOfOrder };
  }

  /** Merges a tick into a bar; returns true if it was older than the bar's latest tick. */
  private merge(s: Slot, tick: Tick): boolean {
    const b = s.bar;
    b.high = Math.max(b.high, tick.price);
    b.low = Math.min(b.low, tick.price);
    if (tick.time < s.first) {
      b.open = tick.price;
      s.first = tick.time;
    }
    let outOfOrder = false;
    if (tick.time >= s.last) {
      b.close = tick.price;
      s.last = tick.time;
    } else {
      outOfOrder = true;
    }
    const v = this.volumeOf(tick);
    if (!Number.isNaN(v)) b.volume = Number.isNaN(b.volume) ? v : b.volume + v;
    return outOfOrder;
  }

  /** The volume a tick adds (rule 5); NaN when it carries none. */
  private volumeOf(tick: Tick): number {
    const dv = tick.dayVolume;
    if (dv !== undefined && Number.isFinite(dv)) {
      const day = Math.floor(tick.time / DAY);
      if (Number.isNaN(this.dayHigh)) {
        // The first reading only sets the base.
        this.dayHigh = dv;
        this.dayHighDay = day;
        return 0;
      }
      if (dv >= this.dayHigh) {
        const delta = dv - this.dayHigh;
        this.dayHigh = dv;
        this.dayHighDay = Math.max(this.dayHighDay, day);
        return delta;
      }
      if (day > this.dayHighDay) {
        // A fall on a later day: a new session starts from this total.
        this.dayHigh = dv;
        this.dayHighDay = day;
      }
      return 0; // a replayed or late reading: already counted
    }
    const v = tick.volume;
    return v !== undefined && Number.isFinite(v) ? v : NaN;
  }
}

function sameTick(a: Tick, b: Tick): boolean {
  return (
    a.time === b.time &&
    a.price === b.price &&
    a.volume === b.volume &&
    a.dayVolume === b.dayVolume
  );
}
