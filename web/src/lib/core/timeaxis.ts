// Which bars get a label on the time axis. Pure; the only platform call is
// the local-time offset of a Date.

/** Kinds of time-axis labels, by weight (coarser boundaries win). */
export const enum TimeMark {
  None = 0,
  Minute = 1,
  Minute5 = 2,
  Minute15 = 3,
  Minute30 = 4,
  Hour = 5,
  Hour4 = 6,
  Hour12 = 7,
  Day = 8,
  Month = 9,
  Year = 10,
}

let cachedOffsetFor = NaN;
let cachedOffset = 0;

/** Local-time offset in seconds at Unix time t (cached per hour). */
export function tzOffset(t: number): number {
  const hour = Math.floor(t / 3600);
  if (hour !== cachedOffsetFor) {
    cachedOffsetFor = hour;
    cachedOffset = -new Date(t * 1000).getTimezoneOffset() * 60;
  }
  return cachedOffset;
}

const PERIODS: [number, TimeMark][] = [
  [43200, TimeMark.Hour12],
  [14400, TimeMark.Hour4],
  [3600, TimeMark.Hour],
  [1800, TimeMark.Minute30],
  [900, TimeMark.Minute15],
  [300, TimeMark.Minute5],
  [60, TimeMark.Minute],
];

/**
 * The weight of the boundary between two consecutive bars (local time): a
 * new year beats a new month beats a new day beats an hour, and so on. The
 * time axis keeps the heaviest marks that fit.
 */
export function boundaryMark(prev: number, t: number): TimeMark {
  const lp = prev + tzOffset(prev);
  const lt = t + tzOffset(t);
  if (Math.floor(lp / 86400) !== Math.floor(lt / 86400)) {
    const a = new Date(prev * 1000);
    const b = new Date(t * 1000);
    if (a.getFullYear() !== b.getFullYear()) return TimeMark.Year;
    if (a.getMonth() !== b.getMonth()) return TimeMark.Month;
    return TimeMark.Day;
  }
  for (const [p, mark] of PERIODS)
    if (Math.floor(lp / p) !== Math.floor(lt / p)) return mark;
  return TimeMark.None;
}

export interface AxisMark {
  /** Bar index. */
  i: number;
  x: number;
  mark: TimeMark;
}

/**
 * Picks the labels of the time axis among bars [from, to]: the heaviest
 * boundaries first, each at least `minGap` from those already kept.
 */
export function pickAxisMarks(
  t: ArrayLike<number>,
  from: number,
  to: number,
  x: (i: number) => number,
  width: number,
  minGap: number,
): AxisMark[] {
  const marks: AxisMark[] = [];
  for (let i = Math.max(1, from); i <= to; i++) {
    const mark = boundaryMark(t[i - 1]!, t[i]!);
    if (mark) marks.push({ i, x: x(i), mark });
  }
  marks.sort((a, b) => b.mark - a.mark || a.x - b.x);
  const kept: AxisMark[] = [];
  for (const m of marks) {
    if (m.x < 0 || m.x > width) continue;
    if (kept.every((k) => Math.abs(k.x - m.x) >= minGap)) kept.push(m);
  }
  return kept;
}

/**
 * True when the gap between two consecutive bars is a session break rather
 * than missing data: the instrument does not trade around the clock and the
 * gap crosses a UTC day boundary (a night, a weekend, a holiday).
 */
export function isSessionBreak(
  prev: number,
  next: number,
  continuous: boolean,
): boolean {
  if (continuous) return false;
  return Math.floor(prev / 86400) !== Math.floor(next / 86400);
}
