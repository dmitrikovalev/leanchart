// A seeded tick generator for the harness (chart-library-plan §4.7). Pure: no
// DOM, no clock. The same seed gives the same ticks on every machine.

import type { Tick } from "../lib/core/types";

/** mulberry32: a small, fast, seeded PRNG returning [0, 1). */
export function rng(seed: number): () => number {
  let a = seed >>> 0;
  return () => {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = a;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

/** A standard normal draw (Box–Muller) from a uniform source. */
export function normal(rand: () => number): number {
  const u = Math.max(rand(), 1e-12);
  return Math.sqrt(-2 * Math.log(u)) * Math.cos(2 * Math.PI * rand());
}

export interface GeneratorOptions {
  seed: number;
  /** Unix seconds of the first tick. */
  start: number;
  /** Mean ticks per second (Poisson arrivals). */
  rate: number;
  startPrice: number;
  /** Volatility of log price per sqrt(second). */
  sigma: number;
  /** Price decimals. */
  precision: number;
  /**
   * What the ticks carry: nothing (crypto and FX on Twelve Data), per-tick
   * `volume`, or a running `dayVolume` (equities on Twelve Data).
   */
  volume: "none" | "volume" | "dayVolume";
  /** The running dayVolume to continue from (a feed after its history). */
  dayVolumeStart: number;
  /**
   * Time resolution of the stamps in seconds: 1 imitates Twelve Data's
   * whole-second timestamps; 0 keeps fractional times.
   */
  resolution: number;
}

export const defaultGenerator: GeneratorOptions = {
  seed: 1,
  start: Date.UTC(2026, 11, 13, 12, 0, 0) / 1000,
  rate: 5,
  startPrice: 46590.85,
  sigma: 0.0002,
  precision: 2,
  volume: "volume",
  dayVolumeStart: 0,
  resolution: 0,
};

/**
 * Generates ticks in time order. `next(seconds)` returns the ticks of the
 * next `seconds` of feed time; calls continue where the last one stopped.
 */
export class TickGenerator {
  private rand: () => number;
  private time: number;
  private logp: number;
  private day = 0;
  private readonly o: GeneratorOptions;

  constructor(options: Partial<GeneratorOptions> = {}) {
    this.o = { ...defaultGenerator, ...options };
    this.rand = rng(this.o.seed);
    this.time = this.o.start;
    this.logp = Math.log(this.o.startPrice);
    this.day = this.o.dayVolumeStart;
  }

  /** Feed time reached so far (Unix seconds). */
  get now(): number {
    return this.time;
  }

  next(seconds: number): Tick[] {
    const out: Tick[] = [];
    const end = this.time + seconds;
    const f = 10 ** this.o.precision;
    for (;;) {
      // Exponential inter-arrival times give Poisson arrivals.
      const dt =
        -Math.log(Math.max(this.rand(), 1e-12)) / Math.max(this.o.rate, 1e-9);
      if (this.time + dt > end) {
        this.time = end;
        return out;
      }
      this.time += dt;
      this.logp += this.o.sigma * Math.sqrt(dt) * normal(this.rand);
      const price = Math.round(Math.exp(this.logp) * f) / f;
      const time =
        this.o.resolution > 0
          ? Math.floor(this.time / this.o.resolution) * this.o.resolution
          : this.time;
      const tick: Tick = { time, price };
      const size = Math.round(this.rand() * 100) / 100 + 0.01;
      if (this.o.volume === "volume") tick.volume = size;
      if (this.o.volume === "dayVolume") {
        this.day = Math.round((this.day + size) * 100) / 100;
        tick.dayVolume = this.day;
      }
      out.push(tick);
    }
  }
}

/** All ticks of `seconds` of feed time, in order. */
export function generateTicks(
  seconds: number,
  options: Partial<GeneratorOptions> = {},
): Tick[] {
  return new TickGenerator(options).next(seconds);
}
