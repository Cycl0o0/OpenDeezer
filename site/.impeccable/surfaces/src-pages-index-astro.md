---
version: 1
slug: "src-pages-index-astro"
primary_target: "src/pages/index.astro"
related_targets: ["src/pages/developers.astro"]
---

# Home page (src/pages/index.astro)

Scope: the home page of opendeezer's official site. Visitor mode: Persuade.
A sibling developers page (`src/pages/developers.astro`, Read mode) lives in
the same world.

Audience: listeners and developers, weighted equally (see PRODUCT.md).
Job: understand what OpenDeezer is and what it needs, then install the right
build. Primary action: download the build for the visitor's detected device,
with every other client and the package managers one step away.
Proof: real facts only — eight clients and their stacks, the signal path,
free vs paid account limits, release assets, package-manager commands.
Constraints from the user: no marketing tone, never hide limits (Deezer
account, legal grey zone), must not resemble Deezer, must not look like a
generic open-source dev-tool landing.

Unresolved: site language (English first); custom domain (opendeezer.org on
clientHold); desktop screenshots do not exist yet.

## Direction contract

THESIS: The page is the front panel of one hi-fi component. Choosing your device is turning its SOURCE selector; the display window answers with the build to plug in. It refuses the headline-over-buttons-over-feature-cards landing and the dark gradient app page.

OWN-WORLD: Brushed aluminium faceplate as the page ground, engraved black legends, black inset sub-panels and smoked display windows where live information sits in dot-matrix readouts, screws and hairline machining as structure, one violet indicator lamp per active state. Aluminium and black only; tone from engraving and linework, never gradients or glow.

STORY: The visitor sees their device already selected, downloads it, then follows the signal path (stream, decrypt, decode, output) to learn it plays their own account locally, reads the input requirements honestly, finds every other client and package manager, and developers continue to the developers page.

FIRST VIEWPORT: Full-width faceplate. Top-left engraved wordmark and model line; right, three small panel switches as navigation. Centre-left, the SOURCE selector: a large rotary knob with eight engraved positions, the detected device lit. Right of it, the display window: device name in dot-matrix, build file, size of architectures, and the primary DOWNLOAD key, with the install line beneath. A one-line engraved statement of what OpenDeezer is sits above the selector.

FORM: Hi-fi front panel, position 5 on my ordered list; seed:2bd3d1c1b51fbc43. Raised: two-material discipline (one-bit desktop); source change as a mechanical event, detent click and lamp on, never a fade (nixie counter); one imperative legend per section (park poster); fixed numbered client order everywhere (doll atelier); one spec-plate label grid with a monospaced architecture run (sneaker boxes); the page as one continuous signal path top to bottom (daylight section).

FINISH: unreviewed and undocumented is unfinished; this build ends with the finish review, the verdict, DESIGN.md, and every shipping raster carrying its provenance

Signature interaction: the SOURCE selector — a real radio group drawn as a rotary knob (arrow keys, click on a legend, or the knob), turning in detent steps; the lit lamp and the display readout snap to the new device. On phones it becomes a row of push-button input keys.
