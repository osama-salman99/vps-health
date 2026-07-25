package deployer

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// stubDeployOnce replaces the single-attempt worker and the backoff schedule so a
// test can drive Deploy's retry loop deterministically and instantly.
func stubDeployOnce(t *testing.T, attempt func(n int) error) *int {
	t.Helper()
	prevFn, prevDelays := deployOnce, retryDelays
	// Same number of retries, none of the waiting.
	zero := make([]time.Duration, len(prevDelays))
	retryDelays = zero
	var calls int
	deployOnce = func(s Service, tag string) error {
		calls++
		return attempt(calls)
	}
	t.Cleanup(func() { deployOnce, retryDelays = prevFn, prevDelays })
	return &calls
}

// A jar service whose markers live in a temp dir, so Deploy's on-disk bookkeeping
// (deployed-tag / failed-tag) has somewhere real but throwaway to write.
func tempJarService(t *testing.T) Service {
	t.Helper()
	dir := t.TempDir()
	return Service{Name: "svc-" + filepath.Base(dir), Target: filepath.Join(dir, "app.jar"), Kind: KindJar}
}

func TestDeployRetriesUntilOneAttemptSucceeds(t *testing.T) {
	stubNotify(t)
	s := tempJarService(t)
	// Fail the first three attempts, then come up on the fourth.
	calls := stubDeployOnce(t, func(n int) error {
		if n < 4 {
			return errors.New("out of memory")
		}
		return nil
	})

	if err := Deploy(s, "v9-abc1234"); err != nil {
		t.Fatalf("a deploy that eventually comes up must report success: %v", err)
	}
	if *calls != 4 {
		t.Fatalf("expected 4 attempts (3 retries), got %d", *calls)
	}
	if deployedTag(s) != "v9-abc1234" {
		t.Fatalf("a successful deploy must record its tag, got %q", deployedTag(s))
	}
	if failedTag(s) != "" {
		t.Fatal("success must clear any prior failure marker")
	}
}

func TestDeployGivesUpAfterEveryRetryAndPagesOnce(t *testing.T) {
	sent := stubNotify(t)
	s := tempJarService(t)
	calls := stubDeployOnce(t, func(int) error { return errors.New("out of memory") })

	err := Deploy(s, "v9-bad0000")
	if err == nil {
		t.Fatal("a deploy that never comes up must report failure")
	}
	// One initial try plus every retry in the schedule.
	if want := len(retryDelays) + 1; *calls != want {
		t.Fatalf("expected %d attempts, got %d", want, *calls)
	}
	if failedTag(s) != "v9-bad0000" {
		t.Fatal("giving up must remember the bad tag so the poller stops retrying it")
	}
	if len(*sent) != 1 {
		t.Fatalf("a spent deploy must page exactly once, not once per attempt: %d pages", len(*sent))
	}
}

func TestDeployRefusesToOverlapItself(t *testing.T) {
	stubNotify(t)
	s := tempJarService(t)

	// Hold the service's deploy lock, then confirm a second Deploy bails immediately
	// instead of running a competing attempt.
	if !lockService(s.Name) {
		t.Fatal("could not take the deploy lock")
	}
	defer unlockService(s.Name)

	var ran sync.WaitGroup
	ran.Add(1)
	var err error
	go func() { defer ran.Done(); err = Deploy(s, "v1-xxxxxxx") }()
	ran.Wait()

	if err == nil {
		t.Fatal("a second concurrent deploy must be refused, not run")
	}
	if got := deployedTag(s); got != "" {
		t.Fatalf("the refused deploy must not have installed anything, got %q", got)
	}
}
