package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/osama-salman99/vps-health/collector"
	"github.com/osama-salman99/vps-health/deployer"
	"github.com/osama-salman99/vps-health/watchdog"
)

//go:embed static
var staticFS embed.FS

func main() {
	// Load first: the collector reads the deployer's service list, so an empty
	// config here would mean a dashboard with no services on it.
	deployer.Load()

	// The build-failure watchdog is a systemd unit, so the config toggle only
	// means anything if something reconciles it — at boot, and on every save.
	deployer.OnSave = func(c deployer.Config) { watchdog.SetBuildWatchdog(c.WatchdogEnabled) }
	go watchdog.SetBuildWatchdog(deployer.Get().WatchdogEnabled)

	go collector.Run()
	go watchdog.Run()
	go deployer.Poll()

	mux := http.NewServeMux()
	mux.HandleFunc("/", serveIndex)
	mux.HandleFunc("/favicon.svg", serveFavicon)
	mux.HandleFunc("/favicon.png", serveStaticFile("static/favicon.png", "image/png"))
	mux.HandleFunc("/apple-touch-icon.png", serveStaticFile("static/apple-touch-icon.png", "image/png"))
	mux.HandleFunc("/events", serveSSE)

	// GitHub calls this; it authenticates with an HMAC signature, not a session.
	mux.HandleFunc("/hooks/github", deployer.HandleWebhook)

	// Sign-in form + session cookie (same shape as the crawlers' login).
	mux.HandleFunc("/login", deployer.HandleLogin(serveStaticFile("static/login.html", "text/html; charset=utf-8")))
	mux.HandleFunc("/logout", deployer.HandleLogout)

	// Config tab and its API — require a signed-in session.
	mux.HandleFunc("/config", deployer.RequireAuth(serveStaticFile("static/config.html", "text/html; charset=utf-8")))
	mux.HandleFunc("/api/config", deployer.RequireAuth(deployer.HandleConfig))
	mux.HandleFunc("/api/status", deployer.RequireAuth(deployer.HandleStatus))
	mux.HandleFunc("/api/redeploy/", deployer.RequireAuth(deployer.HandleRedeploy))

	log.Println("vps-health listening on :8200")
	log.Fatal(http.ListenAndServe(":8200", mux))
}

func serveIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		serve404(w)
		return
	}
	data, err := staticFS.ReadFile("static/index.html")
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(data)
}

func serve404(w http.ResponseWriter) {
	data, err := staticFS.ReadFile("static/404.html")
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	w.Write(data)
}

func serveFavicon(w http.ResponseWriter, r *http.Request) {
	data, err := staticFS.ReadFile("static/favicon.svg")
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Write(data)
}

func serveStaticFile(path, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := staticFS.ReadFile(path)
		if err != nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", contentType)
		w.Write(data)
	}
}

func serveSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			snap, ok := collector.Latest()
			if !ok {
				continue
			}
			data, err := json.Marshal(snap)
			if err != nil {
				continue
			}
			fmt.Fprintf(w, "data: %s\n\n", data)
			flusher.Flush()
		}
	}
}
