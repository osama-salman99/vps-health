package otel

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"time"

	"github.com/osama-salman99/vps-health/ntfy"
)

// Claude Code's sign-in does not last: the refresh token it renews the hourly
// access token with has a fixed life of about 30 days (refreshTokenExpiresAt),
// and renewing does not extend it. When it runs out every session and every
// headless run fails with "OAuth session expired and could not be refreshed"
// until someone signs in again by hand.
// RunSignInWatch reads the same credentials file the quota probe does, read-only,
// and warns a few days before that happens, then again if it has happened.

// signInWarnAhead is how long before the end the first warning goes out.
const signInWarnAhead = 3 * 24 * time.Hour

// signInStateFile remembers which alerts went out, so a restart doesn't repeat them.
var signInStateFile = "/opt/vps-health/claude-signin-alert.json"

// signInLink is where a tap on the alert goes: the Sessions page signs in again.
const signInLink = "https://session.example.test/"

type signInCreds struct {
	AccessToken    string `json:"accessToken"`
	ExpiresAt      int64  `json:"expiresAt"`             // unix millis, the access token
	RefreshExpires int64  `json:"refreshTokenExpiresAt"` // unix millis, the whole sign-in
}

type signInState struct {
	// WarnedFor is the sign-in end the "runs out soon" alert was sent for; a new
	// sign-in has a new end, so it gets its own warning.
	WarnedFor int64 `json:"warned_for"`
	// Down is set once the "signed out" alert went out, cleared when signed in again.
	Down bool `json:"down"`
}

// signInAlert is one alert to send; empty title means nothing to say.
type signInAlert struct{ title, message string }

// checkSignIn decides what to say about the sign-in now, and the state after.
func checkSignIn(c signInCreds, st signInState, now time.Time) (signInAlert, signInState) {
	refreshEnd := c.RefreshExpires
	nowMs := now.UnixMilli()
	// Only sure signs count. An access token long past its hour is not one: it is
	// renewed only when Claude runs, and a quiet night can leave it expired.
	down := c.AccessToken == "" || (refreshEnd > 0 && nowMs >= refreshEnd)
	if down {
		if st.Down {
			return signInAlert{}, st
		}
		st.Down = true
		return signInAlert{"Claude is signed out",
			"Sessions and scheduled Claude jobs can't run. Sign in again on the Sessions page."}, st
	}
	st.Down = false
	if refreshEnd > 0 && refreshEnd-nowMs <= signInWarnAhead.Milliseconds() && st.WarnedFor != refreshEnd {
		st.WarnedFor = refreshEnd
		return signInAlert{"Claude sign-in runs out soon",
			fmt.Sprintf("Claude's sign-in ends %s. Sign in again on the Sessions page to keep it running.",
				untilText(time.UnixMilli(refreshEnd).Sub(now)))}, st
	}
	return signInAlert{}, st
}

// untilText says how far off d is in plain words: "in 3 days", "in 5 hours".
func untilText(d time.Duration) string {
	switch h := int(d.Hours()); {
	case h >= 48:
		return fmt.Sprintf("in %d days", h/24)
	case h >= 24:
		return "in 1 day"
	case h >= 2:
		return fmt.Sprintf("in %d hours", h)
	default:
		return "within the hour"
	}
}

// RunSignInWatch checks the sign-in every `every` and sends the alerts.
func RunSignInWatch(container string, every time.Duration) {
	if container == "" {
		return
	}
	st := loadSignInState(signInStateFile)
	tick := func() {
		c, err := readSignIn(container)
		if err != nil {
			// A container that is down or restarting says nothing about the sign-in.
			log.Printf("claude sign-in check: %v", err)
			return
		}
		alert, next := checkSignIn(c, st, time.Now())
		if alert.title != "" {
			log.Printf("claude sign-in: %s", alert.title)
			ntfy.SendLink("claude-signin", alert.title, alert.message, "key", "high", signInLink)
		}
		if next != st {
			st = next
			saveSignInState(signInStateFile, st)
		}
	}
	tick()
	for range time.Tick(every) {
		tick()
	}
}

func readSignIn(container string) (signInCreds, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, dockerBin(), "exec", container,
		"cat", "/home/coder/.claude/.credentials.json").Output()
	if err != nil {
		return signInCreds{}, fmt.Errorf("read creds: %w", err)
	}
	return parseSignIn(out)
}

func parseSignIn(b []byte) (signInCreds, error) {
	var f struct {
		OAuth signInCreds `json:"claudeAiOauth"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return signInCreds{}, fmt.Errorf("parse creds: %w", err)
	}
	return f.OAuth, nil
}

func loadSignInState(path string) signInState {
	var st signInState
	if b, err := os.ReadFile(path); err == nil {
		json.Unmarshal(b, &st)
	}
	return st
}

func saveSignInState(path string, st signInState) {
	b, _ := json.Marshal(st)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		log.Printf("claude sign-in: save state: %v", err)
	}
}
