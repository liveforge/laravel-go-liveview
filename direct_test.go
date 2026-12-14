package live

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"
)

type avatarPage struct {
	Avatar Upload `upload:"direct" accept:"image/*" max:"1MB"`
	Note   Upload
}

func (p *avatarPage) Template() string { return "avatar" }

func TestDirectUpload(t *testing.T) {
	var got FileInfo
	e, err := New(Config{
		Templates: fstest.MapFS{"avatar.html": {Data: []byte(`<div bind:file="Avatar">drop</div><input type="file" bind:file="Note"><b>{{with .Avatar.File}}{{.Key}}{{end}}</b><i>{{.Avatar.Error}}</i>`)}},
		Presign: func(ctx context.Context, f FileInfo) (Presigned, error) {
			got = f
			return Presigned{URL: "https://bucket.example/up/" + f.Name, Headers: map[string]string{"Content-Type": f.Type}, Key: "up/" + f.Name}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var page *avatarPage
	srv, sid, body := liveServer(t, e, func() any { page = &avatarPage{}; return page })
	if !strings.Contains(body, `<div lv-drop="Avatar">drop</div>`) || !strings.Contains(body, "data-lv-presign") {
		t.Fatalf("drop zone: %s", body)
	}
	postMsg(t, srv, sid, clientMsg{T: "join", S: sid})
	presign := func(field, name, size, typ string) map[string]any {
		t.Helper()
		q := url.Values{"field": {field}, "name": {name}, "size": {size}, "type": {typ}}
		req, _ := http.NewRequest("POST", srv.URL+"/_live/s/"+sid+"/presign?"+q.Encode(), nil)
		req.Header.Set("Origin", srv.URL)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var m map[string]any
		json.NewDecoder(res.Body).Decode(&m)
		return m
	}
	if m := presign("Note", "a.txt", "3", "text/plain"); m["plain"] != true {
		t.Fatalf("a plain field: %v", m)
	}
	if m := presign("Avatar", "a.pdf", "3", "application/pdf"); m["error"] != "a.pdf is not an accepted file type" {
		t.Fatalf("type: %v", m)
	}
	if m := presign("Avatar", "a.png", "5000000", "image/png"); m["error"] != "the file is larger than 1MB" {
		t.Fatalf("size: %v", m)
	}
	m := presign("Avatar", "me.png", "300", "image/png")
	if m["url"] != "https://bucket.example/up/me.png" || m["method"] != "PUT" || got.Field != "Avatar" || got.Size != 300 {
		t.Fatalf("presigned: %v %+v", m, got)
	}
	token := m["token"].(string)
	done := postFile(t, srv, sid, "Avatar&token="+token, "", nil, srv.URL)
	if len(done) != 1 || done[0].Error != "" {
		t.Fatalf("finish: %+v", done)
	}
	f := page.Avatar.File()
	if f == nil || f.Key != "up/me.png" || f.Name != "me.png" {
		t.Fatalf("file: %+v", f)
	}
	if _, err := f.Open(); err == nil || !strings.Contains(err.Error(), "straight to storage") {
		t.Fatalf("open: %v", err)
	}
	// A token is good once.
	again := postFile(t, srv, sid, "Avatar&token="+token, "", nil, srv.URL)
	if len(again) != 1 || page.Avatar.Error != "the upload expired; try again" {
		t.Fatalf("again: %+v %q", again, page.Avatar.Error)
	}
}

func TestDirectNeedsPresign(t *testing.T) {
	e, err := New(Config{Templates: fstest.MapFS{"avatar.html": {Data: []byte(`<p></p>`)}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.checkHandlers(&avatarPage{}); err == nil || !strings.Contains(err.Error(), `avatarPage.Avatar is tagged upload:"direct"; set Config.Presign`) {
		t.Fatalf("got %v", err)
	}
}
