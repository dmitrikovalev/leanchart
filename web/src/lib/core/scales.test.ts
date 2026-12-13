import { describe, expect, it } from "vitest";
import { LinearScale, niceStep, paddedRange, priceTicks } from "./pricescale";
import { isSessionBreak } from "./timeaxis";
import { ladderStep, TimeScale } from "./timescale";

function scale(n = 500, width = 1000, spacing = 8): TimeScale {
  const s = new TimeScale();
  s.n = n;
  s.width = width;
  s.spacing = spacing;
  return s;
}

describe("TimeScale", () => {
  it("maps index to x and back", () => {
    const s = scale();
    for (const i of [0, 17, 250.5, 499]) expect(s.indexAt(s.x(i))).toBeCloseTo(i, 9);
  });

  it("keeps the last bar a fixed distance from the right edge while following", () => {
    const s = scale();
    const x = s.x(s.n - 1);
    s.n += 1; // a new bar
    s.appended(1);
    expect(s.following()).toBe(true);
    expect(s.x(s.n - 1)).toBeCloseTo(x, 9);
  });

  it("keeps a view in the past on its bars when a bar is appended", () => {
    const s = scale();
    s.panBy(2000); // into the past
    expect(s.following()).toBe(false);
    const x = s.x(100);
    s.n += 1;
    s.appended(1);
    expect(s.x(100)).toBeCloseTo(x, 9);
  });

  it("zooms around the cursor when not following", () => {
    const s = scale();
    s.panBy(2000);
    const i = s.indexAt(300);
    expect(s.zoomAt(1.5, 300)).toBe(true);
    expect(s.indexAt(300)).toBeCloseTo(i, 9);
  });

  it("stops at the zoom limits", () => {
    const s = scale(500, 1000, 1);
    expect(s.zoomAt(0.5, 100)).toBe(false);
    s.spacing = 64;
    expect(s.zoomAt(2, 100)).toBe(false);
  });

  it("cannot be panned off the data at either end", () => {
    const s = scale(500);
    s.panBy(1e7);
    expect(s.visible().from).toBe(0);
    expect(s.visible().to).toBeGreaterThanOrEqual(4);
    s.panBy(-1e7);
    expect(s.visible().to).toBe(499);
  });

  it("fits a range of bars", () => {
    const s = scale();
    s.fit(100, 199);
    const v = s.visible();
    expect(v.from).toBeLessThanOrEqual(100);
    expect(v.to).toBeGreaterThanOrEqual(199);
    expect(v.to - v.from).toBeLessThan(110);
  });
});

describe("semantic zoom ladder", () => {
  it("goes coarser below 4 px and finer only with 6 px to spare", () => {
    expect(ladderStep(3.9, 60, null, true)).toBe(1);
    expect(ladderStep(4, 60, null, true)).toBe(0);
    // 5m bars 29 px wide would be 5.8 px as 1m bars: stay.
    expect(ladderStep(29, 300, 60, true)).toBe(0);
    expect(ladderStep(30, 300, 60, true)).toBe(-1);
  });

  it("does not flip back after a switch", () => {
    // 1m at 3.9 px becomes 5m at 19.5 px: neither rule fires again.
    expect(ladderStep(3.9 * 5, 300, 60, true)).toBe(0);
    // 5m at 30 px becomes 1m at 6 px.
    expect(ladderStep(6, 60, null, true)).toBe(0);
  });
});

describe("LinearScale", () => {
  it("maps value to y and back", () => {
    const s = new LinearScale();
    s.setRange(100, 200);
    s.top = 10;
    s.bottom = 410;
    expect(s.yf(200)).toBe(10);
    expect(s.yf(100)).toBe(410);
    expect(s.valueAt(s.yf(137.5))).toBeCloseTo(137.5, 9);
  });

  it("pads a flat range", () => {
    const [lo, hi] = paddedRange(50, 50, 2);
    expect(hi - lo).toBeGreaterThan(0);
  });

  it("picks nice grid values inside the range", () => {
    expect(niceStep(100, 5)).toBe(20);
    expect(priceTicks(101, 199, 5)).toEqual([120, 140, 160, 180]);
  });
});

describe("session breaks", () => {
  const fri = Date.UTC(2026, 11, 11, 21, 0) / 1000;
  const mon = Date.UTC(2026, 11, 14, 14, 30) / 1000;
  it("a gap over a weekend is a break for a market with sessions", () => {
    expect(isSessionBreak(fri, mon, false)).toBe(true);
  });
  it("the same gap is missing data for an instrument that never closes", () => {
    expect(isSessionBreak(fri, mon, true)).toBe(false);
  });
  it("a gap inside a day is always missing data", () => {
    expect(isSessionBreak(fri, fri + 600, false)).toBe(false);
  });
});
