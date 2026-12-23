// Package serialport opens a USB serial adapter (CP210x, CH340, FTDI, native USB CDC) as a raw 8N1 port
// and controls its DTR/RTS lines, which an ESP32 DevKit wires to EN and GPIO0.
package serialport

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// Port is an open serial device.
type Port struct {
	f    *os.File
	fd   int
	path string
}

// Path is the device the port was opened from.
func (p *Port) Path() string { return p.path }

// Read returns (0, nil) when no byte arrives within about 100 ms, and io.EOF once the device is gone.
func (p *Port) Read(b []byte) (int, error) { return p.read(b) }

func (p *Port) Write(b []byte) (int, error) { return p.f.Write(b) }

func (p *Port) Close() error { return p.f.Close() }

// ResetESP32 pulses EN through the DevKit's auto-reset transistors (RTS low drives EN low)
// with GPIO0 high, so the chip restarts into the application, not the ROM bootloader.
func (p *Port) ResetESP32() error {
	if err := p.SetDTR(false); err != nil {
		return err
	}
	if err := p.SetRTS(true); err != nil {
		return err
	}
	time.Sleep(120 * time.Millisecond)
	return p.SetRTS(false)
}

// ErrUnsupported is returned on systems without a termios implementation here.
var ErrUnsupported = errors.New("serial ports are only supported on macOS and Linux")

// patterns are the device names USB serial adapters get. On macOS the cu.* node is the one that does not
// wait for carrier detect.
var patterns = []string{
	"/dev/cu.usbserial*", "/dev/cu.SLAB_USBtoUART*", "/dev/cu.wchusbserial*", "/dev/cu.usbmodem*",
	"/dev/ttyUSB*", "/dev/ttyACM*",
}

// List returns the USB serial devices that are plugged in now.
func List() []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range patterns {
		m, _ := filepath.Glob(p)
		for _, d := range m {
			if !seen[d] {
				seen[d] = true
				out = append(out, d)
			}
		}
	}
	sort.Strings(out)
	return out
}
