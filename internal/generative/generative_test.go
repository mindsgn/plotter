package generative

import (
	"reflect"
	"testing"

	"github.com/mindsgn/plotter/internal/geom"
)

func TestAllKindsFitAndAreDeterministic(t *testing.T) {
	for _, k := range Kinds() {
		a, err := Generate(Kind(k), Defaults(Kind(k)), 42, 100, 80)
		if err != nil || len(a) == 0 {
			t.Fatalf("%s: %v (%d paths)", k, err, len(a))
		}
		b, _ := Generate(Kind(k), Defaults(Kind(k)), 42, 100, 80)
		if !reflect.DeepEqual(a, b) {
			t.Errorf("%s: same seed gave different output", k)
		}
		r, _ := geom.BoundsOf(a)
		if r.Min.X < -1e-6 || r.Min.Y < -1e-6 || r.Max.X > 100+1e-6 || r.Max.Y > 80+1e-6 {
			t.Errorf("%s: out of the %v box: %v", k, "100x80", r)
		}
	}
}

func TestSeedChangesFlowField(t *testing.T) {
	a, _ := Generate(FlowField, nil, 1, 100, 100)
	b, _ := Generate(FlowField, nil, 2, 100, 100)
	if reflect.DeepEqual(a, b) {
		t.Fatal("different seeds should differ")
	}
}

func TestBadInputs(t *testing.T) {
	if _, err := Generate("nope", nil, 1, 10, 10); err == nil {
		t.Error("unknown kind")
	}
	if _, err := Generate(Rings, nil, 1, 0, 10); err == nil {
		t.Error("zero size")
	}
}
