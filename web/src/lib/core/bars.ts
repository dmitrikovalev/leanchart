import { tfNext, type TF } from "./timeframe";
import { BarFlag, type Bar, type BarColumns } from "./types";

// The bars of one timeframe in columns, oldest first. Pure: no DOM, no clock.
//
// Update rules (docs: README "Update rules"). The key of a bar is its open
// time, so every write is idempotent:
//   - same key, same values   -> a duplicate: counted, nothing changes;
//   - same key, other values  -> the bar is replaced; a closed bar (one
//                                with a newer bar after it) is flagged
//                                Revised; a live update of the last bar
//                                makes it the forming bar instead;
//   - new key after the last  -> appended; from the live stream it becomes
//                                the forming bar, from a history merge it
//                                is flagged Backfilled (it was not received
//                                live: the feed was down);
//   - new key inside the data -> inserted in order, flagged Backfilled;
//   - new key before the first-> inserted in order (older history, no flag).
// A history merge that changes the forming bar flags it Backfilled too.

/** What a write changed; the model turns it into what to redraw. */
export const enum Change {
  None = 0,
  /** The last (forming) bar changed. */
  Forming = 1,
  /** A bar was appended after the last one. */
  Append = 2,
  /** A closed bar changed, or bars were inserted inside the data. */
  Closed = 4,
  /** Older bars were added before the first one. */
  Prepend = 8,
  /** The series was replaced. */
  Reset = 16,
}

const INITIAL = 1024;

export class BarStore {
  t = new Float64Array(INITIAL);
  o = new Float64Array(INITIAL);
  h = new Float64Array(INITIAL);
  l = new Float64Array(INITIAL);
  c = new Float64Array(INITIAL);
  v = new Float64Array(INITIAL);
  /** BarFlag bits per bar. */
  flags = new Uint8Array(INITIAL);
  n = 0;
  /** True when the last bar is still forming (it came from the live stream). */
  hasForming = false;
  /** Bumped on every change: caches key on it. */
  version = 0;
  /** Lowest index the last write changed (indicators recompute from it). */
  touched = 0;

  // Counters of the honest-data layer.
  duplicates = 0;
  revised = 0;
  backfilled = 0;

  private gapsAt = -1;
  private gapsKey = "";
  private gapCount = 0;

  constructor(readonly tf: TF) {}

  /** Removes every bar and resets the counters. */
  clear(): void {
    this.n = 0;
    this.hasForming = false;
    this.duplicates = this.revised = this.backfilled = 0;
    this.version++;
  }

  /**
   * Replaces the series with `cols`. With `keepOlder`, bars older than the
   * first supplied bar stay (pages loaded earlier) and everything from that
   * bar on is replaced: a snapshot after a (re)connect.
   * `formingLast` marks the last supplied bar as forming.
   */
  replace(cols: BarColumns, keepOlder = false, formingLast = false): Change {
    const m = cols.n ?? cols.t.length;
    let keep = 0;
    if (keepOlder && m > 0) keep = this.lowerBound(cols.t[0]!);
    this.n = keep;
    this.ensure(keep + m);
    for (let i = 0; i < m; i++) {
      this.put(
        keep + i,
        cols.t[i]!,
        cols.o[i]!,
        cols.h[i]!,
        cols.l[i]!,
        cols.c[i]!,
        cols.v ? cols.v[i]! : NaN,
      );
      this.flags[keep + i] = 0;
    }
    this.n = keep + m;
    this.hasForming = formingLast && m > 0;
    this.touched = 0;
    this.version++;
    return Change.Reset;
  }

  /**
   * Merges bars by open time: an older page, or the backfill of an outage.
   * A run of bars older than everything held is copied in one move.
   */
  merge(cols: BarColumns): Change {
    const m = cols.n ?? cols.t.length;
    if (m === 0) return Change.None;
    if (this.n === 0) return this.replace(cols);
    const first = this.t[0]!;
    let k = 0;
    while (k < m && cols.t[k]! < first) k++;
    let change = Change.None;
    let touched = this.n;
    // Pages of history overlap by design (a page asked before a snapshot
    // arrived, a backfill that repeats known bars). Only the live stream
    // counts as duplicates.
    const duplicates = this.duplicates;
    if (k > 0) {
      this.prepend(cols, k);
      change |= Change.Prepend;
      touched = 0;
    }
    for (let i = k; i < m; i++) {
      const one = this.upsert(
        cols.t[i]!,
        cols.o[i]!,
        cols.h[i]!,
        cols.l[i]!,
        cols.c[i]!,
        cols.v ? cols.v[i]! : NaN,
        // A merged bar never becomes the forming bar: history holds closed bars.
        false,
      );
      if (one !== Change.None) touched = Math.min(touched, this.touched);
      change |= one;
    }
    this.duplicates = duplicates;
    this.touched = touched;
    return change;
  }

  /** Writes one bar by its open time. `live` bars after the last one are forming. */
  upsert(
    t: number,
    o: number,
    h: number,
    l: number,
    c: number,
    v: number,
    live = true,
  ): Change {
    const last = this.n > 0 ? this.t[this.n - 1]! : -Infinity;
    if (t > last) {
      this.ensure(this.n + 1);
      this.put(this.n, t, o, h, l, c, v);
      // A bar that history adds after the last one was not received live:
      // the backfill of an outage.
      this.flags[this.n] = live ? 0 : BarFlag.Backfilled;
      if (!live) this.backfilled++;
      this.touched = this.n;
      this.n++;
      this.hasForming = live;
      this.version++;
      return Change.Append;
    }
    const i = t === last ? this.n - 1 : this.lowerBound(t);
    if (i < this.n && this.t[i] === t) {
      if (this.same(i, o, h, l, c, v)) {
        this.duplicates++;
        return Change.None;
      }
      // The last bar is closed only once a newer bar exists. History often
      // ends with the bucket that is still open (Twelve Data's REST returns
      // it), so a live update of the last bar continues it: it becomes the
      // forming bar and is not marked revised.
      if (live && i === this.n - 1) this.hasForming = true;
      const forming = i === this.n - 1 && this.hasForming;
      this.put(i, t, o, h, l, c, v);
      this.touched = i;
      if (!forming && !(this.flags[i]! & BarFlag.Revised)) {
        this.flags[i]! |= BarFlag.Revised;
        this.revised++;
      }
      // The bar that was forming when the feed dropped is completed from
      // history: part of it was not received live.
      if (forming && !live && !(this.flags[i]! & BarFlag.Backfilled)) {
        this.flags[i]! |= BarFlag.Backfilled;
        this.backfilled++;
      }
      this.version++;
      return forming ? Change.Forming : Change.Closed;
    }
    // A new key before the last bar: insert in order.
    this.ensure(this.n + 1);
    for (const col of this.columns()) col.copyWithin(i + 1, i, this.n);
    this.flags.copyWithin(i + 1, i, this.n);
    this.n++;
    this.put(i, t, o, h, l, c, v);
    this.flags[i] = i > 0 ? BarFlag.Backfilled : 0;
    this.touched = i;
    if (i > 0) this.backfilled++;
    this.version++;
    return i > 0 ? Change.Closed : Change.Prepend;
  }

  /** Marks bar i as revised (a late tick changed a closed bar). */
  flagRevised(i: number): void {
    if (i < 0 || i >= this.n || this.flags[i]! & BarFlag.Revised) return;
    this.flags[i]! |= BarFlag.Revised;
    this.revised++;
  }

  /** Index of the first bar with open time >= t. */
  lowerBound(t: number): number {
    let lo = 0;
    let hi = this.n;
    while (lo < hi) {
      const mid = (lo + hi) >>> 1;
      if (this.t[mid]! < t) lo = mid + 1;
      else hi = mid;
    }
    return lo;
  }

  /** Index of the bar that opens exactly at t, or -1. */
  indexOf(t: number): number {
    const i = this.lowerBound(t);
    return i < this.n && this.t[i] === t ? i : -1;
  }

  bar(i: number): Bar {
    return {
      time: this.t[i]!,
      open: this.o[i]!,
      high: this.h[i]!,
      low: this.l[i]!,
      close: this.c[i]!,
      volume: this.v[i]!,
    };
  }

  /**
   * Buckets missing between bar i and bar i + 1: 0 when they are adjacent.
   * Months count by calendar, the other timeframes by their length.
   */
  gapAfter(i: number): number {
    if (i < 0 || i + 1 >= this.n) return 0;
    const next = tfNext(this.tf, this.t[i]!);
    const t1 = this.t[i + 1]!;
    if (t1 <= next) return 0;
    if (this.tf === "1M") {
      let k = 0;
      for (let t = next; t < t1 && k < 1200; t = tfNext(this.tf, t)) k++;
      return k;
    }
    return Math.round((t1 - next) / (next - this.t[i]!));
  }

  /**
   * Number of missing intervals in the whole series (cached per version).
   * `isBreak` tells a session break (no data expected) from missing data.
   */
  gaps(isBreak?: (prev: number, next: number) => boolean, key = ""): number {
    // `key` names what isBreak depends on (the continuous option): a new key
    // recounts even when the bars did not change.
    if (this.gapsAt === this.version && this.gapsKey === key) return this.gapCount;
    let k = 0;
    for (let i = 0; i + 1 < this.n; i++)
      if (this.gapAfter(i) > 0 && !isBreak?.(this.t[i]!, this.t[i + 1]!)) k++;
    this.gapsAt = this.version;
    this.gapsKey = key;
    this.gapCount = k;
    return k;
  }

  /** Drops the oldest bars beyond `max`. Returns how many were dropped. */
  trim(max: number): number {
    const drop = this.n - max;
    if (drop <= 0) return 0;
    for (const col of this.columns()) col.copyWithin(0, drop, this.n);
    this.flags.copyWithin(0, drop, this.n);
    this.n -= drop;
    this.version++;
    return drop;
  }

  private same(
    i: number,
    o: number,
    h: number,
    l: number,
    c: number,
    v: number,
  ): boolean {
    const v0 = this.v[i]!;
    return (
      this.o[i] === o &&
      this.h[i] === h &&
      this.l[i] === l &&
      this.c[i] === c &&
      (v0 === v || (Number.isNaN(v0) && Number.isNaN(v)))
    );
  }

  private put(
    i: number,
    t: number,
    o: number,
    h: number,
    l: number,
    c: number,
    v: number,
  ): void {
    this.t[i] = t;
    this.o[i] = o;
    this.h[i] = h;
    this.l[i] = l;
    this.c[i] = c;
    this.v[i] = v ?? NaN;
  }

  private prepend(cols: BarColumns, k: number): void {
    const cap = Math.max(this.t.length, this.n + k) * 2;
    const grow = (src: Float64Array, add: ArrayLike<number> | undefined) => {
      const dst = new Float64Array(cap);
      if (add) for (let i = 0; i < k; i++) dst[i] = add[i]!;
      else dst.fill(NaN, 0, k);
      dst.set(src.subarray(0, this.n), k);
      return dst;
    };
    this.t = grow(this.t, cols.t);
    this.o = grow(this.o, cols.o);
    this.h = grow(this.h, cols.h);
    this.l = grow(this.l, cols.l);
    this.c = grow(this.c, cols.c);
    this.v = grow(this.v, cols.v);
    const flags = new Uint8Array(cap);
    flags.set(this.flags.subarray(0, this.n), k);
    this.flags = flags;
    this.n += k;
    this.version++;
  }

  private columns(): Float64Array[] {
    return [this.t, this.o, this.h, this.l, this.c, this.v];
  }

  private ensure(size: number): void {
    if (size <= this.t.length) return;
    let cap = this.t.length;
    while (cap < size) cap *= 2;
    const grow = (a: Float64Array) => {
      const b = new Float64Array(cap);
      b.set(a.subarray(0, this.n));
      return b;
    };
    this.t = grow(this.t);
    this.o = grow(this.o);
    this.h = grow(this.h);
    this.l = grow(this.l);
    this.c = grow(this.c);
    this.v = grow(this.v);
    const flags = new Uint8Array(cap);
    flags.set(this.flags.subarray(0, this.n));
    this.flags = flags;
  }
}

/** Turns an array of bars into columns (one allocation per column). */
export function toColumns(
  bars: readonly {
    time: number;
    open: number;
    high: number;
    low: number;
    close: number;
    volume?: number | null;
  }[],
): BarColumns {
  const n = bars.length;
  const t = new Float64Array(n);
  const o = new Float64Array(n);
  const h = new Float64Array(n);
  const l = new Float64Array(n);
  const c = new Float64Array(n);
  const v = new Float64Array(n);
  for (let i = 0; i < n; i++) {
    const b = bars[i]!;
    t[i] = b.time;
    o[i] = b.open;
    h[i] = b.high;
    l[i] = b.low;
    c[i] = b.close;
    v[i] = b.volume ?? NaN;
  }
  return { t, o, h, l, c, v, n };
}

/** True when `cols` is ascending by time with no repeated key. */
export function isAscending(cols: BarColumns): boolean {
  const n = cols.n ?? cols.t.length;
  for (let i = 1; i < n; i++) if (!(cols.t[i]! > cols.t[i - 1]!)) return false;
  return true;
}
