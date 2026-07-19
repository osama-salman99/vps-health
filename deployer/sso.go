package deployer

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Shared single-sign-on cookie across every *.example.test admin surface. The
// exact wire format is mirrored, byte for byte, in remote-control-server's
// server.py and crawler-core's SsoCookie so a cookie minted by any of them
// validates in all of them:
//
//	value = base64url( "<user>:<exp>:<sig>" )
//	sig   = lowercase-hex HMAC-SHA256( key = admin password hash, msg = "<user>:<exp>" )
//
// The key is the shared bcrypt hash, so changing the password invalidates every
// outstanding cookie (a global logout).
const (
	ssoCookieName = "osmosis_sso"
	ssoDomain     = ".example.test"
	ssoMaxAge     = 90 * 24 * time.Hour
)

func ssoSign(key, payload string) string {
	m := hmac.New(sha256.New, []byte(key))
	m.Write([]byte(payload))
	return hex.EncodeToString(m.Sum(nil))
}

func ssoMint(key, user string, exp int64) string {
	payload := user + ":" + strconv.FormatInt(exp, 10)
	raw := payload + ":" + ssoSign(key, payload)
	return base64.URLEncoding.EncodeToString([]byte(raw))
}

// ssoValid reports whether cookie is a well-signed, unexpired token for `now`.
func ssoValid(key, cookie string, now int64) bool {
	if key == "" || cookie == "" {
		return false
	}
	rawb, err := base64.URLEncoding.DecodeString(cookie)
	if err != nil {
		return false
	}
	raw := string(rawb)
	// Split off the last two ":" fields, matching Python's rsplit(":", 2).
	i2 := strings.LastIndex(raw, ":")
	if i2 < 0 {
		return false
	}
	i1 := strings.LastIndex(raw[:i2], ":")
	if i1 < 0 {
		return false
	}
	payload, sig := raw[:i2], raw[i2+1:] // payload == "<user>:<exp>"
	if subtle.ConstantTimeCompare([]byte(sig), []byte(ssoSign(key, payload))) != 1 {
		return false
	}
	exp, err := strconv.ParseInt(raw[i1+1:i2], 10, 64)
	if err != nil {
		return false
	}
	return exp > now
}

// setSSO issues the shared cookie on the parent domain.
func setSSO(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     ssoCookieName,
		Value:    ssoMint(adminHash, adminUser, time.Now().Add(ssoMaxAge).Unix()),
		Domain:   ssoDomain,
		Path:     "/",
		HttpOnly: true,
		Secure:   isTLS(r),
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Now().Add(ssoMaxAge),
	})
}

// clearSSO expires the shared cookie on the parent domain (global logout).
func clearSSO(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     ssoCookieName,
		Value:    "",
		Domain:   ssoDomain,
		Path:     "/",
		HttpOnly: true,
		Secure:   isTLS(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

// ssoAuthed reports whether the request carries a valid shared SSO cookie.
func ssoAuthed(r *http.Request) bool {
	c, err := r.Cookie(ssoCookieName)
	if err != nil {
		return false
	}
	return ssoValid(adminHash, c.Value, time.Now().Unix())
}
