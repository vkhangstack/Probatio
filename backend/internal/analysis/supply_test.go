package analysis

import (
	"math"
	"testing"

	"boardcheck/internal/kicad"
)

// J1 → D1 (series Schottky) → U1 (12 V → 5 V LDO) → U2 (5 V → 3.3 V LDO) → U3.
const chainBoard = `(kicad_pcb (version 20240108) (generator "test")
 (general (thickness 1.6))
 (layers (0 "F.Cu" signal) (31 "B.Cu" signal) (44 "Edge.Cuts" user))
 (gr_rect (start 0 0) (end 60 20) (layer "Edge.Cuts"))
 (footprint "Connector:Test" (layer "F.Cu") (at 5 10) (property "Reference" "J1") (property "Value" "BATT_IN 12V")
  (pad "1" smd rect (at 0 -2) (size 1 1) (layers "F.Cu") (net "/VBAT_IN"))
  (pad "2" smd rect (at 0 2) (size 1 1) (layers "F.Cu") (net "GND")))
 (footprint "Diode_SMD:D_SMA" (layer "F.Cu") (at 15 8) (property "Reference" "D1") (property "Value" "SS34")
  (pad "1" smd rect (at -1 0) (size 1 1) (layers "F.Cu") (net "/VBAT_IN"))
  (pad "2" smd rect (at 1 0) (size 1 1) (layers "F.Cu") (net "+BATT")))
 (footprint "Package_TO_SOT_SMD:SOT-223" (layer "F.Cu") (at 25 10) (property "Reference" "U1") (property "Value" "AMS1117-5.0")
  (pad "1" smd rect (at 0 -2) (size 1 1) (layers "F.Cu") (net "+BATT"))
  (pad "2" smd rect (at 0 2) (size 1 1) (layers "F.Cu") (net "GND"))
  (pad "3" smd rect (at 2 -2) (size 1 1) (layers "F.Cu") (net "+5V")))
 (footprint "Package_TO_SOT_SMD:SOT-23-5" (layer "F.Cu") (at 35 10) (property "Reference" "U2") (property "Value" "AP2112K-3.3")
  (pad "1" smd rect (at 0 -2) (size 1 1) (layers "F.Cu") (net "+5V"))
  (pad "2" smd rect (at 0 2) (size 1 1) (layers "F.Cu") (net "GND"))
  (pad "3" smd rect (at 2 -2) (size 1 1) (layers "F.Cu") (net "+3V3")))
 (footprint "Package_SO:SOIC-8" (layer "F.Cu") (at 45 10) (property "Reference" "U3") (property "Value" "LOAD")
  (pad "1" smd rect (at 0 -2) (size 1 1) (layers "F.Cu") (net "+3V3"))
  (pad "2" smd rect (at 0 2) (size 1 1) (layers "F.Cu") (net "GND"))
  (pad "3" smd rect (at 2 -2) (size 1 1) (layers "F.Cu") (net "+BATT")))
 (segment (start 5 8) (end 14 8) (width 1) (layer "F.Cu") (net "/VBAT_IN"))
 (segment (start 16 8) (end 25 8) (width 1) (layer "F.Cu") (net "+BATT"))
 (segment (start 25 8) (end 25 5) (width 1) (layer "F.Cu") (net "+BATT"))
 (segment (start 25 5) (end 47 5) (width 1) (layer "F.Cu") (net "+BATT"))
 (segment (start 47 5) (end 47 8) (width 1) (layer "F.Cu") (net "+BATT"))
 (segment (start 27 8) (end 35 8) (width 1) (layer "F.Cu") (net "+5V"))
 (segment (start 37 8) (end 45 8) (width 1) (layer "F.Cu") (net "+3V3"))
 (segment (start 5 12) (end 45 12) (width 1) (layer "F.Cu") (net "GND"))
)`

func TestCurrentFollowsTheSupplyChain(t *testing.T) {
	rep, err := Run(Input{PCB: []byte(chainBoard), MaxCells: 2000, Scenario: Scenario{Loads: []Load{
		{Ref: "U3", Net: "+3V3", CurrentA: 0.2}, {Ref: "U3", Net: "+BATT", CurrentA: 0.1}}}})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]float64{}
	for _, n := range rep.Power.Nets {
		got[n.Net] = n.TotalA
	}
	for net, want := range map[string]float64{"+3V3": 0.2, "+5V": 0.2, "+BATT": 0.3, "/VBAT_IN": 0.3, "GND": 0.3} {
		if math.Abs(got[net]-want) > 1e-6 {
			t.Errorf("%s carries %.3f A, want %.3f (all: %v)", net, got[net], want, got)
		}
	}
	power := map[string]float64{}
	for _, p := range rep.Thermal.Parts {
		power[p.Ref] = p.PowerW
	}
	// diode 0.3 A × 0.4 V; U1 (12−5) V × 0.2 A; U2 (5−3.3) V × 0.2 A
	for ref, want := range map[string]float64{"D1": 0.12, "U1": 1.4, "U2": 0.34} {
		if math.Abs(power[ref]-want) > 1e-3 {
			t.Errorf("%s dissipates %.3f W, want %.3f", ref, power[ref], want)
		}
	}
	for _, l := range rep.Power.Loads {
		if l.Net == "+BATT" && (l.SupplyV > 11.6 || l.SupplyV < 11.5) {
			t.Errorf("load behind the diode sees %.3f V, want just under 11.6", l.SupplyV)
		}
	}
}

func TestSwitcherFeedsThroughItsInductor(t *testing.T) {
	b, err := kicad.ParseBoard(string(demoBoard(t)))
	if err != nil {
		t.Fatal(err)
	}
	b.ResolvePadLayers()
	regs := []Regulator{{Ref: "U1", InNet: "+12V", OutNet: "+5V", Type: "switching"}}
	for spec, want := range map[string]string{"U1": "L1", "U1.4": "U1"} {
		ps := outputPads(b, regs, spec, "+5V")
		if len(ps) == 0 || ps[0].Ref != want {
			t.Errorf("source %s: pads %v, want them on %s", spec, ps, want)
		}
	}
}

func TestTrackHeatIsSpreadAlongTheTrack(t *testing.T) {
	b, err := kicad.ParseBoard(testBoard)
	if err != nil {
		t.Fatal(err)
	}
	b.ResolvePadLayers()
	th := SolveThermal(b, nil, []Element{{Layer: "F.Cu", A: pt(5, 8), B: pt(35, 8), PowerW: 0.3}}, 25, 0, 20, 3000)
	at := th.tempAt()
	if mid, q := at("F.Cu", pt(20, 8))-25, at("F.Cu", pt(10, 8))-25; q < 0.8*mid {
		t.Errorf("rise %.1f °C at a quarter of the track but %.1f °C in the middle", q, mid)
	}
}

func TestNoLoadsIsReported(t *testing.T) {
	rep, err := Run(Input{PCB: []byte(testBoard), MaxCells: 1000, Scenario: Scenario{Loads: []Load{{Ref: "U9", Net: "+5V", CurrentA: 1}}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range rep.Findings {
		if f.Code == "power.none" {
			return
		}
	}
	t.Errorf("a board that was not simulated must say so: %+v", rep.Findings)
}
