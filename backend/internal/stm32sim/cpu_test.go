package stm32sim

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"io"
	"os"
	"strings"
	"testing"
)

func testdata(t testing.TB, name string) []byte {
	t.Helper()
	f, err := os.Open("testdata/" + name + ".gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	d, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

type noBus struct{}

func (noBus) read(a, _ uint32) (uint32, bool) { return 0, a >= 0x40000000 }
func (noBus) write(a, _, _ uint32) bool       { return a >= 0x40000000 }
func (noBus) event()                          {}

// The registers after each of 1,800 random instructions must equal what QEMU computed.
func TestCPUMatchesQEMU(t *testing.T) {
	for _, name := range []string{"cm4", "cm7"} {
		t.Run(name, func(t *testing.T) {
			img, want := testdata(t, name+".bin"), testdata(t, name+".ram")
			c := &cpu{flash: make([]byte, flashSize), sram: make([]byte, sramSize), ccm: make([]byte, ccmSize), bus: noBus{}, nextEvent: noEvent}
			copy(c.flash, img)
			c.r[13], c.r[15] = binary.LittleEndian.Uint32(img), binary.LittleEndian.Uint32(img[4:])&^1
			func() {
				defer func() {
					if s, ok := recover().(stop); !ok || !strings.Contains(s.reason, "interrupts off") || c.ipsr != 0 {
						t.Errorf("did not reach the end: %v", s)
					}
				}()
				c.run(1 << 24)
			}()
			got, tests := c.sram[0x1000:], strings.Split(strings.TrimSpace(string(testdata(t, name+".idx"))), "\n")
			if int(c.r[14]-sramBase-0x1000) != len(want) {
				t.Fatalf("results end at 0x%x", c.r[14])
			}
			for _, line := range tests {
				kind, text, _ := strings.Cut(line, " ")
				n := 13 * 4 // r0-r11, flags
				if kind == "f" {
					n += 33 * 4 // FPSCR, s0-s31
				}
				if !bytes.Equal(got[:n], want[:n]) {
					t.Errorf("%s:\n got %x\nwant %x", text, got[:n], want[:n])
				}
				got, want = got[n:], want[n:]
			}
			if len(want) != 0 || len(tests) < 1500 {
				t.Errorf("%d tests, %d bytes left over", len(tests), len(want))
			}
		})
	}
}
