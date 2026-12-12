package otel

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The controller lets this lookup in without a login only when it carries its own
// header, so a fetch of a link by another server on the VPS cannot read the list.
func TestSessionNamesLookupSendsItsHeader(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Session-Names") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"ok":false,"error":"not signed in"}`)
			return
		}
		fmt.Fprint(w, `{"ok":true,"sessions":[{"title":"Health","session_id":"aaa","bridge_id":"session_01abc"}]}`)
	}))
	defer srv.Close()
	names, _, err := fetchSessionNames(srv.Client(), srv.URL)
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if names["aaa"] != "Health" {
		t.Errorf("got %v, want aaa->Health", names)
	}
}

// A refusal is an error, so the last mapping is kept instead of being read as an empty list.
func TestSessionNamesRefusalIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"ok":false,"error":"not signed in"}`)
	}))
	defer srv.Close()
	if _, _, err := fetchSessionNames(srv.Client(), srv.URL); err == nil {
		t.Error("a 401 was taken as a list")
	}
}
