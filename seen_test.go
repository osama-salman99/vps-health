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

// The phone alerts banner is shown from the start (not once the worker has registered, which pushed the cards
// down after they were drawn), "Not now" holds for a week, and a sign-up that fails says so.
func TestAlertsBannerShowsAtOnceAndRemembersNotNow(t *testing.T) {
	data, err := staticFS.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(data)
	for _, want := range []string{"else if (!later() && !framed) ask(ready,", "localStorage.setItem(LATER", "'Alerts did not turn on'"} {
		if !strings.Contains(page, want) {
			t.Errorf("index.html lacks %q", want)
		}
	}
}

// The 5h / 7d switch on the Claude tab needs its full finger-sized touch area: the first session row
// started 4px under it and took the bottom of every tap, opening a session instead of switching.
func TestSessionsWindowSwitchKeepsItsTouchArea(t *testing.T) {
	data, err := staticFS.ReadFile("static/claude.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), ".srows { margin-top:11px;") {
		t.Error("the session rows sit inside the 5h / 7d switch's touch area")
	}
}

// Inside the launcher (a frame named "osmosis-app:<n>", which the shared start script marks as a home-screen app)
// the alerts banner never shows: a frame can't be given notifications, and the owner asked for no ask there.
func TestAlertsBannerNeverShowsInsideTheLauncher(t *testing.T) {
	data, err := staticFS.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(data)
	if !strings.Contains(page, "classList.contains('osmosis-framed')") || !strings.Contains(page, "!later() && !framed") {
		t.Error("the alerts banner still asks inside the launcher's frame")
	}
}

// A name that does not fit takes a second line; it is never cut short with dots. Only a figure's chip may still
// end that way, and its content is a few characters.
func TestNamesAreNeverCutShort(t *testing.T) {
	for _, name := range []string{"index.html", "claude.html", "pi.html", "hetzner.html"} {
		data, err := staticFS.ReadFile("static/" + name)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(data), "\n") {
			if strings.Contains(line, "text-overflow:ellipsis") && !strings.HasPrefix(line, ".chip > .cx {") {
				t.Errorf("%s:%d cuts text short: %s", name, i+1, strings.TrimSpace(line))
			}
		}
	}
}

// Picking 5h fades the "since" note out with its room kept; hiding the chip made it vanish in one frame.
func TestSinceNoteFades(t *testing.T) {
	data, err := staticFS.ReadFile("static/claude.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(data)
	if !strings.Contains(page, "#s-since.off { opacity:0; visibility:hidden; }") || strings.Contains(page, "setHidden(since, !(young && sessWin") {
		t.Error("the since note is hidden at once instead of fading")
	}
}

// A service that ran out of memory says when, not how many processes that stopped: "x624" was one bad quarter of an
// hour, and it read as 624 problems.
func TestOutOfMemorySaysWhenNotHowMany(t *testing.T) {
	data, err := staticFS.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(data)
	if strings.Contains(page, "'×' + w.oom") || strings.Contains(page, "×${w.oom}") || strings.Contains(page, "String(w.oom)") {
		t.Error("the page still shows the number of processes stopped as if it were a number of problems")
	}
	if !strings.Contains(page, "chip('clock', oomAgo(s)") {
		t.Error("the problem row does not say when it happened")
	}
}
