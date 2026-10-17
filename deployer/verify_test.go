package deployer

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestVerifyNoticesAHealthyServiceWithinHalfASecond(t *testing.T) {
	old := unitActive
	unitActive = func(string) string { return "active" }
	defer func() { unitActive = old }()

	// The app answers its health URL 1 s after the restart, like a fast JVM.
	up := time.Now().Add(time.Second)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if time.Now().Before(up) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer srv.Close()

	start := time.Now()
	if err := verify(Service{Name: "app", Unit: "app.service", HealthURL: srv.URL}, "v1-x"); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 1700*time.Millisecond {
		t.Fatalf("healthy after 1 s but the deploy only noticed after %s", took)
	}

	// No health URL: systemd's "active" alone is not believed for the first 3 s.
	start = time.Now()
	if err := verify(Service{Name: "bare", Unit: "bare.service"}, "v1-x"); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took < unitSettle {
		t.Fatalf("a service with no health check counted as started after only %s", took)
	}
}
