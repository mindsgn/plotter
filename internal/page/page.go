// Package page defines paper sizes. A4 portrait is the default.
package page

import "fmt"

// Size is a sheet of paper in millimetres.
type Size struct {
	Name string
	W, H float64
}

// Presets are the sizes offered in the UI.
var Presets = []Size{
	{"A4", 210, 297}, {"A3", 297, 420}, {"A5", 148, 210}, {"A6", 105, 148},
	{"Letter", 215.9, 279.4}, {"Square 200", 200, 200},
}

// Default is A4 portrait.
func Default() Size { return Presets[0] }

// Names lists preset names in order.
func Names() []string {
	n := make([]string, len(Presets))
	for i, p := range Presets {
		n[i] = p.Name
	}
	return n
}

// ByName returns the preset with the given name.
func ByName(name string) (Size, error) {
	for _, p := range Presets {
		if p.Name == name {
			return p, nil
		}
	}
	return Size{}, fmt.Errorf("unknown page size %q", name)
}

// Orient returns the size in portrait or landscape.
func (s Size) Orient(landscape bool) Size {
	if landscape == (s.W > s.H) {
		return s
	}
	return Size{s.Name, s.H, s.W}
}
