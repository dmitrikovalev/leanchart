// Timeframe ladder, bar boundaries and bar aggregation. Pure: no DOM, no
// clock. The Go server mirrors these rules (server/internal/market); the
// vectors in testdata/aggregation/ladder.json keep the two in step.
//
// Times: bar open times are Unix seconds (UTC).

export const TFS = [
  "1m",
  "5m",
  "15m",
  "30m",
  "1h",
  "4h",
  "1D",
  "1W",
  "1M",
] as const;
export type TF = (typeof TFS)[number];

const SECONDS: Record<TF, number> = {
  "1m": 60,
  "5m": 300,
  "15m": 900,
  "30m": 1800,
  "1h": 3600,
  "4h": 14400,
  "1D": 86400,
  "1W": 604800,
  "1M": 0,
};

/** Weeks open on Monday 00:00 UTC (the Unix epoch was a Thursday). */
export const WEEK_ORIGIN = 4 * 86400;

/** Accepts the ladder names and the aliases of the Go side ("D", "W", "1d"). */
export function parseTF(s: string): TF | null {
  if ((TFS as readonly string[]).includes(s)) return s as TF;
  switch (s) {
    case "D":
    case "d":
    case "1d":
      return "1D";
    case "W":
    case "w":
    case "1w":
      return "1W";
    case "M":
    case "1mo":
      return "1M";
  }
  return null;
}

/** Nominal length in seconds; a month counts as 30 days. */
export function tfSeconds(tf: TF): number {
  return tf === "1M" ? 30 * 86400 : SECONDS[tf];
}

/** Index of tf on the ladder, finest first. */
export function tfRank(tf: TF): number {
  return TFS.indexOf(tf);
}

/** Open time of the bar of tf that contains t (Unix seconds). */
export function tfStart(tf: TF, t: number): number {
  if (tf === "1M") {
    const d = new Date(t * 1000);
    return Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), 1) / 1000;
  }
  const s = SECONDS[tf];
  if (tf === "1W") return Math.floor((t - WEEK_ORIGIN) / s) * s + WEEK_ORIGIN;
  return Math.floor(t / s) * s;
}

/** Open time of the bar after the one opening at open. */
export function tfNext(tf: TF, open: number): number {
  if (tf === "1M") {
    const d = new Date(open * 1000);
    return Date.UTC(d.getUTCFullYear(), d.getUTCMonth() + 1, 1) / 1000;
  }
  return open + SECONDS[tf];
}

/** Bars as columns. v is NaN when the source has no volume. */
export interface Columns {
  t: Float64Array;
  o: Float64Array;
  h: Float64Array;
  l: Float64Array;
  c: Float64Array;
  v: Float64Array;
  n: number;
}

export function emptyColumns(capacity: number): Columns {
  return {
    t: new Float64Array(capacity),
    o: new Float64Array(capacity),
    h: new Float64Array(capacity),
    l: new Float64Array(capacity),
    c: new Float64Array(capacity),
    v: new Float64Array(capacity),
    n: 0,
  };
}

/**
 * Builds bars of tf from finer, ascending bars [from, to) of src (plan D10:
 * instant local aggregation when switching to a coarser timeframe). Exact
 * over the loaded range, like server/internal/market.Aggregate.
 */
export function aggregate(src: Columns, tf: TF, from = 0, to = src.n): Columns {
  const out = emptyColumns(Math.max(1, to - from));
  let k = -1;
  for (let i = from; i < to; i++) {
    const open = tfStart(tf, src.t[i]!);
    if (k >= 0 && out.t[k] === open) {
      out.h[k] = Math.max(out.h[k]!, src.h[i]!);
      out.l[k] = Math.min(out.l[k]!, src.l[i]!);
      out.c[k] = src.c[i]!;
      const v = src.v[i]!;
      if (!Number.isNaN(v))
        out.v[k] = Number.isNaN(out.v[k]!) ? v : out.v[k]! + v;
      continue;
    }
    k++;
    out.t[k] = open;
    out.o[k] = src.o[i]!;
    out.h[k] = src.h[i]!;
    out.l[k] = src.l[i]!;
    out.c[k] = src.c[i]!;
    out.v[k] = src.v[i]!;
  }
  out.n = k + 1;
  return out;
}
