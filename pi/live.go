package pi

// The Pi tab's live readings. While at least one page has /api/pi/live open,
// one ssh to the Pi runs pi-status in its "live" mode, which prints the quick
// readings (CPU, load, temperature, memory, network) once a second, and every
// line goes to every open page. It stops a minute after the last page leaves, so
// the Pi is only asked for this while someone is looking, and coming back to the
// tab within that minute shows the newest reading at once instead of waiting
// for a fresh ssh and the Pi's one-second CPU sample (about 1.3 s).

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os/exec"
	"sync"
	"time"
)

// Live is one line of pi-status live.
type Live struct {
	Time     *int64    `json:"time,omitempty"`
	CPUPct   *float64  `json:"cpu_pct,omitempty"`
	Load     []float64 `json:"load,omitempty"`
	CPUTempC *float64  `json:"cpu_temp_c,omitempty"`
	Mem      *Mem      `json:"mem,omitempty"`
	Net      *Net      `json:"net,omitempty"`
}

type Net struct {
	RxBps *float64 `json:"rx_bps,omitempty"`
	TxBps *float64 `json:"tx_bps,omitempty"`
}

var (
	liveMu   sync.Mutex
	liveSubs = map[chan []byte]struct{}{}
	liveStop context.CancelFunc // set while the ssh loop runs
	liveLast []byte             // the newest line, sent first to a page that joins
	liveIdle *time.Timer        // set while the stream runs on with no page, about to stop
)

// liveLinger is how long the stream runs on after the last page left; swappable for tests.
var liveLinger = time.Minute

// liveStreamer runs one live ssh until ctx ends, handing each line on; swappable for tests.
var liveStreamer = streamPi

func subscribe() chan []byte {
	ch := make(chan []byte, 4)
	liveMu.Lock()
	defer liveMu.Unlock()
	liveSubs[ch] = struct{}{}
	if liveIdle != nil {
		liveIdle.Stop()
		liveIdle = nil
	}
	if liveLast != nil {
		ch <- liveLast
	}
	if liveStop == nil {
		ctx, cancel := context.WithCancel(context.Background())
		liveStop = cancel
		go liveLoop(ctx)
	}
	return ch
}

func unsubscribe(ch chan []byte) {
	liveMu.Lock()
	defer liveMu.Unlock()
	delete(liveSubs, ch)
	if len(liveSubs) == 0 && liveStop != nil && liveIdle == nil {
		var t *time.Timer
		t = time.AfterFunc(liveLinger, func() {
			liveMu.Lock()
			defer liveMu.Unlock()
			if liveIdle != t || len(liveSubs) != 0 {
				return // a page came back meanwhile
			}
			liveIdle = nil
			liveStop()
			liveStop, liveLast = nil, nil
		})
		liveIdle = t
	}
}

func broadcast(line []byte) {
	liveMu.Lock()
	defer liveMu.Unlock()
	liveLast = line
	for ch := range liveSubs {
		select {
		case ch <- line:
		default: // a page that has fallen behind just misses a second
		}
	}
}

// liveLoop keeps one ssh going while there are pages; pi-status ends its live
// mode after 15 minutes, and a dropped tunnel ends it sooner, so it starts again.
func liveLoop(ctx context.Context) {
	for ctx.Err() == nil {
		// A stream that is being stopped must not reach pages that came after it.
		emit := func(line []byte) {
			if ctx.Err() == nil {
				broadcast(line)
			}
		}
		if err := liveStreamer(ctx, emit); err != nil && ctx.Err() == nil {
			log.Printf("pi: live stream ended: %v", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(3 * time.Second):
		}
	}
}

func streamPi(ctx context.Context, emit func([]byte)) error {
	cmd := exec.CommandContext(ctx, "ssh", "-i", keyPath,
		"-o", "BatchMode=yes", "-o", "ConnectTimeout=5", "-o", "StrictHostKeyChecking=accept-new",
		"-o", "ServerAliveInterval=5", "-o", "ServerAliveCountMax=2",
		piUser+"@"+piAddr(), "live")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 4<<10), 4<<10)
	for sc.Scan() {
		if line, ok := cleanLive(sc.Bytes()); ok {
			emit(line)
		}
	}
	return cmd.Wait()
}

// cleanLive passes on only the fields above, so whatever the Pi prints, the page
// gets nothing else.
func cleanLive(raw []byte) ([]byte, bool) {
	var l Live
	if json.Unmarshal(raw, &l) != nil || l.Time == nil {
		return nil, false
	}
	out, err := json.Marshal(l)
	return out, err == nil
}

// HandleLive streams the live readings to one page.
func HandleLive(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	ch := subscribe()
	defer unsubscribe(ch)
	// A ping now and then keeps proxies from closing a quiet stream while the Pi is
	// away, and tells the page the stream is alive: a comment line would do the
	// first, but a browser never shows one to the page.
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case line := <-ch:
			fmt.Fprintf(w, "data: %s\n\n", line)
		case <-ping.C:
			fmt.Fprint(w, "event: ping\ndata: \n\n")
		}
		flusher.Flush()
	}
}
