package stm32sim

import (
	"context"
	"fmt"
	"math"
	"runtime"
	"slices"
	"time"
)

const resetReason = "reset"

// Result is one simulated run.
type Result struct {
	Seconds float64 // simulated time
	Pins    []PinUse
	Console string // everything sent to any UART
	Crash   string // why the firmware cannot continue
	Reset   bool   // the firmware reset the chip
	Started bool   // the firmware used the clock controller of this chip family
}

// Run executes firmware for a stretch of simulated time, or until wall-clock time runs out.
func Run(ctx context.Context, chip Chip, img *Image, simulated float64, wall time.Duration) (res *Result, err error) {
	c := &cpu{flash: make([]byte, flashSize), sram: make([]byte, sramSize), ccm: make([]byte, ccmSize), nextEvent: noEvent}
	for i := range c.flash {
		c.flash[i] = 0xFF
	}
	copy(c.flash[img.Base-flashBase:], img.Data)
	s := newSoC(c, chip)
	c.bus = s
	c.vtor = img.Base
	c.r[13], c.r[14] = c.load(img.Base, 4)&^3, 0xFFFFFFFF
	c.r[15] = c.load(img.Base+4, 4) &^ 1
	c.onReturn = s.levels
	res = &Result{}
	t0 := time.Now()
	func() {
		defer func() {
			if r := recover(); r != nil {
				st, ok := r.(stop)
				if !ok {
					if _, bug := r.(runtime.Error); !bug {
						panic(r)
					}
					st.reason = fmt.Sprintf("HardFault: cannot execute the instruction at 0x%08x", c.r[15])
				}
				if res.Reset = st.reason == resetReason; !res.Reset {
					res.Crash = st.reason
				}
			}
		}()
		const slice = 400_000
		for res.Seconds < simulated && time.Since(t0) < wall && ctx.Err() == nil {
			at := c.cycles
			c.run(at + slice)
			res.Seconds += float64(c.cycles-at) / s.hclk
		}
	}()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if s.settle != noEvent {
		s.observePWM()
	}
	res.Console, res.Started = string(s.console), s.clocked
	for _, u := range s.use {
		u.PeakPct = math.Round(u.PeakPct*10) / 10
		res.Pins = append(res.Pins, *u)
	}
	slices.SortFunc(res.Pins, func(a, b PinUse) int { return a.Pin - b.Pin })
	return res, nil
}
