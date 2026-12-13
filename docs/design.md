# Design rules

Date: 2026-12-13. Status: **proposed**, written before the task was released; the plan records it as D25. Where the task text or the plan (`docs/plans/realtime-charts-plan.md`) disagrees with this file, they win, and this file is corrected.

It covers how the app looks, how it is written, and what each visual choice is allowed to cost. The engine's architecture is in the plan (D8, D9, §4.5); this file only fixes what it draws.

**Files**

| File | What it is |
|---|---|
| `docs/design/tokens.css` | Every colour, size, radius, duration. Dark and light. |
| `docs/design/chrome.css` | The shell and the components around the chart, written against the tokens. |
| `docs/design/preview.html` | A static specimen on synthetic data: the whole screen, both themes, the stale state. Open it in Chrome; `T` switches the theme, `S` the stale state. |

On Sunday the two CSS files are copied to `web/src/styles/` and become the app's styles. The specimen stays in `docs/`. They were written before 12:12, so `docs/how-we-built.md` must say so (D18).

## 1. Four rules that decide most questions

1. **Colour belongs to the data. The chrome is ink.** Buttons, tabs, the selected timeframe and the focus ring are neutral: text colour on surface, or the inverse. There is no brand or accent colour. A hue on screen therefore always means one of four things: direction, an indicator, an agent, or a problem.
2. **Saturation follows liveness.** Closed bars are drawn in the base up and down colours. The forming bar, the last-price line and its label use a brighter pair. When the feed goes stale, the pane loses its colour altogether. A viewer sees what is happening now, and sees at once when nothing is.
3. **Dashes and highlighter yellow belong to agents.** Nothing else on the chart is dashed: the crosshair and the last-price line are solid. Nothing else is yellow. An agent's mark is recognisable without reading its label, and the human's own marks are solid ink.
4. **What changes every frame is drawn on the canvas. The DOM moves at human speed.** Prices, crosshair values and the tick lamp are canvas. DOM text updates at most 10 times a second, in boxes of fixed width.

Why these, and not a conventional dark terminal with a blue accent: the product makes four claims (D1), and each rule shows one of them. Rule 1 is clarity. Rule 2 is freshness. Rule 3 is the shared chart with the human in control (D17). Rule 4 is speed.

## 2. Layout

```
┌────────────────────────────────────────────────────────────────────────────────────────┐
│ BTC/USD  46,590.85 −0.70%  [Auto 15m│1m│5m│15m│1h│4h│D│W]  Indicators   ▣C  Connect agent  ⌘K │ 40
├───────────────────────────────────────────────────────────────┬────────────────────────┤
│ legend                                              badges    │ Ask the chart │ Activity │ …  │
│                                                               │                        │
│                         chart pane                 price axis │   dock, 360 px         │
│                                                               │                        │
│ attribution                                    HUD            │                        │
│ ───────────────────────── time axis ───────────────────────── │ [ Ask about this chart ] │
├───────────────────────────────────────────────────────────────┴────────────────────────┤
│ ● Live   12 ticks/s   Tick to pixel 6 ms                 Data provided by Twelve Data  │ 24
└────────────────────────────────────────────────────────────────────────────────────────┘
```

- **The chart gets everything that is left.** The bar is 40 px, the footer 24 px, the dock 360 px and closable. No sidebars, no second toolbar. A new control goes into the bar, the command palette or the dock, in that order of reluctance.
- **A pane has four corners, each with one tenant.**

  | Corner | Tenant |
  |---|---|
  | top left | legend |
  | top right | badges: "Replay ×10", "Synthetic data", "Stale" |
  | bottom left | attribution (D20). Nothing else is ever placed here |
  | bottom right | perf HUD |

- **Regions are separated by a 1 px line, not by gaps, cards or shadows.** A grid of charts (D19) is panes with a 1 px gap. The only shadow in the app is under things that float: popovers and the palette.
- **Radius follows size:** 0 for panes and bars, 3 px for chips, 5 px for controls, 8 px for floating panels.
- **Closing the dock removes it from layout** (`hidden`). It does not slide: a slide would resize the canvas on every frame of the animation.
- **Narrow windows.** There is no mobile layout (D13), but a judge's phone and a narrow pop-out window must still show the chart. Below 900 px the dock becomes a sheet over the chart and starts closed, and the bar keeps only what fits (`.wide-only`).
- **Presentation size is browser zoom.** All sizes are CSS pixels and the engine already re-reads `devicePixelRatio` when it changes (D22), so `Cmd +` enlarges the chrome and the canvas text together. Try 125% on the demo screen before 19:45.
- **Link groups (D22) are lettered A, B, C,** in a neutral chip. The plan calls them link colours; a colour would break rule 1.

## 3. Colour

Values are in `tokens.css`; the tables below give the roles. All values are opaque hex.

### 3.1 Surfaces and text

| Token | Dark | Light | Use |
|---|---|---|---|
| `--bg` | `#101418` | `#ffffff` | the chart plane |
| `--surface` | `#171b20` | `#f5f7f9` | bars, dock |
| `--raised` | `#20252a` | `#ffffff` | popovers, palette, inputs |
| `--border` / `--border-strong` | `#2c3136` / `#4e5359` | `#dbdee2` / `#9a9fa5` | region lines / control outlines |
| `--text` | `#eef0f3` | `#14191e` | 16.2:1 and 17.7:1 on `--bg` |
| `--text-2` | `#b0b5ba` | `#4d535a` | labels, secondary text; 8.9:1 and 7.8:1 |
| `--text-3` | `#878d93` | `#6a6f76` | units, placeholders; 5.5:1 and 5.1:1 |

The neutrals are cool (hue 250) with a trace of chroma, so green and red both keep their contrast on them. The chart plane is the darkest surface in dark and the whitest in light: the eye goes there first.

### 3.2 Direction

| Token | Dark | Light | Use |
|---|---|---|---|
| `--chart-up` / `--chart-down` | `#37c695` / `#e24037` | `#03a578` / `#d01e1c` | closed bars |
| `--chart-up-live` / `--chart-down-live` | `#49eaac` / `#fe5e51` | `#067f5c` / `#b2000a` | forming bar, last-price line and label |
| `--chart-vol-up` / `--chart-vol-down` | `#205b4a` / `#642624` | `#9adbc9` / `#eca5a4` | volume |
| `--chart-stale-up` / `--chart-stale-down` | `#a0a5ab` / `#65696f` | `#898d91` / `#494e52` | every bar while the feed is stale |
| `--up-text` / `--down-text` | `#37c695` / `#fe5e51` | `#067f5c` / `#d01e1c` | a change shown as text in the chrome |

- **Green is lighter than red on purpose.** For a protanope or deuteranope the hues collapse and the lightness difference is what remains. Separation under simulated protanopia and deuteranopia is 14.0 (dark) and 11.4 (light) against a target of 8 (§3.6).
- **Direction is never colour alone in text:** a change carries its sign, `−0.70%` with a real minus (U+2212).
- **Red and green mean price direction and nothing else on the canvas.** In the chrome, `--danger` is for destructive actions and errors; success has no colour, it is stated in words.

### 3.3 Indicators

| Slot | Token | Dark | Light | Default owner |
|---|---|---|---|---|
| 1 | `--chart-series-1` | `#59aaf8` | `#156cdd` | EMA 20, RSI, MACD line |
| 2 | `--chart-series-2` | `#fa8746` | `#dc631e` | EMA 50, MACD signal |
| 3 | `--chart-series-3` | `#76e1ed` | `#139cb6` | SMA, VWAP |
| 4 | `--chart-series-4` | `#c287bc` | `#a21f8f` | EMA 200 |
| 5 | `--chart-series-5` | `#4b64ae` | `#392f78` | Bollinger (fill `--chart-band`), ATR |

- **Colour follows the indicator, not the order it was added.** EMA 50 is orange in every pane, window and PNG snapshot, so the human and the agent can both say "the orange line". A second indicator of the same kind takes the next free slot.
- **There are five slots because five is what stays distinguishable** once green, red and yellow are reserved. The product allows any number of indicators (D1); from the sixth on, slots repeat. Identity is then carried by the legend, which is always present, and by hovering a legend row, which draws that line at 2.5 px.
- **Indicator lines are solid, 1.5 px.** Never dashed (rule 3). The legend text stays in text ink; the colour is a 10×2 px mark beside it.
- MACD histogram bars use the volume colours.

### 3.4 Agent

| Token | Dark | Light | Use |
|---|---|---|---|
| `--agent-fill` / `--agent-ink` | `#f4dc43` / `#1c1700` | the same | avatar, label chip, scope chip: yellow with ink text, 12.9:1 |
| `--chart-agent-line` | `#f4dc43` | `#14191e` | the dashed line of an agent's mark |
| `--chart-agent-halo` | `#4b4823` | `#faeea1` | a 7 px band under that line |
| `--chart-agent-band` / `--agent-wash` | `#2b2c1d` | `#fdf7d6` | "the agent is reading this range"; the newest Activity row |

- Yellow was chosen by measurement, not by taste: it is the one hue that stays at least 10.9 away from every candle and indicator colour for colour-blind viewers in dark. Violet, the usual "AI" colour, collapses onto blue (0.9).
- **On light, the agent line is ink.** Yellow has no contrast on white, and a dark ochre reads as dark red to a protanope. The halo, the dash and the chip carry the identity there.
- Yellow is never used for a warning. Warnings are orange and carry an icon and words.

### 3.5 Status and provenance

| Token | Dark | Light | Use |
|---|---|---|---|
| `--warn` (+ `--warn-wash`) | `#f99549` | `#a54b00` | reconnecting, rate-limited (429), chat limit reached |
| `--danger` (+ `--danger-wash`) | `#ff645f` | `#c50516` | stale feed, errors, Revoke |
| `--inverse` / `--on-inverse` | `#eef0f3` / `#101418` | `#14191e` / `#ffffff` | "Replay ×10" and "Synthetic data" chips, the primary button |

A status colour always comes with a label, and never appears on the canvas.

### 3.6 How the values were checked

Computed in OKLCH and measured with the `dataviz` skill's validator maths: WCAG contrast against the surface, and OKLab distance ×100 under normal vision and simulated protanopia and deuteranopia (target 8, floor 6 with a second encoding).

| Check | Dark | Light |
|---|---|---|
| up against down (closed / live) | 14.0 / 15.0 | 11.4 / 8.9 |
| closest two lines, agent included | 9.5 (blue, orchid) | 7.1 (orchid, indigo) |
| closest line to a candle colour | 5.1 (orange, live red) | 7.2 (orange, live green) |
| lowest contrast of a mark on the chart plane | 3.3:1 (indigo) | 3.15:1 (up) |

The three values under 8 are a thin line against a filled candle (twice) and two lines that the legend also names. Changing any colour means re-running the check, not judging by eye.

### 3.7 Rules for new colours

- No `rgba()`, `color-mix()`, `light-dark()` or gradients in `--chart-*` tokens. A tint is pre-mixed against its surface and stored as hex (reason in §8).
- No new hue without removing one. If something needs emphasis, use weight, the inverse chip or position.
- Dark is the default; light is a full theme, not an inversion. Both are chosen values. Which one is shown at the demo is decided on the demo screen: a projector in a lit room favours light.

## 4. Type and numbers

- **One family: the system UI font** (`--font-ui`). No web font is loaded.
  - A font file is the only asset that can make the first frame wrong: the canvas would draw labels in a fallback and not repaint when the font arrives. The first-candle budget is 0.8 s (§4.7 of the plan).
  - Checked in Chrome 158 on macOS: `system-ui` resolves to the same face, with the same metrics and weights, inside a Worker's `OffscreenCanvas` as on the main thread.
  - `--font-code` (the system monospace) is only for what is code: JSON in "What the agent sees", tool names, the connect command.
- **Scale:** 11 (attribution, units, key hints), 12 (axis, legend, HUD, chips), 13 (controls, lists, chat), 15 (symbol, panel titles), 20 (the last price in the bar). Weights 400, 500, 600. Nothing below 11 px.
- **Sentence case everywhere.** No capitals for labels, no letter-spacing tricks.
- **Numbers in the DOM** carry `.num`: tabular figures, no wrapping. A number that updates by itself also carries `.num--live`, which reserves its width in `ch` and contains its layout.
- **Numbers on the canvas need care.** Canvas has no switch for tabular figures (`fontVariantNumeric` does not exist on the 2D context; checked), and the macOS system font has proportional digits: at 12 px a "1" is 5.6 px wide and an "8" is 7.7 px. A right-aligned price would shake as it ticks.
  - Static labels (axis ticks) are drawn as whole strings.
  - **Live labels (last price, crosshair values, legend values) are drawn digit by digit on a fixed grid:** measure the widest digit once per font size, then draw each digit centred in a cell of that width. Separators keep their own width.
- **Formatting.**
  - Prices use the instrument's precision and `en-US` grouping: `46,590.85`. Never abbreviate a price; volume may be `1.2M`.
  - Negative values use the minus sign `−` (U+2212), not a hyphen.
  - Times are in the viewer's time zone, 24-hour. A time shown without its zone is local; UTC is labelled.
  - Create each `Intl.NumberFormat` and `Intl.DateTimeFormat` once and reuse it. Constructing one per call is the usual hidden cost in a price list.

## 5. The chart

Layers, bottom to top, each its own canvas (D8). A layer is repainted only when its own inputs change.

| Layer | Holds | Repaints when |
|---|---|---|
| back | background, grid, watermark, agent reading band, axes and their tick labels | the scale or the range changes |
| bars | closed candles, volume, indicators, the human's marks, agents' marks | the range changes, a bar closes, a mark changes |
| live | the forming bar, the last-price line, its label and the tick lamp | a tick arrives, at most once per frame; a dirty rectangle |
| cross | the crosshair, its axis labels, the legend values | the pointer moves |

**Geometry**

- **Work in device pixels.** Every x, y, width and height is an integer number of device pixels. One CSS pixel is `round(devicePixelRatio)` device pixels.
- **Hairlines are `fillRect`, not `stroke`:** grid, axes, wicks, the crosshair, the last-price line. A filled rectangle on integer coordinates is sharp at every ratio; a stroked line needs half-pixel offsets that differ by ratio.
- **Candle:** the wick is one CSS pixel wide. The body is about 72% of the bar step, and its width has the same parity as the wick, so the wick sits exactly in the middle. A body is never shorter than one CSS pixel (a doji is a line).
- **One path and one `fill()` per colour:** all up bodies and wicks, then all down ones (D8). The same for volume.
- **Bodies are filled and opaque.** No outlines, no rounded corners, no gradients.
- **Below about 3 px per bar** the body disappears and the bar is a one-pixel high-low line in its colour. The switch is the engine's level of detail, and it must not change the colours.

**Marks**

| Thing | Drawn as |
|---|---|
| Grid | `--chart-grid`, one CSS pixel, 5–7 horizontal and 6–10 vertical lines. It should be barely there |
| Axis tick labels | 12 px, `--chart-axis-text` |
| Price axis width | the widest label plus 16 px, re-measured only when the number of digits changes. The engine publishes it as `--w-axis` on the pane, so DOM overlays stay clear of it |
| Indicator | solid, 1.5 px, round joins, its slot colour |
| Crosshair | solid, one CSS pixel, `--chart-crosshair`; labels in the inverse pair (`--chart-label-bg`, `--chart-label-text`) |
| Last-price line | solid, one CSS pixel, the live colour, full width |
| Last-price label | filled with the live colour, text in `--chart-on-live`, on the digit grid |
| Tick lamp | a 5 px dot inside the last-price label, drawn only in a frame that applied at least one tick. Ticks become visible as a flicker; at high rates it is a steady light; when the feed stops, it is off |
| The human's mark | solid, `--chart-user-line`, with an 11 px label |
| An agent's mark | a 7 px halo (`--chart-agent-halo`), a 1.5 px line dashed 6–4 (`--chart-agent-line`), and a yellow chip with the agent's name and its stated reason. All three, always |
| Agent reading band | `--chart-agent-band` over the time range the agent read, on the back layer, under everything. Shown at once, held 600 ms, faded over 300 ms |
| Watermark | "Synthetic data" or "Replay", 44 px, `--chart-watermark`, centred, on synthetic and replay symbols only |

**States of a pane (D4)**

| State | Bars | Badge, top right | Bottom left |
|---|---|---|---|
| Live | colour | none | "Data provided by Twelve Data" |
| Stale: no tick for longer than the symbol's usual gap allows | stale greys; the lamp is off; the price in the bar turns to `--text-2` | "Stale: last tick 12 s ago" (`chip--danger`) and an offer to open the `REPLAY:` twin | the attribution stays |
| Replay | colour | "Replay ×10" (`chip--provenance`), watermark | the attribution stays |
| Synthetic | colour | "Synthetic data" (`chip--provenance`), watermark | "Synthetic data, not market data". **No Twelve Data attribution** |
| Reconnecting | as they were | "Reconnecting" (`chip--warn`) after 1 s without a connection | unchanged |

Loading has no state: the coarser timeframe is drawn while finer tiles arrive (§4.4 of the plan). No spinners and no skeletons anywhere on the chart.

## 6. Attribution (D20)

- Every pane with Twelve Data's data carries `.attrib` in its bottom-left corner: "Data provided by [Twelve Data](https://twelvedata.com)". On a grid tile narrower than 320 px the short form "Source: Twelve Data".
- It is a real link in the DOM, on an opaque patch, above every other overlay. The HUD, badges, annotation chips and the dock sheet must never cover it. The engine keeps annotation labels out of a 240×24 px zone in that corner.
- The footer repeats the full wording. So does the chat under every answer (`.msg__source`) and the "What the agent sees" panel.
- Synthetic symbols replace it; they never show it.

## 7. Agents on the chart (D17, D23)

- **People are round, agents are square.** `.avatar` and `.avatar--agent`. A revoked or expired key keeps its place as an outline (`.avatar--off`), so the row does not jump.
- **Every agent action leaves three traces at the moment it runs:** an Activity row, a tool chip in the chat answer, and, where it applies, the reading band or the new mark on the chart.
- **Activity row:** time, avatar, tool name in the code font, the agent's reason in its own words, and one action on the right. Control actions get **Undo**; the agent's marks get **Keep** and **Dismiss**. The newest row is tinted until the next one arrives.
- **Keep turns an agent's mark into the human's:** the halo and the dash go, the line becomes solid ink, the chip loses the yellow. The change of ownership is visible.
- **Scopes** are shown as words, never as icons alone: Read, Annotate, Control. The connect dialog says what each allows in one line.
- **Revoke** is the only red button on the screen.
- Annotation text is untrusted: it is rendered as plain text, clipped at one line on the chart and shown in full only in Activity.

## 8. What a visual choice is allowed to cost

These are design rules, because each of them forbids a look.

**Not used at all**

| Banned | Why | Instead |
|---|---|---|
| `backdrop-filter`, `filter: blur()` | a blurred layer over a canvas that repaints every frame is re-blurred every frame | opaque surfaces |
| translucent panels over the chart | the same blending on every frame | opaque panels; pre-mixed washes |
| `shadowBlur`, gradients and alpha fills on the canvas | each defeats batching, and alpha leaves seams where shapes overlap | opaque fills in pre-mixed colours |
| animated `box-shadow`, `width`, `height`, `top`, `left` | layout or repaint on every frame | `transform` and `opacity` only |
| `transition: all` | animates properties nobody chose | name the property |
| web fonts, icon fonts | a request on the critical path; a wrong first frame | the system font; inline SVG or a text glyph |
| CSS-in-JS, utility frameworks | JavaScript and bytes for something a 16 KB stylesheet does | `tokens.css` and `chrome.css`, plain CSS in `@layer` |
| spinners, skeletons, entrance animations | they announce waiting; the claim is that there is none | draw what is known now, refine in place |
| price flashes on every tick | at 20 ticks a second it strobes, and it repaints DOM | the live colour and the tick lamp |

**Budgets**

| What | Budget |
|---|---|
| DOM writes that follow the data | at most 10 a second per element, batched into one `requestAnimationFrame`, `textContent` only |
| Per-frame work on the main thread while streaming | none: no React render, no style recalculation caused by a tick |
| React renders | on user actions and on view patches; never on ticks. Tick-driven text is written to a ref |
| CSS shipped | under 20 KB minified and 6 KB gzipped, one file, no unused components. The two files are 15.5 KB and 4.2 KB today |
| Icons | at most 12, inline SVG in one sprite, 16 px, `currentColor`, 1.5 px strokes |
| The engine's frame when idle | zero: it draws on demand, and every animation ends |

**How the stylesheet keeps the chart safe**

- `.pane` is `contain: strict`; the bar, footer, dock and HUD are contained too. A text change inside one cannot lay out another.
- The canvases take `touch-action: none`, so the browser does not wait to decide whether a gesture is a scroll.
- Long lists (Activity) use `content-visibility: auto`.
- The page never scrolls; regions scroll with `overscroll-behavior: contain`.

**How to check a change**

1. Chrome DevTools → Rendering → Paint flashing: while the chart streams and nothing is touched, only the canvas flashes.
2. Performance panel, 5 s of streaming: no "Recalculate style" or "Layout" entries on the main thread.
3. `tools/bench` against production, as in the plan (§4.7).

## 9. Theme handover

The engine lives in a Worker and cannot read CSS, so the main thread hands it the colours.

1. **Before first paint,** an inline script in `index.html` sets the theme, so the stylesheet needs no media-query copy and nothing flashes:
   ```html
   <script>
     (function () {
       var t = new URLSearchParams(location.search).get("theme");
       try { t = t || localStorage.getItem("theme"); } catch (e) {} // storage can be blocked
       document.documentElement.dataset.theme =
         t || (matchMedia("(prefers-color-scheme: light)").matches ? "light" : "dark");
     })();
   </script>
   ```
   `?theme=light` exists so the demo link can pin a theme.
2. **At start and on every theme change,** the main thread reads the `--chart-*` properties once with `getComputedStyle(document.documentElement)` and posts them to the Worker as one plain object, together with `--font-ui`. `readTheme()` in `preview.html` is the reference: about ten lines.
3. **The engine keeps the strings** and assigns them to `fillStyle` as they are. It never builds a colour string in a frame.
4. **The PNG renderer in Go** (`internal/snapshot`) cannot read CSS either. It keeps the dark `--chart-*` values as constants, copied from `tokens.css`, and a test compares the two lists.

This is why chart tokens are plain hex: the computed value of a custom property is its source text, and the canvas cannot parse `light-dark()` or `color-mix()`.

## 10. Motion

| What | How |
|---|---|
| Hover and press | background colour, 80 ms |
| Timeframe switch, theme switch, selection | none. The next frame shows the result |
| Popover | opacity and 4 px of `translateY`, 120 ms, on entry only; leaving is instant |
| Command palette | none: it must take the next keystroke in the frame it opens |
| Dock | none (§2) |
| Auto-zoom timeframe change | 150 ms cross-fade on the canvas, interruptible (§4.4 of the plan) |
| Pan and zoom inertia | on the canvas; ends within 400 ms |
| Agent reading band | appears at once, holds 600 ms, fades 300 ms |
| New Activity row | no animation; the tint marks it |

- Nothing moves unless the user or an agent did something. No pulsing, no looping animation: the tick lamp is the only thing that blinks, and it blinks because data arrived.
- With `prefers-reduced-motion`, CSS transitions are off, the cross-fade and the band fade become cuts, and inertia is off.

## 11. Components

All are in `chrome.css` and shown in `preview.html`.

| Class | Rule |
|---|---|
| `.btn` | outline by default. `.btn--primary` (ink) at most once per surface. `.btn--quiet` for bar actions. `.btn--danger` only for Revoke and deletion |
| `.seg` | the timeframe bar. The pressed segment is inverse. Auto always shows its effective timeframe: "Auto 15m" |
| `.chip` | state in words. `--provenance`, `--warn`, `--danger`, `--agent` |
| `.avatar` | round for people, square and yellow for agents |
| `.kbd` | every action that has a key shows it, in the bar and in the palette. The app is keyboard-first (D1) |
| `.legend` | names and the remove control in the DOM; the values beside them are drawn by the engine |
| `.hud` | label and value in two columns, values right-aligned and tabular, updated 4 times a second |
| `.dock`, `.tabs` | three tabs: Ask the chart, Activity, What the agent sees |
| `.pop`, `.palette`, `.item` | the only floating surfaces, and the only ones with a shadow |
| `.empty` | a title, one or two sentences, one action |

## 12. Words

- **Names are fixed.** The same thing has the same name in the bar, the palette, the chat and the API docs.

  | Thing | Name |
  |---|---|
  | chat | Ask the chart |
  | audit trail | Activity |
  | JSON and PNG of the view | What the agent sees |
  | giving access | Connect agent |
  | permissions | Read, Annotate, Control |
  | actions on an agent | Undo, Keep, Dismiss, Revoke |
  | data states | Live, Stale, Replay, Synthetic data |
  | demo controls | Stress, Agent storm |

- **A button says what it does,** and the result uses the same word: "Revoke" leads to "Revoked".
- **An error says what happened and what to do,** without apology: "The live feed stopped 12 s ago. Open the replay."
- **An empty state invites one action:** "No agent is connected" and a Connect agent button.
- Sentence case, no exclamation marks, no trailing arrows on links.

## 13. Accessibility floor

- Text contrast at least 4.5:1 on the surface it sits on; marks on the chart at least 3:1 (§3.6). The grid is exempt: it is meant to recede.
- One focus style: a 2 px ring in the text colour with a 2 px offset. Never removed.
- Everything is reachable from the keyboard; the palette lists every action with its key.
- Each chart canvas has `role="img"` and an `aria-label` holding the insight summary sentence, the same one an agent receives (layer 3, §4.6 of the plan). It is updated when a bar closes, not on ticks.
- Colour is never the only carrier: a change has its sign, an agent's mark has its dash and its name, a status has its words.
- Controls are at least 28 px high; 24 px is the minimum for anything clickable.

## 14. Review checklist for a UI change

1. Is there a new hue? Which of the four meanings does it carry?
2. Is anything dashed or yellow that is not an agent's?
3. Does anything animate without an action?
4. Does anything translucent or blurred sit over the chart?
5. Does a tick cause a React render or a layout? (Paint flashing, §8.)
6. Is every number tabular, and every live number in a fixed box?
7. Is the attribution visible on every pane with Twelve Data's data, and absent on synthetic ones?
8. Does it hold in light, in dark, and in the stale state?
9. Does every new action have a name from §12 and a key?
10. Is it still readable at 125% zoom on the demo screen?

## 15. Verified, and not

**Verified** (headless Chrome 158, macOS, 2026-12-13): the specimen in dark, light and stale; the contrast and colour-blind numbers of §3.6; `system-ui` in a Worker canvas; the missing tabular switch on canvas and the proportional digits of the macOS system font; `getComputedStyle` returning the hex values of the chart tokens.

**Not verified:**
- Windows and Android system fonts (their digits are tabular by default, so the digit grid costs nothing there, but nobody looked).
- The look on the venue's projector and at 120 Hz.
- The digit grid and the tick lamp exist only as rules; the specimen draws whole strings and a static lamp.
- The numbers in §8 "Budgets" are targets, not measurements.
