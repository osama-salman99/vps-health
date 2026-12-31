// Package push sends Health's alerts straight to the Health home-screen app on
// the phone, with standard Web Push and nothing but the standard library.
//
// Each notification is encrypted for the phone it goes to (RFC 8291, so Apple's
// push service only ever carries ciphertext) and signed with Health's own key
// (VAPID, RFC 8292), which is made on first use and kept in push.json next to
// deploy-config.json, together with the phones that signed up. The ntfy package
// tries this first and only falls back to ntfy when no phone took the alert.
// It is the same scheme Care uses (care's help/WebPush.java).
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
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/osama-salman99/vps-health/site"
)

// Path is the state file: the signing key and the signed-up phones. A var so a
// test can point it at a temp dir. It holds a private key, hence 0600.
var Path = site.Data("push.json")

// contact() is the VAPID "sub": who the push services can reach about this sender.
func contact() string { return site.URL("health", "") }

// Only real push services are ever called, so a stored "subscription" can't turn
// Health into a way to make requests to anything else (Apple, Google, Mozilla, Microsoft).
var pushHosts = []string{".push.apple.com", ".googleapis.com", ".mozilla.com", ".notify.windows.com"}

// Subscription is one phone's sign-up, exactly as the browser hands it over.
type Subscription struct {
	Endpoint string `json:"endpoint"`
	P256dh   string `json:"p256dh"`
	Auth     string `json:"auth"`
}

type state struct {
	Private string         `json:"private"` // PKCS#8, base64url
	Public  string         `json:"public"`  // raw 65-byte point, base64url
	Subs    []Subscription `json:"subs"`
}

var (
	mu     sync.Mutex
	client = &http.Client{Timeout: 10 * time.Second}
)

func load() (state, error) {
	var s state
	data, err := os.ReadFile(Path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(data, &s)
}

// save writes atomically (temp file + rename), like deploy-config.json, so a
// crash mid-write can't lose the key and every phone with it.
func save(s state) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := Path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, Path)
}

// PublicKey returns the key the phone needs to sign up, making the pair on first use.
func PublicKey() (string, error) {
	mu.Lock()
	defer mu.Unlock()
	s, err := load()
	if err != nil {
		return "", err
	}
	if s.Public != "" {
		return s.Public, nil
	}
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", err
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return "", err
	}
	pub, err := priv.PublicKey.Bytes()
	if err != nil {
		return "", err
	}
	s.Private = b64(der)
	s.Public = b64(pub)
	if err := save(s); err != nil {
		return "", err
	}
	return s.Public, nil
}

// IsPushService says whether endpoint is an https address on a real push service.
func IsPushService(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, h := range pushHosts {
		if strings.HasSuffix(host, h) {
			return true
		}
	}
	return false
}

// Subscribe stores a phone's sign-up. changed is true for a new phone, or one
// whose keys changed, which is when it gets the "Notifications are on" message.
func Subscribe(sub Subscription) (changed bool, err error) {
	mu.Lock()
	defer mu.Unlock()
	s, err := load()
	if err != nil {
		return false, err
	}
	for i, old := range s.Subs {
		if old.Endpoint == sub.Endpoint {
			if old == sub {
				return false, nil
			}
			s.Subs[i] = sub
			return true, save(s)
		}
	}
	s.Subs = append(s.Subs, sub)
	return true, save(s)
}

// Send sends a notification to every signed-up phone and says whether any push
// service took it. A phone the push service no longer knows (404/410) is dropped.
// Never fails loudly: an alert path must not break because of a phone.
func Send(title, body, link string) bool {
	mu.Lock()
	s, err := load()
	mu.Unlock()
	if err != nil {
		log.Printf("push: reading %s: %v", Path, err)
		return false
	}
	if len(s.Subs) == 0 {
		return false
	}
	sent := false
	for _, sub := range s.Subs {
		if sendTo(s, sub, title, body, link) {
			sent = true
		}
	}
	return sent
}

// sendTo sends one notification to one phone.
func sendTo(s state, sub Subscription, title, body, link string) bool {
	payload, _ := json.Marshal(map[string]string{"title": title, "body": body, "url": link})
	ua, err1 := unb64(sub.P256dh)
	auth, err2 := unb64(sub.Auth)
	if err1 != nil || err2 != nil || !IsPushService(sub.Endpoint) {
		return false
	}
	sealed, err := encrypt(payload, ua, auth)
	if err != nil {
		log.Printf("push: encrypting: %v", err)
		return false
	}
	u, _ := url.Parse(sub.Endpoint)
	jwt, err := vapid(s, u)
	if err != nil {
		log.Printf("push: signing: %v", err)
		return false
	}
	req, err := http.NewRequest("POST", sub.Endpoint, bytes.NewReader(sealed))
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "vapid t="+jwt+", k="+s.Public)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", "86400")
	req.Header.Set("Urgency", "normal")
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("push: sending to %s: %v", u.Host, err)
		return false
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		forget(sub.Endpoint)
		log.Printf("push: %s no longer knows a phone; dropped it", u.Host)
		return false
	}
	if resp.StatusCode/100 != 2 {
		log.Printf("push: %s answered %d", u.Host, resp.StatusCode)
		return false
	}
	return true
}

func forget(endpoint string) {
	mu.Lock()
	defer mu.Unlock()
	s, err := load()
	if err != nil {
		return
	}
	kept := s.Subs[:0]
	for _, sub := range s.Subs {
		if sub.Endpoint != endpoint {
			kept = append(kept, sub)
		}
	}
	s.Subs = kept
	_ = save(s)
}

// vapid is the signed token that tells the push service the message is from us:
// a plain ES256 JWT for this push service, valid 12 hours.
func vapid(s state, u *url.URL) (string, error) {
	der, err := unb64(s.Private)
	if err != nil {
		return "", err
	}
	k, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return "", err
	}
	priv, ok := k.(*ecdsa.PrivateKey)
	if !ok {
		return "", errors.New("signing key is not an EC key")
	}
	claims, _ := json.Marshal(map[string]any{
		"aud": u.Scheme + "://" + u.Host,
		"exp": time.Now().Add(12 * time.Hour).Unix(),
		"sub": contact(),
	})
	signing := b64([]byte(`{"typ":"JWT","alg":"ES256"}`)) + "." + b64(claims)
	digest := sha256.Sum256([]byte(signing))
	r, sv, err := ecdsa.Sign(rand.Reader, priv, digest[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	sv.FillBytes(sig[32:])
	return signing + "." + b64(sig), nil
}

// encrypt seals plaintext for one phone with a fresh key pair and salt.
func encrypt(plaintext, uaPublic, authSecret []byte) ([]byte, error) {
	as, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	return seal(plaintext, uaPublic, authSecret, as, salt)
}

// seal is RFC 8291's aes128gcm message encryption, with the sender's key and salt
// passed in so a test can check it against the RFC's own example.
func seal(plaintext, uaPublic, authSecret []byte, as *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	ua, err := ecdh.P256().NewPublicKey(uaPublic)
	if err != nil {
		return nil, fmt.Errorf("phone key: %w", err)
	}
	shared, err := as.ECDH(ua)
	if err != nil {
		return nil, err
	}
	asPublic := as.PublicKey().Bytes()
	info := "WebPush: info\x00" + string(uaPublic) + string(asPublic)
	prk, err := hkdf.Extract(sha256.New, shared, authSecret)
	if err != nil {
		return nil, err
	}
	ikm, err := hkdf.Expand(sha256.New, prk, info, 32)
	if err != nil {
		return nil, err
	}
	prk2, err := hkdf.Extract(sha256.New, ikm, salt)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Expand(sha256.New, prk2, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Expand(sha256.New, prk2, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	// One record, so the padding delimiter is 0x02 (last record).
	sealed := gcm.Seal(nil, nonce, append(append([]byte{}, plaintext...), 2), nil)

	out := make([]byte, 0, 16+4+1+len(asPublic)+len(sealed))
	out = append(out, salt...)
	out = binary.BigEndian.AppendUint32(out, 4096)
	out = append(out, byte(len(asPublic)))
	out = append(out, asPublic...)
	return append(out, sealed...), nil
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// unb64 accepts base64url with or without padding, as browsers differ.
func unb64(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}
