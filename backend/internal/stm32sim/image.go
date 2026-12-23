package stm32sim

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// Image is firmware laid out as it sits in flash.
type Image struct {
	Base   uint32 // address of the vector table
	Data   []byte
	Format string // bin | hex | elf
}

var errNot = errors.New("not an STM32 firmware image")

// Parse reads a .bin, Intel .hex or .elf file. It returns an error for anything without a
// plausible Cortex-M vector table.
func Parse(data []byte) (*Image, error) {
	switch {
	case bytes.HasPrefix(data, []byte(elf.ELFMAG)):
		return parseELF(data)
	case len(data) > 11 && data[0] == ':':
		return parseHex(data)
	}
	if len(data) > flashSize {
		return nil, errNot
	}
	if err := vectors(data); err != nil {
		return nil, err
	}
	return &Image{Base: binBase(data), Data: data, Format: "bin"}, nil
}

func vectors(d []byte) error {
	if len(d) < 0x100 {
		return errNot
	}
	sp, pc := binary.LittleEndian.Uint32(d), binary.LittleEndian.Uint32(d[4:])
	okSP := sp-sramBase-1 < sramSize || sp-ccmBase-1 < ccmSize
	if !okSP || sp&3 != 0 || pc&1 == 0 || pc-flashBase >= flashSize {
		return errNot
	}
	return nil
}

// binBase finds where a .bin was linked. Most start at 0x08000000; with a bootloader the
// application sits higher. The unused vectors all point at one "b ." loop, which only lines up
// at the right address.
func binBase(d []byte) uint32 {
	count := map[uint32]int{}
	for i := 8; i < 0xC0; i += 4 {
		if v := binary.LittleEndian.Uint32(d[i:]); v&1 == 1 {
			count[v&^1]++
		}
	}
	var def uint32
	for v, n := range count {
		if n > count[def] {
			def = v
		}
	}
	reset := binary.LittleEndian.Uint32(d[4:]) &^ 1
	loopAt := func(base uint32) bool {
		o := def - base
		return o+2 <= uint32(len(d)) && binary.LittleEndian.Uint16(d[o:]) == 0xE7FE
	}
	if count[def] < 4 || loopAt(flashBase) {
		return flashBase
	}
	for base := uint32(flashBase + 0x400); base <= reset && base < flashBase+flashSize/2; base += 0x400 {
		if loopAt(base) {
			return base
		}
	}
	return flashBase
}

func fromFlash(flash []byte, used [2]uint32, format string) (*Image, error) {
	if used[1] == 0 {
		return nil, fmt.Errorf("the %s file has nothing at 0x08000000: %w", format, errNot)
	}
	d := flash[used[0]:used[1]]
	if err := vectors(d); err != nil {
		return nil, fmt.Errorf("no vector table at 0x%08x: %w", flashBase+used[0], err)
	}
	return &Image{Base: flashBase + used[0], Data: d, Format: format}, nil
}

// place copies a chunk into flash and tracks the range in use; RAM and option bytes are skipped.
func place(flash []byte, used *[2]uint32, addr uint32, b []byte) {
	o := addr - flashBase
	if len(b) == 0 || o >= flashSize || uint32(len(b)) > flashSize-o {
		return
	}
	copy(flash[o:], b)
	if used[1] == 0 || o < used[0] {
		used[0] = o
	}
	used[1] = max(used[1], o+uint32(len(b)))
}

func parseELF(data []byte) (*Image, error) {
	f, err := elf.NewFile(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("corrupt ELF file: %w", err)
	}
	if f.Machine != elf.EM_ARM {
		return nil, fmt.Errorf("the ELF file is for %s, not ARM: %w", f.Machine, errNot)
	}
	flash, used := bytes.Repeat([]byte{0xFF}, flashSize), [2]uint32{}
	for _, p := range f.Progs {
		if p.Type != elf.PT_LOAD || p.Filesz == 0 || p.Filesz > flashSize || p.Paddr > 0xFFFFFFFF {
			continue
		}
		b := make([]byte, p.Filesz)
		if _, err := p.ReadAt(b, 0); err != nil {
			return nil, fmt.Errorf("corrupt ELF file: %w", err)
		}
		place(flash, &used, uint32(p.Paddr), b)
	}
	return fromFlash(flash, used, "elf")
}

func parseHex(data []byte) (*Image, error) {
	flash, used := bytes.Repeat([]byte{0xFF}, flashSize), [2]uint32{}
	upper := uint32(0)
	for n, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		b, err := hex.DecodeString(strings.TrimPrefix(line, ":"))
		if err != nil || len(b) < 5 || len(b) != int(b[0])+5 {
			return nil, fmt.Errorf("line %d of the .hex file is corrupt", n+1)
		}
		sum := byte(0)
		for _, x := range b {
			sum += x
		}
		if sum != 0 {
			return nil, fmt.Errorf("line %d of the .hex file has a wrong checksum", n+1)
		}
		body := b[4 : len(b)-1]
		switch b[3] {
		case 0:
			place(flash, &used, upper+uint32(b[1])<<8+uint32(b[2]), body)
		case 1:
			return fromFlash(flash, used, "hex")
		case 2, 4:
			if len(body) != 2 {
				return nil, fmt.Errorf("line %d of the .hex file is corrupt", n+1)
			}
			upper = uint32(body[0])<<8 | uint32(body[1])
			if upper <<= 4; b[3] == 4 {
				upper <<= 12
			}
		}
	}
	return nil, errors.New("the .hex file is truncated")
}
