package main

import (
	"log"
	"os"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/mindsgn/lyplotter/internal/app"
	"github.com/mindsgn/lyplotter/internal/grbl"
	"github.com/mindsgn/lyplotter/internal/machine"
	"github.com/mindsgn/lyplotter/internal/store"
	"github.com/mindsgn/lyplotter/internal/virtual"
)

func main() {
	st, err := store.Open(app.StorePath())
	if err != nil {
		log.Fatalf("cannot open the database: %v", err)
	}
	defer st.Close()

	a := app.New(st, newMachine())
	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{
			Title:     "LY Plotter",
			Width:     1180,
			Height:    820,
			MinWidth:  900,
			MinHeight: 620,
			// Opens where the user left it last time.
			StateKey: "main",
			Content:  ui.View(a.View),
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

// newMachine returns the plotter manager. With LYPLOTTER_VIRTUAL=1 it drives a
// virtual plotter that answers like GRBL, so the app can be tried with no
// hardware.
func newMachine() *machine.Manager {
	if os.Getenv("LYPLOTTER_VIRTUAL") == "1" {
		vp := virtual.New()
		vp.SetDelay(2 * 1000 * 1000) // two milliseconds a line: a readable plot
		return machine.NewWith(func(string, int) (grbl.Port, error) { return vp, nil })
	}
	return machine.New()
}
