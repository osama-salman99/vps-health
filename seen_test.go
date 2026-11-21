package main

import (
	"strings"
	"testing"
)

// Marking warnings seen fades the chips at once; a save that fails (offline, view only, signed out) must bring
// them back and say why, or the tap looks saved when it was not.
func TestFailedMarkSeenBringsTheChipsBack(t *testing.T) {
	data, err := staticFS.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(data)
	if !strings.Contains(page, "c.classList.remove('going')") || !strings.Contains(page, ": not cleared'") {
		t.Error("a failed mark-seen leaves the chips faded and says nothing")
	}
}
