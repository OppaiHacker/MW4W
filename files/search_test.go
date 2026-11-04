package main

import (
	"context"
	"os"
	"testing"
)

func TestSearchOnlyUnknownKind(t *testing.T) {
	a, err := newApp(func() string { d, _ := os.MkdirTemp("", "srch"); return d }())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.ix.search(context.Background(), searchReq{Q: "kind:xyz"}); err != nil {
		t.Fatal(err)
	}
}
