package live

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
)

// Only a named Go submit handler without an application action opts in.
func componentPost(tag *tagToken, attrs []tagAttr) string {
	if !strings.EqualFold(tag.name, "form") {
		return ""
	}
	var handler string
	post := false
	for _, a := range attrs {
		switch strings.ToLower(a.name) {
		case "action", "lv-form", "lv-submit-args":
			return ""
		case "method":
			post = strings.EqualFold(a.value, "post")
		case "lv-submit":
			handler = a.value
		}
	}
	if !post || handler == "" || handler[0] < 'A' || handler[0] > 'Z' {
		return ""
	}
	return handler
}

type postSite struct {
	cid, handler, site string
	occurrence         int
}
type postBinding struct{ Action, Token string }

// Retain the same action through joins and independent pushes. A successful
// render replaces the registry, so actions disappear with their components.
func liveHTTPForm(root any, handler, site string) (postBinding, error) {
	f, err := frameOf(root)
	if err != nil {
		return postBinding{}, err
	}
	r := f.r
	if r.s == nil {
		return postBinding{}, fmt.Errorf("live: HTTP submit needs a live session")
	}
	if r.posts == nil {
		r.posts = make(map[postSite]postBinding)
	}
	key := postSite{f.cid, handler, site, 0}
	for r.posts[key].Token != "" {
		key.occurrence++
	}
	b, ok := r.s.posts[key]
	if !ok || b.Token == "" {
		b = postBinding{r.s.e.cfg.Prefix + "/f/" + r.s.id + "/" + newID(), newID()}
	}
	r.posts[key] = b
	return b, nil
}

type postResult struct {
	binding  postBinding
	patch    Patch
	document string
	location string
}

type postFilesKey struct{}

// FormFiles returns multipart uploads for name during a component POST.
// Open or copy them during the handler. Temporary files expire on return.
func FormFiles(ctx context.Context, name string) []*multipart.FileHeader {
	files, _ := ctx.Value(postFilesKey{}).(map[string][]*multipart.FileHeader)
	return files[name]
}

func (e *Engine) serveComponentPost(w http.ResponseWriter, r *http.Request) {
	e.securePage(w)
	nosniff(w)
	r = e.withNonce(r)
	w.Header().Set("Cache-Control", "no-store")
	if !sameOrigin(r) {
		http.Error(w, "live: forbidden", 403)
		return
	}
	s := e.heldSession(r.PathValue("id"), r)
	if s == nil || !e.ownerValid(r, e.owner(r)) {
		http.Error(w, "live: session expired, reload the page", 410)
		return
	}
	if ok, _ := s.allow(); !ok {
		http.Error(w, "live: too many events", 429)
		return
	}
	ok := e.readComponentPost(w, r)
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	if !ok {
		return
	}
	b := postBinding{r.URL.Path, r.PostForm.Get("_lv_token")}
	if b.Token == "" {
		http.Error(w, "live: missing form token", 403)
		return
	}
	args := map[string]any{}
	for k, v := range r.PostForm {
		if k == "_token" || k == "_lv_token" || strings.HasPrefix(k, "$") {
			continue
		}
		if len(v) == 1 {
			args[k] = v[0]
		} else {
			a := make([]any, len(v))
			for i, x := range v {
				a[i] = x
			}
			args[k] = a
		}
	}
	enhanced := r.Header.Get("Accept") == "application/json"
	ctx, cancel := context.WithTimeout(withBase(r.Context(), w, r), 30*time.Second)
	defer cancel()
	s.hmu.Lock()
	defer s.hmu.Unlock()
	u := s.address()
	result := postResult{binding: b, location: u}
	var status int
	p := s.within(ctx, u, func(ctx context.Context) Patch {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.req == nil || s.req.URL.RequestURI() != u {
			status = 409
			return Patch{}
		}
		if s.lastPost != nil && s.lastPost.binding == b {
			result = *s.lastPost
			return result.patch
		}
		for key, binding := range s.posts {
			if binding.Action != b.Action {
				continue
			}
			if binding.Token != b.Token {
				status = 403
				return Patch{}
			}
			// Consume before dispatch, in the same critical section as socket
			// events and navigation. No submitted value selects a Go method.
			s.posts[key] = postBinding{}
			if r.MultipartForm != nil {
				ctx = context.WithValue(ctx, postFilesKey{}, r.MultipartForm.File)
			}
			version, _ := strconv.Atoi(r.Header.Get("X-Live-Version"))
			missing := version != s.v
			if !enhanced {
				ctx = context.WithValue(ctx, plainPostKey{}, true)
			}
			result.patch = s.componentEventLocked(ctx, key.cid, key.handler, args)
			if enhanced && (missing || result.patch.Error != "") {
				// A push was missed while disconnected. Return a complete snapshot
				// without requiring a working socket to request resynchronization.
				full := s.renderLocked(ctx)
				if full.Error != "" {
					result.patch = full
					s.lastPost = &result
					return full
				}
				result.patch.Trees, result.patch.Base, result.patch.V = full.Trees, 0, full.V
				result.patch.ActiveFailures, result.patch.Layout = full.ActiveFailures, full.Layout
			}
			if !enhanced && len(result.patch.Errors) > 0 {
				var err error
				result.document, err = s.postDocument(ctx, key, r.PostForm)
				if err != nil {
					status = 500
				}
			}
			s.lastPost = &result
			return result.patch
		}
		status = 409
		return Patch{}
	})
	if status != 0 {
		http.Error(w, "live: form unavailable, reload the page", status)
		return
	}
	if enhanced {
		e.writeMsgs(w, r, []serverMsg{{T: "ok", Patch: p}})
		return
	}
	if p.Error != "" {
		http.Error(w, p.Error, max(400, p.Status))
		return
	}
	for _, cmd := range p.JS {
		if target, ok := cmd.Arg.(string); ok && navOps[cmd.Op] && safeURL(target) {
			http.Redirect(w, r, target, 303)
			return
		}
	}
	if len(p.Errors) > 0 {
		if result.document == "" {
			http.Error(w, "live: reload the page", 409)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(422)
		fmt.Fprint(w, result.document)
		return
	}
	http.Redirect(w, r, result.location, 303)
}

func (e *Engine) readComponentPost(w http.ResponseWriter, r *http.Request) bool {
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var err error
	limit := e.maxMessage()
	switch media {
	case "application/x-www-form-urlencoded":
		if r.ContentLength > limit {
			http.Error(w, "live: form too large", 413)
			return false
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		err = r.ParseForm()
	case "multipart/form-data":
		maxFile := e.cfg.MaxUpload
		if maxFile <= 0 {
			maxFile = defaultUploadMax
		}
		if r.ContentLength > limit+maxFile {
			http.Error(w, "live: form too large", 413)
			return false
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit+maxFile)
		err = r.ParseMultipartForm(limit)
		if r.MultipartForm != nil {
			var textBytes int64
			for name, values := range r.MultipartForm.Value {
				for _, value := range values {
					textBytes += int64(len(name) + len(value))
				}
			}
			if textBytes > limit {
				http.Error(w, "live: form too large", 413)
				return false
			}
			for _, files := range r.MultipartForm.File {
				for _, file := range files {
					if file.Size > maxFile {
						http.Error(w, "live: upload too large", 413)
						return false
					}
				}
			}
		}
	default:
		http.Error(w, "live: expected form data", 415)
		return false
	}
	if err != nil {
		var large *http.MaxBytesError
		if errors.As(err, &large) || errors.Is(err, multipart.ErrMessageTooLarge) {
			http.Error(w, "live: form too large", 413)
		} else {
			http.Error(w, "live: invalid form", 400)
		}
		return false
	}
	return true
}

func (s *Session) postDocument(ctx context.Context, key postSite, values url.Values) (string, error) {
	layout, err := s.e.layoutFor(s.page)
	if err != nil {
		return "", err
	}
	// The event released the request it injected; this render is still
	// part of the same request.
	defer s.finishFields()
	ctx = context.WithValue(s.renderContext(ctx), sessionKey{}, s)
	out, err := s.e.renderPage(ctx, s, s.page)
	if err != nil {
		return "", err
	}
	title := layout.pageTitle(titleOf(s.page))
	body := restorePost(stripMarkers(out), s.posts[key].Action, values)
	return s.e.document(ctx, s, layout, title, s.wrap(body))
}

// Rewrite only controls in the submitted form. Preserve other markup
// verbatim and let the HTML tokenizer escape user-provided values.
func restorePost(src, action string, values url.Values) string {
	if action == "" {
		return src
	}
	z := html.NewTokenizer(strings.NewReader(src))
	var out strings.Builder
	inside, skip := false, false
	selectName := ""
	for {
		typ := z.Next()
		if typ == html.ErrorToken {
			return out.String()
		}
		raw := string(z.Raw())
		if typ == html.EndTagToken {
			n, _ := z.TagName()
			switch string(n) {
			case "form":
				inside = false
			case "textarea":
				skip = false
			case "select":
				selectName = ""
			}
		}
		if skip {
			continue
		}
		if typ != html.StartTagToken && typ != html.SelfClosingTagToken {
			out.WriteString(raw)
			continue
		}
		t := z.Token()
		attr := func(k string) string {
			for _, a := range t.Attr {
				if a.Key == k {
					return a.Val
				}
			}
			return ""
		}
		set := func(k, v string, keep bool) {
			for i, a := range t.Attr {
				if a.Key == k {
					t.Attr = append(t.Attr[:i], t.Attr[i+1:]...)
					break
				}
			}
			if keep {
				t.Attr = append(t.Attr, html.Attribute{Key: k, Val: v})
			}
		}
		if t.Data == "form" {
			inside = attr("action") == action
		}
		if !inside {
			out.WriteString(raw)
			continue
		}
		name := attr("name")
		switch t.Data {
		case "select":
			selectName = name
		case "option":
			if selectName != "" {
				set("selected", "", slices.Contains(values[selectName], attr("value")))
				raw = t.String()
			}
		case "textarea":
			if values.Has(name) {
				raw = t.String() + html.EscapeString(values.Get(name))
				skip = true
			}
		case "input":
			switch strings.ToLower(attr("type")) {
			case "checkbox", "radio":
				v := attr("value")
				if v == "" {
					v = "on"
				}
				if name != "" {
					set("checked", "", slices.Contains(values[name], v))
					raw = t.String()
				}
			case "", "text", "email", "tel", "number", "url", "date", "time", "search", "datetime-local", "month", "week":
				if values.Has(name) {
					set("value", values.Get(name), true)
					raw = t.String()
				}
			}
		}
		out.WriteString(raw)
	}
}
