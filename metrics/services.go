package metrics

import (
	"context"
	"net/http"
	"os/exec"
	"strings"
	"time"
)

type ServiceStatus struct {
	Name    string `json:"name"`
	Unit    string `json:"unit"`
	Active  bool   `json:"active"`
	State   string `json:"state"`
	HTTPOk  bool   `json:"http_ok"`
	HTTPURL string `json:"http_url"`
}

var trackedServices = []struct {
	name    string
	unit    string
	httpURL string
}{
	{"feed-a-crawler", "feed-a-crawler.service", "http://localhost:8080/"},
	{"feed-b-crawler", "feed-b-crawler.service", "http://localhost:8100/"},
	{"feed-c-crawler", "feed-c-crawler.service", "http://localhost:8120/"},
	{"coder", "coder.service", "http://localhost:3000/"},
}

func ReadServiceStatuses() []ServiceStatus {
	out := make([]ServiceStatus, 0, len(trackedServices))
	for _, svc := range trackedServices {
		state := systemctlState(svc.unit)
		out = append(out, ServiceStatus{
			Name:    svc.name,
			Unit:    svc.unit,
			Active:  state == "active",
			State:   state,
			HTTPOk:  checkHTTP(svc.httpURL),
			HTTPURL: svc.httpURL,
		})
	}
	return out
}

func systemctlState(unit string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, "systemctl", "is-active", unit).Output()
	state := strings.TrimSpace(string(out))
	if state == "" {
		return "unknown"
	}
	return state
}

func checkHTTP(url string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}
