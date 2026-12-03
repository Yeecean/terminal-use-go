package main

import (
	"fmt"
	"testing"
)

func TestHistoryOrdered(t *testing.T) {
	var lines []string
	for i := 1; i <= 40; i++ {
		lines = append(lines, fmt.Sprintf("SB-%02d", i))
	}
	if !historyOrdered(lines) {
		t.Fatal("valid history rejected")
	}
	lines[1], lines[2] = lines[2], lines[1]
	if historyOrdered(lines) {
		t.Fatal("out-of-order history accepted")
	}
	lines[1], lines[2] = lines[2], lines[1]
	if historyOrdered(append(lines, "SB-01")) {
		t.Fatal("duplicate history accepted")
	}
	if historyOrdered(lines[:39]) {
		t.Fatal("incomplete history accepted")
	}
}
