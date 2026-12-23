package analysis

import (
	"math"
	"strings"
	"testing"

	"boardcheck/internal/fwsim"
)

// Demo board with /PWM moved to GPIO25 (J2.8), a 3 A motor and the DevKit's own load.
func runMotor(t *testing.T, fw *fwsim.Result) *Report {
	t.Helper()
	pcb := demoBoard(t,
		"(net \"/PWM\")\n\t\t\t(uuid \"0d448af5-47a7-4692-97ef-3c64a7dd4937\")", "(uuid \"0d448af5-47a7-4692-97ef-3c64a7dd4937\")",
		"(uuid \"cad1e203-b177-4b38-a32d-df9355c0e150\")", "(net \"/PWM\")\n\t\t\t(uuid \"cad1e203-b177-4b38-a32d-df9355c0e150\")")
	rep, err := Run(Input{PCB: pcb, Firmware: fw, MaxCells: 2000, Scenario: Scenario{
		Rails: []Rail{{Net: "/MOT_N", Voltage: 12, Source: []string{"J4.1"}}},
		Loads: []Load{{Ref: "Q1", Net: "/MOT_N", ReturnNet: "GND", CurrentA: 3}, {Ref: "J2", Net: "+5V", ReturnNet: "GND", CurrentA: 0.35}}}})
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func partW(rep *Report, ref string) float64 {
	for _, p := range rep.Thermal.Parts {
		if p.Ref == ref {
			return p.PowerW
		}
	}
	return math.NaN()
}

func TestFirmwareDutyScalesHeatOnly(t *testing.T) {
	run := func(u fwsim.PinUse, crash string) *Report {
		return runMotor(t, &fwsim.Result{File: "a.bin", Simulated: true, Started: true, Seconds: 10, Crash: crash, Pins: []fwsim.PinUse{u}})
	}
	full := runMotor(t, nil)
	pwm := run(fwsim.PinUse{GPIO: 25, Mode: "pwm", PeakPct: 25}, "")

	// conduction loss: (3 A)² × 50 mΩ, times the duty
	if w := partW(full, "Q1"); math.Abs(w-0.45) > 1e-3 {
		t.Errorf("Q1 fully on: %.3f W, want 0.45", w)
	}
	if w := partW(pwm, "Q1"); math.Abs(w-0.1125) > 1e-3 {
		t.Errorf("Q1 at 25%%: %.4f W, want 0.1125", w)
	}
	// the DevKit is not switched by Q1: its regulator runs as before
	if a, b := partW(full, "U1"), partW(pwm, "U1"); a != b {
		t.Errorf("U1 changed from %.4f to %.4f W", a, b)
	}
	// I²R in the copper follows the RMS current, so it drops to about the duty
	if r := pwm.Thermal.CopperW / full.Thermal.CopperW; r < 0.2 || r > 0.3 {
		t.Errorf("copper loss ratio %.3f, want about 0.25", r)
	}
	if pwm.Thermal.MaxC >= full.Thermal.MaxC {
		t.Errorf("hotspot %.1f °C at 25%%, %.1f °C fully on", pwm.Thermal.MaxC, full.Thermal.MaxC)
	}
	// electrical results keep the peak current
	for _, n := range pwm.Power.Nets {
		if n.Net == "/MOT_N" && math.Abs(n.TotalA-3) > 1e-9 {
			t.Errorf("/MOT_N carries %.2f A in the DC result, want 3", n.TotalA)
		}
	}
	if !strings.Contains(strings.Join(pwm.Notes, "\n"), "Q1 25%") {
		t.Error("the report does not say which duty was used:", pwm.Notes)
	}

	// no reduction when the duty cannot be trusted
	for name, rep := range map[string]*Report{
		"crashed":     run(fwsim.PinUse{GPIO: 25, Mode: "pwm", PeakPct: 25}, "abort()"),
		"plain GPIO":  run(fwsim.PinUse{GPIO: 25, Mode: "gpio", PeakPct: 100}, ""),
		"never on":    run(fwsim.PinUse{GPIO: 25, Mode: "pwm", PeakPct: 0}, ""),
		"another pin": run(fwsim.PinUse{GPIO: 26, Mode: "pwm", PeakPct: 25}, ""),
	} {
		if w := partW(rep, "Q1"); math.Abs(w-0.45) > 1e-3 {
			t.Errorf("%s: Q1 %.4f W, want the full 0.45", name, w)
		}
	}
}
