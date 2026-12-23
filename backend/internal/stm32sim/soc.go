package stm32sim

import (
	"math"
	"strconv"
	"strings"
)

// soc models the peripherals that decide how firmware drives its pins: GPIO, timers, clocks,
// SysTick, NVIC and UART output. Other registers read back what was written, and the status
// flags that drivers wait for during start-up are set.
type soc struct {
	*cpu
	family string
	regs   map[uint32]uint32 // every peripheral register, by word address
	irq    map[string]uint32
	af     map[string]map[string]string

	gpioBase, gpioStep uint32
	gpioEnd            uint32
	dma                []*dmaChannel
	rcc                uint32
	timers             []*timer
	timerAt            map[uint32]*timer // by base address
	uartAt             map[uint32]*uart
	spiAt, i2cAt       map[uint32]bool
	adcAt              map[uint32]bool
	console            []byte

	tickCtrl, tickLoad uint32
	tickStart          uint64
	tickNext           uint64
	tickFlag           bool

	clocked bool   // the firmware used the RCC, as all firmware for this family does
	settle  uint64 // when to look at the PWM outputs after a register change
	use     map[int]*PinUse
	hclk    float64
}

// PinUse is what the firmware did with one GPIO as an output.
type PinUse struct {
	Pin     int
	Mode    string // gpio | pwm | peripheral
	PeakPct float64
	FreqHz  float64
}

type timer struct {
	n      int
	base   uint32
	start  uint64 // cycle at which the counter was 0
	stopAt uint32 // counter value while stopped
	next   uint64 // next update
	cc     [4]uint64
	up, cp uint32 // IRQ numbers
}

type uart struct {
	irq  uint32
	old  bool // F1/F4 register layout
	base uint32
}

const maxConsole = 64 << 10

func newSoC(c *cpu, chip Chip) *soc {
	f := chip.info.Family
	s := &soc{cpu: c, family: f, regs: map[uint32]uint32{}, irq: tables().IRQ[f], af: tables().AF[chip.info.AF],
		timerAt: map[uint32]*timer{}, uartAt: map[uint32]*uart{}, spiAt: map[uint32]bool{}, i2cAt: map[uint32]bool{}, adcAt: map[uint32]bool{},
		use: map[int]*PinUse{}, tickNext: noEvent, settle: noEvent, hclk: 8e6}
	f47 := f == "F4" || f == "F7"
	s.rcc, s.gpioStep = 0x40021000, 0x400
	switch {
	case f == "F1":
		s.gpioBase = 0x40010800
	case f47:
		s.gpioBase, s.rcc, s.hclk = 0x40020000, 0x40023800, 16e6
	case f == "G0":
		s.gpioBase, s.hclk = 0x50000000, 16e6
	default:
		s.gpioBase = 0x48000000
	}
	if f == "G4" {
		s.hclk = 16e6
	} else if f == "L4" {
		s.hclk = 4e6
	}
	s.gpioEnd = s.gpioBase + 11*s.gpioStep
	if f == "F1" {
		s.gpioEnd = s.gpioBase + 7*s.gpioStep
	}
	s.addDMA()
	// reset values: port A and B carry the debug pins
	if f != "F1" {
		s.regs[s.gpioBase], s.regs[s.gpioBase+s.gpioStep] = 0xA8000000, 0x280
		if f == "L4" || f == "G4" || f == "G0" {
			for p := uint32(0); p < 11; p++ {
				s.regs[s.gpioBase+p*s.gpioStep] = 0xFFFFFFFF
			}
			s.regs[s.gpioBase], s.regs[s.gpioBase+s.gpioStep] = 0xABFFFFFF, 0xFFFFFEBF
		}
	} else {
		for p := uint32(0); p < 7; p++ {
			s.regs[s.gpioBase+p*0x400], s.regs[s.gpioBase+p*0x400+4] = 0x44444444, 0x44444444
		}
	}

	addT := func(n int, base uint32) {
		t := &timer{n: n, base: base, next: noEvent}
		for i := range t.cc {
			t.cc[i] = noEvent
		}
		name := "TIM" + strconv.Itoa(n)
		t.up, t.cp = s.irq[name+"_UP"], s.irq[name+"_CC"]
		if t.up == 0 {
			t.up, t.cp = s.irq[name], s.irq[name]
		}
		s.timers = append(s.timers, t)
		s.timerAt[base] = t
	}
	for n := 2; n <= 7; n++ {
		addT(n, 0x40000000+uint32(n-2)*0x400)
	}
	apb2 := map[int]uint32{1: 0x12C00, 8: 0x13400, 15: 0x14000, 16: 0x14400, 17: 0x14800, 20: 0x15000}
	switch {
	case f == "F1":
		apb2 = map[int]uint32{1: 0x12C00, 8: 0x13400, 15: 0x14000, 16: 0x14400, 17: 0x14800, 9: 0x14C00, 10: 0x15000, 11: 0x15400}
	case f47:
		apb2 = map[int]uint32{1: 0x10000, 8: 0x10400, 9: 0x14000, 10: 0x14400, 11: 0x14800}
	}
	for n, off := range apb2 {
		addT(n, 0x40000000+off)
	}
	for n := 12; n <= 14; n++ {
		addT(n, 0x40001800+uint32(n-12)*0x400)
	}

	u1 := map[int]uint32{1: 0x40013800, 2: 0x40004400, 3: 0x40004800, 4: 0x40004C00, 5: 0x40005000}
	if f47 {
		u1[1], u1[6], u1[7], u1[8] = 0x40011000, 0x40011400, 0x40007800, 0x40007C00
	}
	for n, base := range u1 {
		s.uartAt[base] = &uart{irq: s.irq["UART"+strconv.Itoa(n)], old: f == "F1" || f == "F4", base: base}
	}
	if q := s.irq["LPUART1"]; q != 0 {
		s.uartAt[0x40008000] = &uart{irq: q, base: 0x40008000}
	}
	for _, a := range []uint32{0x40013000, 0x40003800, 0x40003C00, 0x40013400} {
		if s.timerAt[a] == nil {
			s.spiAt[a] = true
		}
	}
	for _, a := range []uint32{0x40005400, 0x40005800, 0x40005C00, 0x40007800, 0x40008400, 0x40006000} {
		if s.uartAt[a] == nil {
			s.i2cAt[a] = true
		}
	}
	switch {
	case f == "F1":
		s.adcAt[0x40012400], s.adcAt[0x40012800], s.adcAt[0x40013C00] = true, true, true
	case f47:
		s.adcAt[0x40012000] = true
	case f == "F0" || f == "G0":
		s.adcAt[0x40012400] = true
	case f == "L4":
		s.adcAt[0x50040000] = true
	default:
		s.adcAt[0x50000000], s.adcAt[0x50000400] = true, true
	}
	return s
}

// ---- register access ----

func (s *soc) read(addr, size uint32) (uint32, bool) {
	if a, bit, ok := s.bitband(addr); ok {
		return s.load(a&^3, 4) >> bit & 1, true
	}
	if !mapped(addr) {
		return 0, false
	}
	v := s.readWord(addr &^ 3)
	switch v >>= addr & 3 * 8; size {
	case 1:
		v &= 0xFF
	case 2:
		v &= 0xFFFF
	}
	return v, true
}

func mapped(a uint32) bool {
	// peripherals, FMC bank 1 and its registers, the core's own registers, system memory
	return a >= 0x40000000 && a < 0x70000000 || a>>16 == 0xA000 || a>>20 == 0xE00 || a >= 0x1FFF0000 && a < 0x20000000
}

// bitband resolves the bit-band aliases of the Cortex-M3/M4.
func (s *soc) bitband(a uint32) (target, bit uint32, ok bool) {
	if a>>25 != 0x21 && a>>25 != 0x11 {
		return
	}
	off := a & 0x1FFFFFF
	return a&0xF0000000 + off>>5, off >> 2 & 7, true
}

func (s *soc) write(addr, v, size uint32) bool {
	if a, bit, ok := s.bitband(addr); ok {
		w := a &^ 3
		bit += a & 3 * 8
		s.store(w, s.load(w, 4)&^(1<<bit)|v&1<<bit, 4)
		return true
	}
	if !mapped(addr) {
		return false
	}
	w := addr &^ 3
	if size < 4 {
		if u := s.uartAt[w&^0x3FF]; u != nil && w-u.base == u.tdr() {
			s.writeWord(w, v)
			return true
		}
		sh := addr & 3 * 8
		mask := uint32(1)<<(size*8) - 1
		old := s.regs[w]
		if w>>12 == 0xE000E {
			old = s.readWord(w)
			if w&0xFFF < 0x400 && w&0xFFF >= 0x100 {
				old = 0 // set/clear registers
			}
		}
		if off := w - s.gpioBase; off < s.gpioEnd-s.gpioBase && (off&0x3FF == 0x18 || off&0x3FF == 0x28 || off&0x3FF == 0x10 || off&0x3FF == 0x14 && s.family == "F1") {
			old = 0 // BSRR, BRR
		}
		v = old&^(mask<<sh) | v&mask<<sh
	}
	s.writeWord(w, v)
	return true
}

func (s *soc) readWord(a uint32) uint32 {
	if a>>12 == 0xE000E {
		return s.readSCS(a & 0xFFF)
	}
	if a == 0xE0001004 {
		return uint32(s.cycles) // DWT cycle counter
	}
	if a>>16 == 0x1FFF {
		return 0x06000600 // factory calibration: any non-zero value
	}
	v := s.regs[a]
	base := a &^ 0x3FF
	off := a & 0x3FF
	switch {
	case a-s.gpioBase < s.gpioEnd-s.gpioBase:
		return s.readGPIO(a, v)
	case base == s.rcc:
		return s.readRCC(off, v)
	case s.timerAt[base] != nil && off == 0x24:
		return s.counter(s.timerAt[base])
	case s.uartAt[base] != nil:
		u := s.uartAt[base]
		if u.old && off == 0 {
			return 0xC0 // TXE, TC
		}
		if !u.old && off == 0x1C {
			return 0x6000C0 // TXE, TC, TEACK, REACK
		}
		if !u.old && off == 0x24 || u.old && off == 4 {
			return 0
		}
	case s.spiAt[base] && off == 8:
		return v&1 | 2 // TXE
	case s.spiAt[base] && off == 0xC:
		s.regs[base+8] &^= 1
		return 0
	case s.i2cAt[base]:
		return s.readI2C(base, off, v)
	case s.adcAt[base]:
		return s.readADC(base, off, v)
	case base == 0x40007000: // PWR
		if off == 4 && (s.family == "F4" || s.family == "F7") {
			return v | 1<<14 | s.regs[base]&(3<<16)
		}
	case base == 0x40002800: // RTC
		if s.family == "F1" {
			if off == 4 {
				return v | 0x28
			}
		} else if off == 0xC {
			return v | 0x67
		}
	case base == 0x40006400 || base == 0x40006800: // bxCAN
		if off == 4 {
			return s.regs[base] & 3
		}
	case a == 0x50000010 && s.gpioBase != 0x50000000: // USB OTG: idle, resets and flushes done
		return v&^0x31 | 1<<31
	case a == 0x50060804 || a == 0x40080004: // RNG
		return 1
	case a == 0x50060808:
		return uint32(s.cycles * 2654435761)
	case base == 0x40022000 || base == 0x40023C00: // FLASH: never busy
		if off == 0xC || off == 0x10 && s.family != "F1" && s.family != "F0" && s.family != "F3" && base == 0x40022000 {
			return 0
		}
	}
	return v
}

func (s *soc) writeWord(a, v uint32) {
	if a>>12 == 0xE000E {
		s.writeSCS(a&0xFFF, v)
		return
	}
	base := a &^ 0x3FF
	off := a & 0x3FF
	switch {
	case a-s.gpioBase < s.gpioEnd-s.gpioBase:
		s.writeGPIO(a, v)
		return
	case s.timerAt[base] != nil:
		s.writeTimer(s.timerAt[base], off, v)
		return
	case s.uartAt[base] != nil:
		u := s.uartAt[base]
		if off == u.tdr() {
			if len(s.console) < maxConsole {
				s.console = append(s.console, byte(v))
			}
			s.uartIRQ(u)
			return
		}
		s.regs[a] = v
		if off == u.cr1() {
			s.uartIRQ(u)
		}
		return
	case s.spiAt[base] && off == 0xC:
		s.regs[base+8] |= 1 // a byte comes back for each one sent
		return
	case s.i2cAt[base]:
		s.writeI2C(base, off, v)
		return
	case s.adcAt[base]:
		s.writeADC(base, off, v)
		return
	}
	if base == s.rcc {
		s.clocked = true
	}
	if s.dmaWrite(a, v) {
		return
	}
	if len(s.regs) > 1<<16 {
		s.fail("HardFault: the firmware is overwriting peripheral space at 0x%08x", s.r[15])
	}
	s.regs[a] = v
	if s.family == "F1" && base == 0x40010000 {
		s.touch() // AFIO remap
	}
}

// mirror copies "enable" bits to the "ready" bits next to them.
func mirror(v uint32, pairs ...uint32) uint32 {
	for i := 0; i < len(pairs); i += 2 {
		v = v&^(1<<pairs[i+1]) | v>>pairs[i]&1<<pairs[i+1]
	}
	return v
}

func (s *soc) readRCC(off, v uint32) uint32 {
	gen2 := s.family == "L4" || s.family == "G4" || s.family == "G0"
	if off == 0 {
		if gen2 {
			hsi := uint32(1 << 8)
			if s.family == "L4" {
				hsi = 1
			}
			return mirror(v|hsi, 8, 10, 16, 17, 24, 25, 26, 27, 28, 29, 0, 1)
		}
		return mirror(v|1, 0, 1, 16, 17, 24, 25, 26, 27, 28, 29)
	}
	cfgr, csr, bdcr := uint32(4), uint32(0x24), uint32(0x20)
	switch s.family {
	case "F4", "F7":
		cfgr, csr, bdcr = 8, 0x74, 0x70
	case "L4", "G4":
		cfgr, csr, bdcr = 8, 0x94, 0x90
	case "G0":
		cfgr, csr, bdcr = 8, 0x60, 0x5C
	}
	switch off {
	case cfgr:
		if s.family == "G0" {
			return v&^0x38 | v&7<<3
		}
		return v&^0xC | v&3<<2
	case csr, bdcr:
		return mirror(v, 0, 1)
	case 0x34:
		if s.family == "F0" {
			return mirror(v, 0, 1, 16, 17)
		}
	case 0x98:
		return mirror(v, 0, 1)
	}
	return v
}

// ---- system control space ----

func (s *soc) readSCS(off uint32) uint32 {
	switch {
	case off == 0x10:
		v := s.tickCtrl
		if s.tickFlag {
			v |= 1 << 16
			s.tickFlag = false
		}
		return v
	case off == 0x14:
		return s.tickLoad
	case off == 0x18:
		if s.tickCtrl&1 == 0 || s.tickLoad == 0 {
			return 0
		}
		return s.tickLoad - uint32((s.cycles-s.tickStart)/s.tickDiv()%uint64(s.tickLoad+1))
	case off >= 0x100 && off < 0x200:
		return s.irqWord(&s.enable, off&0x1C/4)
	case off >= 0x200 && off < 0x300:
		return s.irqWord(&s.pend, off&0x1C/4)
	case off >= 0x400 && off < 0x4F0:
		return s.prio4(16 + off - 0x400)
	case off == 0xD00:
		if id, ok := map[string]uint32{"F0": 0x410CC200, "G0": 0x410CC601, "F1": 0x412FC231, "F7": 0x411FC271}[s.family]; ok {
			return id
		}
		return 0x410FC241
	case off == 0xD04:
		v := s.ipsr
		if s.pend[0]&(1<<excPendSV) != 0 {
			v |= 1 << 28
		}
		if s.pend[0]&(1<<excSysTick) != 0 {
			v |= 1 << 26
		}
		return v
	case off == 0xD08:
		return s.vtor
	case off == 0xD0C:
		return s.regs[0xE000ED0C]&0x700 | 0xFA050000
	case off >= 0xD18 && off < 0xD24:
		return s.prio4(4 + off - 0xD18)
	}
	return s.regs[0xE000E000|off]
}

// irqWord shifts exception numbers (which start 16 below the IRQs) into an NVIC register.
func (s *soc) irqWord(b *[8]uint32, i uint32) uint32 {
	v := b[i] >> 16
	if i < 7 {
		v |= b[i+1] << 16
	}
	return v
}

func (s *soc) prio4(e uint32) uint32 {
	return uint32(s.prio[e]) | uint32(s.prio[e+1])<<8 | uint32(s.prio[e+2])<<16 | uint32(s.prio[e+3])<<24
}

func (s *soc) tickDiv() uint64 {
	if s.tickCtrl&4 == 0 {
		return 8
	}
	return 1
}

func (s *soc) writeSCS(off, v uint32) {
	s.recheck = true
	bitsOf := func(f func(uint32)) {
		for i := uint32(0); i < 32; i++ {
			if v>>i&1 == 1 {
				if e := 16 + off&0x1C*8 + i; e < 256 {
					f(e)
				}
			}
		}
	}
	switch {
	case off == 0x10:
		was := s.tickCtrl
		s.tickCtrl = v & 7
		if was&1 != v&1 || was&4 != v&4 {
			s.startTick()
		}
	case off == 0x14:
		s.tickLoad = v & 0xFFFFFF
		if s.tickCtrl&1 != 0 {
			s.startTick()
		}
		if hz := float64(s.tickLoad+1) * 1000; hz >= 1e6 && hz <= 6e8 {
			s.hclk = hz // firmware sets a 1 ms tick, so this is its core clock
		}
	case off == 0x18:
		s.tickFlag = false
		s.startTick()
	case off >= 0x100 && off < 0x180:
		bitsOf(func(e uint32) { s.enable[e/32] |= 1 << (e % 32) })
	case off >= 0x180 && off < 0x200:
		bitsOf(func(e uint32) { s.enable[e/32] &^= 1 << (e % 32) })
	case off >= 0x200 && off < 0x280:
		bitsOf(s.setPend)
	case off >= 0x280 && off < 0x300:
		bitsOf(s.clearPend)
	case off >= 0x400 && off < 0x4F0:
		s.setPrio(16+off-0x400, v)
	case off == 0xD04:
		if v>>28&1 == 1 {
			s.setPend(excPendSV)
		}
		if v>>27&1 == 1 {
			s.clearPend(excPendSV)
		}
		if v>>26&1 == 1 {
			s.setPend(excSysTick)
		}
		if v>>25&1 == 1 {
			s.clearPend(excSysTick)
		}
	case off == 0xD08:
		s.vtor = v &^ 0x7F
	case off == 0xD0C:
		s.regs[0xE000ED0C] = v
		if v>>16 == 0x5FA && v&4 != 0 {
			panic(stop{resetReason})
		}
	case off >= 0xD18 && off < 0xD24:
		s.setPrio(4+off-0xD18, v)
	case off == 0xF00:
		s.setPend(16 + v&0xEF)
	default:
		s.regs[0xE000E000|off] = v
	}
}

func (s *soc) setPrio(e, v uint32) {
	for i := uint32(0); i < 4; i++ {
		s.prio[e+i] = uint8(v>>(8*i)) & 0xF0
	}
}

func (s *soc) startTick() {
	s.tickStart = s.cycles
	s.tickNext = noEvent
	if s.tickCtrl&1 != 0 && s.tickLoad != 0 {
		s.tickNext = s.cycles + uint64(s.tickLoad+1)*s.tickDiv()
	}
	s.schedule()
}

// schedule finds the next time something happens on its own.
func (s *soc) schedule() {
	n := min(s.tickNext, s.settle)
	for _, t := range s.timers {
		n = min(n, t.next, t.cc[0], t.cc[1], t.cc[2], t.cc[3])
	}
	for _, d := range s.dma {
		n = min(n, d.at)
	}
	s.nextEvent = n
}

func (s *soc) event() {
	now := s.cycles
	if now >= s.tickNext {
		s.tickFlag = true
		p := uint64(s.tickLoad+1) * s.tickDiv()
		s.tickNext += (now-s.tickNext)/p*p + p
		if s.tickCtrl&2 != 0 {
			s.setPend(excSysTick)
		}
	}
	for _, t := range s.timers {
		if now >= t.next {
			s.regs[t.base+0x10] |= 1
			if p := s.period(t); s.regs[t.base]&8 != 0 { // one-pulse mode
				s.regs[t.base] &^= 1
				t.stopAt, t.next = 0, noEvent
				s.touch()
			} else {
				t.next += (now-t.next)/p*p + p
			}
			s.timerIRQ(t)
		}
		for i := range t.cc {
			if now >= t.cc[i] {
				p := s.period(t)
				t.cc[i] += (now-t.cc[i])/p*p + p
				s.regs[t.base+0x10] |= 2 << i
				s.timerIRQ(t)
			}
		}
	}
	for _, d := range s.dma {
		if now >= d.at {
			s.dmaRun(d)
		}
	}
	if now >= s.settle {
		s.settle = noEvent
		s.observePWM()
	}
	s.schedule()
}

// touch looks at the PWM outputs a little later, once a group of register writes is complete.
func (s *soc) touch() {
	if s.settle == noEvent {
		s.settle = s.cycles + 1000
		s.nextEvent = min(s.nextEvent, s.settle)
	}
}

// ---- timers ----

func (s *soc) tick(t *timer) uint64 { return uint64(s.regs[t.base+0x28]&0xFFFF) + 1 } // cycles per count

func (s *soc) top(t *timer) uint64 {
	v := uint64(s.regs[t.base+0x2C])
	if v == 0 {
		return 0x10000 // not set yet
	}
	return v + 1
}

func (s *soc) period(t *timer) uint64 {
	p := s.top(t) * s.tick(t) * s.timerDiv(t)
	if s.regs[t.base]>>5&3 != 0 {
		p *= 2 // centre-aligned
	}
	return p
}

// timerDiv is how many core cycles one timer clock takes: the bus prescaler, halved when it
// is not 1.
func (s *soc) timerDiv(t *timer) uint64 {
	apb2 := t.base >= 0x40010000
	var cfgr, lo, hi uint32
	switch s.family {
	case "F4", "F7":
		cfgr, lo, hi = s.regs[s.rcc+8], 10, 13
	case "L4", "G4":
		cfgr, lo, hi = s.regs[s.rcc+8], 8, 11
	case "G0":
		cfgr, lo, hi = s.regs[s.rcc+8], 12, 12
	case "F0":
		cfgr, lo, hi = s.regs[s.rcc+4], 8, 8
	default:
		cfgr, lo, hi = s.regs[s.rcc+4], 8, 11
	}
	f := cfgr >> lo & 7
	if apb2 {
		f = cfgr >> hi & 7
	}
	if f < 5 { // /1, or /2 with the timer clock doubled
		return 1
	}
	return 1 << (f - 4)
}

func (s *soc) counter(t *timer) uint32 {
	if s.regs[t.base]&1 == 0 {
		return t.stopAt
	}
	n := (s.cycles - t.start) / (s.tick(t) * s.timerDiv(t))
	top := s.top(t)
	if s.regs[t.base]>>5&3 != 0 {
		if n %= 2 * top; n >= top {
			n = 2*top - 1 - n
		}
		return uint32(n)
	}
	n %= top
	if s.regs[t.base]&0x10 != 0 {
		n = top - 1 - n
	}
	return uint32(n)
}

func (s *soc) writeTimer(t *timer, off, v uint32) {
	a := t.base + off
	switch off {
	case 0x10: // SR: write 0 to clear
		s.regs[a] &= v
		return
	case 0x14: // EGR
		if v&1 != 0 {
			t.start, t.stopAt = s.cycles, 0
			s.regs[t.base+0x10] |= 1
			s.arm(t)
			s.timerIRQ(t)
		}
		return
	case 0x24:
		t.stopAt = v
		t.start = s.cycles - uint64(v)*s.tick(t)*s.timerDiv(t)
		s.arm(t)
		return
	case 0:
		if s.regs[a]&1 == 0 && v&1 == 1 {
			t.start = s.cycles - uint64(t.stopAt)*s.tick(t)*s.timerDiv(t)
		} else if s.regs[a]&1 == 1 && v&1 == 0 {
			t.stopAt = s.counter(t)
		}
	}
	if off == 0x28 || off == 0x2C { // keep the count while the rate changes
		n := s.counter(t)
		s.regs[a] = v
		t.start = s.cycles - uint64(n)*s.tick(t)*s.timerDiv(t)
	}
	s.regs[a] = v
	switch off {
	case 0, 0xC, 0x28, 0x2C, 0x34, 0x38, 0x3C, 0x40:
		s.arm(t)
	}
	if off == 0xC {
		s.timerIRQ(t)
	}
	s.touch()
}

// arm schedules the update and compare events. Flags nobody can see are not scheduled: a timer
// used only for PWM costs nothing.
func (s *soc) arm(t *timer) {
	t.next = noEvent
	for i := range t.cc {
		t.cc[i] = noEvent
	}
	if s.regs[t.base]&1 != 0 {
		p := s.period(t)
		if p >= 2000 || s.regs[t.base+0xC]&1 != 0 || s.regs[t.base]&8 != 0 {
			t.next = t.start + p
			if s.cycles >= t.next {
				t.next += (s.cycles - t.next) / p * p
			}
		} else {
			s.regs[t.base+0x10] |= 1
		}
		for i := range t.cc {
			ccr := uint64(s.regs[t.base+0x34+uint32(i)*4])
			if s.regs[t.base+0xC]>>(i+1)&1 == 0 || ccr >= s.top(t) {
				continue
			}
			x := t.start + ccr*s.tick(t)*s.timerDiv(t)
			if x <= s.cycles {
				x += ((s.cycles-x)/p + 1) * p
			}
			t.cc[i] = x
		}
	}
	s.schedule()
}

func (s *soc) timerIRQ(t *timer) {
	f := s.regs[t.base+0x10] & s.regs[t.base+0xC]
	if f&1 != 0 && t.up != 0 {
		s.setPend(excIRQ0 + t.up)
	}
	if f&0x1E != 0 && t.cp != 0 {
		s.setPend(excIRQ0 + t.cp)
	}
}

// levels re-pends interrupts whose flag is still set when a handler returns.
func (s *soc) levels() {
	for _, t := range s.timers {
		if s.regs[t.base+0xC]&0x1F != 0 {
			s.timerIRQ(t)
		}
	}
	for _, u := range s.uartAt {
		s.uartIRQ(u)
	}
	for _, d := range s.dma {
		s.dmaIRQ(d)
	}
}

func (u *uart) tdr() uint32 {
	if u.old {
		return 4
	}
	return 0x28
}

func (u *uart) cr1() uint32 {
	if u.old {
		return 0xC
	}
	return 0
}

func (s *soc) uartIRQ(u *uart) {
	if s.regs[u.base+u.cr1()]&0xC0 != 0 && u.irq != 0 { // TXEIE, TCIE
		s.setPend(excIRQ0 + u.irq)
	}
}

// ---- GPIO and PWM ----

func (s *soc) readGPIO(a, v uint32) uint32 {
	port := (a - s.gpioBase) / s.gpioStep
	base, off := s.gpioBase+port*s.gpioStep, a&0x3FF
	idr := uint32(0x10)
	if s.family == "F1" {
		idr = 8
	}
	if off != idr {
		return v
	}
	// Nothing is connected: outputs read back their own level, inputs follow the pull resistor.
	r := uint32(0)
	odr := s.regs[base+idr+4]
	for p := uint32(0); p < 16; p++ {
		high := false
		if s.family == "F1" {
			switch c := s.regs[base+p/8*4] >> (p % 8 * 4) & 15; {
			case c&3 != 0:
				high = odr>>p&1 == 1
			case c == 8:
				high = odr>>p&1 == 1 // ODR selects pull-up or pull-down
			}
		} else if s.regs[base]>>(2*p)&3 == 1 {
			high = odr>>p&1 == 1
		} else {
			high = s.regs[base+0xC]>>(2*p)&3 == 1
		}
		r |= b2u(high) << p
	}
	return r
}

func (s *soc) writeGPIO(a, v uint32) {
	port := (a - s.gpioBase) / s.gpioStep
	base, off := s.gpioBase+port*s.gpioStep, a&0x3FF
	odr, bsrr, brr := base+0x14, uint32(0x18), uint32(0x28)
	if s.family == "F1" {
		odr, bsrr, brr = base+0xC, 0x10, 0x14
	}
	switch off {
	case bsrr:
		s.regs[odr] = s.regs[odr]&^(v>>16) | v&0xFFFF
	case brr:
		s.regs[odr] &^= v & 0xFFFF
	default:
		s.regs[a] = v
	}
	s.touch()
	for p := uint32(0); p < 16; p++ {
		out := s.regs[base]>>(2*p)&3 == 1
		if s.family == "F1" {
			c := s.regs[base+p/8*4] >> (p % 8 * 4) & 15
			out = c&3 != 0 && c&8 == 0
		}
		if out {
			s.saw(int(port*16+p), "gpio", float64(s.regs[odr]>>p&1)*100, 0)
		}
	}
}

func (s *soc) saw(pin int, mode string, pct, freq float64) {
	u := s.use[pin]
	if u == nil {
		u = &PinUse{Pin: pin, Mode: mode}
		s.use[pin] = u
	} else if mode != "gpio" { // drivers often park the pin as a GPIO first
		u.Mode = mode
	}
	u.PeakPct = math.Max(u.PeakPct, pct)
	if freq > 0 {
		u.FreqHz = freq
	}
}

var f1Remap = map[int]struct{ reg, shift, mask uint32 }{1: {4, 6, 3}, 2: {4, 8, 3}, 3: {4, 10, 3}, 4: {4, 12, 1},
	15: {0x1C, 0, 1}, 16: {0x1C, 1, 1}, 17: {0x1C, 2, 1}, 9: {0x1C, 5, 1}, 10: {0x1C, 6, 1}, 11: {0x1C, 7, 1}, 13: {0x1C, 8, 1}, 14: {0x1C, 9, 1}, 12: {0x1C, 12, 1}}

// observePWM records the duty on every pin that is connected to a peripheral.
func (s *soc) observePWM() {
	for name, afs := range s.af {
		pin, _ := PinNumber(name)
		base, p := s.gpioBase+uint32(pin/16)*s.gpioStep, uint32(pin%16)
		var chans []string
		if s.family == "F1" {
			if c := s.regs[base+p/8*4] >> (p % 8 * 4) & 15; c&3 == 0 || c&8 == 0 {
				continue
			}
			for key, list := range afs {
				for _, ch := range strings.Split(list, ",") {
					n, _, _ := parseChannel(ch)
					r := f1Remap[n]
					if sel := s.regs[0x40010000+r.reg] >> r.shift & r.mask; strconv.Itoa(int(sel)) == key {
						chans = append(chans, ch)
					}
				}
			}
		} else {
			if s.regs[base]>>(2*p)&3 != 2 {
				continue
			}
			af := s.regs[base+0x20+p/8*4] >> (p % 8 * 4) & 15
			if af == 0 && (name == "PA13" || name == "PA14" || name == "PA15" || name == "PB3" || name == "PB4") {
				continue // debug port, the reset state
			}
			if l := afs[strconv.Itoa(int(af))]; l != "" {
				chans = strings.Split(l, ",")
			}
		}
		mode, pct, freq := "peripheral", 0.0, 0.0
		for _, ch := range chans {
			if d, f, on := s.channel(ch); on {
				mode, pct, freq = "pwm", math.Max(pct, d), f
			}
		}
		s.saw(pin, mode, pct, freq)
	}
}

// parseChannel splits "T1C2" (or "T1N2" for a complementary output).
func parseChannel(ch string) (tim, channel int, neg bool) {
	i := strings.IndexAny(ch, "CN")
	if i < 0 {
		return
	}
	tim, _ = strconv.Atoi(ch[1:i])
	return tim, int(ch[i+1] - '0'), ch[i] == 'N'
}

// channel returns the duty (%) and frequency of a timer output, and whether it is enabled.
func (s *soc) channel(ch string) (duty, freq float64, on bool) {
	n, c, neg := parseChannel(ch)
	var t *timer
	for _, x := range s.timers {
		if x.n == n {
			t = x
		}
	}
	if t == nil || c < 1 || c > 4 {
		return
	}
	r := func(off uint32) uint32 { return s.regs[t.base+off] }
	i := uint32(c - 1)
	ccer := r(0x20) >> (4 * i) & 15
	main, comp := ccer&1 != 0, ccer&4 != 0
	if neg && !comp || !neg && !main {
		return
	}
	if (n == 1 || n == 8 || n == 20 || n >= 15 && n <= 17) && r(0x44)>>15&1 == 0 {
		return 0, 0, true // MOE off: outputs disabled
	}
	ccmr := r(0x18+i/2*4) >> (i % 2 * 8)
	if ccmr&3 != 0 { // input capture
		return
	}
	mode := ccmr>>4&7 | ccmr>>16&1<<3
	top := float64(s.top(t))
	ccr := float64(r(0x34 + 4*i))
	if r(0)>>5&3 != 0 {
		top-- // centre-aligned: the counter turns at ARR
	}
	d := 0.0
	switch mode {
	case 3:
		d = 50
	case 5:
		d = 100
	case 6, 7, 12, 13:
		if r(0)&1 == 0 {
			break // stopped
		}
		d = math.Min(1, ccr/top) * 100
		if mode == 7 || mode == 13 {
			d = 100 - d
		}
		freq = math.Round(s.hclk / float64(s.period(t)))
	}
	if neg {
		if main { // complementary pair
			d = 100 - d
		}
		if ccer&8 != 0 {
			d = 100 - d
		}
	} else if ccer&2 != 0 {
		d = 100 - d
	}
	return math.Round(d*10) / 10, freq, true
}

// ---- buses without devices ----

func (s *soc) readI2C(base, off, v uint32) uint32 {
	if s.family == "F1" || s.family == "F4" {
		if off == 0x18 {
			s.regs[base+0x14] &^= 2
		}
		return v
	}
	if off == 0x18 {
		return v | 1 // TXE
	}
	return v
}

func (s *soc) writeI2C(base, off, v uint32) {
	if s.family == "F1" || s.family == "F4" {
		switch off {
		case 0:
			if v>>8&1 == 1 { // START: sent at once
				s.regs[base+0x14] |= 1
			}
			v &^= 3 << 8
		case 0x10:
			if s.regs[base+0x14]&1 == 1 { // address: nobody answers
				s.regs[base+0x14] = s.regs[base+0x14]&^1 | 1<<10
			}
		case 0x14:
			v = s.regs[base+0x14] & (v | 0xFF)
		}
		s.regs[base+off] = v
		return
	}
	switch off {
	case 4:
		if v>>13&1 == 1 {
			s.regs[base+0x18] |= 1<<4 | 1<<5 // NACK, then STOP
		}
		v &^= 3 << 13
	case 0x1C:
		s.regs[base+0x18] &^= v
		return
	}
	s.regs[base+off] = v
}

func (s *soc) readADC(base, off, v uint32) uint32 {
	switch s.family {
	case "F1":
		if off == 0x4C {
			s.regs[base] &^= 2
			return 0
		}
	case "F4", "F7":
		if off&0xFF == 0x4C {
			s.regs[base+off&^0xFF] &^= 2
			return 0
		}
	default:
		if off&0xFF == 0x40 {
			s.regs[base+off&^0xFF] &^= 4
			return 0
		}
	}
	return v
}

func (s *soc) writeADC(base, off, v uint32) {
	unit, r := base+off&^0xFF, off&0xFF
	switch s.family {
	case "F1", "F4", "F7":
		if r == 0 {
			s.regs[unit] &= v
			return
		}
		if r == 8 {
			start := v>>30&1 == 1 // SWSTART
			if s.family == "F1" {
				start = v>>22&1 == 1 || v&1 == 1 && s.regs[unit+8]&1 == 1 && v == s.regs[unit+8]
				v &^= 1<<2 | 1<<3 | 1<<22
			}
			if start || v&3 == 3 && v&1 == 1 { // conversions finish at once and read 0
				s.regs[unit] |= 2
			}
			v &^= 1 << 30
		}
	default:
		switch r {
		case 0:
			s.regs[unit] &^= v
			return
		case 8:
			if v&1 != 0 {
				s.regs[unit] |= 1 // ADRDY
			}
			if v&4 != 0 {
				s.regs[unit] |= 0xE // EOSMP, EOC, EOS
			}
			if v&2 != 0 {
				v &^= 3
				s.regs[unit] &^= 1
			}
			if v>>31 == 1 {
				s.regs[unit] |= 1 << 11 // EOCAL on G0
			}
			v &^= 1<<31 | 4 | 1<<4
		}
	}
	s.regs[unit+r] = v
}
