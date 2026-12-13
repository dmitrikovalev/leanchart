import { describe, expect, it } from "vitest";
import { BarStore, Change, toColumns } from "./bars";
import { BarFlag } from "./types";

const bar = (time: number, close = 10, volume = 1) => ({
  time,
  open: 10,
  high: Math.max(10, close),
  low: Math.min(10, close),
  close,
  volume,
});

function filled(times: number[]): BarStore {
  const s = new BarStore("1m");
  s.replace(toColumns(times.map((t) => bar(t))));
  return s;
}
const up = (s: BarStore, t: number, close = 10, live = true) =>
  s.upsert(t, 10, Math.max(10, close), Math.min(10, close), close, 1, live);

describe("BarStore.upsert", () => {
  it("appends a new bar as the forming one", () => {
    const s = filled([60, 120]);
    expect(up(s, 180)).toBe(Change.Append);
    expect(s.n).toBe(3);
    expect(s.hasForming).toBe(true);
  });

  it("updates the forming bar without a flag", () => {
    const s = filled([60, 120]);
    up(s, 180);
    expect(up(s, 180, 11)).toBe(Change.Forming);
    expect(s.c[2]).toBe(11);
    expect(s.flags[2]).toBe(0);
    expect(s.revised).toBe(0);
  });

  it("counts and ignores an identical bar", () => {
    const s = filled([60, 120]);
    up(s, 180, 11);
    const v = s.version;
    expect(up(s, 180, 11)).toBe(Change.None);
    expect(up(s, 120)).toBe(Change.None);
    expect(s.duplicates).toBe(2);
    expect(s.version).toBe(v);
  });

  it("flags a closed bar that changes as revised, once", () => {
    const s = filled([60, 120]);
    up(s, 180);
    expect(up(s, 120, 12)).toBe(Change.Closed);
    up(s, 120, 13);
    expect(s.flags[1]! & BarFlag.Revised).toBeTruthy();
    expect(s.revised).toBe(1);
    expect(s.touched).toBe(1);
  });

  it("a live update of the last history bar continues it, without a revised mark", () => {
    // History often ends with the bucket that is still open.
    const s = filled([60, 120, 180]);
    expect(s.hasForming).toBe(false);
    expect(up(s, 180, 12)).toBe(Change.Forming);
    expect(s.hasForming).toBe(true);
    expect(s.flags[2]).toBe(0);
    expect(s.revised).toBe(0);
    // A bar with a newer one after it is closed: changing it is a revision.
    expect(up(s, 120, 13)).toBe(Change.Closed);
    expect(s.flags[1]! & BarFlag.Revised).toBeTruthy();
  });

  it("a backfill that includes the forming minute, then live updates of it", () => {
    const s = filled([60, 120]);
    up(s, 180, 10.5); // forming when the feed dropped
    s.merge(toColumns([bar(180, 11), bar(240)])); // 240 is still open
    expect(up(s, 240, 12)).toBe(Change.Forming);
    expect(Array.from(s.flags.subarray(2, 4))).toEqual([BarFlag.Backfilled, BarFlag.Backfilled]);
    expect(s.revised).toBe(0);
  });

  it("inserts an older bar in order and flags it as backfilled", () => {
    const s = filled([60, 240]);
    expect(s.gapAfter(0)).toBe(2);
    expect(up(s, 180)).toBe(Change.Closed);
    expect(Array.from(s.t.subarray(0, s.n))).toEqual([60, 180, 240]);
    expect(s.flags[1]).toBe(BarFlag.Backfilled);
    expect(s.backfilled).toBe(1);
    expect(s.gapAfter(0)).toBe(1);
    up(s, 120);
    expect(s.gaps()).toBe(0);
  });

  it("is idempotent: the same updates in any order give the same bars", () => {
    const updates: [number, number][] = [
      [60, 10],
      [120, 11],
      [180, 12],
      [240, 13],
    ];
    const a = new BarStore("1m");
    for (const [t, c] of updates) up(a, t, c);
    const b = new BarStore("1m");
    for (const [t, c] of [...updates].reverse()) up(b, t, c);
    for (const [t, c] of updates) up(b, t, c); // and once more
    expect(Array.from(b.t.subarray(0, b.n))).toEqual(
      Array.from(a.t.subarray(0, a.n)),
    );
    expect(Array.from(b.c.subarray(0, b.n))).toEqual(
      Array.from(a.c.subarray(0, a.n)),
    );
  });
});

describe("BarStore.merge and replace", () => {
  it("prepends an older page without flags and keeps the rest", () => {
    const s = filled([300, 360]);
    const change = s.merge(toColumns([bar(180), bar(240), bar(300)]));
    expect(change & Change.Prepend).toBeTruthy();
    expect(Array.from(s.t.subarray(0, s.n))).toEqual([180, 240, 300, 360]);
    expect(s.flags[0]).toBe(0);
    expect(s.backfilled).toBe(0);
  });

  it("does not count overlapping history as duplicates", () => {
    const s = filled([60, 120, 180]);
    s.merge(toColumns([bar(60), bar(120), bar(180)]));
    expect(s.duplicates).toBe(0);
  });

  it("fills an outage: missing bars are backfilled, changed ones revised", () => {
    const s = filled([60, 120]);
    up(s, 180, 10.5); // forming when the feed dropped
    up(s, 420, 12); // first bar after the outage
    expect(s.gapAfter(2)).toBe(3);
    s.merge(toColumns([bar(180, 11), bar(240), bar(300), bar(360)]));
    expect(Array.from(s.t.subarray(0, s.n))).toEqual([60, 120, 180, 240, 300, 360, 420]);
    expect(s.gaps()).toBe(0);
    expect(s.backfilled).toBe(3);
    expect(s.flags[2]! & BarFlag.Revised).toBeTruthy(); // 180 closed with another value
  });

  it("flags what a backfill adds after the last bar, and the bar it completes", () => {
    const s = filled([60, 120]);
    up(s, 180, 10.5); // forming when the feed dropped; nothing arrived since
    s.merge(toColumns([bar(120), bar(180, 11), bar(240), bar(300)]));
    expect(Array.from(s.t.subarray(0, s.n))).toEqual([60, 120, 180, 240, 300]);
    expect(Array.from(s.flags.subarray(0, s.n))).toEqual([
      0,
      0,
      BarFlag.Backfilled,
      BarFlag.Backfilled,
      BarFlag.Backfilled,
    ]);
    expect(s.backfilled).toBe(3);
    expect(s.revised).toBe(0);
    expect(s.hasForming).toBe(false);
    // The live stream resumes: its bars carry no flag.
    up(s, 360);
    expect(s.flags[5]).toBe(0);
    expect(s.hasForming).toBe(true);
  });

  it("a snapshot with keepOlder replaces from its first bar on", () => {
    const s = filled([60, 120, 180, 240]);
    s.replace(toColumns([bar(180, 20), bar(240, 21), bar(300, 22)]), true, true);
    expect(Array.from(s.t.subarray(0, s.n))).toEqual([60, 120, 180, 240, 300]);
    expect(s.c[2]).toBe(20);
    expect(s.hasForming).toBe(true);
  });

  it("counts gaps by calendar for months", () => {
    const s = new BarStore("1M");
    const jan = Date.UTC(2026, 0, 1) / 1000;
    const apr = Date.UTC(2026, 3, 1) / 1000;
    s.replace(toColumns([bar(jan), bar(apr)]));
    expect(s.gapAfter(0)).toBe(2);
  });

  it("trims the oldest bars", () => {
    const s = filled([60, 120, 180, 240]);
    expect(s.trim(2)).toBe(2);
    expect(Array.from(s.t.subarray(0, s.n))).toEqual([180, 240]);
  });
});
