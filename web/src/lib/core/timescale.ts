// The horizontal scale: bar index <-> x. Pure numbers, no DOM, no clock.
//
// One slot per existing bar (an index axis, not a time axis: nights and
// weekends take no width; a missing interval is drawn as a seam, see
// BarStore.gapAfter). The view is anchored at the right edge:
//
//   x(i) = width − (n − 1 − i + rightOffset + 0.5) · spacing
//
// `spacing` is the width of one slot and `rightOffset` the number of slots
// between the centre of the last bar and the right edge, so new bars push
// the view left while it follows the live bar, and older history can be
// added on the left without moving anything.
//
// Units: whatever the caller uses for `width` (the renderer uses device
// pixels, so bars land on whole pixels).

export const DEFAULT_RIGHT_OFFSET = 6;

export class TimeScale {
  /** Width of one bar slot. */
  spacing = 8;
  /** Slots between the last bar and the right edge; negative when scrolled into the past. */
  rightOffset = DEFAULT_RIGHT_OFFSET;
  /** Width of the plot area. */
  width = 0;
  /** Number of bars. */
  n = 0;
  minSpacing = 1;
  maxSpacing = 64;

  /** x of the centre of bar i. */
  x(i: number): number {
    return this.width - (this.n - 1 - i + this.rightOffset + 0.5) * this.spacing;
  }

  /** Fractional bar index at x (the inverse of `x`). */
  indexAt(x: number): number {
    return (
      this.n - 1 + this.rightOffset + 0.5 - (this.width - x) / this.spacing
    );
  }

  /** The bar nearest to x, clamped to the data; -1 without data. */
  nearest(x: number): number {
    if (this.n === 0) return -1;
    return Math.max(0, Math.min(this.n - 1, Math.round(this.indexAt(x))));
  }

  /** First and last bar indices that touch the plot, with one bar of margin. */
  visible(): { from: number; to: number } {
    return {
      from: Math.max(0, Math.floor(this.indexAt(0)) - 1),
      to: Math.min(this.n - 1, Math.ceil(this.indexAt(this.width)) + 1),
    };
  }

  /** True while the live bar is on screen: then the view follows new bars. */
  following(): boolean {
    return this.rightOffset > -0.5;
  }

  /** Moves the view by dx (positive drags the chart right, into the past). */
  panBy(dx: number): void {
    this.rightOffset -= dx / this.spacing;
    this.clamp();
  }

  /**
   * Multiplies the bar width by `factor`, keeping the bar under x in place;
   * while following live the right edge stays instead. Returns false when
   * the zoom limit stopped it.
   */
  zoomAt(factor: number, x: number): boolean {
    const s0 = this.spacing;
    const s1 = Math.min(this.maxSpacing, Math.max(this.minSpacing, s0 * factor));
    if (s1 === s0) return false;
    if (!this.following()) {
      const at = Math.min(this.width, x);
      const i = this.indexAt(at);
      this.spacing = s1;
      this.rightOffset = i - (this.n - 1) - 0.5 + (this.width - at) / s1;
    } else {
      this.spacing = s1;
    }
    this.clamp();
    return true;
  }

  /** Keeps at least a few bars on screen at either end. */
  clamp(): void {
    const visibleBars = this.width / this.spacing;
    this.rightOffset = Math.min(
      this.rightOffset,
      Math.max(DEFAULT_RIGHT_OFFSET, visibleBars - 5),
    );
    this.rightOffset = Math.max(this.rightOffset, -(this.n - 5));
  }

  /** Shows bars i0..i1 across the plot. */
  fit(i0: number, i1: number): void {
    const bars = Math.max(10, i1 - i0 + 1);
    this.spacing = Math.min(
      this.maxSpacing,
      Math.max(this.minSpacing, this.width / (bars + 2)),
    );
    this.rightOffset = i1 - (this.n - 1) + 1;
    this.clamp();
  }

  /** Puts bar i at the centre of the plot. */
  centreOn(i: number): void {
    this.rightOffset = i - (this.n - 1) - 0.5 + this.width / 2 / this.spacing;
    this.clamp();
  }

  /** Scales the bar width (a new pixel ratio, or a timeframe change in Auto mode). */
  scaleSpacing(k: number): void {
    this.spacing = Math.min(
      this.maxSpacing,
      Math.max(this.minSpacing, this.spacing * k),
    );
  }

  /** `count` bars were appended: a view scrolled into the past stays on its bars. */
  appended(count: number): void {
    if (!this.following()) this.rightOffset -= count;
  }
}

/**
 * Semantic zoom: which rung of the timeframe ladder suits a bar width.
 * Returns +1 (one rung coarser), −1 (one rung finer) or 0. Coarser when a
 * bar gets thinner than `min`; finer only when the finer timeframe's bars
 * would be at least `comfortable` wide, which leaves a dead band so the
 * timeframe does not flip back and forth.
 */
export function ladderStep(
  barWidth: number,
  secondsNow: number,
  secondsFiner: number | null,
  hasCoarser: boolean,
  min = 4,
  comfortable = 6,
): -1 | 0 | 1 {
  if (barWidth < min && hasCoarser) return 1;
  if (
    secondsFiner !== null &&
    (barWidth * secondsFiner) / secondsNow >= comfortable
  )
    return -1;
  return 0;
}
