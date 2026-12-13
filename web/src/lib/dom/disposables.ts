// Everything the DOM host starts is registered here, so destroy() can prove
// it stopped all of it: listeners, observers, timers and frame requests.
// Nothing else in lib/dom calls addEventListener, setTimeout or
// requestAnimationFrame directly.

export class Disposables {
  private items = new Set<() => void>();
  private done = false;

  /** Registers any cleanup; returns a function that runs it early. */
  add(dispose: () => void): () => void {
    if (this.done) {
      dispose();
      return () => {};
    }
    const once = () => {
      if (this.items.delete(once)) dispose();
    };
    this.items.add(once);
    return once;
  }

  listen<K extends keyof HTMLElementEventMap>(
    target: EventTarget,
    type: K,
    handler: (e: HTMLElementEventMap[K]) => void,
    options?: AddEventListenerOptions,
  ): () => void;
  listen(
    target: EventTarget,
    type: string,
    handler: (e: Event) => void,
    options?: AddEventListenerOptions,
  ): () => void;
  listen(
    target: EventTarget,
    type: string,
    handler: (e: never) => void,
    options?: AddEventListenerOptions,
  ): () => void {
    if (this.done) return () => {};
    const h = handler as EventListener;
    target.addEventListener(type, h, options);
    return this.add(() => target.removeEventListener(type, h, options));
  }

  /** setTimeout that is cancelled on dispose; returns its cancel. */
  timeout(run: () => void, ms: number): () => void {
    if (this.done) return () => {};
    let cancel = () => {};
    const id = setTimeout(() => {
      cancel();
      run();
    }, ms);
    cancel = this.add(() => clearTimeout(id));
    return cancel;
  }

  /** requestAnimationFrame that is cancelled on dispose; returns its cancel. */
  frame(run: (time: number) => void): () => void {
    if (this.done) return () => {};
    let cancel = () => {};
    const id = requestAnimationFrame((time) => {
      cancel();
      run(time);
    });
    cancel = this.add(() => cancelAnimationFrame(id));
    return cancel;
  }

  /** Number of things still registered (0 after dispose). */
  get size(): number {
    return this.items.size;
  }

  dispose(): void {
    this.done = true;
    for (const d of [...this.items]) d();
    this.items.clear();
  }
}
