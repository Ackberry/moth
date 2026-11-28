package exif

import (
	"encoding/binary"
	"math"
	"testing"
)

func TestGPSLittleEndian(t *testing.T) {
	jpg := jpegWithGPS(t, binary.LittleEndian, 28, 3, 0, "N", 82, 23, 0, "W")
	lat, lon, ok := GPS(jpg)
	if !ok {
		t.Fatal("no gps")
	}
	if math.Abs(lat-28.05) > 1e-6 {
		t.Fatalf("lat = %v", lat)
	}
	wantLon := -(82 + 23.0/60)
	if math.Abs(lon-wantLon) > 1e-6 {
		t.Fatalf("lon = %v", lon)
	}
}

func TestGPSMissing(t *testing.T) {
	if _, _, ok := GPS([]byte{0xFF, 0xD8, 0xFF, 0xD9}); ok {
		t.Fatal("empty jpeg reported gps")
	}
}

func jpegWithGPS(t *testing.T, order binary.ByteOrder, d, m, s uint32, latRef string, dd, mm, ss uint32, lonRef string) []byte {
	t.Helper()
	// TIFF: header, IFD0 with one GPS pointer, GPS IFD, then six rationals.
	var buf []byte
	put16 := func(v uint16) {
		var b [2]byte
		order.PutUint16(b[:], v)
		buf = append(buf, b[:]...)
	}
	put32 := func(v uint32) {
		var b [4]byte
		order.PutUint32(b[:], v)
		buf = append(buf, b[:]...)
	}
	if order == binary.LittleEndian {
		buf = append(buf, 'I', 'I')
	} else {
		buf = append(buf, 'M', 'M')
	}
	put16(42)
	put32(8) // IFD0
	// IFD0: 1 entry, GPS IFD pointer. GPS IFD sits right after IFD0 (2 + 12 + 4 = 18 bytes) so at offset 8+18 = 26.
	put16(1)
	put16(0x8825)
	put16(4) // LONG
	put32(1)
	put32(26)
	put32(0) // next IFD
	// GPS IFD: 4 entries. After the directory (2+48+4=54) the rationals start at 26+54 = 80.
	put16(4)
	writeASCII := func(tag uint16, ref string) {
		put16(tag)
		put16(2)
		put32(2)
		raw := []byte{ref[0], 0, 0, 0}
		buf = append(buf, raw...)
	}
	writeRats := func(tag uint16, off uint32) {
		put16(tag)
		put16(5)
		put32(3)
		put32(off)
	}
	writeASCII(1, latRef)
	writeRats(2, 80)
	writeASCII(3, lonRef)
	writeRats(4, 80+24)
	put32(0)
	write3 := func(a, b, c uint32) {
		put32(a)
		put32(1)
		put32(b)
		put32(1)
		put32(c)
		put32(1)
	}
	write3(d, m, s)
	write3(dd, mm, ss)

	payload := append([]byte("Exif\x00\x00"), buf...)
	seglen := len(payload) + 2
	out := []byte{0xFF, 0xD8, 0xFF, 0xE1, byte(seglen >> 8), byte(seglen)}
	out = append(out, payload...)
	out = append(out, 0xFF, 0xD9)
	return out
}
