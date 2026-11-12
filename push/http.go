package push

import (
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/osama-salman99/vps-health/deployer"
)

// HandleKey serves the public key a phone signs up with (behind the login).
func HandleKey(w http.ResponseWriter, r *http.Request) {
	key, err := PublicKey()
	if err != nil {
		log.Printf("push: making the key: %v", err)
		http.Error(w, "no key", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"key": key})
}

// HandleSubscription stores the phone's sign-up (behind the login). A new or
// changed one gets a first notification at once, which also proves delivery.
func HandleSubscription(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		http.Error(w, "use PUT", http.StatusMethodNotAllowed)
		return
	}
	// The deployer's rule: only the page itself may sign a phone up (a foreign or "null"
	// Origin is refused too, for browsers that leave Sec-Fetch-Site out).
	if !deployer.SameOriginOnly(w, r) {
		return
	}
	var in struct {
		Endpoint string `json:"endpoint"`
		Keys     struct {
			P256dh string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&in); err != nil {
		http.Error(w, "That is not a phone's push subscription.", http.StatusBadRequest)
		return
	}
	sub := Subscription{Endpoint: in.Endpoint, P256dh: in.Keys.P256dh, Auth: in.Keys.Auth}
	ua, err1 := unb64(sub.P256dh)
	auth, err2 := unb64(sub.Auth)
	if !IsPushService(sub.Endpoint) || len(sub.Endpoint) > 1000 || err1 != nil || len(ua) != 65 || err2 != nil || len(auth) != 16 {
		http.Error(w, "That is not a phone's push subscription.", http.StatusBadRequest)
		return
	}
	if _, err := PublicKey(); err != nil {
		http.Error(w, "no key", http.StatusInternalServerError)
		return
	}
	changed, err := Subscribe(sub)
	if err != nil {
		log.Printf("push: saving a phone: %v", err)
		http.Error(w, "could not save", http.StatusInternalServerError)
		return
	}
	sent := false
	if changed {
		mu.Lock()
		s, err := load()
		mu.Unlock()
		if err == nil {
			sent = sendTo(s, sub, "Health", "Notifications are on.", "/")
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"subscribed": true, "sent": sent})
}

// HandleNotify is the local inbox for the host's watcher scripts (the Hetzner deal
// watcher, the deployer watcher), so their alerts reach the phone the same way.
// It is only ever served on a loopback port Caddy does not proxy, so nothing
// outside the VPS can reach it, and it refuses anything that did not come straight
// from the VPS in case that ever changes. 200 = a phone took it; 503 = none did,
// and the script falls back to ntfy.
func HandleNotify(w http.ResponseWriter, r *http.Request) {
	if !fromThisHost(r) {
		http.Error(w, "local callers only", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "use POST", http.StatusMethodNotAllowed)
		return
	}
	var in struct {
		Title   string `json:"title"`
		Message string `json:"message"`
		URL     string `json:"url"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&in); err != nil || in.Title == "" {
		http.Error(w, "need a title", http.StatusBadRequest)
		return
	}
	if !Send(in.Title, in.Message, notifyLink(in.URL)) {
		writeJSON(w, http.StatusServiceUnavailable, map[string]bool{"sent": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"sent": true})
}

// notifyLink is where tapping the alert goes: a path on Health, or an https address on
// example.test or one of its subdomains (another app's page). Anything else opens
// Health's Overview, so an alert can never send the phone somewhere else.
func notifyLink(raw string) string {
	for _, c := range raw {
		// A browser reads "\" as "/" and drops tabs and newlines, which would turn
		// "/\evil.example" into another site.
		if c == '\\' || c <= ' ' || c == 0x7f {
			return "/"
		}
	}
	if strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//") {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Opaque != "" || u.User != nil || u.Port() != "" || !osmosisHost(u.Host) {
		return "/"
	}
	return raw
}

// osmosisHost reports whether host is example.test or a name under it, spelled plainly.
func osmosisHost(host string) bool {
	if host != "example.test" && !strings.HasSuffix(host, ".example.test") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

// fromThisHost reports whether r came straight from a program on the VPS: from a
// loopback address, carrying none of the headers a proxy or a browser adds. The
// watcher scripts send none of them.
func fromThisHost(r *http.Request) bool {
	for _, h := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-Ip", "Via", "Origin", "Sec-Fetch-Site"} {
		if _, ok := r.Header[h]; ok {
			return false
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}
