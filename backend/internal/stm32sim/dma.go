package stm32sim

import "strconv"

// dmaChannel is a DMA channel (F0/F1/F3/G0/G4/L4) or stream (F4/F7). A transfer completes in
// one go shortly after it is enabled; circular ones repeat every millisecond.
type dmaChannel struct {
	n        int
	base, cr uint32 // controller and channel registers
	stream   bool
	irq      uint32
	at       uint64
}

func (s *soc) addDMA() {
	stream := s.family == "F4" || s.family == "F7"
	for unit := 1; unit <= 2; unit++ {
		base := uint32(0x40020000 + (unit-1)*0x400)
		first, last := 1, 8
		if stream {
			base, first, last = base+0x6000, 0, 7
		}
		for n := first; n <= last; n++ {
			cr := base + 8 + uint32(n-1)*20
			if stream {
				cr = base + 0x10 + uint32(n)*0x18
			}
			irq := s.irq["DMA"+strconv.Itoa(unit)+"_"+strconv.Itoa(n)]
			if irq != 0 {
				s.dma = append(s.dma, &dmaChannel{n: n, base: base, cr: cr, stream: stream, irq: irq, at: noEvent})
			}
		}
	}
}

// flags returns the interrupt status register and the bit position of a channel's flags.
func (d *dmaChannel) flags() (reg, shift uint32) {
	if d.stream {
		return d.base + uint32(d.n/4)*4, []uint32{0, 6, 16, 22}[d.n%4]
	}
	return d.base, uint32(d.n-1) * 4
}

// dmaWrite handles writes to the DMA controllers.
func (s *soc) dmaWrite(a, v uint32) bool {
	for _, d := range s.dma {
		if isr, _ := d.flags(); a == isr {
			return true // read-only
		} else if d.stream && a == isr+8 || !d.stream && a == isr+4 { // clear flags
			if !d.stream {
				for i := uint32(0); i < 32; i += 4 {
					if v>>i&1 == 1 {
						v |= 15 << i
					}
				}
			}
			s.regs[isr] &^= v
			return true
		}
		if a == d.cr {
			on := s.regs[a]&1 == 0 && v&1 == 1
			s.regs[a] = v
			if on {
				d.at = s.cycles + 2000
			} else if v&1 == 0 {
				d.at = noEvent
			}
			s.schedule()
			return true
		}
	}
	return false
}

func (s *soc) dmaRun(d *dmaChannel) {
	cr := s.regs[d.cr]
	n := s.regs[d.cr+4] & 0xFFFF
	per, mem := s.regs[d.cr+8], s.regs[d.cr+12]
	pinc, minc, psize, msize, circ := cr>>6&1, cr>>7&1, cr>>8&3, cr>>10&3, cr>>5&1 == 1
	out, m2m := cr>>4&1 == 1, cr>>14&1 == 1
	if d.stream {
		pinc, minc, psize, msize, circ = cr>>9&1, cr>>10&1, cr>>11&3, cr>>13&3, cr>>8&1 == 1
		out, m2m = cr>>6&3 == 1, false
	}
	for i := uint32(0); i < n; i++ {
		p, m := per+i*pinc<<psize, mem+i*minc<<msize
		if out {
			s.store(p, s.load(m, 1<<msize), 1<<psize)
		} else {
			s.store(m, s.load(p, 1<<psize), 1<<msize)
		}
	}
	isr, sh := d.flags()
	if d.stream {
		s.regs[isr] |= 0x30 << sh // half and full transfer
	} else {
		s.regs[isr] |= 7 << sh
	}
	d.at = noEvent
	if circ && !m2m {
		d.at = s.cycles + uint64(s.hclk/1000)
	} else {
		s.regs[d.cr+4] = 0
		if d.stream {
			s.regs[d.cr] &^= 1
		}
	}
	s.dmaIRQ(d)
}

func (s *soc) dmaIRQ(d *dmaChannel) {
	isr, sh := d.flags()
	f, en := s.regs[isr]>>sh&15, s.regs[d.cr]&15
	if d.stream {
		// TCIE/HTIE are CR bits 4 and 3, TCIF/HTIF are flag bits 5 and 4
		f, en = s.regs[isr]>>sh>>4&3, s.regs[d.cr]>>3&3
	} else {
		f, en = f&6, en&6
	}
	if f&en != 0 {
		s.setPend(excIRQ0 + d.irq)
	}
}
