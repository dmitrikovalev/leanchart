import { expect, it } from "vitest";
import bar from "../../../../testdata/protocol/bar.json";
import snap from "../../../../testdata/protocol/snap.json";
import type { ServerMessage } from "./protocol";

// The fixtures are produced by the Go actor (symbol/protocol_test.go). If a
// field is renamed on either side, this stops compiling or fails.
it("reads the server's messages", () => {
  const s = snap as ServerMessage;
  const b = bar as ServerMessage;
  if (s.t !== "snap" || b.t !== "bar") throw new Error("wrong message types");
  expect(s.bars.t.length).toBe(s.bars.c.length);
  expect(s.f?.[0]).toBe(b.b[0]);
  expect(b.srv).toBeGreaterThan(0);
});
