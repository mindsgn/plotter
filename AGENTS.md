# Working on LY Plotter

This file is for everyone who changes this repository, person or agent. Follow
it exactly. It says how a feature is built, how the code is written, how it is
tested and what is kept safe.

## What this app is

A cross-platform desktop app for the LY Drawbot pen plotter (Arduino Uno +
CNC V3 shield, GRBL, servo pen). It reads SVG, fits it to paper, sorts and
simplifies the strokes, writes G-code, shows the page and a simulator, and
streams the job over a serial port with pause, continue and stop. Settings,
jobs and plot progress live in SQLite.

- Language: Go 1.27 or later. No cgo.
- Window and widgets: mygo native UI (`github.com/egoist/mygo/ui`).
- Storage: SQLite through `modernc.org/sqlite`, the pure Go driver.
- Serial: `go.bug.st/serial`, behind `grbl.Port` so tests use a fake.

Do not copy code from Universal G-Code Sender: it is GPL. This project reads it
for behaviour only, never for source.

## The rule for every feature

Build one feature at a time, in this order. Do not skip a step.

1. **Branch.** `git checkout main && git pull`, then `git checkout -b feat/<short-name>`.
2. **Tests first.** Write the unit test that fails because the feature is not
   there. Put it next to the code it tests (`*_test.go`).
3. **End-to-end test.** Add or extend a test that goes through the whole path
   the user takes: file or button in, result out. The end-to-end tests are
   `e2e_test.go` and `internal/app/app_test.go`.
4. **Implement.** Write the smallest code that makes the tests pass and that a
   reader can follow.
5. **Test.** Run `go test ./... -count=1 -race` and `go vet ./...`. All must
   pass. A failing check is fixed, never skipped or weakened.
6. **Commit.** One feature per commit, a message that says why:
   `feat(grbl): resume a stopped job at the line it stopped on`.
7. **Push.** `git push -u origin feat/<short-name>`, then open a pull request.
   Wait for CI: tests and a build on Linux, Windows and macOS.

Nothing is pushed from an agent or a person without the user asking for it.

## How the code is written

- **Packages are small and single-purpose.** `geom` (page and paths), `svgpath`
  (SVG in), `optimize` (sort, join, simplify), `gcode` (G-code out),
  `grbl` (serial protocol), `machine` (actions and job streaming), `sim`
  (simulator), `store` (SQLite), `app` (window), `virtual` (fake plotter).
- **Document every exported name** with a Go doc comment that says what it does
  and what its arguments mean. Write plain words, short sentences.
- **Return errors, do not panic.** Wrap with context: `fmt.Errorf("gcode: %w", err)`.
  Panics are only for a programmer's mistake, as mygo does outside a view.
- **Keep millimetres everywhere** until the painter draws. Page coordinates have
  Y up; SVG has Y down and is flipped on import.
- **No global mutable state.** State belongs to a struct that owns it.
- **Goroutines:** start few, and know who stops them. The serial reader, the
  status poller and the plot stream are the only ones. Change signals from a
  goroutine only with `Context.Post`.
- **mygo views run once.** Bind what changes (`ui.Text(sig)`, `ui.Textf`), show
  changing structure with `ui.Show`, `ui.For`, `ui.Dynamic`, and never read a
  signal once outside a binding. Tests check this with `tt.Untracked()`.
- **Draw functions only paint.** No writes to signals, no blocking calls, no
  allocations per frame if you can avoid them.

## Testing

- `go test ./... -count=1 -race` runs unit tests and the end-to-end tests.
  This is the gate for every commit.
- **No hardware in tests.** Use `internal/virtual`, a port that answers like
  GRBL, and `internal/machine`'s `NewWith(dial)` to inject it.
- **Window tests** use `ui.NewTester`, which clicks, types and advances a clock
  without opening a window. Prefer clicking the label a user would see.
- **Do not sleep to make something happen** in a window test: advance the
  tester's clock with `tt.Advance`. Goroutine work gets a `waitFor` helper with
  a timeout and a clear failure message.
- **SQLite tests** open a database in `t.TempDir()`. Never touch
  `~/.lyplotter` from a test; set `LYPLOTTER_HOME`.
- A test that needs a real plotter is not part of CI. Write a script and say in
  the README how to run it.

## Security

- **No secrets in the repository.** No tokens, no passwords, no personal data.
  Settings live in SQLite in the user's home folder, not in the code.
- **Untrusted files only.** SVG files come from anywhere: parse them as data.
  Never run a command from a file, never use a value from a file as a path or a
  program name, and cap what can be huge (stroke count, point count) so a bad
  file cannot hang the app.
- **Serial port is a device, not a shell.** Send only G-code this app made or
  the user typed. Do not add a way to send arbitrary bytes from a file.
- **Keep the pen safe.** Any stop or error lifts the pen (`M5`) before anything
  else. Machine commands never run on their own: the user presses a button.
- **Dependencies:** add one only when the standard library and the packages
  already here cannot do the job. Check its licence and keep it current. Run
  `go mod tidy` and commit `go.mod` and `go.sum` together.
- **Least privilege.** Do not ask for root. On Linux, the user joins `dialout`
  or `uucp` to reach the serial port; that is the documented path.
- **Do not change the user's data** (database, files, plotter state) from a test
  or a script without saying so.

## Review checklist

- The change does one thing and its tests prove it.
- Names are clear, comments say why, and the exported names have docs.
- The unit test fails without the change.
- The end-to-end test covers the path a user takes.
- `go test ./... -race` and `go vet ./...` pass on all three systems in CI.
- No new dependency without a reason, and no GPL code copied.
- The README and `features.md` are still true.
