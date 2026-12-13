import { tfSeconds, WEEK_ORIGIN, type TF } from "../../lib/core/timeframe";

// Binary history tiles (plan D7). Layout: server/internal/tiles/tile.go.

/** Bar slots per history tile (plan D7). */
export const TILE_BARS = 5000;

export function tileIndex(tf: TF, t: number): number {
  if (tf === "1M") {
    const d = new Date(t * 1000);
    return Math.floor((d.getUTCFullYear() * 12 + d.getUTCMonth()) / TILE_BARS);
  }
  const span = tfSeconds(tf) * TILE_BARS;
  if (tf === "1W") return Math.floor((t - WEEK_ORIGIN) / span);
  return Math.floor(t / span);
}

/** Open-time range [from, to) of tile i. */
export function tileSpan(tf: TF, i: number): [number, number] {
  if (tf === "1M") {
    const month = (n: number) =>
      Date.UTC(Math.floor(n / 12), n - Math.floor(n / 12) * 12, 1) / 1000;
    return [month(i * TILE_BARS), month((i + 1) * TILE_BARS)];
  }
  const span = tfSeconds(tf) * TILE_BARS;
  const origin = tf === "1W" ? WEEK_ORIGIN : 0;
  return [i * span + origin, (i + 1) * span + origin];
}

const HEADER = 32;
export const FLAG_VOLUME = 1;
export const FLAG_COMPLETE = 2;

export interface Tile {
  from: number;
  to: number;
  flags: number;
  n: number;
  t: Float64Array;
  o: Float64Array;
  h: Float64Array;
  l: Float64Array;
  c: Float64Array;
  v: Float64Array;
}

/** Views the columns of a tile in place: no parsing, no copy. */
export function decodeTile(buf: ArrayBuffer): Tile {
  const head = new DataView(buf, 0, HEADER);
  const magic = String.fromCharCode(
    head.getUint8(0),
    head.getUint8(1),
    head.getUint8(2),
    head.getUint8(3),
  );
  if (magic !== "CHT1") throw new Error("not a tile");
  const n = head.getUint32(4, true);
  if (buf.byteLength !== HEADER + 48 * n) throw new Error("truncated tile");
  const col = (k: number) => new Float64Array(buf, HEADER + k * 8 * n, n);
  return {
    flags: head.getUint32(8, true),
    from: head.getFloat64(16, true),
    to: head.getFloat64(24, true),
    n,
    t: col(0),
    o: col(1),
    h: col(2),
    l: col(3),
    c: col(4),
    v: col(5),
  };
}

/** Fetches the tile that holds bars opening just before `before`. */
export async function fetchTileBefore(
  symbol: string,
  tf: TF,
  before: number,
  signal?: AbortSignal,
): Promise<Tile> {
  const i = tileIndex(tf, before - 1);
  const url = `/api/tiles?s=${encodeURIComponent(symbol)}&tf=${encodeURIComponent(tf)}&i=${i}`;
  const res = await fetch(url, { signal });
  if (!res.ok) throw new Error(`tile ${symbol} ${tf} ${i}: HTTP ${res.status}`);
  return decodeTile(await res.arrayBuffer());
}
