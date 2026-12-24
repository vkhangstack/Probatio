package analysis

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"

	"boardcheck/internal/gerber"
	"boardcheck/internal/kicad"
)

// A 2-layer 40x20 board: J1 feeds +5V over a 10 mm, 0.25 mm wide track to U1, GND likewise.
const testBoard = `(kicad_pcb (version 20240108) (generator "test")
 (general (thickness 1.6))
 (layers (0 "F.Cu" signal) (31 "B.Cu" signal) (44 "Edge.Cuts" user))
 (net 0 "") (net 1 "+5V") (net 2 "GND")
 (gr_rect (start 0 0) (end 40 20) (layer "Edge.Cuts"))
 (footprint "Connector:Test" (layer "F.Cu") (at 5 10)
  (property "Reference" "J1") (property "Value" "PWR")
  (attr smd)
  (pad "1" smd rect (at 0 -2) (size 1 1) (layers "F.Cu") (net 1 "+5V"))
  (pad "2" smd rect (at 0 2) (size 1 1) (layers "F.Cu") (net 2 "GND")))
 (footprint "Package_SO:SOIC-8" (layer "F.Cu") (at 15 10)
  (property "Reference" "U1") (property "Value" "LOAD")
  (attr smd)
  (pad "1" smd rect (at 0 -2) (size 1 1) (layers "F.Cu") (net 1 "+5V"))
  (pad "2" smd rect (at 0 2) (size 1 1) (layers "F.Cu") (net 2 "GND")))
 (segment (start 5 8) (end 15 8) (width 0.25) (layer "F.Cu") (net 1))
 (segment (start 5 12) (end 15 12) (width 0.25) (layer "F.Cu") (net 2))
)`

func run(t *testing.T, sc Scenario) *Report {
	t.Helper()
	rep, err := Run(Input{PCB: []byte(testBoard), Scenario: sc, MaxCells: 3000})
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestParseTestBoard(t *testing.T) {
	b, err := kicad.ParseBoard(testBoard)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Footprints) != 2 || len(b.Tracks) != 2 || b.BBox.W() != 40 || b.BBox.H() != 20 {
		t.Fatalf("parsed %+v", b)
	}
	if b.Tracks[0].Net != "+5V" {
		t.Fatalf("legacy numeric net not resolved: %q", b.Tracks[0].Net)
	}
}

// The DC solve must match hand calculation: R = rho*L/(w*t).
func TestIRDropMatchesHandCalc(t *testing.T) {
	sc := Scenario{AmbientC: 20, Rails: []Rail{{Net: "+5V", Voltage: 5, Source: []string{"J1"}, MaxDropPct: 50}, {Net: "GND", Source: []string{"J1"}}},
		Loads: []Load{{Ref: "U1", Net: "+5V", ReturnNet: "GND", CurrentA: 1}}}
	rep := run(t, sc)
	if len(rep.Power.Loads) != 1 {
		t.Fatalf("loads: %+v", rep.Power.Loads)
	}
	l := rep.Power.Loads[0]
	// copper resistance follows the local board temperature: average it along both tracks
	at, tC := rep.Thermal.tempAt(), 0.0
	for i := 0; i < 10; i++ {
		x := 5.5 + float64(i)
		tC += (at("F.Cu", pt(x, 8)) + at("F.Cu", pt(x, 12))) / 20
	}
	r := rhoAt(tC) * 10 / (0.25 * 0.035)
	wantDrop := 2 * r * 1 // supply + return
	gotDrop := 5 - l.EffectiveV
	if math.Abs(gotDrop-wantDrop)/wantDrop > 0.05 {
		t.Fatalf("drop %.4f V, hand calc %.4f V", gotDrop, wantDrop)
	}
	// 1 A in 0.25 mm x 35 um is far beyond IPC 10 C limit (~0.9 A) -> current finding expected
	found := false
	for _, f := range rep.Findings {
		if f.Category == "current" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected a current bottleneck finding: %+v", rep.Findings)
	}
}

func TestThermalEnergyBalance(t *testing.T) {
	pw := 0.5
	sc := Scenario{AmbientC: 25, Parts: []PartThermal{{Ref: "U1", PowerW: &pw}}}
	rep := run(t, sc)
	th := rep.Thermal
	// All heat leaves through convection: sum(h*A*dT) over both faces == P.
	out := 0.0
	cellA := math.Pow(th.CellMM/1000, 2)
	for _, m := range th.Maps {
		for _, row := range m.Temps {
			for _, v := range row {
				if !math.IsNaN(float64(v)) {
					out += th.HConv * cellA * (float64(v) - 25)
				}
			}
		}
	}
	if math.Abs(out-th.TotalW)/th.TotalW > 0.03 {
		t.Fatalf("heat out %.4f W vs in %.4f W", out, th.TotalW)
	}
	if th.MaxC <= 25 {
		t.Fatal("no temperature rise")
	}
}

func TestUnroutedNetDetected(t *testing.T) {
	src := strings.Replace(testBoard, ` (segment (start 5 12) (end 15 12) (width 0.25) (layer "F.Cu") (net 2))`, "", 1)
	rep, err := Run(Input{PCB: []byte(src), MaxCells: 2000})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range rep.Findings {
		if f.ID == "conn.GND" {
			return
		}
	}
	t.Fatalf("missing split-net finding: %+v", rep.Findings)
}

func TestNetVoltage(t *testing.T) {
	for in, want := range map[string]float64{"+5V": 5, "/3V3": 3.3, "+3.3V": 3.3, "VCC_12V": 12, "/USB5V": 5, "+5VD": 5, "+3V3A": 3.3, "GND": 0, "/1V8": 1.8} {
		got, ok := NetVoltage(in)
		if !ok || math.Abs(got-want) > 1e-9 {
			t.Errorf("%s -> %v %v want %v", in, got, ok, want)
		}
	}
	if _, ok := NetVoltage("/SDA"); ok {
		t.Error("SDA is not a rail")
	}
}

func TestEmptyListsEncodeAsArrays(t *testing.T) {
	// A clean fab-only package: no findings must still be [] in JSON.
	gko := "%TF.FileFunction,Profile,NP*%\n%FSLAX46Y46*%\n%MOMM*%\n%ADD10C,0.05*%\nD10*\nX0Y0D02*\nX10000000Y0D01*\nM02*\n"
	rep, err := Run(Input{Gerbers: []gerber.File{{Name: "b.gko", Data: []byte(gko)}}})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(rep)
	for _, k := range []string{`"findings":[`, `"copperLayers":[`, `"nets":[`} {
		if !strings.Contains(string(b), k) {
			t.Errorf("%s missing in %s", k, b[:200])
		}
	}
}

// A round buzzer next to a diode and a resistor (from a real board): only the corners of the buzzer's
// bounding box reach them, so it must not be reported. Parts that really collide still are.
func TestRoundCourtyard(t *testing.T) {
	part := func(ref string, x, y float64, courtyard string) string {
		return fmt.Sprintf(`(footprint "x" (layer "F.Cu") (at %g %g) (property "Reference" "%s") %s)`, x, y, ref, courtyard)
	}
	box := func(w, h float64) string {
		return fmt.Sprintf(`(fp_rect (start %g %g) (end %g %g) (layer "F.CrtYd"))`, -w/2, -h/2, w/2, h/2)
	}
	b, err := kicad.ParseBoard(`(kicad_pcb (version 20240108) (generator "test") (layers (0 "F.Cu" signal) (31 "B.Cu" signal))
		(gr_rect (start 0 0) (end 60 60) (layer "Edge.Cuts"))` +
		part("BZ1", 30, 30, `(fp_circle (center 0 0) (end 6.25 0) (layer "F.CrtYd"))`) +
		part("D8", 35.8, 35.6, box(2.3, 2.3)) +
		part("R31", 24.4, 35.7, box(1.9, 1.9)) +
		part("C1", 30, 36.5, box(2, 2)) + `)`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range checkDFM(b, FabProfiles["jlcpcb-standard"]) {
		if f.Code == "dfm.courtyard" {
			got = append(got, strings.Join(f.Refs, "/"))
		}
	}
	if strings.Join(got, " ") != "BZ1/C1" {
		t.Fatalf("courtyard overlaps: %v", got)
	}
}

// The same module soldered down and on female headers: on headers the board stays cooler, the module gets
// hotter, and no heat is lost from the balance.
func TestSocketedModule(t *testing.T) {
	solve := func(note string) (*kicad.Footprint, *ThermalResult) {
		pads := ""
		for i := 0; i < 9; i++ {
			for j, x := range []float64{0, 15.24} {
				pads += fmt.Sprintf(`(pad "%d" thru_hole circle (at %g %g) (size 1.7 1.7) (drill 1) (layers "*.Cu"))`, i+9*j+1, x, float64(i)*2.54)
			}
		}
		b, err := kicad.ParseBoard(`(kicad_pcb (version 20240108) (generator "test") (layers (0 "F.Cu" signal) (31 "B.Cu" signal))
			(gr_rect (start 0 0) (end 80 50) (layer "Edge.Cuts"))
			(footprint "x:ESP32-S3_SuperMini" (layer "F.Cu") (at 30 12) (property "Reference" "U1") (property "Value" "ESP32-S3")
			(property "Socket" "` + note + `")` + pads + `))`)
		if err != nil {
			t.Fatal(err)
		}
		b.ResolvePadLayers()
		f := b.Footprints[0]
		s := HeatSource{Ref: "U1", Layer: "F.Cu", PowerW: 1.1, ThetaJB: 12, MaxTempC: 105, Socketed: isSocketed(f), rect: f.Courtyard}
		for _, p := range f.Pads {
			s.pins = append(s.pins, p.At)
		}
		return f, SolveThermal(b, []HeatSource{s}, nil, 25, 0, 20, 3000)
	}
	_, soldered := solve("")
	f, socketed := solve("2x female header 1x09, H=8.5mm (module plugs in, not soldered)")
	a, c := soldered.Parts[0], socketed.Parts[0]
	if a.Socketed || !c.Socketed {
		t.Fatalf("socketed: %v, %v", a.Socketed, c.Socketed)
	}
	if socketed.MaxC > soldered.MaxC-5 || c.JunctionC < a.JunctionC+5 || socketed.TotalW != soldered.TotalW {
		t.Errorf("board %.1f → %.1f °C, module %.1f → %.1f °C", soldered.MaxC, socketed.MaxC, a.JunctionC, c.JunctionC)
	}
	if f.Ref = "J1"; isSocketed(f) {
		t.Error("a connector is not a module")
	}
}

// Loads sent back unchanged by the scenario editor are still guesses; an edited one is the user's.
func TestUnchangedLoadsStayAssumed(t *testing.T) {
	b, err := kicad.ParseBoard(testBoard)
	if err != nil {
		t.Fatal(err)
	}
	b.ResolvePadLayers()
	sent := AutoComplete(Scenario{}, b)
	if len(sent.Loads) == 0 {
		t.Fatal("no load inferred")
	}
	for _, edited := range []bool{false, true} {
		loads := append([]Load{}, sent.Loads...)
		for i := range loads {
			loads[i].Assumed = false
		}
		if edited {
			loads[0].CurrentA += 0.01
		}
		if got := AutoComplete(Scenario{Rails: sent.Rails, Loads: loads}, b).Loads[0].Assumed; got == edited {
			t.Errorf("edited=%v: assumed=%v", edited, got)
		}
	}
}
