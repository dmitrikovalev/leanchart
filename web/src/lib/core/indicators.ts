// Indicators for drawing, computed over the loaded bars. The formulas are
// docs/indicators.md, the same as server/internal/indicators; both are
// checked against testdata/indicators (indicators.test.ts), so the chart and
// the agent API show the same numbers. NaN means undefined.
//
// Every calculation can resume at any index i from the values it stored at
// i − 1, so a tick recomputes one bar, not the series.

export interface Bars {
  t: Float64Array;
  h: Float64Array;
  l: Float64Array;
  c: Float64Array;
  v: Float64Array;
  n: number;
}

export type IndicatorKind =
  "ema" | "sma" | "bb" | "vwap" | "rsi" | "macd" | "atr";

export interface IndicatorSpec {
  kind: IndicatorKind;
  n?: number;
}

/** "EMA 20", "BB 20 2", "RSI 14", "MACD 12 26 9", "VWAP", "ATR 14". */
export function indicatorLabel(s: IndicatorSpec): string {
  switch (s.kind) {
    case "bb":
      return `BB ${s.n ?? 20} 2`;
    case "macd":
      return "MACD 12 26 9";
    case "vwap":
      return "VWAP";
    default:
      return `${s.kind.toUpperCase()} ${s.n}`;
  }
}

export function parseIndicator(label: string): IndicatorSpec | null {
  const [name, a] = label.trim().split(/\s+/);
  const n = a ? Number(a) : undefined;
  switch (name?.toUpperCase()) {
    case "EMA":
      return n ? { kind: "ema", n } : null;
    case "SMA":
      return n ? { kind: "sma", n } : null;
    case "RSI":
      return { kind: "rsi", n: n ?? 14 };
    case "ATR":
      return { kind: "atr", n: n ?? 14 };
    case "BB":
      return { kind: "bb", n: n ?? 20 };
    case "MACD":
      return { kind: "macd" };
    case "VWAP":
      return { kind: "vwap" };
  }
  return null;
}

/** Overlays share the price scale; the others get a pane below it. */
export function isOverlay(kind: IndicatorKind): boolean {
  return kind === "ema" || kind === "sma" || kind === "bb" || kind === "vwap";
}

/** Growable output columns. */
class Cols {
  cols: Float64Array[];
  constructor(count: number) {
    this.cols = Array.from({ length: count }, () => new Float64Array(1024));
  }
  ensure(n: number): void {
    if (n <= this.cols[0]!.length) return;
    let cap = this.cols[0]!.length;
    while (cap < n) cap *= 2;
    this.cols = this.cols.map((c) => {
      const d = new Float64Array(cap);
      d.set(c);
      return d;
    });
  }
}

/** One indicator over one series. `out` names its drawable lines. */
export class Indicator {
  readonly label: string;
  readonly overlay: boolean;
  /** Drawable outputs, e.g. ["basis", "upper", "lower"]. */
  readonly lines: string[];
  private store: Cols;
  private names: string[];

  constructor(readonly spec: IndicatorSpec) {
    this.label = indicatorLabel(spec);
    this.overlay = isOverlay(spec.kind);
    switch (spec.kind) {
      case "bb":
        this.names = ["basis", "upper", "lower"];
        break;
      case "rsi":
        this.names = ["rsi", "up", "down"];
        break;
      case "macd":
        this.names = ["macd", "signal", "hist", "fast", "slow"];
        break;
      case "atr":
        this.names = ["atr", "tr"];
        break;
      case "vwap":
        this.names = ["vwap", "pv", "vol"];
        break;
      default:
        this.names = ["value"];
    }
    this.lines =
      spec.kind === "bb"
        ? ["basis", "upper", "lower"]
        : spec.kind === "macd"
          ? ["macd", "signal", "hist"]
          : [this.names[0]!];
    this.store = new Cols(this.names.length);
  }

  /** The output column `name` (valid up to the series length). */
  col(name: string): Float64Array {
    return this.store.cols[this.names.indexOf(name)]!;
  }

  /** Recomputes bars [from, b.n). from = 0 recomputes everything. */
  compute(b: Bars, from = 0): void {
    this.store.ensure(b.n);
    const o = this.store.cols;
    from = Math.max(0, Math.min(from, b.n));
    const s = this.spec;
    switch (s.kind) {
      case "sma":
        for (let i = from; i < b.n; i++) o[0]![i] = sma(b.c, i, s.n!);
        return;
      case "ema":
        smooth(b.c, o[0]!, from, b.n, s.n!, false, 0);
        return;
      case "bb":
        for (let i = from; i < b.n; i++)
          bb(b.c, i, s.n ?? 20, 2, o[0]!, o[1]!, o[2]!);
        return;
      case "rsi":
        rsi(b.c, o[1]!, o[2]!, o[0]!, from, b.n, s.n ?? 14);
        return;
      case "macd":
        macd(b.c, o, from, b.n);
        return;
      case "atr":
        for (let i = from; i < b.n; i++)
          o[1]![i] =
            i === 0
              ? b.h[0]! - b.l[0]!
              : Math.max(
                  b.h[i]! - b.l[i]!,
                  Math.abs(b.h[i]! - b.c[i - 1]!),
                  Math.abs(b.l[i]! - b.c[i - 1]!),
                );
        smooth(o[1]!, o[0]!, from, b.n, s.n ?? 14, true, 0);
        return;
      case "vwap":
        vwap(b, o[1]!, o[2]!, o[0]!, from);
        return;
    }
  }
}

function sma(x: Float64Array, i: number, n: number): number {
  if (i < n - 1) return NaN;
  let sum = 0;
  for (let j = i - n + 1; j <= i; j++) sum += x[j]!;
  return sum / n;
}

/**
 * EMA (wilder = false) or RMA (wilder = true) of x into out, seeded with the
 * SMA of the first n values at index start + n − 1; x must be defined from
 * `start` on.
 */
function smooth(
  x: Float64Array,
  out: Float64Array,
  from: number,
  to: number,
  n: number,
  wilder: boolean,
  start: number,
): void {
  const alpha = 2 / (n + 1);
  const seedAt = start + n - 1;
  for (let i = from; i < to; i++) {
    if (i < seedAt) out[i] = NaN;
    else if (i === seedAt) {
      let sum = 0;
      for (let j = start; j <= i; j++) sum += x[j]!;
      out[i] = sum / n;
    } else {
      const prev = out[i - 1]!;
      out[i] = wilder
        ? (prev * (n - 1) + x[i]!) / n
        : alpha * x[i]! + (1 - alpha) * prev;
    }
  }
}

function bb(
  c: Float64Array,
  i: number,
  n: number,
  k: number,
  basis: Float64Array,
  upper: Float64Array,
  lower: Float64Array,
): void {
  if (i < n - 1) {
    basis[i] = upper[i] = lower[i] = NaN;
    return;
  }
  let sum = 0;
  for (let j = i - n + 1; j <= i; j++) sum += c[j]!;
  const mean = sum / n;
  let m2 = 0;
  for (let j = i - n + 1; j <= i; j++) m2 += (c[j]! - mean) ** 2;
  const dev = k * Math.sqrt(m2 / n); // population σ (docs/indicators.md)
  basis[i] = mean;
  upper[i] = mean + dev;
  lower[i] = mean - dev;
}

function rsi(
  c: Float64Array,
  up: Float64Array,
  down: Float64Array,
  out: Float64Array,
  from: number,
  to: number,
  n: number,
): void {
  for (let i = from; i < to; i++) {
    if (i === 0) {
      up[0] = down[0] = out[0] = NaN;
      continue;
    }
    const ch = c[i]! - c[i - 1]!;
    const g = Math.max(ch, 0);
    const l = Math.max(-ch, 0);
    if (i < n) {
      up[i] = down[i] = out[i] = NaN;
      continue;
    }
    if (i === n) {
      let su = 0;
      let sd = 0;
      for (let j = 1; j <= n; j++) {
        const d = c[j]! - c[j - 1]!;
        su += Math.max(d, 0);
        sd += Math.max(-d, 0);
      }
      up[i] = su / n;
      down[i] = sd / n;
    } else {
      up[i] = (up[i - 1]! * (n - 1) + g) / n;
      down[i] = (down[i - 1]! * (n - 1) + l) / n;
    }
    out[i] =
      down[i] === 0
        ? 100
        : up[i] === 0
          ? 0
          : 100 - 100 / (1 + up[i]! / down[i]!);
  }
}

function macd(
  c: Float64Array,
  o: Float64Array[],
  from: number,
  to: number,
): void {
  const [m, sig, hist, fast, slow] = o as [
    Float64Array,
    Float64Array,
    Float64Array,
    Float64Array,
    Float64Array,
  ];
  smooth(c, fast, from, to, 12, false, 0);
  smooth(c, slow, from, to, 26, false, 0);
  for (let i = from; i < to; i++) m[i] = i < 25 ? NaN : fast[i]! - slow[i]!;
  smooth(m, sig, from, to, 9, false, 25);
  for (let i = from; i < to; i++) hist[i] = m[i]! - sig[i]!;
}

/** Session VWAP of hlc3, reset at 00:00 UTC (crypto and FX). */
function vwap(
  b: Bars,
  pv: Float64Array,
  vol: Float64Array,
  out: Float64Array,
  from: number,
): void {
  for (let i = from; i < b.n; i++) {
    const newSession =
      i === 0 ||
      Math.floor(b.t[i]! / 86400) !== Math.floor(b.t[i - 1]! / 86400);
    const p0 = newSession ? 0 : pv[i - 1]!;
    const v0 = newSession ? 0 : vol[i - 1]!;
    const v = b.v[i]!;
    pv[i] = p0 + ((b.h[i]! + b.l[i]! + b.c[i]!) / 3) * v;
    vol[i] = v0 + v;
    out[i] = Number.isNaN(vol[i]!) || vol[i] === 0 ? NaN : pv[i]! / vol[i]!;
  }
}
