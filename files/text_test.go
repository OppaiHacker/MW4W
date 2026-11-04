package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestText(t *testing.T) {
	b := make([]byte, 9000)
	for i := range b {
		b[i] = 'a'
	}
	copy(b[8191:], "ł")
	if !looksText(b) {
		t.Error("rune at the cut: want text")
	}
	b[100] = 0
	if looksText(b) {
		t.Error("NUL: want binary")
	}
	u := []byte{0xFF, 0xFE, 'a', 0, 0x3D, 0xD8, 0x00, 0xDE} // "a😀"
	if got := decodeText(u); got != "a😀" {
		t.Errorf("decodeText: %q", got)
	}
	a, err := newApp(func() string { d, _ := os.MkdirTemp("", "text"); return d }())
	if err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(t.TempDir(), "x.txt")
	os.WriteFile(f, u, 0o644)
	p, err := a.preview(f)
	if err != nil || p.Kind != "text" || !strings.Contains(p.Html+p.Text, "a😀") {
		t.Errorf("preview: %v %+v", err, p)
	}
	pl := []byte("Za\xbf\xf3\xb3\xe6 g\xea\x9cl\xb9")
	if !ansiText(pl) {
		t.Error("cp1250: want text")
	}
	if ansiCP() == 1250 && decodeText(pl) != "Zażółć gęślą" {
		t.Errorf("decodeText cp1250: %q", decodeText(pl))
	}
	os.WriteFile(f, pl, 0o644)
	p, err = a.preview(f)
	if err != nil || p.Kind != "text" || p.Html+p.Text == "" {
		t.Errorf("preview cp1250: %v %+v", err, p)
	}
	if ansiText(bytes.Repeat([]byte{1, 2, 'a'}, 100)) {
		t.Error("control bytes: want binary")
	}
}
