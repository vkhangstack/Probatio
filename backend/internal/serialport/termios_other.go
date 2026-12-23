//go:build !darwin && !linux

package serialport

// Open is not implemented on this system.
func Open(dev string, baud int) (*Port, error) { return nil, ErrUnsupported }

func (p *Port) SetDTR(on bool) error { return ErrUnsupported }
func (p *Port) SetRTS(on bool) error { return ErrUnsupported }

// RawTerminal is not implemented on this system.
func RawTerminal(fd int) (restore func(), ok bool) { return func() {}, false }

func (p *Port) read(b []byte) (int, error) { return 0, ErrUnsupported }
