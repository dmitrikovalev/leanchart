// Twelve Data adapter: pure functions from Twelve Data's formats to the
// chart's (docs/twelvedata-api.md). No network, no DOM: the host fetches and
// opens the socket, then passes what it receives through these.
//
//   const res = await fetch(timeSeriesUrl({ symbol: "BTC/USD", timeframe: "1m", apikey }));
//   chart.setHistory(parseTimeSeries(await res.json()));
//   ws.onmessage = (e) => { const t = parsePriceEvent(e.data); if (t) chart.pushTick(t); };
//
// A key used in a browser is visible to that browser's user. Data from
// Twelve Data must be shown with "Data provided by Twelve Data".

import { tfStart, type TF } from "../core/timeframe";
import type { BarInput, Tick } from "../core/types";

/** Twelve Data's interval names for the chart's timeframes. */
export const TWELVE_DATA_INTERVAL: Record<TF, string> = {
  "1m": "1min",
  "5m": "5min",
  "15m": "15min",
  "30m": "30min",
  "1h": "1h",
  "4h": "4h",
  "1D": "1day",
  "1W": "1week",
  "1M": "1month",
};

export interface TimeSeriesRequest {
  symbol: string;
  timeframe: TF;
  /** 1–5000; Twelve Data's default is 30. */
  outputsize?: number;
  /** Unix seconds; with both, the range [start, end]. */
  start?: number;
  end?: number;
  apikey?: string;
  base?: string;
}

const pad = (n: number) => String(n).padStart(2, "0");
function utcStamp(t: number): string {
  const d = new Date(t * 1000);
  return `${d.getUTCFullYear()}-${pad(d.getUTCMonth() + 1)}-${pad(d.getUTCDate())} ${pad(d.getUTCHours())}:${pad(d.getUTCMinutes())}:${pad(d.getUTCSeconds())}`;
}

/**
 * The time_series URL with the settings parseTimeSeries expects:
 * order=asc and timezone=UTC (intraday times then need no conversion).
 */
export function timeSeriesUrl(r: TimeSeriesRequest): string {
  const q = new URLSearchParams({
    symbol: r.symbol,
    interval: TWELVE_DATA_INTERVAL[r.timeframe],
    order: "asc",
    timezone: "UTC",
    outputsize: String(
      Math.min(5000, Math.max(1, Math.round(r.outputsize ?? 5000))),
    ),
  });
  if (r.start !== undefined) q.set("start_date", utcStamp(r.start));
  if (r.end !== undefined) q.set("end_date", utcStamp(r.end));
  if (r.apikey) q.set("apikey", r.apikey);
  return `${r.base ?? "https://api.twelvedata.com"}/time_series?${q.toString()}`;
}

/** Twelve Data's error body: { code, message, status: "error" }. */
export class TwelveDataError extends Error {
  constructor(
    readonly code: number,
    message: string,
  ) {
    super(`Twelve Data ${code}: ${message}`);
    this.name = "TwelveDataError";
  }
}

interface TimeSeriesBody {
  status?: string;
  code?: number;
  message?: string;
  meta?: { exchange_timezone?: string; interval?: string };
  values?: Record<string, string | null | undefined>[];
}

/**
 * Bars from a time_series response, oldest first, times in Unix seconds
 * (UTC) at the bar's open.
 *
 * - Values are strings and are parsed; a bar without open or close is skipped.
 * - Intraday `datetime` is read as UTC (request with timezone=UTC, as
 *   timeSeriesUrl does). Daily and longer bars are calendar dates and are
 *   placed at 00:00 UTC of that date, whatever the exchange's time zone.
 * - Volume is kept only if some bar has a positive volume: Twelve Data sends
 *   0 or nothing for instruments without volume (crypto, FX), and a missing
 *   volume must not read as zero.
 * - With `timeframe`, every time is moved to the start of the chart's bucket
 *   (weeks from Monday 00:00 UTC, months from the 1st), as our server does:
 *   Twelve Data dates daily and longer bars in the exchange's local calendar,
 *   and a week dated on another day would sit beside the bar the live ticks
 *   open for the same week.
 *
 * @throws TwelveDataError for an error body.
 */
export function parseTimeSeries(body: unknown, timeframe?: TF): BarInput[] {
  const b = (
    typeof body === "string" ? JSON.parse(body) : body
  ) as TimeSeriesBody;
  if (!b || typeof b !== "object")
    throw new TwelveDataError(0, "not a time_series response");
  if (b.status === "error")
    throw new TwelveDataError(b.code ?? 0, b.message ?? "error");
  const out: BarInput[] = [];
  let anyVolume = false;
  for (const v of b.values ?? []) {
    const raw = parseDatetime(v.datetime ?? "");
    const time = raw === null || !timeframe ? raw : tfStart(timeframe, raw);
    const open = num(v.open);
    const close = num(v.close);
    if (time === null || Number.isNaN(open) || Number.isNaN(close)) continue;
    const high = num(v.high);
    const low = num(v.low);
    const volume = num(v.volume);
    if (volume > 0) anyVolume = true;
    out.push({
      time,
      open,
      high: Number.isNaN(high) ? Math.max(open, close) : high,
      low: Number.isNaN(low) ? Math.min(open, close) : low,
      close,
      volume: Number.isNaN(volume) ? null : volume,
    });
  }
  if (!anyVolume) for (const bar of out) bar.volume = null;
  out.sort((x, y) => x.time - y.time);
  // Duplicates by open time (or by bucket, with a timeframe): keep the last.
  const dedup: BarInput[] = [];
  for (const bar of out) {
    if (dedup.length > 0 && dedup[dedup.length - 1]!.time === bar.time)
      dedup[dedup.length - 1] = bar;
    else dedup.push(bar);
  }
  return dedup;
}

function num(s: string | null | undefined): number {
  if (s === null || s === undefined || s === "") return NaN;
  const x = Number(s);
  return Number.isFinite(x) ? x : NaN;
}

/** "2021-09-16 15:59:00" (UTC) or "2021-09-16" (a calendar date) to Unix seconds. */
export function parseDatetime(s: string): number | null {
  const m =
    /^(\d{4})-(\d{2})-(\d{2})(?:[ T](\d{2}):(\d{2})(?::(\d{2}))?)?$/.exec(
      s.trim(),
    );
  if (!m) return null;
  const [, y, mo, d, h = "0", mi = "0", se = "0"] = m;
  const t = Date.UTC(+y!, +mo! - 1, +d!, +h, +mi, +se);
  return Number.isNaN(t) ? null : t / 1000;
}

interface PriceEvent {
  event?: string;
  symbol?: string;
  timestamp?: number;
  price?: number | string;
  day_volume?: number | string | null;
}

/**
 * A tick from a WebSocket message, or null for anything that is not a usable
 * `price` event (subscribe-status, heartbeat answers, errors).
 * `timestamp` is Unix seconds; `day_volume`, when present, is the session's
 * running volume and becomes `dayVolume` (the chart takes its rise).
 * With `symbol`, events of other symbols are ignored.
 */
export function parsePriceEvent(
  message: unknown,
  symbol?: string,
): Tick | null {
  let e: PriceEvent;
  try {
    e = (
      typeof message === "string" ? JSON.parse(message) : message
    ) as PriceEvent;
  } catch {
    return null;
  }
  if (!e || typeof e !== "object" || e.event !== "price") return null;
  if (symbol !== undefined && e.symbol !== symbol) return null;
  const price = typeof e.price === "string" ? Number(e.price) : e.price;
  const time = e.timestamp;
  if (
    typeof time !== "number" ||
    !Number.isFinite(time) ||
    typeof price !== "number" ||
    !Number.isFinite(price)
  )
    return null;
  const tick: Tick = { time, price };
  const dv =
    e.day_volume === null || e.day_volume === undefined
      ? NaN
      : Number(e.day_volume);
  if (Number.isFinite(dv)) tick.dayVolume = dv;
  return tick;
}

/** The WebSocket URL; the key may also go in the X-TD-APIKEY header where the client can set headers. */
export function priceSocketUrl(apikey?: string): string {
  const base = "wss://ws.twelvedata.com/v1/quotes/price";
  return apikey ? `${base}?apikey=${encodeURIComponent(apikey)}` : base;
}

/** The subscribe message for symbols like "BTC/USD". */
export function subscribeMessage(symbols: string[]): string {
  return JSON.stringify({
    action: "subscribe",
    params: { symbols: symbols.join(",") },
  });
}

/** Send every ~10 seconds to keep the socket open (Twelve Data's docs). */
export const HEARTBEAT_MESSAGE = JSON.stringify({ action: "heartbeat" });
