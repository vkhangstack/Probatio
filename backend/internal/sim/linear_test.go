package sim

import (
	"math"
	"testing"
)

// A ladder of three 1-ohm resistors from a 5 V source to a 1 A sink:
// node voltages must be 5, 4, 3, 2.
func TestLadder(t *testing.T) {
	s := NewSystem(4)
	for i := 0; i < 3; i++ {
		s.Conductance(i, i+1, 1)
	}
	s.Fix(0, 5)
	s.Inject(3, -1)
	x, floating, err := s.Solve(1e-12, 0)
	if err != nil || len(floating) != 0 {
		t.Fatal(err, floating)
	}
	for i, want := range []float64{5, 4, 3, 2} {
		if math.Abs(x[i]-want) > 1e-9 {
			t.Fatalf("node %d = %v want %v", i, x[i], want)
		}
	}
}

func TestFloatingIsland(t *testing.T) {
	s := NewSystem(4)
	s.Conductance(0, 1, 1)
	s.Conductance(2, 3, 1) // never anchored
	s.Fix(0, 1)
	x, floating, err := s.Solve(1e-12, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(floating) != 2 || !math.IsNaN(x[2]) || math.Abs(x[1]-1) > 1e-12 {
		t.Fatalf("x=%v floating=%v", x, floating)
	}
}

// Heat source into a node with a conductance to ambient: T = P/G.
func TestGroundTerm(t *testing.T) {
	s := NewSystem(2)
	s.Conductance(0, 1, 2)
	s.ToGround(1, 0.5)
	s.Inject(0, 1)
	x, _, err := s.Solve(1e-12, 0)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(x[1]-2) > 1e-9 || math.Abs(x[0]-2.5) > 1e-9 {
		t.Fatalf("x=%v", x)
	}
}
