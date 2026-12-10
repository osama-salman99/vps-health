package otel

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"regexp"
	"time"

	"github.com/osama-salman99/vps-health/ntfy"

	"github.com/osama-salman99/vps-health/site"
)

// Claude Code's sign-in does not last: the refresh token it renews the hourly
// access token with has a fixed life of about 30 days (refreshTokenExpiresAt),
// and renewing does not extend it. When it runs out every session and every
// headless run fails with "OAuth session expired and could not be refreshed"
// until someone signs in again by hand.
// RunSignInWatch reads the same credentials file the quota probe does, read-only,
// and warns a few days before that happens, then again if it has happened.
//
// The saved end date can be stale: a sign-in that arrives without one keeps the
// old date. So once the
// date has passed Claude itself is asked, with a one-word request to the
// smallest model, and only a refusal counts as signed out. The Sessions page
// does the same.

// signInWarnAhead is how long before the end the first warning goes out.
const signInWarnAhead = 3 * 24 * time.Hour

// signInStateFile remembers which alerts went out, so a restart doesn't repeat them.
var signInStateFile = site.Data("claude-signin-alert.json")

// signInLink() is where a tap on the alert goes: the Sessions page signs in again.
func signInLink() string { return site.URL("session", "/") }

type signInCreds struct {
	AccessToken    string `json:"accessToken"`
	ExpiresAt      int64  `json:"expiresAt"`             // unix millis, the access token
	RefreshExpires int64  `json:"refreshTokenExpiresAt"` // unix millis, the whole sign-in
}

// liveAnswer is what asking Claude past the saved end date said.
type liveAnswer int

const (
	liveUnknown liveAnswer = iota // not asked, or the check itself failed
	liveWorks
	liveRefused
)

type signInState struct {
	// WarnedFor is the sign-in end the "runs out soon" alert was sent for; a new
	// sign-in has a new end, so it gets its own warning.
	WarnedFor int64 `json:"warned_for"`
	// Down is set once the "signed out" alert went out, cleared when signed in again.
	Down bool `json:"down"`
}

// signInAlert is one alert to send; empty title means nothing to say.
type signInAlert struct{ title, message string }

// pastEnd reports whether the saved end date has passed, the only time Claude is asked.
func pastEnd(c signInCreds, now time.Time) bool {
	return c.RefreshExpires > 0 && now.UnixMilli() >= c.RefreshExpires
}

// checkSignIn decides what to say about the sign-in now, and the state after.
// live is Claude's own answer, asked only once the saved end date has passed.
func checkSignIn(c signInCreds, st signInState, now time.Time, live liveAnswer) (signInAlert, signInState) {
	refreshEnd := c.RefreshExpires
	nowMs := now.UnixMilli()
	// Only sure signs count. An access token long past its hour is not one: it is
	// renewed only when Claude runs, and a quiet night can leave it expired. Nor
	// is the end date on its own; past it, Claude has the last word.
	if c.AccessToken != "" && pastEnd(c, now) && live == liveUnknown {
		return signInAlert{}, st // no answer either way: say nothing new
	}
	down := c.AccessToken == "" || (pastEnd(c, now) && live == liveRefused)
	if down {
		if st.Down {
			return signInAlert{}, st
		}
		st.Down = true
		return signInAlert{"Claude is signed out",
			"Sessions and scheduled Claude jobs can't run. Sign in again on the Sessions page."}, st
	}
	st.Down = false
	if refreshEnd > nowMs && refreshEnd-nowMs <= signInWarnAhead.Milliseconds() && st.WarnedFor != refreshEnd {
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
	var asked liveCheck
	tick := func() {
		c, err := readSignIn(container)
		if err != nil {
			// A container that is down or restarting says nothing about the sign-in.
			log.Printf("claude sign-in check: %v", err)
			return
		}
		now := time.Now()
		live := liveUnknown
		if c.AccessToken != "" && pastEnd(c, now) {
			live = asked.answer(c.ExpiresAt, now, func() liveAnswer { return askClaude(container) })
		}
		alert, next := checkSignIn(c, st, now, live)
		if alert.title != "" {
			log.Printf("claude sign-in: %s", alert.title)
			ntfy.SendLink("claude-signin", alert.title, alert.message, "key", "high", signInLink())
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

// liveCheck keeps Claude's last answer: a working one holds for an hour, a
// refusal is asked again after ten minutes, and a changed sign-in (the hourly
// token's end moves whenever it is renewed or replaced) is asked at once.
type liveCheck struct {
	at     time.Time
	marker int64
	last   liveAnswer
}

func (l *liveCheck) answer(marker int64, now time.Time, ask func() liveAnswer) liveAnswer {
	wait := 10 * time.Minute
	if l.last == liveWorks {
		wait = time.Hour
	}
	if l.last != liveUnknown && l.marker == marker && now.Sub(l.at) < wait {
		return l.last
	}
	got := ask()
	if got == liveUnknown {
		return l.last // the check failed; keep what we knew
	}
	if got != l.last {
		log.Printf("claude sign-in: past its saved end, Claude %s",
			map[liveAnswer]string{liveWorks: "still works", liveRefused: "is signed out"}[got])
	}
	l.at, l.marker, l.last = now, marker, got
	return got
}

// claudeRefused is how Claude says it isn't signed in.
var claudeRefused = regexp.MustCompile(`(?i)OAuth session expired|Failed to authenticate|Not logged in|Please run /login|Invalid API key`)

// claudeBin is the claude every session runs (the npm-global one, not /usr/bin's).
const claudeBin = "/home/coder/.npm-global/bin/claude"

// askClaude sends Claude a one-word request to the smallest model, the way a
// session runs: it leaves no session behind, loads no tools, and renews the
// hourly token through Claude's own locked renewal if one is due.
func askClaude(container string) liveAnswer {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, dockerBin(), "exec", "-u", "coder", "-w", "/tmp",
		"-e", "HOME=/home/coder", "-e", "DISABLE_AUTOUPDATER=1", container,
		claudeBin, "-p", "OK", "--model", "haiku", "--no-session-persistence",
		"--tools", "", "--strict-mcp-config", "--setting-sources", "user").CombinedOutput()
	return judgeClaude(out, err)
}

// judgeClaude reads that request's result: it worked, Claude refused the
// sign-in, or it failed for some other reason (timeout, network, usage limit).
func judgeClaude(out []byte, err error) liveAnswer {
	if err == nil {
		return liveWorks
	}
	if claudeRefused.Match(out) {
		return liveRefused
	}
	return liveUnknown
}

func readSignIn(container string) (signInCreds, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, dockerBin(), "exec", container,
		"cat", CredentialsFile).Output()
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
