package gotify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"strings"
	"sync"
	"time"
)

// StreamOptions configures Client.Stream.
type StreamOptions struct {
	// NoReconnect stops the stream after the first disconnect. By default it
	// reconnects with backoff.
	NoReconnect bool
	// InitialDelay before the first retry. Default 1s, doubling each time with jitter.
	InitialDelay time.Duration
	// MaxDelay between retries. Default 30s.
	MaxDelay time.Duration
	// MaxAttempts gives up after this many failed attempts in a row. 0 means never.
	// A socket that opens but closes within 5s (or MaxDelay, if lower) counts
	// as a failed attempt.
	MaxAttempts int
	// NoCatchUp turns off fetching the messages that came in while the stream
	// was disconnected. By default, after a reconnect, the stream fetches them
	// over HTTP and delivers them first, oldest first, since Gotify doesn't
	// replay them on the socket. When more than 1000 came in, only the newest
	// 1000 are delivered.
	NoCatchUp bool
	// Buffer is the size of the Messages channel. Default 1024. When it is full
	// the oldest message is dropped, so keep reading.
	Buffer int
	// PingInterval is how often the client pings the server. Default 30s. The
	// connection is dropped and retried when nothing arrives for three intervals.
	PingInterval time.Duration
	// OnOpen is called each time the socket opens. It runs on the stream's
	// goroutine: keep it short, and don't call Close from it (cancel the
	// context instead).
	OnOpen func()
	// OnReconnect is called when the socket drops and a retry is scheduled.
	// The same rules as OnOpen apply.
	OnReconnect func(attempt int, delay time.Duration)
}

// minHealthy is how long a connection must stay open before the retry count
// resets. It is capped at MaxDelay.
const minHealthy = 5 * time.Second

// Stream is a live stream of new messages from /stream. Read Messages until it
// is closed, then check Err.
type Stream struct {
	c    *Client
	opts StreamOptions
	ch   chan Message
	done chan struct{}

	cancel context.CancelFunc
	once   sync.Once
	mu     sync.Mutex
	err    error

	lastDelivered int64
	anchor        int64
	anchored      bool
}

// Stream opens the /stream WebSocket and returns a stream of new messages.
// It reconnects with backoff until ctx is done, Close is called, or the server
// rejects the credential, which ends it with an error from Err that matches
// ErrUnauthorized (401) or ErrForbidden (403).
//
// It needs a client token or Basic auth. The credential is sent in a header
// (X-Gotify-Key, or Authorization for Basic auth) together with Options.Header,
// so the stream works behind an auth proxy and the token stays out of URLs.
func (c *Client) Stream(ctx context.Context, opts StreamOptions) (*Stream, error) {
	if c.clientToken == "" && c.basic == "" {
		return nil, errors.New("gotify: Stream needs a ClientToken or Basic auth")
	}
	if opts.InitialDelay <= 0 {
		opts.InitialDelay = time.Second
	}
	if opts.MaxDelay <= 0 {
		opts.MaxDelay = 30 * time.Second
	}
	if opts.MaxDelay < opts.InitialDelay {
		opts.MaxDelay = opts.InitialDelay
	}
	if opts.Buffer <= 0 {
		opts.Buffer = 1024
	}
	if opts.PingInterval <= 0 {
		opts.PingInterval = 30 * time.Second
	}
	ctx, cancel := context.WithCancel(ctx)
	s := &Stream{c: c, opts: opts, ch: make(chan Message, opts.Buffer), done: make(chan struct{}), cancel: cancel}
	go s.run(ctx)
	return s, nil
}

// Messages returns the channel of messages. It is closed when the stream stops.
func (s *Stream) Messages() <-chan Message { return s.ch }

// Done is closed when the stream has stopped for good.
func (s *Stream) Done() <-chan struct{} { return s.done }

// Err returns why the stream stopped, or nil when it was closed or its
// context ended. Only meaningful after Done is closed.
func (s *Stream) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

// Close stops the stream and waits for it to finish. Safe to call more than once.
func (s *Stream) Close() error {
	s.cancel()
	<-s.done
	return nil
}

func (s *Stream) stop(err error) {
	s.once.Do(func() {
		s.mu.Lock()
		s.err = err
		s.mu.Unlock()
		s.cancel()
		close(s.ch)
		close(s.done)
	})
}

// deliver sends m unless it was already delivered, dropping the oldest queued
// message when the channel is full.
func (s *Stream) deliver(m Message) {
	if m.ID != 0 && m.ID <= s.lastDelivered {
		return
	}
	if m.ID > s.lastDelivered {
		s.lastDelivered = m.ID
	}
	for {
		select {
		case s.ch <- m:
			return
		default:
		}
		select {
		case <-s.ch:
		default:
		}
	}
}

func (s *Stream) run(ctx context.Context) {
	failures := 0
	for {
		openedAt, err := s.connect(ctx)
		opened := !openedAt.IsZero()
		if ctx.Err() != nil {
			s.stop(nil)
			return
		}
		var ge *Error
		if errors.As(err, &ge) && (ge.Status == 401 || ge.Status == 403) {
			s.stop(err)
			return
		}
		if opened {
			// A server or proxy that accepts and drops at once still counts as
			// failing, so the backoff grows and MaxAttempts applies. The bar is
			// capped at MaxDelay: a socket that lasts that long can't reconnect
			// much faster than full backoff would.
			if time.Since(openedAt) >= min(minHealthy, s.opts.MaxDelay) {
				failures = 0
			}
		}
		if s.opts.NoReconnect {
			if !opened && err == nil {
				err = errors.New("gotify: could not connect to the stream")
			}
			s.stop(err)
			return
		}
		failures++
		if s.opts.MaxAttempts > 0 && failures > s.opts.MaxAttempts {
			msg := fmt.Sprintf("gotify: stream could not stay connected after %d retries; giving up", s.opts.MaxAttempts)
			if err == nil {
				// The last socket closed cleanly; there is no cause to wrap.
				s.stop(errors.New(msg))
			} else {
				s.stop(fmt.Errorf("%s: %w", msg, err))
			}
			return
		}
		base := s.opts.InitialDelay
		for i := 1; i < failures && base < s.opts.MaxDelay; i++ {
			base *= 2
		}
		if base > s.opts.MaxDelay {
			base = s.opts.MaxDelay
		}
		delay := base/2 + time.Duration(rand.Int63n(int64(base/2)+1))
		if s.opts.OnReconnect != nil {
			s.opts.OnReconnect(failures, delay)
		}
		t := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			t.Stop()
			s.stop(nil)
			return
		case <-t.C:
		}
	}
}

// connect opens one socket and reads it until it closes. openedAt is when the
// handshake succeeded, or zero if it never did.
func (s *Stream) connect(ctx context.Context) (openedAt time.Time, err error) {
	connCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	key, err := wsKey()
	if err != nil {
		return time.Time{}, err
	}
	req, err := s.c.newRequest(connCtx, "GET", "/stream", nil, nil, "", AuthClient)
	if err != nil {
		return time.Time{}, err
	}
	req.Header.Del("Accept")
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Sec-WebSocket-Version", "13")
	req.Header.Set("Sec-WebSocket-Key", key)
	res, err := s.c.streamHC.Do(req)
	if err != nil {
		return time.Time{}, err
	}
	if res.StatusCode != http.StatusSwitchingProtocols {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
		res.Body.Close()
		return time.Time{}, newError(res.StatusCode, "GET", "/stream", body)
	}
	rwc, ok := res.Body.(io.ReadWriteCloser)
	if !ok {
		res.Body.Close()
		return time.Time{}, errors.New("gotify: the HTTP transport can't upgrade to a WebSocket")
	}
	if !strings.EqualFold(res.Header.Get("Upgrade"), "websocket") || res.Header.Get("Sec-WebSocket-Accept") != wsAccept(key) {
		rwc.Close()
		return time.Time{}, errors.New("gotify: bad WebSocket handshake from the server")
	}
	openedAt = time.Now()
	ws := newWSConn(rwc)
	defer ws.close(1000)

	// Close the socket when the context ends or the connection goes quiet.
	interval := s.opts.PingInterval
	alive := make(chan struct{}, 1)
	var wg sync.WaitGroup
	defer wg.Wait() // runs after cancel: the goroutine sees connCtx done
	defer cancel()
	wg.Add(1)
	go func() {
		defer wg.Done()
		ping := time.NewTicker(interval)
		defer ping.Stop()
		idle := time.NewTimer(3 * interval)
		defer idle.Stop()
		for {
			select {
			case <-connCtx.Done():
				ws.close(1000)
				return
			case <-alive:
				if !idle.Stop() {
					select {
					case <-idle.C:
					default:
					}
				}
				idle.Reset(3 * interval)
			case <-idle.C:
				ws.close(1001)
				return
			case <-ping.C:
				_ = ws.writeFrame(opPing, nil)
			}
		}
	}()
	onFrame := func() {
		select {
		case alive <- struct{}{}:
		default:
		}
	}

	if s.opts.OnOpen != nil {
		s.opts.OnOpen()
	}
	if !s.opts.NoCatchUp {
		if !s.anchored && s.lastDelivered == 0 {
			// Note the newest message ID so a later catch-up knows where to start.
			// Tried again on the next connect if it fails.
			if page, err := s.c.Messages(connCtx, ListMessagesOptions{Limit: 1}); err == nil {
				if len(page.Messages) > 0 {
					s.anchor = page.Messages[0].ID
				}
				s.anchored = true
			}
		} else if s.anchored || s.lastDelivered > 0 {
			from := s.anchor
			if s.lastDelivered > from {
				from = s.lastDelivered
			}
			missed, err := s.c.newerThan(connCtx, from, 1000)
			if err != nil {
				// Reconnect and try the catch-up again rather than skip messages.
				return openedAt, err
			}
			for _, m := range missed {
				s.deliver(m)
			}
		}
	}
	for {
		data, err := ws.readMessage(onFrame)
		if err != nil {
			if err == io.EOF {
				err = nil
			}
			return openedAt, err
		}
		var m Message
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		if ctx.Err() != nil {
			return openedAt, nil
		}
		s.deliver(m)
	}
}
