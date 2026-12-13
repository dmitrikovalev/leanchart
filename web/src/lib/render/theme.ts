// The colours the renderer draws with: one plain object of opaque colours.
// The renderer cannot read CSS (it may run in a Worker or outside a browser),
// so a host that styles with CSS reads its own tokens and passes them in.

export const THEME_KEYS = [
  "bg",
  "grid",
  "axis",
  "axis-text",
  "crosshair",
  "label-bg",
  "label-text",
  "watermark",
  "up",
  "down",
  "up-live",
  "down-live",
  "on-live",
  "vol-up",
  "vol-down",
  "stale-up",
  "stale-down",
  "vol-stale",
  "series-1",
  "series-2",
  "series-3",
  "series-4",
  "series-5",
  "band",
  "gap",
  "revised",
] as const;

export type ThemeKey = (typeof THEME_KEYS)[number];

/** Colours by name, plus the font family for canvas text. */
export type Theme = Record<ThemeKey, string> & { font: string };

const FONT =
  'system-ui, -apple-system, "Segoe UI Variable Text", "Segoe UI", Roboto, sans-serif';

export const darkTheme: Theme = {
  font: FONT,
  bg: "#101418",
  grid: "#1d2125",
  axis: "#34383d",
  "axis-text": "#b0b5ba",
  crosshair: "#878d93",
  "label-bg": "#eef0f3",
  "label-text": "#101418",
  watermark: "#2c3136",
  up: "#37c695",
  down: "#e24037",
  "up-live": "#49eaac",
  "down-live": "#fe5e51",
  "on-live": "#0b1210",
  "vol-up": "#205b4a",
  "vol-down": "#642624",
  "stale-up": "#a0a5ab",
  "stale-down": "#65696f",
  "vol-stale": "#363b3f",
  "series-1": "#59aaf8",
  "series-2": "#fa8746",
  "series-3": "#76e1ed",
  "series-4": "#c287bc",
  "series-5": "#4b64ae",
  band: "#171e2a",
  // Honest-data marks: a missing interval, and a bar changed after the fact.
  gap: "#878d93",
  revised: "#f4dc43",
};

export const lightTheme: Theme = {
  font: FONT,
  bg: "#ffffff",
  grid: "#ebedef",
  axis: "#c8cbce",
  "axis-text": "#4d535a",
  crosshair: "#6a6f76",
  "label-bg": "#14191e",
  "label-text": "#ffffff",
  watermark: "#dbdee2",
  up: "#03a578",
  down: "#d01e1c",
  "up-live": "#067f5c",
  "down-live": "#b2000a",
  "on-live": "#ffffff",
  "vol-up": "#9adbc9",
  "vol-down": "#eca5a4",
  "stale-up": "#898d91",
  "stale-down": "#494e52",
  "vol-stale": "#d2d4d5",
  "series-1": "#156cdd",
  "series-2": "#dc631e",
  "series-3": "#139cb6",
  "series-4": "#a21f8f",
  "series-5": "#392f78",
  band: "#e7e6ef",
  gap: "#6a6f76",
  revised: "#946c00",
};

/** Resolves a theme name, or fills the missing keys of a partial theme from dark. */
export function resolveTheme(
  theme: "dark" | "light" | Partial<Theme> | undefined,
): Theme {
  if (theme === "light") return lightTheme;
  if (!theme || theme === "dark") return darkTheme;
  return { ...darkTheme, ...theme };
}
