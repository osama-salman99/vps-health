package deployer

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
)

// Admin credentials come from the systemd drop-in, never from the config file.
var (
	adminUser = os.Getenv("HEALTH_ADMIN_USER")
	adminPass = os.Getenv("HEALTH_ADMIN_PASSWORD")
)

// BasicAuth guards the config tab and its API. If no credentials are configured
// the routes are refused outright rather than left open.
func BasicAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if adminUser == "" || adminPass == "" {
			http.Error(w, "admin credentials not configured on this server", http.StatusServiceUnavailable)
			return
		}
		u, p, ok := r.BasicAuth()
		userOK := subtle.ConstantTimeCompare([]byte(u), []byte(adminUser)) == 1
		passOK := subtle.ConstantTimeCompare([]byte(p), []byte(adminPass)) == 1
		if !ok || !userOK || !passOK {
			w.Header().Set("WWW-Authenticate", `Basic realm="vps-health config"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

// HandleConfig serves GET (read) and PUT (replace) of the deployer config.
func HandleConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(Get())

	case http.MethodPut:
		var c Config
		if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
			http.Error(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
			return
		}
		if err := Put(c); err != nil {
			http.Error(w, "save failed: "+err.Error(), http.StatusInternalServerError)
			return
		}
		log.Printf("deployer: config updated (%d services)", len(c.Services))
		w.WriteHeader(http.StatusNoContent)

	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// HandleStatus reports what is currently deployed for each service.
func HandleStatus(w http.ResponseWriter, r *http.Request) {
	type row struct {
		Name    string `json:"name"`
		Repo    string `json:"repo"`
		Tag     string `json:"tag"`
		Enabled bool   `json:"enabled"`
	}
	out := []row{}
	for _, s := range Get().Services {
		out = append(out, row{Name: s.Name, Repo: s.Repo, Tag: deployedTag(s), Enabled: s.Enabled})
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

// HandleRedeploy forces a service to the latest release, ignoring the recorded tag.
func HandleRedeploy(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/api/redeploy/")
	for _, s := range Get().Services {
		if s.Name == name {
			go func(s Service) {
				if err := Deploy(s, ""); err != nil {
					log.Printf("deployer: manual redeploy of %s failed: %v", s.Name, err)
				}
			}(s)
			w.WriteHeader(http.StatusAccepted)
			fmt.Fprintf(w, "redeploying %s", name)
			return
		}
	}
	http.Error(w, "unknown service", http.StatusNotFound)
}

// releasePayload is the slice of the GitHub webhook body we care about.
type releasePayload struct {
	Action  string `json:"action"`
	Release struct {
		TagName string `json:"tag_name"`
	} `json:"release"`
	Repository struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
}

// HandleWebhook receives GitHub `release` events and deploys the new tag.
func HandleWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		http.Error(w, "cannot read body", http.StatusBadRequest)
		return
	}

	secret := Get().WebhookSecret
	if secret == "" {
		http.Error(w, "webhook secret not configured", http.StatusServiceUnavailable)
		return
	}
	if !validSignature(body, r.Header.Get("X-Hub-Signature-256"), secret) {
		log.Printf("deployer: webhook rejected (bad signature) from %s", r.RemoteAddr)
		http.Error(w, "bad signature", http.StatusUnauthorized)
		return
	}

	// GitHub pings the endpoint once when the webhook is created.
	if r.Header.Get("X-GitHub-Event") == "ping" {
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "pong")
		return
	}
	if r.Header.Get("X-GitHub-Event") != "release" {
		w.WriteHeader(http.StatusOK)
		return
	}

	var p releasePayload
	if err := json.Unmarshal(body, &p); err != nil {
		http.Error(w, "invalid payload", http.StatusBadRequest)
		return
	}
	if p.Action != "published" {
		w.WriteHeader(http.StatusOK)
		return
	}

	svc, ok := findByRepo(p.Repository.FullName)
	if !ok {
		log.Printf("deployer: webhook for unknown repo %s", p.Repository.FullName)
		http.Error(w, "unknown repo", http.StatusNotFound)
		return
	}
	if !svc.Enabled {
		log.Printf("deployer: %s is disabled, ignoring release %s", svc.Name, p.Release.TagName)
		w.WriteHeader(http.StatusOK)
		return
	}

	// Answer GitHub immediately; deploying can take a while (and may restart us).
	w.WriteHeader(http.StatusAccepted)
	fmt.Fprintf(w, "deploying %s %s", svc.Name, p.Release.TagName)

	go func(s Service, tag string) {
		if err := Deploy(s, tag); err != nil {
			log.Printf("deployer: %s %s failed: %v", s.Name, tag, err)
		}
	}(svc, p.Release.TagName)
}

func validSignature(body []byte, header, secret string) bool {
	const prefix = "sha256="
	if !strings.HasPrefix(header, prefix) {
		return false
	}
	want, err := hex.DecodeString(strings.TrimPrefix(header, prefix))
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(mac.Sum(nil), want)
}
