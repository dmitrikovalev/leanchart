import { describe, expect, it } from "vitest";
import { toColumns } from "./bars";
import { ChartModel, type ModelOptions } from "./model";
import { aggregate, type TF } from "./timeframe";
import type { Bar } from "./types";

const T0 = 1_797_120_000; // a whole hour, so 1m, 5m and 1h buckets start here

function history(n: number, from = T0, skip: number[] = []): Bar[] {
  const bars: Bar[] = [];
  for (let i = 0; i < n; i++) {
    if (skip.includes(i)) continue;
    const o = 100 + i;
    bars.push({ time: from + i * 60, open: o, high: o + 2, low: o - 1, close: o + 1, volume: 5 });
  }
  return bars;
}

function make(over: Partial<ModelOptions> = {}) {
  const log: { tf: TF; derived: boolean; auto: boolean }[] = [];
  const m = new ChartModel(
    {
      timeframe: "1m",
      timeframes: ["1m"],
      precision: 2,
      volume: true,
      continuous: true,
      autoTimeframe: false,
      title: "",
      watermark: "",
      maxBars: 1_000_000,
      staleAfterMs: 15_000,
      ...over,
    },
    {
      invalidate() {},
      timeframe: (e) => log.push({ tf: e.timeframe, derived: e.derived, auto: e.auto }),
    },
  );
  m.resize(1000, 600, 1);
  m.layout(40);
  return { m, log };
}

/** One frame without drawing. */
function frame(m: ChartModel, now = 0): void {
  m.advance(now);
  m.layout(40);
  m.prepare();
  m.endFrame();
}

const times = (m: ChartModel, tf?: TF) => {
  const s = tf ? m.storeOf(tf)! : m.store!;
  return Array.from(s.t.subarray(0, s.n));
};

describe("history then live ticks", () => {
  it("continues the last history bar when the tick is in its bucket", () => {
    const { m } = make();
    m.setHistory(toColumns(history(10)));
    m.pushTick({ time: T0 + 9 * 60 + 30, price: 200, volume: 1 }, 1);
    const s = m.store!;
    expect(s.n).toBe(10);
    expect(s.c[9]).toBe(200);
    expect(s.h[9]).toBe(200);
    expect(s.o[9]).toBe(109); // the host's open stays
    expect(m.integrity().revised).toBe(0);
  });

  it("opens the next bar on a boundary and leaves no bar for an empty bucket", () => {
    const { m } = make();
    m.setHistory(toColumns(history(10)));
    m.pushTick({ time: T0 + 10 * 60, price: 111 }, 1);
    m.pushTick({ time: T0 + 13 * 60 + 5, price: 112 }, 2);
    expect(times(m).slice(-2)).toEqual([T0 + 600, T0 + 780]);
    expect(m.integrity().gaps).toBe(1);
  });

  it("counts duplicates, out-of-order and too-late ticks", () => {
    const { m } = make();
    m.setHistory(toColumns(history(10)));
    const tick = { time: T0 + 10 * 60 + 20, price: 120, volume: 1 };
    m.pushTick(tick, 1);
    m.pushTick({ ...tick }, 2); // a replay
    m.pushTick({ time: T0 + 10 * 60 + 10, price: 90, volume: 1 }, 3); // older, same bar
    m.pushTick({ time: T0 + 60, price: 1, volume: 1 }, 4); // far too late
    const i = m.integrity();
    expect(i.duplicates).toBe(1);
    expect(i.outOfOrder).toBe(1);
    expect(i.lateDropped).toBe(1);
    const s = m.store!;
    expect(s.c[s.n - 1]).toBe(120); // the older tick did not move the close
    expect(s.l[s.n - 1]).toBe(90); // but it does count for the low
    expect(s.l[1]).toBe(100); // the dropped tick changed nothing
  });

  it("marks a closed bar changed by a late tick as revised", () => {
    const { m } = make();
    m.setHistory(toColumns(history(10)));
    m.pushTick({ time: T0 + 10 * 60 + 1, price: 111 }, 1);
    m.pushTick({ time: T0 + 11 * 60 + 1, price: 112 }, 2);
    m.pushTick({ time: T0 + 10 * 60 + 50, price: 150 }, 3); // late, one bar back
    expect(m.integrity().revised).toBe(1);
    expect(m.store!.h[m.store!.n - 2]).toBe(150);
  });
});

describe("timeframes", () => {
  it("derives a coarser timeframe at once and keeps it live from ticks", () => {
    const { m, log } = make();
    m.setHistory(toColumns(history(30)));
    m.setTimeframe("5m");
    expect(log).toEqual([{ tf: "5m", derived: true, auto: false }]);
    expect(m.store!.n).toBe(6);
    for (let k = 0; k < 400; k++)
      m.pushTick({ time: T0 + 30 * 60 + k * 3, price: 130 + Math.sin(k) * 5, volume: 1 }, k);
    // The 5m bars must equal the aggregation of the 1m bars at every moment.
    const one = m.storeOf("1m")!;
    const want = aggregate(one, "5m");
    const got = m.store!;
    expect(got.n).toBe(want.n);
    for (let i = 0; i < want.n; i++) {
      expect(got.t[i]).toBe(want.t[i]);
      expect(got.o[i]).toBe(want.o[i]);
      expect(got.h[i]).toBe(want.h[i]);
      expect(got.l[i]).toBe(want.l[i]);
      expect(got.c[i]).toBe(want.c[i]);
      expect(got.v[i]).toBeCloseTo(want.v[i]!, 9);
    }
  });

  it("keeps a derived timeframe in step with pushed bars", () => {
    const { m } = make();
    m.setHistory(toColumns(history(30)));
    m.setTimeframe("5m");
    m.pushBar({ time: T0 + 29 * 60, open: 129, high: 500, low: 128, close: 400, volume: 9 }, "1m", 1);
    const s = m.store!;
    expect(s.h[s.n - 1]).toBe(500);
    expect(s.c[s.n - 1]).toBe(400);
  });

  it("lets the host replace derived bars with its own", () => {
    const { m } = make();
    m.setHistory(toColumns(history(30)));
    m.setTimeframe("5m");
    const own = [{ time: T0, open: 1, high: 2, low: 0, close: 1, volume: 1 }];
    m.setHistory(toColumns(own), "5m");
    expect(m.store!.n).toBe(1);
    m.setTimeframe("1m");
    m.setTimeframe("5m"); // host bars are kept, not derived again
    expect(m.store!.o[0]).toBe(1);
  });

  it("keeps the centre time across a switch when the view is in the past", () => {
    const { m } = make();
    m.setHistory(toColumns(history(3000)));
    frame(m);
    m.panBy(8000);
    frame(m);
    const before = m.visibleRange()!;
    const centre = (before.from + before.to) / 2;
    m.setTimeframe("5m");
    frame(m);
    const after = m.visibleRange()!;
    expect(after.following).toBe(false);
    expect(Math.abs((after.from + after.to) / 2 - centre)).toBeLessThan(10 * 60);
  });

  it("semantic zoom steps along the ladder and back", () => {
    const { m, log } = make({ autoTimeframe: true });
    m.setHistory(toColumns(history(3000)));
    frame(m);
    for (let k = 0; k < 6; k++) m.zoomAt(0.8, 500);
    expect(m.tf).toBe("5m");
    expect(log.at(-1)).toEqual({ tf: "5m", derived: true, auto: true });
    for (let k = 0; k < 12; k++) m.zoomAt(1.25, 500);
    expect(m.tf).toBe("1m");
  });
});

describe("review fixes (2026-12-13)", () => {
  it("a late tick does not make a derived timeframe differ from its source", () => {
    const { m } = make();
    m.setHistory(toColumns(history(30)));
    m.setTimeframe("5m");
    for (let k = 0; k < 6; k++) m.pushTick({ time: T0 + 30 * 60 + k * 60 + 1, price: 100 }, 1);
    // About 4 minutes late: outside the 2-bar window of 1m.
    m.pushTick({ time: T0 + 31 * 60 + 30, price: 150 }, 2);
    const shown = Array.from(m.store!.h.subarray(0, m.store!.n));
    const agg = aggregate(m.storeOf("1m")!, "5m");
    expect(shown.slice(-2)).toEqual(Array.from(agg.h.subarray(0, agg.n)).slice(-2));
    expect(Math.max(...shown)).toBeLessThan(150);
    // The drop is counted while the derived timeframe is shown.
    expect(m.integrity().lateDropped).toBe(1);
    m.setTimeframe("1m");
    m.setTimeframe("5m");
    expect(Array.from(m.store!.h.subarray(0, m.store!.n))).toEqual(shown);
  });

  it("the gap count follows the continuous option without a data change", () => {
    const { m } = make();
    const fri = Date.UTC(2026, 11, 11, 20, 59) / 1000;
    const mon = Date.UTC(2026, 11, 14, 14, 30) / 1000;
    const bar = (time: number) => ({ time, open: 1, high: 1, low: 1, close: 1 });
    m.setHistory(toColumns([bar(fri), bar(mon)]));
    expect(m.integrity().gaps).toBe(1);
    m.options.continuous = false;
    expect(m.integrity().gaps).toBe(0);
  });

  it("maxBars trims every timeframe, not only the shown one", () => {
    const { m } = make({ maxBars: 100 });
    m.setHistory(toColumns(history(300)));
    m.setTimeframe("5m");
    frame(m);
    expect(m.storeOf("1m")!.n).toBe(100);
  });
});

describe("reconnect", () => {
  it("fills an outage from a backfill and says what it filled", () => {
    const { m } = make();
    m.setHistory(toColumns(history(20, T0, [12, 13, 14])));
    expect(m.integrity().gaps).toBe(1);
    m.setConnection("reconnecting");
    m.advance(0);
    expect(m.stale).toBe(true);
    m.mergeHistory(toColumns(history(20)));
    m.setConnection("live");
    const i = m.integrity();
    expect(i.gaps).toBe(0);
    expect(i.backfilled).toBe(3);
    expect(i.duplicates).toBe(0);
    expect(i.reconnects).toBe(1);
    expect(m.store!.n).toBe(20);
  });

  it("a backfill that appends keeps a view in the past on its bars", () => {
    const { m } = make();
    m.setHistory(toColumns(history(2000)));
    frame(m);
    m.panBy(6000);
    frame(m);
    const before = m.visibleRange()!;
    m.mergeHistory(toColumns(history(30, T0 + 2000 * 60)));
    frame(m);
    const after = m.visibleRange()!;
    expect(after.from).toBe(before.from);
    expect(after.to).toBe(before.to);
    expect(m.integrity().backfilled).toBe(30);
  });

  it("goes stale after silence and recovers on the next update", () => {
    const { m } = make();
    m.setHistory(toColumns(history(10)));
    m.pushTick({ time: T0 + 600, price: 110 }, 1000);
    m.advance(2000);
    expect(m.stale).toBe(false);
    expect(m.staleCheckAt()).toBe(1000 + 15_000 + 100);
    m.advance(17_000);
    expect(m.stale).toBe(true);
    m.pushTick({ time: T0 + 660, price: 111 }, 17_500);
    m.advance(17_600);
    expect(m.stale).toBe(false);
  });

  it("history alone never goes stale", () => {
    const { m } = make();
    m.setHistory(toColumns(history(10)));
    m.advance(1e9);
    expect(m.stale).toBe(false);
  });
});

describe("view", () => {
  it("draws only the visible bars", () => {
    const { m } = make();
    m.setHistory(toColumns(history(5000)));
    frame(m);
    expect(m.to).toBe(4999);
    expect(m.to - m.from).toBeLessThan(140); // ~960 px of plot at 8 px per bar
  });

  it("the price axis only grows while the same data is shown", () => {
    const { m } = make();
    m.setHistory(toColumns(history(10)));
    m.layout(80);
    const wide = m.axisW;
    m.layout(40);
    expect(m.axisW).toBe(wide);
    m.clear();
    m.layout(40);
    expect(m.axisW).toBeLessThan(wide);
  });
});
