// Package view is the MyGo native UI. It is a thin layer over the workspace:
// every action calls a workspace method and the signals below only mirror state.
package view

import (
	"fmt"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/mindsgn/plotter/internal/generative"
	"github.com/mindsgn/plotter/internal/geom"
	"github.com/mindsgn/plotter/internal/grbl"
	"github.com/mindsgn/plotter/internal/page"
	"github.com/mindsgn/plotter/internal/raster"
	"github.com/mindsgn/plotter/internal/store"
	"github.com/mindsgn/plotter/internal/workspace"
)

// App is the window's content.
type App struct {
	WS       *workspace.Workspace
	PortList func() ([]string, error)
}

var (
	barStyle   = s.Of(s.Padding(8, 12), s.Gap(8), s.Align(s.Center), s.Background(s.Palette.Surface), s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border))
	statusBar  = s.Of(s.Padding(6, 12), s.Gap(16), s.Align(s.Center), s.Background(s.Palette.Surface), s.BorderWidth(1, 0, 0, 0), s.BorderColor(s.Palette.Border), s.FontSize(12))
	sidePanel  = s.Of(s.Width(340), s.Height(s.Fill), s.Background(s.Palette.Surface), s.BorderWidth(0, 1, 0, 0), s.BorderColor(s.Palette.Border))
	paneStyle  = s.Of(s.Padding(12), s.Gap(10))
	h2         = s.Of(s.FontSize(13), s.FontWeight(s.Bold))
	muted      = s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	rowStyle   = s.Of(s.Gap(8), s.Align(s.Center))
	cardStyle  = s.Of(s.Padding(8, 10), s.Gap(8), s.Radius(8), s.Align(s.Center), s.Background(s.Palette.Background))
	pillStyle  = s.Of(s.Padding(4, 10), s.Radius(12), s.FontWeight(s.Bold), s.FontSize(12), s.TextColor(s.Hex("#ffffff")))
	monoStyle  = s.Of(s.FontSize(12))
	labelStyle = s.Of(s.Width(96), s.FontSize(12), s.TextColor(s.Palette.TextMuted))
)

func inc(n int) int { return n + 1 }

// Root builds the window's view. It runs once; signals carry every change.
func (a *App) Root() {
	ws := a.WS
	c := ui.Current()
	set := ws.Settings()

	snap := ui.NewSignal(ws.Ctl.Snapshot())
	ver := ui.NewSignal(0)
	refresh := func() { ver.Update(inc) }
	fail := func(err error) {
		if err != nil {
			c.Toast(err.Error())
		}
	}
	ws.Ctl.Subscribe(func(sn grbl.Snapshot) { c.Post(func() { snap.Set(sn) }) })

	// --- serial ports, refreshed every 1.5 s so plugging in shows up live
	listPorts := func() string {
		ports, _ := a.PortList()
		return strings.Join(ports, "\n")
	}
	ports := ui.NewSignal(listPorts())
	go func() {
		t := time.NewTicker(1500 * time.Millisecond)
		defer t.Stop()
		for range t.C {
			joined := listPorts()
			c.Post(func() { ports.Set(joined) })
		}
	}()
	portOptions := func() []string {
		v := ports.Get()
		if v == "" {
			return nil
		}
		return strings.Split(v, "\n")
	}
	port := ui.NewSignal(set.Port)
	baud := ui.NewSignal(strconv.Itoa(set.Baud))
	ui.Effect(func() {
		opts := portOptions()
		cur := port.Get()
		if len(opts) > 0 && !contains(opts, cur) {
			port.Set(opts[0])
		}
	})

	// --- settings signals (page, optimisation, pen)
	pageName := ui.NewSignal(set.PageName)
	landscape := ui.NewSignal(set.Landscape)
	margin := ui.NewSignal(set.Margin)
	fit := ui.NewSignal(set.ScaleUp)
	centre := ui.NewSignal(set.Centre)
	simplify := ui.NewSignal(set.Optimize.Simplify)
	join := ui.NewSignal(set.Optimize.JoinTol)
	reorder := ui.NewSignal(set.Optimize.Reorder)
	reverse := ui.NewSignal(set.Optimize.AllowReverse)
	penUp := ui.NewSignal(set.Gcode.PenUp)
	penDown := ui.NewSignal(set.Gcode.PenDown)
	drawFeed := ui.NewSignal(set.Gcode.DrawFeed)
	travelFeed := ui.NewSignal(set.Gcode.TravelFeed)
	dwellDown := ui.NewSignal(set.Gcode.DwellDown)
	dwellUp := ui.NewSignal(set.Gcode.DwellUp)
	pausePer := ui.NewSignal(set.Gcode.PausePerLayer)
	jogStep := ui.NewSignal(strconv.FormatFloat(set.JogStep, 'f', -1, 64))
	jogFeed := ui.NewSignal(set.JogFeed)

	ui.Effect(func() {
		n := ws.Settings()
		n.PageName, n.Landscape, n.Margin = pageName.Get(), landscape.Get(), margin.Get()
		n.ScaleUp, n.Centre = fit.Get(), centre.Get()
		n.Optimize.Simplify, n.Optimize.JoinTol = simplify.Get(), join.Get()
		n.Optimize.Reorder, n.Optimize.AllowReverse = reorder.Get(), reverse.Get()
		n.Gcode.PenUp, n.Gcode.PenDown = penUp.Get(), penDown.Get()
		n.Gcode.DrawFeed, n.Gcode.TravelFeed = drawFeed.Get(), travelFeed.Get()
		n.Gcode.DwellDown, n.Gcode.DwellUp, n.Gcode.PausePerLayer = dwellDown.Get(), dwellUp.Get(), pausePer.Get()
		n.JogFeed = jogFeed.Get()
		if v, err := strconv.ParseFloat(jogStep.Get(), 64); err == nil {
			n.JogStep = v
		}
		if reflect.DeepEqual(n, ws.Settings()) {
			return
		}
		fail(ws.SetSettings(n))
		refresh()
	})

	// --- drawing canvases
	cvDraw, cvSim := &canvas{}, &canvas{}
	showTravel := ui.NewSignal(true)
	var drawEl, simEl ui.Element
	ui.Effect(func() {
		ver.Get()
		b := ws.Build()
		cvDraw.set(b.Program, b.Page)
		cvSim.set(b.Program, b.Page)
		drawEl.Repaint()
		simEl.Repaint()
	})
	ui.Effect(func() {
		snap.Get()
		showTravel.Get()
		drawEl.Repaint()
	})

	// --- simulator
	seek := ui.NewSignal(0.0)
	speed := ui.NewSignal(20.0)
	var loop *ui.FrameLoop
	loop = ui.OnFrame(func(f ui.Frame) bool {
		sm := ws.Sim()
		sm.SetSpeed(speed.Peek())
		sm.Advance(f.Delta)
		seek.Set(sm.Progress())
		simEl.Repaint()
		return sm.Playing()
	})
	loop.Stop()
	ui.Effect(func() {
		v := seek.Get()
		sm := ws.Sim()
		if math.Abs(v-sm.Progress()) > 1e-4 {
			sm.Seek(v)
			simEl.Repaint()
		}
	})
	ui.Effect(func() { ver.Get(); seek.Set(0); ws.Sim().Reset() })

	// --- resumable job
	resumeText := ui.NewSignal("")
	ui.Effect(func() {
		ver.Get()
		st := snap.Get().Job.State
		if st == grbl.JobRunning || st == grbl.JobPaused {
			resumeText.Set("")
			return
		}
		if j, ok := ws.FindResumable(); ok {
			resumeText.Set(fmt.Sprintf("%s: %d%%", j.Name, 100*j.Acked/max(j.Total, 1)))
		} else {
			resumeText.Set("")
		}
	})

	jogKey := func(dx, dy float64, mods ui.Modifiers) {
		sn := snap.Peek()
		if sn.Conn != grbl.Connected || sn.Job.Active() {
			return
		}
		step, _ := strconv.ParseFloat(jogStep.Peek(), 64)
		if mods&ui.Shift != 0 {
			step *= 10
		}
		fail(ws.Ctl.Jog(dx*step, dy*step, jogFeed.Peek()))
	}
	for _, m := range []ui.Modifiers{ui.Alt, ui.Alt | ui.Shift} {
		m := m
		ui.Shortcut(m, ui.KeyLeft, func() { jogKey(-1, 0, m) })
		ui.Shortcut(m, ui.KeyRight, func() { jogKey(1, 0, m) })
		ui.Shortcut(m, ui.KeyUp, func() { jogKey(0, 1, m) })
		ui.Shortcut(m, ui.KeyDown, func() { jogKey(0, -1, m) })
	}

	connected := func() bool { return snap.Get().Conn == grbl.Connected }
	jobActive := func() bool { return snap.Get().Job.Active() }

	tabLeft, tabCenter := ui.NewSignal(0), ui.NewSignal(0)

	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		// ------------------------------------------------------------ top bar
		ui.Row().Style(barStyle).Children(func() {
			ui.Show(func() bool { return snap.Get().Conn == grbl.Connected },
				func() { pill("● Connected", s.Palette.Success) },
				func() {
					ui.Show(func() bool { return snap.Get().Conn == grbl.Connecting },
						func() { pill("● Connecting…", s.Palette.Warning) },
						func() { pill("● Disconnected", s.Palette.Danger) })
				})
			ui.Select(port, portOptions).Label("Serial port").Style(s.Width(200))
			ui.Select(baud, []string{"115200", "250000", "57600", "38400", "9600"}).Label("Baud rate").Style(s.Width(100))
			ui.Show(func() bool { return snap.Get().Conn == grbl.Disconnected },
				func() {
					ui.PrimaryButton("Connect").Label("Connect").Disabled(func() bool { return port.Get() == "" }).OnClick(func() {
						b, _ := strconv.Atoi(baud.Peek())
						name := port.Peek()
						n := ws.Settings()
						n.Port, n.Baud = name, b
						_ = ws.SetSettings(n)
						go func() {
							if err := ws.Ctl.Connect(name, b); err != nil {
								c.Post(func() { fail(err) })
							}
						}()
					})
				},
				func() { ui.Button("Disconnect").Label("Disconnect").OnClick(ws.Ctl.Disconnect) })
			ui.Spacer()
			ui.Show(func() bool { return resumeText.Get() != "" && connected() && !jobActive() },
				func() {
					ui.Button(func() string { return "Resume " + resumeText.Get() }).Label("Resume unfinished job").OnClick(func() {
						if j, ok := ws.FindResumable(); ok {
							fail(ws.ResumePlot(j))
						}
					})
				})
			ui.PrimaryButton("Plot").Label("Plot").Disabled(func() bool {
				sn := snap.Get()
				ver.Get()
				return sn.Conn != grbl.Connected || sn.Job.Active() || len(ws.Build().GCode) == 0
			}).OnClick(func() { fail(ws.StartPlot()); refresh() })
			ui.Show(func() bool { return snap.Get().Job.State == grbl.JobPaused },
				func() { ui.PrimaryButton("Continue").Label("Continue").OnClick(func() { fail(ws.Continue()) }) },
				func() {
					ui.Button("Pause").Label("Pause").Disabled(func() bool { return snap.Get().Job.State != grbl.JobRunning }).OnClick(func() { fail(ws.Pause()) })
				})
			ui.Button("Stop").Label("Stop").Disabled(func() bool { return !jobActive() }).OnClick(func() { fail(ws.Stop()) })
		})

		ui.Row().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			// -------------------------------------------------- left side panel
			ui.Column().Style(sidePanel).Children(func() {
				ui.Tabs(tabLeft, "Design", "Machine", "Library", "Settings").Style(s.Padding(4, 8))
				ui.ScrollView().Style(s.Grow(1)).Children(func() {
					ui.TabPanels(tabLeft,
						func() { designPane(a, c, ver, refresh, fail, pageName, landscape, margin, fit, centre) },
						func() {
							machinePane(a, snap, fail, ver, jogStep, jogFeed, penUp, penDown, drawFeed, travelFeed, dwellDown, dwellUp, pausePer)
						},
						func() { libraryPane(a, ver, refresh, fail) },
						func() { settingsPane(simplify, join, reorder, reverse, ws) },
					)
				})
			})
			// -------------------------------------------------------- centre
			ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Row().Style(s.Padding(4, 8), s.Gap(12), s.Align(s.Center)).Children(func() {
					ui.Tabs(tabCenter, "Drawing", "Simulator", "G-code", "Console")
					ui.Spacer()
					ui.Switch(showTravel, "Show pen-up travel")
				})
				ui.TabPanels(tabCenter,
					func() {
						ui.Box().Ref(&drawEl).Style(s.Grow(1), s.Background(s.Palette.Background)).Label("Plotter drawing").Draw(func(p *ui.Painter, r ui.Rect) {
							sn := snap.Peek()
							line := ws.Progress(sn).Line
							var head *geom.Point
							if sn.Conn == grbl.Connected {
								pt := sn.WPos
								head = &pt
							}
							cvDraw.paint(p, r, showTravel.Peek(), cvDraw.segsBefore(line), head, nil)
						})
					},
					func() {
						ui.Column().Style(s.Grow(1)).Children(func() {
							ui.Box().Ref(&simEl).Style(s.Grow(1), s.Background(s.Palette.Background)).Label("Plotter simulator").Draw(func(p *ui.Painter, r ui.Rect) {
								v := ws.Sim().View()
								pos := v.Pos
								from := v.From
								var part *geom.Point
								if v.Current >= 0 && v.PenDown {
									part = &from
								}
								cvSim.paint(p, r, showTravel.Peek(), v.Done, &pos, part)
							})
							ui.Row().Style(s.Padding(8, 12), s.Gap(10), s.Align(s.Center)).Children(func() {
								ui.Button("▶ Play").Label("Play simulation").OnClick(func() { ws.Sim().Play(); loop.Start() })
								ui.Button("❚❚ Pause").Label("Pause simulation").OnClick(func() { ws.Sim().Pause() })
								ui.Button("⟲ Restart").Label("Restart simulation").OnClick(func() {
									ws.Sim().Reset()
									seek.Set(0)
									simEl.Repaint()
								})
								ui.Slider(seek, 0, 1).Label("Position").Style(s.Grow(1))
								ui.Text(func() string {
									sm := ws.Sim()
									seek.Get()
									return fmt.Sprintf("%s / %s", clock(sm.Time()), clock(sm.Total()))
								}).Style(monoStyle)
								ui.Text("Speed").Style(muted)
								ui.Slider(speed, 1, 200).Label("Simulation speed").Style(s.Width(140))
								ui.Textf("%.0f×", speed).Style(monoStyle)
							})
						})
					},
					func() { gcodeView(ws, ver, snap, fail, refresh) },
					func() { consoleView(ws, snap, fail) },
				)
			})
		})

		// ----------------------------------------------------------- status bar
		ui.Row().Style(statusBar).Children(func() {
			ui.Text(func() string {
				sn := snap.Get()
				if sn.Conn != grbl.Connected {
					return string(grbl.StateDisconnected)
				}
				if sn.Alarm != "" {
					return sn.Alarm
				}
				return string(sn.Status.State)
			}).Style(h2)
			ui.Text(func() string {
				w := snap.Get().WPos
				return fmt.Sprintf("X %.2f  Y %.2f mm", w.X, w.Y)
			}).Style(monoStyle)
			ui.Spacer()
			ui.Text(func() string {
				sn, _ := snap.Get(), ver.Get()
				p := ws.Progress(sn)
				b := ws.Build()
				if b.Program == nil || len(b.GCode) == 0 {
					return "no drawing"
				}
				est := clock(b.Program.Stats.Seconds)
				if sn.Job.State == grbl.JobRunning || sn.Job.State == grbl.JobPaused {
					left := b.Program.Stats.Seconds * (1 - float64(p.Line)/float64(max(p.Total, 1)))
					return fmt.Sprintf("%s · line %d / %d (%d%%) · %s elapsed · ≈ %s left", sn.Job.State, p.Line, p.Total, 100*p.Line/max(p.Total, 1), clock(p.Elapsed.Seconds()), clock(left))
				}
				if sn.Job.State == grbl.JobFailed {
					return "Failed: " + sn.Job.Err
				}
				return fmt.Sprintf("%d strokes · %.0f mm drawn · %.0f mm travel · ≈ %s", b.Program.Stats.Strokes, b.Program.Stats.DrawLen, b.Program.Stats.TravelLen, est)
			}).Style(monoStyle)
			ui.ProgressBar(func() float64 {
				sn := snap.Get()
				p := ws.Progress(sn)
				return float64(p.Line) / float64(max(p.Total, 1))
			}).Label("Plot progress").Style(s.Width(160))
		})
	})
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func clock(sec float64) string {
	if sec < 0 || math.IsNaN(sec) {
		sec = 0
	}
	d := int(sec + 0.5)
	if d >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", d/3600, d/60%60, d%60)
	}
	return fmt.Sprintf("%d:%02d", d/60, d%60)
}

func pill(text string, bg s.Color) {
	ui.Text(text).Style(pillStyle, s.Background(bg)).Label(text)
}

func labelled(label string, build func()) {
	ui.Row().Style(rowStyle).Children(func() {
		ui.Text(label).Style(labelStyle)
		build()
	})
}

// ------------------------------------------------------------------- Design

func designPane(a *App, c *ui.Context, ver *ui.Signal[int], refresh func(), fail func(error),
	pageName *ui.Signal[string], landscape *ui.Signal[bool], margin *ui.Signal[float64], fit, centre *ui.Signal[bool]) {
	ws := a.WS
	kinds := generative.Kinds()
	genKind := ui.NewSignal(kinds[0])
	seed := ui.NewSignal(1.0)
	var names [4]*ui.Signal[string]
	var vals [4]*ui.Signal[float64]
	for i := range names {
		names[i], vals[i] = ui.NewSignal(""), ui.NewSignal(0.0)
	}
	ui.Effect(func() {
		d := generative.Defaults(generative.Kind(genKind.Get()))
		keys := make([]string, 0, len(d))
		for k := range d {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for i := range names {
			if i < len(keys) {
				names[i].Set(keys[i])
				vals[i].Set(d[keys[i]])
			} else {
				names[i].Set("")
			}
		}
	})
	rasterMode := ui.NewSignal(raster.Modes()[0])
	spacing := ui.NewSignal(1.5)

	ui.Column().Style(paneStyle).Children(func() {
		ui.Text("Import").Style(h2)
		ui.Row().Style(rowStyle).Children(func() {
			ui.Button("SVG…").Label("Import SVG").OnClick(func() {
				data, name, ok := pickFile("Import SVG", "SVG", "svg")
				if ok {
					fail(ws.ImportSVG(name, data))
					refresh()
					for _, w := range ws.Warnings() {
						c.Toast(w)
					}
				}
			})
			ui.Button("Photo…").Label("Import photo").OnClick(func() {
				data, name, ok := pickFile("Import photo", "Images", "png", "jpg", "jpeg")
				if ok {
					fail(ws.ImportImage(name, data, raster.Mode(rasterMode.Peek()), spacing.Peek()))
					refresh()
				}
			})
			ui.Button("G-code…").Label("Open G-code").OnClick(func() {
				data, name, ok := pickFile("Open G-code", "G-code", "gcode", "nc", "ngc", "gc", "txt")
				if ok {
					fail(ws.LoadGCode(name, string(data)))
					refresh()
				}
			})
		})
		labelled("Photo style", func() { ui.Select(rasterMode, raster.Modes()).Label("Photo style").Style(s.Width(150)) })
		labelled("Line spacing", func() { ui.NumberInput(spacing, 0.4, 10, 0.1).Label("Line spacing mm").Style(s.Width(110)) })

		ui.Divider()
		ui.Text("Generate").Style(h2)
		labelled("Pattern", func() { ui.Select(genKind, kinds).Label("Pattern").Style(s.Width(170)) })
		for i := range names {
			i := i
			ui.Show(func() bool { return names[i].Get() != "" }, func() {
				labelled("", func() {
					ui.Text(names[i]).Style(labelStyle)
					ui.NumberInput(vals[i], -1e6, 1e6, 0.5).Label("Parameter").Style(s.Width(110))
				})
			})
		}
		labelled("Seed", func() { ui.NumberInput(seed, 0, 1e9, 1).Label("Seed").Style(s.Width(110)) })
		ui.PrimaryButton("Generate").Label("Generate").OnClick(func() {
			p := generative.Params{}
			for i := range names {
				if n := names[i].Peek(); n != "" {
					p[n] = vals[i].Peek()
				}
			}
			fail(ws.Generate(generative.Kind(genKind.Peek()), p, int64(seed.Peek())))
			refresh()
		})

		ui.Divider()
		ui.Text("Page").Style(h2)
		labelled("Paper", func() { ui.Select(pageName, page.Names()).Label("Paper size").Style(s.Width(150)) })
		ui.Switch(landscape, "Landscape")
		labelled("Margin (mm)", func() { ui.NumberInput(margin, 0, 50, 1).Label("Margin").Style(s.Width(110)) })
		ui.Switch(fit, "Scale artwork to fit the page")
		ui.Switch(centre, "Centre on the page")

		ui.Divider()
		ui.Text("Transform").Style(h2)
		ui.Row().Style(rowStyle).Children(func() {
			ui.Button("Rotate 90°").Label("Rotate 90 degrees").OnClick(func() { fail(ws.Transform(workspace.Rotate90)); refresh() })
			ui.Button("Mirror ↔").Label("Mirror horizontally").OnClick(func() { fail(ws.Transform(workspace.FlipH)); refresh() })
			ui.Button("Mirror ↕").Label("Mirror vertically").OnClick(func() { fail(ws.Transform(workspace.FlipV)); refresh() })
		})

		ui.Divider()
		ui.Text("Layers (one pen each)").Style(h2)
		ui.For(func() []layerRow {
			ver.Get()
			ls := ws.Layers()
			out := make([]layerRow, len(ls))
			for i, l := range ls {
				out[i] = layerRow{i, l.Name, l.Visible, l.Pen, len(l.Paths)}
			}
			return out
		}, func(l layerRow) string { return fmt.Sprintf("%d/%s", l.I, l.Name) }, func(l layerRow) {
			vis, pen := ui.NewSignal(l.Visible), ui.NewSignal(float64(l.Pen))
			ui.Effect(func() {
				v, p := vis.Get(), int(pen.Get())
				cur := ws.Layers()
				if l.I >= len(cur) || (cur[l.I].Visible == v && cur[l.I].Pen == p) {
					return
				}
				fail(ws.SetLayer(l.I, v, p))
				refresh()
			})
			ui.Row().Style(cardStyle).Children(func() {
				ui.Checkbox(vis, "").Label("Show layer " + l.Name)
				ui.Text(fmt.Sprintf("%s · %d strokes", l.Name, l.N)).Style(s.Grow(1), s.FontSize(12), s.NoWrap(true))
				ui.Text("Pen").Style(muted)
				ui.NumberInput(pen, 1, 16, 1).Label("Pen number").Style(s.Width(70))
			})
		})

		ui.Divider()
		ui.Row().Style(rowStyle).Children(func() {
			ui.Button("Save to library").Label("Save to library").OnClick(func() {
				_, err := ws.SaveDrawing()
				fail(err)
				if err == nil {
					c.Toast("Saved")
				}
				refresh()
			})
			ui.Button("Export G-code…").Label("Export G-code").OnClick(func() {
				path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Title: "Export G-code", DefaultPath: "drawing.gcode",
					Filters: []mygo.FileFilter{{Name: "G-code", Extensions: []string{"gcode", "nc"}}}})
				if err == nil && path != "" {
					fail(ws.ExportGCode(path))
				}
			})
		})
	})
}

type layerRow struct {
	I       int
	Name    string
	Visible bool
	Pen     int
	N       int
}

// -------------------------------------------------------------------- Machine

func machinePane(a *App, snap *ui.Signal[grbl.Snapshot], fail func(error), ver *ui.Signal[int],
	jogStep *ui.Signal[string], jogFeed *ui.Signal[float64], penUp, penDown *ui.Signal[string],
	drawFeed, travelFeed, dwellDown, dwellUp *ui.Signal[float64], pausePer *ui.Signal[bool]) {
	ws := a.WS
	idle := func() bool {
		sn := snap.Get()
		return sn.Conn == grbl.Connected && !sn.Job.Active()
	}
	jog := func(dx, dy float64) {
		step, _ := strconv.ParseFloat(jogStep.Peek(), 64)
		fail(ws.Ctl.Jog(dx*step, dy*step, jogFeed.Peek()))
	}
	arrow := func(label, desc string, dx, dy float64) {
		ui.Button(label).Label(desc).Style(s.Width(48), s.Height(40)).Disabled(func() bool { return !idle() }).OnClick(func() { jog(dx, dy) })
	}
	ui.Column().Style(paneStyle).Children(func() {
		ui.Text("Jog").Style(h2)
		ui.Column().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
			arrow("↑", "Jog up", 0, 1)
			ui.Row().Style(s.Gap(4)).Children(func() {
				arrow("←", "Jog left", -1, 0)
				ui.Button("⌂").Label("Go to origin").Style(s.Width(48), s.Height(40)).Disabled(func() bool { return !idle() }).OnClick(func() {
					fail(ws.Ctl.Send("M5"))
					fail(ws.Ctl.Send(fmt.Sprintf("G90 G1 X0 Y0 F%.0f", ws.Settings().Gcode.TravelFeed)))
				})
				arrow("→", "Jog right", 1, 0)
			})
			arrow("↓", "Jog down", 0, -1)
		})
		labelled("Step (mm)", func() { ui.Select(jogStep, []string{"0.1", "1", "10", "50"}).Label("Jog step").Style(s.Width(100)) })
		labelled("Feed (mm/min)", func() { ui.NumberInput(jogFeed, 100, 10000, 100).Label("Jog feed").Style(s.Width(110)) })
		ui.Row().Style(rowStyle).Children(func() {
			ui.Button("Set home here").Label("Set home").Disabled(func() bool { return !idle() }).OnClick(func() { fail(ws.Ctl.SetHome()) })
			ui.Button("Unlock").Label("Unlock").Disabled(func() bool { return !idle() }).OnClick(func() { fail(ws.Ctl.Unlock()) })
			ui.Button("Reset").Label("Soft reset").Disabled(func() bool { return snap.Get().Conn != grbl.Connected }).OnClick(func() { fail(ws.Ctl.SoftReset()) })
		})

		ui.Row().Style(rowStyle).Children(func() {
			ui.Button("Outline").Label("Outline drawing").Disabled(func() bool { return !idle() }).OnClick(func() { fail(ws.Outline()) })
			ui.Text("traces the drawing's box with the pen up").Style(muted)
		})
		ui.Text("Feed override").Style(h2)
		ui.Row().Style(rowStyle).Children(func() {
			conn := func() bool { return snap.Get().Conn != grbl.Connected }
			ui.Button("−10%").Label("Feed minus 10 percent").Disabled(conn).OnClick(func() { fail(ws.Ctl.Override(grbl.OverrideFeedMinus)) })
			ui.Button("100%").Label("Feed 100 percent").Disabled(conn).OnClick(func() { fail(ws.Ctl.Override(grbl.OverrideFeedReset)) })
			ui.Button("+10%").Label("Feed plus 10 percent").Disabled(conn).OnClick(func() { fail(ws.Ctl.Override(grbl.OverrideFeedPlus)) })
		})

		ui.Divider()
		ui.Text("Pen").Style(h2)
		ui.Row().Style(rowStyle).Children(func() {
			ui.Button("Pen up").Label("Pen up").Disabled(func() bool { return !idle() }).OnClick(func() { fail(ws.Ctl.Send(penUp.Peek())) })
			ui.Button("Pen down").Label("Pen down").Disabled(func() bool { return !idle() }).OnClick(func() { fail(ws.Ctl.Send(penDown.Peek())) })
		})
		labelled("Pen-up cmd", func() { ui.TextInput(penUp).Label("Pen up command").Style(s.Width(150)) })
		labelled("Pen-down cmd", func() { ui.TextInput(penDown).Label("Pen down command").Style(s.Width(150)) })
		labelled("Draw (mm/min)", func() { ui.NumberInput(drawFeed, 50, 10000, 50).Label("Draw speed").Style(s.Width(110)) })
		labelled("Travel (mm/min)", func() { ui.NumberInput(travelFeed, 100, 20000, 100).Label("Travel speed").Style(s.Width(110)) })
		labelled("Wait down (s)", func() { ui.NumberInput(dwellDown, 0, 5, 0.05).Label("Wait after pen down").Style(s.Width(110)) })
		labelled("Wait up (s)", func() { ui.NumberInput(dwellUp, 0, 5, 0.05).Label("Wait after pen up").Style(s.Width(110)) })
		ui.Switch(pausePer, "Pause between layers to change pen")

		ui.Divider()
		ui.Text("Macros").Style(h2)
		ui.For(func() []store.Macro { ver.Get(); m, _ := ws.Store.ListMacros(); return m },
			func(m store.Macro) int64 { return m.ID }, func(m store.Macro) {
				ui.Row().Style(cardStyle).Children(func() {
					ui.Text(m.Name).Style(s.Grow(1))
					ui.Button("Run").Label("Run macro " + m.Name).Disabled(func() bool { return !idle() }).OnClick(func() { fail(ws.RunMacro(m)) })
					ui.Button("✕").Label("Delete macro " + m.Name).OnClick(func() { fail(ws.Store.DeleteMacro(m.ID)); ver.Update(inc) })
				})
			})
		macroName, macroBody := ui.NewSignal(""), ui.NewSignal("")
		ui.TextInput(macroName).Placeholder("New macro name").Label("Macro name")
		ui.TextArea(macroBody).Placeholder("G-code lines, one per line").Label("Macro body").Style(s.MinHeight(70))
		ui.Button("Save macro").Label("Save macro").OnClick(func() {
			m := store.Macro{Name: strings.TrimSpace(macroName.Peek()), Body: macroBody.Peek(), Sort: 100}
			if err := ws.Store.SaveMacro(&m); err != nil {
				fail(err)
				return
			}
			macroName.Set("")
			macroBody.Set("")
			ver.Update(inc)
		})
	})
}

// -------------------------------------------------------------------- Library

func libraryPane(a *App, ver *ui.Signal[int], refresh func(), fail func(error)) {
	ws := a.WS
	ui.Column().Style(paneStyle).Children(func() {
		ui.Text("Saved drawings").Style(h2)
		ui.For(func() []store.Drawing { ver.Get(); d, _ := ws.Store.ListDrawings(); return d },
			func(d store.Drawing) int64 { return d.ID }, func(d store.Drawing) {
				ui.Row().Style(cardStyle).Children(func() {
					ui.Column().Style(s.Grow(1)).Children(func() {
						ui.Text(d.Name).Style(s.NoWrap(true))
						ui.Text(d.Source + " · " + d.UpdatedAt.Format("2 Jan 15:04")).Style(muted)
					})
					ui.Button("Open").Label("Open " + d.Name).OnClick(func() { fail(ws.LoadDrawing(d.ID)); refresh() })
					ui.Button("✕").Label("Delete " + d.Name).OnClick(func() { fail(ws.Store.DeleteDrawing(d.ID)); refresh() })
				})
			})
		ui.Divider()
		ui.Text("Plot history").Style(h2)
		ui.For(func() []store.Job { ver.Get(); j, _ := ws.Store.ListJobs(30); return j },
			func(j store.Job) int64 { return j.ID }, func(j store.Job) {
				ui.Row().Style(cardStyle).Children(func() {
					ui.Column().Style(s.Grow(1)).Children(func() {
						ui.Text(j.Name).Style(s.NoWrap(true))
						ui.Text(fmt.Sprintf("%s · %d%% · %s", j.Status, 100*j.Acked/max(j.Total, 1), j.UpdatedAt.Format("2 Jan 15:04"))).Style(muted)
					})
					if j.Resumable() {
						ui.Button("Resume").Label("Resume " + j.Name).OnClick(func() {
							full, err := ws.Store.GetJob(j.ID)
							if err == nil {
								err = ws.ResumePlot(full)
							}
							fail(err)
							refresh()
						})
					}
					ui.Button("✕").Label("Delete job " + j.Name).OnClick(func() { fail(ws.Store.DeleteJob(j.ID)); refresh() })
				})
			})
	})
}

// ------------------------------------------------------------------- Settings

func settingsPane(simplify, join *ui.Signal[float64], reorder, reverse *ui.Signal[bool], ws *workspace.Workspace) {
	ui.Column().Style(paneStyle).Children(func() {
		ui.Text("Path optimisation").Style(h2)
		ui.Switch(reorder, "Reorder strokes (shortest pen-up travel)")
		ui.Switch(reverse, "Allow drawing strokes backwards")
		labelled("Simplify (mm)", func() { ui.NumberInput(simplify, 0, 2, 0.01).Label("Simplify tolerance").Style(s.Width(110)) })
		labelled("Join gap (mm)", func() { ui.NumberInput(join, 0, 5, 0.05).Label("Join tolerance").Style(s.Width(110)) })
		ui.Text("Pen, speed and page settings live in the Machine and Design tabs. Everything is saved automatically.").Style(muted)
		ui.Text("Default paper is A4 portrait. Default firmware profile: GRBL 1.1, servo pen on M3 S1000 / M5, 115200 baud.").Style(muted)
	})
}

// ---------------------------------------------------------- G-code and console

type gline struct {
	N    int
	Text string
}

func gcodeView(ws *workspace.Workspace, ver *ui.Signal[int], snap *ui.Signal[grbl.Snapshot], fail func(error), refresh func()) {
	sel := ui.NewSignal(0)
	ui.Column().Style(s.Grow(1)).Children(func() {
		ui.Row().Style(s.Padding(6, 12), s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Button(func() string {
				if n := sel.Get(); n > 0 {
					return fmt.Sprintf("Plot from line %d", n)
				}
				return "Select a line to plot from"
			}).Label("Plot from selected line").Disabled(func() bool {
				sn := snap.Get()
				return sel.Get() == 0 || sn.Conn != grbl.Connected || sn.Job.Active()
			}).OnClick(func() { fail(ws.StartPlotFrom(sel.Peek() - 1)); refresh() })
			ui.Text("Pen state and position are restored first.").Style(muted)
		})
		ui.List(func() []gline {
			ver.Get()
			lines := ws.Build().GCode
			out := make([]gline, len(lines))
			for i, l := range lines {
				out[i] = gline{i + 1, l}
			}
			return out
		}, func(g gline) int { return g.N }, func(g gline, r ui.ListRow) {
			ui.Row().Style(s.Gap(12), s.Padding(1, 12)).Children(func() {
				ui.Text(strconv.Itoa(g.N)).Style(s.Width(56), monoStyle, s.TextColor(s.Palette.TextMuted))
				ui.Text(g.Text).Style(monoStyle)
			})
		}).Select(sel).RowLabel(func(g gline) string { return fmt.Sprintf("line %d", g.N) }).Label("G-code").Style(s.Grow(1))
	})
}

type clineRow struct {
	N int
	grbl.ConsoleLine
}

func consoleView(ws *workspace.Workspace, snap *ui.Signal[grbl.Snapshot], fail func(error)) {
	cmd := ui.NewSignal("")
	ui.Column().Style(s.Grow(1)).Children(func() {
		ui.List(func() []clineRow {
			snap.Get()
			cl := ws.Ctl.Console()
			if len(cl) > 300 {
				cl = cl[len(cl)-300:]
			}
			out := make([]clineRow, len(cl))
			for i, l := range cl {
				out[i] = clineRow{i, l}
			}
			return out
		}, func(l clineRow) int { return l.N }, func(l clineRow, r ui.ListRow) {
			ui.Row().Style(s.Gap(10), s.Padding(1, 12)).Children(func() {
				ui.Text(l.At.Format("15:04:05")).Style(monoStyle, s.TextColor(s.Palette.TextMuted))
				ui.Text(l.Dir).Style(s.Width(32), monoStyle, s.FontWeight(s.Bold))
				ui.Text(l.Text).Style(monoStyle)
			})
		}).Label("Console").Style(s.Grow(1))
		send := func() {
			if line := strings.TrimSpace(cmd.Peek()); line != "" {
				fail(ws.Ctl.Send(line))
				cmd.Set("")
			}
		}
		ui.Row().Style(s.Padding(8, 12), s.Gap(8)).Children(func() {
			ui.TextInput(cmd).Placeholder("Send a command, e.g. $$ or G1 X10 Y10 F1000").OnSubmit(send).Label("Command").Style(s.Grow(1))
			ui.Button("Send").Label("Send command").OnClick(send)
		})
	})
}

// pickFile shows the native open dialog and reads the chosen file.
func pickFile(title, filterName string, exts ...string) (data []byte, name string, ok bool) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: title, Filters: []mygo.FileFilter{{Name: filterName, Extensions: exts}}})
	if err != nil || len(paths) == 0 {
		return nil, "", false
	}
	b, err := readFile(paths[0])
	if err != nil {
		mygo.Dialog.Error("Cannot open file", err.Error())
		return nil, "", false
	}
	return b, baseName(paths[0]), true
}
