import type { BarStore } from "../core/bars";
import { Dirty, type ChartModel } from "../core/model";
import { priceTicks, stepDecimals } from "../core/pricescale";
import { pickAxisMarks, TimeMark } from "../core/timeaxis";
import { tfNext, tfSeconds } from "../core/timeframe";
import { BarFlag } from "../core/types";
import {
  DigitGrid,
  formatCrosshairTime,
  formatPct,
  formatPrice,
  formatTimeMark,
  formatVolume,
} from "./format";
import type { Layers, Painter } from "./painter";
import { FrameStats } from "./stats";
import type { Theme } from "./theme";

// Draws a ChartModel on four stacked layers. It reads the model and mutates
// nothing in it except through the frame steps (advance, layout, prepare,
// endFrame). No DOM: it draws through Painter and sizes through Surface.
//
// Why layers: a tick touches only the forming bar and the last price, and a
// pointer move only the crosshair, so most frames redraw one small layer
// and leave thousands of closed bars alone.

const FONT_PX = 12;
const WATERMARK_PX = 44;

export class Renderer {
  readonly stats = new FrameStats();
  /** Clock time when bars were first drawn. */
  firstBarMs: number | null = null;
  private grids = new Map<string, DigitGrid>();
  private ticks: number[] = [];
  private readonly c: { back: Painter; bars: Painter; live: Painter; cross: Painter };

  constructor(
    private readonly layers: Layers,
    private readonly m: ChartModel,
    private theme: Theme,
    /** Milliseconds, monotonic (performance.now in a browser). */
    private readonly clock: () => number,
  ) {
    this.c = {
      back: layers.back.painter,
      bars: layers.bars.painter,
      live: layers.live.painter,
      cross: layers.cross.painter,
    };
  }

  setTheme(theme: Theme): void {
    this.theme = theme;
    this.grids.clear();
    this.m.invalidate(Dirty.All);
  }

  /** Sets the backing size (device pixels) and the pixel ratio. */
  resize(width: number, height: number, dpr: number): boolean {
    if (!this.m.resize(width, height, dpr)) return false;
    this.grids.clear();
    for (const s of Object.values(this.layers)) s.setSize(width, height);
    return true;
  }

  /**
   * Draws what is dirty. `requestedAt` is when the host asked for this
   * frame; it tells a run of frames from a single one in the statistics.
   */
  frame(requestedAt = 0): void {
    const m = this.m;
    const start = this.clock();
    if (m.W === 0 || m.H === 0) return;
    m.advance(start);

    // The widest label on the price axis is the bold last-price label.
    this.c.back.font = this.font(FONT_PX, 600);
    const sample = formatPrice(m.axisSample(), m.options.precision);
    m.layout(this.c.back.measureText(sample).width);

    const d = m.prepare();
    if (d & Dirty.Back) this.drawBack();
    if (d & Dirty.Bars) this.drawBars();
    if (d & (Dirty.Live | Dirty.Bars)) this.drawLive();
    if (d & (Dirty.Cross | Dirty.Bars | Dirty.Live)) this.drawCross();

    const end = this.clock();
    for (const at of m.pendingPush)
      if (at > 0) this.stats.pushToPixelMs.push(Math.max(0, end - at));
    this.stats.ticks += m.pendingPush.length;
    const s = m.store;
    if (this.firstBarMs === null && s && s.n > 0) this.firstBarMs = end;
    const continuous =
      this.stats.lastFrame > 0 && requestedAt - this.stats.lastFrame < 20;
    this.stats.frame(start, end, continuous);
    m.endFrame();
  }

  // --------------------------------------------------------------- helpers

  private font(px: number, weight = 400): string {
    return `${weight} ${Math.round(px * this.m.dpr)}px ${this.theme.font}`;
  }

  private grid(ctx: Painter, font: string): DigitGrid {
    const k =
      font +
      (ctx === this.c.live ? "|live" : ctx === this.c.cross ? "|cross" : "|back");
    let g = this.grids.get(k);
    if (!g) {
      g = new DigitGrid(ctx, font);
      this.grids.set(k, g);
    }
    return g;
  }

  private palette() {
    const t = this.theme;
    return this.m.stale
      ? {
          up: t["stale-up"],
          down: t["stale-down"],
          upLive: t["stale-up"],
          downLive: t["stale-down"],
          volUp: t["vol-stale"],
          volDown: t["vol-stale"],
        }
      : {
          up: t.up,
          down: t.down,
          upLive: t["up-live"],
          downLive: t["down-live"],
          volUp: t["vol-up"],
          volDown: t["vol-down"],
        };
  }

  // ----------------------------------------------------------- back layer

  private drawBack(): void {
    const m = this.m;
    const ctx = this.c.back;
    const t = this.theme;
    const px = m.px;
    ctx.fillStyle = t.bg;
    ctx.fillRect(0, 0, m.W, m.H);

    if (m.options.watermark) {
      ctx.font = this.font(WATERMARK_PX, 600);
      ctx.fillStyle = t.watermark;
      ctx.textAlign = "center";
      ctx.textBaseline = "middle";
      ctx.fillText(m.options.watermark, m.plotW / 2, m.mainH / 2);
      ctx.textAlign = "left";
    }

    const s = m.store;
    ctx.font = this.font(FONT_PX);
    ctx.textBaseline = "middle";

    if (!s || s.n === 0) {
      ctx.fillStyle = t["axis-text"];
      ctx.textAlign = "center";
      ctx.fillText(
        `No ${m.tf} data yet`,
        m.plotW / 2,
        m.mainH / 2 + (m.options.watermark ? 40 * m.dpr : 0),
      );
      ctx.textAlign = "left";
    }

    // Price grid and labels.
    if (s && s.n > 0) {
      const count = Math.max(2, Math.round(m.mainH / (64 * m.dpr)));
      const ticks = priceTicks(
        m.price.valueAt(m.mainH * 0.98),
        m.price.valueAt(m.mainH * 0.02),
        count,
        this.ticks,
      );
      const step = ticks.length > 1 ? ticks[1]! - ticks[0]! : 1;
      const dec = stepDecimals(step, m.options.precision);
      for (const p of ticks) {
        const y = m.price.y(p);
        if (y < 0 || y > m.mainH - px) continue;
        ctx.fillStyle = t.grid;
        ctx.fillRect(0, y, m.plotW, px);
        ctx.fillStyle = t["axis-text"];
        ctx.fillText(formatPrice(p, dec), m.plotW + 8 * m.dpr, y);
      }
    }

    // Time grid and labels: the heaviest boundaries that fit.
    if (s && s.n > 1) {
      const kept = pickAxisMarks(
        s.t,
        m.from,
        m.to,
        (i) => m.time.x(i),
        m.plotW,
        90 * m.dpr,
      );
      ctx.textAlign = "center";
      const yLabel = m.plotH + m.axisH / 2;
      for (const k of kept) {
        const x = Math.round(k.x);
        ctx.fillStyle = t.grid;
        ctx.fillRect(x, 0, px, m.plotH);
        ctx.fillStyle = k.mark >= TimeMark.Day ? t["label-bg"] : t["axis-text"];
        ctx.fillText(formatTimeMark(s.t[k.i]!, k.mark), x, yLabel);
      }
      ctx.textAlign = "left";
    }

    // Axis lines.
    ctx.fillStyle = t.axis;
    ctx.fillRect(m.plotW, 0, px, m.H);
    ctx.fillRect(0, m.plotH, m.W, px);
  }

  // ----------------------------------------------------------- bars layer

  private drawBars(): void {
    const m = this.m;
    const ctx = this.c.bars;
    ctx.clearRect(0, 0, m.W, m.H);
    const s = m.store;
    if (!s || s.n === 0) return;
    const last = s.hasForming ? s.n - 2 : s.n - 1; // the forming bar is on the live layer
    ctx.save();
    ctx.beginPath();
    ctx.rect(0, 0, m.plotW, m.mainH);
    ctx.clip();
    this.drawSeams(ctx, s);
    if (last >= m.from) {
      const pal = this.palette();
      if (m.options.volume && m.vMax > 0) {
        this.drawVolume(ctx, s, m.from, last, true, pal.volUp);
        this.drawVolume(ctx, s, m.from, last, false, pal.volDown);
      }
      this.drawBandFills(ctx, s, m.from, last);
      this.drawCandles(ctx, s, m.from, last, true, pal.up);
      this.drawCandles(ctx, s, m.from, last, false, pal.down);
      this.drawOverlays(ctx, s, m.from, last);
    }
    this.drawIntegrityLane(ctx, s);
    ctx.restore();
    if (last >= m.from) this.drawPanes(ctx, s, m.from, last, false);
    this.drawGapNotches(ctx, s);
  }

  /**
   * Honest data, part 1: a seam where bars are missing. The axis has one
   * slot per existing bar, so without the seam a hole in the data would be
   * invisible. A session break (a night, a weekend) gets a plain separator.
   */
  private drawSeams(ctx: Painter, s: BarStore): void {
    const m = this.m;
    const t = this.theme;
    const d = m.dpr;
    for (let i = Math.max(0, m.from - 1); i < m.to && i + 1 < s.n; i++) {
      if (s.gapAfter(i) === 0) continue;
      const x = Math.round((m.time.x(i) + m.time.x(i + 1)) / 2);
      if (m.dataGapAfter(s, i) === 0) {
        if (m.time.spacing < 3 * d) continue; // too dense to tell sessions apart
        ctx.fillStyle = t.grid;
        ctx.fillRect(x, 0, m.px, m.mainH);
        continue;
      }
      ctx.strokeStyle = t.gap;
      ctx.lineWidth = m.px;
      ctx.setLineDash([3 * d, 3 * d]);
      ctx.beginPath();
      ctx.moveTo(x + 0.5 * m.px, 0);
      ctx.lineTo(x + 0.5 * m.px, m.mainH);
      ctx.stroke();
      ctx.setLineDash([]);
    }
  }

  /**
   * Honest data, part 2: a thin lane at the bottom of the price area. A
   * mark under a bar means the bar is not what was first received: it was
   * revised after it closed, or filled in later. A mark at a seam means
   * data is missing there.
   */
  private drawIntegrityLane(ctx: Painter, s: BarStore): void {
    const m = this.m;
    const t = this.theme;
    const h = Math.max(3, Math.round(5 * m.dpr));
    const y = m.mainH - h;
    const w = Math.max(m.px, Math.floor(m.time.spacing * 0.72));
    const pad = 2 * m.px;
    ctx.fillStyle = t.revised;
    ctx.strokeStyle = t.revised;
    ctx.lineWidth = m.px;
    for (let i = m.from; i <= m.to; i++) {
      if (!(s.flags[i]! & (BarFlag.Revised | BarFlag.Backfilled))) continue;
      const xc = Math.round(m.time.x(i));
      ctx.fillRect(xc - (w >> 1), y, w, h);
      // A frame around the whole bar, so the mark is seen where the eye is,
      // not only at the bottom of the chart.
      const yh = m.price.y(s.h[i]!);
      const yl = m.price.y(s.l[i]!);
      ctx.beginPath();
      ctx.rect(xc - (w >> 1) - pad + 0.5 * m.px, yh - pad + 0.5 * m.px, w + 2 * pad - m.px, yl - yh + 2 * pad - m.px);
      ctx.stroke();
    }
    ctx.fillStyle = t.gap;
    const gw = Math.max(3 * m.px, Math.round(m.time.spacing * 0.4));
    for (let i = Math.max(0, m.from - 1); i < m.to && i + 1 < s.n; i++) {
      if (m.dataGapAfter(s, i) === 0) continue;
      const x = Math.round((m.time.x(i) + m.time.x(i + 1)) / 2);
      ctx.fillRect(x - (gw >> 1), y - h, gw, h * 2);
    }
  }

  /** A notch on the time axis under each data gap. */
  private drawGapNotches(ctx: Painter, s: BarStore): void {
    const m = this.m;
    ctx.fillStyle = this.theme.gap;
    const h = Math.round(5 * m.dpr);
    for (let i = Math.max(0, m.from - 1); i < m.to && i + 1 < s.n; i++) {
      if (m.dataGapAfter(s, i) === 0) continue;
      const x = Math.round((m.time.x(i) + m.time.x(i + 1)) / 2);
      if (x < 0 || x > m.plotW) continue;
      ctx.fillRect(x - m.px, m.plotH + m.px, 3 * m.px, h);
    }
  }

  /** One path and one fill per colour. */
  private drawCandles(
    ctx: Painter,
    s: BarStore,
    from: number,
    to: number,
    up: boolean,
    color: string,
  ): void {
    const m = this.m;
    const px = m.px;
    const sp = m.time.spacing;
    const lowDetail = sp < 3 * m.dpr;
    let body = Math.max(px, Math.floor(sp * 0.72));
    if ((body - px) % 2 !== 0) body -= 1; // same parity as the wick: it sits in the middle
    body = Math.max(px, body);
    ctx.beginPath();
    for (let i = from; i <= to; i++) {
      const o = s.o[i]!;
      const c = s.c[i]!;
      if (c >= o !== up) continue;
      const xc = Math.round(m.time.x(i));
      const wickX = xc - (px >> 1);
      const yh = m.price.y(s.h[i]!);
      const yl = m.price.y(s.l[i]!);
      ctx.rect(wickX, yh, px, Math.max(px, yl - yh));
      if (!lowDetail) {
        const yo = m.price.y(Math.max(o, c));
        const yc = m.price.y(Math.min(o, c));
        ctx.rect(wickX - (body - px) / 2, yo, body, Math.max(px, yc - yo));
      }
    }
    ctx.fillStyle = color;
    ctx.fill();
  }

  private drawVolume(
    ctx: Painter,
    s: BarStore,
    from: number,
    to: number,
    up: boolean,
    color: string,
  ): void {
    const m = this.m;
    const base = m.mainH;
    const height = m.mainH * 0.16;
    const w = Math.max(m.px, Math.floor(m.time.spacing * 0.72));
    ctx.beginPath();
    for (let i = from; i <= to; i++) {
      const v = s.v[i]!;
      if (!(v > 0) || s.c[i]! >= s.o[i]! !== up) continue;
      const h = Math.max(m.px, Math.round((v / m.vMax) * height));
      ctx.rect(Math.round(m.time.x(i)) - (w >> 1), base - h, w, h);
    }
    ctx.fillStyle = color;
    ctx.fill();
  }

  // ----------------------------------------------------------- live layer

  private drawLive(): void {
    const m = this.m;
    const ctx = this.c.live;
    ctx.clearRect(0, 0, m.W, m.H);
    const s = m.store;
    const t = this.theme;
    if (!s || s.n === 0) return;
    const i = s.n - 1;
    const pal = this.palette();
    const up = s.c[i]! >= s.o[i]!;
    const live = up ? pal.upLive : pal.downLive;
    const forming = s.hasForming && i >= m.from;

    ctx.save();
    ctx.beginPath();
    ctx.rect(0, 0, m.plotW, m.mainH);
    ctx.clip();
    if (forming) {
      this.drawOverlays(ctx, s, i - 1, i);
      if (m.options.volume && m.vMax > 0)
        this.drawVolume(ctx, s, i, i, up, up ? pal.volUp : pal.volDown);
      this.drawCandles(ctx, s, i, i, up, live);
    }
    // Last-price line: solid, one CSS pixel, full width.
    const y = m.price.y(s.c[i]!);
    ctx.fillStyle = live;
    ctx.fillRect(0, y, m.plotW, m.px);
    ctx.restore();
    if (forming) this.drawPanes(ctx, s, i - 1, i, true);

    // Last-price label on the axis, digits on a fixed grid; the tick lamp
    // lights only in a frame that applied an update.
    const font = this.font(FONT_PX, 600);
    const g = this.grid(ctx, font);
    const text = formatPrice(s.c[i]!, m.options.precision);
    const h = Math.round(20 * m.dpr);
    const yTop = Math.max(0, Math.min(m.mainH - h, y - (h >> 1)));
    ctx.fillStyle = live;
    ctx.fillRect(m.plotW + m.px, yTop, m.axisW - m.px, h);
    ctx.fillStyle = t["on-live"];
    ctx.textBaseline = "middle";
    const lamp = Math.round(5 * m.dpr);
    const textX = m.plotW + m.px + 6 * m.dpr + lamp + 4 * m.dpr;
    g.draw(text, textX, yTop + h / 2);
    if (m.ticksThisFrame > 0 && !m.stale) {
      ctx.fillRect(m.plotW + m.px + 6 * m.dpr, yTop + (h - lamp) / 2, lamp, lamp);
    }

    // The feed's state, said in words when it is not live.
    if (m.stale) {
      const label =
        m.connection === "reconnecting"
          ? "Reconnecting: prices may be old"
          : m.connection === "offline"
            ? "Offline: prices are old"
            : "Stale: no updates from the feed";
      ctx.font = this.font(FONT_PX, 600);
      const w = Math.ceil(ctx.measureText(label).width + 16 * m.dpr);
      const bx = m.plotW - w - 8 * m.dpr;
      const by = Math.round(8 * m.dpr);
      ctx.fillStyle = t["label-bg"];
      ctx.fillRect(bx, by, w, h);
      ctx.fillStyle = t["label-text"];
      ctx.fillText(label, bx + 8 * m.dpr, by + h / 2);
    }
  }

  // ---------------------------------------------------------- cross layer

  private drawCross(): void {
    const m = this.m;
    const ctx = this.c.cross;
    ctx.clearRect(0, 0, m.W, m.H);
    const s = m.store;
    const t = this.theme;
    if (!s || s.n === 0) return;
    const px = m.px;
    const inPlot = m.pointerInPlot();
    let i = s.n - 1;
    if (inPlot) i = m.time.nearest(m.pointer!.x);
    const prec = m.options.precision;

    if (inPlot) {
      const x = Math.round(m.time.x(i));
      const y = Math.round(m.pointer!.y);
      ctx.fillStyle = t.crosshair;
      ctx.fillRect(x, 0, px, m.plotH);
      ctx.fillRect(0, y, m.plotW, px);

      const font = this.font(FONT_PX);
      const g = this.grid(ctx, font);
      const h = Math.round(20 * m.dpr);
      // Price label.
      const price =
        y < m.mainH ? formatPrice(m.price.valueAt(y), prec) : m.paneValueAt(y);
      ctx.fillStyle = t["label-bg"];
      ctx.fillRect(m.plotW + px, Math.max(0, y - (h >> 1)), m.axisW - px, h);
      ctx.fillStyle = t["label-text"];
      ctx.textBaseline = "middle";
      g.draw(price, m.plotW + px + 8 * m.dpr, Math.max(0, y - (h >> 1)) + h / 2);
      // Time label.
      const intraday = tfSeconds(m.tf) < 86400;
      const time = formatCrosshairTime(s.t[i]!, intraday);
      ctx.font = font;
      const tw = Math.ceil(ctx.measureText(time).width + 16 * m.dpr);
      const tx = Math.max(0, Math.min(m.plotW - tw, x - (tw >> 1)));
      ctx.fillStyle = t["label-bg"];
      ctx.fillRect(tx, m.plotH + px, tw, m.axisH - px);
      ctx.fillStyle = t["label-text"];
      ctx.textAlign = "center";
      ctx.fillText(time, tx + tw / 2, m.plotH + m.axisH / 2);
      ctx.textAlign = "left";
    }

    // Legend values (top left): the hovered bar, or the last one. On a
    // narrow chart the row wraps instead of running under the price axis.
    const font = this.font(FONT_PX);
    const g = this.grid(ctx, font);
    ctx.textBaseline = "middle";
    const left = 8 * m.dpr;
    const limit = m.plotW - 8 * m.dpr;
    let x = left;
    let y = 14 * m.dpr;
    const fit = (w: number) => {
      if (x > left && x + w > limit) {
        x = left;
        y += 18 * m.dpr;
      }
    };
    const pair = (name: string, text: string, color: string) => {
      ctx.font = font;
      const nameW = name ? ctx.measureText(name).width + 4 * m.dpr : 0;
      fit(nameW + g.width(text));
      if (name) {
        ctx.fillStyle = t["axis-text"];
        ctx.fillText(name, x, y);
        x += nameW;
      }
      ctx.fillStyle = color;
      g.draw(text, x, y);
      x += g.width(text) + 10 * m.dpr;
    };
    const up = s.c[i]! >= s.o[i]!;
    const color = m.stale ? t["axis-text"] : up ? t["up-live"] : t["down-live"];
    ctx.font = this.font(FONT_PX, 600);
    ctx.fillStyle = t["label-bg"];
    const head = m.options.title ? `${m.options.title} · ${m.tf}` : m.tf;
    ctx.fillText(head, x, y);
    x += ctx.measureText(head).width + 12 * m.dpr;
    pair("O", formatPrice(s.o[i]!, prec), color);
    pair("H", formatPrice(s.h[i]!, prec), color);
    pair("L", formatPrice(s.l[i]!, prec), color);
    pair("C", formatPrice(s.c[i]!, prec), color);
    if (i > 0)
      pair("", formatPct(((s.c[i]! - s.c[i - 1]!) / s.c[i - 1]!) * 100), color);
    if (m.options.volume) pair("Vol", formatVolume(s.v[i]!), t["axis-text"]);
    let row = y + 18 * m.dpr;
    row = this.drawIndicatorLegend(ctx, i, row);

    // Honest data, part 3: say what is known about the bar under the cursor.
    const notes: [string, string][] = [];
    const flags = s.flags[i]!;
    if (flags & BarFlag.Revised)
      notes.push(["Changed after it closed (a late update)", t.revised]);
    if (flags & BarFlag.Backfilled)
      notes.push(["Filled in from history: not received live", t.revised]);
    const missing = m.dataGapAfter(s, i - 1);
    if (missing > 0) {
      const from = tfNext(m.tf, s.t[i - 1]!);
      const intraday = tfSeconds(m.tf) < 86400;
      notes.push([
        `No data before this bar: ${missing} ${missing === 1 ? "bar" : "bars"} missing since ${formatCrosshairTime(from, intraday)}`,
        t.gap,
      ]);
    }
    ctx.font = font;
    for (const [text, c] of notes) {
      ctx.fillStyle = c;
      ctx.fillRect(8 * m.dpr, row - 1 * m.dpr, 10 * m.dpr, 2 * m.dpr);
      ctx.fillStyle = t["axis-text"];
      ctx.fillText(text, 22 * m.dpr, row);
      row += 18 * m.dpr;
    }
  }

  // ------------------------------------------------------------ indicators

  /** Overlay colours by slot; oscillators have fixed ones. */
  private indicatorColor(k: number): string {
    const t = this.theme;
    const slots = [
      t["series-1"],
      t["series-2"],
      t["series-3"],
      t["series-4"],
      t["series-5"],
    ];
    return slots[k % slots.length]!;
  }

  /** A polyline through the defined values of col over [from, to]; breaks at gaps. */
  private strokeLine(
    ctx: Painter,
    col: Float64Array,
    from: number,
    to: number,
    color: string,
    y: (v: number) => number,
  ): void {
    const m = this.m;
    ctx.beginPath();
    let pen = false;
    for (let i = Math.max(0, from); i <= to; i++) {
      const v = col[i]!;
      if (Number.isNaN(v)) {
        pen = false;
        continue;
      }
      const x = m.time.x(i);
      if (pen) ctx.lineTo(x, y(v));
      else ctx.moveTo(x, y(v));
      pen = true;
    }
    ctx.lineWidth = 1.5 * m.dpr;
    ctx.lineJoin = "round";
    ctx.lineCap = "round";
    ctx.strokeStyle = color;
    ctx.stroke();
  }

  private drawOverlays(ctx: Painter, _s: BarStore, from: number, to: number): void {
    const m = this.m;
    let k = 0;
    const y = (v: number) => m.price.yf(v);
    for (const ind of m.indicators) {
      if (!ind.overlay) continue;
      const color = this.indicatorColor(k++);
      for (const line of ind.lines)
        this.strokeLine(ctx, ind.col(line), from, to, color, y);
    }
  }

  /** Bollinger fills under the candles, opaque. */
  private drawBandFills(ctx: Painter, _s: BarStore, from: number, to: number): void {
    const m = this.m;
    for (const ind of m.indicators) {
      if (ind.spec.kind !== "bb") continue;
      const up = ind.col("upper");
      const lo = ind.col("lower");
      let start = Math.max(from, 0);
      while (start <= to && Number.isNaN(up[start]!)) start++;
      if (start >= to) continue;
      ctx.beginPath();
      for (let i = start; i <= to; i++)
        ctx.lineTo(m.time.x(i), m.price.yf(up[i]!));
      for (let i = to; i >= start; i--)
        ctx.lineTo(m.time.x(i), m.price.yf(lo[i]!));
      ctx.closePath();
      ctx.fillStyle = this.theme.band;
      ctx.fill();
    }
  }

  /**
   * Oscillator panes under the price. The closed part goes on the bars layer;
   * live = true draws only the forming segment, on the live layer.
   */
  private drawPanes(
    ctx: Painter,
    _s: BarStore,
    from: number,
    to: number,
    live: boolean,
  ): void {
    const m = this.m;
    const t = this.theme;
    const px = m.px;
    let k = 0;
    for (const ind of m.indicators) {
      if (ind.overlay) continue;
      const scale = m.panes[k];
      if (!scale) break;
      const top = m.mainH + k * m.paneH;
      const y = (v: number) => scale.yf(v);
      ctx.save();
      ctx.beginPath();
      ctx.rect(0, top + px, m.plotW, m.paneH - px);
      ctx.clip();
      if (!live) {
        // Separator and reference lines.
        ctx.fillStyle = t.axis;
        ctx.fillRect(0, top, m.W, px);
        ctx.fillStyle = t.grid;
        const refs =
          ind.spec.kind === "rsi" ? [30, 70] : ind.spec.kind === "macd" ? [0] : [];
        for (const r of refs) ctx.fillRect(0, Math.round(y(r)), m.plotW, px);
      }
      if (ind.spec.kind === "macd") {
        const hist = ind.col("hist");
        const w = Math.max(px, Math.floor(m.time.spacing * 0.6));
        const zero = Math.round(y(0));
        for (const positive of [true, false]) {
          ctx.beginPath();
          for (let i = Math.max(0, from); i <= to; i++) {
            const v = hist[i]!;
            if (Number.isNaN(v) || v >= 0 !== positive) continue;
            if (live && i !== to) continue;
            const yy = Math.round(y(v));
            ctx.rect(
              Math.round(m.time.x(i)) - (w >> 1),
              Math.min(yy, zero),
              w,
              Math.max(px, Math.abs(yy - zero)),
            );
          }
          ctx.fillStyle = positive ? t["vol-up"] : t["vol-down"];
          ctx.fill();
        }
        this.strokeLine(ctx, ind.col("macd"), from, to, t["series-1"], y);
        this.strokeLine(ctx, ind.col("signal"), from, to, t["series-2"], y);
      } else {
        const color = ind.spec.kind === "rsi" ? t["series-4"] : t["series-3"];
        this.strokeLine(ctx, ind.col(ind.lines[0]!), from, to, color, y);
      }
      ctx.restore();
      if (!live) {
        // Axis labels of the pane.
        ctx.font = this.font(FONT_PX);
        ctx.textBaseline = "middle";
        ctx.fillStyle = t["axis-text"];
        const marks = ind.spec.kind === "rsi" ? [30, 70] : [scale.max, scale.min];
        for (const mk of marks) {
          const yy = Math.min(
            top + m.paneH - 8 * m.dpr,
            Math.max(top + 8 * m.dpr, y(mk)),
          );
          ctx.fillText(
            mk.toFixed(Math.abs(mk) >= 100 ? 0 : 2),
            m.plotW + 8 * m.dpr,
            yy,
          );
        }
      }
      k++;
    }
  }

  /** Legend rows for the indicators at bar i; returns the y of the next free row. */
  private drawIndicatorLegend(ctx: Painter, i: number, y0: number): number {
    const m = this.m;
    const t = this.theme;
    const font = this.font(FONT_PX);
    const g = this.grid(ctx, font);
    const prec = m.options.precision;
    let y = y0;
    let k = 0;
    let pane = 0;
    for (const ind of m.indicators) {
      const vals: [string, string][] = [];
      let color: string;
      if (ind.overlay) {
        color = this.indicatorColor(k++);
        for (const line of ind.lines)
          vals.push([
            ind.lines.length > 1 ? line : "",
            formatPrice(ind.col(line)[i]!, prec),
          ]);
      } else {
        color =
          ind.spec.kind === "rsi"
            ? t["series-4"]
            : ind.spec.kind === "macd"
              ? t["series-1"]
              : t["series-3"];
        for (const line of ind.lines) {
          const v = ind.col(line)[i]!;
          vals.push([
            ind.lines.length > 1 ? line : "",
            Number.isNaN(v) ? "–" : v.toFixed(2),
          ]);
        }
      }
      // Overlays stack under the OHLC line; a pane's legend sits in the pane.
      const yy = ind.overlay ? y : m.mainH + pane * m.paneH + 14 * m.dpr;
      let x = 8 * m.dpr;
      ctx.fillStyle = color;
      ctx.fillRect(x, yy - 1 * m.dpr, 10 * m.dpr, 2 * m.dpr);
      x += 14 * m.dpr;
      ctx.font = font;
      ctx.fillStyle = t["axis-text"];
      ctx.fillText(ind.label, x, yy);
      x += ctx.measureText(ind.label).width + 6 * m.dpr;
      for (const [name, v] of vals) {
        if (name) {
          ctx.fillStyle = t["axis-text"];
          ctx.fillText(name, x, yy);
          x += ctx.measureText(name).width + 4 * m.dpr;
        }
        ctx.fillStyle = t["label-bg"];
        const text = v.replace("NaN", "–");
        g.draw(text, x, yy);
        x += g.width(text) + 8 * m.dpr;
      }
      if (ind.overlay) y += 18 * m.dpr;
      else pane++;
    }
    return y;
  }
}
