package app

import (
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/mindsgn/lyplotter/internal/geom"
)

// Styles shared by the parts of the window.
var (
	rootStyle = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background))
	headStyle = s.Of(s.Width(s.Fill), s.Padding(10, 14), s.Gap(10), s.Align(s.Center),
		s.Background(s.Palette.Surface), s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border))
	bodyStyle   = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Gap(12), s.MinHeight(0), s.Align(s.Start))
	pageStyle   = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Gap(10), s.MinHeight(0), s.MinWidth(0))
	canvasStyle = s.Of(s.Grow(1), s.MinWidth(240), s.MinHeight(280), s.Height(s.Fill),
		s.Background(s.Palette.Background), s.Radius(8), s.BorderWidth(1), s.BorderColor(s.Palette.Border))
	sideStyle = s.Of(s.Width(320), s.Height(s.Fill), s.Gap(10), s.Padding(12),
		s.Background(s.Palette.Surface), s.Radius(8), s.BorderWidth(1), s.BorderColor(s.Palette.Border))
	cardStyle = s.Of(s.Width(s.Fill), s.Gap(8), s.Padding(12),
		s.Background(s.Palette.Surface), s.Radius(8), s.BorderWidth(1), s.BorderColor(s.Palette.Border))
	titleStyle = s.Of(s.FontSize(15), s.FontWeight(s.Bold))
	labelStyle = s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	monoStyle  = s.Of(s.Font("monospace"), s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	footStyle  = s.Of(s.Width(s.Fill), s.Padding(8, 14), s.Gap(10), s.Align(s.Center),
		s.Background(s.Palette.Surface), s.BorderWidth(1, 0, 0, 0), s.BorderColor(s.Palette.Border))
)

// View makes the window's interface. It runs once, as the window opens.
func (a *App) View() {
	c := ui.Current()
	a.mu.Lock()
	a.ctx = c
	a.mu.Unlock()

	// The simulator moves one step a frame while it plays.
	a.mu.Lock()
	a.loop = ui.OnFrame(func(f ui.Frame) bool { return a.stepSim(f.Delta) })
	a.mu.Unlock()

	a.refreshHistory()
	a.loadConsole()

	ui.Column().Style(rootStyle).Children(func() {
		a.header()
		ui.Tabs(a.tab, "Draw", "Simulate", "Machine", "Console", "Settings")
		ui.TabPanels(a.tab, a.drawPage, a.simPage, a.machinePage, a.consolePage, a.settingsPage)
		a.footer()
	})
}

// header is the top bar: the name, the connection, the port and the state.
func (a *App) header() {
	ui.Row().Style(headStyle).Children(func() {
		ui.Text("LY Plotter").Style(titleStyle)
		ui.Text("A4 pen plotter").Style(labelStyle)
		ui.Box().Style(s.Of(s.Grow(1)))
		ui.Badge(func() string {
			if a.conn.Get() {
				return "CONNECTED"
			}
			return "DISCONNECTED"
		}).Style(s.Dynamic(func() s.Attr {
			if a.conn.Get() {
				return s.Of(s.Background(s.Palette.Success), s.TextColor(s.Palette.Background))
			}
			return s.Of(s.Background(s.Palette.SurfacePressed), s.TextColor(s.Palette.TextMuted))
		}))
		ui.Text(func() string { return "state " + a.machState.Get() }).Style(labelStyle)
		ui.TextInput(a.port).Placeholder("port, e.g. /dev/tty.usbserial-1420").
			Label("Port").Style(s.Width(230))
		ui.TextInput(a.baudTxt).Label("Baud").Style(s.Width(74))
		ui.Button("Scan").OnClick(a.ScanPorts)
		ui.PrimaryButton(func() string {
			if a.conn.Get() {
				return "Disconnect"
			}
			return "Connect"
		}).OnClick(a.Connect)
	})
}

// footer shows the last message and the job state.
func (a *App) footer() {
	ui.Row().Style(footStyle).Children(func() {
		ui.Text(a.message).Style(s.Of(s.FontSize(12), s.Grow(1)))
		ui.Badge(a.jobStatus)
		ui.Box().Style(s.Width(180)).Children(func() {
			ui.ProgressBar(a.progress).Style(s.Width(180))
		})
	})
}

// drawPage is the artwork page: the drawing and what can be done with it.
func (a *App) drawPage() {
	ui.Row().Style(bodyStyle).Children(func() {
		canvas := ui.Box().Style(canvasStyle).Label("Drawing canvas")
		canvas.Draw(a.paintDraw)
		canvas.OnPointer(func(ev ui.PointerEvent) { a.dragCanvas(ev, canvas.Bounds()) })
		// A Draw function paints untracked, so the canvas asks for a new
		// frame whenever one of the values it paints changes.
		ui.Effect(func() {
			a.artwork.Get()
			a.plotted.Get()
			a.penAt.Get()
			a.penIsDown.Get()
			a.pageName.Get()
			a.marginTxt.Get()
			canvas.Repaint()
		})
		a.drawSide()
	})
}

// drawSide is the column of actions beside the drawing.
func (a *App) drawSide() {
	ui.Column().Style(sideStyle).Children(func() {
		ui.Text("Drawing").Style(titleStyle)
		ui.Text(a.artName).Style(s.Of(s.FontSize(12), s.FontWeight(s.Medium)))
		ui.Text(a.artInfo).Style(labelStyle)
		ui.Divider()
		ui.Text("SVG file path, or SVG text").Style(labelStyle)
		ui.TextInput(a.svgText).OnSubmit(a.importField).Placeholder("/path/to/drawing.svg").
			Label("SVG file")
		ui.Row().Style(s.Of(s.Gap(8), s.Wrap(true))).Children(func() {
			ui.PrimaryButton("Open SVG…").OnClick(a.OpenSVG)
			ui.Button("Import").OnClick(a.importField)
			ui.Button("Generate G-code").OnClick(a.Generate)
		})
		ui.Row().Style(s.Of(s.Gap(8), s.Align(s.Center))).Children(func() {
			ui.Text("Size").Style(labelStyle).Style(s.Width(32))
			ui.Slider(a.scalePct, 10, 200).Label("Drawing size").Style(s.Grow(1)).OnChange(a.Scale)
			ui.Text(func() string { return fmt.Sprintf("%.0f%%", a.scalePct.Get()) }).Style(labelStyle).Style(s.Width(42))
		})
		ui.Row().Style(s.Of(s.Gap(8), s.Wrap(true))).Children(func() {
			ui.Button("Save .gcode").OnClick(a.SaveGCode)
			ui.Button("Fit to page").OnClick(a.applyPage)
			ui.Button("Rotate 90°").OnClick(a.Rotate)
			ui.Button("Mirror").OnClick(a.Mirror)
		})
		ui.Divider()
		ui.Text(a.jobInfo).Style(monoStyle)
		ui.Text("Page").Style(labelStyle)
		ui.Select(a.pageName, geom.PageNames()).Style(s.Width(s.Fill))
		ui.Row().Style(s.Of(s.Gap(8), s.Align(s.Center))).Children(func() {
			ui.Text("Margin (mm)").Style(labelStyle).Style(s.Width(88))
			ui.TextInput(a.marginTxt).Label("Margin").Style(s.Width(70))
			ui.Button("Apply").OnClick(a.applyPage)
		})
		ui.Divider()
		ui.Text("The job").Style(titleStyle)
		ui.Row().Style(s.Of(s.Gap(8), s.Wrap(true))).Children(func() {
			ui.PrimaryButton("Plot").OnClick(a.Plot)
			ui.Button("Pause").OnClick(a.Pause)
			ui.Button("Continue").OnClick(a.Continue)
			ui.Button("Stop").OnClick(a.Stop)
			ui.Button("Go home").OnClick(a.GoHome)
		})
		ui.Text(func() string {
			return fmt.Sprintf("%.0f%% of the job", a.progress.Get())
		}).Style(labelStyle)
	})
}

// importField reads the SVG in the field: text when it holds SVG, a file path
// otherwise.
func (a *App) importField() { a.ImportText(a.svgText.Peek()) }

// applyPage fits the drawing to the chosen page again.
func (a *App) applyPage() {
	art := a.artwork.Peek()
	if art.Empty() {
		a.message.Set("Import an SVG first.")
		return
	}
	page := geom.PageSize(a.pageName.Peek())
	margin := floatSetting(a.marginTxt, 5)
	a.artwork.Set(art.FitPage(page, margin))
	a.resetView()
	a.updateArtInfo()
	a.message.Set(fmt.Sprintf("Fitted to %s with a %.0f mm margin.", a.pageName.Peek(), margin))
	a.SaveSettings()
}

// simPage shows the job being drawn, as the plotter will draw it.
func (a *App) simPage() {
	ui.Column().Style(bodyStyle).Children(func() {
		ui.Row().Style(s.Of(s.Gap(10), s.Align(s.Center))).Children(func() {
			ui.PrimaryButton(func() string {
				if a.simPlaying.Get() {
					return "Sim pause"
				}
				return "Sim play"
			}).OnClick(a.SimToggle)
			ui.Button("Sim restart").OnClick(a.SimRestart)
			ui.Text("Speed").Style(labelStyle)
			ui.Slider(a.simSpeed, 0.25, 20).Style(s.Width(220))
			ui.Text(func() string { return fmt.Sprintf("%.2f×", a.simSpeed.Get()) }).Style(labelStyle)
			ui.Box().Style(s.Of(s.Grow(1)))
			ui.Text(a.simClock).Style(monoStyle)
		})
		canvas := ui.Box().Style(s.Of(canvasStyle, s.Width(s.Fill)))
		canvas.Draw(a.paintSim)
		ui.Effect(func() {
			a.artwork.Get()
			a.simPlotted.Get()
			a.simPen.Get()
			a.simDown.Get()
			a.pageName.Get()
			a.marginTxt.Get()
			canvas.Repaint()
		})
		ui.ProgressBar(a.simProg).Style(s.Width(s.Fill))
		ui.Text("The faint lines are the whole job; the accent lines are what has been drawn.").
			Style(labelStyle)
	})
}

// machinePage has the jog pad, the pen tests and the console.
func (a *App) machinePage() {
	ui.Row().Style(bodyStyle).Children(func() {
		ui.Column().Style(s.Of(s.Width(320), s.Gap(10))).Children(func() {
			ui.Column().Style(cardStyle).Children(func() {
				ui.Text("Jog").Style(titleStyle)
				ui.Text("The pen lifts before each jog.").Style(labelStyle)
				for _, step := range []float64{1, 10, 50} {
					ui.Row().Style(s.Of(s.Gap(6))).Children(func() {
						ui.Text(fmt.Sprintf("%.0f mm", step)).Style(labelStyle).Style(s.Width(46))
						ui.Button("◀").Label(fmt.Sprintf("Jog left %.0f", step)).
							OnClick(func() { a.Jog(-step, 0) })
						ui.Button("▶").Label(fmt.Sprintf("Jog right %.0f", step)).
							OnClick(func() { a.Jog(step, 0) })
						ui.Button("▼").Label(fmt.Sprintf("Jog down %.0f", step)).
							OnClick(func() { a.Jog(0, -step) })
						ui.Button("▲").Label(fmt.Sprintf("Jog up %.0f", step)).
							OnClick(func() { a.Jog(0, step) })
					})
				}
			})
			ui.Column().Style(cardStyle).Children(func() {
				ui.Text("Origin and pen").Style(titleStyle)
				ui.Row().Style(s.Of(s.Gap(8), s.Wrap(true))).Children(func() {
					ui.PrimaryButton("Set zero").OnClick(a.SetZero)
					ui.Button("Go home").OnClick(a.GoHome)
					ui.Button("Pen up").OnClick(a.PenUp)
					ui.Button("Pen down").OnClick(a.PenDown)
				})
				ui.Text("Jog to the bottom-left corner of the paper, then press Set zero. Go home returns to X0 Y0.").
					Style(labelStyle)
			})
		})
		ui.Column().Style(s.Of(s.Grow(1), s.Gap(10), s.MinHeight(0))).Children(func() {
			ui.Column().Style(cardStyle).Children(func() {
				ui.Text("Position").Style(titleStyle)
				ui.Text(func() string {
					p := a.penAt.Get()
					return fmt.Sprintf("X %.2f mm   Y %.2f mm", p.X, p.Y)
				}).Style(s.Of(s.Font("monospace"), s.FontSize(13)))
				ui.Text(func() string {
					if a.penIsDown.Get() {
						return "pen down"
					}
					return "pen up"
				}).Style(labelStyle)
			})
			ui.Column().Style(s.Of(cardStyle, s.Grow(1), s.MinHeight(0))).Children(func() {
				ui.Text("Console").Style(titleStyle)
				ui.ScrollView().Style(s.Of(s.Grow(1), s.Height(160), s.MinHeight(80))).Children(func() {
					ui.Column().Style(s.Of(s.Gap(2))).Children(func() {
						ui.For(a.console, func(l consoleLine) int { return l.I }, func(l consoleLine) {
							ui.Text(l.Text).Style(monoStyle)
						})
					})
				})
				ui.Row().Style(s.Of(s.Gap(8))).Children(func() {
					ui.TextInput(a.lineInput).OnSubmit(a.SendLine).Placeholder("G-code to send, e.g. $$").
						Label("Command").Style(s.Grow(1))
					ui.Button("Send").OnClick(a.SendLine)
				})
			})
		})
	})
}

// consolePage shows the whole console log, kept in SQLite, with a field to
// send one command.
func (a *App) consolePage() {
	ui.Column().Style(bodyStyle).Children(func() {
		ui.Row().Style(s.Of(s.Gap(10), s.Align(s.Center))).Children(func() {
			ui.Text("Console log").Style(titleStyle)
			ui.Text("The last 1000 lines the app sent and got are kept.").Style(labelStyle)
			ui.Box().Style(s.Of(s.Grow(1)))
			ui.Button("Reload history").OnClick(a.loadConsole)
		})
		ui.Column().Style(s.Of(cardStyle, s.Grow(1), s.MinHeight(0))).Children(func() {
			ui.ScrollView().Style(s.Of(s.Grow(1), s.Height(s.Fill), s.MinHeight(120))).Children(func() {
				ui.Column().Style(s.Of(s.Gap(2))).Children(func() {
					ui.For(a.console, func(l consoleLine) int { return l.I }, func(l consoleLine) {
						ui.Text(l.Text).Style(monoStyle)
					})
				})
			})
			ui.Row().Style(s.Of(s.Gap(8))).Children(func() {
				ui.TextInput(a.lineInput).OnSubmit(a.SendLine).Placeholder("G-code to send, e.g. $$").
					Label("Command").Style(s.Grow(1))
				ui.Button("Send").OnClick(a.SendLine)
			})
		})
	})
}

// settingsPage has the machine and pen settings.
func (a *App) settingsPage() {
	ui.ScrollView().Style(bodyStyle).Children(func() {
		ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(12))).Children(func() {
			ui.Column().Style(cardStyle).Children(func() {
				ui.Text("Machine").Style(titleStyle)
				a.field("Serial port", func() {
					ui.TextInput(a.port).Label("Port").Style(s.Width(300))
				})
				a.field("Baud rate", func() {
					ui.TextInput(a.baudTxt).Label("Baud").Style(s.Width(120))
				})
				a.field("Paper", func() {
					ui.Select(a.pageName, geom.PageNames()).Style(s.Width(160))
				})
				a.field("Margin in millimetres", func() {
					ui.TextInput(a.marginTxt).Label("Margin").Style(s.Width(120))
				})
			})
			ui.Column().Style(cardStyle).Children(func() {
				ui.Text("Pen and speeds").Style(titleStyle)
				a.field("Pen down command", func() {
					ui.TextInput(a.penDownTxt).Label("Pen down").Style(s.Width(160))
				})
				a.field("Pen up command", func() {
					ui.TextInput(a.penUpTxt).Label("Pen up").Style(s.Width(160))
				})
				a.field("Drawing speed (mm/min)", func() {
					ui.TextInput(a.feedTxt).Label("Draw feed").Style(s.Width(120))
				})
				a.field("Travel speed (mm/min)", func() {
					ui.TextInput(a.travelTxt).Label("Travel feed").Style(s.Width(120))
				})
			})
			ui.Column().Style(cardStyle).Children(func() {
				ui.Text("Path optimization").Style(titleStyle)
				ui.Checkbox(a.reorderOn, "Sort strokes by distance (less air travel)")
				ui.Checkbox(a.joinOn, "Join strokes that meet")
				ui.Checkbox(a.simpleOn, "Simplify dense point chains")
			})
			ui.Row().Style(s.Of(s.Gap(8))).Children(func() {
				ui.PrimaryButton("Save settings").OnClick(a.SaveSettings)
				ui.Button("Apply page").OnClick(a.applyPage)
				ui.Button("Scan ports").OnClick(a.ScanPorts)
			})
			ui.Text("Settings are kept in SQLite in " + StorePath() + ".").Style(labelStyle)
		})
	})
}

// field puts a label above a control.
func (a *App) field(label string, make func()) {
	ui.Column().Style(s.Of(s.Gap(3))).Children(func() {
		ui.Text(label).Style(labelStyle)
		make()
	})
}

// clockText formats the simulator's time, for the window.
func clockText(elapsed, total time.Duration) string {
	return fmt.Sprintf("%s / %s", elapsed, total)
}
