package stm32sim

import "math/bits"

func (c *cpu) exec32(h1, h2 uint32) {
	op2 := h1 >> 4 & 0x7F
	switch h1 >> 11 & 3 {
	case 1:
		switch {
		case op2&0x64 == 0:
			c.loadStoreMultiple(h1, h2)
		case op2&0x64 == 4:
			c.loadStoreDual(h1, h2)
		case op2&0x60 == 0x20:
			c.dataProcShifted(h1, h2)
		default:
			c.fpu(h1, h2)
		}
	case 2:
		switch {
		case h2>>15 == 1:
			c.branches(h1, h2)
		case op2&0x20 == 0:
			v, co := expandImm(h1>>10&1<<11|h2>>4&0x700|h2&0xFF, c.c)
			c.dataProc(h1>>5&15, h1>>4&1 == 1, h1&15, h2>>8&15, v, co)
		default:
			c.plainImm(h1, h2)
		}
	case 3:
		switch {
		case op2&0x71 == 0:
			c.storeSingle(h1, h2)
		case op2&0x67 == 1 || op2&0x67 == 3 || op2&0x67 == 5:
			c.loadSingle(h1, h2)
		case op2&0x70 == 0x20:
			c.dataProcReg(h1, h2)
		case op2&0x78 == 0x30:
			c.multiply(h1, h2)
		case op2&0x78 == 0x38:
			c.longMultiply(h1, h2)
		case op2&0x40 != 0:
			c.fpu(h1, h2)
		default:
			c.undefined(h1)
		}
	}
}

func expandImm(imm uint32, ci bool) (uint32, bool) {
	b := imm & 0xFF
	switch imm >> 8 {
	case 0:
		return b, ci
	case 1:
		return b<<16 | b, ci
	case 2:
		return b<<24 | b<<8, ci
	case 3:
		return b * 0x01010101, ci
	}
	r := bits.RotateLeft32(0x80|imm&0x7F, -int(imm>>7&31))
	return r, r>>31 == 1
}

func (c *cpu) dataProcShifted(h1, h2 uint32) {
	o, n, d, m := h1>>5&15, h1&15, h2>>8&15, h2&15
	amt := h2>>10&0x1C | h2>>6&3
	if o == 6 { // PKHBT, PKHTB
		v, _ := immShift(h2>>4&3, c.reg(m), amt, c.c)
		if h2>>5&1 == 1 {
			c.set(d, c.reg(n)&0xFFFF0000|v&0xFFFF)
		} else {
			c.set(d, v&0xFFFF0000|c.reg(n)&0xFFFF)
		}
		return
	}
	v, co := immShift(h2>>4&3, c.reg(m), amt, c.c)
	c.dataProc(o, h1>>4&1 == 1, n, d, v, co)
}

func (c *cpu) dataProc(o uint32, s bool, n, d, b uint32, co bool) {
	var r uint32
	a := c.reg(n)
	test := d == 15 && s
	switch o {
	case 0:
		r = a & b
	case 1:
		r = a &^ b
	case 2:
		if r = b; n != 15 {
			r = a | b
		}
	case 3:
		if r = ^b; n != 15 {
			r = a | ^b
		}
	case 4:
		r = a ^ b
	case 8:
		r = c.add(a, b, 0, s)
	case 10:
		r = c.add(a, b, b2u(c.c), s)
	case 11:
		r = c.add(a, ^b, b2u(c.c), s)
	case 13:
		r = c.add(a, ^b, 1, s)
	case 14:
		r = c.add(^a, b, 1, s)
	default:
		c.undefined(o)
	}
	if s && o < 8 {
		c.nz(r)
		c.c = co
	}
	if !test {
		c.set(d, r)
	}
}

func satS(v int64, n uint32) (uint32, bool) {
	hi := int64(1)<<(n-1) - 1
	if v > hi {
		return uint32(hi), true
	}
	if v < -hi-1 {
		return uint32(-hi - 1), true
	}
	return uint32(v), false
}

func satU(v int64, n uint32) (uint32, bool) {
	hi := int64(1)<<n - 1
	if v > hi {
		return uint32(hi), true
	}
	if v < 0 {
		return 0, true
	}
	return uint32(v), false
}

func (c *cpu) plainImm(h1, h2 uint32) {
	n, d := h1&15, h2>>8&15
	imm12 := h1>>10&1<<11 | h2>>4&0x700 | h2&0xFF
	lsb := h2>>10&0x1C | h2>>6&3
	a := c.r[n]
	if n == 15 {
		a = (c.r[15] + 4) &^ 3
	}
	switch h1 >> 4 & 31 {
	case 0:
		c.set(d, a+imm12)
	case 10:
		c.set(d, a-imm12)
	case 4:
		c.set(d, h1&15<<12|imm12)
	case 12:
		c.set(d, c.r[d]&0xFFFF|(h1&15<<12|imm12)<<16)
	case 16, 18, 24, 26: // SSAT, SSAT16, USAT, USAT16
		signed := h1>>7&1 == 0
		if h1>>5&1 == 1 && lsb == 0 {
			var r uint32
			for i := uint32(0); i < 32; i += 16 {
				x := int64(int16(a >> i))
				var y uint32
				var q bool
				if signed {
					y, q = satS(x, h2&15+1)
				} else {
					y, q = satU(x, h2&15)
				}
				r |= y & 0xFFFF << i
				c.q = c.q || q
			}
			c.set(d, r)
			return
		}
		v, _ := immShift(h1>>4&2, a, lsb, false)
		var q bool
		if signed {
			v, q = satS(int64(int32(v)), h2&31+1)
		} else {
			v, q = satU(int64(int32(v)), h2&31)
		}
		c.q = c.q || q
		c.set(d, v)
	case 20: // SBFX
		w := h2&31 + 1
		c.set(d, uint32(int32(a<<(32-lsb-w))>>(32-w)))
	case 28: // UBFX
		w := h2&31 + 1
		c.set(d, a<<(32-lsb-w)>>(32-w))
	case 22: // BFI, BFC
		msb := h2 & 31
		mask := uint32(1<<(uint64(msb-lsb)+1)-1) << lsb
		if n == 15 {
			a = 0
		}
		c.set(d, c.r[d]&^mask|a<<lsb&mask)
	default:
		c.undefined(h1)
	}
}

func (c *cpu) branches(h1, h2 uint32) {
	s := h1 >> 10 & 1
	j1, j2 := h2>>13&1, h2>>11&1
	if h2>>12&1 == 1 || h2>>14&1 == 1 { // B.W, BL
		off := s*0xFF000000 | (^(j1^s)&1)<<23 | (^(j2^s)&1)<<22 | h1&0x3FF<<12 | h2&0x7FF<<1
		if h2>>14&1 == 1 {
			if h2>>12&1 == 0 {
				c.undefined(h1)
			}
			c.r[14] = c.next | 1
		}
		c.next = c.r[15] + 4 + off
		if c.next == c.r[15] {
			c.selfLoop()
		}
		return
	}
	if h1>>7&7 != 7 { // B<cond>.W
		if c.cond(h1 >> 6 & 15) {
			c.next = c.r[15] + 4 + (s*0xFFF00000 | j2<<19 | j1<<18 | h1&0x3F<<12 | h2&0x7FF<<1)
		}
		return
	}
	switch h1 >> 4 & 0x7F {
	case 0x38, 0x39:
		c.msr(h2&0xFF, h2>>10&3, c.r[h1&15])
	case 0x3A:
		if h2&0x700 == 0 {
			if h := h2 & 0xFF; h == 2 || h == 3 {
				c.wait()
			}
		}
	case 0x3B:
		if h2>>4&15 == 2 {
			c.excl = false
		}
	case 0x3E, 0x3F:
		c.r[h2>>8&15] = c.mrs(h2 & 0xFF)
	default:
		c.undefined(h1)
	}
}

func (c *cpu) mrs(sys uint32) uint32 {
	switch sys {
	case 0, 1, 2, 3:
		v := uint32(0)
		if sys&1 == 1 {
			v = c.ipsr
		}
		return v | c.apsr()
	case 5:
		return c.ipsr
	case 8:
		if c.control&2 == 0 {
			return c.r[13]
		}
		return c.otherSP
	case 9:
		if c.control&2 != 0 {
			return c.r[13]
		}
		return c.otherSP
	case 16:
		return c.primask
	case 17, 18:
		return c.basepri
	case 19:
		return c.faultmask
	case 20:
		return c.control
	}
	return 0
}

func (c *cpu) msr(sys, mask, v uint32) {
	switch sys {
	case 0, 1, 2, 3:
		ge := c.ge
		if mask&2 != 0 {
			c.setFlags(v)
		}
		if mask&1 == 0 {
			c.ge = ge
		} else {
			c.ge = v >> 16 & 15
		}
	case 8, 9:
		if (c.control&2 != 0) == (sys == 9) {
			c.r[13] = v &^ 3
		} else {
			c.otherSP = v &^ 3
		}
	case 16:
		c.primask = v & 1
	case 17:
		c.basepri = v & 0xF0
	case 18:
		if v &= 0xF0; v != 0 && (c.basepri == 0 || v < c.basepri) {
			c.basepri = v
		}
	case 19:
		c.faultmask = v & 1
	case 20:
		if c.ipsr == 0 && (v^c.control)&2 != 0 {
			c.r[13], c.otherSP = c.otherSP, c.r[13]
			c.control ^= 2
		}
		c.control = c.control&2 | v&5
	}
	c.recheck = true
}

func (c *cpu) loadStoreMultiple(h1, h2 uint32) {
	n, wb := h1&15, h1>>5&1 == 1
	cnt := uint32(bits.OnesCount32(h2)) * 4
	a := c.r[n]
	end := a + cnt
	if h1>>7&3 == 2 { // decrement before
		a -= cnt
		end = a
	} else if h1>>7&3 != 1 {
		c.undefined(h1)
	}
	if h1>>4&1 == 0 {
		for i := uint32(0); i < 15; i++ {
			if h2>>i&1 == 1 {
				c.store(a, c.r[i], 4)
				a += 4
			}
		}
		if wb {
			c.r[n] = end
		}
		return
	}
	var pc uint32
	for i := uint32(0); i < 16; i++ {
		if h2>>i&1 == 1 {
			v := c.load(a, 4)
			a += 4
			if i == 15 {
				pc = v
			} else {
				c.r[i] = v
			}
		}
	}
	if wb && h2>>n&1 == 0 {
		c.r[n] = end
	}
	if h2>>15 == 1 {
		c.branchTo(pc)
	}
}

func (c *cpu) loadStoreDual(h1, h2 uint32) {
	n, t, t2 := h1&15, h2>>12&15, h2>>8&15
	p, u, w, l := h1>>8&1, h1>>7&1, h1>>5&1, h1>>4&1
	imm := h2 & 0xFF * 4
	if p == 0 && w == 0 { // exclusives and table branches
		a := c.reg(n)
		switch {
		case u == 0 && l == 1:
			c.r[t] = c.load(a+imm, 4)
			c.excl = true
		case u == 0:
			c.storeExclusive(a+imm, c.r[t], 4, t2)
		default:
			switch o := h2 >> 4 & 15; {
			case l == 1 && o == 0:
				c.next = c.r[15] + 4 + 2*c.load(a+c.r[h2&15], 1)
			case l == 1 && o == 1:
				c.next = c.r[15] + 4 + 2*c.load(a+c.r[h2&15]*2, 2)
			case l == 1 && (o == 4 || o == 5):
				c.r[t] = c.load(a, o-3)
				c.excl = true
			case l == 0 && (o == 4 || o == 5):
				c.storeExclusive(a, c.r[t], o-3, h2&15)
			default:
				c.undefined(h1)
			}
		}
		return
	}
	a := c.r[n]
	if n == 15 {
		a = (c.r[15] + 4) &^ 3
	}
	off := a + imm
	if u == 0 {
		off = a - imm
	}
	if p == 1 {
		a = off
	}
	if l == 1 {
		x, y := c.load(a, 4), c.load(a+4, 4)
		c.r[t], c.r[t2] = x, y
	} else {
		c.store(a, c.r[t], 4)
		c.store(a+4, c.r[t2], 4)
	}
	if w == 1 {
		c.r[n] = off
	}
}

func (c *cpu) storeExclusive(a, v, size, d uint32) {
	if c.excl {
		c.store(a, v, size)
		c.r[d] = 0
	} else {
		c.r[d] = 1
	}
	c.excl = false
}

// singleAddr decodes the addressing mode shared by the single loads and stores.
func (c *cpu) singleAddr(h1, h2 uint32) uint32 {
	n := h1 & 15
	if h1>>7&1 == 1 {
		return c.r[n] + h2&0xFFF
	}
	if h2>>11&1 == 0 {
		if h2>>6&31 != 0 {
			c.undefined(h1)
		}
		return c.r[n] + c.r[h2&15]<<(h2>>4&3)
	}
	a := c.r[n]
	off := a + h2&0xFF
	if h2>>9&1 == 0 {
		off = a - h2&0xFF
	}
	if h2>>8&1 == 1 {
		c.r[n] = off
	}
	if h2>>10&1 == 1 {
		return off
	}
	return a
}

func (c *cpu) storeSingle(h1, h2 uint32) {
	v := c.r[h2>>12]
	c.store(c.singleAddr(h1, h2), v, 1<<(h1>>5&3))
}

func (c *cpu) loadSingle(h1, h2 uint32) {
	size, t := uint32(1)<<(h1>>5&3), h2>>12
	var a uint32
	if h1&15 == 15 {
		a = (c.r[15] + 4) &^ 3
		if h1>>7&1 == 1 {
			a += h2 & 0xFFF
		} else {
			a -= h2 & 0xFFF
		}
	} else {
		a = c.singleAddr(h1, h2)
	}
	if t == 15 && size != 4 {
		return // preload hint
	}
	v := c.load(a, size)
	if h1>>8&1 == 1 {
		if size == 1 {
			v = uint32(int8(v))
		} else {
			v = uint32(int16(v))
		}
	}
	if t == 15 {
		c.branchTo(v)
		return
	}
	c.set(t, v)
}

func (c *cpu) dataProcReg(h1, h2 uint32) {
	n, d, m := h1&15, h2>>8&15, h2&15
	o := h1 >> 4 & 15
	if h2>>7&1 == 0 && o < 8 { // shifts by register
		r, co := shift(o>>1, c.r[n], c.r[m]&0xFF, c.c)
		if o&1 == 1 {
			c.nz(r)
			c.c = co
		}
		c.r[d] = r
		return
	}
	if o < 6 { // extend, with optional add
		v := bits.RotateLeft32(c.r[m], -int(h2>>4&3*8))
		add := uint32(0)
		if n != 15 {
			add = c.r[n]
		}
		switch o {
		case 0:
			v = uint32(int16(v)) + add
		case 1:
			v = v&0xFFFF + add
		case 2:
			v = (uint32(int8(v))+add)&0xFFFF | (uint32(int8(v>>16))+add>>16)<<16
		case 3:
			v = (v&0xFF+add)&0xFFFF | (v>>16&0xFF+add>>16)<<16
		case 4:
			v = uint32(int8(v)) + add
		case 5:
			v = v&0xFF + add
		}
		c.r[d] = v
		return
	}
	if h2>>7&1 == 0 {
		c.parallel(o&7, h2>>4&7, c.r[n], c.r[m], d)
		return
	}
	a, b := c.r[n], c.r[m]
	switch o<<4 | h2>>4&3 {
	case 0x80, 0x81, 0x82, 0x83: // QADD, QDADD, QSUB, QDSUB
		x, y := int64(int32(b)), int64(int32(a))
		if h2>>4&1 == 1 {
			v, q := satS(2*y, 32)
			c.q = c.q || q
			y = int64(int32(v))
		}
		if h2>>5&1 == 1 {
			y = -y
		}
		v, q := satS(x+y, 32)
		c.q = c.q || q
		c.r[d] = v
	case 0x90:
		c.r[d] = bits.ReverseBytes32(b)
	case 0x91:
		c.r[d] = bits.RotateLeft32(bits.ReverseBytes32(b), 16)
	case 0x92:
		c.r[d] = bits.Reverse32(b)
	case 0x93:
		c.r[d] = uint32(int16(bits.ReverseBytes16(uint16(b))))
	case 0xA0: // SEL
		var r uint32
		for i := uint32(0); i < 4; i++ {
			src := b
			if c.ge>>i&1 == 1 {
				src = a
			}
			r |= src & (0xFF << (8 * i))
		}
		c.r[d] = r
	case 0xB0:
		c.r[d] = uint32(bits.LeadingZeros32(b))
	default:
		c.undefined(h1)
	}
}

// parallel executes the 8 and 16-bit SIMD adds and subtracts.
func (c *cpu) parallel(o, kind, a, b, d uint32) {
	unsigned := kind&4 != 0
	kind &= 3
	width := uint32(16)
	if o == 0 || o == 4 {
		width = 8
	}
	mask := uint32(1)<<width - 1
	var r, ge uint32
	for i := uint32(0); i < 32; i += width {
		j, sub := i, false
		switch o {
		case 4, 5:
			sub = true
		case 2: // ASX: subtract in the low half, add in the high half
			j, sub = 16-i, i == 0
		case 6: // SAX
			j, sub = 16-i, i != 0
		}
		x, y := int64(a>>i&mask), int64(b>>j&mask)
		if !unsigned {
			sh := 64 - width
			x, y = x<<sh>>sh, y<<sh>>sh
		}
		v := x + y
		if sub {
			v = x - y
		}
		switch kind {
		case 0:
			set := v >= 0
			if unsigned && !sub {
				set = v > int64(mask)
			}
			if set {
				ge |= (1<<(width/8) - 1) << (i / 8)
			}
		case 1:
			var s uint32
			if unsigned {
				s, _ = satU(v, width)
			} else {
				s, _ = satS(v, width)
			}
			v = int64(s)
		case 2:
			v >>= 1
		}
		r |= uint32(v) & mask << i
	}
	if kind == 0 {
		c.ge = ge
	}
	c.r[d] = r
}

func half(v, top uint32) int64 { return int64(int16(v >> (16 * top))) }

func (c *cpu) multiply(h1, h2 uint32) {
	n, a, d, m := c.r[h1&15], h2>>12, h2>>8&15, c.r[h2&15]
	acc := int64(0)
	if a != 15 {
		acc = int64(int32(c.r[a]))
	}
	x, y := h2>>5&1, h2>>4&1
	var v int64
	switch h1 >> 4 & 7 {
	case 0:
		p := n * m
		if h2>>4&3 == 1 {
			c.r[d] = c.r[a] - p
		} else {
			c.r[d] = uint32(acc) + p
		}
		return
	case 1:
		v = half(n, x)*half(m, y) + acc
	case 2, 4: // SMUAD, SMLAD, SMUSD, SMLSD
		p, q := half(n, 0)*half(m, y), half(n, 1)*half(m, 1-y)
		if h1>>4&7 == 4 {
			q = -q
		}
		v = p + q + acc
	case 3:
		v = int64(int32(n))*half(m, y)>>16 + acc
	case 5, 6: // SMMUL, SMMLA, SMMLS
		p := int64(int32(n)) * int64(int32(m))
		if h1>>4&7 == 6 {
			p = -p
		}
		c.r[d] = uint32((acc<<32 + p + int64(y)<<31) >> 32)
		return
	case 7: // USAD8, USADA8
		for i := 0; i < 32; i += 8 {
			t := int64(n>>i&0xFF) - int64(m>>i&0xFF)
			v += max(t, -t)
		}
		c.r[d] = uint32(v + acc)
		return
	}
	if v != int64(int32(v)) {
		c.q = true
	}
	c.r[d] = uint32(v)
}

func (c *cpu) longMultiply(h1, h2 uint32) {
	n, m, lo, hi := c.r[h1&15], c.r[h2&15], h2>>12, h2>>8&15
	acc := uint64(c.r[hi&15])<<32 | uint64(c.r[lo&15])
	var v uint64
	switch o := h1 >> 4 & 7; {
	case o == 0:
		v = uint64(int64(int32(n)) * int64(int32(m)))
	case o == 1 || o == 3: // SDIV, UDIV
		r := uint32(0)
		if m != 0 {
			if o == 3 {
				r = n / m
			} else {
				r = uint32(int64(int32(n)) / int64(int32(m)))
			}
		}
		c.r[hi] = r
		return
	case o == 2:
		v = uint64(n) * uint64(m)
	case o == 4 && h2>>4&15 == 0:
		v = acc + uint64(int64(int32(n))*int64(int32(m)))
	case o == 4 && h2>>6&3 == 2:
		v = acc + uint64(half(n, h2>>5&1)*half(m, h2>>4&1))
	case o == 4 || o == 5: // SMLALD, SMLSLD
		x := h2 >> 4 & 1
		p, q := half(n, 0)*half(m, x), half(n, 1)*half(m, 1-x)
		if o == 5 {
			q = -q
		}
		v = acc + uint64(p+q)
	case o == 6 && h2>>4&15 == 6: // UMAAL
		v = uint64(n)*uint64(m) + uint64(c.r[lo]) + uint64(c.r[hi])
	case o == 6:
		v = acc + uint64(n)*uint64(m)
	default:
		c.undefined(h1)
	}
	c.r[lo], c.r[hi] = uint32(v), uint32(v>>32)
}
