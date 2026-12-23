// Package stm32sim runs STM32 firmware in an interpreter for Cortex-M0/M3/M4F/M7 cores with
// just enough of the STM32 peripherals to follow what the firmware does with its pins.
package stm32sim

import (
	"encoding/binary"
	"fmt"
	"math/bits"
)

const (
	flashBase = 0x08000000
	sramBase  = 0x20000000
	ccmBase   = 0x10000000
	flashSize = 2 << 20
	sramSize  = 1 << 20
	ccmSize   = 128 << 10
	// One instruction counts as this many clock cycles. Real parts need 1-2; a higher figure
	// lets delays pass sooner without changing what the firmware does.
	cyclesPerInstr = 4
	noEvent        = ^uint64(0)
)

type bus interface {
	read(addr uint32, size uint32) (uint32, bool)
	write(addr, v uint32, size uint32) bool
	event() // called when cycles reaches nextEvent
}

// stop ends the run; it is raised with panic from deep inside an instruction.
type stop struct{ reason string }

type cpu struct {
	r          [16]uint32 // r[15] is the address of the current instruction
	next       uint32
	n, z, c, v bool
	q          bool
	ge         uint32
	it         uint32
	otherSP    uint32 // the stack pointer that is not in r[13]
	control    uint32 // nPRIV, SPSEL, FPCA
	primask    uint32
	faultmask  uint32
	basepri    uint32
	ipsr       uint32
	s          [32]uint32
	fpscr      uint32
	excl       bool

	vtor    uint32
	pend    [8]uint32 // exception numbers 0-255
	enable  [8]uint32
	prio    [256]uint8
	active  []uint32
	recheck bool // pending interrupts or masks changed

	cycles    uint64
	nextEvent uint64
	idle      bool // waiting for an interrupt

	flash, sram, ccm []byte
	onReturn         func() // called when a handler returns
	bus              bus
}

func (c *cpu) fail(format string, a ...any) { panic(stop{fmt.Sprintf(format, a...)}) }

func (c *cpu) mem(addr uint32) []byte {
	switch {
	case addr-flashBase < flashSize-4:
		return c.flash[addr-flashBase:]
	case addr-sramBase < sramSize-4:
		return c.sram[addr-sramBase:]
	case addr < flashSize-4:
		return c.flash[addr:]
	case addr-ccmBase < ccmSize-4:
		return c.ccm[addr-ccmBase:]
	}
	return nil
}

func (c *cpu) load(addr, size uint32) uint32 {
	if m := c.mem(addr); m != nil {
		switch size {
		case 4:
			return binary.LittleEndian.Uint32(m)
		case 2:
			return uint32(binary.LittleEndian.Uint16(m))
		}
		return uint32(m[0])
	}
	v, ok := c.bus.read(addr, size)
	if !ok {
		c.fail("HardFault: read of invalid address 0x%08x at 0x%08x", addr, c.r[15])
	}
	return v
}

func (c *cpu) store(addr, v, size uint32) {
	if m := c.mem(addr); m != nil {
		if addr < flashSize {
			c.fail("HardFault: write to 0x%08x (null pointer?) at 0x%08x", addr, c.r[15])
		}
		switch size {
		case 4:
			binary.LittleEndian.PutUint32(m, v)
		case 2:
			binary.LittleEndian.PutUint16(m, uint16(v))
		default:
			m[0] = byte(v)
		}
		return
	}
	if !c.bus.write(addr, v, size) {
		c.fail("HardFault: write to invalid address 0x%08x at 0x%08x", addr, c.r[15])
	}
}

func (c *cpu) fetch(addr uint32) uint32 {
	m := c.mem(addr)
	if m == nil {
		c.fail("HardFault: jump to invalid address 0x%08x", addr)
	}
	return uint32(m[0]) | uint32(m[1])<<8
}

func (c *cpu) reg(i uint32) uint32 {
	if i == 15 {
		return c.r[15] + 4
	}
	return c.r[i]
}

func (c *cpu) set(i, v uint32) {
	switch i {
	case 15:
		c.next = v &^ 1
	case 13:
		c.r[13] = v &^ 3
	default:
		c.r[i] = v
	}
}

// branchTo is an interworking branch: BX, or a load into PC.
func (c *cpu) branchTo(v uint32) {
	if v >= 0xF0000000 && c.ipsr != 0 {
		c.exceptionReturn(v)
		return
	}
	if v&1 == 0 {
		c.fail("HardFault: jump to 0x%08x without the Thumb bit at 0x%08x", v, c.r[15])
	}
	c.next = v &^ 1
}

// ---- exceptions ----

const (
	excHardFault = 3
	excSVC       = 11
	excPendSV    = 14
	excSysTick   = 15
	excIRQ0      = 16
)

func (c *cpu) setPend(e uint32)   { c.pend[e/32] |= 1 << (e % 32); c.recheck = true }
func (c *cpu) clearPend(e uint32) { c.pend[e/32] &^= 1 << (e % 32) }

func (c *cpu) execPriority() int {
	p := 256
	for _, a := range c.active {
		p = min(p, c.prioOf(a))
	}
	if c.basepri != 0 {
		p = min(p, int(c.basepri))
	}
	if c.primask != 0 {
		p = min(p, 0)
	}
	if c.faultmask != 0 {
		p = min(p, -1)
	}
	return p
}

func (c *cpu) prioOf(e uint32) int {
	if e == excHardFault {
		return -1
	}
	return int(c.prio[e])
}

// highest returns the enabled pending exception with the highest priority.
func (c *cpu) highest() (exc uint32, prio int) {
	prio = 257
	for w := range c.pend {
		p := c.pend[w]
		if w == 0 {
			p &= c.enable[0] | 0xFFFF // system exceptions are always enabled
		} else {
			p &= c.enable[w]
		}
		for ; p != 0; p &= p - 1 {
			e := uint32(w*32 + bits.TrailingZeros32(p))
			if x := c.prioOf(e); x < prio {
				exc, prio = e, x
			}
		}
	}
	return
}

func (c *cpu) checkInterrupts() {
	c.recheck = false
	e, p := c.highest()
	if e == 0 {
		return
	}
	c.idle = false // WFI wakes up even when PRIMASK keeps the handler from running
	if p < c.execPriority() {
		c.clearPend(e)
		c.enter(e, c.r[15])
	}
}

func (c *cpu) useMSP() {
	if c.control&2 != 0 {
		c.r[13], c.otherSP = c.otherSP, c.r[13]
		c.control &^= 2
	}
}

// enter stacks the context and starts a handler; ret is where the interrupted code resumes.
func (c *cpu) enter(e, ret uint32) {
	lr := uint32(0xFFFFFFF9)
	if c.ipsr != 0 {
		lr = 0xFFFFFFF1
	} else if c.control&2 != 0 {
		lr = 0xFFFFFFFD
	}
	size := uint32(0x20)
	if c.control&4 != 0 {
		size = 0x68
		lr &^= 0x10
	}
	sp := c.r[13] - size
	x := c.xpsr()
	if sp&4 != 0 {
		sp -= 4
		x |= 1 << 9
	}
	for i, v := range [8]uint32{c.r[0], c.r[1], c.r[2], c.r[3], c.r[12], c.r[14], ret, x} {
		c.store(sp+uint32(i)*4, v, 4)
	}
	if size > 0x20 {
		for i := uint32(0); i < 16; i++ {
			c.store(sp+0x20+i*4, c.s[i], 4)
		}
		c.store(sp+0x60, c.fpscr, 4)
	}
	c.r[13] = sp
	c.useMSP()
	c.control &^= 4
	c.r[14] = lr
	c.ipsr = e
	c.active = append(c.active, e)
	c.it = 0
	c.excl = false
	h := c.load(c.vtor+e*4, 4)
	if h&1 == 0 {
		c.fail("HardFault: no handler in the vector table for exception %d", e)
	}
	c.next = h &^ 1
	c.r[15] = c.next
}

func (c *cpu) exceptionReturn(lr uint32) {
	if len(c.active) == 0 {
		c.fail("HardFault: exception return with a corrupted stack at 0x%08x", c.r[15])
	}
	c.active = c.active[:len(c.active)-1]
	c.faultmask = 0
	if lr&0xF == 0xD {
		c.r[13], c.otherSP = c.otherSP, c.r[13]
		c.control |= 2
	}
	sp := c.r[13]
	size := uint32(0x20)
	if lr&0x10 == 0 {
		size = 0x68
		for i := uint32(0); i < 16; i++ {
			c.s[i] = c.load(sp+0x20+i*4, 4)
		}
		c.fpscr = c.load(sp+0x60, 4)
		c.control |= 4
	} else {
		c.control &^= 4
	}
	for i, r := range [6]int{0, 1, 2, 3, 12, 14} {
		c.r[r] = c.load(sp+uint32(i)*4, 4)
	}
	c.next = c.load(sp+24, 4) &^ 1
	x := c.load(sp+28, 4)
	sp += size
	if x&(1<<9) != 0 {
		sp += 4
	}
	c.r[13] = sp
	c.setFlags(x)
	c.ipsr = x & 0x1FF
	c.it = x>>25&3 | x>>8&0xFC
	c.excl = false
	c.recheck = true
	c.onReturn()
}

func b2u(b bool) uint32 {
	if b {
		return 1
	}
	return 0
}

func (c *cpu) apsr() uint32 {
	return b2u(c.n)<<31 | b2u(c.z)<<30 | b2u(c.c)<<29 | b2u(c.v)<<28 | b2u(c.q)<<27 | c.ge<<16
}

func (c *cpu) setFlags(x uint32) {
	c.n, c.z, c.c, c.v, c.q = x>>31&1 == 1, x>>30&1 == 1, x>>29&1 == 1, x>>28&1 == 1, x>>27&1 == 1
	c.ge = x >> 16 & 15
}

func (c *cpu) xpsr() uint32 {
	return c.apsr() | c.ipsr | 1<<24 | (c.it&3)<<25 | (c.it&0xFC)<<8
}

// ---- execution ----

func (c *cpu) cond(cc uint32) bool {
	var r bool
	switch cc >> 1 {
	case 0:
		r = c.z
	case 1:
		r = c.c
	case 2:
		r = c.n
	case 3:
		r = c.v
	case 4:
		r = c.c && !c.z
	case 5:
		r = c.n == c.v
	case 6:
		r = c.n == c.v && !c.z
	default:
		return true
	}
	return r != (cc&1 == 1)
}

// run executes until the cycle counter reaches limit.
func (c *cpu) run(limit uint64) {
	for c.cycles < limit {
		if c.cycles >= c.nextEvent {
			c.bus.event()
		}
		if c.recheck {
			c.checkInterrupts()
		}
		if c.idle {
			c.cycles = min(limit, max(c.nextEvent, c.cycles+1))
			continue
		}
		c.step()
	}
}

func (c *cpu) step() {
	c.cycles += cyclesPerInstr
	pc := c.r[15]
	op := c.fetch(pc)
	wide := op >= 0xE800
	c.next = pc + 2
	if wide {
		c.next = pc + 4
	}
	inIT := c.it != 0
	if inIT {
		ok := c.cond(c.it >> 4)
		if c.it&7 == 0 {
			c.it = 0
		} else {
			c.it = c.it&0xE0 | c.it<<1&0x1F
		}
		if !ok {
			c.r[15] = c.next
			return
		}
	}
	if wide {
		c.exec32(op, c.fetch(pc+2))
	} else {
		c.exec16(op, !inIT)
	}
	c.r[15] = c.next
}

func (c *cpu) nz(v uint32) { c.n, c.z = v>>31 == 1, v == 0 }

func addc(a, b, ci uint32) (r uint32, co, v bool) {
	r, x := bits.Add32(a, b, ci)
	return r, x == 1, (a^r)&(b^r)>>31 == 1
}

func (c *cpu) add(a, b, ci uint32, flags bool) uint32 {
	r, co, v := addc(a, b, ci)
	if flags {
		c.nz(r)
		c.c, c.v = co, v
	}
	return r
}

// shift applies a shift with a full count (register shifts can be 0-255).
func shift(typ, v, n uint32, ci bool) (uint32, bool) {
	if n == 0 {
		return v, ci
	}
	switch typ {
	case 0:
		if n > 32 {
			return 0, false
		}
		return uint32(uint64(v) << n), v>>(32-n)&1 == 1
	case 1:
		if n > 32 {
			return 0, false
		}
		return uint32(uint64(v) >> n), v>>(n-1)&1 == 1
	case 2:
		n = min(n, 32)
		return uint32(int64(int32(v)) >> n), uint32(int64(int32(v))>>(n-1))&1 == 1
	}
	r := bits.RotateLeft32(v, -int(n&31))
	return r, r>>31 == 1
}

// immShift decodes an immediate shift, where 0 means 32 for LSR/ASR and RRX for ROR.
func immShift(typ, v, n uint32, ci bool) (uint32, bool) {
	if n == 0 && typ != 0 {
		if typ == 3 {
			return v>>1 | b2u(ci)<<31, v&1 == 1
		}
		n = 32
	}
	return shift(typ, v, n, ci)
}

func (c *cpu) undefined(op uint32) {
	c.fail("HardFault: undefined instruction 0x%04x at 0x%08x", op, c.r[15])
}

func (c *cpu) exec16(op uint32, s bool) {
	rd, rn, rm := op&7, op>>3&7, op>>6&7
	switch op >> 11 {
	case 0, 1, 2:
		r, co := immShift(op>>11, c.r[rn], op>>6&31, c.c)
		c.r[rd] = r
		if s {
			c.nz(r)
			c.c = co
		}
	case 3:
		b := c.r[rm]
		if op>>10&1 == 1 {
			b = rm
		}
		if op>>9&1 == 1 {
			c.r[rd] = c.add(c.r[rn], ^b, 1, s)
		} else {
			c.r[rd] = c.add(c.r[rn], b, 0, s)
		}
	case 4:
		c.r[op>>8&7] = op & 0xFF
		if s {
			c.nz(op & 0xFF)
		}
	case 5:
		c.add(c.r[op>>8&7], ^(op & 0xFF), 1, true)
	case 6:
		d := op >> 8 & 7
		c.r[d] = c.add(c.r[d], op&0xFF, 0, s)
	case 7:
		d := op >> 8 & 7
		c.r[d] = c.add(c.r[d], ^(op & 0xFF), 1, s)
	case 8:
		if op>>10&1 == 0 {
			c.dataProc16(op>>6&15, rd, rn, s)
			return
		}
		d, m := op&7|op>>4&8, op>>3&15
		switch op >> 8 & 3 {
		case 0:
			c.set(d, c.reg(d)+c.reg(m))
		case 1:
			c.add(c.reg(d), ^c.reg(m), 1, true)
		case 2:
			c.set(d, c.reg(m))
		case 3:
			t := c.reg(m)
			if op>>7&1 == 1 {
				c.r[14] = c.next | 1
			}
			c.branchTo(t)
		}
	case 9:
		c.r[op>>8&7] = c.load((c.r[15]+4)&^3+op&0xFF*4, 4)
	case 10, 11:
		a := c.r[rn] + c.r[rm]
		switch op >> 9 & 7 {
		case 0:
			c.store(a, c.r[rd], 4)
		case 1:
			c.store(a, c.r[rd], 2)
		case 2:
			c.store(a, c.r[rd], 1)
		case 3:
			c.r[rd] = uint32(int8(c.load(a, 1)))
		case 4:
			c.r[rd] = c.load(a, 4)
		case 5:
			c.r[rd] = c.load(a, 2)
		case 6:
			c.r[rd] = c.load(a, 1)
		case 7:
			c.r[rd] = uint32(int16(c.load(a, 2)))
		}
	case 12:
		c.store(c.r[rn]+op>>6&31*4, c.r[rd], 4)
	case 13:
		c.r[rd] = c.load(c.r[rn]+op>>6&31*4, 4)
	case 14:
		c.store(c.r[rn]+op>>6&31, c.r[rd], 1)
	case 15:
		c.r[rd] = c.load(c.r[rn]+op>>6&31, 1)
	case 16:
		c.store(c.r[rn]+op>>6&31*2, c.r[rd], 2)
	case 17:
		c.r[rd] = c.load(c.r[rn]+op>>6&31*2, 2)
	case 18:
		c.store(c.r[13]+op&0xFF*4, c.r[op>>8&7], 4)
	case 19:
		c.r[op>>8&7] = c.load(c.r[13]+op&0xFF*4, 4)
	case 20:
		c.r[op>>8&7] = (c.r[15]+4)&^3 + op&0xFF*4
	case 21:
		c.r[op>>8&7] = c.r[13] + op&0xFF*4
	case 22, 23:
		c.misc16(op)
	case 24:
		a := c.r[op>>8&7]
		for i := uint32(0); i < 8; i++ {
			if op>>i&1 == 1 {
				c.store(a, c.r[i], 4)
				a += 4
			}
		}
		c.r[op>>8&7] = a
	case 25:
		n := op >> 8 & 7
		a := c.r[n]
		for i := uint32(0); i < 8; i++ {
			if op>>i&1 == 1 {
				c.r[i] = c.load(a, 4)
				a += 4
			}
		}
		if op>>n&1 == 0 {
			c.r[n] = a
		}
	case 26, 27:
		switch cc := op >> 8 & 15; cc {
		case 14:
			c.undefined(op)
		case 15:
			c.svc()
		default:
			if c.cond(cc) {
				c.next = c.r[15] + 4 + uint32(int32(int8(op)))*2
			}
		}
	case 28:
		c.next = c.r[15] + 4 + uint32(int32(op<<21)>>20)
		if c.next == c.r[15] {
			c.selfLoop()
		}
	}
}

// selfLoop handles "while (1);": idle when interrupts can still run, a dead end otherwise.
func (c *cpu) selfLoop() {
	switch {
	case c.ipsr == excHardFault || c.ipsr >= 4 && c.ipsr <= 6:
		c.fail("HardFault handler reached: the firmware faulted")
	case c.ipsr != 0:
		c.fail("Stopped in an endless loop in the handler of exception %d (IRQ %d) at 0x%08x", c.ipsr, int(c.ipsr)-16, c.r[15])
	case c.primask != 0:
		c.fail("Stopped in an endless loop with interrupts off at 0x%08x (Error_Handler?)", c.r[15])
	}
	c.idle = true
}

func (c *cpu) svc() {
	if p := c.prioOf(excSVC); p >= c.execPriority() {
		c.fail("HardFault: SVC while its priority is masked at 0x%08x", c.r[15])
	}
	c.enter(excSVC, c.next)
}

func (c *cpu) dataProc16(o, d, m uint32, s bool) {
	a, b := c.r[d], c.r[m]
	var r uint32
	switch o {
	case 0:
		r = a & b
	case 1:
		r = a ^ b
	case 2, 3, 4, 7:
		t := map[uint32]uint32{2: 0, 3: 1, 4: 2, 7: 3}[o]
		x, co := shift(t, a, b&0xFF, c.c)
		if s {
			c.c = co
		}
		r = x
	case 5:
		c.r[d] = c.add(a, b, b2u(c.c), s)
		return
	case 6:
		c.r[d] = c.add(a, ^b, b2u(c.c), s)
		return
	case 8:
		c.nz(a & b)
		return
	case 9:
		c.r[d] = c.add(^b, 0, 1, s)
		return
	case 10:
		c.add(a, ^b, 1, true)
		return
	case 11:
		c.add(a, b, 0, true)
		return
	case 12:
		r = a | b
	case 13:
		r = a * b
	case 14:
		r = a &^ b
	case 15:
		r = ^b
	}
	c.r[d] = r
	if s {
		c.nz(r)
	}
}

func (c *cpu) misc16(op uint32) {
	rd, rm := op&7, op>>3&7
	switch {
	case op>>8 == 0xB0:
		if op>>7&1 == 1 {
			c.r[13] -= op & 0x7F * 4
		} else {
			c.r[13] += op & 0x7F * 4
		}
	case op&0xF500 == 0xB100: // CBZ, CBNZ
		if (c.r[rd] == 0) != (op>>11&1 == 1) {
			c.next = c.r[15] + 4 + op>>3&31*2 + op>>9&1*64
		}
	case op>>8 == 0xB2:
		v := c.r[rm]
		switch op >> 6 & 3 {
		case 0:
			v = uint32(int16(v))
		case 1:
			v = uint32(int8(v))
		case 2:
			v &= 0xFFFF
		case 3:
			v &= 0xFF
		}
		c.r[rd] = v
	case op>>9 == 0x5A: // PUSH
		n := uint32(bits.OnesCount32(op & 0x1FF))
		a := c.r[13] - n*4
		c.r[13] = a
		for i := uint32(0); i < 9; i++ {
			if op>>i&1 == 1 {
				if i == 8 {
					c.store(a, c.r[14], 4)
				} else {
					c.store(a, c.r[i], 4)
				}
				a += 4
			}
		}
	case op>>9 == 0x5E: // POP
		a := c.r[13]
		for i := uint32(0); i < 8; i++ {
			if op>>i&1 == 1 {
				c.r[i] = c.load(a, 4)
				a += 4
			}
		}
		if op>>8&1 == 1 {
			v := c.load(a, 4)
			c.r[13] = a + 4
			c.branchTo(v)
			return
		}
		c.r[13] = a
	case op>>5 == 0xB66>>1: // CPSIE, CPSID
		v := op >> 4 & 1
		if op&2 != 0 {
			c.primask = v
		}
		if op&1 != 0 {
			c.faultmask = v
		}
		c.recheck = true
	case op>>8 == 0xBA:
		v := c.r[rm]
		switch op >> 6 & 3 {
		case 0:
			v = bits.ReverseBytes32(v)
		case 1:
			v = bits.RotateLeft32(bits.ReverseBytes32(v), 16)
		case 3:
			v = uint32(int16(bits.ReverseBytes16(uint16(v))))
		default:
			c.undefined(op)
		}
		c.r[rd] = v
	case op>>8 == 0xBE:
		c.fail("HardFault: breakpoint instruction (failed assert?) at 0x%08x", c.r[15])
	case op>>8 == 0xBF:
		if op&15 != 0 {
			c.it = op & 0xFF
			return
		}
		if h := op >> 4 & 15; h == 2 || h == 3 { // WFE, WFI
			c.wait()
		}
	default:
		c.undefined(op)
	}
}

func (c *cpu) wait() {
	c.idle = true
	c.recheck = true
}
