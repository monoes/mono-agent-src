package openaiapi

import (
	"encoding/binary"
	"slices"
)

// imageSize is an image's pixel size from its header bytes, 0, 0 when it cannot be
// read. It reads no further than monomind does (agent-exec-attach.ts, imageSize),
// so that a picture accepted here is one monomind sends as a picture.
func imageSize(img inputImage) (w, h int) {
	d := img.data
	be, le := binary.BigEndian, binary.LittleEndian
	le24 := func(b []byte) int { return int(b[0]) | int(b[1])<<8 | int(b[2])<<16 }
	switch img.ext {
	case "png":
		if len(d) >= 24 && string(d[12:16]) == "IHDR" {
			return int(be.Uint32(d[16:])), int(be.Uint32(d[20:]))
		}
	case "gif":
		if len(d) >= 10 {
			return int(le.Uint16(d[6:])), int(le.Uint16(d[8:]))
		}
	case "webp":
		if len(d) < 25 {
			return 0, 0
		}
		switch chunk := string(d[12:16]); {
		case chunk == "VP8X" && len(d) >= 30:
			return le24(d[24:]) + 1, le24(d[27:]) + 1
		case chunk == "VP8 " && len(d) >= 30 && string(d[23:26]) == "\x9d\x01\x2a":
			return int(le.Uint16(d[26:]) & 0x3fff), int(le.Uint16(d[28:]) & 0x3fff)
		case chunk == "VP8L" && d[20] == 0x2f:
			bits := le.Uint32(d[21:])
			return int(bits&0x3fff) + 1, int(bits>>14&0x3fff) + 1
		}
	case "jpg":
		return jpegSize(d)
	}
	return 0, 0
}

// jpegSize walks the JPEG markers to the first start of frame.
func jpegSize(d []byte) (w, h int) {
	for i := 2; i+9 <= len(d); {
		if d[i] != 0xff {
			break
		}
		switch marker := d[i+1]; {
		case marker == 0xff: // fill byte
			i++
		case marker == 0x01 || (marker >= 0xd0 && marker <= 0xd8): // no length
			i += 2
		case marker == 0xd9 || marker == 0xda: // the image ends or starts before a frame
			return 0, 0
		case marker >= 0xc0 && marker <= 0xcf && !slices.Contains([]byte{0xc4, 0xc8, 0xcc}, marker):
			return int(binary.BigEndian.Uint16(d[i+7:])), int(binary.BigEndian.Uint16(d[i+5:]))
		default:
			i += 2 + int(binary.BigEndian.Uint16(d[i+2:]))
		}
	}
	return 0, 0
}
