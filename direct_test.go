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

type scanPage struct {
	Scan  Upload `upload:"direct" accept:".png" max:"1KB"`
	Other Upload `upload:"direct"`
}

func (p *scanPage) Template() string { return "scan" }

// A direct upload is signed with a type its rules accept and a key the
// server picks, and StatUpload refuses (and DeleteUpload removes) a
// stored file other than the one signed.
func TestDirectUploadChecks(t *testing.T) {
	var got FileInfo
	var stored Stored
	var deleted []string
	e, err := New(Config{
		Templates: fstest.MapFS{"scan.html": {Data: []byte(`<input type="file" bind:file="Scan"><input type="file" bind:file="Other"><b>{{with .Scan.File}}{{.Key}}{{end}}</b>`)}},
		Presign: func(ctx context.Context, f FileInfo) (Presigned, error) {
			got = f
			return Presigned{URL: "https://bucket.example/" + f.ID, Key: "scans/" + f.ID}, nil
		},
		StatUpload: func(ctx context.Context, key string) (Stored, error) { return stored, nil },
		DeleteUpload: func(ctx context.Context, key string) error {
			deleted = append(deleted, key)
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var page *scanPage
	srv, sid, _ := liveServer(t, e, func() any { page = &scanPage{}; return page })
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
	for _, size := range []string{"", "x", "-1"} {
		if m := presign("Scan", "a.png", size, "image/png"); m["error"] != "The upload failed. Try again." {
			t.Fatalf("size %q: %v", size, m)
		}
	}
	// Accepted by its extension, a .png the browser calls text/html is
	// signed as image/png, and the browser is told to send that type.
	m := presign("Scan", "../../a.png", "500", "text/html; charset=utf-8")
	if got.Type != "image/png" || got.Max != 1024 || got.Size != 500 || got.Name != "a.png" || len(got.ID) < 20 {
		t.Fatalf("info: %+v", got)
	}
	if h, _ := m["headers"].(map[string]any); h["Content-Type"] != "image/png" {
		t.Fatalf("headers: %v", m)
	}
	finish := func(field, token string) {
		t.Helper()
		if done := postFile(t, srv, sid, field+"&token="+token, "", nil, srv.URL); len(done) != 1 {
			t.Fatalf("finish: %+v", done)
		}
	}
	for _, c := range []struct {
		stored Stored
		want   string
	}{
		{Stored{Size: 5 << 20, Type: "image/png"}, "the file is larger than 1KB"},
		{Stored{Size: 400, Type: "image/png"}, "the upload was cut off"},
		{Stored{Size: 500, Type: "text/html"}, "a.png is not an accepted file type"},
	} {
		stored, deleted = c.stored, nil
		m := presign("Scan", "a.png", "500", "image/png")
		finish("Scan", m["token"].(string))
		if page.Scan.Error != c.want || page.Scan.File() != nil || len(deleted) != 1 || deleted[0] != "scans/"+got.ID {
			t.Fatalf("%+v: %q %+v %v", c.stored, page.Scan.Error, page.Scan.File(), deleted)
		}
	}
	// A token is for the field it was issued for.
	stored, deleted = Stored{Size: 500, Type: "image/png; charset=binary"}, nil
	finish("Other", m["token"].(string))
	if page.Other.Error != "the upload expired; try again" || page.Other.File() != nil {
		t.Fatalf("other field: %q", page.Other.Error)
	}
	m = presign("Scan", "a.png", "500", "image/png")
	key := "scans/" + got.ID
	finish("Scan", m["token"].(string))
	if f := page.Scan.File(); f == nil || f.Key != key || f.Size != 500 || f.Type != "image/png" || page.Scan.Error != "" || deleted != nil {
		t.Fatalf("accepted: %+v %q %v", f, page.Scan.Error, deleted)
	}
}

func TestCleanName(t *testing.T) {
	for in, want := range map[string]string{"..": "file", "../../x.png": "x.png", `..\..\x.png`: "x.png", "/": "file", "a.png": "a.png"} {
		if got := cleanName(in); got != want {
			t.Errorf("cleanName(%q) = %q, want %q", in, got, want)
		}
	}
}
