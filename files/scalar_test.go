package main

import "testing"

func TestScalar(t *testing.T) {
	for in, want := range map[string]any{
		"0": int64(0), "12": int64(12), "007": "007", "0123": "0123",
		"0.5": 0.5, "1.5": 1.5, "-0.5": -0.5, "true": true, "abc": "abc",
	} {
		if got := scalar(in); got != want {
			t.Errorf("scalar(%q) = %#v, want %#v", in, got, want)
		}
	}
}
