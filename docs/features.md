# Features: what came before, and what this app does

This page lists every feature of the two projects this app was rebuilt from, and
says for each one what LY Plotter does with it.

- **A. The first attempt** — [mindsgn/plotter](https://github.com/mindsgn/plotter),
  a Python terminal app (`lyplotter`).
- **B. The most used sender** — [Universal G-Code Sender](https://github.com/winder/Universal-G-Code-Sender)
  (UGS), a Java desktop suite for GRBL, FluidNC, TinyG, g2core and Smoothieware.
  Behaviour only: UGS is GPL, and no UGS code is in this repository.
- **C. Plotter tools in general** — vector editors, generative art, bitmap
  tracing and 3D rendering, as used by pen plotter people.

Status words: **built** (works here), **partial** (a simpler form), **not
included** (deliberately out of scope).

## A. The first attempt (Python, terminal)

That app was a Textual terminal interface: it converted an SVG to A4-centred GRBL
G-code with `M3`/`M5` pen commands, streamed it to the plotter, and kept the
origin and progress in SQLite.

| Feature | Here | Notes |
| --- | --- | --- |
| Fit an SVG to A4 with a 5 mm margin, centred | **built** | `geom.Fit`, any page A3–A5 and Letter |
| Flip Y from SVG to GRBL | **built** | `geom.FlipY`, applied on import |
| G-code with servo pen (`M3 S1000` down, `M5` up) | **built** | `gcode.Generate`, configurable in Settings |
| Dwell after pen down and pen up | **built** | `G4 P0.2` and `G4 P0.1`, in Settings |
| Travel and drawing feeds (3000 / 750 mm/min) | **built** | in Settings |
| Paths only, no bitmaps | **built** | text must be converted to paths first |
| Near-neighbour stroke sort | **built** | `optimize.Reorder`, which also turns strokes round |
| GRBL character-count streaming with a 128-byte buffer | **built** | `grbl.Link.Send` waits on `ok` |
| Status polling (`?`, `<Idle|WPos:…>`) | **built** | 4 polls a second, parsed by `grbl.ParseStatus` |
| Pause (feed hold), resume, abort (soft reset + pen up) | **built** | `machine.Pause`, `Continue`, `Stop` |
| Jog in 1 mm and 10 mm steps, Shift for large | **built, and more** | 1, 10 and 50 mm buttons |
| Set home / work zero | **built** | `G92 X0 Y0` |
| Saved origin and last acknowledged line in SQLite | **built** | `progress` table; a job resumes from its line |
| SVG source and generated G-code kept | **built** | `drawings` table |
| A terminal visualiser (page frame, `·` strokes, `@` pen) | **built as a window** | a real page, the art, the plot so far, the pen |
| A terminal interface | **replaced** | a native desktop window |
| A single-file Python app | **replaced** | Go packages, tests, CI, installers |

## B. Universal G-Code Sender, by area

### Firmware and connection

| Feature | Here |
| --- | --- |
| GRBL 0.9 / 1.1 over serial, 115200 baud | **built** |
| FluidNC, Smoothieware, TinyG, g2core | **not included** (GRBL only) |
| Port list, baud choice, connect and disconnect | **built** |
| Serial console with a command box, and a log view of old lines | **built**, kept in SQLite |
| Character-count streaming against the planner buffer | **built** (128 bytes) |
| Real-time bytes: `!` hold, `~` resume, `0x18` reset | **built** |
| Feed, rapid and spindle overrides | **not included** (no use for a pen) |
| TCP connections | **not included** |

### Machine state and actions

| Feature | Here |
| --- | --- |
| DRO: work position, state, feed | **partial** — position, state, pen up/down |
| Machine position | **not included** (work position is what a plot uses) |
| Reset zero, return to zero | **built** — Set zero, Go home, and a plot ends at X0 Y0 |
| Soft reset, unlock (`$X`), home (`$H`) | **built** — reset on Stop; unlock and home via the console |
| Outline the model | **not included** |
| Jog pad, step sizes, keyboard jog | **built** — buttons, 1/10/50 mm |
| Pen up and pen down, to test the servo | **built** |

### Program and job

| Feature | Here |
| --- | --- |
| Open, send, pause, cancel a job | **built** |
| Resume from the last acknowledged line | **built** |
| Progress and a time estimate | **built** — progress bar, minutes and seconds |
| Multi-file workflow queue | **not included** |
| File browser | **partial** — recent jobs from SQLite |
| Macros with substitutions | **not included** (pen commands are settings) |

### Visualiser

| Feature | Here |
| --- | --- |
| Show the loaded job against the machine | **built** — the page view and the plot so far |
| 3D view, rotate, pan, zoom, six axes | **not included** (a pen plot is flat) |
| Colour by motion (G0 / G1) | **built, in spirit** — faint art, accent for drawn |
| A live tool marker | **built** — the pen, with a ring while it is up |
| Jog to a point, set work position by clicking | **not included** |
| Millimetres and inches | **not included** (millimetres only) |

### Files and the designer

| Feature | Here |
| --- | --- |
| G-code editor, syntax highlighting, run from a line | **not included** (jobs are generated here) |
| Mirror, rotate, translate-to-zero | **built** — `geom.Drawing` has Mirror and Rotate |
| G-code processors: strip comments, arcs to lines, precision, whitespace | **partial** — arcs become lines on import; comments are kept for reading |
| Import SVG | **built** |
| Import DXF and C2D | **not included** |
| Draw shapes, booleans, pockets, a CAM path | **not included** (use Inkscape) |
| Bitmap trace | **not included** (use DrawingBotV3) |
| Custom processors and an interceptor plugin | **not included** |
| Plugins, dockable windows, keybinding editor | **not included** (one window, fixed layout) |
| Probe module, surface scanner, auto-level, dowel maker | **not included** (no probe, no Z) |
| Gamepad, web pendant, cloud storage | **not included** |
| Setup wizard | **partial** — the README's hardware and port steps |
| Translations | **not included** |
| Bundled runtime per platform | **replaced** — a single native app per platform, no runtime |

## C. Vector design and generative creation

### Vector editing

| Feature | Here |
| --- | --- |
| SVG paths, groups, transforms | **built** on import |
| Edit the artwork in the app | **partial** — scale to the page, rotate, mirror, page and margin |
| Text to paths | **not included** — do it in Inkscape or Illustrator |
| Multi-pen layers by colour | **built** — one layer per stroke colour, plotted in order |
| DXF and Illustrator files | **not included** — export SVG |

Tools that make the files this app reads: **Inkscape**, **Adobe Illustrator**
(SVG export).

### Generative and code art

| Feature | Here |
| --- | --- |
| Generated SVG (flow fields, rings, L-systems, spirals) | **built**, through a generated SVG file |
| A built-in generator | **not included** |

Tools: **p5.js**, **Processing**, **vsketch**, **svgwrite**.

### Bitmap to vector

| Feature | Here |
| --- | --- |
| Photos to line art, stippling, halftone, colour separation | **not included** — use DrawingBotV3, DrawingBots.com or Plotcaster, and import the SVG |

### 3D to lines

| Feature | Here |
| --- | --- |
| Wireframes, slices and hidden-line SVG | **not included** — export SVG from Blender's Freestyle |

## D. Path optimization

| Feature | Here |
| --- | --- |
| Sort strokes by proximity | **built** — nearest first, and a stroke is turned round when its end is nearer |
| Join nearby endpoints | **built** — within 0.3 mm |
| Polyline simplification | **built** — Douglas–Peucker, 0.05 mm |
| Scale, centre and fit to the paper | **built** — uniform scale, centred, margin |
| Layer by pen colour | **built** on import |
| Air travel and plot time measurement | **built** — the job panel |

## E. Machine control and calibration

| Feature | Here |
| --- | --- |
| GRBL G-code over serial | **built** |
| AxiDraw / NextDraw extensions | **not included** (different hardware) |
| Pen up height and pen down depth | **partial** — servo commands are settings, so a kit that wants a different value works |
| Drawing speed | **built** — 1 to any mm/min, default 750 drawing and 3000 travel |
| Origin zeroing | **built** — jog and Set zero |
| Plot time and stroke count | **built** |

## F. The window

| Feature | Here |
| --- | --- |
| A view of the plotter drawing the page | **built** — page, grid, margin, art, the plot so far, the pen |
| A simulator that shows the drawing | **built** — its own clock, speed, progress, clock text and drawn strokes, separate from the Plot view |
| Pause, stop and continue | **built** from the window and from the keyboard labels |
| Connected or disconnected, live | **built** — a badge, updated when the cable goes |
| Page size, A4 by default | **built** — A3, A5 and Letter too |
| Settings kept between runs | **built** in SQLite |
| Windows, macOS and Linux release builds | **built** — CI and a release workflow |
| Unit tests and end-to-end tests | **built** |
| A dev script and a build script | **built** |

## G. What to use alongside this app

- **Inkscape, Illustrator** — draw and convert text to paths.
- **DrawingBotV3, Plotcaster** — photos to line art.
- **Blender Freestyle** — 3D to lines.
- **vpype** — heavy editing and its many generators.
- **UGS** — if you need a mill, probing or other firmware.
