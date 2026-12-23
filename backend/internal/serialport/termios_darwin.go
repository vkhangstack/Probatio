package serialport

import "golang.org/x/sys/unix"

func getTermios(fd int) (*unix.Termios, error) { return unix.IoctlGetTermios(fd, unix.TIOCGETA) }

func setTermios(fd int, t *unix.Termios) error { return unix.IoctlSetTermios(fd, unix.TIOCSETA, t) }

// setSpeed: on macOS the speed fields hold the rate itself, so any rate the driver accepts works.
func setSpeed(t *unix.Termios, baud int) error {
	t.Ispeed = uint64(baud)
	t.Ospeed = uint64(baud)
	return nil
}
