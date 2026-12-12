package page

import "testing"

func TestDefaultIsA4Portrait(t *testing.T) {
	d := Default()
	if d.Name != "A4" || d.W != 210 || d.H != 297 {
		t.Fatalf("%+v", d)
	}
}

func TestByNameAndOrient(t *testing.T) {
	a3, err := ByName("A3")
	if err != nil || a3.W != 297 || a3.H != 420 {
		t.Fatalf("%+v %v", a3, err)
	}
	if _, err := ByName("Foolscap"); err == nil {
		t.Fatal("unknown size")
	}
	l := Default().Orient(true)
	if l.W != 297 || l.H != 210 {
		t.Fatalf("%+v", l)
	}
	if p := l.Orient(false); p.W != 210 || p.H != 297 {
		t.Fatalf("%+v", p)
	}
	if got := Default().Orient(false); got != Default() {
		t.Fatal("portrait stays portrait")
	}
	if len(Names()) != len(Presets) {
		t.Fatal("names")
	}
}
