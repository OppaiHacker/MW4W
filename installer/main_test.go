package main

import "testing"

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"v1.3.9", "1.3.8", true}, {"v1.3.10", "1.3.9", true}, {"1.3.8", "v1.3.8", false},
		{"1.3.8", "1.3.9", false}, {"v1.4", "1.3.99", true}, {"v1.3.9", "dev", true}, {"dev", "1.0.0", false},
	} {
		if got := newer(c.a, c.b); got != c.want {
			t.Errorf("newer(%q, %q) = %v", c.a, c.b, got)
		}
	}
}
