package main

import (
	"encoding/json"
	"os"
	"testing"
)

func TestRestar(t *testing.T) {
	a, err := newApp(func() string { d, _ := os.MkdirTemp("", "restar"); return d }())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{`C:\a\ł\x.txt`, `C:\a\łz`} {
		a.ix.w.Exec(`INSERT INTO stars(path, ts) VALUES(?, 1)`, p)
	}
	a.restar(`C:\a\ł`, `C:\a\b`)
	for p, want := range map[string]int{`C:\a\b\x.txt`: 1, `C:\a\łz`: 1, `C:\a\ł\x.txt`: 0} {
		var n int
		a.ix.w.QueryRow(`SELECT count(*) FROM stars WHERE path = ?`, p).Scan(&n)
		if n != want {
			t.Errorf("%s: got %d want %d", p, n, want)
		}
	}
}

func TestNoBookmarks(t *testing.T) {
	a, err := newApp(func() string { d, _ := os.MkdirTemp("", "bm"); return d }())
	if err != nil {
		t.Fatal(err)
	}
	a.ix.setMeta("bookmarks", "[]")
	m, _ := a.apiInit(nil)
	if b, _ := json.Marshal(m.(map[string]any)["bookmarks"]); string(b) != "[]" {
		t.Errorf("bookmarks: %s", b)
	}
}
