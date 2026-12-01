package opens

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fresh(t *testing.T) {
	t.Helper()
	Path = filepath.Join(t.TempDir(), "opens.jsonl")
	hourAt, hourN = time.Time{}, 0
	nowFunc = time.Now
	t.Cleanup(func() { nowFunc = time.Now })
}

func post(origin, site, body string) int {
	r := httptest.NewRequest(http.MethodPost, "/api/opens", strings.NewReader(body))
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	if site != "" {
		r.Header.Set("Sec-Fetch-Site", site)
	}
	w := httptest.NewRecorder()
	Handle(w, r)
	return w.Code
}

func TestOnlyOsmosisPagesMaySend(t *testing.T) {
	fresh(t)
	cases := []struct {
		origin, site string
		want         int
	}{
		{"https://orders.example.test", "same-site", 204},
		{"https://health.example.test", "same-origin", 204},
		{"https://example.test", "same-site", 204},
		{"https://evil.example", "cross-site", 403},
		{"https://example.test.evil.example", "cross-site", 403},
		{"https://notexample.test", "cross-site", 403},
		{"http://orders.example.test", "same-site", 403},
		{"https://orders.example.test:8443", "same-site", 403},
		{"null", "cross-site", 403},
		{"", "", 403},
		{"https://orders.example.test", "cross-site", 403},
	}
	for _, c := range cases {
		if got := post(c.origin, c.site, `{"gone":500}`); got != c.want {
			t.Errorf("origin %q site %q: got %d, want %d", c.origin, c.site, got, c.want)
		}
	}
}

func TestKeepsOnlyKnownNumbers(t *testing.T) {
	fresh(t)
	if c := post("https://orders.example.test", "same-site", `{"gone":512.6,"at":300,"name":"x","dns":-4,"load":999999,"secret":"abc","read":"12"}`); c != 204 {
		t.Fatalf("got %d", c)
	}
	b, err := os.ReadFile(Path)
	if err != nil {
		t.Fatal(err)
	}
	var o Open
	if err := json.Unmarshal(b, &o); err != nil {
		t.Fatal(err)
	}
	if o.App != "orders.example.test" || len(o.N) != 2 || o.N["gone"] != 513 || o.N["at"] != 300 {
		t.Fatalf("kept %+v", o)
	}
	if strings.Contains(string(b), "abc") || strings.Contains(string(b), "secret") {
		t.Fatalf("kept something that is not a number: %s", b)
	}
	if fi, _ := os.Stat(Path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("file mode %v", fi.Mode().Perm())
	}
}

func TestRefusesJunk(t *testing.T) {
	fresh(t)
	for _, body := range []string{``, `[]`, `{}`, `{"name":"x"}`, `{"gone":` + strings.Repeat("1", 3000) + `}`, `not json`} {
		if c := post("https://orders.example.test", "same-site", body); c == 204 {
			t.Errorf("took %q", body)
		}
	}
}

func TestHourlyLimit(t *testing.T) {
	fresh(t)
	for i := 0; i < perHour; i++ {
		if c := post("https://cart.example.test", "same-site", `{"gone":400}`); c != 204 {
			t.Fatalf("opening %d: %d", i, c)
		}
	}
	if c := post("https://cart.example.test", "same-site", `{"gone":400}`); c != http.StatusTooManyRequests {
		t.Fatalf("past the limit: %d", c)
	}
	later := time.Now().Add(61 * time.Minute)
	nowFunc = func() time.Time { return later }
	if c := post("https://cart.example.test", "same-site", `{"gone":400}`); c != 204 {
		t.Fatalf("an hour later: %d", c)
	}
}

func TestWeekOldOpeningsGoAndSummary(t *testing.T) {
	fresh(t)
	start := time.Now()
	nowFunc = func() time.Time { return start }
	post("https://orders.example.test", "same-site", `{"gone":9000}`)
	nowFunc = func() time.Time { return start.Add(8 * 24 * time.Hour) }
	for _, g := range []string{"300", "500", "400"} {
		post("https://orders.example.test", "same-site", `{"gone":`+g+`,"kept":1}`)
	}
	post("https://cart.example.test", "same-site", `{"gone":200}`)
	s := Summary()
	if len(s) != 2 || s[0].App != "orders.example.test" || s[0].Count != 3 || s[0].Median["gone"] != 400 || s[0].Median["kept"] != 1 {
		t.Fatalf("summary %+v", s)
	}
	// The other copy of Health sees what this one took: nothing is kept in memory.
	post("https://cart.example.test", "same-site", `{"gone":250}`)
	if s2 := Summary(); len(s2) != 2 || s2[1].Count != 2 {
		t.Fatalf("after a second write %+v", s2)
	}
	b, _ := os.ReadFile(Path)
	if strings.Contains(string(b), "9000") {
		t.Fatalf("a week-old opening is still in the file")
	}
}
