import type { ChartApi } from "../lib/index";
import type { Feed } from "./feed/feed";

// The window.__bench hook for tools/bench, installed only with ?bench=1.
// It returns counters, never the series.

export function installBench(chart: ChartApi, feed: Feed): void {
  if (!new URLSearchParams(location.search).has("bench")) return;
  let since = performance.now();
  const round = (x: number) => (Number.isNaN(x) ? null : +x.toFixed(2));
  (window as unknown as { __bench: unknown }).__bench = {
    get firstBarMs() {
      return chart.stats().firstBarMs;
    },
    reset() {
      since = performance.now();
      chart.resetStats();
    },
    async stats() {
      const s = chart.stats();
      return {
        seconds: +((performance.now() - since) / 1000).toFixed(2),
        frames: s.frames,
        frameMs: { p50: round(s.frameMs.p50), p99: round(s.frameMs.p99) },
        drawMs: { p50: round(s.drawMs.p50), p99: round(s.drawMs.p99) },
        pushToPixelMs: {
          p50: round(s.pushToPixelMs.p50),
          p99: round(s.pushToPixelMs.p99),
        },
        wsMsgs: feed.stats.msgs,
        bars: feed.stats.bars,
        integrity: chart.integrity(),
      };
    },
  };
}
