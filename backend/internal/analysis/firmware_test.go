package analysis

import (
	"os"
	"sort"
	"strings"
	"testing"

	"boardcheck/internal/fwsim"
	"boardcheck/internal/kicad"
)

func demoBoard(t *testing.T, edit ...string) []byte {
	t.Helper()
	d, err := os.ReadFile("../../../examples/demo-board/probatio-demo.kicad_pcb")
	if err != nil {
		t.Fatal(err)
	}
	return []byte(strings.NewReplacer(edit...).Replace(string(d)))
}

func fwCodes(rep *Report) string {
	var cs []string
	for _, f := range rep.Findings {
		if f.Category == "firmware" {
			cs = append(cs, f.ID)
		}
	}
	sort.Strings(cs)
	return strings.Join(cs, " ")
}

func TestDevkitPinMap(t *testing.T) {
	b, err := kicad.ParseBoard(string(demoBoard(t)))
	if err != nil {
		t.Fatal(err)
	}
	pads, src := gpioPads(b, DetectModules(b))
	if pads == nil || !strings.Contains(src, "30-pin") {
		t.Fatal("no pin map", src)
	}
	for g, want := range map[int]string{35: "J2.5", 25: "J2.8", 13: "J2.13", 36: "J2.2", 22: "J3.2", 1: "J3.3", 21: "J3.5", 15: "J3.13", 23: "J3.1"} {
		if pads[g] == nil || pads[g].ID() != want {
			t.Errorf("GPIO%d: got %v, want %s", g, pads[g], want)
		}
	}
	if q := transistorOn(b, "/PWM"); q == nil || q.Ref != "Q1" {
		t.Errorf("gate through R1: %v", q)
	}
	if q := transistorOn(b, "/SDA"); q != nil {
		t.Errorf("/SDA drives %s", q.Ref)
	}
}

func TestFirmwareAgainstDemoBoard(t *testing.T) {
	motor := Scenario{Loads: []Load{{Ref: "J4", Net: "+12V", ReturnNet: "GND", CurrentA: 3}}}
	pwm := func(g int, pct float64) []fwsim.PinUse {
		return []fwsim.PinUse{{GPIO: g, Mode: "pwm", PeakPct: pct, FreqHz: 20000}}
	}
	// Moves /PWM from J2.5 (GPIO35) to J2.8 (GPIO25) by renaming it there.
	rework := func(b *kicad.Board) {
		b.FootprintByRef("J2").Pads[4].Net, b.FootprintByRef("J2").Pads[7].Net = "", "/PWM"
	}
	for _, c := range []struct {
		name   string
		rework bool
		sc     Scenario
		fw     fwsim.Result
		want   string
	}{
		{"as built, firmware for another pin", false, motor, fwsim.Result{Simulated: true, Started: true, Pins: pwm(25, 60)}, "fw.console_pin.1 fw.input_only.35 fw.unconnected.25"},
		{"as built, firmware crashes on the input-only pin", false, motor, fwsim.Result{Simulated: true, Started: true, Crash: "abort() was called", Reset: true}, "fw.console_pin.1 fw.crash.boot fw.input_only.35"},
		{"reworked, motor runs", true, motor, fwsim.Result{Simulated: true, Started: true, Pins: pwm(25, 60)}, "fw.console_pin.1"},
		{"reworked, no load in the scenario", true, Scenario{}, fwsim.Result{Simulated: true, Started: true, Pins: pwm(25, 60)}, "fw.console_pin.1 fw.noload.25"},
		{"reworked, gate held low", true, motor, fwsim.Result{Simulated: true, Started: true, Pins: pwm(25, 0)}, "fw.console_pin.1 fw.undriven.25"},
		{"reworked, not simulated", true, motor, fwsim.Result{}, "fw.console_pin.1"},
		{"did not start", true, motor, fwsim.Result{Simulated: true}, "fw.console_pin.1 fw.notstarted.boot"},
		{"reset", true, motor, fwsim.Result{Simulated: true, Started: true, Reset: true, Pins: pwm(25, 60)}, "fw.console_pin.1 fw.reset.boot"},
	} {
		b, err := kicad.ParseBoard(string(demoBoard(t)))
		if err != nil {
			t.Fatal(err)
		}
		if c.rework {
			rework(b)
		}
		sc := c.sc
		sc.Modules = DetectModules(b)
		rep := &Report{Scenario: sc}
		checkFirmware(rep, b, &c.fw)
		if got := fwCodes(rep); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
		if c.name == "reworked, motor runs" {
			if len(rep.Firmware.Outputs) != 1 {
				t.Fatalf("%+v", rep.Firmware.Outputs)
			}
			if o := rep.Firmware.Outputs[0]; o.Pin != "J2.8" || o.Net != "/PWM" || o.Drives != "Q1" || o.LoadA != 3 {
				t.Errorf("%+v", o)
			}
		}
	}
}

func TestFirmwareInFullRunAndWithoutESP32(t *testing.T) {
	fw := &fwsim.Result{File: "a.bin", Simulated: true, Started: true, Seconds: 10, Pins: []fwsim.PinUse{{GPIO: 25, Mode: "pwm", PeakPct: 50}}}
	rep, err := Run(Input{PCB: demoBoard(t), Firmware: fw, MaxCells: 2000})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Score.Verdict != "fail" || !strings.Contains(fwCodes(rep), "fw.input_only.35") {
		t.Error(rep.Score, fwCodes(rep))
	}
	rep, err = Run(Input{PCB: []byte(testBoard), Firmware: fw, MaxCells: 2000})
	if err != nil {
		t.Fatal(err)
	}
	if fwCodes(rep) != "" || !strings.Contains(strings.Join(rep.Notes, "\n"), "no ESP32 with a known pin map") {
		t.Error(fwCodes(rep), rep.Notes)
	}
}

func TestGPIOMapInReport(t *testing.T) {
	rep, err := Run(Input{PCB: demoBoard(t), MaxCells: 2000})
	if err != nil {
		t.Fatal(err)
	}
	if rep.GPIO == nil || !strings.Contains(rep.GPIO.Source, "30-pin") {
		t.Fatalf("no GPIO map without firmware: %+v", rep.GPIO)
	}
	by := map[int]GPIOPin{}
	for _, p := range rep.GPIO.Pins {
		by[p.GPIO] = p
	}
	if p := by[35]; p.Pin != "J2.5" || p.Net != "/PWM" || p.Drives != "Q1" || !p.InputOnly {
		t.Errorf("GPIO35: %+v", p)
	}
	if p := by[25]; p.Pin != "J2.8" || p.InputOnly || p.Reserved != "" {
		t.Errorf("GPIO25: %+v", p)
	}
	if p := by[1]; p.Reserved != "console" || p.Net != "/SCL" {
		t.Errorf("GPIO1: %+v", p)
	}
	rep, _ = Run(Input{PCB: []byte(testBoard), MaxCells: 2000})
	if rep.GPIO != nil {
		t.Errorf("GPIO map on a board without an ESP32: %+v", rep.GPIO)
	}
}
