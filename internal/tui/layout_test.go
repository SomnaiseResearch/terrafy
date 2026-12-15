package tui

import (
	"fmt"
	"strings"
	"testing"
)

// TestLayoutFillsTheScreenAndScrollsToTheHeader: the conversation fills
// the space above the fixed input, follows the end, and scrolling back
// stops at the first line (the header).
func TestLayoutFillsTheScreenAndScrollsToTheHeader(t *testing.T) {
	m := model{screen: &screenState{}, width: 80, height: 20}
	for i := 0; i < 50; i++ {
		m.println(fmt.Sprintf("line %d", i))
	}
	body := "input\nstatus"
	view := strings.Split(m.layout(body), "\n")
	if len(view) != 20 || view[17] != "line 49" || view[19] != "status" {
		t.Fatalf("following the end: %d lines, %q ... %q", len(view), view[17], view[19])
	}
	m.scrollBy(1000)
	view = strings.Split(m.layout(body), "\n")
	if view[0] != "line 0" {
		t.Fatalf("scrolled to the top: first line %q", view[0])
	}
	if !strings.Contains(view[17], "more lines below") {
		t.Fatalf("no hint about the lines below: %q", view[17])
	}
	m.scrollBy(-5)
	view = strings.Split(m.layout(body), "\n")
	if view[0] != "line 0" && view[0] != "line 5" {
		t.Fatalf("one step down from the top shows %q", view[0])
	}
	m.screen.scroll = 0
	short := model{screen: &screenState{}, width: 80, height: 20}
	short.println("header")
	view = strings.Split(short.layout(body), "\n")
	if view[0] != "header" || len(view) != 20 || view[18] != "input" {
		t.Fatalf("a short conversation keeps the header on top and the input at the bottom: %q", view)
	}
}
