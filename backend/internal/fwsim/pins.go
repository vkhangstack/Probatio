package fwsim

import (
	"bytes"
	"math"
	"sort"
	"strconv"
)

// PinUse is what the firmware did with one GPIO as an output during the simulation.
type PinUse struct {
	GPIO    int     `json:"gpio"`             // STM32: port·16 + pin, so PB3 is 19
	Mode    string  `json:"mode"`             // gpio | pwm | i2c | peripheral
	Signal  string  `json:"signal,omitempty"` // e.g. SDA
	PeakPct float64 `json:"peakPct"`          // highest duty seen; 100 for a GPIO set high
	FreqHz  float64 `json:"freqHz,omitempty"`
}

// ESP32 registers (Technical Reference Manual, GPIO and LED_PWM chapters).
const (
	gpioBase   = 0x3FF44000
	gpioFunc0  = gpioBase + 0x530 // GPIO_FUNCn_OUT_SEL_CFG_REG
	ledcBase   = 0x3FF59000
	ledcLow    = ledcBase + 0xA0 // low-speed channels follow the 8 high-speed ones
	ledcTimers = ledcBase + 0x140
	ledcEnd    = ledcTimers + 16*4
	sigGPIO    = 256
	sigLEDC    = 71 // ..86: high-speed 0-7, then low-speed 0-7
	numGPIO    = 40
)

// pins follows register writes and works out the state of every output.
type pins struct {
	enable, out uint64
	sel         [numGPIO]uint32
	chConf      [16]uint32
	chDuty      [16]uint32
	timer       [8]uint32
	use         map[int]*PinUse
}

func newPins() *pins {
	p := &pins{use: map[int]*PinUse{}}
	for i := range p.sel {
		p.sel[i] = sigGPIO // reset value
	}
	return p
}

var tracePrefix = []byte("memory_region_ops_write ")

// traceLine parses one QEMU trace line; ok is false for anything else.
func traceLine(l []byte) (addr, val uint32, ok bool) {
	if !bytes.HasPrefix(l, tracePrefix) {
		return 0, 0, false
	}
	field := func(key string) (uint32, bool) {
		_, rest, found := bytes.Cut(l, []byte(key))
		if !found {
			return 0, false
		}
		word, _, _ := bytes.Cut(rest, []byte(" "))
		v, err := strconv.ParseUint(string(word), 16, 64)
		return uint32(v), err == nil
	}
	if addr, ok = field(" addr 0x"); !ok {
		return 0, 0, false
	}
	val, ok = field(" value 0x")
	return addr, val, ok
}

func (p *pins) write(addr, v uint32) {
	lo, hi := uint64(v), uint64(v)<<32
	const low, high = uint64(0xFFFFFFFF), uint64(0xFF) << 32
	switch addr {
	case gpioBase + 0x04:
		p.out = p.out&^low | lo
	case gpioBase + 0x08:
		p.out |= lo
	case gpioBase + 0x0C:
		p.out &^= lo
	case gpioBase + 0x10:
		p.out = p.out&^high | hi&high
	case gpioBase + 0x14:
		p.out |= hi & high
	case gpioBase + 0x18:
		p.out &^= hi & high
	case gpioBase + 0x20:
		p.enable = p.enable&^low | lo
	case gpioBase + 0x24:
		p.enable |= lo
	case gpioBase + 0x28:
		p.enable &^= lo
	case gpioBase + 0x2C:
		p.enable = p.enable&^high | hi&high
	case gpioBase + 0x30:
		p.enable |= hi & high
	case gpioBase + 0x34:
		p.enable &^= hi & high
	default:
		switch {
		case addr >= gpioFunc0 && addr < gpioFunc0+numGPIO*4:
			// QEMU reads this register as 0, so a driver that only changes the output-enable
			// bits writes signal 0 back. Keep the signal that was really selected.
			old := &p.sel[(addr-gpioFunc0)/4]
			if v&0x1FF == 0 {
				v |= *old & 0x1FF
			}
			*old = v
		case addr >= ledcBase && addr < ledcTimers:
			ch, reg := (addr-ledcBase)/0x14, (addr-ledcBase)%0x14
			switch reg {
			case 0:
				p.chConf[ch] = v
			case 8:
				p.chDuty[ch] = v
			default:
				return
			}
		case addr >= ledcTimers && addr < ledcEnd && addr%8 == 0:
			p.timer[(addr-ledcTimers)/8] = v
		default:
			return
		}
	}
	p.observe()
}

func (p *pins) observe() {
	for g := 0; g < numGPIO; g++ {
		sel := p.sel[g]
		sig := int(sel & 0x1FF)
		enabled := p.enable>>g&1 == 1
		if sig != sigGPIO && sel>>10&1 == 0 { // the peripheral controls the output enable
			enabled = true
		}
		if sel>>11&1 == 1 {
			enabled = !enabled
		}
		if !enabled {
			continue
		}
		mode, name, pct, freq := "peripheral", "", 0.0, 0.0
		inverted := sel>>9&1 == 1
		switch {
		case sig == sigGPIO:
			mode = "gpio"
			if (p.out>>g&1 == 1) != inverted {
				pct = 100
			}
		case sig >= sigLEDC && sig < sigLEDC+16:
			mode = "pwm"
			pct, freq = p.ledc(sig - sigLEDC)
			if inverted {
				pct = 100 - pct
			}
		case sig == 29 || sig == 95:
			mode, name = "i2c", "SCL"
		case sig == 30 || sig == 96:
			mode, name = "i2c", "SDA"
		}
		u := p.use[g]
		if u == nil {
			u = &PinUse{GPIO: g, Mode: mode, Signal: name}
			p.use[g] = u
		} else if mode != "gpio" { // drivers park the pin as a GPIO first
			u.Mode, u.Signal = mode, name
		}
		u.PeakPct = math.Max(u.PeakPct, pct)
		if freq > 0 {
			u.FreqHz = freq
		}
	}
}

// ledc returns the duty (%) and frequency (Hz) of a LEDC channel.
func (p *pins) ledc(ch int) (pct, freq float64) {
	conf := p.chConf[ch]
	t := p.timer[ch/8*4+int(conf&3)]
	res, div := t&0x1F, float64(t>>5&0x3FFFF)/256
	if res == 0 {
		return 0, 0
	}
	clk := 80e6
	if t>>25&1 == 0 {
		clk = 1e6 // REF_TICK
	}
	if div > 0 {
		freq = math.Round(clk / div / float64(uint64(1)<<res))
	}
	if conf>>2&1 == 0 { // output off: idle level
		return float64(conf>>3&1) * 100, freq
	}
	pct = float64(p.chDuty[ch]) / 16 / float64(uint64(1)<<res) * 100
	return math.Round(math.Min(pct, 100)*10) / 10, freq
}

func (p *pins) list() []PinUse {
	out := make([]PinUse, 0, len(p.use))
	for _, u := range p.use {
		if u.GPIO >= 6 && u.GPIO <= 11 && u.Mode == "peripheral" {
			continue // the boot code driving the module's own flash
		}
		out = append(out, *u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].GPIO < out[j].GPIO })
	return out
}
