package main

import (
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeDevice struct {
	in chan []byte // closed = unplugged

	mu    sync.Mutex
	calls []string
}

func (f *fakeDevice) log(s string) {
	f.mu.Lock()
	f.calls = append(f.calls, s)
	f.mu.Unlock()
}

func (f *fakeDevice) history() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.calls, "|")
}

func (f *fakeDevice) Read(b []byte) (int, error) {
	select {
	case d, ok := <-f.in:
		if !ok {
			return 0, io.EOF
		}
		return copy(b, d), nil
	case <-time.After(5 * time.Millisecond):
		return 0, nil
	}
}
func (f *fakeDevice) Write(b []byte) (int, error) { f.log("write " + string(b)); return len(b), nil }
func (f *fakeDevice) SetDTR(on bool) error {
	f.log("dtr " + map[bool]string{true: "1", false: "0"}[on])
	return nil
}
func (f *fakeDevice) SetRTS(on bool) error {
	f.log("rts " + map[bool]string{true: "1", false: "0"}[on])
	return nil
}
func (f *fakeDevice) ResetESP32() error { f.log("reset"); return nil }
func (f *fakeDevice) Close() error      { f.log("close"); return nil }

func fakeBridge() (*serialBridge, *fakeDevice, chan any) {
	dev := &fakeDevice{in: make(chan []byte, 8)}
	events := make(chan any, 8)
	b := newSerialBridge(func(_ string, data any) { events <- data })
	b.list = func() []string { return []string{"/dev/cu.usbserial-1"} }
	b.openDevice = func(string, int) (serialDevice, error) { return dev, nil }
	return b, dev, events
}

func next(t *testing.T, events chan any) any {
	t.Helper()
	select {
	case e := <-events:
		return e
	case <-time.After(2 * time.Second):
		t.Fatal("no event")
		return nil
	}
}

func TestSerialSession(t *testing.T) {
	b, dev, events := fakeBridge()
	if err := b.open("a", "/etc/passwd", 115200); err == nil {
		t.Fatal("opened a path that is not a serial port")
	}
	if err := b.open("a", "/dev/cu.usbserial-1", 115200); err != nil {
		t.Fatal(err)
	}
	dev.in <- []byte("cmd> ")
	if e, ok := next(t, events).(serialData); !ok || e.ID != "a" || string(e.Data) != "cmd> " {
		t.Fatalf("%+v", e)
	}
	if err := b.write("a", []byte("PING\r")); err != nil {
		t.Fatal(err)
	}
	if err := b.signals("a", false, true); err != nil {
		t.Fatal(err)
	}
	if err := b.write("old", []byte("x")); err == nil {
		t.Fatal("a stale page wrote to the port")
	}
	b.close("old")
	b.close("a")
	b.close("a")
	if got := dev.history(); got != "write PING\r|dtr 0|rts 1|close" {
		t.Fatal(got)
	}
	if len(events) != 0 {
		t.Fatal("a requested close must not look like an unplugged cable")
	}
}

func TestSerialUnplugged(t *testing.T) {
	b, dev, events := fakeBridge()
	if err := b.open("a", "/dev/cu.usbserial-1", 115200); err != nil {
		t.Fatal(err)
	}
	close(dev.in)
	if e, ok := next(t, events).(serialClosed); !ok || e.ID != "a" || e.Error == "" {
		t.Fatalf("%+v", e)
	}
	if err := b.write("a", nil); err == nil {
		t.Fatal("still open")
	}
	b.park()
	if got := dev.history(); got != "close" {
		t.Fatal(got)
	}
}

// Quitting or reloading with the motor running must stop it before the port is released.
func TestSerialPark(t *testing.T) {
	b, dev, _ := fakeBridge()
	b.park() // nothing open
	if err := b.open("a", "/dev/cu.usbserial-1", 115200); err != nil {
		t.Fatal(err)
	}
	b.park()
	if got := dev.history(); !slices.Equal(strings.Split(got, "|"), []string{"write \rOFF\r", "reset", "close"}) {
		t.Fatal(got)
	}
}
