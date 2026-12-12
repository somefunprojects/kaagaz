package view

import (
	"fmt"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// SMALL: List.SetTheme clears l.heads and updates CodeFont/Style, but syncHeights
// only rebuilds l.heights when snapshot, width, or lineH changes. Changing
// Code.Family (same Size) or Interface.Size leaves off-screen HeadItem heights
// stale in l.heights.
func TestZZHydHeadfaceSetThemeHeaderHeightsStale(t *testing.T) {
	var items []Item
	for i := 1; i <= 30; i++ {
		items = append(items, Item{ID: ItemID(i), Kind: Header, Head: &HeadRow{Kind: HeadItem, Wrap: true, Cells: []HeadCell{
			{Role: CellMark},
			{Role: CellPlace, Text: fmt.Sprintf("func LongDeclarationName%02d", i)},
			{Role: CellAdded, Text: "+1"},
		}}})
	}
	l := NewList(&lazyPerfSource{items: items}, port.FontSpec{Family: "Go", Size: 13})
	defer l.Close()
	l.SetTheme(Theme{Code: port.FontSpec{Family: "Go", Size: 13}})
	l.Frame(&nopHost{}, port.FrameInfo{Now: time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC), Size: port.Point{X: 300, Y: 200}, Scale: 1}, &recCanvas{}, faceShaper{})

	l.SetTheme(Theme{Code: port.FontSpec{Family: "Go Mono", Size: 13}})
	l.Frame(&nopHost{}, port.FrameInfo{Now: time.Date(2026, 12, 2, 12, 0, 1, 0, time.UTC), Size: port.Point{X: 300, Y: 200}, Scale: 1}, &recCanvas{}, faceShaper{})
	got := l.heights.total()

	l2 := NewList(&lazyPerfSource{items: items}, port.FontSpec{Family: "Go Mono", Size: 13})
	defer l2.Close()
	l2.SetTheme(Theme{Code: port.FontSpec{Family: "Go Mono", Size: 13}})
	l2.Frame(&nopHost{}, port.FrameInfo{Now: time.Date(2026, 12, 2, 12, 0, 1, 0, time.UTC), Size: port.Point{X: 300, Y: 200}, Scale: 1}, &recCanvas{}, faceShaper{})
	want := l2.heights.total()

	if got != want {
		t.Fatalf("after SetTheme(Code.Family Go -> Go Mono at Size 13), heights.total()=%v (%v px), want %v (%v px)", got, got.Px(), want, want.Px())
	}
}
