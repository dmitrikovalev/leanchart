import { describe, expect, it } from "vitest";
import { CandleBuilder, LATE_BARS } from "./ticks";
import type { Bar, TickOutcome } from "./types";

const T = (iso: string) => Date.parse(iso) / 1000;
const at = (hms: string, ms = 0) => T(`2026-12-13T${hms}Z`) + ms / 1000;

function bar(o: TickOutcome): Bar {
  if (!o.bar) throw new Error(`no bar: ${o.status}`);
  return o.bar;
}

describe("CandleBuilder (port of server/internal/market Series.Apply)", () => {
  // TestSeriesBoundaryGapAndLateTicks
  it("handles boundaries, gaps, out-of-order and late ticks", () => {
    const b = new CandleBuilder("1m");
    expect(
      b.apply({ time: at("12:00:00"), price: 100, volume: 1 }).status,
    ).toBe("opened");
    b.apply({ time: at("12:00:30"), price: 103, volume: 1 });
    let o = b.apply({ time: at("12:00:59", 999), price: 101, volume: 1 }); // last millisecond
    expect(o.status).toBe("forming");
    expect(bar(o)).toMatchObject({
      time: at("12:00:00"),
      close: 101,
      high: 103,
      volume: 3,
    });

    // Exactly on the boundary: a new bar.
    o = b.apply({ time: at("12:01:00"), price: 102, volume: 2 });
    expect(o.status).toBe("opened");
    expect(bar(o).time).toBe(at("12:01:00"));

    // A gap: nothing in 12:02, the next tick at 12:03 opens 12:03.
    o = b.apply({ time: at("12:03:10"), price: 99, volume: 1 });
    expect(o.status).toBe("opened");
    expect(bar(o).time).toBe(at("12:03:00"));

    // Out of order inside the forming bar: high/low move, close does not.
    o = b.apply({ time: at("12:03:05"), price: 90, volume: 1 });
    expect(o).toMatchObject({ status: "forming", outOfOrder: true });
    expect(bar(o)).toMatchObject({ close: 99, low: 90, volume: 2 });

    // Late tick for the bar that just closed (12:01): revised.
    o = b.apply({ time: at("12:01:50"), price: 110, volume: 1 });
    expect(o).toMatchObject({ status: "revised", outOfOrder: false });
    expect(bar(o)).toMatchObject({
      time: at("12:01:00"),
      high: 110,
      close: 110,
      volume: 3,
    });

    // An older late tick for the same bar keeps its close.
    o = b.apply({ time: at("12:01:20"), price: 95, volume: 1 });
    expect(o).toMatchObject({ status: "revised", outOfOrder: true });
    expect(bar(o)).toMatchObject({ close: 110, low: 95 });

    // A late tick for a minute with no bar (the gap): dropped.
    expect(
      b.apply({ time: at("12:02:30"), price: 100, volume: 1 }).status,
    ).toBe("dropped");

    // A late tick beyond LATE_BARS closed bars: dropped.
    b.apply({ time: at("12:04:00"), price: 100, volume: 1 });
    b.apply({ time: at("12:05:00"), price: 100, volume: 1 });
    expect(LATE_BARS).toBe(2);
    expect(
      b.apply({ time: at("12:00:10"), price: 100, volume: 1 }).status,
    ).toBe("dropped");
    // 12:03 is still one of the last two closed bars (12:03, 12:04).
    expect(
      b.apply({ time: at("12:03:30"), price: 100, volume: 1 }).status,
    ).toBe("revised");
  });

  // TestSeriesWithoutVolumeStaysNaN
  it("keeps volume NaN when ticks carry none", () => {
    const b = new CandleBuilder("1m");
    b.apply({ time: at("12:00:00"), price: 100 });
    const o = b.apply({ time: at("12:00:01"), price: 101 });
    expect(Number.isNaN(bar(o).volume)).toBe(true);
  });

  it("ignores a tick equal to the last applied one", () => {
    const b = new CandleBuilder("1m");
    b.apply({ time: at("12:00:00"), price: 100, volume: 2 });
    const dup = b.apply({ time: at("12:00:00"), price: 100, volume: 2 });
    expect(dup).toEqual({ status: "duplicate", bar: null, outOfOrder: false });
    // Same time and price but another volume is a different trade.
    expect(
      bar(b.apply({ time: at("12:00:00"), price: 100, volume: 3 })).volume,
    ).toBe(5);
  });

  it("takes the rise of dayVolume, so replays and late readings add nothing", () => {
    const b = new CandleBuilder("1m");
    expect(
      bar(b.apply({ time: at("12:00:00"), price: 1, dayVolume: 1000 })).volume,
    ).toBe(0); // base
    expect(
      bar(b.apply({ time: at("12:00:10"), price: 1, dayVolume: 1010 })).volume,
    ).toBe(10);
    expect(
      bar(b.apply({ time: at("12:00:20"), price: 1, dayVolume: 1030 })).volume,
    ).toBe(30);
    // A replayed older reading: nothing added, and the base stays at 1030.
    expect(
      bar(b.apply({ time: at("12:00:15"), price: 2, dayVolume: 1010 })).volume,
    ).toBe(30);
    expect(
      bar(b.apply({ time: at("12:00:30"), price: 1, dayVolume: 1035 })).volume,
    ).toBe(35);
    // The next bar starts from the running total.
    expect(
      bar(b.apply({ time: at("12:01:00"), price: 1, dayVolume: 1040 })).volume,
    ).toBe(5);
  });

  it("starts a new session when dayVolume falls on a later day", () => {
    const b = new CandleBuilder("1m");
    b.apply({ time: T("2026-12-12T20:59:00Z"), price: 1, dayVolume: 5000 });
    b.apply({ time: T("2026-12-12T20:59:30Z"), price: 1, dayVolume: 5100 });
    const o = b.apply({
      time: T("2026-12-13T14:30:00Z"),
      price: 1,
      dayVolume: 40,
    }); // next session
    expect(bar(o)).toMatchObject({ volume: 0 });
    expect(
      bar(b.apply({ time: T("2026-12-13T14:30:20Z"), price: 1, dayVolume: 70 }))
        .volume,
    ).toBe(30);
  });

  it("revises seeded bars, whose latest tick time is unknown", () => {
    const b = new CandleBuilder("1m");
    const mk = (hm: string, c: number): Bar => ({
      time: at(hm),
      open: c,
      high: c,
      low: c,
      close: c,
      volume: 10,
    });
    b.seed([mk("11:57:00", 1), mk("11:58:00", 2), mk("11:59:00", 3)], true);
    // The forming 11:59 bar: any tick sets the close.
    expect(
      bar(b.apply({ time: at("11:59:01"), price: 4, volume: 1 })),
    ).toMatchObject({ close: 4, high: 4, volume: 11 });
    // The two seeded closed bars (11:57, 11:58) can still be revised.
    expect(b.apply({ time: at("11:58:30"), price: 9, volume: 1 }).status).toBe(
      "revised",
    );
    b.apply({ time: at("12:00:00"), price: 5 }); // 11:59 closes; closed = 11:58, 11:59
    expect(b.apply({ time: at("11:57:30"), price: 9 }).status).toBe("dropped");

    // Seeded without a forming bar: the next newer tick opens one.
    const c = new CandleBuilder("5m");
    c.seed([mk("11:50:00", 1), mk("11:55:00", 2)], false);
    expect(c.apply({ time: at("11:56:00"), price: 3 }).status).toBe("revised");
    expect(c.apply({ time: at("12:00:00"), price: 3 }).status).toBe("opened");
  });

  it("returns fresh bar objects", () => {
    const b = new CandleBuilder("1m");
    const first = bar(b.apply({ time: at("12:00:00"), price: 1 }));
    first.close = 999;
    expect(bar(b.apply({ time: at("12:00:01"), price: 2 })).open).toBe(1);
  });

  it("works with fractional seconds and coarse timeframes", () => {
    const b = new CandleBuilder("1h");
    b.apply({ time: at("12:59:59", 999), price: 1 });
    expect(bar(b.apply({ time: at("13:00:00"), price: 2 })).time).toBe(
      at("13:00:00"),
    );
    const w = new CandleBuilder("1W");
    expect(
      bar(w.apply({ time: T("2026-12-13T23:59:59Z"), price: 1 })).time,
    ).toBe(T("2026-12-07T00:00:00Z"));
  });

  it("takes the open from the earliest tick, except in a seeded bar", () => {
    const b = new CandleBuilder("1m");
    b.apply({ time: at("12:00:20"), price: 5 });
    const o = b.apply({ time: at("12:00:05"), price: 4 }); // happened first, arrived second
    expect(bar(o)).toMatchObject({ open: 4, close: 5, low: 4, high: 5 });
    expect(o.outOfOrder).toBe(true);
    const s = new CandleBuilder("1m");
    s.seed(
      [
        {
          time: at("12:00:00"),
          open: 10,
          high: 10,
          low: 10,
          close: 10,
          volume: NaN,
        },
      ],
      true,
    );
    expect(bar(s.apply({ time: at("12:00:01"), price: 9 }))).toMatchObject({
      open: 10,
      close: 9,
      low: 9,
    });
  });
});
