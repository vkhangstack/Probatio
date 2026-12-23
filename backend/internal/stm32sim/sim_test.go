package stm32sim

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func simulate(t *testing.T, part string, data []byte, seconds float64) (*Result, *Image) {
	t.Helper()
	chip, ok := FindChip(part)
	if !ok || !chip.Supported() {
		t.Fatalf("%s: %+v", part, chip)
	}
	img, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Run(context.Background(), chip, img, seconds, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	return r, img
}

func pinList(r *Result) string {
	var s []string
	for _, p := range r.Pins {
		x := fmt.Sprintf("%s %s", PinName(p.Pin), p.Mode)
		if p.Mode != "peripheral" {
			x += fmt.Sprintf(" %g", p.PeakPct)
		}
		if p.FreqHz > 0 {
			x += fmt.Sprintf("@%g", p.FreqHz)
		}
		s = append(s, x)
	}
	return strings.Join(s, ", ")
}

func TestRealFirmware(t *testing.T) {
	const halPins = "PA2 peripheral, PA6 pwm 80@1000, PA8 pwm 35@20000, PB6 peripheral, PB12 gpio 0, PC13 gpio 100"
	hal := []string{"i2c 0 ready 1", "adc 0", "float -4737", "sent by DMA", "dma done", "100ms: 100 updates"}
	for _, c := range []struct {
		file, part, pins, crash string
		console                 []string
	}{
		{"hal_f103.bin", "STM32F103C8T6", halPins, "", append(hal, "boot 72000000")},
		{"hal_g071.hex", "STM32G071RBT6", halPins, "", append(hal, "boot 64000000")},
		{"reg_f767.bin", "STM32F767ZIT6", "PA2 peripheral, PA6 pwm 25@2000, PB12 gpio 100, PC13 gpio 100", "interrupts off", []string{"100ms 200 updates, d=20000", "idr 1"}},
		{"freertos_f411.bin", "STM32F411CEU6", "PC13 gpio 100", "", []string{"a v=30", "got 5 at 500 w=11", "got 10 at 1000 w=86"}},
	} {
		t.Run(c.file, func(t *testing.T) {
			r, _ := simulate(t, c.part, testdata(t, c.file), 1.2)
			if got := pinList(r); got != c.pins {
				t.Errorf("pins:\n got %s\nwant %s", got, c.pins)
			}
			for _, s := range c.console {
				if !strings.Contains(r.Console, s) {
					t.Errorf("console lacks %q:\n%s", s, r.Console)
				}
			}
			if !r.Started || r.Reset || !strings.Contains(r.Crash, c.crash) || c.crash == "" && r.Crash != "" {
				t.Errorf("started %v, reset %v, crash %q", r.Started, r.Reset, r.Crash)
			}
		})
	}
}

// F4 firmware on an F1 never finds the clock controller where it expects it.
func TestFirmwareForAnotherFamily(t *testing.T) {
	r, _ := simulate(t, "STM32F103C8T6", testdata(t, "freertos_f411.bin"), 0.1)
	if r.Started {
		t.Errorf("started: %+v", r)
	}
}

func TestParse(t *testing.T) {
	bin := testdata(t, "hal_f103.bin")
	if img, err := Parse(bin); err != nil || img.Base != flashBase || img.Format != "bin" {
		t.Fatalf("%+v %v", img, err)
	}
	h := testdata(t, "hal_g071.hex")
	if img, err := Parse(h); err != nil || img.Base != flashBase || img.Format != "hex" {
		t.Fatalf("%v %v", img, err)
	}
	bad := []byte(strings.Replace(string(h), ":10", ":11", 1))
	for name, d := range map[string][]byte{"text": []byte(strings.Repeat("hello ", 100)), "short": bin[:64], "cut hex": h[:200], "bad hex": bad, "zeros": make([]byte, 4096), "empty": nil} {
		if img, err := Parse(d); err == nil {
			t.Errorf("%s accepted: %+v", name, img)
		}
	}
	// An application behind a 16 KB bootloader: the default handler's "b ." gives the address away.
	d := make([]byte, 0x400)
	put := func(o int, v uint32) { d[o], d[o+1], d[o+2], d[o+3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24) }
	put(0, 0x20005000)
	put(4, 0x08004201)
	for i := 8; i < 0xC0; i += 4 {
		put(i, 0x08004301)
	}
	put(0x300, 0xE7FE)
	if img, err := Parse(d); err != nil || img.Base != 0x08004000 {
		t.Errorf("bootloader offset: %+v %v", img, err)
	}
}

func TestFindChip(t *testing.T) {
	for _, c := range []struct {
		text, name string
		supported  bool
		pad, gpio  string
	}{
		{"STM32F103C8T6", "STM32F103C8T6", true, "29", "PA8"},
		{"stm32f103c8t", "STM32F103C8T", true, "29", "PA8"},
		{"STM32F103CBT7TR", "STM32F103CBT7TR", true, "8", "GND"},
		{"STM32F411CEUx", "STM32F411CEUX", true, "29", "PA8"},
		{"STM32G030F6P6", "STM32G030F6P6", true, "7", "PA0"},
		{"STM32F103C8", "STM32F103C8", true, "29", ""},
		{"STM32F103", "STM32F103", true, "29", ""},
		{"BluePill_STM32", "STM32F103C8T6", true, "", ""},
		{"NUCLEO64-F411RE", "STM32F411RE", true, "", ""},
		{"STM32H743VIT6", "STM32H743VIT6", false, "1", ""},
		{"STM32U575CIT6", "STM32U575CIT6", false, "1", ""},
		{"ESP32-WROOM-32", "", false, "", ""},
	} {
		chip, ok := FindChip(c.text)
		if ok != (c.name != "") || chip.Name != c.name || chip.Supported() != c.supported {
			t.Errorf("%s: %+v %v", c.text, chip, ok)
		}
		if got, _ := chip.Pad(c.pad); got != c.gpio {
			t.Errorf("%s pad %s: got %q, want %q", c.text, c.pad, got, c.gpio)
		}
	}
	// The N variants of some G0 parts have other pinouts.
	a, _ := FindChip("STM32G0B1CBT6")
	b, _ := FindChip("STM32G0B1CBT6N")
	if a.info == b.info {
		t.Error("STM32G0B1CBT6N uses the pinout of STM32G0B1CBT6")
	}
	for n, s := range map[int]string{0: "PA0", 19: "PB3", 45: "PC13"} {
		if g, ok := PinNumber(s); !ok || g != n || PinName(n) != s {
			t.Errorf("%s: %d %v", s, g, ok)
		}
	}
	if _, ok := PinNumber("PA18"); ok {
		t.Error("PA18 accepted")
	}
	if g, _ := PinNumber("PC13-TAMPER-RTC"); g != 45 {
		t.Error("PC13-TAMPER-RTC")
	}
}
