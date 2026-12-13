// Chaos for the harness (chart-library-plan §4.7): duplicates, reordering,
// dropped ticks and outages followed by a backfill, applied to a clean,
// ordered stream with a seed. It returns the stream a chart receives and the
// bars that chart must end with. Pure: no DOM, no clock.

import { tfStart, type TF } from "../lib/core/timeframe";
import type { Bar, Tick } from "../lib/core/types";
import { rng } from "./generator";
import { referenceBars } from "./reference";

/** What a host passes to the chart, in order. */
export type FeedEvent =
  | { kind: "tick"; tick: Tick }
  /** The feed dropped: the host calls setConnection("reconnecting"). */
  | { kind: "disconnect"; at: number }
  /**
   * The feed is back. `backfill` is what the host fetches over REST for the
   * outage (mergeHistory): complete bars for every bucket the outage
   * touched, the last one as it stood at the reconnect.
   */
  | { kind: "reconnect"; at: number; backfill: Bar[] };

export interface Outage {
  /** Unix seconds when the feed drops. */
  at: number;
  seconds: number;
}

export interface ChaosOptions {
  seed: number;
  tf: TF;
  /** Probability that a tick is sent twice in a row (a transport replay). */
  duplicateRate: number;
  /**
   * Ticks arrive up to this many seconds late, shuffled. Keep it below one
   * bar of `tf`: a tick later than the 2-bar late window is dropped by
   * design and the invariant no longer holds.
   */
  reorderWindow: number;
  /** Probability that a live tick is lost. Lost ticks are lost data. */
  dropRate: number;
  outages: Outage[];
}

export const noChaos: ChaosOptions = {
  seed: 1,
  tf: "1m",
  duplicateRate: 0,
  reorderWindow: 0,
  dropRate: 0,
  outages: [],
};

export interface ChaosResult {
  events: FeedEvent[];
  /**
   * The bars a correct chart shows after all events: the reference over the
   * ticks it could know, i.e. every tick that was not dropped, plus, for
   * buckets an outage touched, every tick up to the reconnect (REST has
   * them all).
   */
  expected: Bar[];
  stats: {
    ticks: number;
    duplicates: number;
    dropped: number;
    reordered: number;
    lostToOutage: number;
  };
}

export function applyChaos(
  clean: readonly Tick[],
  options: Partial<ChaosOptions> = {},
): ChaosResult {
  const o = { ...noChaos, ...options };
  const rand = rng(o.seed);
  const outages = [...o.outages].sort((a, b) => a.at - b.at);
  const inOutage = (t: number) =>
    outages.find((w) => t >= w.at && t < w.at + w.seconds);
  // Buckets an outage touched: from the bucket of its start to the bucket of its end.
  const covered = (t: number) =>
    outages.find((w) => {
      const b = tfStart(o.tf, t);
      return (
        b >= tfStart(o.tf, w.at) &&
        b <= tfStart(o.tf, w.at + w.seconds) &&
        t < w.at + w.seconds
      );
    });

  const stats = {
    ticks: 0,
    duplicates: 0,
    dropped: 0,
    reordered: 0,
    lostToOutage: 0,
  };
  const known: Tick[] = [];
  type Keyed = { key: number; seq: number; ev: FeedEvent };
  const keyed: Keyed[] = [];
  let seq = 0;
  const sameTime = new Map<number, number>();

  for (const t of clean) {
    const dropped = rand() < o.dropRate;
    const outage = inOutage(t.time);
    if (covered(t.time) || !dropped) known.push(t);
    if (outage) {
      stats.lostToOutage++;
      continue;
    }
    if (dropped) {
      stats.dropped++;
      continue;
    }
    // Arrival: up to reorderWindow late, but never across an outage edge.
    let key = t.time;
    if (o.reorderWindow > 0) {
      // Ticks stamped with the same time move together, in their order: with
      // whole-second stamps (Twelve Data) their order within the second is
      // unknowable to any client, so it is not tested (a stated limit).
      let offset = sameTime.get(t.time);
      if (offset === undefined)
        sameTime.set(t.time, (offset = rand() * o.reorderWindow));
      key += offset;
      const next = outages.find((w) => w.at > t.time);
      if (next) key = Math.min(key, next.at - 1e-6);
    }
    keyed.push({ key, seq: seq++, ev: { kind: "tick", tick: { ...t } } });
    if (rand() < o.duplicateRate) {
      keyed.push({ key, seq: seq++, ev: { kind: "tick", tick: { ...t } } });
      stats.duplicates++;
    }
  }

  for (const w of outages) {
    const end = w.at + w.seconds;
    // Just before their moment, so a tick stamped exactly at the reconnect
    // arrives after the backfill, as it would on a real feed.
    keyed.push({
      key: w.at - 1e-9,
      seq: seq++,
      ev: { kind: "disconnect", at: w.at },
    });
    keyed.push({
      key: end - 1e-9,
      seq: seq++,
      ev: {
        kind: "reconnect",
        at: end,
        backfill: backfillFor(clean, w, o.tf),
      },
    });
  }

  // A duplicate shares its original's key and follows it in seq, so it
  // stays next to it after the sort.
  keyed.sort((a, b) => a.key - b.key || a.seq - b.seq);
  const events: FeedEvent[] = [];
  let lastTickTime = -Infinity;
  for (const k of keyed) {
    events.push(k.ev);
    if (k.ev.kind === "tick") {
      stats.ticks++;
      if (k.ev.tick.time < lastTickTime) stats.reordered++;
      lastTickTime = Math.max(lastTickTime, k.ev.tick.time);
    }
  }
  const resets = outages.map((w) => w.at + w.seconds);
  return { events, expected: referenceBars(known, o.tf, resets), stats };
}

/**
 * What a host's REST call returns after an outage: complete bars for every
 * bucket the outage touched, built from the whole stream up to the reconnect
 * (so the first bar's volume counts from the bar before it, as REST does).
 */
function backfillFor(clean: readonly Tick[], w: Outage, tf: TF): Bar[] {
  const end = w.at + w.seconds;
  const first = tfStart(tf, w.at);
  return referenceBars(
    clean.filter((t) => t.time < end),
    tf,
  ).filter((b) => b.time >= first);
}
