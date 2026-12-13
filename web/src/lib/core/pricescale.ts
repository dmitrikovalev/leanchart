// The vertical scale: value <-> y, and "nice" grid values. Pure numbers.

/** A linear scale over [min, max] drawn between y = top and y = bottom. */
export class LinearScale {
  min = 0;
  max = 1;
  top = 0;
  bottom = 1;

  /** Sets the value range; true if it changed. */
  setRange(min: number, max: number): boolean {
    if (min === this.min && max === this.max) return false;
    this.min = min;
    this.max = max;
    return true;
  }

  /** y of a value, not rounded (lines). */
  yf(v: number): number {
    return (
      this.top +
      ((this.max - v) / (this.max - this.min)) * (this.bottom - this.top)
    );
  }

  /** y of a value on a whole pixel (bars). */
  y(v: number): number {
    return Math.round(this.yf(v));
  }

  /** The value at y (the inverse of `yf`). */
  valueAt(y: number): number {
    return (
      this.max -
      ((y - this.top) / (this.bottom - this.top)) * (this.max - this.min)
    );
  }
}

/**
 * The value range to show for data spanning [lo, hi]: a flat range gets a
 * small pad so the scale never divides by zero.
 */
export function paddedRange(
  lo: number,
  hi: number,
  precision: number,
): [number, number] {
  if (hi - lo < Math.abs(hi) * 1e-6) {
    const pad = Math.max(Math.abs(hi) * 0.001, 10 ** -precision);
    return [lo - pad, hi + pad];
  }
  return [lo, hi];
}

/** A "nice" step (1, 2, 2.5 or 5 × 10^k) giving about `count` intervals over range. */
export function niceStep(range: number, count: number): number {
  if (!(range > 0) || count <= 0) return 1;
  const raw = range / count;
  const pow = 10 ** Math.floor(Math.log10(raw));
  const f = raw / pow;
  const nice = f <= 1 ? 1 : f <= 2 ? 2 : f <= 2.5 ? 2.5 : f <= 5 ? 5 : 10;
  return nice * pow;
}

/** Grid values inside [min, max]. */
export function priceTicks(
  min: number,
  max: number,
  count: number,
  out: number[] = [],
): number[] {
  out.length = 0;
  const step = niceStep(max - min, count);
  const first = Math.ceil(min / step) * step;
  for (let v = first; v <= max + step * 1e-9; v += step)
    out.push(Math.round(v / step) * step);
  return out;
}

/** Decimals needed to show a step exactly (capped by the instrument's precision). */
export function stepDecimals(step: number, precision: number): number {
  let d = 0;
  while (
    d < precision &&
    Math.abs(Math.round(step * 10 ** d) - step * 10 ** d) > 1e-9
  )
    d++;
  return d;
}
