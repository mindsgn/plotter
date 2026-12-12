# AGENTS.md

Rules for anyone (human or AI agent) changing this repository. Follow them in order; CI enforces most of them.

## The feature workflow (mandatory)

Every feature, fix or refactor goes through the same eight steps. Do not skip or reorder them.

1. **Check out a branch** from `main`: `./scripts/new-feature.sh <name>` (creates `feature/<name>`). Never commit to `main`.
2. **Write the unit test first.** It must fail for the right reason before you implement anything.
3. **Write the end-to-end test** in `e2e/` if the feature changes what a user can do (plotting, connecting, pausing, resuming, importing, saving). Pure refactors and internal helpers may skip this; say so in the commit body.
4. **Implement** the smallest change that makes the tests pass.
5. **Test**: `./scripts/check.sh` (format, vet, build, unit tests, e2e). Run `RACE=1 ./scripts/test.sh` on Linux/macOS whenever you touch `internal/grbl`, `internal/workspace` or anything with goroutines.
6. **Commit** with a [Conventional Commit](https://www.conventionalcommits.org/) message (`feat(grbl): …`, `fix(svg): …`, `test: …`, `docs: …`). One feature per commit series; no unrelated changes.
7. **Push** the branch: `git push -u origin feature/<name>`.
8. **Open a pull request.** CI must be green on Linux, macOS and Windows before merge.

## Architecture rules

```
main.go                      wires the app together; no logic
internal/geom, page          2D primitives, paper sizes           (stdlib only)
internal/svgimport           SVG → layers in mm                   (stdlib only)
internal/raster              photo → line art                     (stdlib only)
internal/generative          algorithmic art                      (stdlib only)
internal/optimize            fit, simplify, join, sort            (stdlib only)
internal/gcode               G-code generate / parse / resume     (stdlib only)
internal/sim                 simulator clock                      (stdlib only)
internal/grbl                protocol, streamer, Controller       (stdlib only)
internal/grbl/fakegrbl       simulated GRBL plotter (demo + tests)
internal/serialport          real serial ports (go.bug.st/serial)
internal/store               SQLite via MyGo's sqlite plugin
internal/workspace           the app model: pipeline + plotting + persistence
internal/view                MyGo native UI; thin layer over workspace
e2e/                         user journeys against the fake plotter
```

- Dependencies point **down** the list above. `view` may import `workspace`; nothing imports `view`.
- **No business logic in `view`.** If a button needs more than one workspace call, add a workspace method and test it there.
- **Everything except `serialport`, `store` and `view` is stdlib-only** so it stays fast to test and trivial to audit. Do not add third-party dependencies without a reason written in the PR.
- All geometry is **millimetres, +Y up, origin bottom-left of the page**. Convert at the edges (SVG import, painting).
- G-code line numbers (progress, resume, "plot from line") always refer to the **cleaned** program (`gcode.Clean`).

## Coding standards

- `gofmt` clean, `go vet -composites=false ./...` clean. No `panic` outside tests and `fakegrbl`.
- Return errors with context (`fmt.Errorf("…: %w", err)`); show them to the user with a toast, never swallow them silently. Ignoring an error needs a comment saying why.
- Concurrency: the `Controller` owns its state behind one mutex and routes serial replies through the `owners` queue. Do not read/write the port from elsewhere. UI code touches signals only on the UI thread (`c.Post`).
- Keep functions small and named for what they do. Comment *why*, not *what*. Exported identifiers have doc comments.
- Binary protocol details (GRBL realtime bytes, buffer size) are constants in `internal/grbl`; do not scatter magic numbers.

## Testing standards

- **Unit tests** live next to the code (`*_test.go`), table-driven where it helps, no sleeps longer than a few milliseconds — use `waitFor`.
- **No hardware in tests.** Use `fakegrbl` for anything that talks to a plotter. It enforces GRBL's 128-byte RX buffer and panics if the host overruns it; treat that panic as a real bug.
- **E2E tests** (`e2e/`) must assert on what the machine actually drew (`dev.Strokes()`), not only on UI state.
- **UI tests** use `ui.NewTester` (headless). Give interactive elements a `.Label(...)`; tests find them by label.
- Fix a bug by first adding a test that reproduces it. The test name says what must hold, e.g. `TestLateManualOKIsNotCountedAsJobAck`.
- Tests must pass with `-race` on Linux/macOS. Flaky tests are bugs: fix or delete, never retry.

## Safety and security

This software moves a physical machine and talks to hardware.

- **Pen safety first.** Any stop, failure, error or disconnect path must end with the pen **up** (`M5`). Never add a code path that can leave the pen down (it blots the paper and can damage a nib).
- **Never send unbounded input to the controller.** Lines are cleaned (`gcode.Clean`) and counted against the RX buffer. Manual commands are refused while a job streams.
- **Treat all imported files as untrusted** (SVG, images, G-code). Parsers must not panic, loop forever or allocate without bound on bad input; add a test for each new parser path. SVG `<use>`, external references, scripts and remote images are ignored, never fetched.
- **No network access at runtime.** The app must work offline. Do not add telemetry.
- **Secrets**: none are needed. Never commit `*.key`, tokens or `.env` files. Release signing keys live only in repository secrets.
- **SQL**: always use `?` parameters (see `internal/store`); never build SQL by string concatenation with user input.
- **Dependencies**: pin versions in `go.mod`, commit `go.sum`, review changes with `go mod tidy && git diff go.mod go.sum`. Run `go run golang.org/x/vuln/cmd/govulncheck@latest ./...` before releases.
- Report vulnerabilities privately to the maintainer; do not open public issues with exploit details.

## Releasing

1. Update `CHANGELOG.md` and `version` in `mygo.json`.
2. `./scripts/check.sh` and `./scripts/build.sh` locally.
3. `git tag vX.Y.Z && git push origin vX.Y.Z` — the Release workflow builds Linux, Windows and macOS and attaches them to a draft GitHub release. Review and publish it.
