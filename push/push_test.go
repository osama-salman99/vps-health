package push

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func d(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The worked example in RFC 8291 (section 5 and appendix A), byte for byte.
func TestMatchesTheStandardsOwnExample(t *testing.T) {
	as, err := ecdh.P256().NewPrivateKey(d(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := seal([]byte("When I grow up, I want to be a watermelon"),
		d(t, "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"),
		d(t, "BTBZMqHH6r4Tts7J_aSIgg"), as, d(t, "DGv6ra1nlYgDCS1FRnbzlw"))
	if err != nil {
		t.Fatal(err)
	}
	// The 86-byte header, then the ciphertext, as the RFC prints them.
	want := append(d(t, "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A8"),
		d(t, "8pfeW0KbunFT06SuDKoJH9Ql87S1QUrdirN6GcG7sFz1y1sqLgVi1VhjVkHsUoEsbI_0LpXMuGvnzQ")...)
	if !bytes.Equal(sealed, want) {
		t.Fatalf("sealed message differs from RFC 8291's example")
	}
}

// The phone's side of RFC 8291, written out separately, must read what encrypt sealed.
func TestThePhoneCanReadWhatWasSent(t *testing.T) {
	ua, _ := ecdh.P256().GenerateKey(rand.Reader)
	auth := make([]byte, 16)
	rand.Read(auth)
	msg := []byte(`{"title":"Service Down","body":"orders-app has been down for over 1 minute"}`)
	sealed, err := encrypt(msg, ua.PublicKey().Bytes(), auth)
	if err != nil {
		t.Fatal(err)
	}

	salt, rs, idlen := sealed[:16], sealed[16:20], int(sealed[20])
	if !bytes.Equal(rs, []byte{0, 0, 16, 0}) || idlen != 65 {
		t.Fatalf("bad header")
	}
	asPub, _ := ecdh.P256().NewPublicKey(sealed[21 : 21+idlen])
	shared, _ := ua.ECDH(asPub)
	prk, _ := hkdf.Extract(sha256.New, shared, auth)
	ikm, _ := hkdf.Expand(sha256.New, prk, "WebPush: info\x00"+string(ua.PublicKey().Bytes())+string(asPub.Bytes()), 32)
	prk2, _ := hkdf.Extract(sha256.New, ikm, salt)
	cek, _ := hkdf.Expand(sha256.New, prk2, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Expand(sha256.New, prk2, "Content-Encoding: nonce\x00", 12)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, sealed[21+idlen:], nil)
	if err != nil {
		t.Fatalf("phone could not open it: %v", err)
	}
	if plain[len(plain)-1] != 2 || !bytes.Equal(plain[:len(plain)-1], msg) {
		t.Fatalf("phone read %q", plain)
	}
}

func TestOnlyPushServicesAreStored(t *testing.T) {
	for _, ok := range []string{"https://web.push.apple.com/abc", "https://fcm.googleapis.com/fcm/send/x"} {
		if !IsPushService(ok) {
			t.Errorf("%s should count as a push service", ok)
		}
	}
	for _, bad := range []string{"http://web.push.apple.com/abc", "https://127.0.0.1/x", "https://evilpush.apple.com.example.org/",
		"https://push.apple.com.evil.org/", "https://user@web.push.apple.com/", "not a url", ""} {
		if IsPushService(bad) {
			t.Errorf("%s must not count as a push service", bad)
		}
	}
}

func tempState(t *testing.T) {
	t.Helper()
	old := Path
	Path = filepath.Join(t.TempDir(), "push.json")
	t.Cleanup(func() { Path = old })
}

// The token is a plain ES256 JWT that verifies with the public key the phone signed up with.
func TestTheSignatureIsAPlainJwtSignature(t *testing.T) {
	tempState(t)
	key, err := PublicKey()
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := PublicKey(); again != key || len(key) != 87 {
		t.Fatalf("key should be stable and 87 characters, got %d", len(key))
	}
	if fi, _ := os.Stat(Path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("state file is %v, want 0600", fi.Mode().Perm())
	}
	s, _ := load()
	u, _ := url.Parse("https://web.push.apple.com/abc")
	jwt, err := vapid(s, u)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(jwt, ".")
	var claims map[string]any
	json.Unmarshal(d(t, parts[1]), &claims)
	if claims["aud"] != "https://web.push.apple.com" || claims["sub"] != contact() {
		t.Fatalf("claims %v", claims)
	}
	raw := d(t, key)
	pub := &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(raw[1:33]), Y: new(big.Int).SetBytes(raw[33:])}
	sig := d(t, parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if len(sig) != 64 || !ecdsa.Verify(pub, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("signature does not verify")
	}
}

func TestAPhoneSignsUpOnceAndBadOnesAreRefused(t *testing.T) {
	tempState(t)
	ua, _ := ecdh.P256().GenerateKey(rand.Reader)
	auth := make([]byte, 16)
	rand.Read(auth)
	body := func(endpoint string) string {
		b, _ := json.Marshal(map[string]any{"endpoint": endpoint, "keys": map[string]string{
			"p256dh": base64.RawURLEncoding.EncodeToString(ua.PublicKey().Bytes()), "auth": base64.RawURLEncoding.EncodeToString(auth)}})
		return string(b)
	}
	put := func(b string, site string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("PUT", "/api/push/subscription", strings.NewReader(b))
		if site != "" {
			r.Header.Set("Sec-Fetch-Site", site)
		}
		w := httptest.NewRecorder()
		HandleSubscription(w, r)
		return w
	}
	if w := put(body("https://127.0.0.1/steal"), "same-origin"); w.Code != 400 {
		t.Fatalf("a non-push address got %d", w.Code)
	}
	if w := put(body("https://web.push.apple.com/x"), "same-site"); w.Code != 403 {
		t.Fatalf("a same-site request got %d", w.Code)
	}
	// An older browser that leaves Sec-Fetch-Site out still names the page it came from.
	for _, origin := range []string{"https://evil.example", "null"} {
		r := httptest.NewRequest("PUT", "/api/push/subscription", strings.NewReader(body("https://web.push.apple.com/x")))
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		HandleSubscription(w, r)
		if w.Code != 403 {
			t.Fatalf("a sign-up from Origin %q got %d", origin, w.Code)
		}
	}
	// Stand in for Apple: the first sign-up gets the welcome, the repeat does not.
	client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 201, Body: http.NoBody}, nil
	})}
	t.Cleanup(func() { client = &http.Client{} })
	first := put(body("https://web.push.apple.com/x"), "same-origin")
	second := put(body("https://web.push.apple.com/x"), "same-origin")
	if !strings.Contains(first.Body.String(), `"sent":true`) || !strings.Contains(second.Body.String(), `"sent":false`) {
		t.Fatalf("first %s, second %s", first.Body, second.Body)
	}
	s, _ := load()
	if len(s.Subs) != 1 {
		t.Fatalf("%d phones stored", len(s.Subs))
	}
}

func TestAGonePhoneIsDroppedAndTheInboxSaysNoneTookIt(t *testing.T) {
	tempState(t)
	PublicKey()
	ua, _ := ecdh.P256().GenerateKey(rand.Reader)
	Subscribe(Subscription{Endpoint: "https://web.push.apple.com/old",
		P256dh: base64.RawURLEncoding.EncodeToString(ua.PublicKey().Bytes()), Auth: "BTBZMqHH6r4Tts7J_aSIgg"})
	client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 410, Body: http.NoBody}, nil
	})}
	t.Cleanup(func() { client = &http.Client{} })

	w := httptest.NewRecorder()
	HandleNotify(w, localRequest(`{"title":"Hetzner: better deal","message":"x"}`))
	if w.Code != 503 {
		t.Fatalf("inbox answered %d, want 503 so the script falls back to ntfy", w.Code)
	}
	if s, _ := load(); len(s.Subs) != 0 {
		t.Fatal("a phone the push service no longer knows should be dropped")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// localRequest is a POST to the inbox as the watcher scripts send it: from loopback,
// with only a content type.
func localRequest(body string) *http.Request {
	r := httptest.NewRequest("POST", "http://127.0.0.1:8201/notify", strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:40000"
	r.Header.Set("Content-Type", "application/json")
	return r
}

// The inbox takes alerts from programs on the VPS only, even if a proxy or a wider
// bind ever puts it in reach of anything else.
func TestTheInboxTakesLocalCallersOnly(t *testing.T) {
	tempState(t) // no phones: a local caller gets through to "none took it"
	for name, change := range map[string]func(*http.Request){
		"through a proxy":     func(r *http.Request) { r.Header.Set("X-Forwarded-For", "203.0.113.9") },
		"forwarded":           func(r *http.Request) { r.Header.Set("Forwarded", "for=203.0.113.9") },
		"real ip":             func(r *http.Request) { r.Header.Set("X-Real-IP", "203.0.113.9") },
		"via":                 func(r *http.Request) { r.Header.Set("Via", "1.1 caddy") },
		"from a browser page": func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") },
		"browser fetch":       func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
		"another machine":     func(r *http.Request) { r.RemoteAddr = "203.0.113.9:5000" },
		"the docker bridge":   func(r *http.Request) { r.RemoteAddr = "172.17.0.2:5000" },
		"no address":          func(r *http.Request) { r.RemoteAddr = "" },
	} {
		r := localRequest(`{"title":"t","message":"m"}`)
		change(r)
		w := httptest.NewRecorder()
		HandleNotify(w, r)
		if w.Code != http.StatusForbidden {
			t.Errorf("%s: %d, want 403", name, w.Code)
		}
	}
	for _, addr := range []string{"127.0.0.1:40000", "[::1]:40000"} {
		r := localRequest(`{"title":"t","message":"m"}`)
		r.RemoteAddr = addr
		w := httptest.NewRecorder()
		HandleNotify(w, r)
		if w.Code != http.StatusServiceUnavailable {
			t.Errorf("local caller on %s: %d, want 503 (taken, no phone)", addr, w.Code)
		}
	}
}

// Tapping an alert opens a page on Health or on another example.test app, never
// anywhere else.
func TestAlertLinksStayOnOwnSite(t *testing.T) {
	for raw, want := range map[string]string{
		"":                      "/",
		"/hetzner":              "/hetzner",
		"/config?x=1#y":         "/config?x=1#y",
		"https://example.test/": "https://example.test/",
		"https://home-control.example.test/rooms":     "https://home-control.example.test/rooms",
		"https://a.b.example.test":                    "https://a.b.example.test",
		"//evil.example/":                             "/",
		"/\\evil.example/":                            "/",
		"/\t/evil.example/":                           "/",
		"http://health.example.test/":                 "/",
		"https://evil.example/":                       "/",
		"https://example.test.evil.example/":          "/",
		"https://evilexample.test/":                   "/",
		"https://example.test@evil.example/":          "/",
		"https://user@health.example.test/":           "/",
		"https://health.example.test:8443/":           "/",
		"https://health.example.test:/":               "/",
		"https://Health.example.test/":                "/",
		"https://health..example.test/":               "/",
		"https://-x.example.test/":                    "/",
		"https://health.example.test%2eevil.example/": "/",
		"https://health.example.test\\@evil.example/": "/",
		"https:health.example.test":                   "/",
		"javascript:alert(1)":                         "/",
		"hetzner":                                     "/",
	} {
		if got := notifyLink(raw); got != want {
			t.Errorf("notifyLink(%q) = %q, want %q", raw, got, want)
		}
	}
}
