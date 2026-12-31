// Package rootjobs is the narrow door between the dashboard, which runs under an account with no
// rights, and the few things that need root. Those run in a second process, the helper
// (`vps-health helper`, see helper.go and ops/), which does a fixed list of jobs and nothing else.
//
// HEALTH_HELPER is the helper's socket. While it is not set the dashboard does the jobs itself, which
// needs it to run as root: fine for trying it out, not for a server strangers can reach.
//
// One connection is one job: a line of JSON in, a line of JSON back. A request names a job, and for
// a restart the unit. There is no way to hand the helper a command, a path or a container.
package rootjobs

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"sync"
	"time"
)

type request struct {
	Job  string `json:"job"`
	Unit string `json:"unit,omitempty"`
}

type reply struct {
	Data  json.RawMessage `json:"data,omitempty"`
	Error string          `json:"error,omitempty"`
}

const (
	maxRequest = 1 << 10
	maxReply   = 1 << 20
)

// On reports whether a helper does the root jobs.
func On() bool { return socket() != "" }

func socket() string { return os.Getenv("HEALTH_HELPER") }

var (
	mu        sync.Mutex
	awaySince time.Time // since when no answer came back; zero while it answers
)

// Away is how long the helper has not been answering, 0 while it does. A job that was refused or
// failed still counts as an answer.
func Away() time.Duration {
	mu.Lock()
	defer mu.Unlock()
	if awaySince.IsZero() {
		return 0
	}
	return time.Since(awaySince)
}

func note(answered bool) {
	mu.Lock()
	defer mu.Unlock()
	switch {
	case answered:
		awaySince = time.Time{}
	case awaySince.IsZero():
		awaySince = time.Now()
	}
}

// Call has the helper do one job and decodes what it found into out (nil: nothing to read).
func Call(job, unit string, timeout time.Duration, out any) error {
	r, err := ask(job, unit, timeout)
	note(err == nil)
	if err != nil {
		return fmt.Errorf("root helper: %w", err)
	}
	if r.Error != "" {
		return errors.New(r.Error)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(r.Data, out)
}

func ask(job, unit string, timeout time.Duration) (reply, error) {
	var r reply
	c, err := net.DialTimeout("unix", socket(), timeout)
	if err != nil {
		return r, err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(timeout))
	if err := json.NewEncoder(c).Encode(request{job, unit}); err != nil {
		return r, err
	}
	return r, json.NewDecoder(io.LimitReader(c, maxReply)).Decode(&r)
}

// Job does one thing as root. Only a restart gets a unit, and has to check it.
type Job func(unit string) (any, error)

// atOnce is how many requests are worked on at the same time; the dashboard has at most one of each job.
const atOnce = 8

// Serve answers requests until the socket is closed.
func Serve(ln net.Listener, jobs map[string]Job) error {
	slots := make(chan struct{}, atOnce)
	for {
		c, err := ln.Accept()
		if err != nil {
			return err
		}
		slots <- struct{}{}
		go func() {
			defer func() { <-slots }()
			defer c.Close()
			answer(c, jobs)
		}()
	}
}

func answer(c net.Conn, jobs map[string]Job) {
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	var q request
	dec := json.NewDecoder(io.LimitReader(c, maxRequest))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&q); err != nil {
		return
	}
	r := do(q, jobs)
	c.SetWriteDeadline(time.Now().Add(10 * time.Second))
	json.NewEncoder(c).Encode(r)
}

func do(q request, jobs map[string]Job) (r reply) {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("helper: %s: %v", q.Job, p)
			r = reply{Error: "the job failed"}
		}
	}()
	job, ok := jobs[q.Job]
	if !ok {
		log.Printf("helper: refused an unknown job %.40q", q.Job)
		return reply{Error: "no such job"}
	}
	v, err := job(q.Unit)
	if err != nil {
		return reply{Error: err.Error()}
	}
	data, err := json.Marshal(v)
	if err != nil {
		return reply{Error: err.Error()}
	}
	return reply{Data: data}
}
