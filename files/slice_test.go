package main

import (
	"math"
	"testing"
)

func TestSliceAtRange(t *testing.T) {
	r := float64(dnInner+dnOuter) / 2
	for n := 1; n <= 12; n++ {
		check := func(dx, dy float64) {
			if i := sliceAt(dx, dy, n, 1); i < 0 || i >= n {
				t.Fatalf("n=%d dx=%g dy=%g -> %d", n, dx, dy, i)
			}
		}
		check(-1e-12*r, -r)
		for k := 0; k < 3600; k++ {
			a := float64(k) * 2 * math.Pi / 3600
			check(r*math.Sin(a), -r*math.Cos(a))
			check(math.Nextafter(r*math.Sin(a), -1e9), -r*math.Cos(a))
		}
	}
}
