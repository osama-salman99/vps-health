package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/osama-salman99/vps-health/canary"
	"github.com/osama-salman99/vps-health/collector"
	"github.com/osama-salman99/vps-health/deployer"
	"github.com/osama-salman99/vps-health/otel"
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

	// Ingest Claude Code's own OpenTelemetry: the sessions run inside the Coder
	// container and export to the host across the docker bridge, so this listener
	// sits on the bridge gateway (ufw only lets the docker subnet reach the port),
	// separate from the loopback-only dashboard.
	telemetry := otel.NewStore()
	go startOTLP(telemetry)

	// Probe the account's real rate-limit quota (utilization + reset per window)
	// by reading the current OAuth token out of the Coder container read-only and
	// making a 1-token request just to harvest the anthropic-ratelimit-unified-*
	// headers. Read-only on purpose: refreshing would rotate the token and log the
	// running Claude Code out.
	container := os.Getenv("CODER_CONTAINER")
	if container == "" {
		container = "workspace-container"
	}
	go telemetry.RunLimits(container, 5*time.Minute)

	// Watch the portal APIs' published OpenAPI specs and page on a contract change
	// (e.g. a newly-required parameter) before it breaks a live application.
	go canary.Run()

	mux := http.NewServeMux()
	// The whole dashboard is gated now (the catch-all "/" and the live feed);
	// only the login page, static assets, and the GitHub webhook stay public.
	mux.HandleFunc("/", deployer.RequireAuth(serveIndex))
	mux.HandleFunc("/favicon.svg", serveFavicon)
	mux.HandleFunc("/favicon.png", serveStaticFile("static/favicon.png", "image/png"))
	mux.HandleFunc("/apple-touch-icon.png", serveStaticFile("static/apple-touch-icon.png", "image/png"))
	mux.HandleFunc("/icons/", serveIcon)
	mux.HandleFunc("/events", deployer.RequireAuth(serveSSE))

	// GitHub calls this; it authenticates with an HMAC signature, not a session.
	mux.HandleFunc("/hooks/github", deployer.HandleWebhook)

	// No local login — /logout clears the shared cookie and returns to auth.example.test.
	mux.HandleFunc("/logout", deployer.HandleLogout)

	// The Claude Code telemetry page and its data feed — same SSO wall as the rest.
	mux.HandleFunc("/claude", deployer.RequireAuth(serveStaticFile("static/claude.html", "text/html; charset=utf-8")))
	mux.HandleFunc("/api/claude", deployer.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(telemetry.Snapshot())
	}))

	// Config tab and its API — require a signed-in session.
	mux.HandleFunc("/config", deployer.RequireAuth(serveStaticFile("static/config.html", "text/html; charset=utf-8")))
	mux.HandleFunc("/api/config", deployer.RequireAuth(deployer.HandleConfig))
	mux.HandleFunc("/api/status", deployer.RequireAuth(deployer.HandleStatus))
	mux.HandleFunc("/api/redeploy/", deployer.RequireAuth(deployer.HandleRedeploy))

	// QA-reports dashboard: the autonomous QA agent's shift reports + metrics,
	// fetched from the qa-reports repo. Linked from the header on the main page.
	mux.HandleFunc("/cleanup", deployer.RequireAuth(serveStaticFile("static/cleanup.html", "text/html; charset=utf-8")))
	mux.HandleFunc("/cleanup/report", deployer.RequireAuth(serveStaticFile("static/report.html", "text/html; charset=utf-8")))
	mux.HandleFunc("/api/qa-reports", deployer.RequireAuth(handleQAReports))

	// Bind loopback only: Caddy reverse-proxies health.example.test to
	// 127.0.0.1:8200 and the GitHub webhook arrives through Caddy too, so the
	// service never needs a public interface. ufw already blocks the port; this
	// makes the bind match that intent.
	log.Println("vps-health listening on 127.0.0.1:8200")
	log.Fatal(http.ListenAndServe("127.0.0.1:8200", mux))
}

// startOTLP serves the OTLP/HTTP receiver on the docker bridge gateway so
// sessions inside the workspace container can reach it; ufw restricts the port
// to the docker subnet. A bind failure is logged, not fatal — the dashboard
// must keep serving even if telemetry ingest cannot come up.
func startOTLP(store *otel.Store) {
	const addr = "172.17.0.1:4318"
	log.Printf("otel ingest listening on %s", addr)
	srv := &http.Server{Addr: addr, Handler: store.Handler()}
	if err := srv.ListenAndServe(); err != nil {
		log.Printf("otel ingest stopped: %v", err)
	}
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

// serveIcon hands out a service's icon. The icons are embedded rather than
// fetched from each service, because the dashboard has to draw a service most
// clearly at the moment that service is down — which is exactly when its own
// favicon would fail to load.
func serveIcon(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/icons/")
	// The name comes off the wire, so it does not get to pick a path.
	if name == "" || !iconName.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	data, err := staticFS.ReadFile("static/icons/" + name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Write(data)
}

var iconName = regexp.MustCompile(`^[a-z0-9-]+\.svg$`)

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
