package live

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"sync"
)

// FileInfo is a file the browser is about to upload straight to
// storage, as it describes it: Config.Presign signs a URL for it.
type FileInfo struct {
	Field string // the live.Upload field, like "Photo"
	Name  string // the user's file name, without its directory
	Size  int64
	Type  string // the type the browser gives, like image/png
}

// Presigned is where the browser puts a file: Config.Presign returns it.
type Presigned struct {
	URL     string            // the URL the browser sends the file to
	Method  string            // PUT when empty
	Headers map[string]string // headers the signature needs, like Content-Type
	Key     string            // where the file ends up; File.Key gives it back
}

// direct is a presigned upload waiting for the browser to say it's done.
type direct struct {
	field string
	file  *File
}

type directs struct {
	mu      sync.Mutex
	pending map[string]direct
}

// isDirect reports whether an Upload field is tagged upload:"direct".
func isDirect(f reflect.StructField) bool { return f.Tag.Get("upload") == "direct" }

// checkDirect finds an upload:"direct" field on a page or component
// when Config.Presign is unset.
func (e *Engine) checkDirect(t reflect.Type) error {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || e.cfg.Presign != nil {
		return nil
	}
	for i := 0; i < t.NumField(); i++ {
		if f := t.Field(i); f.Type == uploadType && isDirect(f) {
			return fmt.Errorf("live: %s.%s is tagged upload:\"direct\"; set Config.Presign to sign its uploads", t.Name(), f.Name)
		}
	}
	return nil
}

// servePresign answers a browser about to upload a file: for a field
// tagged upload:"direct", where to put it (Config.Presign's URL and a
// token to finish with); for another field, {"plain": true}, and the
// browser posts the file to serveUpload as usual. POST
// Prefix/s/{id}/presign?c=&field=&name=&size=&type=.
func (e *Engine) servePresign(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "live: forbidden", http.StatusForbidden)
		return
	}
	s := e.heldSession(r.PathValue("id"), r)
	if s == nil {
		writeMsgs(w, []serverMsg{e.reload(r.PathValue("id"), r, 0)})
		return
	}
	q := r.URL.Query()
	cid, field := q.Get("c"), q.Get("field")
	var size int64
	fmt.Sscan(q.Get("size"), &size)
	info := FileInfo{Field: field, Name: cleanName(q.Get("name")), Size: size, Type: q.Get("type")}
	s.mu.Lock()
	var target any = s.page
	if cid != "" {
		target = nil
		if entry := s.comps[s.byCID[cid]]; entry != nil {
			target = entry.inst.Interface()
		}
	}
	var rules uploadRules
	var err error
	isDirectField := false
	if target != nil {
		_, rules, err = uploadField(target, field)
		if err == nil {
			sf, _ := reflect.TypeOf(target).Elem().FieldByName(field)
			isDirectField = isDirect(sf)
		}
	}
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if target == nil || err != nil || !isDirectField || e.cfg.Presign == nil {
		_ = json.NewEncoder(w).Encode(map[string]any{"plain": true})
		return
	}
	refuse := func(msg string) {
		_ = json.NewEncoder(w).Encode(map[string]any{"error": msg})
	}
	if info.Size > rules.max {
		refuse(fmt.Sprintf("the file is larger than %s", sizeText(rules.max)))
		return
	}
	if !rules.accepts(info.Name, info.Type) {
		refuse(fmt.Sprintf("%s is not an accepted file type", info.Name))
		return
	}
	ps, err := e.cfg.Presign(withBase(r.Context(), w, r), info)
	if err != nil {
		e.failure(r.Context(), err)
		refuse("The upload failed. Try again.")
		return
	}
	if ps.Method == "" {
		ps.Method = http.MethodPut
	}
	token := newID()
	s.dir.mu.Lock()
	if s.dir.pending == nil {
		s.dir.pending = map[string]direct{}
	}
	s.dir.pending[token] = direct{field: field, file: &File{Name: info.Name, Size: info.Size, Type: info.Type, Key: ps.Key}}
	s.dir.mu.Unlock()
	_ = json.NewEncoder(w).Encode(map[string]any{"url": ps.URL, "method": ps.Method, "headers": ps.Headers, "token": token})
}

// finishDirect applies a direct upload the browser reports done: POST
// Prefix/s/{id}/upload?c=&field=&token=, with no body.
func (s *Session) finishDirect(ctx context.Context, w http.ResponseWriter, cid, field, token string) {
	s.dir.mu.Lock()
	d, ok := s.dir.pending[token]
	delete(s.dir.pending, token)
	s.dir.mu.Unlock()
	up := uploaded{field: field}
	switch {
	case !ok || d.field != field:
		up.err = "the upload expired; try again"
	default:
		up.file = d.file
	}
	ctx = context.WithValue(ctx, uploadKey{}, &up)
	writeMsgs(w, []serverMsg{{T: "ok", Patch: s.ComponentEvent(ctx, cid, uploadEvent, nil)}})
}
