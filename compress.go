package live

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// Pages and replies go out gzipped to a browser that takes it: markup
// repeats itself, and a table's page is a twentieth of its size.

// gzipMin is the smallest body worth it: less fits one packet anyway.
const gzipMin = 1400

var gzips = sync.Pool{New: func() any {
	zw, _ := gzip.NewWriterLevel(nil, 4) // near the best size, at a third of its time
	return zw
}}

// writeBody writes body, gzipped when r takes that and the host hasn't
// encoded the response itself.
func (e *Engine) writeBody(w http.ResponseWriter, r *http.Request, body []byte) {
	if e.cfg.NoCompression || len(body) < gzipMin {
		_, _ = w.Write(body)
		return
	}
	w.Header().Add("Vary", "Accept-Encoding")
	if !takesGzip(r.Header.Get("Accept-Encoding")) || w.Header().Get("Content-Encoding") != "" {
		_, _ = w.Write(body)
		return
	}
	var b bytes.Buffer
	b.Grow(len(body)/4 + 64)
	zw := gzips.Get().(*gzip.Writer)
	defer gzips.Put(zw)
	zw.Reset(&b)
	// A page may hold a secret, such as its CSRF token, beside what its
	// address says. A size that varies by chance keeps a listener from
	// telling a right guess by a shorter reply (BREACH).
	zw.Extra = make([]byte, rand.IntN(64)+1)
	_, _ = zw.Write(body)
	_ = zw.Close()
	w.Header().Set("Content-Encoding", "gzip")
	w.Header().Del("Content-Length")
	_, _ = w.Write(b.Bytes())
}

// writeJSON writes v as writeBody does.
func (e *Engine) writeJSON(w http.ResponseWriter, r *http.Request, v any) {
	var b bytes.Buffer
	_ = json.NewEncoder(&b).Encode(v)
	e.writeBody(w, r, b.Bytes())
}

// takesGzip reports whether an Accept-Encoding has gzip, and not as
// gzip;q=0.
func takesGzip(accept string) bool {
	for _, part := range strings.Split(accept, ",") {
		name, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if !strings.EqualFold(strings.TrimSpace(name), "gzip") {
			continue
		}
		q, ok := strings.CutPrefix(strings.ReplaceAll(params, " ", ""), "q=")
		if !ok {
			return true
		}
		n, err := strconv.ParseFloat(q, 64)
		return err == nil && n > 0
	}
	return false
}
