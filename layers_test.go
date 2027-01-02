package main

import (
	"regexp"
	"strings"
	"testing"
)

// Nothing blinks as it moves. For as long as a transform, a fade or a filter runs, the browser lifts the part out of the page
// onto a drawing of its own, with whatever lies over it on another, and puts it all back at the end; on a tablet each new
// drawing is missing for a frame or more, and whole cards vanished as a fold opened. So a part either keeps a drawing of its
// own for good (will-change), or moves by a number registered in tabs.css, which only paints.
var (
	// Large or always moving: each has a will-change from the moment it is there.
	ownLayer = []string{".navpill", ".navink", ".scrim", ".sheet"}
	// Endless ones would have the page paint for hours. They may only fade: beside a part that also moves, the browser
	// lifts everything drawn after it out of the page.
	endless = map[string]string{"breathe": "opacity", "spin": "transform"}

	cssComment = regexp.MustCompile(`(?s)/\*.*?\*/`)
	styleRule  = regexp.MustCompile(`([^{};]+)\{([^{}]*)\}`)
	transition = regexp.MustCompile(`(?:^|[\s;])transition\s*:([^;}]*)`)
	liftedName = regexp.MustCompile(`(?:^|[\s,])(all|transform|opacity|filter|scale|translate|rotate)\s`)
	keyframes  = regexp.MustCompile(`@keyframes\s+([-\w]+)\s*\{((?:[^{}]*\{[^{}]*\})*)`)
	liftedProp = regexp.MustCompile(`[\s{;](transform|opacity|filter|scale|translate|rotate)\s*:`)
	scriptMove = regexp.MustCompile(`\.animate\(\s*\[?\s*\{[^}]*\b(transform|opacity|filter|scale|translate|rotate)\b`)
)

var movingFiles = []string{"index.html", "claude.html", "pi.html", "hetzner.html", "tabs.css", "dom.js", "usage.js"}

func readStatic(t *testing.T, name string) string {
	t.Helper()
	data, err := staticFS.ReadFile("static/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return cssComment.ReplaceAllString(string(data), "")
}

func TestNothingIsLiftedOutOfThePageToMove(t *testing.T) {
	for _, name := range movingFiles {
		css := readStatic(t, name)
		for _, m := range styleRule.FindAllStringSubmatch(css, -1) {
			tr := transition.FindStringSubmatch(m[2])
			if tr == nil || !liftedName.MatchString(tr[1]+" ") {
				continue
			}
			for _, sel := range strings.Split(m[1], ",") {
				if !hasOwnLayer(sel) {
					t.Errorf("%s: %s moves by %q; use --press, --show, --turn or --slide-x/-y", name, strings.TrimSpace(sel), strings.TrimSpace(tr[1]))
				}
			}
		}
		for _, m := range keyframes.FindAllStringSubmatch(css, -1) {
			if liftedProp.MatchString(m[2]) && endless[m[1]] == "" {
				t.Errorf("%s: @keyframes %s moves by transform or opacity; use a registered number", name, m[1])
			}
			if endless[m[1]] == "opacity" && strings.Contains(m[2], "transform") {
				t.Errorf("%s: @keyframes %s never ends, so it may only fade", name, m[1])
			}
		}
		if m := scriptMove.FindString(css); m != "" {
			t.Errorf("%s: a script moves something by transform or opacity (%s); use paintMove", name, m)
		}
	}
}

func hasOwnLayer(sel string) bool {
	for _, own := range ownLayer {
		if strings.Contains(sel, own) {
			return true
		}
	}
	return false
}

func TestTheNumbersThingsMoveByAreRegistered(t *testing.T) {
	css := readStatic(t, "tabs.css")
	for _, n := range []string{"--press", "--show", "--turn", "--slide-x", "--slide-y", "--cut-x", "--cut-y"} {
		if !regexp.MustCompile(`@property ` + n + ` \{ syntax:'<[a-z]+>'; inherits:false; initial-value:[^;]+; \}`).MatchString(css) {
			t.Errorf("tabs.css does not register %s: it would jump instead of move", n)
		}
	}
	if !strings.Contains(readStatic(t, "usage.js"), "registerProperty({name: '--ur-turn'") {
		t.Error("usage.js does not register --ur-turn, which Sessions needs too")
	}
}

// A closed sheet waits below the screen. Not clipped, it gives the page that much room to slide, and an iPhone can push the
// whole page up by it and leave it there.
func TestAClosedSheetGivesThePageNoRoomToSlide(t *testing.T) {
	for _, rule := range styleRule.FindAllStringSubmatch(readStatic(t, "index.html"), -1) {
		if strings.TrimSpace(rule[1]) == ".layer" {
			if !strings.Contains(rule[2], "overflow:clip") {
				t.Errorf(".layer does not clip the sheet waiting below the screen: %s", rule[2])
			}
			return
		}
	}
	t.Error("index.html has no .layer rule")
}
