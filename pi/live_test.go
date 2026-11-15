package pi

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestLiveRunsOnlyWhilePagesAreOpen(t *testing.T) {
	started, stopped := make(chan struct{}, 4), make(chan struct{}, 4)
	liveStreamer = func(ctx context.Context, emit func([]byte)) error {
		started <- struct{}{}
		emit([]byte(`{"time":1,"cpu_pct":5}`))
		<-ctx.Done()
		stopped <- struct{}{}
		return nil
	}
	defer func(l time.Duration) { liveStreamer, liveLinger = streamPi, l }(liveLinger)
	liveLinger = 50 * time.Millisecond

	a, b := subscribe(), subscribe()
	wait(t, started, "the stream to start")
	if got := string(<-a); !strings.Contains(got, `"cpu_pct":5`) {
		t.Fatalf("first page got %s", got)
	}
	unsubscribe(a)
	select {
	case <-stopped:
		t.Fatal("stream stopped while a page was still open")
	case <-time.After(100 * time.Millisecond):
	}
	if len(started) != 0 {
		t.Fatal("a second page started a second stream")
	}
	unsubscribe(b)
	wait(t, stopped, "the stream to stop after the last page left")
}

// A page that comes back soon after the last one left gets the newest reading at
// once from the stream that is still running, instead of waiting for a new one.
func TestLiveLingersForAReturningPage(t *testing.T) {
	started, stopped := make(chan struct{}, 4), make(chan struct{}, 4)
	liveStreamer = func(ctx context.Context, emit func([]byte)) error {
		started <- struct{}{}
		emit([]byte(`{"time":1,"cpu_pct":7}`))
		<-ctx.Done()
		stopped <- struct{}{}
		return nil
	}
	defer func(l time.Duration) { liveStreamer, liveLinger = streamPi, l }(liveLinger)
	liveLinger = 300 * time.Millisecond

	a := subscribe()
	wait(t, started, "the stream to start")
	<-a
	unsubscribe(a)
	time.Sleep(100 * time.Millisecond)
	b := subscribe()
	select {
	case got := <-b:
		if !strings.Contains(string(got), `"cpu_pct":7`) {
			t.Fatalf("returning page got %s", got)
		}
	default:
		t.Fatal("a returning page did not get the newest reading at once")
	}
	time.Sleep(400 * time.Millisecond) // past the first linger: it must not stop the stream b is on
	if len(stopped) != 0 || len(started) != 0 {
		t.Fatal("the stream stopped or restarted while a page was open")
	}
	unsubscribe(b)
	wait(t, stopped, "the stream to stop after the linger")
}

func TestCleanLiveKeepsOnlyKnownFields(t *testing.T) {
	out, ok := cleanLive([]byte(`{"time":1,"cpu_pct":2.5,"secret":"x","mem":{"total_mb":4049,"available_mb":3500,"extra":1}}`))
	if !ok || strings.Contains(string(out), "secret") || strings.Contains(string(out), "extra") || !strings.Contains(string(out), `"cpu_pct":2.5`) {
		t.Fatalf("got %s %v", out, ok)
	}
	if _, ok := cleanLive([]byte(`not json`)); ok {
		t.Fatal("accepted a line that is not JSON")
	}
	if _, ok := cleanLive([]byte(`{"cpu_pct":1}`)); ok {
		t.Fatal("accepted a line with no time")
	}
}

func wait(t *testing.T, ch chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}
