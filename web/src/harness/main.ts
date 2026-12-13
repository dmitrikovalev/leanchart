// The edge-case harness (chart-library-plan §4.7): no server. A seeded feed
// goes through live chaos into the chart, which is used only through the
// public API; an invariant line compares the chart's bars with the reference
// built from the clean stream, and a leak panel checks destroy().
import { probe } from "./probe"; // first: before the library loads
import { createChart, type ChartApi, type TF } from "../lib/index";
import type { Bar, Tick } from "../lib/core/types";
import { rng, TickGenerator } from "./generator";
import { leaked, type LeakCounts } from "./leaks";
import { compareBars, referenceBars } from "./reference";

const $ = <T extends HTMLElement>(id: string) =>
  document.getElementById(id) as T;
const q = new URLSearchParams(location.search);
const num = (id: string) => Number(($(id) as HTMLInputElement).value);
const checked = (id: string) => ($(id) as HTMLInputElement).checked;

// ------------------------------------------------------------------ state

type Volume = "volume" | "dayVolume" | "none";
const BASE: TF = "1m";
const HISTORY_SECONDS = 3 * 3600;

let chart: ChartApi;
let gen: TickGenerator;
let rand: () => number;
let feedTime = 0; // feed clock, Unix seconds
let clean: Tick[] = []; // every generated tick, in time order
let known: Tick[] = []; // what the chart could know: delivered or backfilled
let buffer: { due: number; tick: Tick }[] = []; // reordering: ticks held back
let outageUntil = 0;
let outageFrom = 0;
let resets: number[] = []; // dayVolume bases after backfills
let reconnectTimes: number[] = [];
let paused = false;
const sent = {
  ticks: 0,
  duplicates: 0,
  dropped: 0,
  held: 0,
  outages: 0,
  lost: 0,
};

function options() {
  return {
    seed: num("seed"),
    rate: checked("burst") ? 1000 : num("rate"),
    volume: ($("volume") as HTMLSelectElement).value as Volume,
    duplicate: num("dup") / 100,
    reorder: num("reorder"),
    drop: num("drop") / 100,
    outage: num("outage"),
    speed: num("speed"),
  };
}

// ------------------------------------------------------------------ setup

function start(): void {
  const o = options();
  chart?.destroy();
  rand = rng(o.seed * 7919 + 1);
  const t0 = Math.floor(Date.now() / 1000 / 60) * 60 - HISTORY_SECONDS;
  gen = new TickGenerator({
    seed: o.seed,
    start: t0,
    rate: Math.min(o.rate, 20),
    volume: o.volume,
    resolution: o.volume === "dayVolume" ? 1 : 0,
  });
  // History: three hours of bars from the same stream, ending on a minute boundary.
  clean = gen.next(HISTORY_SECONDS);
  known = clean.slice();
  feedTime = gen.now;
  buffer = [];
  resets = [];
  reconnectTimes = [];
  outageUntil = 0;
  Object.assign(sent, {
    ticks: 0,
    duplicates: 0,
    dropped: 0,
    held: 0,
    outages: 0,
    lost: 0,
  });
  const lastHistory = clean[clean.length - 1];
  gen = new TickGenerator({
    seed: o.seed + 1,
    start: feedTime,
    rate: o.rate,
    volume: o.volume,
    resolution: o.volume === "dayVolume" ? 1 : 0,
    startPrice: lastHistory?.price ?? 46590.85,
    // The feed continues the session's running total. The chart got bars,
    // not totals, so its first live reading is its base: so is the
    // reference's (a stated limit of dayVolume, lib/core/ticks.ts).
    dayVolumeStart: lastHistory?.dayVolume ?? 0,
  });
  resets.push(feedTime);
  chart = createChart($("chart"), {
    timeframe: BASE,
    title: "HARNESS",
    watermark: "Synthetic data",
    indicators: ["EMA 20"],
    volume: o.volume !== "none",
    autoTimeframe: checked("auto"),
    ...({ debug: true } as object),
  });
  chart.setHistory(referenceBars(clean, BASE));
  chart.on("integrity", renderIntegrity);
}

// ------------------------------------------------------------------ the feed

function deliver(t: Tick): void {
  chart.pushTick({ ...t });
  sent.ticks++;
  known.push(t);
}

function step(realDt: number): void {
  if (paused) return;
  const o = options();
  const dt = realDt * o.speed;
  feedTime += dt;
  const ticks = gen.next(dt);
  for (const t of ticks) {
    clean.push(t);
    if (outageUntil > 0) {
      // Ticks of the outage are lost; the first tick after it arrives only
      // after the reconnect and its backfill, as on a real feed.
      if (t.time < outageUntil) {
        sent.lost++;
        continue;
      }
      reconnect(outageUntil);
    }
    if (rand() < o.drop) {
      sent.dropped++;
      continue;
    }
    if (o.reorder > 0) {
      buffer.push({ due: t.time + rand() * o.reorder, tick: t });
      sent.held++;
    } else {
      deliver(t);
      if (rand() < o.duplicate) {
        chart.pushTick({ ...t });
        sent.duplicates++;
      }
    }
  }
  if (buffer.length > 0) {
    buffer.sort((a, b) => a.due - b.due);
    while (buffer.length > 0 && buffer[0]!.due <= feedTime) {
      const { tick } = buffer.shift()!;
      deliver(tick);
      if (rand() < o.duplicate) {
        chart.pushTick({ ...tick });
        sent.duplicates++;
      }
    }
  }
  if (outageUntil > 0 && feedTime >= outageUntil) reconnect(outageUntil);
}

function disconnect(): void {
  const o = options();
  if (outageUntil > 0) return;
  outageFrom = feedTime;
  outageUntil = feedTime + o.outage;
  buffer = []; // the socket is gone: nothing held arrives
  sent.outages++;
  chart.setConnection("reconnecting");
}

function reconnect(at: number): void {
  // What REST returns for the outage: complete bars of every bucket it
  // touched, from the whole stream up to the reconnect (harness/chaos.ts,
  // backfillFor).
  const first = Math.floor(outageFrom / 60) * 60;
  const upTo = clean.filter((t) => t.time < at);
  const backfill = referenceBars(upTo, BASE).filter((b) => b.time >= first);
  // The chart now knows every tick of those buckets.
  const have = new Set(known);
  for (const t of upTo) if (t.time >= first && !have.has(t)) known.push(t);
  // REST knows the true volume of the buckets it covers: a dayVolume base
  // the chart had to guess inside them no longer applies there.
  resets = resets.filter((r) => r < first || r >= at);
  resets.push(at);
  reconnectTimes.push(at);
  chart.mergeHistory(backfill);
  chart.setConnection("live");
  outageUntil = 0;
}

// ------------------------------------------------------------------ chaos for the view

let lastResize = 0;
let lastSwitch = 0;
function viewChaos(now: number): void {
  const box = $("chart");
  if (checked("resizes") && now - lastResize > 700) {
    lastResize = now;
    // Up to 40 % off each side, so a phone keeps a usable chart.
    const stage = box.parentElement!.getBoundingClientRect();
    box.style.right = `${Math.round(rand() * 0.4 * stage.width)}px`;
    box.style.bottom = `${Math.round(rand() * 0.4 * stage.height)}px`;
  }
  if (checked("switches") && now - lastSwitch > 1500) {
    lastSwitch = now;
    const tfs: TF[] = ["1m", "5m", "15m", "1h"];
    chart.setTimeframe(tfs[Math.floor(rand() * tfs.length)]!);
  }
}

// ------------------------------------------------------------------ readouts

function renderIntegrity(): void {
  const i = chart.integrity();
  $("integrity").textContent = Object.entries(i)
    .map(([k, v]) => `${k} ${v}`)
    .join(" · ");
}

function invariant(): void {
  const out = $("invariant");
  const debugBars = (chart as unknown as { debugBars?: (tf: TF) => Bar[] })
    .debugBars;
  if (typeof debugBars !== "function") {
    out.textContent =
      "Invariant: needs createChart({ debug: true }) to expose debugBars (not in this build).";
    out.className = "warn";
    return;
  }
  const o = options();
  const ordered = known.slice().sort((a, b) => a.time - b.time);
  const expected = referenceBars(ordered, BASE, resets);
  const actual = debugBars.call(chart, BASE);
  // Ticks still held back by reordering may land in the last bars: compare
  // up to the oldest held tick's bucket.
  const cut =
    buffer.length > 0
      ? Math.min(...buffer.map((b) => Math.floor(b.tick.time / 60) * 60))
      : Infinity;
  const skipVolume = o.volume === "dayVolume" && o.reorder > 0;
  // dayVolume after a backfill: the rise between the backfill's end and the
  // first live total is in neither (the base restarts there), so the bucket
  // of each reconnect may differ by one tick's volume (a stated limit).
  const reconnectBuckets = new Set(
    o.volume === "dayVolume"
      ? reconnectTimes.map((r) => Math.floor(r / 60) * 60)
      : [],
  );
  const tolerance = (t: number) => (reconnectBuckets.has(t) ? 1.02 : 1e-6);
  const mism = compareBars(
    actual.filter((b) => b.time < cut),
    expected.filter((b) => b.time < cut),
    tolerance,
    5,
    skipVolume,
  );
  if (mism.length === 0) {
    const notes = [
      skipVolume
        ? "prices only: dayVolume with reordering moves volume between bars"
        : "",
      reconnectBuckets.size > 0
        ? "reconnect buckets within one tick's volume: the dayVolume base restarts after a backfill"
        : "",
    ].filter(Boolean);
    out.textContent = `Invariant holds: ${expected.filter((b) => b.time < cut).length} bars equal the reference${notes.length ? ` (${notes.join("; ")}; stated limits)` : ""}.`;
    out.className = "ok";
  } else {
    const m = mism[0]!;
    const at = new Date(m.time * 1000).toISOString().slice(11, 16);
    out.textContent = `Invariant broken: ${mism.length}${mism.length === 5 ? "+" : ""} mismatches; first at ${at} UTC, ${m.field}: expected ${m.expected}, chart ${m.actual}. Expected when ticks arrive later than the 2-bar late window.`;
    out.className = "bad";
  }
}

function renderFeed(): void {
  const s = chart.stats();
  const held = buffer.length;
  $("feed").textContent =
    `sent ${sent.ticks} · duplicates ${sent.duplicates} · dropped ${sent.dropped} · held ${held} · outages ${sent.outages} (lost ${sent.lost})` +
    ` · frame p99 ${Number.isFinite(s.frameMs.p99) ? s.frameMs.p99.toFixed(1) + " ms" : "–"} · push→pixel p50 ${s.pushToPixelMs.p50.toFixed(1)} / p99 ${s.pushToPixelMs.p99.toFixed(1)} ms`;
}

// ------------------------------------------------------------------ leaks

function leakTest(): void {
  const out = $("leaks");
  const base = probe.counts();
  const host = document.createElement("div");
  host.style.cssText =
    "position:absolute;left:-10000px;top:0;width:400px;height:300px";
  document.body.appendChild(host);
  const bars = referenceBars(clean.slice(-2000), BASE);
  for (let i = 0; i < 100; i++) {
    const c = createChart(host, {
      timeframe: BASE,
      indicators: ["EMA 20", "RSI 14"],
    });
    c.setHistory(bars);
    c.pushTick({ time: feedTime, price: bars[bars.length - 1]!.close });
    c.setTimeframe("5m");
    c.resize(300 + i, 200);
    c.destroy();
  }
  host.remove();
  // Let frames and timers that destroy() cancelled settle, then compare.
  setTimeout(() => {
    const diff = leaked(probe.counts(), base);
    const fmt = (c: LeakCounts) =>
      Object.entries(c)
        .map(([k, v]) => `${k} ${v}`)
        .join(", ");
    out.textContent =
      Object.keys(diff).length === 0
        ? `100 × create, data, switch, resize, destroy: every count back at baseline (${fmt(base)}).`
        : `Leak after 100 cycles: ${JSON.stringify(diff)} (baseline ${fmt(base)}).`;
    out.className = Object.keys(diff).length === 0 ? "ok" : "bad";
  }, 300);
}

function renderLive(): void {
  const c = probe.counts();
  $("live").textContent = Object.entries(c)
    .map(([k, v]) => `${k} ${v}`)
    .join(" · ");
}

// ------------------------------------------------------------------ wiring

for (const [id, v] of q) {
  const el = document.getElementById(id) as HTMLInputElement | null;
  if (el) el.type === "checkbox" ? (el.checked = v === "1") : (el.value = v);
}
start();
if (q.has("debug")) {
  // Harness state for debugging in the console; never in the library.
  (window as unknown as { __harness: unknown }).__harness = {
    chart: () => chart,
    known: () => known,
    clean: () => clean,
    resets: () => resets,
    refBars: (ticks: Tick[], r: number[] = []) => referenceBars(ticks, BASE, r),
    reference: () =>
      referenceBars(
        known.slice().sort((a, b) => a.time - b.time),
        BASE,
        resets,
      ),
  };
}
$("restart").onclick = start;
$("disconnect").onclick = disconnect;
$("pause").onclick = () => {
  paused = !paused;
  $("pause").textContent = paused ? "Resume" : "Pause";
};
$("leaktest").onclick = leakTest;
$("destroy").onclick = () => {
  chart.destroy();
  renderLive();
  $("invariant").textContent =
    "Destroyed. Live counts below should show only the harness's own timers.";
};
($("auto") as HTMLInputElement).onchange = () =>
  chart.setAutoTimeframe(checked("auto"));

let last = performance.now();
let lastSlow = 0;
setInterval(() => {
  const now = performance.now();
  if (!chart.destroyed) {
    step((now - last) / 1000);
    viewChaos(now);
    if (now - lastSlow > 1000) {
      lastSlow = now;
      invariant();
      renderFeed();
      renderIntegrity();
    }
  }
  renderLive();
  last = now;
}, 50);
