package analysis

import (
	"fmt"

	"boardcheck/internal/bom"
	"boardcheck/internal/fwsim"
	"boardcheck/internal/kicad"
	"boardcheck/internal/stm32sim"
)

// pinMap places the GPIOs of the microcontroller a firmware is built for on the board.
type pinMap struct {
	mcu    string // fwsim.ESP32 or fwsim.STM32
	source string // part the pins were mapped through
	pads   map[int]*kicad.Pad
}

// firmwarePins returns the pin map that belongs to a firmware image; pads is nil when the board
// has no such microcontroller or its pins are not known.
func firmwarePins(b *kicad.Board, mods []Module, fw *fwsim.Result) pinMap {
	if fw.Image != nil && fw.Image.MCU == fwsim.STM32 {
		pads, source := stm32Pads(b)
		return pinMap{fwsim.STM32, source, pads}
	}
	pads, source := gpioPads(b, mods)
	return pinMap{fwsim.ESP32, source, pads}
}

func (m pinMap) count() int {
	if m.mcu == fwsim.STM32 {
		return 11 * 16 // ports A-K
	}
	return 40
}

func (m pinMap) name(g int) string {
	if m.mcu == fwsim.STM32 {
		return stm32sim.PinName(g)
	}
	return fmt.Sprintf("GPIO%d", g)
}

func (m pinMap) inputOnly(g int) bool { return m.mcu == fwsim.ESP32 && g >= 34 }
func (m pinMap) flash(g int) bool     { return m.mcu == fwsim.ESP32 && g >= 6 && g <= 11 }
func (m pinMap) console(g int) bool   { return m.mcu == fwsim.ESP32 && (g == 1 || g == 3) }

// debug reports the SWD pins of an STM32, PA13 and PA14.
func (m pinMap) debug(g int) bool { return m.mcu == fwsim.STM32 && (g == 13 || g == 14) }

// spare reports ESP32 pins that firmware may drive on a board that does not connect them:
// 1 and 3 are the console, 2 the DevKit's LED, 0 the boot button, 6-11 the flash.
func (m pinMap) spare(g int) bool { return m.mcu == fwsim.ESP32 && (g <= 3 || m.flash(g)) }

// stm32On returns the board's STM32 (a chip, or a plug-in board such as a Blue Pill). One whose
// pins can be mapped is preferred.
func stm32On(b *kicad.Board) (*kicad.Footprint, stm32sim.Chip) {
	var part *kicad.Footprint
	var chip stm32sim.Chip
	best := -1
	for _, f := range b.Footprints {
		switch bom.Prefix(f.Ref) {
		case "C", "R", "L", "D", "Q", "TP", "H", "FID":
			continue
		}
		c, ok := stm32sim.FindChip(f.Value)
		if !ok {
			c, ok = stm32sim.FindChip(f.Lib)
		}
		if !ok {
			continue
		}
		rank := len(f.Pads)
		if c.Supported() {
			rank += 1000
		}
		if rank > best {
			part, chip, best = f, c, rank
		}
	}
	return part, chip
}

// STM32Part names the STM32 on a board, for running firmware as that part. It returns "" when
// there is none or the file cannot be read.
func STM32Part(pcb []byte) string {
	b, err := kicad.ParseBoard(string(pcb))
	if err != nil {
		return ""
	}
	_, c := stm32On(b)
	return c.Name
}

// stm32Pads maps GPIOs (port·16 + pin) to pads: by the pin names KiCad stores in the footprint,
// or else by pad number and ST's pinout for the part. It returns nil when the pinout
// contradicts the board's ground pins, or when nothing gives the pins away.
func stm32Pads(b *kicad.Board) (map[int]*kicad.Pad, string) {
	f, chip := stm32On(b)
	if f == nil {
		return nil, ""
	}
	source := fmt.Sprintf("%s (%s)", f.Ref, chip.Name)
	out := map[int]*kicad.Pad{}
	for _, p := range f.Pads {
		if g, ok := stm32sim.PinNumber(p.Func); ok {
			out[g] = p
		}
	}
	if len(out) > 0 {
		return out, source
	}
	for _, p := range f.Pads {
		name, _ := chip.Pad(p.Number)
		if name == "GND" && isUsedNet(p.Net) && !IsGround(p.Net) || name == "VDD" && IsGround(p.Net) {
			return nil, ""
		}
		if g, ok := stm32sim.PinNumber(name); ok {
			out[g] = p
		}
	}
	if len(out) == 0 {
		return nil, ""
	}
	return out, source
}
