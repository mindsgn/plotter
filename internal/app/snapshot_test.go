package app

// TestSnapshot writes pictures of the window for a visual check. It is skipped
// unless LYPLOTTER_SNAPSHOT is set, so CI does not need the files.

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestSnapshot(t *testing.T) {
	dir := os.Getenv("LYPLOTTER_SNAPSHOT")
	if dir == "" {
		t.Skip("set LYPLOTTER_SNAPSHOT=/tmp/shots to write the pictures")
	}
	a, _ := newTestApp(t)
	a.ImportSVG(writeSVG(t))
	a.Generate()
	a.port.Set("/dev/ttyUSB0")
	a.conn.Set(false)
	a.machState.Set("Idle")

	save := func(name string, img interface{ Bounds() interface{ Dx() int } }) {}
	_ = save

	write := func(name string) {
		t.Helper()
		img := ui.Render(a.View, 1180, 820, 1)
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}

	write("draw.png")

	// The simulator page, part way through the job.
	a.tab.Set(1)
	a.simSpeed.Set(5)
	a.SimPlay()
	a.simPlaying.Set(true)
	a.stepSim(0)
	// A few steps of the job's own time.
	for i := 0; i < 60; i++ {
		a.stepSim(500 * time.Millisecond)
	}
	write("simulate.png")

	a.tab.Set(2)
	write("machine.png")

	a.tab.Set(3)
	write("settings.png")
}
