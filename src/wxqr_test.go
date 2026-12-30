package main

import (
	"bytes"
	"image/png"
	"strings"
	"testing"
)

func TestWXCode(t *testing.T) {
	b, err := wxQRCode(strings.Repeat("x", 134))
	if err != nil {
		t.Fatal(err)
	}
	m, err := png.Decode(bytes.NewReader(b))
	if err != nil || m.Bounds().Dx() != 490 {
		t.Fatal(err)
	}
	if _, err := wxQRCode(strings.Repeat("x", 135)); err == nil {
		t.Fatal("oversized code")
	}
}
