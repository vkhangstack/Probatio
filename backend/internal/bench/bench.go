// Package bench reads the result lines that firmware/bringup prints over USB serial from a real board:
//
//	BRINGUP step=pins result=FAIL code=input_only detail="PWM on GPIO35 cannot drive the motor gate"
//	BRINGUP verdict=FAIL
package bench

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Step is one bring-up step as the firmware reported it.
type Step struct {
	Name   string `json:"name"`
	Result string `json:"result"` // PASS, FAIL, SKIP, BLOCKED, NOT_RUN
	Code   string `json:"code"`
	Detail string `json:"detail"`
}

// Result is one bring-up session on a real board.
type Result struct {
	Port       string    `json:"port"`
	Firmware   string    `json:"firmware,omitempty"` // build directory that was flashed, if any
	StartedAt  time.Time `json:"startedAt"`
	FinishedAt time.Time `json:"finishedAt"`
	Verdict    string    `json:"verdict"` // PASS, FAIL, INCOMPLETE, or ABORTED when no verdict line arrived
	Steps      []Step    `json:"steps"`
	Log        string    `json:"log"`
}

// Verdicts the firmware prints, plus ABORTED for a session that ended without one.
var Verdicts = map[string]bool{"PASS": true, "FAIL": true, "INCOMPLETE": true, "ABORTED": true}

var results = map[string]bool{"PASS": true, "FAIL": true, "SKIP": true, "BLOCKED": true, "NOT_RUN": true}

var (
	stepRe    = regexp.MustCompile(`^BRINGUP step=(\S+) result=(\S+) code=(\S+) detail="(.*)"$`)
	verdictRe = regexp.MustCompile(`^BRINGUP verdict=(\S+)$`)
)

// MaxLog bounds the serial log kept with a result.
const MaxLog = 256 << 10

// Parser collects steps and the verdict from serial output fed to it in any chunk size.
// A "Probatio board bring-up" banner (the board was reset) starts a new run.
type Parser struct {
	partial []byte
	Steps   []Step
	Verdict string
	log     strings.Builder
}

// Write accepts raw serial bytes.
func (p *Parser) Write(b []byte) (int, error) {
	if room := MaxLog - p.log.Len(); room > 0 {
		p.log.Write(b[:min(len(b), room)])
	}
	for _, c := range b {
		if c == '\n' || c == '\r' {
			p.line(string(p.partial))
			p.partial = p.partial[:0]
			continue
		}
		if len(p.partial) < 1024 {
			p.partial = append(p.partial, c)
		}
	}
	return len(b), nil
}

func (p *Parser) line(s string) {
	s = strings.TrimSpace(s)
	switch {
	case s == "Probatio board bring-up":
		p.Steps, p.Verdict = nil, ""
	case p.Verdict != "":
		// lines after the verdict ("Motor is off…") do not change the result
	case stepRe.MatchString(s):
		m := stepRe.FindStringSubmatch(s)
		if results[m[2]] {
			p.Steps = append(p.Steps, Step{Name: m[1], Result: m[2], Code: m[3], Detail: m[4]})
		}
	case verdictRe.MatchString(s):
		if v := verdictRe.FindStringSubmatch(s)[1]; Verdicts[v] && v != "ABORTED" {
			p.Verdict = v
		}
	}
}

// Done reports whether the firmware printed its verdict.
func (p *Parser) Done() bool { return p.Verdict != "" }

// Log is the raw serial output so far, up to MaxLog bytes.
func (p *Parser) Log() string { return p.log.String() }

// Validate checks a result received from a client.
func (r *Result) Validate() error {
	if !Verdicts[r.Verdict] {
		return fmt.Errorf("verdict must be PASS, FAIL, INCOMPLETE or ABORTED")
	}
	if len(r.Steps) > 32 {
		return fmt.Errorf("too many steps")
	}
	for _, s := range r.Steps {
		if s.Name == "" || len(s.Name) > 32 || !results[s.Result] || len(s.Code) > 64 || len(s.Detail) > 256 {
			return fmt.Errorf("bad step %q", s.Name)
		}
	}
	if len(r.Port) > 256 || len(r.Firmware) > 512 || len(r.Log) > MaxLog {
		return fmt.Errorf("port, firmware or log too long")
	}
	return nil
}
