package gotify

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A server that accepts the socket and drops it at once counts as failing, so
// MaxAttempts still ends the stream.
func TestStreamAcceptThenDropGivesUp(t *testing.T) {
	var conns atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/message" {
			writeJSON(w, 200, PagedMessages{})
			return
		}
		conns.Add(1)
		ws := upgrade(t, w, r)
		ws.conn.Close()
	}))
	defer srv.Close()
	c, _ := New(srv.URL, Options{ClientToken: "C"})
	s, _ := c.Stream(context.Background(), StreamOptions{InitialDelay: time.Millisecond, MaxDelay: 200 * time.Millisecond, MaxAttempts: 3})
	select {
	case <-s.Done():
	case <-time.After(10 * time.Second):
		s.Close()
		t.Fatalf("stream kept retrying after %d sockets", conns.Load())
	}
	if err := s.Err(); err == nil || !strings.Contains(err.Error(), "could not stay connected after 3 retries") {
		t.Errorf("Err = %v", err)
	} else if strings.Contains(err.Error(), "%!") {
		t.Errorf("Err has a bad format verb: %v", err)
	}
	if n := conns.Load(); n != 4 {
		t.Errorf("opened %d sockets, want 4", n)
	}
}

// The healthy bar is capped at MaxDelay: sockets that each last longer than
// MaxDelay reset the count, so a small MaxAttempts doesn't end the stream.
func TestStreamHealthyBarCappedAtMaxDelay(t *testing.T) {
	var conns atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/message" {
			writeJSON(w, 200, PagedMessages{})
			return
		}
		conns.Add(1)
		ws := upgrade(t, w, r)
		go func() {
			time.Sleep(150 * time.Millisecond)
			ws.conn.Close()
		}()
	}))
	defer srv.Close()
	c, _ := New(srv.URL, Options{ClientToken: "C"})
	s, _ := c.Stream(context.Background(), StreamOptions{InitialDelay: time.Millisecond, MaxDelay: 20 * time.Millisecond, MaxAttempts: 2})
	defer s.Close()
	deadline := time.Now().Add(10 * time.Second)
	for conns.Load() < 5 {
		select {
		case <-s.Done():
			t.Fatalf("stream gave up after %d sockets: %v", conns.Load(), s.Err())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("only %d sockets", conns.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// The time spent on the handshake doesn't count as time connected: a slow
// handshake followed by an instant drop is still a failure.
func TestStreamSlowHandshakeThenDropGivesUp(t *testing.T) {
	var conns atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/message" {
			writeJSON(w, 200, PagedMessages{})
			return
		}
		conns.Add(1)
		time.Sleep(400 * time.Millisecond)
		ws := upgrade(t, w, r)
		ws.conn.Close()
	}))
	defer srv.Close()
	c, _ := New(srv.URL, Options{ClientToken: "C"})
	s, _ := c.Stream(context.Background(), StreamOptions{InitialDelay: time.Millisecond, MaxDelay: 300 * time.Millisecond, MaxAttempts: 2})
	select {
	case <-s.Done():
	case <-time.After(15 * time.Second):
		s.Close()
		t.Fatal("slow handshakes reset the retry count")
	}
	if err := s.Err(); err == nil || !strings.Contains(err.Error(), "after 2 retries") {
		t.Errorf("Err = %v", err)
	}
	if n := conns.Load(); n != 3 {
		t.Errorf("opened %d sockets, want 3", n)
	}
}

// With MaxDelay left at its default, accept-then-drop still counts as failing.
func TestStreamAcceptThenDropDefaultMaxDelay(t *testing.T) {
	var conns atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/message" {
			writeJSON(w, 200, PagedMessages{})
			return
		}
		conns.Add(1)
		ws := upgrade(t, w, r)
		ws.conn.Close()
	}))
	defer srv.Close()
	c, _ := New(srv.URL, Options{ClientToken: "C"})
	s, _ := c.Stream(context.Background(), StreamOptions{InitialDelay: 10 * time.Millisecond, MaxAttempts: 2})
	select {
	case <-s.Done():
	case <-time.After(10 * time.Second):
		s.Close()
		t.Fatalf("stream kept retrying after %d sockets", conns.Load())
	}
	if n := conns.Load(); n != 3 {
		t.Errorf("opened %d sockets, want 3", n)
	}
}
