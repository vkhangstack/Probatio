package main

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"boardcheck/internal/serialport"
)

// Events sent to the UI. id is the one the page passed to SerialOpen, so a page never sees data from
// an earlier connection.
const (
	eventSerialData   = "serial:data"
	eventSerialClosed = "serial:closed"
)

type serialData struct {
	ID   string `json:"id"`
	Data []byte `json:"data"` // base64 in JSON
}

type serialClosed struct {
	ID    string `json:"id"`
	Error string `json:"error"`
}

type serialDevice interface {
	Read([]byte) (int, error) // (0, nil) when nothing arrives for ~100 ms
	Write([]byte) (int, error)
	SetDTR(bool) error
	SetRTS(bool) error
	ResetESP32() error
	Close() error
}

// serialBridge gives the UI one serial port at a time: webviews have no Web Serial API.
type serialBridge struct {
	emit       func(name string, data any)
	list       func() []string
	openDevice func(path string, baud int) (serialDevice, error)

	mu  sync.Mutex
	cur *serialSession
}

type serialSession struct {
	id      string
	dev     serialDevice
	closing atomic.Bool
	done    chan struct{} // closed when the read loop has ended
}

func newSerialBridge(emit func(string, any)) *serialBridge {
	return &serialBridge{
		emit: emit,
		list: serialport.List,
		openDevice: func(path string, baud int) (serialDevice, error) {
			return serialport.Open(path, baud)
		},
	}
}

var errPortClosed = errors.New("port closed")

func (b *serialBridge) open(id, path string, baud int) error {
	if !slices.Contains(b.list(), path) {
		return fmt.Errorf("%s is not a connected USB serial port", path)
	}
	b.park()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cur != nil {
		return errors.New("another serial port is already open")
	}
	dev, err := b.openDevice(path, baud)
	if err != nil {
		return err
	}
	s := &serialSession{id: id, dev: dev, done: make(chan struct{})}
	b.cur = s
	go b.readLoop(s)
	return nil
}

func (b *serialBridge) readLoop(s *serialSession) {
	defer close(s.done)
	buf := make([]byte, 4096)
	for !s.closing.Load() {
		n, err := s.dev.Read(buf)
		if n > 0 {
			b.emit(eventSerialData, serialData{ID: s.id, Data: slices.Clone(buf[:n])})
		}
		if err == nil {
			continue
		}
		if s.closing.Load() {
			return
		}
		// Unplugged. If a close got here first, it owns the device.
		b.mu.Lock()
		owned := b.cur == s
		if owned {
			b.cur = nil
		}
		b.mu.Unlock()
		if owned {
			_ = s.dev.Close()
			b.emit(eventSerialClosed, serialClosed{ID: s.id, Error: err.Error()})
		}
		return
	}
}

// session returns the open session with that id.
func (b *serialBridge) session(id string) (*serialSession, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cur == nil || b.cur.id != id {
		return nil, errPortClosed
	}
	return b.cur, nil
}

func (b *serialBridge) write(id string, data []byte) error {
	s, err := b.session(id)
	if err != nil {
		return err
	}
	_, err = s.dev.Write(data)
	return err
}

func (b *serialBridge) signals(id string, dtr, rts bool) error {
	s, err := b.session(id)
	if err != nil {
		return err
	}
	if err := s.dev.SetDTR(dtr); err != nil {
		return err
	}
	return s.dev.SetRTS(rts)
}

// take removes the current session, if it matches, so only one caller closes the device.
func (b *serialBridge) take(match func(*serialSession) bool) *serialSession {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.cur
	if s == nil || !match(s) {
		return nil
	}
	b.cur = nil
	return s
}

// finish waits for the read loop before closing: it may be in select() on the descriptor.
func (s *serialSession) finish() {
	s.closing.Store(true)
	<-s.done
	_ = s.dev.Close()
}

func (b *serialBridge) close(id string) {
	if s := b.take(func(s *serialSession) bool { return s.id == id }); s != nil {
		s.finish()
	}
}

// park closes a port whose page is gone, leaving the motor off as BoardLink.stop does: Enter ends a
// bring-up prompt, OFF stops command mode, and the reset releases the gate.
func (b *serialBridge) park() {
	s := b.take(func(*serialSession) bool { return true })
	if s == nil {
		return
	}
	_, _ = s.dev.Write([]byte("\rOFF\r"))
	time.Sleep(50 * time.Millisecond)
	_ = s.dev.ResetESP32()
	s.finish()
}
