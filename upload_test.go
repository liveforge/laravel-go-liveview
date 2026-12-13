package live

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
)

type photoPage struct {
	Photo Upload `accept:"image/*" max:"1KB"`
	Docs  Upload `accept:".txt" files:"2"`
}

func (p *photoPage) Template() string { return "photo" }

// a 1x1 PNG
var pngBytes = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\rIDATx\x9cc\xf8\x0f\x00\x00\x01\x01\x00\x05\x18\xd8N\x00\x00\x00\x00IEND\xaeB`\x82")

func postFile(t *testing.T, srv *httptest.Server, sid, field, name string, data []byte, origin string) []serverMsg {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", name)
	fw.Write(data)
	mw.Close()
	req, _ := http.NewRequest("POST", srv.URL+"/_live/s/"+sid+"/upload?field="+field, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Origin", origin)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		b, _ := io.ReadAll(res.Body)
		return []serverMsg{{T: "status", Patch: Patch{Error: string(b)}}}
	}
	var msgs []serverMsg
	if err := json.NewDecoder(res.Body).Decode(&msgs); err != nil {
		t.Fatal(err)
	}
	return msgs
}

func TestUpload(t *testing.T) {
	var page *photoPage
	srv, sid, body := liveServer(t, engine(t), func() any { page = &photoPage{}; return page })
	if !strings.Contains(body, `lv-upload="Photo"`) || strings.Contains(body, "bind:file") {
		t.Fatalf("bind:file compiles to lv-upload: %s", body)
	}
	join := postMsg(t, srv, sid, clientMsg{T: "join", S: sid})
	b := newBrowser()
	b.apply(t, join[0].Trees)

	if m := postFile(t, srv, sid, "Photo", "x.png", pngBytes, "http://evil.example"); m[0].T != "status" {
		t.Fatalf("another site's upload is refused: %+v", m)
	}
	m := postFile(t, srv, sid, "Photo", "../me.png", pngBytes, srv.URL)
	if len(m) != 1 || m[0].Error != "" {
		t.Fatalf("upload: %+v", m)
	}
	b.apply(t, m[0].Trees)
	f := page.Photo.File()
	if f == nil || f.Name != "me.png" || f.Type != "image/png" || f.Size != int64(len(pngBytes)) || !strings.Contains(b.html("c0"), "<b>me.png") {
		t.Fatalf("file: %+v %s", f, b.html("c0"))
	}
	res, err := http.Get(srv.URL + f.URL)
	if err != nil || res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("preview: %v %+v", err, res)
	}
	res.Body.Close()
	old := f.path

	// A file that breaks a rule is refused, the field keeps what it has.
	m = postFile(t, srv, sid, "Photo", "big.png", append(pngBytes, make([]byte, 2048)...), srv.URL)
	b.apply(t, m[0].Trees)
	if page.Photo.File() != f || !strings.Contains(b.html("c0"), "<i>the file is larger than 1KB</i>") {
		t.Fatalf("too large: %+v %s", page.Photo, b.html("c0"))
	}
	m = postFile(t, srv, sid, "Photo", "evil.png", []byte("<html><script>x</script>"), srv.URL)
	if !strings.Contains(page.Photo.Error, "not an accepted file type") {
		t.Fatalf("the contents decide the type: %+v", page.Photo)
	}

	// One file: a new one replaces the old.
	postFile(t, srv, sid, "Photo", "two.png", pngBytes, srv.URL)
	if page.Photo.File().Name != "two.png" || page.Photo.Error != "" {
		t.Fatalf("replace: %+v", page.Photo)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("the replaced file is removed: %v", err)
	}

	// files:"2" holds two.
	for _, n := range []string{"a.txt", "b.txt", "c.txt"} {
		postFile(t, srv, sid, "Docs", n, []byte("hello"), srv.URL)
	}
	if len(page.Docs.Files()) != 2 || page.Docs.Error != "at most 2 files" {
		t.Fatalf("files: %+v", page.Docs)
	}
	if m := postFile(t, srv, sid, "Nope", "a.txt", []byte("x"), srv.URL); !strings.Contains(m[0].Error, "not a live.Upload") {
		t.Fatalf("an unknown field: %+v", m)
	}
	// A browser's message can't apply an upload.
	if ev := postMsg(t, srv, sid, clientMsg{T: "event", Ref: 9, Name: uploadEvent, Args: map[string]any{"field": "Photo"}}); ev[0].Error == "" {
		t.Fatalf("forged upload: %+v", ev)
	}

	p := page.Photo.File().path
	page.Photo.Clear()
	if _, err := os.Stat(p); !os.IsNotExist(err) || page.Photo.File() != nil {
		t.Fatal("Clear removes the file")
	}
}

func TestBindFileChecks(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{`<input bind:file="Photo">`, `bind:file works on <input type="file">`},
		{`<input type="file" bind:file.lazy="Photo">`, "takes no modifiers"},
	} {
		c := &compiler{file: "x.html"}
		_, err := c.compile(tc.src)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", tc.src, err)
		}
	}
	type wrong struct{ Photo string }
	if err := checkUses(reflect.TypeOf(&wrong{}), []handlerUse{{name: "Photo", nargs: bindFileUse, file: "x.html", line: 1}}); err == nil || !strings.Contains(err.Error(), "make it a live.Upload") {
		t.Fatalf("type: %v", err)
	}
}
