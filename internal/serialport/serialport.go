// Package serialport lists and opens real serial ports for the GRBL controller.
package serialport

import (
	"runtime"
	"sort"
	"strings"

	"go.bug.st/serial"

	"github.com/mindsgn/plotter/internal/grbl"
)

// List returns the serial ports present (COMx on Windows, /dev/ttyUSB* and
// /dev/ttyACM* on Linux, /dev/cu.* on macOS where the tty.* twins are hidden).
func List() ([]string, error) {
	ports, err := serial.GetPortsList()
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(ports))
	for _, p := range ports {
		if runtime.GOOS == "darwin" && strings.HasPrefix(p, "/dev/tty.") {
			continue
		}
		out = append(out, p)
	}
	sort.Strings(out)
	return out, nil
}

// Open opens a port at the given baud rate, 8N1, as GRBL expects.
func Open(name string, baud int) (grbl.Port, error) {
	return serial.Open(name, &serial.Mode{BaudRate: baud, DataBits: 8, Parity: serial.NoParity, StopBits: serial.OneStopBit})
}
