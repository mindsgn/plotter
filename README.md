# LY Plotter

Draw SVG artwork on an **LY Drawbot** pen plotter: a cross-platform desktop app
written in Go, with a native window that MyGo draws itself, SQLite for its data,
and GRBL over a serial port for the machine.

![the Draw page: the A4 sheet, the artwork and the plot controls](docs/screenshot.png)

- Fit artwork to **A4** paper (A3, A5 and US Letter too), with a margin.
- See the **page** and the pen on it, and a **simulator** that draws the job.
- **Pause**, **continue** and **stop** a plot; resume from the line it stopped on.
- See **CONNECTED / DISCONNECTED** live, and the GRBL state (Idle, Run, Hold…).
- Sort, join and simplify the strokes to spend less time in the air.
- Keep drawings, G-code and progress in **SQLite**.
- Build for **Windows, macOS and Linux** from any machine.

## Hardware

The LY Drawbot is an A4 CoreXY plotter kit:

- Arduino Uno with a CNC V3 shield, running **GRBL**.
- USB through a **CH340** chip; install the CH340 driver if the port does not
  show up. Usual baud rate: **115200**.
- Two steppers and a **servo pen** on the spindle output:
  - pen down `M3 S1000`
  - pen up `M5`
  - a short dwell lets the pen settle.
- No reliable homing switches. "Home" is where you jog the pen, then press
  **Set zero**: that point becomes `X0 Y0`, the bottom-left corner of the paper.

macOS: the port looks like `/dev/tty.usbserial-*` or `/dev/cu.wchusbserial*`.
Linux: `/dev/ttyUSB*`; add your user to the `dialout` group. Windows: `COM3`
and the like.

## Install and run

Needs **Go 1.27 or later**. Nothing else: the app has no cgo and no frontend
build.

```sh
git clone https://github.com/mindsgn/lyplotter
cd lyplotter
./scripts/dev.sh
```

`scripts/dev.sh` adds the mygo command line tool to the module the first time,
then starts the app and rebuilds it when you change a Go file.

Try it with no plotter attached:

```sh
./scripts/dev.sh --virtual
```

The app then talks to a virtual plotter that answers like GRBL. Type any port
name (for example `/dev/virtual`), press **Connect**, import an SVG, press
**Generate G-code**, then **Plot**.

## Build a release

```sh
./scripts/build.sh           # this machine, into build/<os>-<arch>/
./scripts/build.sh --all     # macOS, Windows and Linux in one run
./scripts/build.sh --test    # run the tests, then build
```

What comes out, per platform:

| Platform | Files in `build/<os>-<arch>/` |
| --- | --- |
| macOS | `LY Plotter.app`, `ly-plotter-0.1.0-*.dmg` |
| Windows | `LY Plotter.exe`, `ly-plotter-setup-0.1.0-*.exe` |
| Linux | `ly-plotter` with its desktop entry, a `.deb`, a `.rpm` and a `.tar.gz` with `install.sh` |

Release builds are unsigned. To sign and notarise them, see the mygo
distribution guide.

## Using it

1. Tape A4 paper to the bed. Place the machine so the pen reaches every corner.
2. Start the app, choose the port, press **Connect**. The badge shows
   **CONNECTED** when the plotter answers.
3. **Machine** page: jog to the bottom-left corner of the paper, then press
   **Set zero**. Check the pen with **Pen up** and **Pen down**.
4. **Draw** page: press **Open SVG…** to pick an SVG file, or type its path and
   press **Import**. The artwork is scaled to fit the page, centred, and its
   strokes sorted. Use the **Size** slider to resize it, and drag it on the page
   to move it.
5. **Generate G-code**. The job panel shows the lines, the strokes and the
   estimated plot time.
6. **Simulate** page: press **Sim play** to watch the job. Change the speed with
   the slider.
7. **Draw** page: press **Plot**. **Pause** holds the machine, **Continue** goes
   on, **Stop** lifts the pen and resets the controller. **Go home** returns the
   pen to X0 Y0 after a stop or a pulled cable.
8. Keep the G-code with **Save .gcode**; it goes to `~/.lyplotter/`.
9. **Console** page: read the serial log kept in SQLite, or send one command.
   Try `example/page-outline.svg` to check the page outline and the margin.

SVG notes: strokes and filled shapes are read (`path`, `line`, `rect`, `circle`,
`ellipse`, `polyline`, `polygon`, and the `transform` attributes around them).
**Text is not:** convert it to paths in Inkscape or Illustrator first. One layer
is made per stroke colour, in file order, so a multi-pen drawing plots one pen
at a time.

## Tests

```sh
go test ./... -count=1 -race     # unit and end-to-end tests
go vet ./...
```

No hardware and no window are needed: the serial port is faked, and the window
is driven with mygo's tester. The tests cover:

- the page maths (A4 default, fit, centre, flip, rotate, mirror),
- the SVG reader (paths, shapes, groups, transforms, arcs),
- the G-code writer and its reader, and the time estimate,
- the stroke sort, join and simplify,
- the GRBL protocol, the buffer, the status reports and pause/stop,
- the machine's streaming, resume and stop,
- the simulator's clock and its drawn strokes,
- SQLite settings, drawings, progress and the console log,
- the whole app: import, generate, connect, plot, pause, stop, simulate,
- end to end: SVG file → page → optimisation → G-code → plotter → database.

![the simulator, part way through a job](docs/simulator.png)

## Continuous integration

`.github/workflows/ci.yml` runs the tests with `-race` and a full build on
Ubuntu, macOS and Windows for every push and pull request.
`.github/workflows/release.yml` builds the macOS, Windows and Linux packages on
a `v*` tag and attaches them to the GitHub release.

## Layout

```
main.go                 the window: one native window, one view
e2e_test.go             end-to-end test, from SVG file to a plot
internal/geom           page sizes, points, paths, matrices, fit and centre
internal/svgpath        SVG parsing and path data
internal/optimize       stroke sort (nearest first), join and simplify
internal/gcode          G-code writer, reader, time estimate
internal/grbl           serial port, GRBL protocol, status, buffer
internal/machine        connect, jog, zero, pen, job streaming, pause, stop
internal/sim            the simulator's clock and what it has drawn
internal/store          SQLite: settings, drawings, progress, console
internal/app            the window: the page, the simulator, the controls
internal/virtual        a fake GRBL port, for tests and --virtual
scripts/dev.sh          run the app in development
scripts/build.sh        build the release
```

## Data

Everything the app keeps is in `~/.lyplotter/`:

- `plotter.db`: settings, drawings with their G-code, plot progress, the serial
  console. A plot that stopped can be reopened and resumed from its last line.
- `*.gcode`: files saved with **Save .gcode**.

Set `LYPLOTTER_HOME` to use another folder.

## If something goes wrong

- **No port in the list.** Install the CH340 driver, then unplug and replug the
  USB cable. Press **Scan**.
- **The port is busy.** Close other sender programs (UGS, the Arduino IDE's
  serial monitor).
- **The plotter does not move.** Check the state badge: `Alarm` needs an unlock
  (`$X` in the console), `Hold` needs **Continue**.
- **The pen does not lift.** Press **Pen up**, and check the pen command in
  **Settings**. Some kits use `M3 S0` against `M3 S1000` for the two positions.
- **Permission denied on Linux.** `sudo usermod -aG dialout $USER`, then log out
  and in.

## Credits

- Machine and workflow notes: [mindsgn/plotter](https://github.com/mindsgn/plotter).
- Behaviour studied, no code taken (GPL):
  [Universal G-Code Sender](https://github.com/winder/Universal-G-Code-Sender).
  The feature list is in [docs/features.md](docs/features.md).
- Window, widgets, tester: [mygo](https://mygo.run).

## Licence

MIT.
