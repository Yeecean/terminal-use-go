package main

import (
	"testing"

	"tuios.dev/shot"
)

func TestLineHasForeground(t *testing.T) {
	red, blue := shot.XTerm256(9), shot.XTerm256(12)
	grid := &shot.Grid{Cells: [][]shot.Cell{{
		{Cluster: "A", FG: red},
		{Cluster: "B", FG: red},
	}}}
	if !lineHasForeground(grid, "AB", red) {
		t.Fatal("red marker was rejected")
	}
	grid.Cells[0][1].FG = blue
	if lineHasForeground(grid, "AB", red) {
		t.Fatal("a partly blue marker was accepted as red")
	}
	grid.Cells[0][0].FG = blue
	grid.Cells[0] = append(grid.Cells[0], shot.Cell{Cluster: "!", FG: red})
	if lineHasForeground(grid, "AB", red) {
		t.Fatal("another cell's red foreground was accepted for the marker")
	}
}
