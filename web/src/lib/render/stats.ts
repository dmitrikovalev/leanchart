/** A fixed ring of samples with percentiles, allocation-free after construction. */
export class Samples {
  private buf: Float64Array;
  private sorted: Float64Array;
  private n = 0;
  private at = 0;

  constructor(size = 1024) {
    this.buf = new Float64Array(size);
    this.sorted = new Float64Array(size);
  }

  push(v: number): void {
    this.buf[this.at] = v;
    this.at = (this.at + 1) % this.buf.length;
    if (this.n < this.buf.length) this.n++;
  }

  get count(): number {
    return this.n;
  }

  reset(): void {
    this.n = 0;
    this.at = 0;
  }

  /** p in [0, 1]; NaN without samples. */
  percentile(p: number): number {
    if (this.n === 0) return NaN;
    const s = this.sorted.subarray(0, this.n);
    s.set(this.buf.subarray(0, this.n));
    s.sort();
    return s[Math.min(this.n - 1, Math.floor(p * this.n))]!;
  }

  max(): number {
    let m = -Infinity;
    for (let i = 0; i < this.n; i++) m = Math.max(m, this.buf[i]!);
    return this.n ? m : NaN;
  }
}

/** The engine's own counters (plan D15, tools/bench/README.md). */
export class FrameStats {
  frames = 0;
  frameMs = new Samples();
  drawMs = new Samples();
  /** From a push (tick or bar) to the frame that drew it. */
  pushToPixelMs = new Samples();
  ticks = 0;
  busyMs = 0;
  /**
   * Frame intervals count only within a run of consecutive frames: a frame
   * requested within ~one refresh of the previous one. The engine draws on
   * demand (docs/design.md §8), so the gap between two isolated ticks is not
   * a frame time; a run (pan, zoom, a fast feed) is.
   */
  frame(start: number, end: number, continuous: boolean): void {
    this.frames++;
    if (continuous) this.frameMs.push(start - this.lastFrame);
    this.lastFrame = start;
    this.drawMs.push(end - start);
    this.busyMs += end - start;
  }

  lastFrame = 0;

  reset(): void {
    this.frames = 0;
    this.ticks = 0;
    this.busyMs = 0;
    this.frameMs.reset();
    this.drawMs.reset();
    this.pushToPixelMs.reset();
  }
}
