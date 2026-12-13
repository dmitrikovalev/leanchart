import { describe, expect, it } from "vitest";
import { CandleBuilder, LATE_BARS } from "../lib/core/ticks";
import type { TF } from "../lib/core/timeframe";
import type { Bar } from "../lib/core/types";
import { applyChaos, type ChaosOptions, type FeedEvent } from "./chaos";
import { generateTicks, rng, TickGenerator } from "./generator";
import { compareBars, referenceBars } from "./reference";

const start = Date.UTC(2026, 11, 13, 12, 0, 0) / 1000;

/** A minimal host + store: what the chart's model does with the events. */
function play(events: FeedEvent[], tf: TF): Bar[] {
  const store = new Map<number, Bar>();
  const b = new CandleBuilder(tf);
  for (const e of events) {
    if (e.kind === "tick") {
      const o = b.apply(e.tick);
      if (o.bar) store.set(o.bar.time, o.bar);
    } else if (e.kind === "reconnect") {
      for (const bar of e.backfill) store.set(bar.time, { ...bar });
      const tail = [...store.values()]
        .sort((x, y) => x.time - y.time)
        .slice(-(LATE_BARS + 1));
      b.seed(tail, true);
    }
  }
  return [...store.values()].sort((x, y) => x.time - y.time);
}

describe("generator", () => {
  it("is deterministic and ordered", () => {
    const a = generateTicks(600, { seed: 7 });
    const b = generateTicks(600, { seed: 7 });
    expect(a).toEqual(b);
    expect(generateTicks(600, { seed: 8 })).not.toEqual(a);
    for (let i = 1; i < a.length; i++)
      expect(a[i]!.time).toBeGreaterThanOrEqual(a[i - 1]!.time);
    expect(a.length).toBeGreaterThan(2500); // ~5 per second
    expect(a.length).toBeLessThan(3500);
  });

  it("continues where it stopped and honours resolution and volume modes", () => {
    const g = new TickGenerator({
      seed: 3,
      resolution: 1,
      volume: "dayVolume",
    });
    const first = g.next(30);
    const second = g.next(30);
    expect(second[0]!.time).toBeGreaterThanOrEqual(
      first[first.length - 1]!.time,
    );
    for (const t of [...first, ...second])
      expect(Number.isInteger(t.time)).toBe(true);
    const all = [...first, ...second];
    for (let i = 1; i < all.length; i++)
      expect(all[i]!.dayVolume!).toBeGreaterThan(all[i - 1]!.dayVolume!);
    expect(
      generateTicks(10, { volume: "none" }).every(
        (t) => t.volume === undefined && t.dayVolume === undefined,
      ),
    ).toBe(true);
  });

  it("rng is uniform enough", () => {
    const r = rng(42);
    let sum = 0;
    for (let i = 0; i < 10000; i++) sum += r();
    expect(sum / 10000).toBeGreaterThan(0.48);
    expect(sum / 10000).toBeLessThan(0.52);
  });
});

describe("reference", () => {
  it("folds a hand-made stream", () => {
    const bars = referenceBars(
      [
        { time: start + 1, price: 10, volume: 1 },
        { time: start + 30, price: 12, volume: 2 },
        { time: start + 59.5, price: 11, volume: 1 },
        { time: start + 180, price: 9 }, // a gap at +60 and +120
      ],
      "1m",
    );
    expect(bars).toHaveLength(2);
    expect(bars[0]).toEqual({
      time: start,
      open: 10,
      high: 12,
      low: 10,
      close: 11,
      volume: 4,
    });
    expect(bars[1]!.time).toBe(start + 180);
    expect(Number.isNaN(bars[1]!.volume)).toBe(true);
    expect(() =>
      referenceBars(
        [
          { time: start + 70, price: 1 },
          { time: start + 1, price: 1 },
        ],
        "1m",
      ),
    ).toThrow();
  });

  it("compareBars reports missing, extra and changed values", () => {
    const e: Bar[] = [
      { time: 0, open: 1, high: 2, low: 0, close: 1, volume: NaN },
    ];
    expect(compareBars(e, e)).toEqual([]);
    expect(compareBars([], e)[0]!.field).toBe("missing");
    expect(compareBars([...e, { ...e[0]!, time: 60 }], e)[0]!.field).toBe(
      "extra",
    );
    expect(compareBars([{ ...e[0]!, close: 2 }], e)[0]).toMatchObject({
      field: "close",
      expected: 1,
      actual: 2,
    });
  });
});

describe("chaos against the candle builder: the harness invariant", () => {
  const cases: [string, Partial<ChaosOptions>][] = [
    ["clean", {}],
    ["duplicates", { duplicateRate: 0.2 }],
    ["reordering within 20 s", { reorderWindow: 20 }],
    ["dropped ticks", { dropRate: 0.1 }],
    [
      "an outage with a backfill",
      { outages: [{ at: start + 1234.5, seconds: 300 }] },
    ],
    [
      "everything at once",
      {
        duplicateRate: 0.1,
        reorderWindow: 15,
        dropRate: 0.05,
        outages: [
          { at: start + 900, seconds: 95 },
          { at: start + 2400, seconds: 30 },
        ],
      },
    ],
  ];
  for (const volume of ["volume", "dayVolume", "none"] as const) {
    for (const [name, chaos] of cases) {
      it(`${name}, ticks with ${volume}`, () => {
        const clean = generateTicks(3600, {
          seed: 11,
          volume,
          resolution: volume === "dayVolume" ? 1 : 0,
        });
        const { events, expected, stats } = applyChaos(clean, {
          seed: 5,
          tf: "1m",
          ...chaos,
        });
        // dayVolume with reordering moves volume between neighbouring bars
        // (a stated limit, lib/core/ticks.ts): compare prices only then.
        const skipVolume = volume === "dayVolume" && !!chaos.reorderWindow;
        expect(
          compareBars(play(events, "1m"), expected, 1e-6, 20, skipVolume),
        ).toEqual([]);
        if (chaos.duplicateRate) expect(stats.duplicates).toBeGreaterThan(0);
        if (chaos.reorderWindow) expect(stats.reordered).toBeGreaterThan(0);
      });
    }
  }

  it("holds on 5m bars too", () => {
    const clean = generateTicks(7200, { seed: 2 });
    const { events, expected } = applyChaos(clean, {
      seed: 9,
      tf: "5m",
      reorderWindow: 60,
      duplicateRate: 0.1,
      outages: [{ at: start + 3000, seconds: 700 }],
    });
    expect(compareBars(play(events, "5m"), expected)).toEqual([]);
  });

  it("catches a violation: reordering beyond the late window loses ticks", () => {
    const clean = generateTicks(3600, { seed: 11 });
    const { events, expected } = applyChaos(clean, {
      seed: 5,
      tf: "1m",
      reorderWindow: 400,
    });
    expect(compareBars(play(events, "1m"), expected).length).toBeGreaterThan(0);
  });
});
