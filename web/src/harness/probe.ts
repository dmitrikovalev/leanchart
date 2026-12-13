// Installed first (imported before the library), so the probe sees every
// listener, timer, frame and observer the library takes.
import { installLeakProbe } from "./leaks";

export const probe = installLeakProbe(window as never);
