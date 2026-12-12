# LY Plotter

A pen-plotter controller and simulator for GRBL machines such as the **LY Drawbot** (Arduino Uno + CNC shield V3, servo pen on the spindle output). Written in Go with [MyGo](https://mygo.run) native UI and SQLite. It is a rebuild of [mindsgn/plotter](https://github.com/mindsgn/plotter) with the features people actually use in [Universal G-Code Sender](https://github.com/winder/universal-g-code-sender), minus the CNC-only parts.

No hardware? Pick **Demo plotter (simulated)** in the port list and everything works against a software GRBL.

## Quick start

```bash
git clone https://github.com/mindsgn/plotter && cd plotter
./scripts/dev.sh          # run with live reload   (Windows: .\scripts\dev.ps1)
./scripts/build.sh        # build a release        (Windows: .\scripts\build.ps1)
./scripts/check.sh        # format, vet, unit + e2e tests
```

Requirements: **Go 1.27.3+** and network access the first time (`go mod tidy` resolves dependencies; commit the resulting `go.sum`). No C compiler is needed. On Linux you may need to be in the `dialout` (or `uucp`) group to open `/dev/ttyUSB*`; on Windows/macOS install the CH340 USB driver if the port does not appear.

## Using it

1. **Connect**: pick the serial port and baud (115200 for the LY Drawbot) and press *Connect*. The badge shows **Connected / Connecting / Disconnected** and updates the moment you pull the cable.
2. **Set the paper origin**: *Machine* tab → jog the pen to the bottom-left corner of the sheet (arrow buttons, or <kbd>Alt</kbd>+arrows, <kbd>Alt</kbd>+<kbd>Shift</kbd>+arrows for ×10) → *Set home here*. *Outline* traces the drawing's box pen-up to check placement.
3. **Get a drawing**: *Design* tab → import an SVG, a photo, a G-code file, or generate a pattern. Paper defaults to **A4 portrait, 5 mm margin**; the art is scaled to fit and centred. Layers (one per stroke colour) get a pen number.
4. **Look**: *Drawing* shows what will be plotted (ink and pen-up travel); *Simulator* replays it with play/pause/seek/speed; *G-code* lists the program.
5. **Plot**: *Plot*, then *Pause* / *Continue* / *Stop*. With several layers the plot pauses (M0) so you can swap pens, then press *Continue*. *Stop* does feed-hold → soft reset → unlock → **pen up**.
6. **Resume**: an interrupted plot (stop, error, unplugged cable, app closed) is offered as *Resume …* and in *Library → Plot history*. It restarts where the pen actually stopped and restores the pen state first. In the G-code tab you can also select a line and *Plot from line*.

Pen commands, speeds and dwell times are in the *Machine* tab (defaults: pen down `M3 S1000`, pen up `M5`, travel `F3000`, draw `F1000`). Everything is saved automatically in SQLite.

## Features

| Area | What you get |
| --- | --- |
| **Viewing** | Plotter drawing view with pen position and progress; page frame and origin; pen-up travel toggle; G-code list |
| **Simulation** | Time-accurate simulator (play, pause, restart, seek, 1–200× speed) |
| **Machine control** | Real-time Connected/Disconnected badge, port list that refreshes live, baud select, GRBL status (Idle/Run/Hold/Alarm), work position readout |
| **Job control** | Plot, pause, continue, stop (pen up), pen-change pauses, resume after failure/restart, plot from line, progress and time estimate |
| **Streaming** | GRBL character-counting streamer (127-byte buffer), error/alarm → safe stop, manual commands refused while plotting |
| **Calibration** | Jog pad + keyboard jog, set home (G92), unlock, soft reset, pen up/down test, feed override ±10 %, pen up/down commands, draw/travel speed, dwell times |
| **Vector input** | SVG (path, rect, circle, ellipse, line, polyline, polygon, groups, transforms, units, Inkscape layers by colour) |
| **Raster → vector** | Photo to squiggle lines, hatching, or stippling |
| **Generative art** | Spirograph, concentric rings, flow field, L-system, Lissajous (seeded, reproducible) |
| **Path optimisation** | RDP simplify, join touching strokes, nearest-neighbour reorder with reversal (like vpype `linesimplify/linemerge/linesort`), min-length filter |
| **Page layout** | A4 default; A3, A5, A6, Letter, square; landscape; margin; fit/centre; rotate 90°, mirror |
| **Layers / pens** | One layer per colour, per-layer visibility and pen number |
| **Persistence** | SQLite: settings, drawing library, plot history with progress, macros |
| **Macros & console** | Editable macros (pen up/down/test, unlock, go to origin…); serial console with TX/RX log and command box |
| **Release** | Linux, Windows and macOS builds from GitHub Actions |

### What was taken from where

From the earlier attempt ([mindsgn/plotter](https://github.com/mindsgn/plotter)): GRBL + servo pen commands, A4 fit/centre, set-home workflow, SQLite persistence, abort = `!` + `Ctrl-X` + pen up, resume from last acknowledged line, character-counting streamer, CONNECTED/DISCONNECTED status.

From UGS: connect/baud/port list, DRO, jog pad and keyboard jog, reset zero / return to zero, soft reset, unlock, pause/resume/cancel, run from line, outline, feed override, console, macros, G-code open/export, progress and ETA.

Deliberately left out (CNC-only or out of scope): probing, surface auto-level, homing `$H` (the kit has no switches), 3D view, joystick/pendant/cloud plugins, firmware pickers for TinyG/Smoothie, Z axis.

## Project layout and contributing

See [AGENTS.md](AGENTS.md) for the architecture, coding/testing/security rules and the mandatory per-feature workflow (branch → test → e2e test → implement → check → commit → push).

```
main.go            internal/geom, page, svgimport, raster, generative, optimize, gcode, sim, grbl (stdlib only)
internal/grbl/fakegrbl   simulated plotter    internal/serialport   real ports
internal/store     SQLite                    internal/workspace    app model
internal/view      MyGo UI                   e2e/                  user journeys
```

## Releasing

Bump `version` in `mygo.json`, update `CHANGELOG.md`, then `git tag v0.1.0 && git push origin v0.1.0`. The *Release* workflow tests, builds Linux/Windows/macOS and attaches them to a draft GitHub release. macOS builds are unsigned unless you add signing identities (see the MyGo distribution docs).

## Tested how

Unit tests cover every package; the end-to-end suite plugs the whole app (SQLite, pipeline, GRBL controller, serial protocol) into a simulated GRBL plotter that enforces GRBL's RX-buffer rules and records what the pen draws, then checks the ink against the drawing — including pen change, stop → resume, app restart → resume, and cable pulled mid-plot. The UI is tested headlessly with MyGo's tester.

Not covered by automated tests: a physical LY Drawbot, real serial drivers, and rendering in an actual window on each OS. Do a first plot at low speed with the pen above the paper (Machine → *Pen up*, then raise it) to confirm direction, scale and pen servo values (`S1000` may need adjusting for your servo).

## License

MIT — see [LICENSE](LICENSE).
