package authz

import (
	"errors"
	"net"
	"net/http"
	"os"
	"testing"
	"time"
)

// A connection that never finishes sending its request header is closed, instead of
// being held open for as long as the visitor likes.
func TestAConnectionThatNeverFinishesAskingIsClosed(t *testing.T) {
	prev := headerTimeout
	headerTimeout = 100 * time.Millisecond
	t.Cleanup(func() { headerTimeout = prev })

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	m := NewMux()
	m.Public("/", func(w http.ResponseWriter, r *http.Request) {})
	go Serve(ln, m)

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	// A header with no end: the blank line never comes.
	if _, err := conn.Write([]byte("GET / HTTP/1.1\r\nHost: health.example.test\r\n")); err != nil {
		t.Fatal(err)
	}
	conn.SetReadDeadline(time.Now().Add(1500 * time.Millisecond))
	buf := make([]byte, 4096)
	for {
		if _, err := conn.Read(buf); err != nil {
			if errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatal("the connection is still open 1.5 s after an unfinished request header")
			}
			return // closed by the server
		}
	}
}
