// Package fwsim runs uploaded firmware and reports what it does with its pins: ESP32 images in
// Espressif's QEMU, STM32 images in the built-in simulator (stm32sim).
package fwsim

import (
	"bytes"
	"crypto/md5"
	"crypto/sha256"
	_ "embed"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"

	"boardcheck/internal/stm32sim"
)

// Image describes a validated firmware file.
type Image struct {
	MCU     string `json:"mcu"`  // esp32 | stm32
	Kind    string `json:"kind"` // ESP32: app (application only) or flash (merged image); STM32: bin, hex or elf
	Project string `json:"project,omitempty"`
	Version string `json:"version,omitempty"`
	IDF     string `json:"idf,omitempty"`
	Built   string `json:"built,omitempty"`
	FlashMB int    `json:"flashMb"`
	SizeKB  int    `json:"sizeKb,omitempty"` // STM32
	Base    string `json:"base,omitempty"`   // STM32: address of the vector table

	stm32 *stm32sim.Image
}

// Image.MCU values.
const (
	ESP32 = "esp32"
	STM32 = "stm32"
)

const (
	bootloaderAt = 0x1000
	tableAt      = 0x8000
	appAt        = 0x10000
	maxFlashMB   = 16
	imageMagic   = 0xE9
	headerLen    = 24
)

var chips = map[uint16]string{0: "ESP32", 2: "ESP32-S2", 5: "ESP32-C3", 9: "ESP32-S3", 12: "ESP32-C2", 13: "ESP32-C6", 16: "ESP32-H2", 18: "ESP32-P4"}

// ParseImage validates an ESP32 .bin: either the application image that idf.py, PlatformIO
// and Arduino build, or a full flash image from `esptool merge_bin`. It also accepts STM32
// firmware as .bin, .hex or .elf.
func ParseImage(data []byte) (*Image, error) {
	st, err := stm32sim.Parse(data)
	if err == nil {
		return &Image{MCU: STM32, Kind: st.Format, SizeKB: (len(st.Data) + 1023) / 1024, Base: fmt.Sprintf("0x%08x", st.Base), stm32: st}, nil
	}
	if bytes.HasPrefix(data, []byte("\x7fELF")) || len(data) > 0 && data[0] == ':' {
		return nil, fmt.Errorf("%w (for an ESP32, upload the .bin from the build)", err)
	}
	if len(data) > maxFlashMB<<20 {
		return nil, fmt.Errorf("firmware is larger than %d MB of flash", maxFlashMB)
	}
	if len(data) > tableAt+32 && data[0] != imageMagic && data[bootloaderAt] == imageMagic {
		off, err := findApp(data[tableAt:])
		if err != nil {
			return nil, err
		}
		if off >= len(data) {
			return nil, errors.New("the merged image does not contain the application partition")
		}
		img, err := parseApp(data[off:])
		if err != nil {
			return nil, fmt.Errorf("application at 0x%x: %w", off, err)
		}
		img.Kind = "flash"
		if mb := flashMB(data[bootloaderAt+3]); mb > 0 {
			img.FlashMB = mb
		}
		return img, nil
	}
	return parseApp(data)
}

func flashMB(b byte) int { // header byte 3: flash size in the high nibble
	if n := b >> 4; n <= 4 {
		return 1 << n
	}
	return 0
}

// findApp returns the flash offset of the factory app, or of the first OTA app.
func findApp(table []byte) (int, error) {
	app := -1
	for i := 0; i+32 <= len(table) && i < 0xC00; i += 32 {
		e := table[i : i+32]
		if e[0] != 0xAA || e[1] != 0x50 {
			break
		}
		if e[2] != 0 { // not an app partition
			continue
		}
		off := int(binary.LittleEndian.Uint32(e[4:]))
		if e[3] == 0 {
			return off, nil
		}
		if app < 0 {
			app = off
		}
	}
	if app < 0 {
		return 0, errors.New("no application in the partition table at 0x8000")
	}
	return app, nil
}

func parseApp(d []byte) (*Image, error) {
	if len(d) < headerLen+8 || d[0] != imageMagic {
		return nil, errors.New("not an ESP32 or STM32 firmware image (ESP32: the .bin from the build; STM32: .bin, .hex or .elf)")
	}
	if id := binary.LittleEndian.Uint16(d[12:]); id != 0 {
		name := chips[id]
		if name == "" {
			name = fmt.Sprintf("unknown chip id %d", id)
		}
		return nil, fmt.Errorf("image is built for %s; only ESP32 can be simulated", name)
	}
	n := int(d[1])
	if n == 0 || n > 16 {
		return nil, fmt.Errorf("corrupt image: %d segments", n)
	}
	sum, off := byte(0xEF), headerLen
	for i := 0; i < n; i++ {
		if off+8 > len(d) {
			return nil, errors.New("image is truncated")
		}
		size := int(binary.LittleEndian.Uint32(d[off+4:]))
		off += 8
		if size > len(d)-off {
			return nil, errors.New("image is truncated")
		}
		for _, b := range d[off : off+size] {
			sum ^= b
		}
		off += size
	}
	off |= 15 // the checksum is the last byte of a 16-byte block
	if off >= len(d) {
		return nil, errors.New("image is truncated")
	}
	if d[off] != sum {
		return nil, errors.New("image checksum is wrong: the file is corrupt")
	}
	off++
	if d[23] == 1 {
		if off+32 > len(d) {
			return nil, errors.New("image is truncated")
		}
		if h := sha256.Sum256(d[:off]); !bytes.Equal(h[:], d[off:off+32]) {
			return nil, errors.New("image SHA-256 is wrong: the file is corrupt")
		}
	}
	desc := d[headerLen+8:]
	if len(desc) < 256 || binary.LittleEndian.Uint32(desc) != 0xABCD5432 {
		return nil, errors.New("no application descriptor: upload the application .bin or a merged image, not bootloader.bin")
	}
	str := func(at, n int) string {
		s, _, _ := bytes.Cut(desc[at:at+n], []byte{0})
		return strings.ToValidUTF8(string(s), "")
	}
	return &Image{MCU: ESP32, Kind: "app", FlashMB: flashMB(d[3]), Version: str(16, 32), Project: str(48, 32),
		Built: strings.TrimSpace(str(96, 16) + " " + str(80, 16)), IDF: str(112, 32)}, nil
}

// bootloader is the stock second-stage bootloader of ESP-IDF v5.5.1 (Apache-2.0), used when
// only the application was uploaded.
//
//go:embed bootloader_esp32.bin
var bootloader []byte

// flashImage lays the firmware out as the flash chip QEMU boots from.
func flashImage(data []byte, img *Image) ([]byte, error) {
	mb := max(4, img.FlashMB)
	for mb < maxFlashMB && len(data)+appAt > mb<<20 {
		mb *= 2
	}
	flash := bytes.Repeat([]byte{0xFF}, mb<<20)
	if img.Kind == "flash" {
		copy(flash, data)
		return flash, nil
	}
	if len(data) > len(flash)-appAt {
		return nil, errors.New("application does not fit in flash")
	}
	copy(flash[bootloaderAt:], bootloader)
	copy(flash[tableAt:], partitionTable(len(flash)))
	copy(flash[appAt:], data)
	return flash, nil
}

func partitionTable(flashSize int) []byte {
	var t []byte
	add := func(typ, sub byte, off, size int, name string) {
		e := make([]byte, 32)
		e[0], e[1], e[2], e[3] = 0xAA, 0x50, typ, sub
		binary.LittleEndian.PutUint32(e[4:], uint32(off))
		binary.LittleEndian.PutUint32(e[8:], uint32(size))
		copy(e[12:28], name)
		t = append(t, e...)
	}
	add(1, 2, 0x9000, 0x6000, "nvs")
	add(1, 1, 0xF000, 0x1000, "phy_init")
	add(0, 0, appAt, flashSize-appAt, "factory")
	// ESP-IDF rejects a table without this checksum entry (esp_partition, NVS, OTA...).
	sum := md5.Sum(t)
	t = append(t, 0xEB, 0xEB)
	t = append(t, bytes.Repeat([]byte{0xFF}, 14)...)
	return append(t, sum[:]...)
}
