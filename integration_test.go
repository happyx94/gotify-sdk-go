package gotify

// Runs against a real Gotify 3 server when GOTIFY_URL and GOTIFY_ADMIN_PASS are
// set (GOTIFY_ADMIN_USER defaults to admin). The server should be throwaway:
// this creates and deletes apps, clients, users and messages.
// Set GOTIFY_REQUIRED=1 to fail instead of skip when they are missing.

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

var tinyPNG, _ = base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII=")

type live struct {
	url, user, pass string
	admin           *Client // Basic auth
	client          *Client // client token, not elevated
	info            *ClientInfo
	app             *Application
	sender          *Client // app token
}

func setupLive(t *testing.T) (*live, context.Context) {
	t.Helper()
	l := &live{url: os.Getenv("GOTIFY_URL"), user: os.Getenv("GOTIFY_ADMIN_USER"), pass: os.Getenv("GOTIFY_ADMIN_PASS")}
	if l.url == "" || l.pass == "" {
		if os.Getenv("GOTIFY_REQUIRED") != "" {
			t.Fatal("GOTIFY_URL and GOTIFY_ADMIN_PASS must be set")
		}
		t.Skip("GOTIFY_URL and GOTIFY_ADMIN_PASS not set")
	}
	if l.user == "" {
		l.user = "admin"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	l.admin = must(New(l.url, Options{Username: l.user, Password: l.pass}))
	if err := l.admin.DeleteAllMessages(ctx); err != nil {
		t.Fatal(err)
	}
	var err error
	l.info, err = l.admin.CreateClient(ctx, ClientParams{Name: "sdk-it"})
	if err != nil {
		t.Fatal(err)
	}
	l.client = must(New(l.url, Options{ClientToken: l.info.Token}))
	l.app, err = l.client.CreateApplication(ctx, ApplicationParams{Name: "sdk-it", Description: "integration", DefaultPriority: 4})
	if err != nil {
		t.Fatal(err)
	}
	l.sender = must(New(l.url, Options{AppToken: l.app.Token}))
	t.Cleanup(func() {
		c := context.Background()
		_ = l.admin.DeleteApplication(c, l.app.ID)
		_ = l.admin.DeleteClient(c, l.info.ID)
	})
	return l, ctx
}

func must(c *Client, err error) *Client {
	if err != nil {
		panic(err)
	}
	return c
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wantErr(t *testing.T, err, target error) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Fatalf("want %v, got %v", target, err)
	}
}

func TestLive(t *testing.T) {
	l, ctx := setupLive(t)

	t.Run("server info", func(t *testing.T) {
		h, err := l.admin.Health(ctx)
		check(t, err)
		if h.Health != "green" {
			t.Errorf("health %+v", h)
		}
		v, err := l.admin.Version(ctx)
		check(t, err)
		if want := os.Getenv("GOTIFY_VERSION"); want != "" && v.Version != want {
			t.Errorf("version %s, want %s", v.Version, want)
		}
		info, err := l.admin.Info(ctx)
		check(t, err)
		if !info.LocalAuth {
			t.Error("localAuth false")
		}
		me, err := l.client.CurrentUser(ctx)
		check(t, err)
		if me.Name != l.user || !me.Admin || me.ClientID != l.info.ID || me.ElevatedUntil != nil {
			t.Errorf("current user %+v", me)
		}
	})

	t.Run("tokens only on create", func(t *testing.T) {
		if l.info.Token == "" || l.app.Token == "" {
			t.Fatal("create did not return tokens")
		}
		apps, err := l.client.Applications(ctx)
		check(t, err)
		var found bool
		for _, a := range apps {
			if a.ID == l.app.ID {
				found = true
				if a.Token != "" || a.DefaultPriority != 4 {
					t.Errorf("listed app %+v", a)
				}
			}
		}
		if !found {
			t.Error("app not listed")
		}
		u, err := l.client.UpdateApplication(ctx, l.app.ID, ApplicationParams{Name: "sdk-it", Description: "changed", DefaultPriority: 4})
		check(t, err)
		if u.Description != "changed" || u.Token != "" {
			t.Errorf("updated %+v", u)
		}
		cl, err := l.client.Clients(ctx)
		check(t, err)
		for _, c := range cl {
			if c.Token != "" {
				t.Errorf("client %d listed with a token", c.ID)
			}
		}
		cu, err := l.client.UpdateClient(ctx, l.info.ID, ClientParams{Name: "sdk-it-renamed"})
		check(t, err)
		if cu.Name != "sdk-it-renamed" || cu.Token != "" {
			t.Errorf("updated client %+v", cu)
		}
	})

	t.Run("update resets fields left out", func(t *testing.T) {
		a, err := l.client.CreateApplication(ctx, ApplicationParams{Name: "reset", Description: "d", DefaultPriority: 7})
		check(t, err)
		u, err := l.client.UpdateApplication(ctx, a.ID, ApplicationParams{Name: "reset2"})
		check(t, err)
		if u.Description != "" || u.DefaultPriority != 0 {
			t.Errorf("not reset: %+v", u)
		}
		check(t, l.admin.DeleteApplication(ctx, a.ID))
	})

	t.Run("send with extras and with a client token", func(t *testing.T) {
		m, err := l.sender.SendMessage(ctx, MessageParams{
			Message:  "**done**",
			Title:    "backup",
			Priority: Priority(6),
			Extras: Extras{
				ExtrasDisplay:      DisplayExtras{ContentType: "text/markdown"},
				ExtrasNotification: NotificationExtras{Click: &ClickAction{URL: "https://example.com"}},
				ExtrasAction:       ActionExtras{Buttons: []ActionButton{{Label: "Open", HTTP: HTTPAction{Method: "GET", URL: "https://example.com"}}}},
			},
		})
		check(t, err)
		if m.AppID != l.app.ID || m.Priority != 6 {
			t.Errorf("sent %+v", m)
		}
		if d, _ := m.Extras[ExtrasDisplay].(map[string]any); d["contentType"] != "text/markdown" {
			t.Errorf("extras %v", m.Extras)
		}
		d, err := l.sender.SendMessage(ctx, MessageParams{Message: "default prio"})
		check(t, err)
		if d.Priority != 4 || d.Title != "sdk-it" {
			t.Errorf("defaults %+v", d)
		}
		vc, err := l.client.SendMessage(ctx, MessageParams{Message: "from client", AppID: l.app.ID})
		check(t, err)
		if vc.AppID != l.app.ID {
			t.Errorf("via client %+v", vc)
		}
	})

	t.Run("paging", func(t *testing.T) {
		other, err := l.client.CreateApplication(ctx, ApplicationParams{Name: "other"})
		check(t, err)
		otherSender := must(New(l.url, Options{AppToken: other.Token}))
		for i := 0; i < 25; i++ {
			_, err := l.sender.SendMessage(ctx, MessageParams{Message: fmt.Sprintf("p%d", i)})
			check(t, err)
		}
		for i := 0; i < 3; i++ {
			_, err := otherSender.SendMessage(ctx, MessageParams{Message: fmt.Sprintf("o%d", i)})
			check(t, err)
		}
		first, err := l.client.Messages(ctx, ListMessagesOptions{Limit: 10})
		check(t, err)
		if len(first.Messages) != 10 || first.Paging.Since != first.Messages[9].ID {
			t.Errorf("first page %+v", first.Paging)
		}
		if !regexp.MustCompile(`^/message\?limit=10&since=\d+$`).MatchString(first.Paging.Next) {
			t.Errorf("Gotify 3 next should be relative, got %q", first.Paging.Next)
		}
		var all []int64
		seen := map[int64]bool{}
		check(t, l.client.EachMessage(ctx, EachMessageOptions{PageSize: 10}, func(m Message) bool {
			if len(all) > 0 && m.ID >= all[len(all)-1] {
				t.Errorf("not newest first at %d", m.ID)
			}
			if seen[m.ID] {
				t.Errorf("duplicate %d", m.ID)
			}
			seen[m.ID] = true
			all = append(all, m.ID)
			return true
		}))
		if len(all) < 28 {
			t.Errorf("walked %d messages", len(all))
		}
		var per []string
		check(t, l.client.EachMessage(ctx, EachMessageOptions{AppID: other.ID, PageSize: 2}, func(m Message) bool {
			per = append(per, m.Message)
			return true
		}))
		if strings.Join(per, ",") != "o2,o1,o0" {
			t.Errorf("per app %v", per)
		}
		ap, err := l.client.Messages(ctx, ListMessagesOptions{AppID: other.ID, Limit: 2})
		check(t, err)
		if !regexp.MustCompile(fmt.Sprintf(`^/application/%d/message\?limit=2&since=\d+$`, other.ID)).MatchString(ap.Paging.Next) {
			t.Errorf("app next %q", ap.Paging.Next)
		}
		check(t, l.client.DeleteAppMessages(ctx, other.ID))
		empty, err := l.client.Messages(ctx, ListMessagesOptions{AppID: other.ID})
		check(t, err)
		if len(empty.Messages) != 0 {
			t.Error("app messages not deleted")
		}
		check(t, l.admin.DeleteApplication(ctx, other.ID))
	})

	t.Run("delete messages", func(t *testing.T) {
		m, err := l.sender.SendMessage(ctx, MessageParams{Message: "delete me"})
		check(t, err)
		check(t, l.client.DeleteMessage(ctx, m.ID))
		wantErr(t, l.client.DeleteMessage(ctx, m.ID), ErrNotFound)
		check(t, l.client.DeleteAllMessages(ctx))
		p, err := l.client.Messages(ctx, ListMessagesOptions{})
		check(t, err)
		if len(p.Messages) != 0 {
			t.Error("messages left")
		}
	})

	for _, tc := range []struct {
		name string
		opts Options
	}{
		{"client token", Options{ClientToken: l.info.Token}},
		{"basic auth", Options{Username: l.user, Password: l.pass}},
	} {
		t.Run("stream with "+tc.name, func(t *testing.T) {
			c := must(New(l.url, tc.opts))
			opened := make(chan struct{}, 4)
			s, err := c.Stream(ctx, StreamOptions{InitialDelay: 100 * time.Millisecond, OnOpen: func() { opened <- struct{}{} }})
			check(t, err)
			defer s.Close()
			select {
			case <-opened:
			case <-time.After(10 * time.Second):
				t.Fatal("stream did not open")
			}
			sent, err := l.sender.SendMessage(ctx, MessageParams{Message: "live " + tc.name, Priority: Priority(2)})
			check(t, err)
			select {
			case m := <-s.Messages():
				if m.ID != sent.ID || m.Message != sent.Message {
					t.Errorf("got %+v", m)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("no live message")
			}
			check(t, s.Close())
			if s.Err() != nil {
				t.Errorf("Err %v", s.Err())
			}
		})
	}

	for _, tc := range []struct {
		name string
		opts Options
	}{
		{"bogus token", Options{ClientToken: "Cnot-a-token"}},
		{"wrong password", Options{Username: l.user, Password: "wrong-password"}},
	} {
		t.Run("stream with "+tc.name+" ends unauthorized", func(t *testing.T) {
			c := must(New(l.url, tc.opts))
			s, err := c.Stream(ctx, StreamOptions{InitialDelay: 50 * time.Millisecond, MaxDelay: 200 * time.Millisecond})
			check(t, err)
			select {
			case <-s.Done():
			case <-time.After(10 * time.Second):
				t.Fatal("stream did not stop")
			}
			wantErr(t, s.Err(), ErrUnauthorized)
		})
	}

	t.Run("stream ends when its client is deleted", func(t *testing.T) {
		tmp, err := l.admin.CreateClient(ctx, ClientParams{Name: "sdk-it-stream"})
		check(t, err)
		c := must(New(l.url, Options{ClientToken: tmp.Token}))
		opened := make(chan struct{}, 4)
		s, err := c.Stream(ctx, StreamOptions{InitialDelay: 50 * time.Millisecond, MaxDelay: 200 * time.Millisecond, OnOpen: func() { opened <- struct{}{} }})
		check(t, err)
		<-opened
		check(t, l.admin.DeleteClient(ctx, tmp.ID))
		select {
		case <-s.Done():
		case <-time.After(15 * time.Second):
			t.Fatal("stream did not stop")
		}
		wantErr(t, s.Err(), ErrUnauthorized)
	})

	t.Run("stream catches up after a reconnect", func(t *testing.T) {
		// Stream through a TCP proxy we can cut. Messages sent while it is
		// down should arrive in order after the reconnect.
		px := newCutProxy(t, l.url)
		c := must(New(px.url, Options{ClientToken: l.info.Token}))
		opened := make(chan struct{}, 4)
		s, err := c.Stream(ctx, StreamOptions{InitialDelay: 300 * time.Millisecond, MaxDelay: 300 * time.Millisecond, OnOpen: func() { opened <- struct{}{} }})
		check(t, err)
		defer s.Close()
		<-opened
		a, err := l.sender.SendMessage(ctx, MessageParams{Message: "before"})
		check(t, err)
		if m := <-s.Messages(); m.ID != a.ID {
			t.Fatalf("got %+v", m)
		}
		px.cut(true)
		var want []int64
		for i := 0; i < 3; i++ {
			m, err := l.sender.SendMessage(ctx, MessageParams{Message: fmt.Sprintf("missed %d", i)})
			check(t, err)
			want = append(want, m.ID)
		}
		px.cut(false)
		select {
		case <-opened:
		case <-time.After(15 * time.Second):
			t.Fatal("did not reconnect")
		}
		for _, id := range want {
			select {
			case m := <-s.Messages():
				if m.ID != id {
					t.Errorf("got %d, want %d", m.ID, id)
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("missed message %d not delivered", id)
			}
		}
	})

	t.Run("logout deletes its own client", func(t *testing.T) {
		tmp, err := l.admin.CreateClient(ctx, ClientParams{Name: "sdk-it-logout"})
		check(t, err)
		c := must(New(l.url, Options{ClientToken: tmp.Token}))
		check(t, c.Logout(ctx))
		clients, err := l.admin.Clients(ctx)
		check(t, err)
		for _, x := range clients {
			if x.ID == tmp.ID {
				_ = l.admin.DeleteClient(ctx, tmp.ID)
				t.Fatalf("client %d still there after Logout", tmp.ID)
			}
		}
		_, err = c.CurrentUser(ctx)
		wantErr(t, err, ErrUnauthorized)
	})

	t.Run("elevation", func(t *testing.T) {
		victim, err := l.client.CreateApplication(ctx, ApplicationParams{Name: "elevate-me"})
		check(t, err)
		err = l.client.DeleteApplication(ctx, victim.ID)
		wantErr(t, err, ErrElevationRequired)
		var ge *Error
		if !errors.As(err, &ge) || ge.Status != 403 {
			t.Errorf("status %v", err)
		}
		_, err = l.client.RotateApplicationToken(ctx, victim.ID)
		wantErr(t, err, ErrElevationRequired)
		_, err = l.client.Users(ctx)
		wantErr(t, err, ErrElevationRequired)
		_, err = l.client.CreateUser(ctx, CreateUserParams{Name: "nope", Pass: "x"})
		wantErr(t, err, ErrElevationRequired)

		check(t, l.admin.ElevateClient(ctx, l.info.ID, 2*time.Minute))
		me, err := l.client.CurrentUser(ctx)
		check(t, err)
		if me.ElevatedUntil == nil {
			t.Error("not elevated")
		}
		check(t, l.client.DeleteApplication(ctx, victim.ID))
		us, err := l.client.Users(ctx)
		check(t, err)
		if len(us) < 1 {
			t.Error("no users")
		}
		check(t, l.admin.ElevateClient(ctx, l.info.ID, -time.Second))
		me, err = l.client.CurrentUser(ctx)
		check(t, err)
		if me.ElevatedUntil != nil {
			t.Error("still elevated")
		}
		_, err = l.client.Users(ctx)
		wantErr(t, err, ErrElevationRequired)
	})

	t.Run("rotate token", func(t *testing.T) {
		a, err := l.client.CreateApplication(ctx, ApplicationParams{Name: "rotate"})
		check(t, err)
		fresh, err := l.admin.RotateApplicationToken(ctx, a.ID)
		check(t, err)
		if fresh == a.Token {
			t.Fatal("same token")
		}
		_, err = must(New(l.url, Options{AppToken: a.Token})).SendMessage(ctx, MessageParams{Message: "old"})
		wantErr(t, err, ErrUnauthorized)
		m, err := must(New(l.url, Options{AppToken: fresh})).SendMessage(ctx, MessageParams{Message: "new"})
		check(t, err)
		if m.AppID != a.ID {
			t.Errorf("sent as %d", m.AppID)
		}
		check(t, l.admin.DeleteApplication(ctx, a.ID))
	})

	t.Run("image", func(t *testing.T) {
		a, err := l.client.UploadApplicationImage(ctx, l.app.ID, "dot.png", bytes.NewReader(tinyPNG))
		check(t, err)
		if !regexp.MustCompile(`^image/.+\.png$`).MatchString(a.Image) {
			t.Errorf("image %q", a.Image)
		}
		res, err := http.Get(l.client.ImageURL(*a))
		check(t, err)
		res.Body.Close()
		if res.StatusCode != 200 {
			t.Errorf("image fetch %d", res.StatusCode)
		}
		_, err = l.client.UploadApplicationImage(ctx, l.app.ID, "x.png", strings.NewReader("not an image"))
		var ge *Error
		if !errors.As(err, &ge) || ge.Status != 400 {
			t.Errorf("bad image: %v", err)
		}
		cleared, err := l.client.DeleteApplicationImage(ctx, l.app.ID)
		check(t, err)
		if cleared.Image != "static/defaultapp.png" {
			t.Errorf("cleared %q", cleared.Image)
		}
	})

	t.Run("users and password", func(t *testing.T) {
		name := fmt.Sprintf("sdk-it-%d", time.Now().UnixNano())
		u, err := l.admin.CreateUser(ctx, CreateUserParams{Name: name, Pass: "first-pass-1"})
		check(t, err)
		if u.Admin {
			t.Error("admin")
		}
		g, err := l.admin.User(ctx, u.ID)
		check(t, err)
		if g.Name != name {
			t.Errorf("user %+v", g)
		}
		us, err := l.admin.Users(ctx)
		check(t, err)
		var found bool
		for _, x := range us {
			found = found || x.ID == u.ID
		}
		if !found {
			t.Error("user not listed")
		}
		r, err := l.admin.UpdateUser(ctx, u.ID, UpdateUserParams{Name: name + "-x"})
		check(t, err)
		if r.Name != name+"-x" {
			t.Errorf("renamed %+v", r)
		}
		self := must(New(l.url, Options{Username: name + "-x", Password: "first-pass-1"}))
		check(t, self.ChangePassword(ctx, "second-pass-2"))
		_, err = self.CurrentUser(ctx)
		wantErr(t, err, ErrUnauthorized)
		again := must(New(l.url, Options{Username: name + "-x", Password: "second-pass-2"}))
		me, err := again.CurrentUser(ctx)
		check(t, err)
		if me.ID != u.ID {
			t.Errorf("me %+v", me)
		}
		check(t, l.admin.DeleteUser(ctx, u.ID))
		_, err = l.admin.User(ctx, u.ID)
		wantErr(t, err, ErrNotFound)
	})

	t.Run("client expiry kept on update; raw Do", func(t *testing.T) {
		c, err := l.admin.CreateClient(ctx, ClientParams{Name: "sdk-it-exp", ExpiresAfterInactivitySeconds: Seconds(3600)})
		check(t, err)
		if c.ExpiresAfterInactivitySeconds != 3600 {
			t.Errorf("created %+v", c)
		}
		u, err := l.admin.UpdateClient(ctx, c.ID, ClientParams{Name: "sdk-it-exp2"})
		check(t, err)
		if u.Name != "sdk-it-exp2" || u.ExpiresAfterInactivitySeconds != 3600 {
			t.Errorf("updated %+v", u)
		}
		m, err := l.sender.SendMessage(ctx, MessageParams{Message: "raw delete"})
		check(t, err)
		check(t, l.client.Do(ctx, "DELETE", fmt.Sprintf("/message/%d", m.ID), nil, nil, nil, AuthClient))
		check(t, l.admin.Do(ctx, "DELETE", fmt.Sprintf("/client/%d", c.ID), nil, nil, nil, AuthElevated))
		cl, err := l.admin.Clients(ctx)
		check(t, err)
		for _, x := range cl {
			if x.ID == c.ID {
				t.Error("client not deleted")
			}
		}
	})

	t.Run("plugins empty", func(t *testing.T) {
		p, err := l.client.Plugins(ctx)
		check(t, err)
		if len(p) != 0 {
			t.Errorf("plugins %v", p)
		}
	})

	t.Run("errors", func(t *testing.T) {
		_, err := must(New(l.url, Options{ClientToken: "Cnot-a-token"})).Applications(ctx)
		wantErr(t, err, ErrUnauthorized)
		var ge *Error
		if !errors.As(err, &ge) || ge.Body == nil || ge.Body.ErrorCode != 401 {
			t.Errorf("body %+v", ge)
		}
		_, err = l.client.UpdateApplication(ctx, 999999, ApplicationParams{Name: "x"})
		wantErr(t, err, ErrNotFound)
		_, err = l.client.CreateApplication(ctx, ApplicationParams{})
		if !errors.As(err, &ge) || ge.Status != 400 || !strings.Contains(strings.ToLower(ge.Description), "name") {
			t.Errorf("empty name: %v", err)
		}
	})
}

// cutProxy forwards TCP to the Gotify server and can drop every connection.
type cutProxy struct {
	url   string
	ln    net.Listener
	mu    sync.Mutex
	down  bool
	conns []net.Conn
}

func newCutProxy(t *testing.T, target string) *cutProxy {
	t.Helper()
	u, err := url.Parse(target)
	check(t, err)
	if u.Scheme != "http" {
		t.Skip("cut proxy needs an http GOTIFY_URL")
	}
	host := u.Host
	if u.Port() == "" {
		host += ":80"
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	check(t, err)
	p := &cutProxy{url: "http://" + ln.Addr().String() + u.Path, ln: ln}
	t.Cleanup(func() { ln.Close(); p.cut(true) })
	go func() {
		for {
			in, err := ln.Accept()
			if err != nil {
				return
			}
			p.mu.Lock()
			if p.down {
				p.mu.Unlock()
				in.Close()
				continue
			}
			out, err := net.Dial("tcp", host)
			if err != nil {
				p.mu.Unlock()
				in.Close()
				continue
			}
			p.conns = append(p.conns, in, out)
			p.mu.Unlock()
			go func() { _, _ = io.Copy(out, in); out.Close() }()
			go func() { _, _ = io.Copy(in, out); in.Close() }()
		}
	}()
	return p
}

// cut drops every open connection and refuses new ones while down is true.
func (p *cutProxy) cut(down bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.down = down
	if down {
		for _, c := range p.conns {
			c.Close()
		}
		p.conns = nil
	}
}
