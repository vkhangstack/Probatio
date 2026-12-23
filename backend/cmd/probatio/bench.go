package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"boardcheck/internal/bench"
	"boardcheck/internal/serialport"
)

const benchUsage = `probatio bench: run firmware/bringup on a real board over USB serial.

  probatio bench -list
  probatio bench [-port auto|/dev/cu.usbserial-XXXX] [-flash firmware/bringup/build/rework]
                 [-out result.json] [-server http://localhost:8080 -revision N]

Answer the firmware's prompts (multimeter and ammeter readings) in this terminal.
Ctrl-C or Ctrl-] stops: Probatio sends Enter, which stops the motor ramp, then resets the ESP32.
Exit code: 0 PASS · 1 INCOMPLETE · 2 FAIL · 3 aborted or error.

`

// runBench is the "bench" subcommand. It returns the process exit code.
func runBench(args []string) int {
	fs := flag.NewFlagSet("bench", flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(os.Stderr, benchUsage); fs.PrintDefaults() }
	list := fs.Bool("list", false, "list USB serial ports and exit")
	port := fs.String("port", "auto", "serial device, or auto when exactly one USB serial port is plugged in")
	baud := fs.Int("baud", 115200, "console baud rate")
	flash := fs.String("flash", "", "ESP-IDF build directory to flash first (needs esptool and its flash_args)")
	noReset := fs.Bool("no-reset", false, "do not reset the ESP32 after opening the port")
	out := fs.String("out", "", "write the result as JSON to this file")
	server := fs.String("server", "", "Probatio URL to upload the result to, e.g. http://localhost:8080")
	revision := fs.Int64("revision", 0, "revision ID the result belongs to (with -server)")
	timeout := fs.Duration("timeout", 30*time.Minute, "give up when the firmware has not printed a verdict by then")
	if err := fs.Parse(args); err != nil {
		return 3
	}
	if *list {
		ports := serialport.List()
		if len(ports) == 0 {
			fmt.Fprintln(os.Stderr, "no USB serial port found: check the cable carries data and the CP210x/CH340 driver is installed")
			return 3
		}
		for _, p := range ports {
			fmt.Println(p)
		}
		return 0
	}
	if (*server == "") != (*revision == 0) {
		fmt.Fprintln(os.Stderr, "probatio bench: -server and -revision go together")
		return 3
	}

	dev, err := pickPort(*port)
	if err != nil {
		fmt.Fprintln(os.Stderr, "probatio bench:", err)
		return 3
	}
	if *flash != "" {
		if err := flashESP32(dev, *flash); err != nil {
			fmt.Fprintln(os.Stderr, "probatio bench:", err)
			return 3
		}
	}

	res, err := session(dev, *baud, !*noReset, *timeout, os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, "\nprobatio bench:", err)
		if res == nil {
			return 3
		}
	}
	if *flash != "" {
		res.Firmware, _ = filepath.Abs(*flash)
	}
	printBench(res)

	if *out != "" {
		b, _ := json.MarshalIndent(res, "", "  ")
		if err := os.WriteFile(*out, append(b, '\n'), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "probatio bench:", err)
			return 3
		}
		fmt.Println("Saved", *out)
	}
	if *server != "" {
		id, err := uploadBench(*server, *revision, res)
		if err != nil {
			fmt.Fprintln(os.Stderr, "probatio bench: upload:", err)
			return 3
		}
		fmt.Printf("Uploaded as bench run #%d of revision %d\n", id, *revision)
	}
	switch res.Verdict {
	case "PASS":
		return 0
	case "INCOMPLETE":
		return 1
	case "FAIL":
		return 2
	}
	return 3
}

func pickPort(spec string) (string, error) {
	if spec != "auto" {
		return spec, nil
	}
	ports := serialport.List()
	switch len(ports) {
	case 0:
		return "", errors.New("no USB serial port found: plug in the DevKit with a data cable, or pass -port")
	case 1:
		return ports[0], nil
	}
	return "", fmt.Errorf("several USB serial ports, pick one with -port: %s", strings.Join(ports, ", "))
}

func flashESP32(dev, dir string) error {
	if _, err := os.Stat(filepath.Join(dir, "flash_args")); err != nil {
		return fmt.Errorf("%s has no flash_args: build the firmware first (make fw-build)", dir)
	}
	tool := ""
	for _, t := range []string{"esptool", "esptool.py"} {
		if p, err := exec.LookPath(t); err == nil {
			tool = p
			break
		}
	}
	if tool == "" {
		return errors.New("esptool not found: pip install esptool (or brew install esptool)")
	}
	fmt.Printf("Flashing %s to %s\n", dir, dev)
	cmd := exec.Command(tool, "--chip", "esp32", "-p", dev, "-b", "460800", "write-flash", "@flash_args")
	cmd.Dir, cmd.Stdout, cmd.Stderr = dir, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("esptool: %w", err)
	}
	return nil
}

// session opens the port, mirrors the board's console to this terminal, forwards what the operator types,
// and returns when the firmware prints its verdict. On abort the result has verdict ABORTED.
func session(dev string, baud int, reset bool, timeout time.Duration, stdin *os.File) (*bench.Result, error) {
	p, err := serialport.Open(dev, baud)
	if err != nil {
		return nil, err
	}
	defer p.Close()

	res := &bench.Result{Port: dev, StartedAt: time.Now().UTC(), Verdict: "ABORTED", Steps: []bench.Step{}}
	var parser bench.Parser
	finish := func(err error) (*bench.Result, error) {
		res.FinishedAt = time.Now().UTC()
		if parser.Done() {
			res.Verdict = parser.Verdict
		}
		if parser.Steps != nil {
			res.Steps = parser.Steps
		}
		res.Log = parser.Log()
		return res, err
	}

	restore, raw := serialport.RawTerminal(int(stdin.Fd()))
	defer restore()
	nl := "\n"
	if raw {
		nl = "\r\n" // output post-processing is on, but be explicit for our own messages
	}
	fmt.Printf("Connected to %s at %d baud. Ctrl-C or Ctrl-] stops the session.%s", dev, baud, nl)
	if reset {
		if err := p.ResetESP32(); err != nil {
			return finish(fmt.Errorf("reset: %w", err))
		}
	}

	serial := make(chan []byte, 64)
	serialErr := make(chan error, 1)
	go func() {
		buf := make([]byte, 512)
		for {
			n, err := p.Read(buf)
			if n > 0 {
				serial <- append([]byte(nil), buf[:n]...)
			}
			if err != nil {
				serialErr <- err
				return
			}
		}
	}()

	keys := make(chan []byte, 16)
	go func() {
		if raw {
			buf := make([]byte, 64)
			for {
				n, err := stdin.Read(buf)
				if n > 0 {
					keys <- append([]byte(nil), buf[:n]...)
				}
				if err != nil {
					return
				}
			}
		}
		// Piped answers, one per line, for scripted runs.
		sc := bufio.NewScanner(stdin)
		for sc.Scan() {
			keys <- append([]byte(strings.TrimRight(sc.Text(), "\r")), '\r')
		}
	}()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sig)

	// stop leaves the motor off: Enter ends the ramp prompt, and the reset releases the gate so R2 turns Q1 off.
	stop := func(why string) {
		_, _ = p.Write([]byte("\r"))
		time.Sleep(50 * time.Millisecond)
		_ = p.ResetESP32()
		fmt.Printf("%s%s: motor stopped and ESP32 reset.%s", nl, why, nl)
	}

	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	var settle <-chan time.Time
	// Piped answers wait for a prompt: the firmware flushes its input when it asks, so an early answer is lost.
	var queued [][]byte
	var tail []byte // the current unfinished console line
	var answerAt <-chan time.Time
	promptOpen := false
	armAnswer := func() {
		if !raw && promptOpen && len(queued) > 0 && answerAt == nil {
			answerAt = time.After(150 * time.Millisecond)
		}
	}
	for {
		select {
		case b := <-serial:
			os.Stdout.Write(b)
			parser.Write(b)
			for _, c := range b {
				if c == '\n' || c == '\r' {
					tail = tail[:0]
				} else if len(tail) < 256 {
					tail = append(tail, c)
				}
			}
			promptOpen = bytes.HasSuffix(tail, []byte(": "))
			armAnswer()
			if parser.Done() && settle == nil {
				settle = time.After(300 * time.Millisecond) // let "Motor is off…" through
			}
		case err := <-serialErr:
			if errors.Is(err, io.EOF) || errors.Is(err, syscall.ENXIO) || errors.Is(err, syscall.EIO) {
				err = errors.New("the board disconnected (USB unplugged or brownout)")
			}
			return finish(err)
		case k := <-keys:
			if !raw {
				queued = append(queued, k)
				armAnswer()
				continue
			}
			if bytes.ContainsAny(k, "\x03\x1d") {
				stop("Stopped")
				return finish(nil)
			}
			if _, err := p.Write(k); err != nil {
				return finish(err)
			}
		case <-answerAt:
			answerAt = nil
			if promptOpen && len(queued) > 0 {
				if _, err := p.Write(queued[0]); err != nil {
					return finish(err)
				}
				queued, promptOpen, tail = queued[1:], false, tail[:0]
			}
		case <-sig:
			stop("Stopped")
			return finish(nil)
		case <-deadline.C:
			stop("Timed out")
			return finish(nil)
		case <-settle:
			return finish(nil)
		}
	}
}

func printBench(r *bench.Result) {
	fmt.Printf("\nBench %s on %s, %s\n", r.Verdict, r.Port, r.FinishedAt.Sub(r.StartedAt).Round(time.Second))
	for _, s := range r.Steps {
		fmt.Printf("  %-6s %-8s %-14s %s\n", s.Name, s.Result, s.Code, s.Detail)
	}
	if len(r.Steps) == 0 {
		fmt.Println("  no BRINGUP lines received: is firmware/bringup flashed? Try -flash firmware/bringup/build/rework")
	}
}

func uploadBench(server string, revision int64, r *bench.Result) (int64, error) {
	b, err := json.Marshal(r)
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	url := fmt.Sprintf("%s/api/revisions/%d/bench", strings.TrimRight(server, "/"), revision)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	var body struct {
		ID    int64  `json:"id"`
		Error string `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&body)
	if resp.StatusCode != http.StatusCreated {
		if body.Error == "" {
			body.Error = resp.Status
		}
		return 0, errors.New(body.Error)
	}
	return body.ID, nil
}
