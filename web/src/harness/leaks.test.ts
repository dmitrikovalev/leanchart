import { describe, expect, it } from "vitest";
import { installLeakProbe, leaked, type LeakGlobal } from "./leaks";

class FakeResizeObserver {
  constructor(public cb: ResizeObserverCallback) {}
  observe() {}
  unobserve() {}
  disconnect() {}
}

function fakeGlobal() {
  class Target extends EventTarget {}
  const g = {
    EventTarget: Target,
    setTimeout: globalThis.setTimeout.bind(globalThis),
    clearTimeout: globalThis.clearTimeout.bind(globalThis),
    setInterval: globalThis.setInterval.bind(globalThis),
    clearInterval: globalThis.clearInterval.bind(globalThis),
    requestAnimationFrame: (cb: (t: number) => void) =>
      globalThis.setTimeout(() => cb(0), 1) as unknown as number,
    cancelAnimationFrame: (id: number) => globalThis.clearTimeout(id),
    ResizeObserver: FakeResizeObserver,
    matchMedia: (q: string) => {
      const m = new Target() as unknown as MediaQueryList & {
        addListener(cb: unknown): void;
        removeListener(cb: unknown): void;
      };
      Object.assign(m, {
        media: q,
        matches: false,
        addListener() {},
        removeListener() {},
      });
      return m;
    },
  };
  return { g: g as unknown as LeakGlobal, Target };
}

describe("leak probe", () => {
  it("counts what is held and returns to the baseline when released", async () => {
    const { g, Target } = fakeGlobal();
    const probe = installLeakProbe(g);
    const base = probe.counts();
    // Patching the shared prototype: use an instance of the wrapped class.
    const t = new (Target as unknown as { new (): EventTarget })();
    const h = () => {};
    t.addEventListener("pointermove", h);
    t.addEventListener("pointermove", h); // same triple: still one
    t.addEventListener("pointermove", h, true); // capture: another
    t.addEventListener("x", () => {}, { once: true });
    const timeout = g.setTimeout!(() => {}, 10_000);
    const interval = g.setInterval!(() => {}, 10_000);
    const frame = g.requestAnimationFrame!(() => {});
    const ro = new g.ResizeObserver!(() => {});
    const el = {} as Element;
    ro.observe(el);
    const mq = g.matchMedia!("(resolution: 2dppx)");
    const onMq = () => {};
    mq.addEventListener("change", onMq);
    mq.addListener(onMq);

    expect(leaked(probe.counts(), base)).toEqual({
      listeners: 3,
      timeouts: 1,
      intervals: 1,
      frames: 1,
      resizeTargets: 1,
      mediaListeners: 2,
    });

    t.dispatchEvent(new Event("x")); // the once listener goes
    t.removeEventListener("pointermove", h);
    t.removeEventListener("pointermove", h, { capture: true });
    g.clearTimeout!(timeout);
    g.clearInterval!(interval);
    g.cancelAnimationFrame!(frame);
    ro.disconnect();
    mq.removeEventListener("change", onMq);
    mq.removeListener(onMq);
    expect(leaked(probe.counts(), base)).toEqual({});

    // Callbacks that ran are no longer held.
    g.setTimeout!(() => {}, 1);
    g.requestAnimationFrame!(() => {});
    await new Promise((r) => globalThis.setTimeout(r, 20));
    expect(leaked(probe.counts(), base)).toEqual({});

    probe.uninstall();
    t.addEventListener("pointermove", h);
    expect(probe.counts().listeners).toBe(0);
  });
});
