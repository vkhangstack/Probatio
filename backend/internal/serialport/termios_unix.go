//go:build darwin || linux

package serialport

import (
	"errors"
	"fmt"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// Open opens dev at baud, 8N1, no flow control, raw. DTR and RTS are both released so opening the port
// does not hold an ESP32 in reset or in the bootloader.
func Open(dev string, baud int) (*Port, error) {
	// O_NONBLOCK: on macOS open() of a tty can block until carrier detect without it.
	fd, err := unix.Open(dev, unix.O_RDWR|unix.O_NOCTTY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", dev, err)
	}
	fail := func(e error) (*Port, error) {
		unix.Close(fd)
		return nil, fmt.Errorf("configure %s: %w", dev, e)
	}
	// Exclusive access, so a second monitor (screen, idf.py monitor) cannot steal half the bytes.
	if err := unix.IoctlSetInt(fd, unix.TIOCEXCL, 0); err != nil {
		return fail(fmt.Errorf("port is busy: %w", err))
	}
	t, err := getTermios(fd)
	if err != nil {
		return fail(err)
	}
	makeRaw(t)
	t.Cflag &^= unix.CSIZE | unix.PARENB | unix.CSTOPB | unix.CRTSCTS
	t.Cflag |= unix.CS8 | unix.CREAD | unix.CLOCAL
	t.Cc[unix.VMIN] = 1
	t.Cc[unix.VTIME] = 0
	if err := setSpeed(t, baud); err != nil {
		return fail(err)
	}
	if err := setTermios(fd, t); err != nil {
		return fail(err)
	}
	if err := unix.SetNonblock(fd, false); err != nil {
		return fail(err)
	}
	p := &Port{f: os.NewFile(uintptr(fd), dev), fd: fd, path: dev}
	// Best effort: pseudo-terminals and some USB CDC devices have no modem lines.
	_ = p.SetDTR(false)
	_ = p.SetRTS(false)
	return p, nil
}

func makeRaw(t *unix.Termios) {
	t.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP | unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON | unix.IXOFF | unix.IXANY
	t.Oflag &^= unix.OPOST
	t.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
}

func (p *Port) modem(bit int, on bool) error {
	req := uint(unix.TIOCMBIC)
	if on {
		req = unix.TIOCMBIS
	}
	return unix.IoctlSetPointerInt(p.fd, req, bit)
}

// SetDTR asserts (true) or releases DTR.
func (p *Port) SetDTR(on bool) error { return p.modem(unix.TIOCM_DTR, on) }

// SetRTS asserts (true) or releases RTS.
func (p *Port) SetRTS(on bool) error { return p.modem(unix.TIOCM_RTS, on) }

// RawTerminal puts the terminal on fd in character mode without echo or signals, keeping output
// post-processing so "\n" still starts a new line. ok is false when fd is not a terminal.
func RawTerminal(fd int) (restore func(), ok bool) {
	old, err := getTermios(fd)
	if err != nil {
		return func() {}, false
	}
	t := *old
	t.Iflag &^= unix.ICRNL | unix.INLCR | unix.IXON
	t.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
	t.Cc[unix.VMIN] = 1
	t.Cc[unix.VTIME] = 0
	if err := setTermios(fd, &t); err != nil {
		return func() {}, false
	}
	return func() { _ = setTermios(fd, old) }, true
}

// read waits up to 100 ms with select(): macOS poll() does not work on character devices, and a
// zero-byte read() cannot tell "no data yet" from "unplugged".
func (p *Port) read(b []byte) (int, error) {
	var set unix.FdSet
	set.Zero()
	set.Set(p.fd)
	tv := unix.Timeval{Usec: 100_000}
	n, err := unix.Select(p.fd+1, &set, nil, nil, &tv)
	if errors.Is(err, unix.EINTR) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, nil
	}
	m, err := unix.Read(p.fd, b)
	if errors.Is(err, unix.EINTR) || errors.Is(err, unix.EAGAIN) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if m == 0 {
		return 0, io.EOF // readable but empty: hangup
	}
	return m, nil
}
