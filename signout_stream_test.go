package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/osama-salman99/vps-health/authz"
)

// The dashboard's live feed, already open, ends once its cookie is signed out: the
// sign-in service is asked about an open feed again and again, not only when it opens.
func TestTheLiveFeedEndsOnceItsCookieIsSignedOut(t *testing.T) {
	const every = 100 * time.Millisecond
	c := cookie("gus")
	var mu sync.Mutex
	signedIn, asked := true, make(chan struct{}, 100)
	me := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		ok := signedIn
		mu.Unlock()
		got, err := r.Cookie(authz.CookieName)
		if !ok || err != nil || got.Value != c.Value {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"user":null,"role":null,"privileges":[]}`)
		} else {
			fmt.Fprint(w, `{"user":"gus","owner":false,"role":"guest","privileges":["health:view"]}`)
		}
		select {
		case asked <- struct{}{}:
		default:
		}
	}))
	defer me.Close()
	defer authz.SetForTestEvery(me.URL+"/api/me", every)()

	srv := httptest.NewServer(newMux(noTelemetry{}))
	defer srv.Close()
	defer srv.CloseClientConnections()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/events", nil)
	req.AddCookie(c)
	type result struct {
		status int
		err    error
	}
	ended := make(chan result, 1)
	go func() {
		// With no reading collected yet the feed sends nothing, so this returns only
		// when the feed ends.
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			ended <- result{err: err}
			return
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		ended <- result{status: resp.StatusCode}
	}()

	// The feed is open once the wall has asked about the cookie and let it in.
	select {
	case <-asked:
	case <-time.After(time.Second):
		t.Fatal("the sign-in service was never asked")
	}
	select {
	case r := <-ended:
		t.Fatalf("the feed ended while still signed in: %+v", r)
	case <-time.After(3 * every):
	}

	mu.Lock()
	signedIn = false
	mu.Unlock()
	select {
	case r := <-ended:
		if r.err != nil || r.status != http.StatusOK {
			t.Fatalf("the feed: %+v, want an opened feed (200) that then ended", r)
		}
	case <-time.After(10 * every):
		t.Fatalf("the feed is still open %v after its cookie was signed out", 10*every)
	}
}
