import { describe, expect, it } from "vitest";
import {
  HEARTBEAT_MESSAGE,
  parseDatetime,
  parsePriceEvent,
  parseTimeSeries,
  priceSocketUrl,
  subscribeMessage,
  timeSeriesUrl,
  TwelveDataError,
} from "./twelvedata";

// Bodies copied from docs/twelvedata-api.md.
const aapl = {
  meta: {
    symbol: "AAPL",
    interval: "1min",
    currency: "USD",
    exchange_timezone: "America/New_York",
    exchange: "NASDAQ",
    mic_code: "XNAS",
    type: "Common Stock",
  },
  values: [
    {
      datetime: "2021-09-16 15:59:00",
      open: "148.73500",
      high: "148.86000",
      low: "148.73000",
      close: "148.85001",
      volume: "624277",
    },
  ],
  status: "ok",
};

describe("Twelve Data adapter", () => {
  it("parses time_series into ascending bars in Unix seconds", () => {
    const bars = parseTimeSeries(aapl);
    expect(bars).toEqual([
      {
        time: Date.UTC(2021, 8, 16, 15, 59) / 1000,
        open: 148.735,
        high: 148.86,
        low: 148.73,
        close: 148.85001,
        volume: 624277,
      },
    ]);
  });

  it("sorts, deduplicates, skips broken rows and drops all-zero volume", () => {
    const body = JSON.stringify({
      meta: { interval: "1day", exchange_timezone: "UTC" },
      status: "ok",
      values: [
        {
          datetime: "2026-12-13",
          open: "46500.25",
          high: "46600",
          low: "46400",
          close: "46590.85",
          volume: "0",
        },
        {
          datetime: "2026-12-12",
          open: "46000.1",
          high: "47000",
          low: "45000",
          close: "46500.25",
          volume: "0",
        },
        {
          datetime: "2026-12-12",
          open: "46000.1",
          high: "47100",
          low: "45000",
          close: "46500.25",
          volume: "0",
        }, // repeated: the later wins
        { datetime: "garbage", open: "1", close: "1" },
        { datetime: "2026-12-11", open: "", close: "1" },
      ],
    });
    const bars = parseTimeSeries(body);
    expect(bars.map((b) => b.time)).toEqual([
      Date.UTC(2026, 11, 12) / 1000,
      Date.UTC(2026, 11, 13) / 1000,
    ]);
    expect(bars[0]!.high).toBe(47100);
    expect(bars.every((b) => b.volume === null)).toBe(true); // crypto: no volume, never zero
  });

  it("moves daily and longer bars to the chart's buckets when given a timeframe", () => {
    const body = {
      status: "ok",
      values: [
        // A week dated on a Sunday (exchange calendar) and one on a Monday.
        { datetime: "2026-12-06", open: "1", high: "2", low: "0.5", close: "1.5", volume: "0" },
        { datetime: "2026-11-30", open: "1", high: "2", low: "0.5", close: "1.5", volume: "0" },
      ],
    };
    const raw = parseTimeSeries(body).map((b) => b.time);
    expect(raw).toEqual([Date.UTC(2026, 10, 30) / 1000, Date.UTC(2026, 11, 6) / 1000]);
    const weeks = parseTimeSeries(body, "1W").map((b) => b.time);
    // Sunday 6 Dec belongs to the week that opens on Monday 30 Nov: one bar.
    expect(weeks).toEqual([Date.UTC(2026, 10, 30) / 1000]);
    const months = parseTimeSeries(
      { status: "ok", values: [{ datetime: "2026-12-13", open: "1", high: "1", low: "1", close: "1" }] },
      "1M",
    ).map((b) => b.time);
    expect(months).toEqual([Date.UTC(2026, 11, 1) / 1000]);
  });

  it("throws Twelve Data's errors", () => {
    expect(() =>
      parseTimeSeries({
        code: 429,
        message: "You have run out of API credits",
        status: "error",
      }),
    ).toThrow(TwelveDataError);
    try {
      parseTimeSeries('{"code":401,"message":"bad key","status":"error"}');
    } catch (e) {
      expect((e as TwelveDataError).code).toBe(401);
    }
  });

  it("parses datetimes", () => {
    expect(parseDatetime("2026-12-13 12:12:00")).toBe(
      Date.UTC(2026, 11, 13, 12, 12) / 1000,
    );
    expect(parseDatetime("2026-12-13")).toBe(Date.UTC(2026, 11, 13) / 1000);
    expect(parseDatetime("13.12.2026")).toBeNull();
  });

  it("turns price events into ticks", () => {
    const withVolume =
      '{"event":"price","symbol":"AAPL","currency":"USD","exchange":"NASDAQ","type":"Common Stock","timestamp":1592249566,"price":342.0157,"day_volume":27631112}';
    expect(parsePriceEvent(withVolume)).toEqual({
      time: 1592249566,
      price: 342.0157,
      dayVolume: 27631112,
    });
    const fx = {
      event: "price",
      symbol: "XAU/USD",
      currency: "USD",
      type: "Physical Currency",
      timestamp: 1647950462,
      price: 1925.18,
      bid: 1925.05,
      ask: 1925.32,
    };
    expect(parsePriceEvent(fx)).toEqual({ time: 1647950462, price: 1925.18 });
    expect(parsePriceEvent(fx, "BTC/USD")).toBeNull();
    for (const other of [
      '{"event":"subscribe-status","status":"ok","success":[],"fails":[]}',
      '{"event":"heartbeat","status":"ok"}',
      '{"event":"price","symbol":"X"}',
      "not json",
      null,
    ]) {
      expect(parsePriceEvent(other)).toBeNull();
    }
  });

  it("builds requests in the form the parsers expect", () => {
    const u = new URL(
      timeSeriesUrl({
        symbol: "BTC/USD",
        timeframe: "1m",
        start: Date.UTC(2026, 11, 13, 12) / 1000,
        end: Date.UTC(2026, 11, 13, 13) / 1000,
        outputsize: 9000,
        apikey: "k",
      }),
    );
    expect(u.origin + u.pathname).toBe(
      "https://api.twelvedata.com/time_series",
    );
    expect(Object.fromEntries(u.searchParams)).toEqual({
      symbol: "BTC/USD",
      interval: "1min",
      order: "asc",
      timezone: "UTC",
      outputsize: "5000",
      start_date: "2026-12-13 12:00:00",
      end_date: "2026-12-13 13:00:00",
      apikey: "k",
    });
    expect(JSON.parse(subscribeMessage(["BTC/USD", "ETH/USD"]))).toEqual({
      action: "subscribe",
      params: { symbols: "BTC/USD,ETH/USD" },
    });
    expect(JSON.parse(HEARTBEAT_MESSAGE)).toEqual({ action: "heartbeat" });
    expect(priceSocketUrl("a b")).toBe(
      "wss://ws.twelvedata.com/v1/quotes/price?apikey=a%20b",
    );
  });
});
