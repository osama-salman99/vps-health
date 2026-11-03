package otel

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSignInWarnsOnceBeforeItRunsOut(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	end := now.Add(70 * time.Hour).UnixMilli()
	c := signInCreds{AccessToken: "x", ExpiresAt: now.Add(time.Hour).UnixMilli(), RefreshExpires: end}

	a, st := checkSignIn(c, signInState{}, now)
	if a.title != "Claude sign-in runs out soon" || !strings.Contains(a.message, "in 2 days") {
		t.Fatalf("want a warning 70h ahead, got %+v", a)
	}
	if a, _ = checkSignIn(c, st, now.Add(10*time.Minute)); a.title != "" {
		t.Fatalf("warned twice for one sign-in: %+v", a)
	}
	// A fresh sign-in with a later end gets its own warning in its own last days.
	c.RefreshExpires = now.Add(30 * 24 * time.Hour).UnixMilli()
	if a, _ = checkSignIn(c, st, now); a.title != "" {
		t.Fatalf("warned 30 days ahead: %+v", a)
	}
	if a, _ = checkSignIn(c, st, now.Add(28*24*time.Hour)); a.title == "" {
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
		a, st := checkSignIn(c, signInState{}, now)
		if a.title != "Claude is signed out" || !st.Down {
			t.Fatalf("%s: want signed-out alert, got %+v", name, a)
		}
		if a, _ = checkSignIn(c, st, now.Add(10*time.Minute)); a.title != "" {
			t.Fatalf("%s: repeated the signed-out alert", name)
		}
	}
	// An access token long past its hour is normal after a quiet night, and a
	// sign-in that is back clears the signed-out state without a word.
	c := signInCreds{AccessToken: "x", ExpiresAt: now.Add(-12 * time.Hour).UnixMilli(), RefreshExpires: now.Add(20 * 24 * time.Hour).UnixMilli()}
	if a, st := checkSignIn(c, signInState{Down: true}, now); a.title != "" || st.Down {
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
