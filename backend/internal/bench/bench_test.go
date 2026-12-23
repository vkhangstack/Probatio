package bench

import "testing"

func feed(p *Parser, s string, chunk int) {
	for i := 0; i < len(s); i += chunk {
		p.Write([]byte(s[i:min(i+chunk, len(s))]))
	}
}

const session = "ets Jun  8 2016 00:22:57\r\n\r\nrst:0x1 (POWERON_RESET)\r\n" +
	"\nProbatio board bring-up\n" +
	"\nBRINGUP step=boot result=PASS code=ok detail=\"clean reset\"\n" +
	"\nBRINGUP step=pins result=FAIL code=input_only detail=\"PWM on GPIO35 cannot drive the motor gate\"\n" +
	"Measure +12V at J1 to GND, in mV (10800-13200): 12010\n" +
	"\nBRINGUP step=rails result=PASS code=ok detail=\"12 V, 5 V and 3.3 V in range\"\n" +
	"\nBRINGUP step=gate result=BLOCKED code=dependency detail=\"needs step pins to pass\"\n" +
	"BRINGUP verdict=FAIL\n" +
	"Motor is off. Press RESET (EN) to run again.\n" +
	"BRINGUP step=boot result=PASS code=ok detail=\"late\"\n"

func TestParserAnyChunking(t *testing.T) {
	for _, chunk := range []int{1, 3, 17, len(session)} {
		var p Parser
		feed(&p, session, chunk)
		if !p.Done() || p.Verdict != "FAIL" {
			t.Fatalf("chunk %d: verdict %q", chunk, p.Verdict)
		}
		if len(p.Steps) != 4 {
			t.Fatalf("chunk %d: %d steps: %+v", chunk, len(p.Steps), p.Steps)
		}
		if s := p.Steps[1]; s.Name != "pins" || s.Result != "FAIL" || s.Code != "input_only" || s.Detail != "PWM on GPIO35 cannot drive the motor gate" {
			t.Fatalf("chunk %d: pins step %+v", chunk, s)
		}
		if p.Log() != session {
			t.Fatalf("chunk %d: log not kept verbatim", chunk)
		}
	}
}

func TestResetStartsOver(t *testing.T) {
	var p Parser
	feed(&p, "\nProbatio board bring-up\nBRINGUP step=boot result=FAIL code=brownout detail=\"x\"\n", 5)
	feed(&p, "\nProbatio board bring-up\nBRINGUP step=boot result=PASS code=ok detail=\"clean reset\"\nBRINGUP verdict=INCOMPLETE\n", 5)
	if p.Verdict != "INCOMPLETE" || len(p.Steps) != 1 || p.Steps[0].Result != "PASS" {
		t.Fatalf("got %q %+v", p.Verdict, p.Steps)
	}
}

func TestIgnoresGarbage(t *testing.T) {
	var p Parser
	feed(&p, "BRINGUP step=boot result=MAYBE code=x detail=\"y\"\nBRINGUP verdict=ABORTED\nBRINGUP verdict=WAT\n\xff\xfe\n", 4)
	if p.Done() || len(p.Steps) != 0 {
		t.Fatalf("got %q %+v", p.Verdict, p.Steps)
	}
}

func TestValidate(t *testing.T) {
	ok := Result{Verdict: "PASS", Steps: []Step{{Name: "boot", Result: "PASS", Code: "ok"}}}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Result{
		{Verdict: "MAYBE"},
		{Verdict: "PASS", Steps: []Step{{Name: "", Result: "PASS"}}},
		{Verdict: "PASS", Steps: []Step{{Name: "boot", Result: "GOOD"}}},
	} {
		if bad.Validate() == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
}
