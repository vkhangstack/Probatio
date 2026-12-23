package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// openPTY returns the master side and the slave device path. The slave stands in for the USB serial adapter.
func openPTY(t *testing.T) (*os.File, string) {
	m, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skip("no pty:", err)
	}
	t.Cleanup(func() { m.Close() })
	fd := int(m.Fd())
	if err := unix.IoctlSetInt(fd, unix.TIOCPTYGRANT, 0); err != nil {
		t.Skip("grantpt:", err)
	}
	if err := unix.IoctlSetInt(fd, unix.TIOCPTYUNLK, 0); err != nil {
		t.Skip("unlockpt:", err)
	}
	n, err := ptsname(fd)
	if err != nil {
		t.Skip("ptsname:", err)
	}
	return m, n
}

func ptsname(fd int) (string, error) {
	buf := make([]byte, 128)
	if err := ioctlPtr(fd, unix.TIOCPTYGNAME, buf); err != nil {
		return "", err
	}
	return string(buf[:bytes.IndexByte(buf, 0)]), nil
}

// fakeFirmware behaves like firmware/bringup's console: it flushes its input before each prompt,
// so an answer typed too early is lost, exactly as on the ESP32.
func fakeFirmware(m *os.File, answers chan<- string) {
	in := make(chan byte, 256)
	go func() {
		b := make([]byte, 64)
		for {
			n, err := m.Read(b)
			for _, c := range b[:n] {
				in <- c
			}
			if err != nil {
				close(in)
				return
			}
		}
	}()
	flush := func() {
		for {
			select {
			case <-in:
			default:
				return
			}
		}
	}
	readLine := func() string {
		var s []byte
		for c := range in {
			if c == '\r' || c == '\n' {
				m.Write([]byte("\n"))
				return string(s)
			}
			s = append(s, c)
			m.Write([]byte{c})
		}
		return string(s)
	}
	w := func(s string) { m.Write([]byte(s)) }
	time.Sleep(100 * time.Millisecond)
	w("ets Jun  8 2016 00:22:57\r\n\nProbatio board bring-up\n")
	w("\nBRINGUP step=boot result=PASS code=ok detail=\"clean reset\"\n")
	w("\nBRINGUP step=pins result=PASS code=ok detail=\"PWM on GPIO25\"\n")
	for _, r := range []string{"+12V at J1", "+5V at J2 pin 15", "+3V3 at J3 pin 15"} {
		w("Measure " + r + " to GND, in mV: ")
		flush()
		answers <- readLine()
	}
	w("\nBRINGUP step=rails result=PASS code=ok detail=\"12 V, 5 V and 3.3 V in range\"\n")
	w("\nBRINGUP step=i2c result=SKIP code=no_device detail=\"bus idles high, but nothing is plugged into J5\"\n")
	w("BRINGUP verdict=INCOMPLETE\nMotor is off. Press RESET (EN) to run again.\n")
}

func TestBenchSessionOverPTY(t *testing.T) {
	m, dev := openPTY(t)
	answers := make(chan string, 8)
	go fakeFirmware(m, answers)

	// Piped stdin, with every answer written up front: the session must hold each one until its prompt.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	w.WriteString("12010\n5020\n3300\n")
	w.Close()

	res, err := session(dev, 115200, false, 10*time.Second, r)
	if err != nil {
		t.Fatal(err)
	}
	if res.Verdict != "INCOMPLETE" || len(res.Steps) != 4 {
		t.Fatalf("verdict %s, steps %+v\nlog:\n%s", res.Verdict, res.Steps, res.Log)
	}
	close(answers)
	var got []string
	for a := range answers {
		got = append(got, a)
	}
	if strings.Join(got, ",") != "12010,5020,3300" {
		t.Fatalf("firmware received %q", got)
	}
	if !strings.Contains(res.Log, "Probatio board bring-up") || res.Port != dev {
		t.Fatalf("log/port not kept: %q %q", res.Port, res.Log)
	}
}

func TestBenchSessionDisconnect(t *testing.T) {
	m, dev := openPTY(t)
	go func() {
		time.Sleep(100 * time.Millisecond)
		m.Write([]byte("\nProbatio board bring-up\nBRINGUP step=boot result=PASS code=ok detail=\"clean reset\"\n"))
		time.Sleep(200 * time.Millisecond)
		m.Close() // USB unplugged
	}()
	r, w, _ := os.Pipe()
	defer r.Close()
	defer w.Close()
	res, err := session(dev, 115200, false, 10*time.Second, r)
	if err == nil || res == nil || res.Verdict != "ABORTED" || len(res.Steps) != 1 {
		t.Fatalf("err %v, res %+v", err, res)
	}
}
