package otel

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSignInWarnsOnceBeforeItRunsOut(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	end := now.Add(70 * time.Hour).UnixMilli()
	c := signInCreds{AccessToken: "x", ExpiresAt: now.Add(time.Hour).UnixMilli(), RefreshExpires: end}

	a, st := checkSignIn(c, signInState{}, now, liveRefused)
	if a.title != "Claude sign-in runs out soon" || !strings.Contains(a.message, "in 2 days") {
		t.Fatalf("want a warning 70h ahead, got %+v", a)
	}
	if a, _ = checkSignIn(c, st, now.Add(10*time.Minute), liveRefused); a.title != "" {
		t.Fatalf("warned twice for one sign-in: %+v", a)
	}
	// A fresh sign-in with a later end gets its own warning in its own last days.
	c.RefreshExpires = now.Add(30 * 24 * time.Hour).UnixMilli()
	if a, _ = checkSignIn(c, st, now, liveRefused); a.title != "" {
		t.Fatalf("warned 30 days ahead: %+v", a)
	}
	if a, _ = checkSignIn(c, st, now.Add(28*24*time.Hour), liveRefused); a.title == "" {
		t.Fatal("no warning for the next sign-in")
	}
}

func TestSignInSignedOut(t *testing.T) {
	now := time.Date(2026, 11, 3, 8, 0, 0, 0, time.UTC)
	cases := map[string]signInCreds{
		"ended":    {AccessToken: "x", ExpiresAt: now.Add(-time.Hour).UnixMilli(), RefreshExpires: now.Add(-time.Minute).UnixMilli()},
		"no token": {},
	}
	for name, c := range cases {
		a, st := checkSignIn(c, signInState{}, now, liveRefused)
		if a.title != "Claude is signed out" || !st.Down {
			t.Fatalf("%s: want signed-out alert, got %+v", name, a)
		}
		if a, _ = checkSignIn(c, st, now.Add(10*time.Minute), liveRefused); a.title != "" {
			t.Fatalf("%s: repeated the signed-out alert", name)
		}
	}
	// An access token long past its hour is normal after a quiet night, and a
	// sign-in that is back clears the signed-out state without a word.
	c := signInCreds{AccessToken: "x", ExpiresAt: now.Add(-12 * time.Hour).UnixMilli(), RefreshExpires: now.Add(20 * 24 * time.Hour).UnixMilli()}
	if a, st := checkSignIn(c, signInState{Down: true}, now, liveRefused); a.title != "" || st.Down {
		t.Fatalf("false alarm on an idle token: %+v %+v", a, st)
	}
}

func TestSignInParsesRealShapeAndKeepsState(t *testing.T) {
	c, err := parseSignIn([]byte(`{"claudeAiOauth":{"accessToken":"a","refreshToken":"r","expiresAt":1793768598547,"refreshTokenExpiresAt":1796290000000}}`))
	if err != nil || c.RefreshExpires != 1796290000000 || c.ExpiresAt != 1793768598547 {
		t.Fatalf("parse: %+v %v", c, err)
	}
	p := filepath.Join(t.TempDir(), "s.json")
	saveSignInState(p, signInState{WarnedFor: 5, Down: true})
	if got := loadSignInState(p); got != (signInState{WarnedFor: 5, Down: true}) {
		t.Fatalf("state round trip: %+v", got)
	}
}

// Past the saved end date the date alone proves nothing: a sign-in can arrive
// without a new one. Only Claude refusing counts as signed out.
func TestSignInPastTheDateAsksClaude(t *testing.T) {
	now := time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC)
	c := signInCreds{AccessToken: "x", ExpiresAt: now.Add(time.Hour).UnixMilli(), RefreshExpires: now.Add(-4 * time.Hour).UnixMilli()}
	if a, st := checkSignIn(c, signInState{}, now, liveWorks); a.title != "" || st.Down {
		t.Fatalf("signed-out alert while Claude works: %+v %+v", a, st)
	}
	if a, st := checkSignIn(c, signInState{}, now, liveUnknown); a.title != "" || st.Down {
		t.Fatalf("alert on a check that said nothing: %+v %+v", a, st)
	}
	if a, st := checkSignIn(c, signInState{}, now, liveRefused); a.title != "Claude is signed out" || !st.Down {
		t.Fatalf("no alert when Claude refuses: %+v", a)
	}
	// Before the date Claude is never asked, and the warning still goes by the date.
	soon := signInCreds{AccessToken: "x", RefreshExpires: now.Add(48 * time.Hour).UnixMilli()}
	if a, _ := checkSignIn(soon, signInState{}, now, liveUnknown); a.title != "Claude sign-in runs out soon" {
		t.Fatalf("lost the warning: %+v", a)
	}
}

func TestSignInLiveCheckIsKept(t *testing.T) {
	now := time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC)
	var l liveCheck
	calls := 0
	say := func(a liveAnswer) func() liveAnswer { return func() liveAnswer { calls++; return a } }
	if l.answer(1, now, say(liveWorks)) != liveWorks || l.answer(1, now.Add(50*time.Minute), say(liveRefused)) != liveWorks || calls != 1 {
		t.Fatalf("a working answer should hold for an hour (calls %d)", calls)
	}
	if l.answer(2, now.Add(51*time.Minute), say(liveUnknown)) != liveWorks || calls != 2 {
		t.Fatalf("a changed sign-in is asked at once, and a failed check keeps the last answer (calls %d)", calls)
	}
	if l.answer(3, now.Add(52*time.Minute), say(liveRefused)) != liveRefused || l.answer(3, now.Add(60*time.Minute), say(liveWorks)) != liveRefused || calls != 3 {
		t.Fatalf("a refusal holds for ten minutes (calls %d)", calls)
	}
	if l.answer(3, now.Add(63*time.Minute), say(liveWorks)) != liveWorks || calls != 4 {
		t.Fatalf("a refusal is asked again after ten minutes (calls %d)", calls)
	}
}

func TestSignInJudgesClaudesAnswer(t *testing.T) {
	fail := errors.New("exit status 1")
	for _, tc := range []struct {
		out  string
		err  error
		want liveAnswer
	}{
		{"Hi, what would you like to work on?", nil, liveWorks},
		{"Failed to authenticate: OAuth session expired and could not be refreshed", fail, liveRefused},
		{"Not logged in. Please run /login", fail, liveRefused},
		{"Claude usage limit reached", fail, liveUnknown},
		{"", errors.New("signal: killed"), liveUnknown},
	} {
		if got := judgeClaude([]byte(tc.out), tc.err); got != tc.want {
			t.Fatalf("%q: got %d want %d", tc.out, got, tc.want)
		}
	}
}
