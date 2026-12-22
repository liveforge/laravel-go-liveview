package live

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

type postPage struct {
	Saved  string
	Calls  int
	Hidden bool
}

func (*postPage) Template() string { return "postpage" }

type postInput struct{ Name string }

func (p *postPage) Save(ctx context.Context, in postInput) error {
	p.Calls++
	if in.Name == "down" {
		return &PublicError{Msg: "The store is down."}
	}
	if in.Name != "good" {
		return Invalid("name", "Invalid name")
	}
	p.Saved = in.Name
	for _, file := range FormFiles(ctx, "photo") {
		p.Saved += file.Filename
	}
	return nil
}
func (p *postPage) Hide(context.Context) error { p.Hidden = true; return nil }

const postTemplate = `{{if not .Hidden}}<form method="post" @submit="Save"><input name="name"><input type="password" name="password"><span>{{error "name"}}</span><button>Save</button></form>{{end}}<b>{{.Saved}}</b><button @click="Hide">Hide</button>`

func postFixture(t *testing.T) (*Engine, *Session, *httptest.ResponseRecorder, postBinding) {
	t.Helper()
	e, err := engineWith(t, map[string]string{"postpage.html": postTemplate})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	e.Page(Proto(&postPage{})).ServeHTTP(rec, httptest.NewRequest("GET", "/edit", nil))
	b := readPost(t, rec.Body.String())
	return e, pendingOf(e, strings.Split(b.Action, "/")[3]), rec, b
}
func readPost(t *testing.T, doc string) postBinding {
	t.Helper()
	a := regexp.MustCompile(`action="([^"]+)"`).FindStringSubmatch(doc)
	b := regexp.MustCompile(`name="_lv_token" value="([^"]+)"`).FindStringSubmatch(doc)
	if a == nil || b == nil {
		t.Fatalf("missing action or token: %s", doc)
	}
	return postBinding{a[1], b[1]}
}
func postRequest(b postBinding, name string) *http.Request {
	data := url.Values{"_lv_token": {b.Token}, "name": {name}, "password": {"DO-NOT-REFLECT"}, "handler": {"Hide"}, "$args": {"Hide", "bad"}}
	r := httptest.NewRequest("POST", b.Action, strings.NewReader(data.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return r
}
func TestComponentPostNative(t *testing.T) {
	e, s, page, b := postFixture(t)
	w := httptest.NewRecorder()
	e.Runtime().ServeHTTP(w, sameBrowser(postRequest(b, `"><script>evil()`), page))
	doc := w.Body.String()
	if w.Code != 422 || !strings.Contains(doc, "Invalid name") || !strings.Contains(doc, "&lt;script&gt;") || strings.Contains(doc, "DO-NOT-REFLECT") {
		t.Fatalf("%d %s", w.Code, doc)
	}
	next := readPost(t, doc)
	if b == next {
		t.Fatal("action reused")
	}
	for range 2 {
		w = httptest.NewRecorder()
		e.Runtime().ServeHTTP(w, sameBrowser(postRequest(next, "good"), page))
		if w.Code != 303 || w.Header().Get("Location") != "/edit" {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	if p := s.page.(*postPage); p.Calls != 2 || p.Saved != "good" || p.Hidden {
		t.Fatal(p)
	}
}
func TestComponentPostChecks(t *testing.T) {
	e, s, page, b := postFixture(t)
	run := func(r *http.Request, code int) {
		t.Helper()
		w := httptest.NewRecorder()
		e.Runtime().ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%d wanted %d: %s", w.Code, code, w.Body)
		}
	}
	run(postRequest(b, "good"), 410)
	r := sameBrowser(postRequest(b, "good"), page)
	r.Header.Set("Origin", "https://other.example")
	run(r, 403)
	run(sameBrowser(postRequest(postBinding{b.Action, "other"}, "good"), page), 403)
	r = sameBrowser(postRequest(b, "good"), page)
	r.Header.Set("Content-Type", "application/json")
	run(r, 415)
	s.Event(context.Background(), "Hide", nil)
	run(sameBrowser(postRequest(b, "good"), page), 409)
	if s.page.(*postPage).Calls != 0 {
		t.Fatal("ran stale form")
	}
}
func TestComponentPostSocket(t *testing.T) {
	e, s, page, b := postFixture(t)
	v, _ := e.pending.LoadAndDelete(s.id)
	e.sockets.Store(s.id, v)
	s.Render()
	var buf bytes.Buffer
	m := multipart.NewWriter(&buf)
	m.WriteField("_lv_token", b.Token)
	m.WriteField("name", "good")
	f, _ := m.CreateFormFile("photo", "face.txt")
	io.WriteString(f, "file")
	m.Close()
	for range 2 {
		r := sameBrowser(httptest.NewRequest("POST", b.Action, bytes.NewReader(buf.Bytes())), page)
		r.Header.Set("Content-Type", m.FormDataContentType())
		r.Header.Set("Accept", "application/json")
		w := httptest.NewRecorder()
		e.Runtime().ServeHTTP(w, r)
		var msgs []serverMsg
		if json.Unmarshal(w.Body.Bytes(), &msgs) != nil || len(msgs) != 1 || msgs[0].V < 2 || msgs[0].Base != 0 || len(msgs[0].Trees) == 0 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	if p := s.page.(*postPage); p.Calls != 1 || p.Saved != "goodface.txt" {
		t.Fatal(p)
	}
}

// Hold the HTTP request at page middleware while the socket disconnects,
// rejoins and receives an independent server update.
func TestComponentPostReconnect(t *testing.T) {
	e, err := engineWith(t, map[string]string{"postpage.html": postTemplate})
	if err != nil {
		t.Fatal(err)
	}
	e.cfg.Transport = "websocket"
	started, resume := make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	e.cfg.Within = func(_ http.ResponseWriter, r *http.Request, _ string, run func(context.Context)) string {
		if r.Method == "POST" {
			close(started)
			select {
			case <-resume:
			case <-ctx.Done():
				return "/"
			}
		}
		run(r.Context())
		return ""
	}
	srv, id, body := liveServer(t, e, Proto(&postPage{}))
	defer cancel()
	s := pendingOf(e, id)
	join := func() *websocket.Conn {
		c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/_live/ws", nil)
		if err != nil {
			t.Fatal(err)
		}
		if err = wsjson.Write(ctx, c, clientMsg{T: "join", S: id}); err != nil {
			t.Fatal(err)
		}
		var msg serverMsg
		if err = wsjson.Read(ctx, c, &msg); err != nil || msg.T != "render" {
			t.Fatalf("join: %v %+v", err, msg)
		}
		return c
	}
	c := join()
	b := readPost(t, body)
	req, _ := http.NewRequestWithContext(ctx, "POST", srv.URL+b.Action, strings.NewReader(url.Values{"_lv_token": {b.Token}, "name": {"good"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Live-Version", "1")
	reply := make(chan string, 1)
	go func() {
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			reply <- err.Error()
			return
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		reply <- string(data)
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	case data := <-reply:
		t.Fatal(data)
	}
	c.CloseNow()
	for pendingOf(e, id) == nil {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(time.Millisecond):
		}
	}
	c = join()
	defer c.CloseNow()
	s.mu.Lock()
	s.page.(*postPage).Saved = "push"
	trees, err := s.update(ctx, "", nil)
	push := s.stamp(Patch{Trees: trees})
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	s.enqueue(serverMsg{T: "ok", Patch: push})
	var msg serverMsg
	if err = wsjson.Read(ctx, c, &msg); err != nil || msg.V != push.V {
		t.Fatalf("push: %v %+v", err, msg)
	}
	close(resume)
	data := <-reply
	var msgs []serverMsg
	if json.Unmarshal([]byte(data), &msgs) != nil || len(msgs) != 1 || msgs[0].Base != 0 || msgs[0].V <= push.V || !strings.Contains(data, "good") {
		t.Fatal(data)
	}
}

func TestComponentPostKeyedChild(t *testing.T) {
	e, err := engineWith(t, map[string]string{
		"board.html":              stepperFiles["board.html"],
		"components/stepper.html": `<div><form @submit="Inc" method="POST"><button>+</button></form>{{.N}}{{.Children}}</div>`,
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	e.Page(Proto(&board{Rows: []item{{1, "a"}, {2, "b"}}})).ServeHTTP(rec, httptest.NewRequest("GET", "/edit", nil))
	doc := rec.Body.String()
	a := readPost(t, doc)
	b := readPost(t, doc[strings.Index(doc, "</form>")+7:])
	s := pendingOf(e, strings.Split(a.Action, "/")[3])
	s.Render()
	s.Event(context.Background(), "Drop", map[string]any{"id": 1})
	for _, tc := range []struct {
		binding postBinding
		code    int
	}{{a, 409}, {b, 303}} {
		w := httptest.NewRecorder()
		e.Runtime().ServeHTTP(w, sameBrowser(postRequest(tc.binding, "good"), rec))
		if w.Code != tc.code {
			t.Fatalf("got %d want %d: %s", w.Code, tc.code, w.Body)
		}
	}
	if got := s.comps[s.byCID["c2"]].inst.Interface().(*Stepper).N; got != 1 {
		t.Fatal(got)
	}
}

func TestComponentPostValidation(t *testing.T) {
	e, s, page, b := postFixture(t)
	e.cfg.Validate = func(ctx context.Context, v any, raw map[string]any) (map[string][]string, error) {
		if v.(*postInput).Name != "good" || raw["$args"] != nil || raw["_lv_token"] != nil {
			t.Fatal(raw)
		}
		return map[string][]string{"name": {"Not allowed"}}, nil
	}
	w := httptest.NewRecorder()
	e.Runtime().ServeHTTP(w, sameBrowser(postRequest(b, "good"), page))
	if w.Code != 422 || !strings.Contains(w.Body.String(), "Not allowed") || s.page.(*postPage).Calls != 0 {
		t.Fatalf("%d: %s", w.Code, w.Body)
	}
}
func (*postInput) Rules() {}

func TestComponentPostLimitsAndTransports(t *testing.T) {
	e, s, page, b := postFixture(t)
	e.cfg.MaxUpload = 3
	var body bytes.Buffer
	m := multipart.NewWriter(&body)
	m.WriteField("_lv_token", b.Token)
	m.WriteField("name", "good")
	f, _ := m.CreateFormFile("photo", "big.txt")
	io.WriteString(f, "1234")
	m.Close()
	r := sameBrowser(httptest.NewRequest("POST", b.Action, &body), page)
	r.Header.Set("Content-Type", m.FormDataContentType())
	w := httptest.NewRecorder()
	e.Runtime().ServeHTTP(w, r)
	if w.Code != 413 || s.page.(*postPage).Calls != 0 {
		t.Fatalf("oversize upload: %d", w.Code)
	}
	r = sameBrowser(postRequest(b, "good"), page)
	r.URL.Path = "/_live/s/" + s.id
	w = httptest.NewRecorder()
	e.Runtime().ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("JSON endpoint accepted form: %d", w.Code)
	}
	e, err := engineWith(t, map[string]string{"postpage.html": `<form @submit="Save"></form><form action="/orders" method="post"></form>`})
	if err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	e.Page(Proto(&postPage{})).ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	doc := w.Body.String()
	if strings.Contains(doc, "data-lv-http") || !strings.Contains(doc, `lv-submit="Save"`) || !strings.Contains(doc, `lv-form=`) {
		t.Fatal(doc)
	}
}

// Each post gives the form a new action. It is still the same form: a
// later failure that isn't validation keeps the errors it shows.
func TestComponentPostKeepsErrorsAcrossActions(t *testing.T) {
	e, s, page, b := postFixture(t)
	s.Render()
	post := func(b postBinding, name string) {
		t.Helper()
		r := sameBrowser(postRequest(b, name), page)
		r.Header.Set("Accept", "application/json")
		w := httptest.NewRecorder()
		e.Runtime().ServeHTTP(w, r)
		if w.Code != 200 || !s.form("Save").Has("name") {
			t.Fatalf("%s: %d %v %s", name, w.Code, s.errs, w.Body)
		}
	}
	post(b, "bad")
	var next postBinding
	for _, next = range s.posts {
	}
	if next == b {
		t.Fatal("the action was reused")
	}
	post(next, "down")
}
