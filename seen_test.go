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

// Test now on the Pi tab: busy while asking (a second tap does nothing), and when the test could not be
// started (offline, view only) the button says so instead of quietly turning back to Test now.
func TestSpeedTestSaysWhyItDidNotStart(t *testing.T) {
	data, err := staticFS.ReadFile("static/pi.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(data)
	if !strings.Contains(page, "spFail('No connection')") || !strings.Contains(page, "'Starting…'") {
		t.Error("Test now gives no feedback when the test could not be started")
	}
}
