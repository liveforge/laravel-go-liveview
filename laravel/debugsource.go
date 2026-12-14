package livelaravel

import (
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/web"
)

// The framework's debug page shows the source around the line that
// failed, but it takes that line from whoever called web.Fail, which
// for a live page is livelaravel. debugSource adds the app's own line
// to the page: the source around it, as the framework shows a
// handler's, and the error's own type in place of liveError.

// debugSource is the package's Errors.Respond: in debug mode, it adds
// where the app's code failed to the debug page of a live error.
func debugSource(r *web.Request, res *web.Response, err error) *web.Response {
	if res == nil || len(res.Body) == 0 || res.Status < 500 || !config.From(r).App.Debug ||
		!strings.HasPrefix(res.Header.Get("Content-Type"), "text/html") {
		return nil
	}
	var at interface{ Callers() []uintptr }
	if !errors.As(err, &at) {
		return nil
	}
	f, ok := appFrame(at.Callers(), config.From(r).App.BasePath)
	if !ok {
		return nil
	}
	title := "Caller location"
	var wp *web.PanicError
	if errors.As(err, &wp) && wp.Value != nil {
		title = "Panic location"
	}
	body, ok := withSource(res.Body, title, f, relative(config.From(r).App.BasePath, f.File), errorType(err))
	if !ok {
		return nil
	}
	res.Body = body
	return res
}

// appFrame is the first frame of pcs in the app's own code, beneath
// base and outside vendor; else the first outside the runtime.
func appFrame(pcs []uintptr, base string) (runtime.Frame, bool) {
	var first runtime.Frame
	frames := runtime.CallersFrames(pcs)
	for {
		f, more := frames.Next()
		if f.File != "" && !strings.HasPrefix(f.Function, "runtime.") {
			if first.File == "" {
				first = f
			}
			if rel := relative(base, f.File); rel != f.File && !strings.HasPrefix(rel, "vendor"+string(filepath.Separator)) {
				return f, true
			}
		}
		if !more {
			return first, first.File != ""
		}
	}
}

// relative is file relative to base, or file when it's outside it.
func relative(base, file string) string {
	if base == "" {
		return file
	}
	abs, err := filepath.Abs(base)
	if err != nil {
		return file
	}
	if rel, err := filepath.Rel(abs, file); err == nil && filepath.IsLocal(rel) {
		return rel
	}
	return file
}

// The anchors withSource finds in the framework's debug page. When a
// framework release changes them, the page shows as the framework
// renders it.
var (
	diagnostics  = []byte(`diagnostics-section">`)
	emptyAt      = []byte(`location"></div>`)
	liveErrTitle = []byte(`>*livelaravel.liveError</h1>`)
)

// withSource is page with a source panel titled title for f, shown as
// file, f as its location under the title, and kind as its type in place of liveError.
// ok is false when page isn't the debug page withSource knows.
func withSource(page []byte, title string, f runtime.Frame, file, kind string) ([]byte, bool) {
	i := bytes.Index(page, diagnostics)
	if i < 0 {
		return nil, false
	}
	i += len(diagnostics)
	at := file + ":" + strconv.Itoa(f.Line)
	var panel bytes.Buffer
	if err := sourcePanel.Execute(&panel, struct {
		Title, Location string
		Lines           []sourceLine
	}{title, at, excerpt(f.File, f.Line)}); err != nil {
		return nil, false
	}
	out := make([]byte, 0, len(page)+panel.Len()+len(at))
	out = append(out, page[:i]...)
	out = append(out, panel.Bytes()...)
	out = append(out, page[i:]...)
	out = bytes.Replace(out, emptyAt, []byte(`location">`+template.HTMLEscapeString(at)+`</div>`), 1)
	out = bytes.Replace(out, liveErrTitle, []byte(">"+template.HTMLEscapeString(kind)+"</h1>"), 1)
	return out, true
}

// sourcePanel is the framework's debug page's source panel.
var sourcePanel = template.Must(template.New("source").Parse(`
            <div class="flex flex-col gap-3">
                <h2 class="text-lg font-semibold">{{.Title}}</h2>
                <details open class="source-panel rounded-lg border border-neutral-200 dark:border-white/10 overflow-hidden shadow-xs">
                    <summary class="flex items-center gap-3 bg-white dark:bg-white/3 font-mono text-xs"><span class="source-dot bg-rose-500" aria-hidden="true"></span><span>{{.Location}}</span></summary>
                    {{- if .Lines}}
                    <div data-language="go" class="source-code text-sm bg-neutral-50 border-t border-neutral-100 dark:bg-neutral-900 dark:border-white/10"><pre><code>{{range .Lines}}<span class="source-line"{{if .Current}} aria-current="true"{{end}}><span class="line-number">{{.Number}}</span>{{.Text}}</span>{{end}}</code></pre></div>
                    {{- else}}
                    <p class="source-unavailable text-sm text-neutral-500 dark:text-neutral-400">Source unavailable.</p>
                    {{- end}}
                </details>
            </div>`))

type sourceLine struct {
	Number  int
	Text    string
	Current bool
}

// excerpt is the source around line of file, or nil when it can't be
// read.
func excerpt(file string, line int) []sourceLine {
	src, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	lines := strings.Split(strings.TrimSuffix(string(src), "\n"), "\n")
	if line < 1 || line > len(lines) {
		return nil
	}
	first := max(line-5, 1)
	last := min(first+16, len(lines))
	shown := make([]sourceLine, 0, last-first+1)
	for n := first; n <= last; n++ {
		shown = append(shown, sourceLine{Number: n, Text: lines[n-1], Current: n == line})
	}
	return shown
}

// errorType is err's type as the debug page names it, past the
// wrappers that only say where it failed.
func errorType(err error) string {
	for {
		name := fmt.Sprintf("%T", err)
		next := errors.Unwrap(err)
		switch name {
		case "*fmt.wrapError", "*livelaravel.liveError", "*live.callerError":
			if next != nil {
				err = next
				continue
			}
		}
		return name
	}
}
