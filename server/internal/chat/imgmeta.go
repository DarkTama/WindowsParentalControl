package chat

import (
	"encoding/binary"
	"errors"
)

var errBadImage = errors.New("malformed image")

const (
	imgJPEG = "jpeg"
	imgWebP = "webp"
)

// sniffImage returns "jpeg" or "webp" from the magic bytes, "" for anything
// else. The file name and the client's content type are never consulted.
func sniffImage(b []byte) string {
	switch {
	case len(b) >= 3 && b[0] == 0xFF && b[1] == 0xD8 && b[2] == 0xFF:
		return imgJPEG
	case len(b) >= 12 && string(b[0:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return imgWebP
	}
	return ""
}

// stripImage removes the metadata of a validated JPEG or WebP and checks that
// the container is complete (a truncated file is an error).
func stripImage(format string, b []byte) ([]byte, error) {
	if format == imgJPEG {
		return stripJPEG(b)
	}
	return stripWebP(b)
}

// stripJPEG drops APP1 (EXIF, XMP), APP2 (ICC, FlashPix), the other
// application segments except JFIF (APP0) and Adobe (APP14), and comments.
// Everything from the start of scan on is copied unchanged. The file must
// end with EOI.
func stripJPEG(b []byte) ([]byte, error) {
	if len(b) < 4 || b[0] != 0xFF || b[1] != 0xD8 {
		return nil, errBadImage
	}
	if b[len(b)-2] != 0xFF || b[len(b)-1] != 0xD9 {
		return nil, errBadImage
	}
	out := make([]byte, 0, len(b))
	out = append(out, 0xFF, 0xD8)
	i := 2
	for {
		if i+1 >= len(b) {
			return nil, errBadImage
		}
		if b[i] != 0xFF {
			return nil, errBadImage
		}
		m := b[i+1]
		if m == 0xFF { // fill byte
			i++
			continue
		}
		if m == 0xD9 { // EOI before any scan
			return nil, errBadImage
		}
		if m == 0x01 || (m >= 0xD0 && m <= 0xD7) {
			out = append(out, b[i], m)
			i += 2
			continue
		}
		if i+3 >= len(b) {
			return nil, errBadImage
		}
		n := int(binary.BigEndian.Uint16(b[i+2 : i+4]))
		if n < 2 || i+2+n > len(b) {
			return nil, errBadImage
		}
		drop := (m >= 0xE1 && m <= 0xED) || m == 0xEF || m == 0xFE
		if !drop {
			out = append(out, b[i:i+2+n]...)
		}
		i += 2 + n
		if m == 0xDA { // start of scan: entropy-coded data follows
			out = append(out, b[i:]...)
			return out, nil
		}
	}
}

// stripWebP drops the EXIF and XMP chunks, clears their flags in VP8X and
// fixes up the RIFF size. Every chunk must lie inside the file.
func stripWebP(b []byte) ([]byte, error) {
	if len(b) < 12 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WEBP" {
		return nil, errBadImage
	}
	if int64(binary.LittleEndian.Uint32(b[4:8]))+8 != int64(len(b)) {
		return nil, errBadImage
	}
	out := make([]byte, 12, len(b))
	copy(out, b[:12])
	i := 12
	sawImage := false
	for i < len(b) {
		if i+8 > len(b) {
			return nil, errBadImage
		}
		tag := string(b[i : i+4])
		size := int(binary.LittleEndian.Uint32(b[i+4 : i+8]))
		end := i + 8 + size
		if size < 0 || end > len(b) {
			return nil, errBadImage
		}
		if size%2 == 1 {
			if end+1 > len(b) {
				return nil, errBadImage
			}
			end++
		}
		switch tag {
		case "EXIF", "XMP ":
			// dropped
		default:
			chunk := append([]byte(nil), b[i:end]...)
			if tag == "VP8X" && size >= 10 {
				chunk[8] &^= 0x08 | 0x04 // EXIF and XMP flags
			}
			if tag == "VP8 " || tag == "VP8L" || tag == "ANMF" {
				sawImage = true
			}
			out = append(out, chunk...)
		}
		i = end
	}
	if !sawImage {
		return nil, errBadImage
	}
	binary.LittleEndian.PutUint32(out[4:8], uint32(len(out)-8))
	return out, nil
}

