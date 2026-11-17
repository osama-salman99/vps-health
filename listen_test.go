package main

import (
	"net"
	"testing"
	"time"
)

// The new copy starts while the old one still holds the inbox and telemetry ports;
// it must take them over once they are free, not give up on its first try.
func TestListenWhenFreeTakesThePortOnceTheOtherCopyLetsGo(t *testing.T) {
	held, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := held.Addr().String()
	prev := bindRetry
	bindRetry = 20 * time.Millisecond
	t.Cleanup(func() { bindRetry = prev })

	got := make(chan net.Listener, 1)
	go func() { got <- listenWhenFree(addr, "test") }()
	select {
	case <-got:
		t.Fatal("bound a port the other copy still holds")
	case <-time.After(100 * time.Millisecond):
	}
	held.Close()
	select {
	case ln := <-got:
		ln.Close()
	case <-time.After(2 * time.Second):
		t.Fatal("never took the port over once it was free")
	}
}

func TestDashboardPortFollowsTheCopy(t *testing.T) {
	t.Setenv("PORT", "")
	if p := dashboardPort(); p != "8200" {
		t.Fatalf("default: %s", p)
	}
	t.Setenv("PORT", "8205")
	if p := dashboardPort(); p != "8205" {
		t.Fatalf("copy b: %s", p)
	}
}
