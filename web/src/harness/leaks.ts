// The leak probe of the harness (chart-library-plan §4.7). Installed before
// the library loads, it wraps the browser APIs that hold resources and keeps
// live counts; after create/destroy cycles every count must be back at its
// baseline.
//
// It works on any object shaped like `window`, so tests can pass fakes.

export interface LeakCounts {
  /** Live (target, type, listener, capture) registrations, media queries excluded. */
  listeners: number;
  /** setTimeout callbacks neither run nor cleared. */
  timeouts: number;
  /** setInterval timers not cleared. */
  intervals: number;
  /** requestAnimationFrame callbacks neither run nor cancelled. */
  frames: number;
  /** Elements observed by a ResizeObserver and not unobserved or disconnected. */
  resizeTargets: number;
  /** Listeners on MediaQueryList objects (matchMedia), both APIs. */
  mediaListeners: number;
}

export interface LeakProbe {
  counts(): LeakCounts;
  /** Puts the original functions back. Counts stop changing. */
  uninstall(): void;
}

type Fn = (...args: never[]) => unknown;

/** The parts of `window` the probe wraps; each may be missing. */
export interface LeakGlobal {
  EventTarget?: { prototype: EventTarget };
  setTimeout?: (
    cb: (...a: unknown[]) => void,
    ms?: number,
    ...rest: unknown[]
  ) => unknown;
  clearTimeout?: (id: unknown) => void;
  setInterval?: (
    cb: (...a: unknown[]) => void,
    ms?: number,
    ...rest: unknown[]
  ) => unknown;
  clearInterval?: (id: unknown) => void;
  requestAnimationFrame?: (cb: (t: number) => void) => number;
  cancelAnimationFrame?: (id: number) => void;
  ResizeObserver?: new (cb: ResizeObserverCallback) => ResizeObserver;
  matchMedia?: (q: string) => MediaQueryList;
}

const isMediaQueryList = (t: unknown): boolean =>
  !!t &&
  typeof t === "object" &&
  typeof (t as { media?: unknown }).media === "string" &&
  "matches" in (t as object);

export function installLeakProbe(
  g: LeakGlobal = globalThis as unknown as LeakGlobal,
): LeakProbe {
  const restore: (() => void)[] = [];
  const listeners = new Map<EventTarget, Map<string, Set<unknown>>>();
  const timeouts = new Set<unknown>();
  const intervals = new Set<unknown>();
  const frames = new Set<number>();
  const observed = new Map<ResizeObserver, Set<Element>>();
  const legacyMedia = new Map<MediaQueryList, Set<unknown>>();

  const listenerKey = (
    type: string,
    options?: boolean | AddEventListenerOptions | EventListenerOptions,
  ) => `${type}|${typeof options === "boolean" ? options : !!options?.capture}`;

  function patch<T extends object, K extends keyof T>(
    obj: T,
    key: K,
    make: (orig: T[K]) => T[K],
  ) {
    const orig = obj[key];
    if (typeof orig !== "function") return;
    obj[key] = make(orig);
    restore.push(() => {
      obj[key] = orig;
    });
  }

  // Event listeners: EventTarget ignores a second add of the same triple, so
  // the probe counts distinct triples.
  if (g.EventTarget) {
    const proto = g.EventTarget.prototype as EventTarget &
      Record<string, unknown>;
    patch(
      proto,
      "addEventListener",
      (orig) =>
        function (
          this: EventTarget,
          type: string,
          cb: unknown,
          options?: boolean | AddEventListenerOptions,
        ) {
          if (cb) {
            let byKey = listeners.get(this);
            if (!byKey) listeners.set(this, (byKey = new Map()));
            const k = listenerKey(type, options);
            let set = byKey.get(k);
            if (!set) byKey.set(k, (set = new Set()));
            set.add(cb);
            // A { once } listener is gone after it runs: a companion once
            // listener, added first so it runs first, stops counting it.
            if (typeof options === "object" && options?.once) {
              const registered = set;
              const forget = () => {
                registered.delete(cb);
              };
              (orig as Fn).call(
                this as never,
                type as never,
                forget as never,
                { once: true, capture: !!options.capture } as never,
              );
            }
          }
          return (orig as Fn).call(
            this as never,
            type as never,
            cb as never,
            options as never,
          );
        } as never,
    );
    patch(
      proto,
      "removeEventListener",
      (orig) =>
        function (
          this: EventTarget,
          type: string,
          cb: unknown,
          options?: boolean | EventListenerOptions,
        ) {
          listeners.get(this)?.get(listenerKey(type, options))?.delete(cb);
          return (orig as Fn).call(
            this as never,
            type as never,
            cb as never,
            options as never,
          );
        } as never,
    );
  }

  if (g.setTimeout && g.clearTimeout) {
    const realClear = g.clearTimeout;
    patch(
      g,
      "setTimeout",
      (orig) =>
        ((cb: (...a: unknown[]) => void, ms?: number, ...rest: unknown[]) => {
          let id: unknown;
          const run = (...a: unknown[]) => {
            timeouts.delete(id);
            cb(...a);
          };
          id = (orig as Fn).call(
            g as never,
            run as never,
            ms as never,
            ...(rest as never[]),
          );
          timeouts.add(id);
          return id;
        }) as never,
    );
    patch(
      g,
      "clearTimeout",
      () =>
        ((id: unknown) => {
          timeouts.delete(id);
          realClear.call(g, id);
        }) as never,
    );
  }

  if (g.setInterval && g.clearInterval) {
    const realClear = g.clearInterval;
    patch(
      g,
      "setInterval",
      (orig) =>
        ((cb: (...a: unknown[]) => void, ms?: number, ...rest: unknown[]) => {
          const id = (orig as Fn).call(
            g as never,
            cb as never,
            ms as never,
            ...(rest as never[]),
          );
          intervals.add(id);
          return id;
        }) as never,
    );
    patch(
      g,
      "clearInterval",
      () =>
        ((id: unknown) => {
          intervals.delete(id);
          realClear.call(g, id);
        }) as never,
    );
  }

  if (g.requestAnimationFrame && g.cancelAnimationFrame) {
    const realCancel = g.cancelAnimationFrame;
    patch(
      g,
      "requestAnimationFrame",
      (orig) =>
        ((cb: (t: number) => void) => {
          let id = 0;
          id = (orig as Fn).call(
            g as never,
            ((t: number) => {
              frames.delete(id);
              cb(t);
            }) as never,
          ) as number;
          frames.add(id);
          return id;
        }) as never,
    );
    patch(
      g,
      "cancelAnimationFrame",
      () =>
        ((id: number) => {
          frames.delete(id);
          realCancel.call(g, id);
        }) as never,
    );
  }

  if (g.ResizeObserver) {
    const Real = g.ResizeObserver;
    class Probed extends (Real as unknown as {
      new (cb: ResizeObserverCallback): ResizeObserver;
    }) {
      constructor(cb: ResizeObserverCallback) {
        super(cb);
        observed.set(this, new Set());
      }
      override observe(target: Element, options?: ResizeObserverOptions): void {
        observed.get(this)?.add(target);
        super.observe(target, options);
      }
      override unobserve(target: Element): void {
        observed.get(this)?.delete(target);
        super.unobserve(target);
      }
      override disconnect(): void {
        observed.get(this)?.clear();
        super.disconnect();
      }
    }
    g.ResizeObserver = Probed as never;
    restore.push(() => {
      g.ResizeObserver = Real;
    });
  }

  // matchMedia: MediaQueryList is an EventTarget in browsers (counted above
  // and moved to mediaListeners by counts()); the old addListener API is
  // wrapped here.
  if (g.matchMedia) {
    patch(
      g,
      "matchMedia",
      (orig) =>
        ((q: string) => {
          const mql = (orig as Fn).call(
            g as never,
            q as never,
          ) as MediaQueryList & Record<string, unknown>;
          const add = mql.addListener;
          const remove = mql.removeListener;
          if (typeof add === "function" && typeof remove === "function") {
            mql.addListener = (cb: unknown) => {
              let set = legacyMedia.get(mql);
              if (!set) legacyMedia.set(mql, (set = new Set()));
              set.add(cb);
              return (add as Fn).call(mql as never, cb as never);
            };
            mql.removeListener = (cb: unknown) => {
              legacyMedia.get(mql)?.delete(cb);
              return (remove as Fn).call(mql as never, cb as never);
            };
          }
          return mql;
        }) as never,
    );
  }

  return {
    counts(): LeakCounts {
      let listenerCount = 0;
      let media = 0;
      for (const [target, byKey] of listeners) {
        let n = 0;
        for (const set of byKey.values()) n += set.size;
        if (isMediaQueryList(target)) media += n;
        else listenerCount += n;
      }
      for (const set of legacyMedia.values()) media += set.size;
      let resizeTargets = 0;
      for (const set of observed.values()) resizeTargets += set.size;
      return {
        listeners: listenerCount,
        timeouts: timeouts.size,
        intervals: intervals.size,
        frames: frames.size,
        resizeTargets,
        mediaListeners: media,
      };
    },
    uninstall() {
      while (restore.length) restore.pop()!();
    },
  };
}

/** Counts that differ from a baseline: empty when nothing leaked. */
export function leaked(
  now: LeakCounts,
  baseline: LeakCounts,
): Partial<LeakCounts> {
  const out: Partial<LeakCounts> = {};
  for (const k of Object.keys(now) as (keyof LeakCounts)[]) {
    if (now[k] !== baseline[k]) out[k] = now[k] - baseline[k];
  }
  return out;
}
