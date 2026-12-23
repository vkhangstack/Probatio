package fwsim

import (
	"context"
	"strings"
	"time"

	"boardcheck/internal/stm32sim"
)

const (
	stm32Seconds = 10               // simulated time
	stm32Wall    = 30 * time.Second // limit for firmware that never sleeps
)

// runSTM32 fills in res. Without a supported part on the board it leaves Simulated false.
func runSTM32(ctx context.Context, res *Result, part string) error {
	chip, ok := stm32sim.FindChip(part)
	if !ok {
		return nil
	}
	res.Chip = chip.Name
	if !chip.Supported() {
		return nil
	}
	r, err := stm32sim.Run(ctx, chip, res.Image.stm32, stm32Seconds, stm32Wall)
	if err != nil {
		return err
	}
	res.Simulated, res.Started = true, r.Started
	res.Seconds, res.Crash, res.Reset = r.Seconds, r.Crash, r.Reset
	res.Console = strings.ToValidUTF8(strings.ReplaceAll(r.Console, "\x00", ""), "")
	for _, p := range r.Pins {
		res.Pins = append(res.Pins, PinUse{GPIO: p.Pin, Mode: p.Mode, PeakPct: p.PeakPct, FreqHz: p.FreqHz})
	}
	return nil
}
