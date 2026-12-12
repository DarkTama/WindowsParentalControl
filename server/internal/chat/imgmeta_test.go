package chat

import (
	"bytes"
	"testing"
)

func TestStripJPEGKeepsPixelsAndDropsSegments(t *testing.T) {
	in := withExif(jpegBytes(t, 20, 20))
	out, err := stripJPEG(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) >= len(in) || bytes.Contains(out, []byte("Exif")) || bytes.Contains(out, []byte("secret comment")) {
		t.Error("segments not removed")
	}
	if cfg, err := decodeConfig(imgJPEG, out); err != nil || cfg.Width != 20 {
		t.Errorf("%v %v", cfg, err)
	}
}

func TestStripRejectsGarbage(t *testing.T) {
	for _, b := range [][]byte{nil, {0xFF, 0xD8}, {0xFF, 0xD8, 0xFF, 0xE1, 0xFF, 0xFF, 0, 0, 0xFF, 0xD9}} {
		if _, err := stripJPEG(b); err == nil {
			t.Errorf("accepted %x", b)
		}
	}
	if _, err := stripWebP([]byte("RIFF\x04\x00\x00\x00WEBP")); err == nil {
		t.Error("webp without an image chunk accepted")
	}
}
