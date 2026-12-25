package analysis

import (
	"math"
	"strings"
	"testing"
)

// buckParts is an XL4015 whose output net name says nothing about its voltage, feeding a servo header.
func buckParts(value string) []tpart {
	return []tpart{
		{ref: "J1", value: "BATT_IN 12V", lib: "Connector:Test", x: 5, y: 10, pads: []string{"+BATT", "GND"}},
		{ref: "U2", value: value, lib: "Package_TO_SOT_SMD:TO-263-5_TabPin3", x: 20, y: 10, smd: true, pads: []string{"GND", "/FB_A", "/SW_A", "/VC_A", "+BATT"}},
		{ref: "D8", value: "SK86", lib: "Diode_SMD:D_SMC", x: 40, y: 10, smd: true, pads: []string{"/SW_A", "GND"}},
		{ref: "L2", value: "33uH", lib: "Inductor_SMD:L", x: 50, y: 10, smd: true, pads: []string{"/SW_A", "/VSERVO_A"}},
		{ref: "R20", value: "3.83k 1%", lib: "Resistor_SMD:R_0805", x: 60, y: 10, smd: true, pads: []string{"/VSERVO_A", "/FB_A"}},
		{ref: "R21", value: "1k 1%", lib: "Resistor_SMD:R_0805", x: 70, y: 10, smd: true, pads: []string{"/FB_A", "GND"}},
		{ref: "J21", value: "SERVO1", lib: "Connector:Test", x: 80, y: 10, pads: []string{"/SERVO1_S", "/VSERVO_A", "GND"}},
	}
}

func TestBuckOutputIsTracedThroughItsInductor(t *testing.T) {
	sc := infer(t, buckParts("XL4015E1")...)
	if got := converter(sc, "U2"); got != "+BATT>/VSERVO_A switching" {
		t.Errorf("U2 is %q", got)
	}
	for _, r := range sc.Rails {
		if r.Net == "/VSERVO_A" {
			if math.Abs(r.Voltage-6.04) > 0.005 || r.MaxCurrentA != 5 { // 1.25 V × (1 + 3.83k/1k); 5 A part
				t.Errorf("/VSERVO_A is %.3f V, %.1f A max; want 6.04 V, 5 A", r.Voltage, r.MaxCurrentA)
			}
			return
		}
	}
	t.Error("no rail /VSERVO_A")
}

func TestBoostInductorIsNotAnOutput(t *testing.T) {
	b := parse(t, tpart{ref: "U1", value: "XL6009", lib: "TO-263", x: 20, y: 10, pads: []string{"GND", "/SW", "+BATT", "/FB"}},
		tpart{ref: "L1", value: "33uH", lib: "L", x: 40, y: 10, pads: []string{"+BATT", "/SW"}})
	if sw, out := buckOutput(b, b.FootprintByRef("U1"), "+BATT"); out != "" {
		t.Errorf("found %s → %s in a boost converter", sw, out)
	}
}

// What was not simulated must keep the verdict from being "pass".
func TestUnsimulatedPartsAreReported(t *testing.T) {
	boost := []tpart{buckParts("")[0], {ref: "U5", value: "XL6009E1", lib: "TO-263", x: 20, y: 40, pads: []string{"GND", "/SW", "+BATT", "/FB"}}}
	known := Scenario{Loads: []Load{{Ref: "J21", Net: "/VSERVO_A", CurrentA: 1}}}
	none := Scenario{Loads: []Load{{Ref: "J21", Net: "/VSERVO_A", CurrentA: 0}}}
	for name, c := range map[string]struct {
		parts []tpart
		sc    Scenario
		want  string // finding codes with their parts
	}{
		"servo current unknown": {buckParts("XL4015E1"), Scenario{}, "cover.outlet:J21"},
		"servo current given":   {buckParts("XL4015E1"), known, ""},
		"servo draws nothing":   {buckParts("XL4015E1"), none, ""},
		"voltage unknown":       {buckParts("XL4016E1"), Scenario{}, "cover.voltage:U2"},
		"output not traced":     {boost, Scenario{}, "cover.reg:U5"},
	} {
		b := parse(t, c.parts...)
		var got []string
		for _, f := range coverageFindings(b, AutoComplete(c.sc, b)) {
			got = append(got, f.Code+":"+strings.Join(f.Refs, "/"))
			if f.Severity != SevWarning || score([]Finding{f}).Verdict == "pass" {
				t.Errorf("%s: %s lets the board pass", name, f.Code)
			}
		}
		if s := strings.Join(got, " "); s != c.want {
			t.Errorf("%s: got %q, want %q", name, s, c.want)
		}
	}
}

func TestDividerContradictingTheRail(t *testing.T) {
	parts := buckParts("XL4015E1")
	for i := range parts {
		for j, p := range parts[i].pads {
			parts[i].pads[j] = strings.ReplaceAll(p, "/VSERVO_A", "+5V") // the resistors still give 6 V
		}
	}
	b := parse(t, parts...)
	if got := codes(coverageFindings(b, AutoComplete(Scenario{}, b)), "power.divider"); len(got) != 1 || got[0] != "U2" {
		t.Errorf("got %v, want U2", got)
	}
}

func TestCatchDiodeTakesItsShareOfTheLoss(t *testing.T) {
	b := parse(t, buckParts("XL4015E1")...)
	sc := AutoComplete(Scenario{Loads: []Load{{Ref: "J21", Net: "/VSERVO_A", CurrentA: 3}}}, b)
	w := map[string]float64{}
	for _, s := range heatSources(b, sc, heatLoads{avg: sc, rms: sc}, &PowerResult{}) {
		w[s.Ref] = s.PowerW
	}
	diode := 3 * catchVf * (1 - 6.04/12)
	total := 6.04 * 3 * (1/0.85 - 1)
	if math.Abs(w["D8"]-diode) > 1e-3 || math.Abs(w["D8"]+w["U2"]-total) > 1e-3 {
		t.Errorf("D8 %.3f W, U2 %.3f W; want %.3f W and %.3f W in total", w["D8"], w["U2"], diode, total)
	}
}

func TestScenarioLoadsReplacingTheUsualOnes(t *testing.T) {
	b := parse(t, append(buckParts("XL4015E1"), tpart{ref: "U9", value: "ESP32-WROOM-32", lib: "RF_Module:ESP32-WROOM-32", x: 20, y: 60, pads: []string{"+3V3", "GND"}},
		tpart{ref: "U8", value: "AMS1117-3.3", lib: "SOT-223", x: 40, y: 60, pads: []string{"GND", "+3V3", "+BATT"}})...)
	given := Scenario{Loads: []Load{{Ref: "J21", Net: "/VSERVO_A", CurrentA: 1}}}
	fs := droppedLoads(b, given, AutoComplete(given, b))
	if len(fs) != 1 || strings.Join(fs[0].Refs, ",") != "U9" {
		t.Errorf("got %+v, want U9 reported", fs)
	}
}
