package fwsim

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeApp builds a minimal valid ESP32 application image.
func fakeApp(chip uint16) []byte {
	desc := make([]byte, 256)
	binary.LittleEndian.PutUint32(desc, 0xABCD5432)
	copy(desc[16:], "1.2.3")
	copy(desc[48:], "demo")
	copy(desc[112:], "v5.5.1")
	d := make([]byte, headerLen)
	d[0], d[1], d[3], d[23] = imageMagic, 1, 0x20, 1
	binary.LittleEndian.PutUint16(d[12:], chip)
	d = binary.LittleEndian.AppendUint32(d, 0x3F400020)
	d = binary.LittleEndian.AppendUint32(d, uint32(len(desc)))
	d = append(d, desc...)
	sum := byte(0xEF)
	for _, b := range desc {
		sum ^= b
	}
	for len(d)%16 != 15 {
		d = append(d, 0)
	}
	d = append(d, sum)
	h := sha256.Sum256(d)
	return append(d, h[:]...)
}

func TestParseImage(t *testing.T) {
	app := fakeApp(0)
	img, err := ParseImage(app)
	if err != nil {
		t.Fatal(err)
	}
	if img.Kind != "app" || img.Project != "demo" || img.Version != "1.2.3" || img.IDF != "v5.5.1" || img.FlashMB != 4 {
		t.Fatalf("%+v", img)
	}

	flash, err := flashImage(app, img)
	if err != nil || len(flash) != 4<<20 {
		t.Fatal(len(flash), err)
	}
	merged, err := ParseImage(flash)
	if err != nil || merged.Kind != "flash" || merged.Project != "demo" {
		t.Fatalf("merged image: %+v %v", merged, err)
	}

	// Layout from ESP-IDF's gen_esp32part.py: entries, then EB EB, 14 x FF and their MD5.
	table := flash[tableAt:appAt]
	sum := md5.Sum(table[:96])
	if !bytes.Equal(table[96:98], []byte{0xEB, 0xEB}) || !bytes.Equal(table[112:128], sum[:]) || table[128] != 0xFF {
		t.Errorf("partition table checksum entry: % x", table[96:129])
	}

	edit := func(i int, b byte) []byte { d := bytes.Clone(app); d[i] ^= b; return d }
	for name, c := range map[string]struct {
		data []byte
		want string
	}{
		"empty":      {nil, "not an ESP32"},
		"elf":        {append([]byte("\x7fELF"), make([]byte, 200)...), "corrupt ELF"},
		"s3":         {fakeApp(9), "ESP32-S3"},
		"bit flip":   {edit(100, 1), "checksum"},
		"hash":       {edit(len(app)-1, 1), "SHA-256"},
		"cut":        {app[:150], "truncated"},
		"no hash":    {app[:len(app)-8], "truncated"},
		"bootloader": {bootloader, "bootloader.bin"},
		"too big":    {make([]byte, 17<<20), "larger"},
	} {
		if _, err := ParseImage(c.data); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want %q", name, err, c.want)
		}
	}
	for n := 0; n < len(app); n += 7 { // no prefix may panic
		_, _ = ParseImage(app[:n])
	}
}

// The trace was recorded from real firmware, see README.md.
func TestPinsFromRecordedTrace(t *testing.T) {
	data, err := os.ReadFile("testdata/motor_demo.trace")
	if err != nil {
		t.Fatal(err)
	}
	w := &traceWriter{pins: newPins(), other: capped{max: 100}}
	for len(data) > 0 { // pipes split lines anywhere
		n := min(37, len(data))
		_, _ = w.Write(data[:n])
		data = data[n:]
	}
	got := map[int]PinUse{}
	for _, u := range w.pins.list() {
		got[u.GPIO] = u
	}
	if u := got[25]; u.Mode != "pwm" || u.FreqHz != 20000 || u.PeakPct < 59 || u.PeakPct > 60 {
		t.Errorf("GPIO25: %+v", u)
	}
	if u := got[4]; u.Mode != "gpio" || u.PeakPct != 100 {
		t.Errorf("GPIO4: %+v", u)
	}
	if got[22].Signal != "SDA" || got[21].Signal != "SCL" {
		t.Errorf("I2C: %+v %+v", got[22], got[21])
	}
	if len(got) != 4 {
		t.Errorf("unexpected pins: %+v", got)
	}
}

// gpio_config() for an input clears and sets only the output-enable bits of the signal
// register, which QEMU reads back as 0.
func TestInputPinIsNotReportedAsOutput(t *testing.T) {
	p := newPins()
	for _, v := range []uint32{0, 1 << 10} {
		p.write(gpioFunc0+34*4, v)
	}
	if got := p.list(); len(got) != 0 {
		t.Fatalf("input reported as output: %+v", got)
	}
	p.write(gpioFunc0+25*4, sigLEDC+8) // routed to LEDC, then the same bit update
	p.write(gpioFunc0+25*4, 1<<10)
	p.write(gpioBase+0x24, 1<<25)
	if got := p.list(); len(got) != 1 || got[0].Mode != "pwm" {
		t.Fatalf("lost the selected signal: %+v", got)
	}
}

func TestRunWithoutQEMUOnlyChecksTheFile(t *testing.T) {
	r, err := Config{}.Run(context.Background(), "a.bin", fakeApp(0), "")
	if err != nil || r.Simulated || r.Image.Project != "demo" {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := (Config{}).Run(context.Background(), "a.bin", []byte("x"), ""); err == nil {
		t.Fatal("garbage accepted")
	}
}

// A shell script stands in for QEMU to check when a run is stopped.
func TestRunTiming(t *testing.T) {
	for _, c := range []struct {
		name, script   string
		started, reset bool
		atLeast        time.Duration
	}{
		{"stops after the application ran", "echo 'Calling app_main()'; exec sleep 30", true, false, 200 * time.Millisecond},
		{"waits for a slow boot", "sleep 0.5; echo 'Calling app_main()'; exec sleep 30", true, false, 1400 * time.Millisecond},
		{"gives up when nothing starts", "exec sleep 30", false, false, 2500 * time.Millisecond},
		{"long log is cut", "echo 'Calling app_main()'; head -c 300000 /dev/zero | tr '\\0' x; exec sleep 30", true, false, 200 * time.Millisecond},
		{"chip reset", "echo 'Calling app_main()'", true, true, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			qemu := filepath.Join(t.TempDir(), "qemu")
			if err := os.WriteFile(qemu, []byte("#!/bin/sh\n"+c.script+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			cfg := Config{QEMU: qemu, Duration: 200 * time.Millisecond, MaxWait: 2500 * time.Millisecond}
			t0 := time.Now()
			r, err := cfg.Run(context.Background(), "a.bin", fakeApp(0), "")
			if err != nil {
				t.Fatal(err)
			}
			if len(r.Console) > maxConsole {
				t.Errorf("console kept %d bytes", len(r.Console))
			}
			if d := time.Since(t0); r.Started != c.started || r.Reset != c.reset || d < c.atLeast || d > 10*time.Second {
				t.Errorf("started %v reset %v after %s", r.Started, r.Reset, d)
			}
		})
	}
}

// TestRealFirmware boots $PROBATIO_TEST_FIRMWARE in QEMU when both are available.
func TestRealFirmware(t *testing.T) {
	file := os.Getenv("PROBATIO_TEST_FIRMWARE")
	c := Detect(context.Background())
	if file == "" || !c.Available() {
		t.Skip("needs PROBATIO_TEST_FIRMWARE and Espressif QEMU")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.Run(context.Background(), file, data, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%+v", r)
	if !r.Simulated || r.Console == "" {
		t.Fatal("firmware did not boot")
	}
}
