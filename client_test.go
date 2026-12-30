package gotify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newTest(t *testing.T, h http.HandlerFunc, opts Options) (*Client, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := New(srv.URL, opts)
	if err != nil {
		t.Fatal(err)
	}
	return c, srv
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func TestNewValidates(t *testing.T) {
	bad := []string{"", "ftp://x", "http://", "http://u:p@x", "http://x/?a=1", "http://x/#f", "::"}
	for _, u := range bad {
		if _, err := New(u, Options{}); err == nil {
			t.Errorf("New(%q) should fail", u)
		}
	}
	if _, err := New("http://x", Options{Username: "a:b", Password: "p"}); err == nil {
		t.Error("username with colon should fail")
	}
	if _, err := New("http://x", Options{Password: "p"}); err == nil {
		t.Error("password without username should fail")
	}
	c, err := New(" https://example.com/gotify/ ", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if c.BaseURL() != "https://example.com/gotify" {
		t.Errorf("BaseURL = %q", c.BaseURL())
	}
	if got := c.ImageURL(Application{Image: "image/a.png"}); got != "https://example.com/gotify/image/a.png" {
		t.Errorf("ImageURL = %q", got)
	}
}

func TestAuthHeaders(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]http.Header{}
	h := func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.Method+" "+r.URL.Path] = r.Header.Clone()
		mu.Unlock()
		switch r.URL.Path {
		case "/message":
			writeJSON(w, 200, map[string]any{"id": 1, "appid": 2, "message": "x"})
		case "/application/3":
			w.WriteHeader(200)
		default:
			writeJSON(w, 200, map[string]any{})
		}
	}
	both := Options{AppToken: "Aapp", ClientToken: "Cclient", Username: "admin", Password: "pw", Header: http.Header{"X-Proxy": {"p"}}}
	c, _ := newTest(t, h, both)
	ctx := context.Background()
	if _, err := c.SendMessage(ctx, MessageParams{Message: "hi"}); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteApplication(ctx, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CurrentUser(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Version(ctx); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if got := seen["POST /message"].Get("X-Gotify-Key"); got != "Aapp" {
		t.Errorf("send used %q", got)
	}
	if got := seen["DELETE /application/3"]; got.Get("Authorization") == "" || got.Get("X-Gotify-Key") != "" {
		t.Errorf("elevated call should use Basic auth only, got %v", got)
	}
	if got := seen["GET /current/user"].Get("X-Gotify-Key"); got != "Cclient" {
		t.Errorf("client call used %q", got)
	}
	v := seen["GET /version"]
	if v.Get("X-Gotify-Key") != "" || v.Get("Authorization") != "" {
		t.Error("version should send no credential")
	}
	if v.Get("X-Proxy") != "p" {
		t.Error("extra header missing")
	}
}

func TestMissingCredentials(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) { t.Error("no request expected") }, Options{})
	ctx := context.Background()
	if _, err := c.Applications(ctx); err == nil {
		t.Error("Applications without credentials should fail")
	}
	if _, err := c.SendMessage(ctx, MessageParams{Message: "x"}); err == nil {
		t.Error("send without app token or appid should fail")
	}
	if _, err := c.SendMessage(ctx, MessageParams{}); err == nil {
		t.Error("empty message should fail")
	}
	if _, err := c.Stream(ctx, StreamOptions{}); err == nil {
		t.Error("Stream without credentials should fail")
	}
	if err := c.DeleteMessage(ctx, 0); err == nil {
		t.Error("id 0 should fail")
	}
	if err := c.ElevateClient(ctx, 1, 500*time.Millisecond); err == nil {
		t.Error("sub-second elevation should fail")
	}
}

func TestLogout(t *testing.T) {
	const token = "C-test-token"
	var called atomic.Bool
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		called.Store(true)
		if r.Method != http.MethodPost || r.URL.Path != "/auth/logout" {
			t.Errorf("got %s %s, want POST /auth/logout", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("X-Gotify-Key"); got != token {
			t.Errorf("X-Gotify-Key = %q, want %q", got, token)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("reading request body: %v", err)
		} else if len(body) != 0 {
			t.Errorf("got body %q, want empty body", body)
		}
		w.WriteHeader(http.StatusOK)
	}, Options{ClientToken: token})
	if err := c.Logout(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !called.Load() {
		t.Error("Logout returned success without sending a request")
	}
}

func TestLogoutRequiresClientToken(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("Logout sent a request with only Basic auth configured")
	}, Options{Username: "test-user", Password: "test-password"})
	if err := c.Logout(context.Background()); err == nil {
		t.Error("Logout without a client token should fail")
	}
}

func TestPublicSignUpSendsNoCredential(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("X-Gotify-Key") != "" {
			t.Error("credential sent")
		}
		var u CreateUserParams
		_ = json.NewDecoder(r.Body).Decode(&u)
		writeJSON(w, 200, User{ID: 5, Name: u.Name})
	}, Options{})
	u, err := c.CreateUser(context.Background(), CreateUserParams{Name: "new", Pass: "pw"})
	if err != nil || u.ID != 5 {
		t.Fatal(u, err)
	}
}

func TestErrors(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/application":
			writeJSON(w, 401, ErrorBody{"Unauthorized", 401, "you need to provide a valid access token or user credentials to access this api"})
		case "/application/4":
			writeJSON(w, 403, ErrorBody{"Forbidden", 403, "client is not elevated"})
		case "/user":
			writeJSON(w, 403, ErrorBody{"Forbidden", 403, "you are not allowed to access this api"})
		case "/message/9":
			writeJSON(w, 404, ErrorBody{"Not Found", 404, "message does not exist"})
		default:
			w.WriteHeader(502)
			_, _ = io.WriteString(w, "<html>bad gateway</html>")
		}
	}, Options{ClientToken: "C"})
	ctx := context.Background()
	_, err := c.Applications(ctx)
	if !errors.Is(err, ErrUnauthorized) {
		t.Errorf("want ErrUnauthorized, got %v", err)
	}
	var ge *Error
	if !errors.As(err, &ge) || ge.Body == nil || ge.Body.ErrorCode != 401 {
		t.Errorf("body not parsed: %+v", ge)
	}
	err = c.DeleteApplication(ctx, 4)
	if !errors.Is(err, ErrElevationRequired) || !errors.Is(err, ErrForbidden) {
		t.Errorf("want elevation error, got %v", err)
	}
	_, err = c.Users(ctx)
	if !errors.Is(err, ErrForbidden) || errors.Is(err, ErrElevationRequired) {
		t.Errorf("want plain forbidden, got %v", err)
	}
	if err := c.DeleteMessage(ctx, 9); !errors.Is(err, ErrNotFound) {
		t.Errorf("want not found, got %v", err)
	}
	_, err = c.Plugins(ctx)
	if !errors.As(err, &ge) || ge.Status != 502 || ge.Body != nil || !strings.Contains(ge.Description, "bad gateway") {
		t.Errorf("non-JSON error: %v", err)
	}
}

func TestRedirects(t *testing.T) {
	var leaked bool
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Gotify-Key") != "" {
			leaked = true
		}
		writeJSON(w, 200, []Application{})
	}))
	defer other.Close()
	c, srv := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/application":
			http.Redirect(w, r, other.URL+"/application", http.StatusFound)
		case "/client":
			http.Redirect(w, r, "/moved/client", http.StatusTemporaryRedirect)
		case "/moved/client":
			if r.Header.Get("X-Gotify-Key") != "C" {
				t.Error("token missing after same-origin redirect")
			}
			writeJSON(w, 200, []ClientInfo{{ID: 1, Name: "a"}})
		}
	}, Options{ClientToken: "C"})
	_ = srv
	ctx := context.Background()
	if _, err := c.Applications(ctx); err == nil || !strings.Contains(err.Error(), "another origin") {
		t.Errorf("cross-origin redirect should fail, got %v", err)
	}
	if leaked {
		t.Error("token sent to another origin")
	}
	cl, err := c.Clients(ctx)
	if err != nil || len(cl) != 1 {
		t.Errorf("same-origin redirect: %v %v", cl, err)
	}
}

func TestEachMessagePaging(t *testing.T) {
	// 7 messages, IDs 7..1, pages of 3 with Gotify 3 style relative next.
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/application/2/message" {
			t.Errorf("path %s", r.URL.Path)
		}
		limit := 3
		since := int64(1 << 40)
		if s := r.URL.Query().Get("since"); s != "" {
			_ = json.Unmarshal([]byte(s), &since)
		}
		var msgs []Message
		for id := int64(7); id >= 1 && len(msgs) < limit; id-- {
			if id < since {
				msgs = append(msgs, Message{ID: id, AppID: 2})
			}
		}
		p := Paging{Size: len(msgs), Limit: limit}
		if len(msgs) == limit && msgs[len(msgs)-1].ID > 1 {
			p.Since = msgs[len(msgs)-1].ID
			p.Next = "/application/2/message?limit=3&since=" + string(rune('0'+p.Since))
		}
		writeJSON(w, 200, PagedMessages{Paging: p, Messages: msgs})
	}, Options{ClientToken: "C"})
	var ids []int64
	err := c.EachMessage(context.Background(), EachMessageOptions{AppID: 2, PageSize: 3}, func(m Message) bool {
		ids = append(ids, m.ID)
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 7 || ids[0] != 7 || ids[6] != 1 {
		t.Errorf("ids = %v", ids)
	}
	ids = nil
	_ = c.EachMessage(context.Background(), EachMessageOptions{AppID: 2, PageSize: 3}, func(m Message) bool {
		ids = append(ids, m.ID)
		return len(ids) < 4
	})
	if len(ids) != 4 {
		t.Errorf("stop early: %v", ids)
	}
	if err := c.EachMessage(context.Background(), EachMessageOptions{PageSize: 201}, func(Message) bool { return true }); err == nil {
		t.Error("PageSize 201 should fail")
	}
}

func TestEachMessageStuck(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, PagedMessages{Paging: Paging{Next: "/message?since=5", Since: 5, Size: 1}, Messages: []Message{{ID: 6}}})
	}, Options{ClientToken: "C"})
	err := c.EachMessage(context.Background(), EachMessageOptions{}, func(Message) bool { return true })
	if !errors.Is(err, ErrPagingStuck) {
		t.Errorf("want ErrPagingStuck, got %v", err)
	}
}

func TestSendMessageBody(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		var got map[string]any
		_ = json.NewDecoder(r.Body).Decode(&got)
		if got["appid"] != float64(3) || got["priority"] != float64(0) || got["title"] != nil {
			t.Errorf("body %v", got)
		}
		ex := got["extras"].(map[string]any)["client::display"].(map[string]any)
		if ex["contentType"] != "text/markdown" {
			t.Errorf("extras %v", got["extras"])
		}
		writeJSON(w, 200, Message{ID: 1, AppID: 3, Date: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)})
	}, Options{ClientToken: "C"})
	m, err := c.SendMessage(context.Background(), MessageParams{
		Message:  "x",
		Priority: Priority(0),
		AppID:    3,
		Extras:   Extras{ExtrasDisplay: DisplayExtras{ContentType: "text/markdown"}},
	})
	if err != nil || m.AppID != 3 || m.Date.Year() != 2026 {
		t.Fatal(m, err)
	}
}

func TestRotateElevateUpload(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/application/2/security":
			var b map[string]bool
			_ = json.NewDecoder(r.Body).Decode(&b)
			if r.Method != "PUT" || !b["regenerateToken"] {
				t.Errorf("rotate %s %v", r.Method, b)
			}
			writeJSON(w, 200, map[string]any{"regenerateToken": map[string]string{"token": "Anew"}})
		case "/client/4/elevate":
			var b map[string]int64
			_ = json.NewDecoder(r.Body).Decode(&b)
			if b["durationSeconds"] != 90 {
				t.Errorf("elevate %v", b)
			}
		case "/application/2/image":
			mt, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if mt != "multipart/form-data" {
				t.Errorf("content type %s", mt)
			}
			mr := multipart.NewReader(r.Body, params["boundary"])
			p, err := mr.NextPart()
			if err != nil {
				t.Fatal(err)
			}
			data, _ := io.ReadAll(p)
			if p.FormName() != "file" || p.FileName() != "dot.png" || p.Header.Get("Content-Type") != "image/png" || !bytes.Equal(data, []byte("PNG")) {
				t.Errorf("part %v %q", p.Header, data)
			}
			writeJSON(w, 200, Application{ID: 2, Image: "image/x.png"})
		}
	}, Options{Username: "admin", Password: "pw"})
	ctx := context.Background()
	tok, err := c.RotateApplicationToken(ctx, 2)
	if err != nil || tok != "Anew" {
		t.Fatal(tok, err)
	}
	if err := c.ElevateClient(ctx, 4, 90*time.Second); err != nil {
		t.Fatal(err)
	}
	a, err := c.UploadApplicationImage(ctx, 2, "dot.png", strings.NewReader("PNG"))
	if err != nil || a.Image != "image/x.png" {
		t.Fatal(a, err)
	}
	if _, err := c.UploadApplicationImage(ctx, 2, "dot.svg", strings.NewReader("x")); err == nil {
		t.Error("svg should be refused")
	}
}

func TestPlugins(t *testing.T) {
	const yaml = "settings:\n  greeting: hello\n"
	var mu sync.Mutex
	var requests []string
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		route := r.Method + " " + r.URL.Path
		mu.Lock()
		requests = append(requests, route)
		mu.Unlock()
		if got := r.Header.Get("X-Gotify-Key"); got != "Cclient" {
			t.Errorf("%s: got client token %q", route, got)
		}
		switch route {
		case "POST /plugin/3/enable", "POST /plugin/3/disable":
			w.WriteHeader(http.StatusOK)
		case "GET /plugin/3/config":
			w.Header().Set("Content-Type", "application/x-yaml")
			_, _ = io.WriteString(w, yaml)
		case "POST /plugin/3/config":
			if got := r.Header.Get("Content-Type"); got != "application/x-yaml" {
				t.Errorf("config Content-Type = %q", got)
			}
			if body, err := io.ReadAll(r.Body); err != nil || string(body) != yaml {
				t.Errorf("config body = %q, err = %v", body, err)
			}
		case "GET /plugin/3/display":
			writeJSON(w, 200, "# hello")
		default:
			http.NotFound(w, r)
		}
	}, Options{ClientToken: "Cclient", Username: "user", Password: "pw"})

	ctx := context.Background()
	var want []string
	for _, tc := range []struct {
		route string
		call  func(int64) error
	}{
		{"POST /plugin/3/enable", func(id int64) error { return c.EnablePlugin(ctx, id) }},
		{"POST /plugin/3/disable", func(id int64) error { return c.DisablePlugin(ctx, id) }},
		{"GET /plugin/3/config", func(id int64) error {
			got, err := c.PluginConfig(ctx, id)
			if err == nil && got != yaml {
				t.Errorf("PluginConfig = %q, want %q", got, yaml)
			}
			return err
		}},
		{"POST /plugin/3/config", func(id int64) error { return c.UpdatePluginConfig(ctx, id, yaml) }},
		{"GET /plugin/3/display", func(id int64) error {
			got, err := c.PluginDisplay(ctx, id)
			if err == nil && got != "# hello" {
				t.Errorf("PluginDisplay = %q, want %q", got, "# hello")
			}
			return err
		}},
	} {
		if err := tc.call(3); err != nil {
			t.Fatalf("%s: %v", tc.route, err)
		}
		if err := tc.call(4); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s with missing plugin: got %v, want ErrNotFound", tc.route, err)
		}
		want = append(want, tc.route, strings.Replace(tc.route, "/3/", "/4/", 1))
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(requests, want) {
		t.Errorf("requests = %v, want %v", requests, want)
	}
}

func TestHealth500(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 500, Health{Health: "orange", Database: "red"})
	}, Options{})
	h, err := c.Health(context.Background())
	if err != nil || h.Database != "red" {
		t.Fatal(h, err)
	}
}

func TestDoRaw(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("a") != "b" {
			t.Error("query missing")
		}
		w.WriteHeader(204)
	}, Options{ClientToken: "C"})
	var out map[string]any
	if err := c.Do(context.Background(), "DELETE", "/x", map[string][]string{"a": {"b"}}, nil, &out, AuthClient); err != nil {
		t.Fatal(err)
	}
	if err := c.Do(context.Background(), "GET", "x", nil, nil, nil, AuthClient); err == nil {
		t.Error("relative path should fail")
	}
}

func TestNullListsBecomeEmpty(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "null")
	}, Options{ClientToken: "C"})
	p, err := c.Plugins(context.Background())
	if err != nil || p == nil || len(p) != 0 {
		t.Fatal(p, err)
	}
}

func TestRedirectChangingMethodRefused(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/message" {
			http.Redirect(w, r, "/message/", http.StatusFound)
			return
		}
		writeJSON(w, 200, PagedMessages{})
	}, Options{AppToken: "A"})
	_, err := c.SendMessage(context.Background(), MessageParams{Message: "x"})
	if err == nil || !strings.Contains(err.Error(), "redirected POST") {
		t.Errorf("want refused redirect, got %v", err)
	}
}
