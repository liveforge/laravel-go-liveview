package live

import (
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
)

// Upload is a field the browser sends files to: an input with
// bind:file="Photo" uploads what the user picks, as they pick it, and
// the field holds the files once the server has them. The field's type
// is its declaration: no other tag makes it writable.
//
//	Photo live.Upload `accept:"image/*" max:"5MB"`
//	Docs  live.Upload `accept:".pdf,.docx" files:"3"`
//
// accept lists extensions (.pdf) and types (image/*, image/png), checked
// against the file's contents; max is the size of one file (10MB when
// empty); files is how many it holds (1: a new file replaces the old).
// A file that fails a rule is refused, with the reason in Error.
type Upload struct {
	files []*File
	// Error is why the last file was refused, or "".
	Error string
}

// File is a file the browser uploaded, stored in a temporary file until
// the session ends or the field lets it go.
type File struct {
	Name string // the name the user's file had, without its directory
	Size int64
	Type string // the type its contents show, like image/png
	// URL shows an image to the page that uploaded it, for a preview:
	// <img src="{{.Photo.File.URL}}">. Empty for other types.
	URL string
	// Key is where a field tagged upload:"direct" stored the file: the
	// Key of Config.Presign's answer. Empty for other uploads.
	Key string

	id   string
	path string
	s    *Session
}

// Files are the files the field holds.
func (u *Upload) Files() []*File { return u.files }

// File is the field's file, or nil.
func (u *Upload) File() *File {
	if len(u.files) == 0 {
		return nil
	}
	return u.files[0]
}

// Clear lets the field's files go.
func (u *Upload) Clear() {
	for _, f := range u.files {
		f.remove()
	}
	u.files, u.Error = nil, ""
}

// Remove lets the file at index i go, for a list the user edits.
func (u *Upload) Remove(i int) {
	if i < 0 || i >= len(u.files) {
		return
	}
	u.files[i].remove()
	u.files = append(u.files[:i:i], u.files[i+1:]...)
}

// Open reads the file. A direct upload's file is in storage, at Key.
func (f *File) Open() (io.ReadCloser, error) {
	if f.path == "" {
		return nil, fmt.Errorf("live: %s went straight to storage; read it at its Key, %s", f.Name, f.Key)
	}
	return os.Open(f.path)
}

// SaveAs copies the file to path, which keeps it after the session.
func (f *File) SaveAs(path string) error {
	src, err := f.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.Create(path)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		return err
	}
	return dst.Close()
}

func (f *File) remove() {
	if f.path != "" {
		_ = os.Remove(f.path)
	}
	if f.s != nil {
		f.s.upMu.Lock()
		delete(f.s.files, f.id)
		f.s.upMu.Unlock()
	}
}

var uploadType = reflect.TypeOf(Upload{})

// uploadEvent applies an upload; its file rides the context, which a
// browser's message can't reach.
const uploadEvent = "$upload"

type uploadKey struct{}

type uploaded struct {
	field string
	file  *File
	err   string
}

// uploadRules are an Upload field's tags.
type uploadRules struct {
	accept []string
	max    int64
	files  int
}

const defaultUploadMax = 10 << 20

func rulesOf(f reflect.StructField) (uploadRules, error) {
	r := uploadRules{max: defaultUploadMax, files: 1}
	for _, a := range strings.FieldsFunc(f.Tag.Get("accept"), func(r rune) bool { return r == ',' || r == ' ' }) {
		r.accept = append(r.accept, strings.ToLower(a))
	}
	if m := f.Tag.Get("max"); m != "" {
		n, err := parseSize(m)
		if err != nil {
			return r, fmt.Errorf("live: %s `max:%q`: %v", f.Name, m, err)
		}
		r.max = n
	}
	if n := f.Tag.Get("files"); n != "" {
		v, err := strconv.Atoi(n)
		if err != nil || v < 1 {
			return r, fmt.Errorf("live: %s `files:%q`: want a count, like files:\"3\"", f.Name, n)
		}
		r.files = v
	}
	return r, nil
}

// parseSize reads 5MB, 500KB, 1GB or a count of bytes.
func parseSize(s string) (int64, error) {
	u := strings.ToUpper(strings.TrimSpace(s))
	mult := int64(1)
	for _, x := range []struct {
		suf string
		n   int64
	}{{"GB", 1 << 30}, {"MB", 1 << 20}, {"KB", 1 << 10}, {"B", 1}} {
		if strings.HasSuffix(u, x.suf) {
			u, mult = strings.TrimSpace(strings.TrimSuffix(u, x.suf)), x.n
			break
		}
	}
	n, err := strconv.ParseFloat(u, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("want a size like 5MB")
	}
	return int64(n * float64(mult)), nil
}

func (r uploadRules) accepts(name, typ string) bool {
	if len(r.accept) == 0 {
		return true
	}
	ext := strings.ToLower(filepath.Ext(name))
	for _, a := range r.accept {
		switch {
		case strings.HasPrefix(a, "."):
			if ext == a {
				return true
			}
		case strings.HasSuffix(a, "/*"):
			if strings.HasPrefix(typ, strings.TrimSuffix(a, "*")) {
				return true
			}
		case typ == a:
			return true
		}
	}
	return false
}

func sizeText(n int64) string {
	switch {
	case n >= 1<<30 && n%(1<<30) == 0:
		return fmt.Sprintf("%dGB", n>>30)
	case n >= 1<<20 && n%(1<<20) == 0:
		return fmt.Sprintf("%dMB", n>>20)
	case n >= 1<<10 && n%(1<<10) == 0:
		return fmt.Sprintf("%dKB", n>>10)
	}
	return fmt.Sprintf("%d bytes", n)
}

// uploadField finds the Upload field named field on target.
func uploadField(target any, field string) (reflect.Value, uploadRules, error) {
	v := reflect.ValueOf(target).Elem()
	f, ok := v.Type().FieldByName(field)
	if !ok || !f.IsExported() || len(f.Index) != 1 || f.Type != uploadType {
		return reflect.Value{}, uploadRules{}, &PublicError{Msg: fmt.Sprintf("live: %s is not a live.Upload field", field)}
	}
	r, err := rulesOf(f)
	return v.FieldByIndex(f.Index), r, err
}

// serveUpload stores one file the browser sends and applies it to its
// field: POST Prefix/s/{id}/upload?c=<component>&field=<field>&name=<file
// name>, with the file as the body. A plain body, not a multipart form:
// it streams to disk, and no framework middleware parses it.
func (e *Engine) serveUpload(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "live: forbidden", http.StatusForbidden)
		return
	}
	s := e.heldSession(r.PathValue("id"), r)
	if s == nil {
		e.writeMsgs(w, r, []serverMsg{e.reload(r.PathValue("id"), r, 0)})
		return
	}
	cid, field := r.URL.Query().Get("c"), r.URL.Query().Get("field")
	if token := r.URL.Query().Get("token"); token != "" {
		s.finishDirect(withBase(r.Context(), w, r), w, r, cid, field, token)
		return
	}
	s.mu.Lock()
	var target any = s.page
	if cid != "" {
		if entry := s.comps[s.byCID[cid]]; entry != nil {
			target = entry.inst.Interface()
		} else {
			target = nil
		}
	}
	var rules uploadRules
	var err error
	if target != nil {
		_, rules, err = uploadField(target, field)
	}
	s.mu.Unlock()
	if target == nil || err != nil {
		if err == nil {
			err = &PublicError{Msg: "live: that component is gone; reload the page"}
		}
		e.writeMsgs(w, r, []serverMsg{{T: "ok", Patch: s.fail(r.Context(), err, nil)}})
		return
	}

	up := uploaded{field: field}
	f, err := s.receive(w, r, rules)
	switch {
	case err != nil && f == nil:
		up.err = err.Error()
	case err != nil:
		up.err = err.Error()
		f.remove()
	default:
		up.file = f
	}
	ctx := context.WithValue(withBase(r.Context(), w, r), uploadKey{}, &up)
	p := s.ComponentEvent(ctx, cid, uploadEvent, nil)
	if p.Error != "" && up.file != nil {
		up.file.remove()
	}
	e.writeMsgs(w, r, []serverMsg{{T: "ok", Patch: p}})
}

// receive streams the request's body, the file, to a temporary file and
// checks it against rules. A file it returns with an error is to be
// removed.
func (s *Session) receive(w http.ResponseWriter, r *http.Request, rules uploadRules) (*File, error) {
	tooLarge := fmt.Errorf("the file is larger than %s", sizeText(rules.max))
	if r.ContentLength > rules.max {
		return nil, tooLarge
	}
	src := http.MaxBytesReader(w, r.Body, rules.max+1)
	name := r.URL.Query().Get("name")
	tmp, err := os.CreateTemp("", "live-upload-*")
	if err != nil {
		return nil, err
	}
	f := &File{Name: cleanName(name), id: newID(), path: tmp.Name(), s: s}
	s.keepFile(f)
	n, err := io.Copy(tmp, io.LimitReader(src, rules.max+1))
	tmp.Close()
	f.Size = n
	if err != nil {
		if strings.Contains(err.Error(), "too large") {
			return f, tooLarge
		}
		return f, fmt.Errorf("the upload was cut off")
	}
	if n > rules.max {
		return f, tooLarge
	}
	f.Type = sniff(f.path, f.Name)
	if !rules.accepts(f.Name, f.Type) {
		return f, fmt.Errorf("%s is not an accepted file type", f.Name)
	}
	if previewable(f.Type) {
		f.URL = s.e.cfg.Prefix + "/s/" + s.id + "/file/" + f.id
	}
	return f, nil
}

// sniff is the type the file's contents show; for contents too plain to
// tell (text, zip containers), the type its extension names.
func sniff(path, name string) string {
	b := make([]byte, 512)
	if fh, err := os.Open(path); err == nil {
		n, _ := io.ReadFull(fh, b)
		b = b[:n]
		fh.Close()
	}
	t, _, _ := strings.Cut(http.DetectContentType(b), ";")
	if t == "application/octet-stream" || t == "text/plain" || t == "application/zip" {
		if et, _, _ := strings.Cut(mime.TypeByExtension(strings.ToLower(filepath.Ext(name))), ";"); et != "" && !previewable(et) {
			return et
		}
	}
	return t
}

// previewable types are shown back to the page: images a browser draws
// without running anything (not SVG).
func previewable(t string) bool {
	switch t {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp", "image/avif":
		return true
	}
	return false
}

func cleanName(n string) string {
	n = filepath.Base(strings.ReplaceAll(n, "\\", "/"))
	if n == "." || n == ".." || n == "/" {
		return "file"
	}
	return n
}

// serveFile shows an uploaded image to the page that uploaded it.
func (e *Engine) serveFile(w http.ResponseWriter, r *http.Request) {
	s := e.heldSession(r.PathValue("id"), r)
	if s == nil {
		http.NotFound(w, r)
		return
	}
	s.upMu.Lock()
	f := s.files[r.PathValue("file")]
	s.upMu.Unlock()
	if f == nil || !previewable(f.Type) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", f.Type)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeFile(w, r, f.path)
}

// keepFile records a session's temporary file, removed when the session
// ends.
func (s *Session) keepFile(f *File) {
	s.upMu.Lock()
	if s.files == nil {
		s.files = map[string]*File{}
	}
	s.files[f.id] = f
	s.upMu.Unlock()
}

// dropFiles removes the session's temporary files.
func (s *Session) dropFiles() {
	s.upMu.Lock()
	files := s.files
	s.files = nil
	s.upMu.Unlock()
	for _, f := range files {
		_ = os.Remove(f.path)
	}
}

// applyUpload puts the upload the context carries into its field.
func (s *Session) applyUpload(ctx context.Context, target any) error {
	up, ok := ctx.Value(uploadKey{}).(*uploaded)
	if !ok {
		return &PublicError{Msg: "live: no upload"}
	}
	fv, rules, err := uploadField(target, up.field)
	if err != nil {
		return err
	}
	u := fv.Addr().Interface().(*Upload)
	switch {
	case up.err != "":
		u.Error = up.err
	case rules.files == 1:
		for _, old := range u.files {
			old.remove()
		}
		u.files, u.Error = []*File{up.file}, ""
	case len(u.files) >= rules.files:
		up.file.remove()
		if up.file.Key != "" && s.e.cfg.DeleteUpload != nil {
			if err := s.e.cfg.DeleteUpload(ctx, up.file.Key); err != nil {
				s.e.failure(ctx, err)
			}
		}
		u.Error = fmt.Sprintf("at most %d files", rules.files)
	default:
		u.files, u.Error = append(u.files, up.file), ""
	}
	return nil
}
