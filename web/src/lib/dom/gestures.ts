import type { ChartModel } from "../core/model";
import type { Disposables } from "./disposables";

// Input: Pointer Events for mouse, touch and pen in one code path, plus the
// wheel. Gestures become commands on the model; nothing here knows about
// bars or scales.
//
//   mouse   move = crosshair, drag = pan with inertia, wheel = zoom at the
//           cursor, horizontal wheel = pan, ctrl+wheel = trackpad pinch,
//           double click = reset (with the wheel option "none" the plain
//           wheel scrolls the page instead)
//   touch   one finger = pan with inertia; two fingers = pinch around their
//           midpoint (moving the midpoint pans); tap = put the crosshair
//           there; long press = inspect: the finger moves the crosshair and
//           does not pan; double tap = reset
//   keys    only while the chart has focus: ←/→ pan, ↑/↓ or +/− zoom,
//           End = the live bar, Home = reset

const LONG_PRESS_MS = 350;
const TAP_MS = 300;
const SLOP = 8; // CSS px a finger may move and still count as a tap or a press

type Mode = "none" | "pan" | "pinch" | "inspect";

export function attachGestures(
  el: HTMLElement,
  model: ChartModel,
  d: Disposables,
  clock: () => number,
  options: { wheel: "zoom" | "none" } = { wheel: "zoom" },
): void {
  const pointers = new Map<number, { x: number; y: number }>();
  let mode: Mode = "none";
  let drag = { x: 0, t: 0, v: 0 };
  let start = { x: 0, y: 0, t: 0 };
  let moved = false;
  let pinch = { dist: 1, x: 0 };
  let lastTap = { x: 0, y: 0, t: -1e9 };
  let cancelPress = () => {};
  let lastType = "mouse";

  const local = (e: { clientX: number; clientY: number }) => {
    const r = el.getBoundingClientRect();
    return { x: e.clientX - r.left, y: e.clientY - r.top };
  };
  const pinchState = () => {
    const [a, b] = [...pointers.values()];
    return {
      dist: Math.max(1, Math.hypot(a!.x - b!.x, a!.y - b!.y)),
      x: (a!.x + b!.x) / 2,
    };
  };

  d.listen(el, "pointerdown", (e) => {
    if (e.pointerType === "mouse" && e.button !== 0) return;
    lastType = e.pointerType;
    model.stopFling();
    try {
      el.setPointerCapture(e.pointerId);
    } catch {
      // The pointer may already be gone; the gesture still works without capture.
    }
    const p = local(e);
    pointers.set(e.pointerId, p);
    cancelPress();
    if (pointers.size === 1) {
      mode = "pan";
      moved = false;
      drag = { x: p.x, t: e.timeStamp, v: 0 };
      start = { x: p.x, y: p.y, t: e.timeStamp };
      if (e.pointerType !== "mouse") {
        cancelPress = d.timeout(() => {
          if (mode === "pan" && !moved && pointers.size === 1) {
            mode = "inspect";
            model.setPointer(p.x, p.y);
          }
        }, LONG_PRESS_MS);
      }
    } else if (pointers.size === 2) {
      mode = "pinch";
      pinch = pinchState();
      model.setPointer(null);
    }
  });

  d.listen(el, "pointermove", (e) => {
    const p = local(e);
    if (!pointers.has(e.pointerId)) {
      // A hovering mouse: the crosshair follows it.
      if (e.pointerType === "mouse") model.setPointer(p.x, p.y);
      return;
    }
    pointers.set(e.pointerId, p);
    if (mode === "inspect") {
      model.setPointer(p.x, p.y);
      return;
    }
    if (mode === "pinch" && pointers.size >= 2) {
      const next = pinchState();
      model.zoomAt(next.dist / pinch.dist, next.x);
      model.panBy(next.x - pinch.x);
      pinch = next;
      return;
    }
    if (mode !== "pan") return;
    if (Math.hypot(p.x - start.x, p.y - start.y) > SLOP) {
      moved = true;
      cancelPress();
    }
    if (e.pointerType === "mouse") model.setPointer(p.x, p.y);
    else if (!moved) return; // a finger within the slop is still a tap or a press
    const dx = p.x - drag.x;
    const dt = Math.max(1, e.timeStamp - drag.t);
    drag.v = 0.7 * (dx / dt) + 0.3 * drag.v;
    drag.x = p.x;
    drag.t = e.timeStamp;
    if (e.pointerType !== "mouse") model.setPointer(null);
    model.panBy(dx);
  });

  const release = (e: PointerEvent) => {
    if (!pointers.has(e.pointerId)) return;
    const p = local(e);
    pointers.delete(e.pointerId);
    cancelPress();
    if (mode === "pinch") {
      // One finger stays down: it continues as a pan, without a fling.
      const [rest] = [...pointers.values()];
      if (rest) {
        mode = "pan";
        moved = true;
        drag = { x: rest.x, t: e.timeStamp, v: 0 };
      } else mode = "none";
      return;
    }
    if (mode === "pan" && e.type === "pointerup") {
      const quick = e.timeStamp - start.t < TAP_MS;
      if (e.pointerType !== "mouse" && !moved && quick) {
        const again =
          e.timeStamp - lastTap.t < TAP_MS &&
          Math.hypot(p.x - lastTap.x, p.y - lastTap.y) < 3 * SLOP;
        if (again) {
          model.resetView();
          model.setPointer(null);
          lastTap.t = -1e9;
        } else {
          model.setPointer(p.x, p.y);
          lastTap = { x: p.x, y: p.y, t: e.timeStamp };
        }
      } else if (moved && e.timeStamp - drag.t < 60) {
        // A pause before the release means no fling.
        model.fling(drag.v, clock());
      }
    }
    mode = "none";
  };
  d.listen(el, "pointerup", release);
  d.listen(el, "pointercancel", release);

  d.listen(el, "pointerleave", (e) => {
    if (e.pointerType === "mouse" && pointers.size === 0) model.setPointer(null);
  });

  d.listen(
    el,
    "wheel",
    (e) => {
      // With wheel "none" the page keeps the plain wheel; a pinch (which
      // browsers report as ctrl+wheel) still zooms the chart, not the page.
      if (options.wheel === "none" && !e.ctrlKey) return;
      e.preventDefault();
      model.stopFling();
      const unit =
        e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? el.clientHeight : 1;
      const dx = e.deltaX * unit;
      const dy = e.deltaY * unit;
      const x = local(e).x;
      if (e.ctrlKey) model.zoomAt(Math.exp(-dy * 0.01), x); // trackpad pinch
      else if (Math.abs(dx) > Math.abs(dy)) model.panBy(-dx);
      else model.zoomAt(Math.exp(-dy * 0.0025), x);
    },
    { passive: false },
  );

  d.listen(el, "dblclick", () => {
    if (lastType === "mouse") model.resetView();
  });

  d.listen(el, "keydown", (e) => {
    if (e.metaKey || e.ctrlKey || e.altKey) return;
    const mid = el.clientWidth / 2;
    const step = Math.max(40, el.clientWidth / 8);
    switch (e.key) {
      case "ArrowLeft":
        model.panBy(step);
        break;
      case "ArrowRight":
        model.panBy(-step);
        break;
      case "ArrowUp":
      case "+":
      case "=":
        model.zoomAt(1.25, mid);
        break;
      case "ArrowDown":
      case "-":
        model.zoomAt(0.8, mid);
        break;
      case "End":
        model.goLive();
        break;
      case "Home":
        model.resetView();
        break;
      default:
        return;
    }
    e.preventDefault();
  });

  // A long press must not open the browser's context menu or text callout.
  d.listen(el, "contextmenu", (e) => {
    if (lastType !== "mouse") e.preventDefault();
  });
}
