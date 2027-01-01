package live

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"mime"
	"net/http"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"
)

// FileInfo is a file the browser is about to upload straight to
// storage, as it describes it: Config.Presign signs a URL for it. Size
// and Type pass the field's rules but are only the browser's word: sign
// them into the URL, and set Config.StatUpload to check what arrived.
type FileInfo struct {
	Field string // the live.Upload field, like "Photo"
	Name  string // the user's file name, without its directory
	Size  int64
	// Type is the browser's type, like image/png; for a field that
	// accepts the file by its extension alone, the type the extension
	// names (application/octet-stream when none).
	Type string
	Max  int64  // the field's max, for a policy's content-length-range
	ID   string // random, from the server: build the key from it
}

// Stored is what storage holds at a direct upload's key:
// Config.StatUpload reports it.
type Stored struct {
	Size int64
	Type string // the Content-Type storage serves it with
}

// Presigned is where the browser puts a file: Config.Presign returns it.
type Presigned struct {
	URL     string            // the URL the browser sends the file to
	Method  string            // PUT when empty
	Headers map[string]string // headers the signature needs, like Content-Type
	Key     string            // where the file ends up; File.Key gives it back
}

// direct is a presigned upload waiting for the browser to say it's done,
// until expires.
type direct struct {
	cid, field string
	max        int64
	file       *File
	expires    time.Time
}

// A presigned upload's token lasts directTTL; a session has at most
// maxDirects waiting.
const (
	directTTL  = time.Hour
	maxDirects = 32
)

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
		e.writeMsgs(w, r, []serverMsg{e.reload(r.PathValue("id"), r, 0)})
		return
	}
	if ok, _ := s.allow(); !ok {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"error": e.errorText(errTooMany)})
		return
	}
	q := r.URL.Query()
	cid, field := q.Get("c"), q.Get("field")
	size, sizeErr := strconv.ParseInt(q.Get("size"), 10, 64)
	info := FileInfo{Field: field, Name: cleanName(q.Get("name")), Size: size, Type: mediaType(q.Get("type")), ID: newID()}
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
	nosniff(w)
	w.Header().Set("Content-Type", "application/json")
	if target == nil || err != nil || !isDirectField || e.cfg.Presign == nil {
		_ = json.NewEncoder(w).Encode(map[string]any{"plain": true})
		return
	}
	refuse := func(msg string) {
		_ = json.NewEncoder(w).Encode(map[string]any{"error": msg})
	}
	if sizeErr != nil || info.Size < 0 {
		refuse("The upload failed. Try again.")
		return
	}
	if info.Size > rules.max {
		refuse(fmt.Sprintf("the file is larger than %s", sizeText(rules.max)))
		return
	}
	if !rules.accepts(info.Name, info.Type) {
		refuse(fmt.Sprintf("%s is not an accepted file type", info.Name))
		return
	}
	info.Type, info.Max = rules.directType(info.Name, info.Type), rules.max
	if !s.dir.room() {
		refuse("Too many uploads at once. Try again later.")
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
	if info.Type != "" && !hasHeader(ps.Headers, "Content-Type") {
		// The browser would send the file's own type; StatUpload checks
		// for the one signed.
		h := map[string]string{"Content-Type": info.Type}
		maps.Copy(h, ps.Headers)
		ps.Headers = h
	}
	token := newID()
	s.dir.mu.Lock()
	if s.dir.pending == nil {
		s.dir.pending = map[string]direct{}
	}
	s.dir.pending[token] = direct{cid: cid, field: field, max: rules.max, expires: time.Now().Add(directTTL),
		file: &File{Name: info.Name, Size: info.Size, Type: info.Type, Key: ps.Key}}
	s.dir.mu.Unlock()
	_ = json.NewEncoder(w).Encode(map[string]any{"url": ps.URL, "method": ps.Method, "headers": ps.Headers, "token": token})
}

// finishDirect applies a direct upload the browser reports done: POST
// Prefix/s/{id}/upload?c=&field=&token=, with no body. The token is one
// this session issued, for this component's field, and is good once.
func (s *Session) finishDirect(ctx context.Context, w http.ResponseWriter, r *http.Request, cid, field, token string) {
	s.dir.mu.Lock()
	d, ok := s.dir.pending[token]
	delete(s.dir.pending, token)
	s.dir.mu.Unlock()
	up := uploaded{field: field}
	switch {
	case !ok || d.field != field || d.cid != cid || time.Now().After(d.expires):
		up.err = "the upload expired; try again"
	default:
		up.err = s.e.checkStored(ctx, d)
		if up.err == "" {
			up.file = d.file
		}
	}
	ctx = context.WithValue(ctx, uploadKey{}, &up)
	s.e.writeMsgs(w, r, []serverMsg{{T: "ok", Patch: s.ComponentEvent(ctx, cid, uploadEvent, nil)}})
}

// checkStored asks Config.StatUpload what arrived at d's key and refuses
// a file other than the one Presign signed, deleting it; "" passes.
// Without StatUpload the browser's word stands.
func (e *Engine) checkStored(ctx context.Context, d direct) string {
	if e.cfg.StatUpload == nil {
		return ""
	}
	st, err := e.cfg.StatUpload(ctx, d.file.Key)
	if err != nil {
		e.failure(ctx, err)
		return "The upload failed. Try again."
	}
	msg := ""
	switch typ := mediaType(st.Type); {
	case st.Size > d.max:
		msg = fmt.Sprintf("the file is larger than %s", sizeText(d.max))
	case st.Size != d.file.Size:
		msg = "the upload was cut off"
	case !strings.EqualFold(typ, d.file.Type):
		msg = fmt.Sprintf("%s is not an accepted file type", d.file.Name)
	}
	if msg == "" {
		return ""
	}
	if e.cfg.DeleteUpload != nil {
		if err := e.cfg.DeleteUpload(ctx, d.file.Key); err != nil {
			e.failure(ctx, err)
		}
	}
	return msg
}

// mediaType is t without parameters, lower case: "image/png".
func mediaType(t string) string {
	t, _, _ = strings.Cut(t, ";")
	return strings.ToLower(strings.TrimSpace(t))
}

// directType is the type a direct upload is signed with: the browser's,
// when the field's rules accept it by type; else, when they accept the
// file by extension alone, the type the extension names, so a .png
// can't be stored as text/html.
func (r uploadRules) directType(name, typ string) string {
	if len(r.accept) == 0 || (uploadRules{accept: r.accept}).accepts("", typ) {
		return typ
	}
	if et := mediaType(mime.TypeByExtension(strings.ToLower(filepath.Ext(name)))); et != "" {
		return et
	}
	return "application/octet-stream"
}

func hasHeader(h map[string]string, name string) bool {
	for k := range h {
		if strings.EqualFold(k, name) {
			return true
		}
	}
	return false
}

// room drops the expired tokens and reports whether another fits.
func (d *directs) room() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	for token, p := range d.pending {
		if now.After(p.expires) {
			delete(d.pending, token)
		}
	}
	return len(d.pending) < maxDirects
}
