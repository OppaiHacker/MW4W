package main

import "testing"

func TestRowsPanic(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("panic did not reach the caller")
		}
	}()
	rows(8, func(a, b int) {
		if a == 0 {
			panic("x")
		}
	})
}
