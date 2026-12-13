// The drawing surface the renderer needs: a small subset of Canvas2D.
//
// CanvasRenderingContext2D and OffscreenCanvasRenderingContext2D satisfy it
// as they are, and the renderer is typed against it, so the compiler proves
// that nothing else of the browser is used. A port to another platform
// (Flutter's dart:ui Canvas, Skia, a PDF writer) implements these members.

export interface Painter {
  fillStyle: string | CanvasGradient | CanvasPattern;
  strokeStyle: string | CanvasGradient | CanvasPattern;
  lineWidth: number;
  lineJoin: CanvasLineJoin;
  lineCap: CanvasLineCap;
  font: string;
  textAlign: CanvasTextAlign;
  textBaseline: CanvasTextBaseline;
  globalAlpha: number;

  save(): void;
  restore(): void;
  clearRect(x: number, y: number, w: number, h: number): void;
  fillRect(x: number, y: number, w: number, h: number): void;
  beginPath(): void;
  closePath(): void;
  rect(x: number, y: number, w: number, h: number): void;
  moveTo(x: number, y: number): void;
  lineTo(x: number, y: number): void;
  fill(): void;
  stroke(): void;
  clip(): void;
  setLineDash(segments: number[]): void;
  fillText(text: string, x: number, y: number): void;
  measureText(text: string): { width: number };
}

/** One drawing layer: a painter and a way to set its size in device pixels. */
export interface Surface {
  readonly painter: Painter;
  /** Sets the backing size; this clears the layer. */
  setSize(width: number, height: number): void;
}

/** The four stacked layers of a chart, bottom to top. */
export interface Layers {
  /** Opaque: background, grid, axes, watermark. */
  back: Surface;
  /** Closed bars, volume, indicators. */
  bars: Surface;
  /** The forming bar and the last price: redrawn on every tick. */
  live: Surface;
  /** Crosshair and legend: redrawn on every pointer move. */
  cross: Surface;
}
