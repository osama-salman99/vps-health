package deployer

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"log"
	"net/http"
	"os"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// Admin credentials come from the systemd environment, never from the config
// file. The password is a BCrypt hash — the shared osmosis credential every
// service uses, sourced once from /root/.secrets/admin-auth.env. ADMIN_* is the
// single source of truth; HEALTH_ADMIN_* stays as a fallback so a missing shared
// var can never lock the config page out.
var (
	adminUser = firstNonEmpty(os.Getenv("ADMIN_USERNAME"), os.Getenv("HEALTH_ADMIN_USER"))
	adminHash = firstNonEmpty(os.Getenv("ADMIN_PASSWORD_HASH"), os.Getenv("HEALTH_ADMIN_PASSWORD_HASH"))
	// Dedicated SSO cookie signing key — random, never the password hash (see sso.go).
	ssoKey = os.Getenv("SSO_SIGNING_KEY")
)

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// checkPassword compares a submitted password against the configured BCrypt hash.
func checkPassword(p string) bool {
	return bcrypt.CompareHashAndPassword([]byte(adminHash), []byte(p)) == nil
}

const (
	sessionCookie = "vpshealth_session"
	sessionTTL    = 12 * time.Hour
)

var (
	sessMu   sync.Mutex
	sessions = map[string]time.Time{} // token -> expiry
)

func newSession() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	tok := hex.EncodeToString(b)

	sessMu.Lock()
	defer sessMu.Unlock()
	// Opportunistically drop anything expired so the map cannot grow forever.
	now := time.Now()
	for t, exp := range sessions {
		if now.After(exp) {
			delete(sessions, t)
		}
	}
	sessions[tok] = now.Add(sessionTTL)
	return tok, nil
}

func validSession(tok string) bool {
	if tok == "" {
		return false
	}
	sessMu.Lock()
	defer sessMu.Unlock()
	exp, ok := sessions[tok]
	if !ok {
		return false
	}
	if time.Now().After(exp) {
		delete(sessions, tok)
		return false
	}
	return true
}

func dropSession(tok string) {
	sessMu.Lock()
	defer sessMu.Unlock()
	delete(sessions, tok)
}

func authenticated(r *http.Request) bool {
	// A shared osmosis_sso cookie from any admin surface signs you in here too.
	if ssoAuthed(r) {
		return true
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	return validSession(c.Value)
}

// isTLS reports whether the original client request was HTTPS. Caddy terminates
// TLS and forwards over plain HTTP, so trust its header.
func isTLS(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

// RequireAuth gates a handler behind a valid session. Browsers get redirected to
// the login page; API calls get a clean 401 instead of an HTML redirect.
func RequireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if adminUser == "" || adminHash == "" {
			http.Error(w, "admin credentials are not configured on this server", http.StatusServiceUnavailable)
			return
		}
		if authenticated(r) {
			next(w, r)
			return
		}
		if isAPI(r) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		http.Redirect(w, r, "/login", http.StatusSeeOther)
	}
}

func isAPI(r *http.Request) bool {
	return len(r.URL.Path) >= 5 && r.URL.Path[:5] == "/api/"
}

// HandleLogin serves the sign-in form and processes it.
func HandleLogin(page http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			if authenticated(r) {
				http.Redirect(w, r, "/config", http.StatusSeeOther)
				return
			}
			page(w, r)

		case http.MethodPost:
			if err := r.ParseForm(); err != nil {
				http.Redirect(w, r, "/login?error=1", http.StatusSeeOther)
				return
			}
			u := r.PostFormValue("username")
			p := r.PostFormValue("password")

			userOK := subtle.ConstantTimeCompare([]byte(u), []byte(adminUser)) == 1
			passOK := checkPassword(p)
			if !userOK || !passOK {
				log.Printf("auth: failed sign-in for %q from %s", u, r.RemoteAddr)
				http.Redirect(w, r, "/login?error=1", http.StatusSeeOther)
				return
			}

			tok, err := newSession()
			if err != nil {
				http.Error(w, "could not start a session", http.StatusInternalServerError)
				return
			}
			http.SetCookie(w, &http.Cookie{
				Name:     sessionCookie,
				Value:    tok,
				Path:     "/",
				HttpOnly: true,
				Secure:   isTLS(r),
				SameSite: http.SameSiteLaxMode,
				Expires:  time.Now().Add(sessionTTL),
			})
			setSSO(w, r) // also sign in every other *.example.test admin surface
			log.Printf("auth: signed in from %s", r.RemoteAddr)
			http.Redirect(w, r, "/config", http.StatusSeeOther)

		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}
}

// HandleLogout clears the session and returns to the sign-in page.
func HandleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		dropSession(c.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   isTLS(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
	clearSSO(w, r) // log out of every other *.example.test admin surface too
	http.Redirect(w, r, "/login?logout=1", http.StatusSeeOther)
}
