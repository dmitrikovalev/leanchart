import type { BarInput, TF } from "../lib/index";

// Feed faults for the demo, applied between the socket and the chart, so
// they work on the real feed too:
//   - duplicates: every bar update is delivered twice (the chart counts and
//     ignores the copy);
//   - outage: updates are dropped for a while, then the snapshot is asked
//     again and merged (the chart marks what it had missed).
//
// Reordering is not offered here on purpose: our server sends whole bars
// over one ordered connection, and a bar carries no sequence number, so a
// reordered copy of the same bar cannot be told from a newer one. The
// harness page shows out-of-order handling on ticks, which carry a time.

export class Chaos {
  duplicates = false;
  /** True while a simulated outage drops the feed. */
  down = false;
  dropped = 0;
  duplicated = 0;
  /** Set by the feed: delivers a bar to the chart. */
  deliver: (bar: BarInput, tf: TF) => void = () => {};
  /** Set by the feed: an outage started (true) or ended (false). */
  onOutage: (down: boolean) => void = () => {};
  private timer: ReturnType<typeof setTimeout> | undefined;

  push(bar: BarInput, tf: TF): void {
    if (this.down) {
      this.dropped++;
      return;
    }
    this.deliver(bar, tf);
    if (this.duplicates) {
      this.duplicated++;
      this.deliver(bar, tf);
    }
  }

  /** Drops the feed for `seconds`, then recovers. */
  outage(seconds: number, done?: () => void): void {
    if (this.down) return;
    this.down = true;
    this.onOutage(true);
    this.timer = setTimeout(() => {
      this.down = false;
      this.onOutage(false);
      done?.();
    }, seconds * 1000);
  }

  stop(): void {
    clearTimeout(this.timer);
    this.down = false;
  }
}
