package stm32sim

import (
	"context"
	"encoding/binary"
	"math/rand"
	"testing"
	"time"
)

// Corrupt or hostile firmware must end in a reported crash: no Go panic, no endless loop and no
// unbounded memory.
func TestGarbageFirmware(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	names := []string{"STM32F103C8T6", "STM32F411CEU6", "STM32G071RBT6", "STM32F767ZIT6", "STM32L476RGT6"}
	n, limit := 400, 200*time.Millisecond
	for i := 0; i < n; i++ {
		d := make([]byte, 4096)
		rng.Read(d)
		for j := 0x100; j+4 <= len(d) && i%2 == 0; j += 4 { // more loads, stores and VFP
			if rng.Intn(3) == 0 {
				binary.LittleEndian.PutUint16(d[j:], uint16([]int{0xEE00, 0xED00, 0xF800, 0xE800, 0xEA00, 0xFA00}[rng.Intn(6)]|rng.Intn(256)))
			}
		}
		binary.LittleEndian.PutUint32(d, 0x20005000)
		binary.LittleEndian.PutUint32(d[4:], flashBase+0x101)
		for v := 8; v < 0x100; v += 4 {
			binary.LittleEndian.PutUint32(d[v:], flashBase|uint32(0x100+rng.Intn(3800))|1)
		}
		img, err := Parse(d)
		if err != nil {
			t.Fatal(err)
		}
		chip, _ := FindChip(names[i%len(names)])
		t0 := time.Now()
		if _, err := Run(context.Background(), chip, img, 0.05, limit); err != nil {
			t.Fatal(err)
		}
		if el := time.Since(t0); el > 10*limit {
			t.Fatalf("image %d took %v", i, el)
		}
	}
}

func BenchmarkBusy(b *testing.B) {
	// a counting loop: adds r0,#1; str r0,[sp]; b .-4
	d := make([]byte, 512)
	binary.LittleEndian.PutUint32(d, 0x20005000-16)
	binary.LittleEndian.PutUint32(d[4:], flashBase+0x101)
	copy(d[0x100:], []byte{0x01, 0x30, 0x00, 0x90, 0xFC, 0xE7})
	img, err := Parse(d)
	if err != nil {
		b.Fatal(err)
	}
	chip, _ := FindChip("STM32F103C8T6")
	for b.Loop() {
		if r, err := Run(context.Background(), chip, img, 1, time.Minute); err != nil || r.Crash != "" {
			b.Fatal(r, err)
		}
	}
	b.ReportMetric(8e6/cyclesPerInstr*float64(b.N)/b.Elapsed().Seconds()/1e6, "MIPS")
}
