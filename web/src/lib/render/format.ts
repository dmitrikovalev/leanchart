import { TimeMark } from "../core/timeaxis";
import type { Painter } from "./painter";

// Number and time formatting for the canvas (docs/design.md §4). Every Intl
// formatter is created once and reused.

const priceFormats = new Map<number, Intl.NumberFormat>();

/** Price with the instrument's precision, en-US grouping and a real minus sign. */
export function formatPrice(p: number, precision: number): string {
  if (Math.abs(p) < 0.5 * 10 ** -precision) p = 0; // no "−0"
  let f = priceFormats.get(precision);
  if (!f) {
    f = new Intl.NumberFormat("en-US", {
      minimumFractionDigits: precision,
      maximumFractionDigits: precision,
    });
    priceFormats.set(precision, f);
  }
  return f.format(p).replace("-", "−");
}

const volumeFormat = new Intl.NumberFormat("en-US", {
  notation: "compact",
  maximumFractionDigits: 2,
});

export function formatVolume(v: number): string {
  return Number.isNaN(v) ? "n/a" : volumeFormat.format(v);
}

const pctFormat = new Intl.NumberFormat("en-US", {
  minimumFractionDigits: 2,
  maximumFractionDigits: 2,
  signDisplay: "always",
});

export function formatPct(x: number): string {
  return pctFormat.format(x).replace("-", "−") + "%";
}

// Times are in the viewer's zone, 24-hour (docs/design.md §4).
const hm = new Intl.DateTimeFormat("en-GB", {
  hour: "2-digit",
  minute: "2-digit",
  hourCycle: "h23",
});
const day = new Intl.DateTimeFormat("en-GB", { day: "numeric" });
const dayMonth = new Intl.DateTimeFormat("en-GB", {
  day: "numeric",
  month: "short",
});
const month = new Intl.DateTimeFormat("en-GB", { month: "short" });
const year = new Intl.DateTimeFormat("en-GB", { year: "numeric" });
const full = new Intl.DateTimeFormat("en-GB", {
  weekday: "short",
  day: "numeric",
  month: "short",
  year: "2-digit",
  hour: "2-digit",
  minute: "2-digit",
  hourCycle: "h23",
});
const fullDate = new Intl.DateTimeFormat("en-GB", {
  weekday: "short",
  day: "numeric",
  month: "short",
  year: "numeric",
});

export function formatTimeMark(t: number, mark: TimeMark): string {
  const d = new Date(t * 1000);
  switch (mark) {
    case TimeMark.Year:
      return year.format(d);
    case TimeMark.Month:
      return month.format(d);
    case TimeMark.Day:
      return day.format(d);
    default:
      return hm.format(d);
  }
}

/** The crosshair's time label: date and time for intraday bars, the date otherwise. */
export function formatCrosshairTime(t: number, intraday: boolean): string {
  const d = new Date(t * 1000);
  return intraday ? full.format(d) : fullDate.format(d);
}

export function formatDayMonth(t: number): string {
  return dayMonth.format(new Date(t * 1000));
}

/**
 * Draws numbers on a fixed digit grid, so a live label does not shake as its
 * digits change (docs/design.md §4: canvas has no tabular figures, and the
 * macOS system font has proportional digits).
 */
export class DigitGrid {
  private digit = 0;
  private widths = new Map<string, number>();

  constructor(
    private readonly ctx: Painter,
    readonly font: string,
  ) {
    ctx.font = font;
    for (let d = 0; d <= 9; d++)
      this.digit = Math.max(this.digit, ctx.measureText(String(d)).width);
  }

  private charWidth(ch: string): number {
    if (ch >= "0" && ch <= "9") return this.digit;
    let w = this.widths.get(ch);
    if (w === undefined) {
      this.ctx.font = this.font;
      w = this.ctx.measureText(ch).width;
      this.widths.set(ch, w);
    }
    return w;
  }

  width(s: string): number {
    let w = 0;
    for (const ch of s) w += this.charWidth(ch);
    return w;
  }

  /** Draws s with its left edge at x; the caller sets fillStyle and textBaseline. */
  draw(s: string, x: number, y: number): void {
    this.ctx.font = this.font;
    this.ctx.textAlign = "center";
    for (const ch of s) {
      const w = this.charWidth(ch);
      this.ctx.fillText(ch, x + w / 2, y);
      x += w;
    }
    this.ctx.textAlign = "left";
  }
}
