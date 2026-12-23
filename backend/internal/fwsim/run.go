package fwsim

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Config locates Espressif's QEMU fork. The zero value has no simulator.
type Config struct {
	QEMU     string
	Duration time.Duration // how long the application runs once it has started
	MaxWait  time.Duration // limit for the whole run, including a slow boot
}

// Result is one simulated run.
type Result struct {
	File      string   `json:"file"`
	Image     *Image   `json:"image"`
	Simulated bool     `json:"simulated"`      // false: only the file was checked
	Chip      string   `json:"chip,omitempty"` // STM32 part on the board that the firmware ran as
	Started   bool     `json:"started"`        // the application was reached
	Seconds   float64  `json:"seconds"`
	Pins      []PinUse `json:"pins"`
	Console   string   `json:"console"`
	Crash     string   `json:"crash,omitempty"` // the console line that explains a crash
	Reset     bool     `json:"reset"`           // the chip reset itself before the time was up
}

const (
	defaultDuration = 10 * time.Second
	defaultMaxWait  = 90 * time.Second
	maxConsole      = 64 << 10
)

// Detect finds QEMU through $QEMU_XTENSA, PATH or the ESP-IDF tools directory, and checks
// that it has the esp32 machine (distribution builds of qemu-system-xtensa do not).
func Detect(ctx context.Context) Config {
	c := Config{Duration: defaultDuration, MaxWait: defaultMaxWait}
	candidates := []string{os.Getenv("QEMU_XTENSA")}
	if p, err := exec.LookPath("qemu-system-xtensa"); err == nil {
		candidates = append(candidates, p)
	}
	if home, err := os.UserHomeDir(); err == nil {
		m, _ := filepath.Glob(filepath.Join(home, ".espressif/tools/qemu-xtensa/*/qemu/bin/qemu-system-xtensa"))
		candidates = append(candidates, m...)
	}
	for _, p := range candidates {
		if p == "" {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		out, err := exec.CommandContext(cctx, p, "-machine", "help").Output()
		cancel()
		if err == nil && regexp.MustCompile(`(?m)^esp32\s`).Match(out) {
			c.QEMU = p
			break
		}
	}
	return c
}

// Available reports whether ESP32 firmware can be simulated. STM32 firmware always can.
func (c Config) Available() bool { return c.QEMU != "" }

var crashRe = regexp.MustCompile(`Guru Meditation Error.*|abort\(\) was called.*|assert failed:.*|ESP_ERROR_CHECK failed.*|\*\*\*ERROR\*\*\* A stack overflow.*|No bootable app partitions.*|invalid header: 0x.*`)

// Run validates the firmware and, when QEMU is available, runs it. The guest has no network
// and no access to the host; the run is bounded by c.MaxWait. STM32 firmware runs in-process as
// the given part, the STM32 found on the board ("" when there is none).
func (c Config) Run(ctx context.Context, name string, data []byte, part string) (*Result, error) {
	img, err := ParseImage(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	res := &Result{File: name, Image: img, Pins: []PinUse{}}
	if img.MCU == STM32 {
		return res, runSTM32(ctx, res, part)
	}
	if !c.Available() {
		return res, nil
	}
	flash, err := flashImage(data, img)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	dir, err := os.MkdirTemp("", "probatio-fw-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, "flash.bin"), flash, 0o600); err != nil {
		return nil, err
	}

	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(rctx, c.QEMU,
		"-display", "none", "-monitor", "none", "-serial", "stdio", "-nic", "none", "-no-reboot",
		"-machine", "esp32", "-drive", "file=flash.bin,if=mtd,format=raw",
		// Emulated time is uneven, so the watchdogs would fire on healthy firmware.
		"-global", "driver=timer.esp32.timg,property=wdt_disable,value=true",
		"-trace", "memory_region_ops_write")
	cmd.Dir = dir
	cmd.WaitDelay = 2 * time.Second
	console, trace := &consoleWriter{capped: capped{max: maxConsole}, started: make(chan struct{})}, &traceWriter{pins: newPins(), other: capped{max: 4 << 10}}
	cmd.Stdout, cmd.Stderr = console, trace
	// QEMU drops the serial output once stdin reaches EOF, so hold it open until exit.
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	defer stdin.Close()
	t0 := time.Now()
	go func() {
		limit := time.NewTimer(c.MaxWait)
		defer limit.Stop()
		select {
		case <-rctx.Done():
			return
		case <-limit.C:
		case <-console.started:
			// A slow boot means a slow host (amd64 emulated on Apple Silicon), where the
			// application needs more time for the same work.
			run := time.NewTimer(max(c.Duration, 2*time.Since(t0)))
			defer run.Stop()
			select {
			case <-rctx.Done():
				return
			case <-limit.C:
			case <-run.C:
			}
		}
		cancel()
	}()
	runErr := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	timedOut := rctx.Err() != nil // stopped by the timers above
	if runErr != nil && !timedOut {
		return nil, fmt.Errorf("QEMU failed: %w: %s", runErr, strings.TrimSpace(trace.other.String()))
	}
	res.Simulated = true
	res.Seconds = time.Since(t0).Seconds()
	res.Reset = !timedOut // -no-reboot turns a chip reset into an exit
	res.Pins = trace.pins.list()
	res.Started = console.seen || len(res.Pins) > 0 // logging may be turned off
	res.Console = strings.ToValidUTF8(strings.ReplaceAll(console.String(), "\x00", ""), "")
	res.Crash = strings.TrimSpace(crashRe.FindString(res.Console))
	return res, nil
}

// capped keeps the first max bytes and discards the rest. The buffer is not embedded: its
// ReadFrom would be promoted, and os/exec would use it to bypass Write.
type capped struct {
	buf bytes.Buffer
	max int
}

func (c *capped) String() string { return c.buf.String() }

func (c *capped) Write(b []byte) (int, error) {
	if room := c.max - c.buf.Len(); room > 0 {
		c.buf.Write(b[:min(room, len(b))])
	}
	return len(b), nil
}

// consoleWriter closes started when ESP-IDF announces the application.
type consoleWriter struct {
	capped
	started chan struct{}
	seen    bool
}

func (c *consoleWriter) Write(b []byte) (int, error) {
	n, err := c.capped.Write(b)
	if !c.seen && bytes.Contains(c.buf.Bytes(), []byte("Calling app_main()")) {
		c.seen = true
		close(c.started)
	}
	return n, err
}

// traceWriter feeds QEMU's trace into the pin tracker line by line, so it is never stored.
type traceWriter struct {
	pins  *pins
	rest  []byte
	other capped
}

func (t *traceWriter) Write(b []byte) (int, error) {
	t.rest = append(t.rest, b...)
	buf := t.rest
	for {
		i := bytes.IndexByte(buf, '\n')
		if i < 0 {
			break
		}
		if addr, v, ok := traceLine(buf[:i]); ok {
			t.pins.write(addr, v)
		} else {
			_, _ = t.other.Write(buf[:i+1])
		}
		buf = buf[i+1:]
	}
	t.rest = append(t.rest[:0], buf...)
	return len(b), nil
}
