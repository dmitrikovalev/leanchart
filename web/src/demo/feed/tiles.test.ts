import { describe, expect, it } from "vitest";
import golden from "../../../../testdata/aggregation/ladder.json";
import {
  aggregate,
  emptyColumns,
  TFS,
  tfStart,
  type Columns,
  type TF,
} from "../../lib/core/timeframe";
import { tileIndex, tileSpan } from "./tiles";

type Cols = {
  t: number[];
  o: number[];
  h: number[];
  l: number[];
  c: number[];
  v: (number | null)[];
};

function toColumns(c: Cols): Columns {
  const out = emptyColumns(c.t.length);
  c.t.forEach((t, i) => {
    out.t[i] = t;
    out.o[i] = c.o[i]!;
    out.h[i] = c.h[i]!;
    out.l[i] = c.l[i]!;
    out.c[i] = c.c[i]!;
    out.v[i] = c.v[i] ?? NaN;
  });
  out.n = c.t.length;
  return out;
}

describe("market mirror of the Go contract", () => {
  const g = golden as unknown as {
    input_1m: Cols;
    expect: Record<string, Cols>;
    starts: Record<string, [number, number][]>;
  };

  it("finds the same bar open times", () => {
    for (const tf of TFS) {
      for (const [t, open] of g.starts[tf]!)
        expect(tfStart(tf, t), `${tf} at ${t}`).toBe(open);
    }
  });

  it("aggregates 1m bars exactly like the server", () => {
    const input = toColumns(g.input_1m);
    for (const tf of TFS.slice(1)) {
      const want = g.expect[tf]!;
      const got = aggregate(input, tf as TF);
      expect(got.n, tf).toBe(want.t.length);
      for (let i = 0; i < got.n; i++) {
        expect(
          [got.t[i], got.o[i], got.h[i], got.l[i], got.c[i]],
          `${tf} bar ${i}`,
        ).toEqual([want.t[i], want.o[i], want.h[i], want.l[i], want.c[i]]);
        const v = got.v[i]!;
        if (want.v[i] === null)
          expect(Number.isNaN(v), `${tf} bar ${i} volume`).toBe(true);
        else expect(v, `${tf} bar ${i} volume`).toBeCloseTo(want.v[i]!, 9);
      }
    }
  });

  it("puts every bar in exactly one tile", () => {
    for (const tf of TFS) {
      for (let k = 0; k < 500; k++) {
        const open = tfStart(tf, Math.floor(Math.random() * 2.2e9));
        const i = tileIndex(tf, open);
        const [from, to] = tileSpan(tf, i);
        expect(open >= from && open < to, `${tf} ${open} in tile ${i}`).toBe(
          true,
        );
        expect(tileSpan(tf, i + 1)[0]).toBe(to);
      }
    }
  });
});
