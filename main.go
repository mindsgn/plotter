// Command plotter is a pen plotter controller and simulator for GRBL machines
// such as the LY Drawbot, built with MyGo native UI and SQLite.
package main

import (
	"log"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/mindsgn/plotter/internal/grbl"
	"github.com/mindsgn/plotter/internal/grbl/fakegrbl"
	"github.com/mindsgn/plotter/internal/serialport"
	"github.com/mindsgn/plotter/internal/store"
	"github.com/mindsgn/plotter/internal/view"
	"github.com/mindsgn/plotter/internal/workspace"
)

// demoPort is a simulated GRBL plotter, so the whole app can be tried without
// hardware. It is listed next to the real serial ports.
const demoPort = "Demo plotter (simulated)"

func main() {
	hub := fakegrbl.NewHub()
	hub.Add(demoPort, fakegrbl.NewDevice(fakegrbl.Options{Speedup: 8, StartupDelay: 300_000_000}))

	list := func() ([]string, error) {
		names, _ := hub.List()
		real, err := serialport.List()
		if err != nil {
			real = nil
		}
		return append(names, real...), nil
	}
	open := func(name string, baud int) (grbl.Port, error) {
		if name == demoPort {
			return hub.Open(name, baud)
		}
		return serialport.Open(name, baud)
	}

	var ws *workspace.Workspace
	mygo.App.WhenReady(func() {
		dir, err := mygo.App.Path(mygo.PathUserData)
		if err != nil {
			log.Fatal(err)
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			log.Fatal(err)
		}
		st, err := store.Open(filepath.Join(dir, "plotter.db"))
		if err != nil {
			log.Fatal(err)
		}
		ws, err = workspace.New(workspace.Config{Store: st, List: list, Open: open})
		if err != nil {
			log.Fatal(err)
		}
		app := &view.App{WS: ws, PortList: list}
		mygo.NewWindow(mygo.WindowOptions{
			Title:     "LY Plotter",
			Width:     1360,
			Height:    860,
			MinWidth:  980,
			MinHeight: 620,
			Content:   ui.View(app.Root),
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
	if ws != nil {
		ws.Close()
		ws.Store.Close()
	}
}
