import { BarStore, Change } from "./bars";
import { Indicator, type IndicatorSpec } from "./indicators";
import { LinearScale, paddedRange } from "./pricescale";
import { CandleBuilder, LATE_BARS } from "./ticks";
import { isSessionBreak } from "./timeaxis";
import {
  aggregate,
  tfRank,
  TFS,
  tfSeconds,
  tfStart,
  tfNext,
  type TF,
} from "./timeframe";
import { DEFAULT_RIGHT_OFFSET, ladderStep, TimeScale } from "./timescale";
import { BarFlag, type Bar, type BarColumns, type Integrity, type Tick } from "./types";

// The chart's state: data per timeframe, both scales, the view, the
// crosshair and what must be redrawn. Pure: no DOM, no canvas, no timers and
// no clock (every method that needs the time takes `now` in milliseconds).
// The renderer reads it; the host feeds it commands.
//
// Lengths are in device pixels unless a name ends in Css.

/** Layers to redraw (lib/render draws one canvas per layer). */
export const enum Dirty {
  Back = 1,
  Bars = 2,
  Live = 4,
  Cross = 8,
  All = 15,
}

export type Connection = "live" | "reconnecting" | "offline";

export interface ModelOptions {
  /** The base timeframe: the one the host supplies data for by default. */
  timeframe: TF;
  /** Timeframes the host can supply; the others are derived from finer data. */
  timeframes: readonly TF[];
  precision: number;
  volume: boolean;
  /** The instrument trades around the clock: every missing bucket is a gap. */
  continuous: boolean;
  /** Semantic zoom: the timeframe follows the zoom. */
  autoTimeframe: boolean;
  /** Legend heading, e.g. the symbol. */
  title: string;
  /** Large text behind the bars, e.g. "Synthetic data". */
  watermark: string;
  /** Bars kept per timeframe. */
  maxBars: number;
  /** The feed is stale after this silence (ms); 0 never. */
  staleAfterMs: number;
}

export interface VisibleRange {
  timeframe: TF;
  /** Open times of the first and last visible bars (Unix s). */
  from: number;
  to: number;
  /** True while the view follows the live bar. */
  following: boolean;
  /** Bar width in CSS pixels. */
  barWidth: number;
}

export interface CrosshairInfo {
  timeframe: TF;
  bar: Bar;
  /** The value under the pointer. */
  price: number;
  /** Missing buckets right before this bar (0: none). */
  gapBefore: number;
  revised: boolean;
  backfilled: boolean;
}

export interface ModelEvents {
  /** Something changed: draw a frame soon. */
  invalidate(): void;
  range?(r: VisibleRange): void;
  timeframe?(e: { timeframe: TF; derived: boolean; auto: boolean }): void;
  needHistory?(e: { timeframe: TF; before: number }): void;
  integrity?(i: Integrity): void;
  crosshair?(c: CrosshairInfo | null): void;
  zoomLimit?(): void;
}

// CSS-pixel constants (scaled by the pixel ratio).
const AXIS_H = 24;
const AXIS_MIN_W = 56;
const DEFAULT_SPACING = 8;
const MIN_SPACING = 1;
const MAX_SPACING = 64;
const FLING_TAU_MS = 110; // inertia ends within ~400 ms

export class ChartModel {
  // Data.
  private stores = new Map<TF, BarStore>();
  /** Timeframes whose bars came from the host (the others are derived). */
  private hostFed = new Set<TF>();
  private builders = new Map<TF, CandleBuilder>();
  /** Builders whose store changed outside pushTick: seed them again. */
  private unseeded = new Set<TF>();
  tf: TF;
  indicators: Indicator[] = [];
  private indFrom = 0;

  // Geometry.
  W = 0;
  H = 0;
  dpr = 1;
  /** One CSS pixel in device pixels, whole. */
  px = 1;
  axisW = 0;
  axisH = 0;
  plotW = 0;
  plotH = 0;
  /** Height of the price area; oscillator panes take the rest of plotH. */
  mainH = 0;
  paneH = 0;

  // Scales and view.
  readonly time = new TimeScale();
  readonly price = new LinearScale();
  readonly panes: LinearScale[] = [];
  /** Visible bar indices (with one bar of margin). */
  from = 0;
  to = -1;
  vMax = 0;
  pointer: { x: number; y: number } | null = null;
  private velocity = 0;
  private lastFling = 0;
  reducedMotion = false;

  // Feed state.
  connection: Connection = "live";
  stale = false;
  /** Time (ms, the host's clock) of the last live update; 0 before any. */
  lastUpdate = 0;
  /** Live updates applied since the last frame (the tick lamp). */
  ticksThisFrame = 0;
  /** Push times (ms) of updates not yet drawn, for push-to-pixel latency. */
  pendingPush: number[] = [];
  private tickDuplicates = 0;
  private outOfOrder = 0;
  private lateDropped = 0;
  private reconnects = 0;
  private integrityKey = "";

  private dirty: number = Dirty.All;
  private moved = false;
  private pendingRange: { from: number; to: number } | null = null;
  private crossKey = "";

  constructor(
    readonly options: ModelOptions,
    private readonly events: ModelEvents,
  ) {
    this.tf = options.timeframe;
  }

  // ------------------------------------------------------------------ data

  /** The bars of the shown timeframe, or null before any data. */
  get store(): BarStore | null {
    return this.stores.get(this.tf) ?? null;
  }

  /** The bars of a timeframe, if any were loaded or derived. */
  storeOf(tf: TF): BarStore | null {
    return this.stores.get(tf) ?? null;
  }

  private ensureStore(tf: TF): BarStore {
    let s = this.stores.get(tf);
    if (!s) {
      s = new BarStore(tf);
      this.stores.set(tf, s);
    }
    return s;
  }

  /**
   * Replaces the bars of a timeframe with the host's. `keepOlder` keeps
   * pages loaded before the first supplied bar (a snapshot after a
   * reconnect); `lastIsForming` marks the last bar as still forming.
   */
  setHistory(
    cols: BarColumns,
    tf: TF = this.options.timeframe,
    keepOlder = false,
    lastIsForming = false,
  ): void {
    const s = this.ensureStore(tf);
    const before = s.n;
    const change = s.replace(cols, keepOlder, lastIsForming);
    this.hostFed.add(tf);
    this.unseeded.add(tf);
    if (tf === this.tf) {
      // A view in the past stays on its bars when the recent part is replaced.
      if (before > 0 && !this.time.following())
        this.time.rightOffset -= s.n - before;
      this.applied(s, change);
    }
    this.rederive(tf);
  }

  /** Merges bars by open time: an older page or the backfill of an outage. */
  mergeHistory(cols: BarColumns, tf: TF = this.options.timeframe): void {
    const s = this.ensureStore(tf);
    const before = s.n;
    const hadBars = before > 0;
    const lastBefore = hadBars ? s.t[before - 1]! : -Infinity;
    const change = s.merge(cols);
    this.hostFed.add(tf);
    this.unseeded.add(tf);
    if (tf === this.tf && change !== Change.None) {
      // Bars added after the last one move a view that is not following;
      // bars added before or inside leave the right-anchored view alone.
      const after = hadBars ? s.n - s.lowerBound(lastBefore) - 1 : 0;
      this.time.n = s.n;
      if (after > 0) this.time.appended(after);
      this.indFrom =
        change & Change.Reset ? 0 : Math.max(0, Math.min(this.indFrom, s.touched));
      this.invalidate(Dirty.All);
    }
    if (change !== Change.None) this.rederive(tf);
  }

  /** Writes one whole bar by its open time (idempotent). */
  pushBar(bar: Bar, tf: TF = this.options.timeframe, now = 0): void {
    const s = this.ensureStore(tf);
    this.hostFed.add(tf);
    const change = s.upsert(
      bar.time,
      bar.open,
      bar.high,
      bar.low,
      bar.close,
      bar.volume,
    );
    this.lastUpdate = now;
    if (change === Change.None) return;
    this.unseeded.add(tf);
    if (tf === this.tf) {
      this.notePush(now);
      this.applied(s, change);
    }
    this.rollup(tf, bar.time, now);
  }

  /**
   * Applies one tick. Candles are built from ticks only in the timeframes
   * the host feeds (the sources); a derived timeframe is updated from its
   * source by aggregation, so it can never hold a tick its source dropped
   * and stays equal to the aggregation across timeframe switches.
   */
  pushTick(tick: Tick, now = 0): void {
    if (!(tick.price > 0) || !Number.isFinite(tick.time)) return;
    this.lastUpdate = now;
    if (this.stores.size === 0) {
      this.ensureStore(this.options.timeframe);
      this.hostFed.add(this.options.timeframe);
    }
    if (!this.stores.has(this.tf)) this.ensureStore(this.tf);
    // The counters describe the feed as the shown timeframe receives it:
    // for a derived timeframe, as its source receives it.
    const counted = this.sourceOf(this.tf)?.tf ?? this.tf;
    for (const [tf, s] of [...this.stores]) {
      if (this.sourceOf(tf)) continue; // derived: follows its source below
      const outcome = this.builder(tf, s, tick).apply(tick);
      if (tf === counted) {
        if (outcome.status === "duplicate") this.tickDuplicates++;
        else if (outcome.status === "dropped") this.lateDropped++;
        if (outcome.outOfOrder) this.outOfOrder++;
      }
      if (!outcome.bar) continue;
      const b = outcome.bar;
      const change = s.upsert(b.time, b.open, b.high, b.low, b.close, b.volume);
      if (change === Change.None) continue;
      if (tf === this.tf) {
        this.notePush(now);
        this.applied(s, change);
      }
      this.rollup(tf, b.time, now);
    }
  }

  /** The source a timeframe is derived from, or null when it is a source itself. */
  private sourceOf(tf: TF): BarStore | null {
    return this.hostFed.has(tf) ? null : this.finestSource(tf);
  }

  /**
   * Remembers when an update arrived, for the push-to-pixel statistic. The
   * list is bounded: a hidden tab draws no frames, and the feed keeps coming.
   */
  private notePush(now: number): void {
    if (this.pendingPush.length < 1024) this.pendingPush.push(now);
  }

  /** Removes all data and counters (a new symbol). */
  clear(): void {
    this.stores.clear();
    this.hostFed.clear();
    this.builders.clear();
    this.unseeded.clear();
    this.tickDuplicates = this.outOfOrder = this.lateDropped = 0;
    this.reconnects = 0;
    this.lastUpdate = 0;
    this.pendingPush.length = 0;
    this.axisW = 0;
    this.indFrom = 0;
    this.time.n = 0;
    this.time.rightOffset = DEFAULT_RIGHT_OFFSET;
    this.velocity = 0;
    this.invalidate(Dirty.All);
  }

  /** The tick builder of a timeframe, seeded from the store when it is behind. */
  private builder(tf: TF, s: BarStore, tick: Tick): CandleBuilder {
    let b = this.builders.get(tf);
    if (!b) {
      b = new CandleBuilder(tf);
      this.builders.set(tf, b);
      this.unseeded.add(tf);
    }
    if (this.unseeded.delete(tf)) {
      // History usually ends with the bucket that is still open: a tick for
      // it continues that bar rather than revising a closed one.
      if (
        s.n > 0 &&
        !s.hasForming &&
        tfStart(tf, Math.floor(tick.time)) === s.t[s.n - 1]
      )
        s.hasForming = true;
      const count = Math.min(s.n, LATE_BARS + (s.hasForming ? 1 : 0));
      const tail: Bar[] = [];
      for (let i = s.n - count; i < s.n; i++) tail.push(s.bar(i));
      b.seed(tail, s.hasForming);
    }
    return b;
  }

  /** Updates the derived coarser bars that contain the bar of `tf` at `t`. */
  private rollup(tf: TF, t: number, now = 0): void {
    const src = this.stores.get(tf);
    if (!src) return;
    for (const [dtf, d] of this.stores) {
      if (this.hostFed.has(dtf) || tfRank(dtf) <= tfRank(tf)) continue;
      if (this.finestSource(dtf) !== src) continue;
      const open = tfStart(dtf, t);
      const i0 = src.lowerBound(open);
      const i1 = src.lowerBound(tfNext(dtf, open));
      if (i1 <= i0) continue;
      const agg = aggregate(src, dtf, i0, i1);
      if (agg.n === 0) continue;
      const change = d.upsert(
        agg.t[0]!,
        agg.o[0]!,
        agg.h[0]!,
        agg.l[0]!,
        agg.c[0]!,
        agg.v[0]!,
      );
      this.unseeded.add(dtf);
      if (dtf === this.tf && change !== Change.None) {
        this.notePush(now);
        this.applied(d, change);
      }
    }
  }

  /** Rebuilds derived timeframes after their source was replaced or merged. */
  private rederive(sourceTf: TF): void {
    for (const [dtf, d] of this.stores) {
      if (this.hostFed.has(dtf) || tfRank(dtf) <= tfRank(sourceTf)) continue;
      const before = d.n;
      if (!this.derive(dtf)) continue;
      if (dtf === this.tf) {
        if (!this.time.following()) this.time.rightOffset -= d.n - before;
        this.applied(d, Change.Reset);
      }
    }
  }

  /** The finest host-fed store finer than tf that has bars. */
  private finestSource(tf: TF): BarStore | null {
    const rank = tfRank(tf);
    for (let r = 0; r < rank; r++) {
      const s = this.stores.get(TFS[r]!);
      if (s && s.n > 0 && this.hostFed.has(TFS[r]!)) return s;
    }
    return null;
  }

  /** Fills a derived timeframe by aggregating finer bars; false without a source. */
  private derive(tf: TF): boolean {
    const src = this.finestSource(tf);
    if (!src) return false;
    const agg = aggregate(src, tf);
    // The first coarse bar is partial when the finer history starts mid-bar.
    const partial = agg.n > 1 && tfStart(tf, src.t[0]!) !== src.t[0];
    const from = partial ? 1 : 0;
    const d = this.ensureStore(tf);
    d.replace(
      {
        t: agg.t.subarray(from, agg.n),
        o: agg.o.subarray(from, agg.n),
        h: agg.h.subarray(from, agg.n),
        l: agg.l.subarray(from, agg.n),
        c: agg.c.subarray(from, agg.n),
        v: agg.v.subarray(from, agg.n),
      },
      false,
      src.hasForming,
    );
    this.unseeded.add(tf);
    return true;
  }

  /** Turns a store change of the shown timeframe into view and redraw state. */
  private applied(s: BarStore, change: Change): void {
    const grew = s.n - this.time.n;
    this.time.n = s.n;
    this.indFrom = Math.max(0, Math.min(this.indFrom, s.touched));
    if (change & (Change.Prepend | Change.Reset)) {
      this.indFrom = change & Change.Reset ? 0 : this.indFrom;
      this.invalidate(Dirty.All);
      return;
    }
    if (change & Change.Append) {
      this.ticksThisFrame++;
      // A view scrolled into the past stays on its bars.
      this.time.appended(Math.max(1, grew));
      this.invalidate(Dirty.All);
      return;
    }
    if (change & Change.Closed) {
      this.invalidate(Dirty.All);
      return;
    }
    this.ticksThisFrame++;
    this.invalidate(Dirty.Live);
  }

  // ------------------------------------------------------------- timeframe

  /**
   * Shows another timeframe. Without host bars for it, the bars are
   * aggregated from the finest loaded data at once. The view keeps its
   * place: the right edge while following live, the centre time otherwise.
   * `scale` multiplies the bar width (semantic zoom keeps the time scale).
   */
  setTimeframe(tf: TF, scale = 1, auto = false): void {
    if (tf === this.tf) return;
    const following = this.time.following();
    const old = this.store;
    let centre: number | null = null;
    if (!following && old && old.n > 0) {
      const i = this.time.nearest(this.plotW / 2);
      centre = old.t[i]!;
    }
    const derived = !this.hostFed.has(tf) || (this.stores.get(tf)?.n ?? 0) === 0;
    if (!this.hostFed.has(tf)) this.derive(tf);
    const s = this.ensureStore(tf);
    this.tf = tf;
    this.time.n = s.n;
    if (scale !== 1) {
      this.time.scaleSpacing(scale);
      if (following)
        this.time.rightOffset = Math.max(1, this.time.rightOffset / scale);
    }
    if (centre !== null && s.n > 0)
      this.time.centreOn(Math.min(s.n - 1, s.lowerBound(centre)));
    else this.time.clamp();
    this.indFrom = 0;
    this.velocity = 0;
    this.moved = true;
    this.invalidate(Dirty.All);
    this.events.timeframe?.({ timeframe: tf, derived, auto });
  }

  setIndicators(specs: IndicatorSpec[]): void {
    this.indicators = specs.map((sp) => new Indicator(sp));
    this.indFrom = 0;
    this.invalidate(Dirty.All);
  }

  setConnection(c: Connection): void {
    if (c === this.connection) return;
    if (c === "live" && this.connection !== "live") this.reconnects++;
    this.connection = c;
    this.invalidate(Dirty.All);
  }

  /** Feed counters for the shown timeframe. */
  integrity(): Integrity {
    const s = this.store;
    const continuous = this.options.continuous;
    return {
      duplicates: this.tickDuplicates + (s?.duplicates ?? 0),
      outOfOrder: this.outOfOrder,
      lateDropped: this.lateDropped,
      gaps: s ? s.gaps((a, b) => isSessionBreak(a, b, continuous), String(continuous)) : 0,
      revised: s?.revised ?? 0,
      backfilled: s?.backfilled ?? 0,
      reconnects: this.reconnects,
    };
  }

  // ------------------------------------------------------------------ view

  /** Sets the drawing size in device pixels and the pixel ratio. */
  resize(width: number, height: number, dpr: number): boolean {
    if (width === this.W && height === this.H && dpr === this.dpr) return false;
    const ratio = this.dpr > 0 ? dpr / this.dpr : 1;
    this.W = width;
    this.H = height;
    this.dpr = dpr;
    this.px = Math.max(1, Math.round(dpr));
    this.time.minSpacing = MIN_SPACING * dpr;
    this.time.maxSpacing = MAX_SPACING * dpr;
    if (this.plotW === 0) this.time.spacing = DEFAULT_SPACING * dpr;
    else this.time.spacing *= ratio;
    this.axisW = Math.round(this.axisW * ratio);
    this.invalidate(Dirty.All);
    return true;
  }

  /** Pans by dx CSS pixels (positive drags the chart right, into the past). */
  panBy(dxCss: number): void {
    if (dxCss === 0) return;
    this.moved = true;
    this.time.panBy(dxCss * this.dpr);
    this.invalidate(Dirty.All);
  }

  /** Zooms by `factor` around x (CSS pixels). */
  zoomAt(factor: number, xCss: number): void {
    if (!this.time.zoomAt(factor, xCss * this.dpr)) {
      if (factor < 1) this.zoomedOutLimit();
      return;
    }
    this.moved = true;
    this.invalidate(Dirty.All);
    if (this.options.autoTimeframe) this.followZoom();
  }

  private zoomedOutLimit(): void {
    if (this.options.autoTimeframe) this.followZoom();
    else this.events.zoomLimit?.();
  }

  /** Semantic zoom: steps along the ladder when the bars get too thin or too wide. */
  private followZoom(): void {
    const ladder = this.ladder();
    const k = ladder.indexOf(this.tf);
    if (k < 0) return;
    const finer = k > 0 ? ladder[k - 1]! : null;
    const step = ladderStep(
      this.time.spacing / this.dpr,
      tfSeconds(this.tf),
      finer ? tfSeconds(finer) : null,
      k < ladder.length - 1,
    );
    if (step === 0) return;
    const next = ladder[k + step]!;
    // A derived timeframe needs enough finer bars to be worth showing.
    if (step > 0 && !this.options.timeframes.includes(next)) {
      const src = this.finestSource(next);
      const bars = src ? (src.n * tfSeconds(src.tf)) / tfSeconds(next) : 0;
      if (bars < 20) return;
    }
    this.setTimeframe(next, tfSeconds(next) / tfSeconds(this.tf), true);
  }

  /** Timeframes semantic zoom may show: the host's, plus those derivable from the base. */
  private ladder(): TF[] {
    const base = tfRank(this.options.timeframe);
    return TFS.filter(
      (tf) => this.options.timeframes.includes(tf) || tfRank(tf) >= base,
    );
  }

  /** Starts inertia after a drag (velocity in CSS pixels per ms). */
  fling(vCssPerMs: number, now: number): void {
    if (this.reducedMotion || Math.abs(vCssPerMs) < 0.05) return;
    this.velocity = vCssPerMs * this.dpr;
    this.lastFling = now;
    this.invalidate(0);
  }

  stopFling(): void {
    this.velocity = 0;
  }

  /** Back to the live bar at the default zoom. */
  resetView(): void {
    this.velocity = 0;
    this.time.spacing = DEFAULT_SPACING * this.dpr;
    this.time.rightOffset = DEFAULT_RIGHT_OFFSET;
    this.moved = true;
    this.invalidate(Dirty.All);
  }

  /** Scrolls to the live bar keeping the zoom. */
  goLive(): void {
    this.velocity = 0;
    this.time.rightOffset = DEFAULT_RIGHT_OFFSET;
    this.moved = true;
    this.invalidate(Dirty.All);
  }

  /** Fits the times [from, to] (Unix s) to the plot, once bars are there. */
  showRange(from: number, to: number): void {
    const s = this.store;
    if (to <= from) return;
    if (!s || s.n === 0 || this.plotW === 0) {
      this.pendingRange = { from, to };
      this.invalidate(0);
      return;
    }
    this.pendingRange = null;
    const i0 = s.lowerBound(from);
    const i1 = Math.max(i0, Math.min(s.n - 1, s.lowerBound(to + 1) - 1));
    this.time.fit(i0, i1);
    this.velocity = 0;
    this.moved = true;
    this.invalidate(Dirty.All);
  }

  /** The pointer in CSS pixels, or null when it left the chart. */
  setPointer(xCss: number | null, yCss = 0): void {
    this.pointer =
      xCss === null ? null : { x: xCss * this.dpr, y: yCss * this.dpr };
    this.invalidate(Dirty.Cross);
  }

  visibleRange(): VisibleRange | null {
    const s = this.store;
    if (!s || s.n === 0) return null;
    const clampIndex = (i: number) => Math.max(0, Math.min(s.n - 1, i));
    const a = clampIndex(Math.ceil(this.time.indexAt(0)));
    const b = clampIndex(Math.floor(this.time.indexAt(this.plotW)));
    return {
      timeframe: this.tf,
      from: s.t[a]!,
      to: s.t[b]!,
      following: this.time.following(),
      barWidth: this.time.spacing / this.dpr,
    };
  }

  /** The bar under the pointer, or null outside the plot. */
  crosshair(): CrosshairInfo | null {
    const s = this.store;
    const p = this.pointer;
    if (!s || s.n === 0 || !p || !this.pointerInPlot()) return null;
    const i = this.time.nearest(p.x);
    return {
      timeframe: this.tf,
      bar: s.bar(i),
      price: p.y < this.mainH ? this.price.valueAt(p.y) : NaN,
      gapBefore: this.dataGapAfter(s, i - 1),
      revised: (s.flags[i]! & BarFlag.Revised) !== 0,
      backfilled: (s.flags[i]! & BarFlag.Backfilled) !== 0,
    };
  }

  pointerInPlot(): boolean {
    const p = this.pointer;
    return (
      !!p && p.x >= 0 && p.x < this.plotW && p.y >= 0 && p.y < this.plotH
    );
  }

  /** Buckets of data missing after bar i (0 for none or for a session break). */
  dataGapAfter(s: BarStore, i: number): number {
    const k = s.gapAfter(i);
    if (k === 0) return 0;
    return isSessionBreak(s.t[i]!, s.t[i + 1]!, this.options.continuous) ? 0 : k;
  }

  // ----------------------------------------------------------------- frame

  /** Marks layers dirty and asks the host for a frame. */
  invalidate(d: number): void {
    this.dirty |= d;
    this.events.invalidate();
  }

  /** Step 1 of a frame: inertia and the stale state. */
  advance(now: number): void {
    if (this.velocity !== 0) {
      const dt = Math.min(48, now - this.lastFling);
      this.lastFling = now;
      this.time.panBy(this.velocity * dt);
      this.velocity *= Math.exp(-dt / FLING_TAU_MS);
      if (Math.abs(this.velocity) < 0.02 * this.dpr) this.velocity = 0;
      this.dirty |= Dirty.All;
      this.moved = true;
      if (this.velocity !== 0) this.events.invalidate();
    }
    const quiet =
      this.options.staleAfterMs > 0 &&
      this.lastUpdate > 0 &&
      now - this.lastUpdate > this.options.staleAfterMs;
    const stale = this.connection !== "live" || quiet;
    if (stale !== this.stale) {
      this.stale = stale;
      this.dirty |= Dirty.All;
    }
  }

  /** When (ms) the stale state should be looked at again; 0 for never. */
  staleCheckAt(): number {
    if (this.stale || this.lastUpdate === 0 || this.options.staleAfterMs <= 0)
      return 0;
    return this.lastUpdate + this.options.staleAfterMs + 100;
  }

  /** The largest absolute price on the axis: the renderer measures its label. */
  axisSample(): number {
    return Math.max(Math.abs(this.price.max), Math.abs(this.price.min)) || 1;
  }

  /**
   * Step 2: the areas of the chart. `labelW` is the width of the widest
   * price label. The axis only grows while the same data is shown, so a
   * price gaining a digit does not make the plot jump back and forth.
   */
  layout(labelW: number): void {
    const axisW = Math.max(
      Math.round(AXIS_MIN_W * this.dpr),
      // Room for the padding and the tick lamp of the last-price label.
      Math.ceil(labelW + 26 * this.dpr),
      this.axisW,
    );
    if (axisW !== this.axisW) {
      this.axisW = axisW;
      this.dirty |= Dirty.All;
    }
    this.axisH = Math.round(AXIS_H * this.dpr);
    this.plotW = this.W - this.axisW;
    this.plotH = this.H - this.axisH;
    const panes = this.indicators.filter((ind) => !ind.overlay).length;
    this.paneH =
      panes > 0 ? Math.round(this.plotH * (panes > 1 ? 0.17 : 0.22)) : 0;
    this.mainH = this.plotH - panes * this.paneH;
    this.time.width = this.plotW;
    this.price.top = this.mainH * 0.08;
    this.price.bottom = this.mainH * (this.options.volume ? 0.8 : 0.92);
    while (this.panes.length < panes) this.panes.push(new LinearScale());
    this.panes.length = panes;
    for (let k = 0; k < panes; k++) {
      const top = this.mainH + k * this.paneH;
      this.panes[k]!.top = top + 6 * this.dpr;
      this.panes[k]!.bottom = top + this.paneH - 6 * this.dpr;
    }
  }

  /**
   * Step 3: indicators, the visible bars and the value ranges. Returns the
   * layers to draw and clears them.
   */
  prepare(): number {
    const s = this.store;
    const pr = this.pendingRange;
    if (pr && s && s.n > 0 && this.plotW > 0) this.showRange(pr.from, pr.to);
    if (s && this.indFrom < s.n) {
      for (const ind of this.indicators) ind.compute(s, this.indFrom);
      this.dirty |= Dirty.Bars | Dirty.Live | Dirty.Cross;
    }
    this.indFrom = Infinity;
    if (this.updateRange()) this.dirty |= Dirty.Back | Dirty.Bars | Dirty.Live;
    const d = this.dirty;
    this.dirty = 0;
    return d;
  }

  /** Step 4, after drawing: events that follow from the frame. */
  endFrame(): void {
    const s = this.store;
    this.ticksThisFrame = 0;
    this.pendingPush.length = 0;
    // maxBars holds for every timeframe. The shown one is trimmed only while
    // the view follows live, so the bars under a view in the past stay.
    for (const [tf, st] of this.stores) {
      if (st.n <= this.options.maxBars) continue;
      if (tf === this.tf) {
        if (!this.time.following()) continue;
        const dropped = st.trim(this.options.maxBars);
        if (dropped > 0) {
          this.time.n = st.n;
          this.indFrom = 0;
          this.invalidate(Dirty.All);
        }
      } else {
        st.trim(this.options.maxBars);
      }
    }
    if (s && s.n > 0 && this.from < 100)
      this.events.needHistory?.({ timeframe: this.tf, before: s.t[0]! });
    if (this.moved && this.velocity === 0) {
      this.moved = false;
      const r = this.visibleRange();
      if (r) this.events.range?.(r);
    }
    if (this.events.crosshair) {
      const c = this.crosshair();
      const key = c ? `${c.timeframe}|${c.bar.time}|${c.bar.close}` : "";
      if (key !== this.crossKey) {
        this.crossKey = key;
        this.events.crosshair(c);
      }
    }
    if (this.events.integrity) {
      const i = this.integrity();
      const key = `${i.duplicates}|${i.outOfOrder}|${i.lateDropped}|${i.gaps}|${i.revised}|${i.backfilled}|${i.reconnects}`;
      if (key !== this.integrityKey) {
        this.integrityKey = key;
        this.events.integrity(i);
      }
    }
  }

  /** Visible index range and value ranges; true if a range changed. */
  private updateRange(): boolean {
    const s = this.store;
    if (!s || s.n === 0) {
      this.from = 0;
      this.to = -1;
      return false;
    }
    const n = s.n;
    const vis = this.time.visible();
    this.from = vis.from;
    this.to = vis.to;
    let lo = Infinity;
    let hi = -Infinity;
    let vmax = 0;
    for (let i = this.from; i <= this.to; i++) {
      lo = Math.min(lo, s.l[i]!);
      hi = Math.max(hi, s.h[i]!);
      const v = s.v[i]!;
      if (v > vmax) vmax = v;
    }
    for (const ind of this.indicators) {
      if (!ind.overlay) continue;
      for (const line of ind.lines) {
        const col = ind.col(line);
        for (let i = this.from; i <= this.to; i++) {
          const v = col[i]!;
          if (v < lo) lo = v;
          if (v > hi) hi = v;
        }
      }
    }
    const panesChanged = this.paneRanges();
    if (!Number.isFinite(lo)) {
      // Nothing visible (scrolled far): keep the last bar's neighbourhood.
      lo = s.l[n - 1]!;
      hi = s.h[n - 1]!;
    }
    [lo, hi] = paddedRange(lo, hi, this.options.precision);
    const priceChanged = this.price.setRange(lo, hi);
    const volChanged = vmax !== this.vMax;
    this.vMax = vmax;
    return panesChanged || priceChanged || volChanged;
  }

  /** Value ranges of the oscillator panes over the visible bars. */
  private paneRanges(): boolean {
    let k = 0;
    let changed = false;
    for (const ind of this.indicators) {
      if (ind.overlay) continue;
      let lo = Infinity;
      let hi = -Infinity;
      if (ind.spec.kind === "rsi") {
        lo = 0;
        hi = 100;
      } else {
        for (const line of ind.lines) {
          const col = ind.col(line);
          for (let i = this.from; i <= this.to; i++) {
            const v = col[i]!;
            if (v < lo) lo = v;
            if (v > hi) hi = v;
          }
        }
        if (ind.spec.kind === "macd") {
          const m = Math.max(Math.abs(lo), Math.abs(hi));
          lo = -m;
          hi = m;
        }
        if (!Number.isFinite(lo) || hi - lo < 1e-12) {
          lo = Number.isFinite(lo) ? lo - 1 : 0;
          hi = Number.isFinite(hi) ? hi + 1 : 1;
        }
      }
      const scale = this.panes[k];
      if (scale && scale.setRange(lo, hi)) changed = true;
      k++;
    }
    return changed;
  }

  /** The value under y in the oscillator panes, as text. */
  paneValueAt(y: number): string {
    if (this.paneH <= 0) return "";
    const k = Math.floor((y - this.mainH) / this.paneH);
    const scale = this.panes[k];
    if (!scale) return "";
    const v = scale.valueAt(y);
    return Number.isFinite(v) ? v.toFixed(Math.abs(v) >= 100 ? 1 : 2) : "";
  }
}
