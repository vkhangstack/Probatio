package analysis

import (
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"testing"

	"boardcheck/internal/fwsim"
	"boardcheck/internal/kicad"
)

// stm32Board has an STM32F103C8T6 (LQFP-48) whose PA8 switches a motor on J1 through R1 and Q1.
// funcs adds KiCad pin names to the pads instead of relying on the pad numbers.
func stm32Board(value string, funcs bool, gate int) string {
	var b strings.Builder
	nets := []string{"", "GND", "+3V3", "+12V", "/PWM", "/GATE", "/MOTOR", "/LED"}
	b.WriteString(`(kicad_pcb (version 20240108) (generator "test") (general (thickness 1.6))
 (layers (0 "F.Cu" signal) (31 "B.Cu" signal) (44 "Edge.Cuts" user))` + "\n")
	for i, n := range nets {
		fmt.Fprintf(&b, " (net %d %q)\n", i, n)
	}
	pad := func(num string, x, y float64, net int, extra string) string {
		return fmt.Sprintf(`(pad "%s" smd rect (at %g %g) (size 0.9 0.9) (layers "F.Cu") (net %d %q)%s)`, num, x, y, net, nets[net], extra)
	}
	fp := func(ref, val, lib string, x, y float64, pads ...string) {
		fmt.Fprintf(&b, ` (footprint "%s" (layer "F.Cu") (at %g %g) (property "Reference" %q (at 0 0) (layer "F.SilkS")) (property "Value" %q (at 0 0) (layer "F.Fab")) %s)`+"\n", lib, x, y, ref, val, strings.Join(pads, " "))
	}
	var mcu []string
	for n := 1; n <= 48; n++ {
		net := 0
		switch n {
		case 8, 23, 35, 47:
			net = 1
		case 1, 9, 24, 36, 48:
			net = 2
		case 2: // PC13
			net = 7
		case gate:
			net = 4
		}
		extra := ""
		if funcs && n == 29 {
			extra = ` (pinfunction "PA8")`
		}
		mcu = append(mcu, pad(fmt.Sprint(n), float64((n-1)%12)*1.2-6.6, float64((n-1)/12)*3-4.5, net, extra))
	}
	fp("U1", value, "Package_QFP:LQFP-48", 20, 20, mcu...)
	fp("R1", "100", "R_0603", 35, 20, pad("1", -1, 0, 4, ""), pad("2", 1, 0, 5, ""))
	fp("Q1", "AO3400", "SOT-23", 42, 20, pad("1", -1, -1, 5, ""), pad("2", -1, 1, 1, ""), pad("3", 1, 0, 6, ""))
	fp("J1", "MOTOR", "Conn_2", 55, 20, pad("1", 0, -3, 3, ""), pad("2", 0, 3, 6, ""))
	fp("J2", "12V IN", "Conn_2", 55, 35, pad("1", 0, -3, 3, ""), pad("2", 0, 3, 1, ""))
	seg := func(x1, y1, x2, y2 float64, net int) {
		fmt.Fprintf(&b, ` (segment (start %g %g) (end %g %g) (width 2) (layer "F.Cu") (net %d))`+"\n", x1, y1, x2, y2, net)
	}
	seg(43, 20, 55, 23, 6)
	seg(55, 17, 58, 17, 3)
	seg(58, 17, 58, 32, 3)
	seg(58, 32, 55, 32, 3)
	seg(41, 21, 41, 38, 1)
	seg(41, 38, 55, 38, 1)
	b.WriteString(` (gr_rect (start 0 0) (end 65 45) (layer "Edge.Cuts") (width 0.1))` + "\n)\n")
	return b.String()
}

func stm32Firmware(t *testing.T, name string) []byte {
	t.Helper()
	f, err := os.Open("../stm32sim/testdata/" + name + ".gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	d, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func runSTM32(t *testing.T, pcb, file string, amps float64) *Report {
	t.Helper()
	in := Input{PCB: []byte(pcb)}
	if amps > 0 {
		in.Scenario.Loads = []Load{{Ref: "J1", Net: "+12V", ReturnNet: "/MOTOR", CurrentA: amps}}
	}
	if file != "" {
		fw, err := fwsim.Config{}.Run(context.Background(), file, stm32Firmware(t, file), STM32Part(in.PCB))
		if err != nil {
			t.Fatal(err)
		}
		in.Firmware = fw
	}
	rep, err := Run(in)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

// q1Ron is the AO3400's datasheet limit at the 3.3 V gate drive of an MCU pin.
const q1Ron = 0.052

func q1Watts(rep *Report) float64 {
	for _, p := range rep.Thermal.Parts {
		if p.Ref == "Q1" {
			return p.PowerW
		}
	}
	return 0
}

func noteCodes(rep *Report) string {
	var s []string
	for _, n := range rep.NoteMsgs {
		s = append(s, n.Code)
	}
	return strings.Join(s, " ")
}

// The firmware runs PA8 at 35 % and 20 kHz, so Q1 carries 3 A for 35 % of the time.
func TestSTM32FirmwareDrivesBoard(t *testing.T) {
	for _, funcs := range []bool{false, true} {
		rep := runSTM32(t, stm32Board("STM32F103C8T6", funcs, 29), "hal_f103.bin", 3)
		if rep.Firmware == nil || rep.Firmware.PinMap != "U1 (STM32F103C8T6)" {
			t.Fatalf("pin map: %+v", rep.Firmware)
		}
		var gate FwOutput
		for _, o := range rep.Firmware.Outputs {
			if o.Name == "PA8" {
				gate = o
			}
		}
		if gate.Pin != "U1.29" || gate.Net != "/PWM" || gate.Drives != "Q1" || gate.Mode != "pwm" || gate.PeakPct != 35 || gate.LoadA != 3 {
			t.Errorf("PA8: %+v", gate)
		}
		if got, want := q1Watts(rep), 9*q1Ron*0.35; math.Abs(got-want) > 0.001 {
			t.Errorf("Q1 heat %.4f W, want I²·R·D = %.4f W", got, want)
		}
		if !strings.Contains(noteCodes(rep), "note.fw.stm32") || !strings.Contains(noteCodes(rep), "note.fw.duty") {
			t.Error("notes:", noteCodes(rep))
		}
		want := "fw.unconnected.stm32.PA2 fw.unconnected.stm32.PA6 fw.unconnected.stm32.PB12 fw.unconnected.stm32.PB6"
		if funcs { // only PA8 is named on the pads, so nothing is known about the others
			want = ""
		}
		if got := fwCodes(rep); got != want {
			t.Errorf("findings:\n got %s\nwant %s", got, want)
		}
	}
}

func TestSTM32Findings(t *testing.T) {
	good := stm32Board("STM32F103C8T6", false, 29)
	for _, c := range []struct {
		name, pcb, file, want, note string
		amps                        float64
	}{
		{"gate on a pin the firmware leaves alone", stm32Board("STM32F103C8T6", false, 30), "hal_f103.bin", "fw.undriven.stm32.PA9", "note.fw.full", 3},
		{"no load", good, "hal_f103.bin", "fw.noload.stm32.PA8", "", 0},
		{"built for F4", good, "freertos_f411.bin", "fw.wrong_family.boot", "", 3},
		{"no STM32 on the board", stm32Board("ATMEGA328P", false, 29), "hal_f103.bin", "fw.wrong_mcu.mcu", "", 3},
		{"unsupported family", stm32Board("STM32H743VIT6", false, 29), "hal_f103.bin", "", "note.fw.unsupported", 3},
		{"package unknown", stm32Board("STM32F103", false, 29), "hal_f103.bin", "", "note.fw.nomap.stm32", 3},
	} {
		t.Run(c.name, func(t *testing.T) {
			rep := runSTM32(t, c.pcb, c.file, c.amps)
			if got := fwCodes(rep); !strings.Contains(got, c.want) || c.want == "" && got != "" {
				t.Errorf("findings %q, want %q", got, c.want)
			}
			if !strings.Contains(noteCodes(rep), c.note) {
				t.Errorf("notes %q, want %q", noteCodes(rep), c.note)
			}
			for _, f := range rep.Findings {
				if f.Category == "firmware" && strings.Contains(f.Title+f.Detail+f.Fix, "{") {
					t.Errorf("%s has an unfilled placeholder: %s %s", f.ID, f.Title, f.Detail)
				}
			}
			if full := 9 * q1Ron; c.amps > 0 && math.Abs(q1Watts(rep)-full) > 0.001 {
				t.Errorf("Q1 heat %.3f W, want the full %.3f W", q1Watts(rep), full)
			}
		})
	}
}

func TestSTM32PinoutContradictingBoard(t *testing.T) {
	// Pad 8 is VSS; a board with a signal there has another part or package.
	pcb := strings.Replace(stm32Board("STM32F103C8T6", false, 29), `(pad "8" smd rect (at 1.8 -4.5) (size 0.9 0.9) (layers "F.Cu") (net 1 "GND"))`, `(pad "8" smd rect (at 1.8 -4.5) (size 0.9 0.9) (layers "F.Cu") (net 7 "/LED"))`, 1)
	b, err := kicad.ParseBoard(pcb)
	if err != nil {
		t.Fatal(err)
	}
	if b.FootprintByRef("U1").Pads[7].Net != "/LED" {
		t.Fatal("test board was not edited")
	}
	if pads, _ := stm32Pads(b); pads != nil {
		t.Error("contradicting pinout accepted")
	}
}

func TestESP32FirmwareOnSTM32Board(t *testing.T) {
	rep, err := Run(Input{PCB: []byte(stm32Board("STM32F103C8T6", false, 29)), Firmware: &fwsim.Result{File: "a.bin", Image: &fwsim.Image{MCU: fwsim.ESP32}, Simulated: true, Started: true}})
	if err != nil {
		t.Fatal(err)
	}
	if got := fwCodes(rep); got != "fw.wrong_mcu.mcu" {
		t.Error(got)
	}
}
