package stm32sim

import "math"

// Floating point: FPv4-SP and the double-precision forms of the Cortex-M7.

func (c *cpu) dreg(i uint32) uint64 {
	if i > 15 {
		c.undefined(i)
	}
	return uint64(c.s[2*i+1])<<32 | uint64(c.s[2*i])
}

func (c *cpu) setD(i uint32, v uint64) {
	if i > 15 {
		c.undefined(i)
	}
	c.s[2*i], c.s[2*i+1] = uint32(v), uint32(v>>32)
}

func (c *cpu) f(dp bool, i uint32) float64 {
	if dp {
		return math.Float64frombits(c.dreg(i))
	}
	return float64(math.Float32frombits(c.s[i]))
}

func (c *cpu) setF(dp bool, i uint32, v float64) {
	switch {
	case dp && math.IsNaN(v):
		c.setD(i, 0x7FF8000000000000)
	case dp:
		c.setD(i, math.Float64bits(v))
	case math.IsNaN(v):
		c.s[i] = 0x7FC00000
	default:
		c.s[i] = math.Float32bits(float32(v))
	}
}

func (c *cpu) fpu(h1, h2 uint32) {
	if h2>>9&7 != 5 { // coprocessors 10 and 11
		c.undefined(h1)
	}
	c.control |= 4
	dp := h2>>8&1 == 1
	reg := func(four, one uint32) uint32 { // register number from its 4-bit and 1-bit fields
		if dp {
			return one<<4 | four
		}
		return four<<1 | one
	}
	d, n, m := reg(h2>>12, h1>>6&1), reg(h1&15, h2>>7&1), reg(h2&15, h2>>5&1)
	if h1>>8&15 == 14 || h1>>8&15 == 15 {
		if h1>>12 == 0xF {
			c.fpuV5(h1, h2, dp, d, n, m)
			return
		}
		if h2>>4&1 == 1 {
			c.fpuMove(h1, h2, dp, reg(h1&15, h2>>7&1))
			return
		}
		c.fpuData(h1, h2, dp, d, n, m)
		return
	}
	// loads, stores and two-register moves
	if h1>>5&7 == 2 && h1>>8&1 == 0 {
		t, t2 := h2>>12, h1&15
		if dp {
			if h1>>4&1 == 1 {
				v := c.dreg(m)
				c.r[t], c.r[t2] = uint32(v), uint32(v>>32)
			} else {
				c.setD(m, uint64(c.r[t2])<<32|uint64(c.r[t]))
			}
		} else if h1>>4&1 == 1 {
			c.r[t], c.r[t2] = c.s[m], c.s[(m+1)&31]
		} else {
			c.s[m], c.s[(m+1)&31] = c.r[t], c.r[t2]
		}
		return
	}
	rn, imm := h1&15, h2&0xFF*4
	a := c.r[rn]
	if rn == 15 {
		a = (c.r[15] + 4) &^ 3
	}
	first, cnt := d, h2&0xFF
	if dp {
		first = d * 2
		cnt &^= 1
	}
	if h1>>8&1 == 1 && h1>>5&1 == 0 { // VLDR, VSTR
		cnt = 1 + b2u(dp)
		if h1>>7&1 == 1 {
			a += imm
		} else {
			a -= imm
		}
	} else if h1>>8&1 == 1 { // decrement before
		a -= imm
		c.r[rn] = a
	} else if h1>>5&1 == 1 {
		c.r[rn] = a + imm
	}
	if first+cnt > 32 {
		c.undefined(h1)
	}
	for i := uint32(0); i < cnt; i++ {
		if h1>>4&1 == 1 {
			c.s[first+i] = c.load(a+4*i, 4)
		} else {
			c.store(a+4*i, c.s[first+i], 4)
		}
	}
}

func (c *cpu) fpuMove(h1, h2 uint32, dp bool, n uint32) {
	t, load := h2>>12, h1>>4&1 == 1
	switch o := h1 >> 5 & 7; {
	case o == 7: // VMRS, VMSR
		switch {
		case !load:
			c.fpscr = c.r[t]
		case t == 15:
			x := c.fpscr
			c.n, c.z, c.c, c.v = x>>31&1 == 1, x>>30&1 == 1, x>>29&1 == 1, x>>28&1 == 1
		default:
			c.r[t] = c.fpscr
		}
	case dp: // one half of a double register
		i := (h2>>7&1<<4|h1&15)*2 + h1>>5&1
		if i > 31 {
			c.undefined(h1)
		}
		n = i
		fallthrough
	case o == 0:
		if load {
			c.r[t] = c.s[n]
		} else {
			c.s[n] = c.r[t]
		}
	default:
		c.undefined(h1)
	}
}

func (c *cpu) fpuData(h1, h2 uint32, dp bool, d, n, m uint32) {
	op := h2 >> 6 & 1
	set := func(v float64) { c.setF(dp, d, v) }
	bin := func() (float64, float64) { return c.f(dp, n), c.f(dp, m) }
	mul := func() float64 { // the product is rounded before the accumulate
		a, b := bin()
		if dp {
			return float64(a * b)
		}
		return float64(float32(a * b))
	}
	switch h1>>5&4 | h1>>4&3 {
	case 0: // VMLA, VMLS
		p := mul()
		if op == 1 {
			p = -p
		}
		set(c.f(dp, d) + p)
	case 1: // VNMLS, VNMLA
		p := mul()
		if op == 1 {
			p = -p
		}
		set(-c.f(dp, d) + p)
	case 2: // VMUL, VNMUL
		p := mul()
		if op == 1 {
			p = -p
		}
		set(p)
	case 3:
		a, b := bin()
		if op == 1 {
			b = -b
		}
		set(a + b)
	case 4:
		a, b := bin()
		set(a / b)
	case 5, 6: // VFNMS, VFNMA, VFMA, VFMS
		a, b := bin()
		if op == 1 {
			a = -a
		}
		acc := c.f(dp, d)
		if h1>>4&3 == 1 {
			acc = -acc
		}
		if dp {
			set(math.FMA(a, b, acc))
		} else {
			set(addOdd(a*b, acc))
		}
	case 7:
		c.fpuUnary(h1, h2, dp, d, m)
	}
}

func (c *cpu) fpuUnary(h1, h2 uint32, dp bool, d, m uint32) {
	sreg := func(four, one uint32) uint32 { return four<<1 | one } // always single precision
	if h2>>6&1 == 0 {                                              // VMOV immediate
		i := h1&15<<4 | h2&15
		exp := int(i>>4&7) ^ 4
		v := float64(16+i&15) / 16 * math.Pow(2, float64(exp-3))
		if i>>7 == 1 {
			v = -v
		}
		c.setF(dp, d, v)
		return
	}
	hi := h2>>7&1 == 1
	switch o := h1 & 15; o {
	case 0, 1: // VMOV, VABS, VNEG and VSQRT; the first three only touch the sign bit
		if o == 1 && hi {
			c.setF(dp, d, math.Sqrt(c.f(dp, m)))
			return
		}
		w, src := d, m
		if dp {
			if d > 15 || m > 15 {
				c.undefined(h1)
			}
			c.s[2*d] = c.s[2*m]
			w, src = 2*d+1, 2*m+1
		}
		v := c.s[src]
		if o == 1 {
			v ^= 1 << 31
		} else if hi {
			v &^= 1 << 31
		}
		c.s[w] = v
	case 2, 3: // VCVTB, VCVTT
		sh := h2 >> 7 & 1 * 16
		if o == 2 {
			c.setF(dp, d, halfToFloat(uint16(c.s[sreg(h2&15, h2>>5&1)]>>sh)))
		} else {
			sd := sreg(h2>>12, h1>>6&1)
			c.s[sd] = c.s[sd]&^(0xFFFF<<sh) | uint32(floatToHalf(c.f(dp, m)))<<sh
		}
	case 4, 5:
		a, b := c.f(dp, d), 0.0
		if o == 4 {
			b = c.f(dp, m)
		}
		f := uint32(2) // greater
		switch {
		case a != a || b != b:
			f = 3
		case a == b:
			f = 6
		case a < b:
			f = 8
		}
		c.fpscr = c.fpscr&0x0FFFFFFF | f<<28
	case 6, 7:
		if o == 7 && hi { // VCVT between single and double
			if dp {
				c.setF(false, sreg(h2>>12, h1>>6&1), c.f(true, m))
			} else {
				c.setF(true, h1>>6&1<<4|h2>>12, c.f(false, m))
			}
			return
		}
		v := c.f(dp, m)
		if o == 6 && hi {
			v = math.Trunc(v)
		} else {
			v = c.roundFP(v)
		}
		c.setF(dp, d, v)
	case 8:
		v := c.s[sreg(h2&15, h2>>5&1)]
		if hi {
			c.setF(dp, d, float64(int32(v)))
		} else {
			c.setF(dp, d, float64(v))
		}
	case 12, 13:
		v := c.f(dp, m)
		if hi {
			v = math.Trunc(v)
		} else {
			v = c.roundFP(v)
		}
		c.s[sreg(h2>>12, h1>>6&1)] = toInt(v, 32, o == 13)
	case 10, 11, 14, 15: // fixed point
		size := uint32(16)
		if hi {
			size = 32
		}
		scale := math.Ldexp(1, int(size)-int(h2&15<<1|h2>>5&1))
		unsigned := o&1 == 1
		i := d
		if dp {
			i = 2 * d
		}
		if o < 12 {
			raw := c.s[i]
			var x float64
			switch {
			case size == 16 && unsigned:
				x = float64(uint16(raw))
			case size == 16:
				x = float64(int16(raw))
			case unsigned:
				x = float64(raw)
			default:
				x = float64(int32(raw))
			}
			c.setF(dp, d, x/scale)
			return
		}
		r := toInt(math.Trunc(c.f(dp, d)*scale), size, !unsigned)
		if dp {
			c.s[i+1] = uint32(int32(r) >> 31)
			if unsigned {
				c.s[i+1] = 0
			}
		}
		c.s[i] = r
	default:
		c.undefined(h1)
	}
}

// fpuV5 has the instructions the Cortex-M7 adds: VSEL, VMAXNM, VMINNM, VRINT and VCVT with a
// rounding mode in the instruction.
func (c *cpu) fpuV5(h1, h2 uint32, dp bool, d, n, m uint32) {
	switch {
	case h1>>7&1 == 0:
		ok := [4]bool{c.z, c.v, c.n == c.v, c.n == c.v && !c.z}[h1>>4&3]
		if !ok {
			n = m
		}
		if dp {
			c.setD(d, c.dreg(n))
		} else {
			c.s[d] = c.s[n]
		}
	case h1>>4&3 == 0:
		a, b := c.f(dp, n), c.f(dp, m)
		switch {
		case a != a:
			a = b
		case b != b:
		case h2>>6&1 == 1:
			a = math.Min(a, b)
		default:
			a = math.Max(a, b)
		}
		c.setF(dp, d, a)
	default:
		v := c.f(dp, m)
		switch h1 & 3 {
		case 0:
			v = math.Round(v)
		case 1:
			v = math.RoundToEven(v)
		case 2:
			v = math.Ceil(v)
		case 3:
			v = math.Floor(v)
		}
		if h1>>2&1 == 1 {
			c.s[h2>>12<<1|h1>>6&1] = toInt(v, 32, h2>>7&1 == 1)
		} else {
			c.setF(dp, d, v)
		}
	}
}

func (c *cpu) roundFP(v float64) float64 {
	switch c.fpscr >> 22 & 3 {
	case 1:
		return math.Ceil(v)
	case 2:
		return math.Floor(v)
	case 3:
		return math.Trunc(v)
	}
	return math.RoundToEven(v)
}

// toInt converts with saturation; NaN becomes 0.
func toInt(v float64, size uint32, signed bool) uint32 {
	if v != v {
		return 0
	}
	lo, hi := 0.0, math.Ldexp(1, int(size))-1
	if signed {
		lo, hi = -math.Ldexp(1, int(size)-1), math.Ldexp(1, int(size)-1)-1
	}
	return uint32(int64(math.Max(lo, math.Min(hi, v))))
}

func halfToFloat(h uint16) float64 {
	e, f := int(h>>10&31), float64(h&0x3FF)
	v := 0.0
	switch e {
	case 0:
		v = math.Ldexp(f, -24)
	case 31:
		if v = math.Inf(1); f != 0 {
			v = math.NaN()
		}
	default:
		v = math.Ldexp(1024+f, e-25)
	}
	if h>>15 == 1 {
		v = -v
	}
	return v
}

func floatToHalf(v float64) uint16 {
	s := uint16(math.Float64bits(v) >> 63 << 15)
	a := math.Abs(v)
	switch {
	case v != v:
		return 0x7E00
	case a >= 65520:
		return s | 0x7C00
	case a < math.Ldexp(1, -14):
		return s | uint16(math.RoundToEven(math.Ldexp(a, 24)))
	}
	f, e := math.Frexp(a) // a = f·2^e with f in [0.5, 1)
	return s | uint16(int(math.RoundToEven(f*2048))-1024+(e+14)<<10)
}

// addOdd adds two numbers and rounds to odd, so that rounding the sum to single precision
// afterwards gives the correctly rounded result.
func addOdd(a, b float64) float64 {
	s := a + b
	t := s - a
	err := (a - (s - t)) + (b - t)
	u := math.Float64bits(s)
	if err == 0 || err != err || math.IsInf(s, 0) || u&1 == 1 {
		return s
	}
	if (err > 0) == (s > 0) {
		return math.Float64frombits(u + 1)
	}
	return math.Float64frombits(u - 1)
}
