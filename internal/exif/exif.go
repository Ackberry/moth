package exif

import (
	"bytes"
	"encoding/binary"
)

// GPS reads latitude and longitude from a JPEG EXIF block, if one is present.
func GPS(data []byte) (lat, lon float64, ok bool) {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return 0, 0, false
	}
	i := 2
	for i+4 <= len(data) {
		for i < len(data) && data[i] == 0xFF {
			i++
		}
		if i >= len(data) {
			return 0, 0, false
		}
		marker := data[i]
		i++
		if marker == 0xD9 || marker == 0xDA {
			return 0, 0, false
		}
		if i+2 > len(data) {
			return 0, 0, false
		}
		seglen := int(data[i])<<8 | int(data[i+1])
		i += 2
		if seglen < 2 || i+seglen-2 > len(data) {
			return 0, 0, false
		}
		payload := data[i : i+seglen-2]
		i += seglen - 2
		if marker == 0xE1 && bytes.HasPrefix(payload, []byte("Exif\x00\x00")) {
			if lat, lon, ok = gpsFromTIFF(payload[6:]); ok {
				return lat, lon, true
			}
		}
	}
	return 0, 0, false
}

func gpsFromTIFF(tiff []byte) (float64, float64, bool) {
	if len(tiff) < 8 {
		return 0, 0, false
	}
	var order binary.ByteOrder
	switch string(tiff[0:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 0, 0, false
	}
	if order.Uint16(tiff[2:4]) != 42 {
		return 0, 0, false
	}
	ifd := order.Uint32(tiff[4:8])
	gpsOff, ok := findLong(tiff, ifd, 0x8825, order)
	if !ok {
		return 0, 0, false
	}
	lat, ok1 := coord(tiff, gpsOff, 0x0002, 0x0001, order)
	lon, ok2 := coord(tiff, gpsOff, 0x0004, 0x0003, order)
	if !ok1 || !ok2 {
		return 0, 0, false
	}
	return lat, lon, true
}

func findLong(tiff []byte, ifd uint32, want uint16, order binary.ByteOrder) (uint32, bool) {
	if int(ifd)+2 > len(tiff) {
		return 0, false
	}
	n := order.Uint16(tiff[ifd : ifd+2])
	base := int(ifd) + 2
	for i := 0; i < int(n); i++ {
		off := base + i*12
		if off+12 > len(tiff) {
			return 0, false
		}
		tag := order.Uint16(tiff[off : off+2])
		if tag != want {
			continue
		}
		return order.Uint32(tiff[off+8 : off+12]), true
	}
	return 0, false
}

func coord(tiff []byte, ifd uint32, valueTag, refTag uint16, order binary.ByteOrder) (float64, bool) {
	deg, ok := rational3(tiff, ifd, valueTag, order)
	if !ok {
		return 0, false
	}
	ref := ascii(tiff, ifd, refTag, order)
	switch ref {
	case "S", "W":
		deg = -deg
	}
	return deg, true
}

func entry(tiff []byte, ifd uint32, want uint16, order binary.ByteOrder) (off int, ok bool) {
	if int(ifd)+2 > len(tiff) {
		return 0, false
	}
	n := order.Uint16(tiff[ifd : ifd+2])
	base := int(ifd) + 2
	for i := 0; i < int(n); i++ {
		at := base + i*12
		if at+12 > len(tiff) {
			return 0, false
		}
		if order.Uint16(tiff[at:at+2]) == want {
			return at, true
		}
	}
	return 0, false
}

func rational3(tiff []byte, ifd uint32, tag uint16, order binary.ByteOrder) (float64, bool) {
	at, ok := entry(tiff, ifd, tag, order)
	if !ok {
		return 0, false
	}
	if order.Uint16(tiff[at+2:at+4]) != 5 {
		return 0, false
	}
	if order.Uint32(tiff[at+4:at+8]) < 3 {
		return 0, false
	}
	off := int(order.Uint32(tiff[at+8 : at+12]))
	var parts [3]float64
	for i := 0; i < 3; i++ {
		pos := off + i*8
		if pos+8 > len(tiff) {
			return 0, false
		}
		num := order.Uint32(tiff[pos : pos+4])
		den := order.Uint32(tiff[pos+4 : pos+8])
		if den == 0 {
			return 0, false
		}
		parts[i] = float64(num) / float64(den)
	}
	return parts[0] + parts[1]/60 + parts[2]/3600, true
}

func ascii(tiff []byte, ifd uint32, tag uint16, order binary.ByteOrder) string {
	at, ok := entry(tiff, ifd, tag, order)
	if !ok {
		return ""
	}
	if order.Uint16(tiff[at+2:at+4]) != 2 {
		return ""
	}
	n := order.Uint32(tiff[at+4 : at+8])
	if n == 0 {
		return ""
	}
	var raw []byte
	if n <= 4 {
		raw = tiff[at+8 : at+8+int(n)]
	} else {
		off := int(order.Uint32(tiff[at+8 : at+12]))
		if off < 0 || off+int(n) > len(tiff) {
			return ""
		}
		raw = tiff[off : off+int(n)]
	}
	return string(bytes.Trim(raw, "\x00 "))
}
