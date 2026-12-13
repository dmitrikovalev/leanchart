// LeanChart: a small real-time candlestick chart with no dependencies.
//
//   const chart = createChart(element, { timeframe: "1m" });
//   chart.setHistory(bars);
//   socket.onmessage = (e) => chart.pushTick(toTick(e.data));
//   ...
//   chart.destroy();
//
// Three layers (see README, "Architecture"):
//   core/    data, update rules, scale math, view state: pure TypeScript
//   render/  draws the model through a small Painter interface
//   dom/     canvases, input, size, frames: the only browser code
//
// All times are Unix seconds (UTC).

import { isAscending, toColumns } from "./core/bars";
import { parseIndicator, type IndicatorSpec } from "./core/indicators";
import {
  ChartModel,
  Dirty,
  type Connection,
  type CrosshairInfo,
  type ModelOptions,
  type VisibleRange,
} from "./core/model";
import { parseTF, TFS, type TF } from "./core/timeframe";
import type { Bar, BarColumns, BarInput, Integrity, Tick } from "./core/types";
import { DomHost } from "./dom/host";
import { resolveTheme, type Theme } from "./render/theme";

export type { Bar, BarColumns, BarInput, Integrity, Tick, TF, Theme };
export type { Connection, CrosshairInfo, VisibleRange };
export { TFS as TIMEFRAMES };
/** Parses "1m", "5m", "1h", "1D", "D", "1W", "1M"...; null when unknown. */
export { parseTF as parseTimeframe };
export { darkTheme, lightTheme } from "./render/theme";
/**
 * Pure helpers for Twelve Data's formats: time_series JSON to bars, price
 * events to ticks, URL and message builders. No network code.
 */
export * as twelveData from "./adapters/twelvedata";

export interface ChartOptions {
  /** The base timeframe: the one history and bars belong to by default. Default "1m". */
  timeframe?: TF | string;
  /**
   * Timeframes the host can supply data for. Others are derived from finer
   * loaded bars. Default: only the base timeframe.
   */
  timeframes?: readonly (TF | string)[];
  /** Decimals of the price. Default 2. */
  precision?: number;
  /** Draw volume bars. Default true. */
  volume?: boolean;
  /**
   * The instrument trades around the clock (crypto): every missing bucket
   * is shown as a data gap. With false, a gap that crosses a UTC day is a
   * session break. Default true.
   */
  continuous?: boolean;
  /** "dark", "light" or colours of your own (missing keys come from dark). */
  theme?: "dark" | "light" | Partial<Theme>;
  /** Semantic zoom: the timeframe follows the zoom. Default false. */
  autoTimeframe?: boolean;
  /** Follow the container's size. Default true. */
  autoSize?: boolean;
  /**
   * What the mouse wheel does over the chart. "zoom" (default) zooms and
   * pans, and the page does not scroll under the chart. "none" leaves the
   * wheel to the page (for a chart embedded in a long page); ctrl+wheel and
   * the trackpad pinch still zoom, and so do the keys.
   */
  wheel?: "zoom" | "none";
  /** Legend heading and accessible name, e.g. the symbol. */
  title?: string;
  /** Large text behind the bars, e.g. "Synthetic data". */
  watermark?: string;
  /** Indicators, e.g. ["EMA 20", "RSI 14", "MACD", "BB 20", "VWAP", "ATR 14"]. */
  indicators?: readonly string[];
  /** Bars kept per timeframe. Default 200000. */
  maxBars?: number;
  /** Show the feed as stale after this many ms without an update; 0 never. Default 15000. */
  staleAfterMs?: number;
  /**
   * Adds chart.debugBars() for tests and harnesses. Off by default: the
   * chart otherwise gives no access to the series it holds.
   */
  debug?: boolean;
}

export interface HistoryOptions {
  /** Which timeframe the bars belong to. Default: the base timeframe. */
  timeframe?: TF | string;
  /**
   * Keep bars older than the first supplied one and replace everything
   * from it on: a fresh snapshot after a reconnect.
   */
  keepOlder?: boolean;
  /** The last supplied bar is still forming. */
  lastIsForming?: boolean;
}

export interface ChartEvents {
  /** The visible range changed by pan, zoom or a timeframe switch. */
  range: VisibleRange;
  /** The bar under the pointer, or null when it left. */
  crosshair: CrosshairInfo | null;
  /**
   * The shown timeframe changed. `derived` is true when its bars were
   * aggregated from finer data: the host may now supply real ones with
   * setHistory(bars, { timeframe }).
   */
  timeframe: { timeframe: TF; derived: boolean; auto: boolean };
  /** The view is near the oldest bar: load bars before `before`. */
  needHistory: { timeframe: TF; before: number };
  /** The feed counters changed. */
  integrity: Integrity;
  /** A zoom-out stopped at the limit (semantic zoom is off). */
  zoomLimit: undefined;
}

export interface ChartStats {
  frames: number;
  /** Interval between consecutive frames, ms. */
  frameMs: { p50: number; p99: number };
  /** Time spent drawing a frame, ms. */
  drawMs: { p50: number; p99: number };
  /** From pushTick or pushBar to the frame that drew it, ms. */
  pushToPixelMs: { p50: number; p99: number };
  /** Clock time (performance.now) when bars were first drawn. */
  firstBarMs: number | null;
}

export interface ChartApi {
  /** Replaces the bars of a timeframe. Bars may come in any order. */
  setHistory(bars: readonly BarInput[] | BarColumns, options?: HistoryOptions): void;
  /** Merges bars by open time: an older page, or the backfill of an outage. Idempotent. */
  mergeHistory(
    bars: readonly BarInput[] | BarColumns,
    options?: { timeframe?: TF | string },
  ): void;
  /** Applies one price event to the fed timeframes; derived ones follow by aggregation. */
  pushTick(tick: Tick): void;
  /** Writes one whole bar by its open time. Idempotent. */
  pushBar(bar: BarInput, options?: { timeframe?: TF | string }): void;
  /** Shows another timeframe, instantly from loaded data when possible. */
  setTimeframe(timeframe: TF | string): void;
  /** Turns semantic zoom on or off. */
  setAutoTimeframe(on: boolean): void;
  setIndicators(indicators: readonly string[]): void;
  /** Tells the chart what the feed is doing, so it can say so. */
  setConnection(state: Connection): void;
  setTheme(theme: "dark" | "light" | Partial<Theme>): void;
  /** Title, watermark, precision, volume, continuous, staleAfterMs. */
  setOptions(
    options: Pick<
      ChartOptions,
      "title" | "watermark" | "precision" | "volume" | "continuous" | "staleAfterMs"
    >,
  ): void;
  /** Removes all data (a new symbol). */
  clear(): void;
  /** Measures the container again and follows its size (autoSize). */
  resize(): void;
  /** Fixes the size in CSS pixels; both are required. */
  resize(width: number, height: number): void;
  /** Shows the times [from, to]. */
  showRange(from: number, to: number): void;
  /** Back to the live bar at the default zoom. */
  fit(): void;
  /** Scrolls to the live bar, keeping the zoom. */
  goLive(): void;
  readonly timeframe: TF;
  /** What is on screen now; null without data. Never the series itself. */
  viewState(): VisibleRange | null;
  /** Feed counters of the shown timeframe. */
  integrity(): Integrity;
  stats(): ChartStats;
  resetStats(): void;
  /** Subscribes to an event; returns the unsubscribe function. */
  on<K extends keyof ChartEvents>(
    event: K,
    handler: (payload: ChartEvents[K]) => void,
  ): () => void;
  /**
   * Removes the canvases and every listener, observer, timer and frame
   * request, and drops the data. Afterwards every method does nothing.
   */
  destroy(): void;
  readonly destroyed: boolean;
  /**
   * Only with `debug: true`: copies of the bars of a timeframe (default:
   * the shown one), oldest first, the forming bar included. `flags` holds
   * 1 for revised and 2 for backfilled.
   */
  debugBars?(timeframe?: TF | string): (Bar & { flags: number })[];
}

function tf(value: TF | string | undefined, fallback: TF): TF {
  if (value === undefined) return fallback;
  const parsed = parseTF(value);
  if (!parsed) throw new Error(`Unknown timeframe: ${value}`);
  return parsed;
}

/** Seconds from a time that may have been given in milliseconds. */
function seconds(t: number): number {
  return t > 1e11 ? t / 1000 : t;
}

/** Bars in any order, as ascending columns without repeated times. */
function columns(bars: readonly BarInput[] | BarColumns): BarColumns {
  if (!Array.isArray(bars)) {
    const cols = bars as BarColumns;
    const inMs = (cols.n ?? cols.t.length) > 0 && cols.t[0]! > 1e11;
    if (!inMs && isAscending(cols)) return cols;
    const n = cols.n ?? cols.t.length;
    const list: BarInput[] = [];
    for (let i = 0; i < n; i++)
      list.push({
        time: cols.t[i]!,
        open: cols.o[i]!,
        high: cols.h[i]!,
        low: cols.l[i]!,
        close: cols.c[i]!,
        volume: cols.v ? cols.v[i]! : NaN,
      });
    return columns(list);
  }
  let list = (bars as readonly BarInput[]).map((b) =>
    b.time > 1e11 ? { ...b, time: b.time / 1000 } : b,
  );
  let ascending = true;
  for (let i = 1; i < list.length; i++)
    if (!(list[i]!.time > list[i - 1]!.time)) {
      ascending = false;
      break;
    }
  if (!ascending) {
    // Twelve Data's REST answers newest first; repeated times keep the last.
    const byTime = new Map<number, BarInput>();
    for (const b of list) byTime.set(b.time, b);
    list = [...byTime.values()].sort((a, b) => a.time - b.time);
  }
  return toColumns(list);
}

function specs(labels: readonly string[]): IndicatorSpec[] {
  const out: IndicatorSpec[] = [];
  for (const label of labels) {
    const spec = parseIndicator(label);
    if (spec) out.push(spec);
  }
  return out;
}

/** Creates a chart inside `container`, which must have a size. */
export function createChart(
  container: HTMLElement,
  options: ChartOptions = {},
): ChartApi {
  const base = tf(options.timeframe, "1m");
  const modelOptions: ModelOptions = {
    timeframe: base,
    timeframes: (options.timeframes ?? [base]).map((t) => tf(t, base)),
    precision: options.precision ?? 2,
    volume: options.volume ?? true,
    continuous: options.continuous ?? true,
    autoTimeframe: options.autoTimeframe ?? false,
    title: options.title ?? "",
    watermark: options.watermark ?? "",
    maxBars: options.maxBars ?? 200_000,
    staleAfterMs: options.staleAfterMs ?? 15_000,
  };

  type Handlers = { [K in keyof ChartEvents]: Set<(p: ChartEvents[K]) => void> };
  const handlers: Handlers = {
    range: new Set(),
    crosshair: new Set(),
    timeframe: new Set(),
    needHistory: new Set(),
    integrity: new Set(),
    zoomLimit: new Set(),
  };
  // Events are emitted from inside a frame. A handler that throws must not
  // stop the other handlers or the rest of the frame: its error is thrown
  // again outside the frame, so it still reaches the console.
  function emit<K extends keyof ChartEvents>(event: K, payload: ChartEvents[K]) {
    for (const h of [...handlers[event]]) {
      try {
        h(payload);
      } catch (err) {
        queueMicrotask(() => {
          throw err;
        });
      }
    }
  }

  let host: DomHost | null = null;
  let destroyed = false;
  // needHistory is asked once per position; the same position is asked
  // again after NEED_RETRY_MS, so a page that failed to load is retried.
  const NEED_RETRY_MS = 3000;
  let lastNeed = "";
  let lastNeedAt = 0;

  let model: ChartModel | null = new ChartModel(modelOptions, {
    invalidate: () => host?.requestFrame(),
    range: (r) => emit("range", r),
    timeframe: (e) => emit("timeframe", e),
    needHistory: (e) => {
      const key = `${e.timeframe}|${e.before}`;
      const t = performance.now();
      if (key === lastNeed && t - lastNeedAt < NEED_RETRY_MS) return;
      lastNeed = key;
      lastNeedAt = t;
      emit("needHistory", e);
    },
    integrity: (i) => emit("integrity", i),
    crosshair: (c) => emit("crosshair", c),
    zoomLimit: () => emit("zoomLimit", undefined),
  });
  host = new DomHost(container, model, resolveTheme(options.theme), {
    autoSize: options.autoSize ?? true,
    wheel: options.wheel ?? "zoom",
    label: modelOptions.title ? `${modelOptions.title} price chart` : "Price chart",
  });
  if (options.indicators) model.setIndicators(specs(options.indicators));
  host.requestFrame();

  const now = () => performance.now();

  const api: ChartApi = {
    setHistory(bars, o = {}) {
      model?.setHistory(
        columns(bars),
        tf(o.timeframe, base),
        o.keepOlder ?? false,
        o.lastIsForming ?? false,
      );
    },
    mergeHistory(bars, o = {}) {
      lastNeed = "";
      model?.mergeHistory(columns(bars), tf(o.timeframe, base));
    },
    pushTick(tick) {
      if (!model) return;
      model.pushTick(
        tick.time > 1e11 ? { ...tick, time: tick.time / 1000 } : tick,
        now(),
      );
    },
    pushBar(bar, o = {}) {
      model?.pushBar(
        {
          time: seconds(bar.time),
          open: bar.open,
          high: bar.high,
          low: bar.low,
          close: bar.close,
          volume: bar.volume ?? NaN,
        },
        tf(o.timeframe, base),
        now(),
      );
    },
    setTimeframe(timeframe) {
      model?.setTimeframe(tf(timeframe, base));
    },
    setAutoTimeframe(on) {
      if (model) model.options.autoTimeframe = on;
    },
    setIndicators(indicators) {
      model?.setIndicators(specs(indicators));
    },
    setConnection(state) {
      model?.setConnection(state);
    },
    setTheme(theme) {
      host?.renderer.setTheme(resolveTheme(theme));
    },
    setOptions(o) {
      if (!model) return;
      const m = model.options;
      if (o.title !== undefined) {
        m.title = o.title;
        host?.setLabel(o.title ? `${o.title} price chart` : "Price chart");
      }
      if (o.watermark !== undefined) m.watermark = o.watermark;
      if (o.precision !== undefined) m.precision = o.precision;
      if (o.volume !== undefined) m.volume = o.volume;
      if (o.continuous !== undefined) m.continuous = o.continuous;
      if (o.staleAfterMs !== undefined) m.staleAfterMs = o.staleAfterMs;
      model.axisW = 0;
      model.invalidate(Dirty.All);
    },
    clear() {
      lastNeed = "";
      model?.clear();
    },
    resize(width?: number, height?: number) {
      if ((width === undefined) !== (height === undefined))
        throw new TypeError("resize() takes no arguments, or both width and height");
      host?.resize(width, height);
    },
    showRange(from, to) {
      model?.showRange(seconds(from), seconds(to));
    },
    fit() {
      model?.resetView();
    },
    goLive() {
      model?.goLive();
    },
    get timeframe() {
      return model?.tf ?? base;
    },
    viewState() {
      return model?.visibleRange() ?? null;
    },
    integrity() {
      return (
        model?.integrity() ?? {
          duplicates: 0,
          outOfOrder: 0,
          lateDropped: 0,
          gaps: 0,
          revised: 0,
          backfilled: 0,
          reconnects: 0,
        }
      );
    },
    stats() {
      const s = host?.renderer.stats;
      const pair = (x?: { percentile(p: number): number }) => ({
        p50: x ? x.percentile(0.5) : NaN,
        p99: x ? x.percentile(0.99) : NaN,
      });
      return {
        frames: s?.frames ?? 0,
        frameMs: pair(s?.frameMs),
        drawMs: pair(s?.drawMs),
        pushToPixelMs: pair(s?.pushToPixelMs),
        firstBarMs: host?.renderer.firstBarMs ?? null,
      };
    },
    resetStats() {
      host?.renderer.stats.reset();
    },
    on(event, handler) {
      if (destroyed) return () => {};
      handlers[event].add(handler);
      return () => handlers[event].delete(handler);
    },
    destroy() {
      if (destroyed) return;
      destroyed = true;
      host?.destroy();
      host = null;
      // Drop the data and the listeners so nothing keeps them alive, even
      // if the caller holds on to this object.
      model = null;
      for (const set of Object.values(handlers)) set.clear();
    },
    get destroyed() {
      return destroyed;
    },
  };
  if (options.debug) {
    api.debugBars = (timeframe) => {
      const s = model?.storeOf(tf(timeframe, model.tf));
      const out: (Bar & { flags: number })[] = [];
      if (s) for (let i = 0; i < s.n; i++) out.push({ ...s.bar(i), flags: s.flags[i]! });
      return out;
    };
  }
  return api;
}
