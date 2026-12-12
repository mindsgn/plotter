# Changelog

## 0.1.0

First release of the rebuild, in Go with MyGo native UI and SQLite.

- Drawing view and live simulator; connected/disconnected badge that follows the cable in real time.
- Plot, pause, continue and stop; pen-change pauses between layers; stop lifts the pen.
- Resume an interrupted plot, also after restarting the app; run from a selected G-code line.
- SVG, photo (squiggle / hatch / stipple) and generative (spirograph, rings, flow field, L-system, Lissajous) input.
- Path optimisation (simplify, join, reorder, reverse), fit/centre on A4 (default) and other paper sizes, rotate/mirror.
- GRBL 1.1 streaming with character counting, jog, set home, unlock, soft reset, feed override, macros, console.
- SQLite library of drawings, plot history, settings and macros.
- Unit tests, end-to-end journeys, CI for Linux/macOS/Windows, release builds for all three.
