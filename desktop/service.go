package main

import (
	"context"
	"fmt"
	"net/url"
	"path/filepath"
	"runtime"

	"boardcheck/internal/serialport"
)

// Desktop is what the UI can call; web/src/desktop.ts is the other side.
type Desktop struct {
	backend      *backend
	serial       *serialBridge
	pickSavePath func(name string) (string, error)
}

// Info describes the app to the UI.
type Info struct {
	Version string `json:"version"`
	Serial  bool   `json:"serial"` // USB serial ports work on this system
}

// ServerStatus is the configured server and whether it answers.
type ServerStatus struct {
	URL            string `json:"url"`
	Local          bool   `json:"local"`          // the app's own server is in use
	LocalAvailable bool   `json:"localAvailable"` // this build ships one
	OK             bool   `json:"ok"`
	Error          string `json:"error,omitempty"`
}

// Init is called once by every page load. A port still open then belongs to a page that was reloaded
// away, so its board is parked with the motor off.
func (d *Desktop) Init() Info {
	d.serial.park()
	return Info{Version: version, Serial: runtime.GOOS == "darwin" || runtime.GOOS == "linux"}
}

// ServiceShutdown leaves the board safe and stops the app's own server when the app quits.
func (d *Desktop) ServiceShutdown() error {
	d.serial.park()
	d.backend.local.stop()
	return nil
}

func (d *Desktop) Server(ctx context.Context) ServerStatus {
	st := ServerStatus{Local: d.backend.isLocal(), LocalAvailable: d.backend.local != nil}
	u, err := d.backend.server(ctx)
	if err == nil {
		st.URL = u.String()
		err = d.backend.check(ctx, u)
	}
	if err != nil {
		st.Error = err.Error()
	}
	st.OK = err == nil
	return st
}

// SetServer switches to another server if it answers, and remembers it. An empty address means the app's
// own server.
func (d *Desktop) SetServer(ctx context.Context, address string) (ServerStatus, error) {
	var u, saved *url.URL
	var err error
	if address == "" && d.backend.local != nil {
		u, err = d.backend.local.ensure(ctx)
	} else {
		u, err = parseServer(address)
		saved = u
	}
	if err != nil {
		return ServerStatus{}, err
	}
	if err := d.backend.check(ctx, u); err != nil {
		return ServerStatus{}, err
	}
	if err := d.backend.use(saved); err != nil {
		return ServerStatus{}, fmt.Errorf("connected, but the setting was not saved: %w", err)
	}
	return d.Server(ctx), nil
}

// SaveRevisionFile asks where to save an uploaded file and downloads it there. It returns "" when the
// user cancels.
func (d *Desktop) SaveRevisionFile(ctx context.Context, revisionID, fileID int64, name string) (string, error) {
	dst, err := d.pickSavePath(filepath.Base(name))
	if err != nil || dst == "" {
		return "", err
	}
	return dst, d.backend.download(ctx, fmt.Sprintf("/api/revisions/%d/files/%d", revisionID, fileID), dst)
}

func (d *Desktop) SerialPorts() []string {
	return append([]string{}, serialport.List()...)
}

func (d *Desktop) SerialOpen(id, path string, baud int) error { return d.serial.open(id, path, baud) }

// SerialWrite takes base64 from the UI (Go's JSON form of []byte).
func (d *Desktop) SerialWrite(id string, data []byte) error { return d.serial.write(id, data) }

func (d *Desktop) SerialSignals(id string, dtr, rts bool) error {
	return d.serial.signals(id, dtr, rts)
}

func (d *Desktop) SerialClose(id string) { d.serial.close(id) }
