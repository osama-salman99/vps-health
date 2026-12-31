package main

// `vps-health helper`: the jobs that need root, done for a dashboard that has no rights at all.
//
// systemd starts it on the first request to its socket (ops/vps-health-helper@.socket), which only the
// dashboard's account can open. What each job reads comes from the helper's own settings, never from the
// request, and what goes back is the finished numbers: not the Claude sign-in, the tunnel's keys, the
// deploy secrets or a command line.

import (
	"errors"
	"log"
	"net"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/osama-salman99/vps-health/collector"
	"github.com/osama-salman99/vps-health/deploys"
	"github.com/osama-salman99/vps-health/metrics"
	"github.com/osama-salman99/vps-health/otel"
	"github.com/osama-salman99/vps-health/pi"
	"github.com/osama-salman99/vps-health/rootjobs"
	"github.com/osama-salman99/vps-health/site"
	"github.com/osama-salman99/vps-health/watchdog"
)

func runHelper() {
	os.Unsetenv("HEALTH_HELPER") // it does the jobs itself, whatever its settings file says
	ln, err := socketFromSystemd()
	if err != nil {
		log.Fatalf("helper: %v", err)
	}
	log.Printf("helper %s ready", version)
	log.Fatal(rootjobs.Serve(ln, helperJobs()))
}

// socketFromSystemd is the listening socket systemd passes as file 3 (sd_listen_fds).
func socketFromSystemd() (net.Listener, error) {
	if os.Getenv("LISTEN_PID") != strconv.Itoa(os.Getpid()) || os.Getenv("LISTEN_FDS") != "1" {
		return nil, errors.New("start it through its systemd socket, see ops/")
	}
	return net.FileListener(os.NewFile(3, "helper.sock"))
}

var errOff = errors.New("not set up")

func helperJobs() map[string]rootjobs.Job {
	container := os.Getenv("CODER_CONTAINER")
	jobs := map[string]rootjobs.Job{
		// The app list out of Deploy's config, without the token and the webhook secret beside it.
		"apps": func(string) (any, error) { return deploys.ReadConfig() },
		// Folder sizes, a heavy read: at most one every 5 minutes, however often it is asked for.
		"storage": atMostEvery(5*time.Minute, func() (any, error) { return metrics.MeasureStorage() }),
		"container": func(string) (any, error) {
			if container == "" {
				return nil, errOff
			}
			return metrics.MeasureContainer(container)
		},
		"tunnel": func(string) (any, error) { return pi.ReadTunnel(), nil },
		"restart": func(unit string) (any, error) {
			if !deploys.Load() {
				return nil, errors.New("the app list cannot be read")
			}
			log.Printf("helper: asked to restart %.80q", unit)
			return nil, watchdog.RestartDown(unit, collector.Targets())
		},
		"usage": off,
		"probe": off,
	}
	if container != "" && site.On("CLAUDE_USAGE") {
		// Both use the Claude account, and the probe costs a token, so a dashboard gone wrong cannot hammer it.
		jobs["usage"] = atMostEvery(30*time.Second, func() (any, error) { return otel.UsageJob(container) })
		jobs["probe"] = atMostEvery(time.Minute, func() (any, error) { return otel.FetchProbe(container) })
	}
	return jobs
}

func off(string) (any, error) { return nil, errOff }

// atMostEvery runs job no more often than every, and answers with the last result in between.
func atMostEvery(every time.Duration, job func() (any, error)) rootjobs.Job {
	var (
		mu  sync.Mutex
		at  time.Time
		val any
		err error
	)
	return func(string) (any, error) {
		mu.Lock()
		defer mu.Unlock()
		if at.IsZero() || time.Since(at) >= every {
			at = time.Now()
			val, err = job()
		}
		return val, err
	}
}
