import { Dirty, type ChartModel } from "../core/model";
import type { Layers, Painter, Surface } from "../render/painter";
import { Renderer } from "../render/renderer";
import type { Theme } from "../render/theme";
import { Disposables } from "./disposables";
import { attachGestures } from "./gestures";

// The only layer that touches the browser: it creates the canvases inside
// the container, keeps their size and pixel ratio right, turns input into
// model commands and runs frames. Everything it starts goes through one
// Disposables, so destroy() leaves no listener, observer, timer or frame.

const LAYERS = ["back", "bars", "live", "cross"] as const;

export interface HostOptions {
  /** Follow the container's size with a ResizeObserver. */
  autoSize: boolean;
  /** Accessible name of the chart. */
  label: string;
  /** "none" leaves the plain wheel to the page. */
  wheel: "zoom" | "none";
}

export class DomHost {
  readonly renderer: Renderer;
  private readonly d = new Disposables();
  private readonly root: HTMLDivElement;
  private cssW = 0;
  private cssH = 0;
  private cancelFrame: (() => void) | null = null;
  private cancelStale: (() => void) | null = null;
  private requestedAt = 0;
  private fixedSize = false;
  private destroyed = false;

  constructor(
    private readonly container: HTMLElement,
    private readonly model: ChartModel,
    theme: Theme,
    options: HostOptions,
  ) {
    const doc = container.ownerDocument;
    const root = doc.createElement("div");
    root.style.cssText =
      "position:relative;width:100%;height:100%;overflow:hidden;" +
      "touch-action:none;user-select:none;-webkit-user-select:none;" +
      "-webkit-touch-callout:none;-webkit-tap-highlight-color:transparent;" +
      "cursor:crosshair;";
    const surfaces = {} as Record<(typeof LAYERS)[number], Surface>;
    for (const name of LAYERS) {
      const canvas = doc.createElement("canvas");
      canvas.style.cssText =
        "position:absolute;left:0;top:0;width:100%;height:100%;display:block;";
      canvas.setAttribute("aria-hidden", "true");
      // The bottom layer is opaque, which lets the browser skip blending it.
      const ctx = canvas.getContext("2d", { alpha: name !== "back" });
      if (!ctx) throw new Error("2D canvas is not available");
      surfaces[name] = {
        painter: ctx as Painter,
        setSize(width, height) {
          canvas.width = width; // assigning a dimension clears the canvas
          canvas.height = height;
        },
      };
      root.appendChild(canvas);
    }
    // The chart is one focusable element: keys work while it has focus and
    // never on the page around it.
    root.tabIndex = 0;
    root.setAttribute("role", "application");
    root.setAttribute("aria-roledescription", "chart");
    root.setAttribute("aria-label", DomHost.describe(options.label));
    container.appendChild(root);
    this.root = root;
    this.d.add(() => root.remove());

    const layers: Layers = surfaces;
    this.renderer = new Renderer(layers, model, theme, () => performance.now());

    // Size: the backing stores must match the element in device pixels.
    this.measure();
    if (options.autoSize && typeof ResizeObserver !== "undefined") {
      const observer = new ResizeObserver((entries) => {
        const e = entries[entries.length - 1];
        if (!e || this.fixedSize) return;
        this.apply(e.contentRect.width, e.contentRect.height);
      });
      observer.observe(root);
      this.d.add(() => observer.disconnect());
    }
    this.watchPixelRatio();

    const view = doc.defaultView;
    if (view?.matchMedia) {
      const reduced = view.matchMedia("(prefers-reduced-motion: reduce)");
      model.reducedMotion = reduced.matches;
      this.d.listen(reduced, "change", () => {
        model.reducedMotion = reduced.matches;
      });
    }

    attachGestures(root, model, this.d, () => performance.now(), {
      wheel: options.wheel,
    });
  }

  /** Asks for one frame before the next paint; many calls make one frame. */
  requestFrame(): void {
    if (this.cancelFrame || this.destroyed) return;
    this.requestedAt = performance.now();
    this.cancelFrame = this.d.frame(() => {
      this.cancelFrame = null;
      this.draw();
    });
  }

  /**
   * Sets the size in CSS pixels. Without arguments it measures the
   * container again (for hosts that turned autoSize off).
   */
  resize(width?: number, height?: number): void {
    if (this.destroyed) return;
    if (width !== undefined && height !== undefined) {
      this.fixedSize = true;
      this.root.style.width = `${width}px`;
      this.root.style.height = `${height}px`;
      this.apply(width, height);
    } else {
      this.fixedSize = false;
      this.root.style.width = "100%";
      this.root.style.height = "100%";
      this.measure();
    }
  }

  static describe(label: string): string {
    return `${label}. Arrow keys pan and zoom, End goes to the live bar, Home resets the view.`;
  }

  setLabel(label: string): void {
    this.root.setAttribute("aria-label", DomHost.describe(label));
  }

  destroy(): void {
    if (this.destroyed) return;
    this.destroyed = true;
    this.cancelFrame = null;
    this.cancelStale = null;
    this.d.dispose();
  }

  /** Listeners, observers, timers and frames still registered (0 after destroy). */
  get pending(): number {
    return this.d.size;
  }

  private measure(): void {
    const r = this.root.getBoundingClientRect();
    this.apply(r.width, r.height);
  }

  private apply(cssW: number, cssH: number): void {
    this.cssW = cssW;
    this.cssH = cssH;
    const dpr = this.container.ownerDocument.defaultView?.devicePixelRatio || 1;
    const changed = this.renderer.resize(
      Math.round(cssW * dpr),
      Math.round(cssH * dpr),
      dpr,
    );
    // Resizing clears the canvases. Draw now, inside the same frame, so a
    // resize never shows an empty chart.
    if (changed) this.draw();
  }

  private draw(): void {
    if (this.destroyed) return;
    this.renderer.frame(this.requestedAt);
    // Stale is a function of time: look again later without a tick.
    this.cancelStale?.();
    this.cancelStale = null;
    const at = this.model.staleCheckAt();
    if (at > 0) {
      this.cancelStale = this.d.timeout(
        () => {
          this.cancelStale = null;
          this.model.invalidate(Dirty.Live);
        },
        Math.max(0, at - performance.now()),
      );
    }
  }

  /**
   * A move between screens of different density changes only the ratio:
   * listen for it, then for the next change.
   */
  private watchPixelRatio(): void {
    const view = this.container.ownerDocument.defaultView;
    if (!view?.matchMedia) return;
    let stop = () => {};
    const watch = () => {
      stop();
      const query = view.matchMedia(`(resolution: ${view.devicePixelRatio}dppx)`);
      stop = this.d.listen(query, "change", () => {
        if (this.cssW > 0) this.apply(this.cssW, this.cssH);
        watch();
      });
    };
    watch();
  }
}
