package rootjobs

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func helper(t *testing.T, jobs map[string]Job) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "h.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close(); note(true) })
	go Serve(ln, jobs)
	t.Setenv("HEALTH_HELPER", path)
	return path
}

func TestAJobsResultAndItsErrorComeBack(t *testing.T) {
	helper(t, map[string]Job{
		"size":    func(string) (any, error) { return map[string]int{"bytes": 42}, nil },
		"restart": func(unit string) (any, error) { return nil, errors.New(unit + " is not down") },
		"broken":  func(string) (any, error) { panic("secret detail") },
	})
	var got struct{ Bytes int }
	if err := Call("size", "", time.Second, &got); err != nil || got.Bytes != 42 {
		t.Fatalf("size: %v %v", got, err)
	}
	if err := Call("restart", "x.service", time.Second, nil); err == nil || err.Error() != "x.service is not down" {
		t.Fatalf("restart: %v", err)
	}
	if err := Call("broken", "", time.Second, nil); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("a crash in a job: %v", err)
	}
	if err := Call("sh", "", time.Second, nil); err == nil || err.Error() != "no such job" {
		t.Fatalf("an unknown job: %v", err)
	}
	if Away() != 0 {
		t.Fatal("a refused job counted as no answer")
	}
}

// A request holds a job and a unit; anything more, or anything long, gets no answer at all.
func TestOnlyAJobAndAUnitAreRead(t *testing.T) {
	ran := make(chan string, 8)
	path := helper(t, map[string]Job{"size": func(string) (any, error) { ran <- "size"; return 1, nil }})
	for _, raw := range []string{
		`{"job":"size","path":"/etc/shadow"}`,
		`{"job":"size","unit":"` + strings.Repeat("a", 5000) + `"}`,
		"GET / HTTP/1.1\r\n\r\n",
	} {
		c, err := net.Dial("unix", path)
		if err != nil {
			t.Fatal(err)
		}
		c.SetDeadline(time.Now().Add(2 * time.Second))
		io.WriteString(c, raw)
		c.(*net.UnixConn).CloseWrite()
		var r reply
		if err := json.NewDecoder(c).Decode(&r); err == nil {
			t.Errorf("%.40q was answered: %+v", raw, r)
		}
		c.Close()
	}
	if len(ran) != 0 {
		t.Error("a malformed request ran a job")
	}
}

func TestAwayCountsFromTheFirstMissedAnswer(t *testing.T) {
	t.Cleanup(func() { note(true) })
	t.Setenv("HEALTH_HELPER", filepath.Join(t.TempDir(), "nobody.sock"))
	if err := Call("size", "", time.Second, nil); err == nil {
		t.Fatal("no helper, no error")
	}
	first := Away()
	time.Sleep(20 * time.Millisecond)
	Call("size", "", time.Second, nil)
	if a := Away(); first <= 0 || a < 20*time.Millisecond {
		t.Fatalf("away %v, then %v", first, a)
	}
}
