---
name: OpenDeezer
description: The front panel of one hi-fi component; choosing your device is turning its source selector.
colors:
  lamp: "#a238ff"
  lamp-off: "oklch(0.42 0.012 300)"
  focus: "#6e14cc"
  focus-on-black: "#c08bff"
  alu-hi: "oklch(0.885 0.003 255)"
  alu: "oklch(0.815 0.004 255)"
  alu-lo: "oklch(0.735 0.005 255)"
  alu-edge: "oklch(0.6 0.006 255)"
  ink: "oklch(0.2 0.006 255)"
  ink-2: "oklch(0.355 0.007 255)"
  panel: "oklch(0.205 0.005 255)"
  panel-2: "oklch(0.255 0.006 255)"
  panel-ink: "oklch(0.9 0.006 255)"
  panel-ink-2: "oklch(0.72 0.008 255)"
  glass: "oklch(0.145 0.012 290)"
  readout: "oklch(0.91 0.035 300)"
  readout-2: "oklch(0.7 0.035 300)"
typography:
  display:
    fontFamily: "Archivo Variable, Archivo, system-ui, sans-serif"
    fontSize: "clamp(2.1rem, 1.4rem + 2.6vw, 3.6rem)"
    fontWeight: 700
    lineHeight: 1.06
    letterSpacing: "-0.02em"
    fontVariation: "'wdth' 108"
  readout:
    fontFamily: "Doto Variable, Doto, Martian Mono Variable, monospace"
    fontSize: "clamp(2.2rem, 1.6rem + 2vw, 3.1rem)"
    fontWeight: 760
    lineHeight: 1
    letterSpacing: "0.04em"
  legend:
    fontFamily: "Archivo Variable, Archivo, system-ui, sans-serif"
    fontSize: "1.5rem"
    fontWeight: 640
    lineHeight: 1.15
    letterSpacing: "0.11em"
    fontVariation: "'wdth' 125"
  title:
    fontFamily: "Archivo Variable, Archivo, system-ui, sans-serif"
    fontSize: "1.1875rem"
    fontWeight: 680
    fontVariation: "'wdth' 112"
  body:
    fontFamily: "Archivo Variable, Archivo, system-ui, sans-serif"
    fontSize: "1rem"
    fontWeight: 400
    lineHeight: 1.6
    fontFeature: "'tnum'"
    fontVariation: "'wdth' 100"
  label:
    fontFamily: "Archivo Variable, Archivo, system-ui, sans-serif"
    fontSize: "0.72rem"
    fontWeight: 620
    letterSpacing: "0.1em"
    fontVariation: "'wdth' 120"
  model-line:
    fontFamily: "Archivo Variable, Archivo, system-ui, sans-serif"
    fontSize: "0.8125rem"
    letterSpacing: "0.06em"
    fontVariation: "'wdth' 112"
  mono:
    fontFamily: "Martian Mono Variable, Martian Mono, ui-monospace, monospace"
    fontSize: "0.86em"
    lineHeight: 1.7
rounded:
  run: "3px"
  key: "4px"
  display: "5px"
  inset: "6px"
  lamp: "50%"
spacing:
  gap: "clamp(1rem, 0.6rem + 1.4vw, 1.75rem)"
  section: "clamp(3.5rem, 2.4rem + 4vw, 6rem)"
  wide: "1240px"
  read: "68ch"
components:
  key:
    backgroundColor: "{colors.alu-hi}"
    textColor: "{colors.ink}"
    rounded: "{rounded.key}"
    padding: "0.55rem 1rem"
    height: "44px"
  key-hover:
    backgroundColor: "oklch(0.91 0.003 255)"
  key-primary:
    backgroundColor: "{colors.panel}"
    textColor: "{colors.panel-ink}"
    rounded: "{rounded.key}"
    padding: "0.75rem 1.25rem"
    height: "44px"
  key-primary-hover:
    backgroundColor: "{colors.panel-2}"
  switch:
    backgroundColor: "{colors.alu}"
    textColor: "{colors.ink}"
    rounded: "{rounded.key}"
    padding: "0.4rem 0.8rem"
    height: "40px"
  switch-hover:
    backgroundColor: "{colors.alu-hi}"
  copy:
    backgroundColor: "{colors.panel-2}"
    textColor: "{colors.panel-ink-2}"
    rounded: "{rounded.run}"
    padding: "0.25rem 0.6rem"
    height: "32px"
  display-window:
    backgroundColor: "{colors.glass}"
    textColor: "{colors.readout}"
    rounded: "{rounded.display}"
    padding: "1.25rem 1.35rem 1.35rem"
  inset-plate:
    backgroundColor: "{colors.panel}"
    textColor: "{colors.panel-ink}"
    rounded: "{rounded.inset}"
    padding: "clamp(1.25rem, 0.8rem + 1.5vw, 2rem)"
  lamp:
    backgroundColor: "{colors.lamp-off}"
    rounded: "{rounded.lamp}"
    size: "9px"
  lamp-on:
    backgroundColor: "{colors.lamp}"
    rounded: "{rounded.lamp}"
    size: "9px"
---

# Design System: OpenDeezer

## Overview

**Creative North Star: "The Front Panel"**

The site is the faceplate of one hi-fi component. The page ground is brushed aluminium (a generated hairline SVG texture tiled at 640 by 320 over the aluminium tone); everything the visitor reads is engraved into it as black legends with a one-pixel highlight on the lower lip of the groove. Live information never sits on the metal: it sits behind black anodised inset plates or smoked display glass, where readouts are lit in a faintly violet phosphor and the device names are set in dot-matrix. Screws, seams and an engraved trace line are the structure; there are no cards.

Density is that of a real control panel: few controls, each large and labelled, with generous section spacing between stages. Tone comes from engraving, linework and the difference between the two materials, never from gradients or glow. The single colour is the violet indicator lamp, and it lights only to report a state. Motion is mechanical: keys travel one pixel when pressed, and the source knob clicks through each detent rather than gliding.

**Key Characteristics:**
- Two materials only: brushed aluminium and black anodising (with smoked glass as the black's window).
- Engraved, wide, tracked uppercase legends as headings; no label stacked above a heading.
- Dot-matrix readouts inside display windows; monospace only for code, filenames and architecture runs.
- One violet lamp per active state; violet otherwise appears only as selection, focus and caret.
- Depth from bevels, seats and wells, never from coloured shadows or blur glows.
- One continuous signal path: an engraved vertical trace with a ring node at each section legend.

## Colors

A cool, almost achromatic aluminium-and-black palette (hue 255, chroma under 0.01) with one saturated violet that is rationed to state.

### Primary
- **Indicator Violet** (`lamp`): the lit indicator lamp; also `::selection` background (with white text), `accent-color` and `caret-color`, and the border of a copy key that has just copied. Never a fill for keys, panels, text or decoration.
- **Focus Violet** (`focus`): the 2px focus-visible outline. The lamp's own violet reaches only 2.6:1 on aluminium, so the outline is a darker one there (`#6e14cc`) and a lighter one on black and glass (`#c08bff`).
- **Dark Lamp** (`lamp-off`): an unlit lamp lens, a darkened violet-grey, so every lamp position is visible before it lights.

### Neutral
- **Faceplate Aluminium** (`alu-hi`): the raised faceplate that holds the header and source selector; aluminium key caps.
- **Brushed Aluminium** (`alu`): the page ground under the brushed texture; navigation switches and mobile input keys at rest.
- **Shadowed Aluminium** (`alu-lo`): scrollbar track.
- **Machined Edge** (`alu-edge`): one-pixel borders of keys and switches, the faceplate's bottom edge, screw heads, scrollbar thumb.
- **Engraving Black** (`ink`): legends, body text on metal, the 2px engraved rules and the signal trace.
- **Worn Engraving** (`ink-2`): secondary text on metal: captions, stage descriptions, table cells, model lines.
- **Anodised Black** (`panel`): inset plates, the primary key, the footer baseplate, the skip link.
- **Anodised Black, Raised** (`panel-2`): primary key hover; copy keys inside display windows.
- **Panel Legend** / **Panel Legend, Dim** (`panel-ink`, `panel-ink-2`): primary and secondary text on anodised black.
- **Smoked Glass** (`glass`): display windows, a black with a slight violet cast (hue 290).
- **Phosphor** / **Phosphor, Dim** (`readout`, `readout-2`): text lit behind glass; the dim step carries spec labels, the `$ ` prompt and notes. The command well inside a window is a deeper glass (oklch 0.1 0.01 290).

Rules inside surfaces are translucent black on metal (`oklch(0 0 0 / 0.18)`) and translucent white on black (`oklch(1 0 0 / 0.1` to `0.12)`), never a new colour.

### Named Rules
**The Lamp Rule.** Violet is a lamp, and a lamp reports a state: the selected source, the current page's switch, an open answer, an enabled route, a completed copy. If nothing is on, nothing is violet.

**The Two-Material Rule.** A surface is aluminium or it is black (anodised plate or smoked glass). There is no third surface tone, no tinted card, no gradient between them.

## Typography

**Display / Legend Font:** Archivo Variable, using its width axis (with system-ui fallback)
**Readout Font:** Doto Variable, a dot-matrix face (falls back to the mono)
**Mono Font:** Martian Mono Variable (with ui-monospace fallback)

**Character:** Archivo stretched wide and tracked out reads as legends cut into metal; at normal width it is a plain, legible body face. Doto makes the display windows look lit rather than printed. Martian Mono is restricted to things a machine reads: commands, filenames, architecture names, method and path tokens.

All self-hosted through @fontsource; the latin files of Archivo and Doto are preloaded so the panel's legends and readout arrive with the first paint. Body numerals are tabular throughout.

### Hierarchy
- **Display** (700, `clamp(2.1rem, 1.4rem + 2.6vw, 3.6rem)`, line-height 1.06, width 108, tracking -0.02em): the developers page title only, sentence case, with the engraving highlight. The home statement is not display: it is a small engraved legend (`clamp(1.05rem, 0.72rem + 1vw, 1.32rem)`, tracking 0.085em).
- **Readout** (Doto 760, `clamp(2.2rem, 1.6rem + 2vw, 3.1rem)`, line-height 1): the device name in the display window. Status values use Doto at 1.45rem.
- **Legend** (640, 1.5rem, line-height 1.15, width 125, tracking 0.11em, uppercase): section headings, each one imperative ("Follow the signal", "Pick a client"). Smaller legends reuse the same cut: stage names at 1rem, selector positions at 0.8rem, "Select source" at 0.78rem.
- **Title** (680, 1.1875rem, width 112): sub-items such as package-manager names, output routes, sub-headings in the developer notes.
- **Body** (400, 1rem, line-height 1.6, width 100): running text, `max-width` 56ch beside a legend and 68ch for long reading.
- **Label** (620, 0.72rem, width 120, tracking 0.1em, uppercase): spec-plate and table column labels, `dt` labels in display windows and status rows.
- **Key legend** (620, 0.8125rem, width 118, tracking 0.07em, uppercase): text on keys; 1rem on the primary key; switches at 0.75rem, width 120.
- **Model line** (0.8125rem, width 112, tracking 0.06em): the small engraved line of maker and model facts beside the wordmark and in the footer.
- **Mono** (0.86em of the context, line-height 1.7 in command blocks): code, filenames, architecture runs.

### Named Rules
**The Legend Is the Heading Rule.** A section is named by one engraved imperative legend, and that legend is the heading element itself. Nothing small and uppercase sits above it.

**The Machine-Text Rule.** Monospace means a machine reads it. Prose, labels and numbers in sentences stay in Archivo.

## Layout

Content sits in one centred column of `min(1240px, 100% - 2 × gap)`. The faceplate spans full width at the top and holds the header (wordmark, model line, three navigation switches) and the page's hero; four screws sit 8px in from its corners, and are left out at 900px and below, where the margins are too narrow to hold them clear of the text. It is kept short: its bottom padding is `clamp(2rem, 1.25rem + 2vw, 3rem)`, and the rotary's square face pulls up the space under it (a -15% bottom margin, and -11% at the top) because the face is empty above the highest legends and below the lowest. Below it, every home section hangs off a single engraved vertical trace (2px `ink` left border, inset `clamp(1.25rem, 0.6rem + 2.4vw, 2.75rem)`) with a 14px aluminium ring node beside each section legend: the page reads as one signal path from top to bottom.

Each section (a stage) opens with a two-column head, the legend on the left and a short explanation on the right (`1fr : 1.25fr`), collapsing to one column at 760px. Sections are separated by `section` padding (3.5rem to 6rem); adjacent stages share it once. The footer is a black baseplate.

The home hero is a two-column selector: the rotary dial (up to 36rem square) and the display column. At 1023px and below, where the legends no longer fit round it, the rotary is replaced by a 4-by-2 grid of input keys (2-by-4 at 420px) and the primary download key moves above the display window. The clients spec plate is a table with a 52rem minimum (scrolling sideways) that becomes stacked rows at 760px. The developers page is a document column with a 13rem sticky contents rail on the right, behind a 2px trace; the rail is dropped at 900px. Its tables restack below 640px (the endpoint table keeps the method beside path and text, the package table becomes one column), with the column heads kept for screen readers only; a group of endpoints opens with its name over a 2px rule; path cells are wrapping rows of whole, unbreakable tokens.

Any grid track that holds code is `minmax(0, 1fr)`, never a bare `1fr`, so a long line scrolls inside its window instead of widening the page.

The contents rail of the developers page comes after the text in the document, so the Tab key reaches it last, and it marks the section being read. The keys that list the same sections under the title show only where the rail does not, at 900px and below.

At 560px and below the trace and its nodes are dropped: a phone needs the width more. No text is smaller than 0.75rem in the navigation or on the input keys.

Breakpoints observed: 420, 560, 640, 760, 900, 960, 1023, 1240px. Interactive targets are at least 44px (keys), 40px (switches) and 32px (copy keys).

### Named Rules
**The Fixed Order Rule.** The eight clients appear in one numbered order everywhere (selector positions, the IN number on the display, the spec plate): Terminal, macOS, Linux, GNOME, KDE, Windows, Android, iOS.

## Elevation & Depth

Depth is physical and machined, built from three shadow recipes plus one-pixel highlights. Raised parts (keys, switches, the faceplate) carry a top-white, bottom-black **bevel** and a soft **seat** shadow that sits them into the metal. Recessed parts (inset plates and display glass) carry a **well**: an inner shadow and a one-pixel black inner line. Engraved text and engraved rings carry a `0 1px 0` white highlight beneath them. The knob alone has a stacked drop shadow. Nothing glows; no shadow is coloured.

### Shadow Vocabulary
- **Bevel** (`box-shadow: inset 0 1px 0 oklch(1 0 0 / 0.55), inset 0 -1px 0 oklch(0 0 0 / 0.22)`): the lit top and shaded bottom edge of an aluminium cap.
- **Seat** (`box-shadow: 0 1px 1px oklch(0 0 0 / 0.18), 0 10px 24px -14px oklch(0 0 0 / 0.55)`): a key seated in the panel.
- **Well** (`box-shadow: inset 0 2px 6px oklch(0 0 0 / 0.65), inset 0 0 0 1px oklch(0 0 0 / 0.9)`): inset plates and display windows.
- **Pressed** (`box-shadow: inset 0 1px 2px oklch(0 0 0 / 0.3)` with `translateY(1px)`): a key or switch held down, and the selected input key on mobile.
- **Engraving highlight** (`text-shadow: 0 1px 0 oklch(1 0 0 / 0.5)`): every engraved legend on metal.
- **Faceplate lip** (`box-shadow: inset 0 -1px 0 oklch(1 0 0 / 0.6), 0 14px 30px -22px oklch(0 0 0 / 0.6)`): the faceplate's lower edge over the page ground.

### Named Rules
**The Raised-or-Recessed Rule.** A part is either a cap that stands proud (bevel and seat) or a window cut in (well). Never both, and never a floating card.

## Shapes

Corners are small and machined: 3px for run chips and copy keys, 4px for keys and switches, 5px for display glass, 6px for inset plates. Lamps, screws, the knob and the trace nodes are true circles. Lines are the main structural device: 2px engraved `ink` rules head tables, the signal path, the FAQ and the build-on band; 1px translucent rules divide rows; a two-line **seam** (dark top, light bottom) separates sections of the developer notes. Architecture names are set as a run of small 3px-cornered engraved tags.

## Components

### Keys (buttons)
Aluminium caps seated in the panel; they travel when pressed.
- **Shape:** 4px corners, 1px machined-edge border, minimum 44px tall.
- **Default:** `alu-hi` cap, `ink` legend, bevel plus seat, key-legend type.
- **Primary:** the black key, the action the panel exists for (Download, the source repository). `panel` fill, black border, `panel-ink` legend at 1rem. One per view region. May carry a stroked inline SVG glyph (the download arrow) at 1.05em.
- **Hover / Active:** hover lightens the cap one step (`panel-2` for primary); active drops 1px with the pressed shadow over 90ms on `cubic-bezier(0.16, 1, 0.3, 1)`.
- **Focus:** 2px outline in Focus Violet, 3px offset.

### Navigation switches
Three small panel switches in the header (Clients, Developers, Source). Clients and Developers have a lamp; Source leaves the site, so it has a small outward arrow and no lamp that could never light. Width 120, 0.75rem uppercase. The current page's switch is pressed in, its lamp is lit and the link carries `aria-current`. On phones the three switches share one row, at width 100.

### Copy keys
Small black keys inside display windows (32px, 3px corners, 0.7rem uppercase). After copying they read "Copied" with phosphor text and a violet border for 1.6s. Where the browser refuses to copy, the command is selected instead and the key reads "Selected". Each key has its own accessible name ("Copy the Homebrew command"), and the result is announced. Every line of a command has its own prompt: `> ` for Windows, `$ ` elsewhere.

### Display window
Smoked glass with a well. Holds the dot-matrix device name, the selector input number, the stack line, a two-column spec list (label `dt` in dim phosphor, value `dd`), the install line, and an optional command well. Code blocks on the developers page use the same glass.

### Command well
A command line with a `$ ` prompt in dim phosphor and a copy key. A command wraps only between whole words, never mid-token; below 560px the copy key drops to its own row and the command steps down to 0.76rem. Each word is an unbreakable span, so a URL or package name never splits at a hyphen or slash, and the copied text is unchanged. Code that still overflows (here or in a developers-page code window) scrolls sideways with a 6px phosphor scrollbar, and a small engraved caption ("Scroll sideways for the rest", 0.68rem key-legend type in `ink-2`) is added under the window by script only while it actually overflows; it is re-measured once the fonts are in, on load and on resize.

### Code window
A block of code on the developers page (`CodeBlock.astro`): the display glass with a copy key, like the command well, but without a prompt and without wrapping. The code scrolls under a fixed copy key; below 560px the key drops to its own row. What it holds must be safe to paste as it is: no shell comments, one alternative per window.

### Control rows
"Know the controls" on the home page: engraved rows under a 2px `ink` rule, a Title on the left and its features in two columns on the right, each a bold name, a colon and a few words. One column at 560px. What a client lacks goes in the note under the rows, never in a footnote mark.

### Inset plate
An anodised black panel for information that is fixed and true (plans table, connect routes). Rows divided by 1px translucent white rules; table labels in label type.

### Status display
A display window as a three-column table of standing facts: label, a Doto value, a note. Stacks at 760px.

### Lamp
A 9px circle with an inset shadow and a white lip. Off: dark violet-grey. On: Indicator Violet. Used in switches, selector positions, connect routes, FAQ summaries.

### Spec plate
The clients table: 2px engraved top rule, label-type column heads, the numbered IN column in mono, architecture runs as small engraved tags, download links stacked. Becomes per-client stacked rows at 760px.

### Source selector (signature)
A rotary knob (SVG, brushed concentric rings, knurled edge, black pointer) with eight engraved positions on a 270° sweep, each a native radio with a lamp just outside its tick and a legend that runs outwards from the lamp. The checked radio sets the knob angle and the visible readout through CSS alone; a browser without `:has()` gets the same from the script, or all eight readouts when scripts are off. A choice is announced in one short sentence, not by reading the whole display. With script, the knob is driven by the Web Animations API and clicks through every detent between two inputs at 85ms per detent, each step settling in with a small overshoot (`cubic-bezier(0.3, 1.6, 0.5, 1)`) except the step into either end stop, which lands hard (`cubic-bezier(0.2, 0.8, 0.3, 1)`). A new choice made mid-turn starts from the detent the knob has actually reached, not from the last destination. On load the visitor's device is detected: the readout and lamp show it at once, and the knob turns once from input 1 to it after `document.fonts.ready`; if the fonts take longer than 300ms, or the visitor picks first, the knob simply sits on its position. Readouts and lamps always snap, never fade. Without script the knob rotates in one 520ms ease-out move. Under reduced motion the script skips the turn and all CSS transitions and animations are off. At 1023px and below the knob becomes a grid of aluminium input keys; the selected one is pressed in.

### FAQ switches
`details` rows under a 2px rule; each summary carries a lamp that lights when the answer is open, and a plus sign at the end of the row that becomes a minus.

## Do's and Don'ts

### Do:
- **Do** set every surface in aluminium (`alu`, `alu-hi`) or black (`panel`, `glass`), with depth from the bevel, seat and well recipes.
- **Do** name each section with one engraved imperative legend (width 125, weight 640, 0.11em tracking, uppercase) as the heading element itself.
- **Do** put live or changing information behind display glass in phosphor, with device names and status values in Doto.
- **Do** light a violet lamp only when it reports a state, and use violet otherwise only for selection, focus and caret.
- **Do** keep the eight clients in their fixed numbered order everywhere.
- **Do** make state changes mechanical: a 1px key travel, a detent click, a lamp switching on; snap readouts instead of fading them.
- **Do** keep monospace to commands, filenames, architectures and API tokens.
- **Do** let code break only between whole words or tokens; when a line still overflows, keep it in its window and add the engraved "Scroll sideways for the rest" caption.

### Don't:
- **Don't** use gradients, blur glows or coloured shadows; tone comes from engraving and linework.
- **Don't** introduce a third surface colour or tint a plate with violet.
- **Don't** stack a small uppercase label (eyebrow or kicker) above a section legend.
- **Don't** use violet as a key fill, text colour or decorative accent.
- **Don't** fade or cross-dissolve between selector readouts.
- **Don't** wrap content in floating cards; a panel is either a raised cap or a recessed window.
