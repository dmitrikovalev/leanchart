import { describe, expect, it } from "vitest";
import { backoffMs } from "./socket";

describe("backoffMs", () => {
  it("doubles from 250 ms and stops at 5 s", () => {
    const ceiling = (attempt: number) => backoffMs(attempt, () => 1);
    expect([0, 1, 2, 3, 4, 5, 20].map(ceiling)).toEqual([
      250, 500, 1000, 2000, 4000, 5000, 5000,
    ]);
  });

  it("never waits less than half of the ceiling", () => {
    expect(backoffMs(0, () => 0)).toBe(125);
    expect(backoffMs(10, () => 0)).toBe(2500);
  });
});
