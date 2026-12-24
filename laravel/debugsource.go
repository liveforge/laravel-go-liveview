package livelaravel

import (
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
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
// where the app's code failed to the debug page of a live error: the
// Go line, and the template line a template error names.
func (p *Package) debugSource(r *web.Request, res *web.Response, err error) *web.Response {
	if res == nil || len(res.Body) == 0 || res.Status < 500 || !config.From(r).App.Debug ||
		!strings.HasPrefix(res.Header.Get("Content-Type"), "text/html") {
		return nil
	}
	base := config.From(r).App.BasePath
	var panels []panel
	var at interface{ Callers() []uintptr }
	if errors.As(err, &at) {
		if f, ok := appFrame(at.Callers(), base); ok {
			title := "Caller location"
			var wp *web.PanicError
			if errors.As(err, &wp) && wp.Value != nil {
				title = "Panic location"
			}
			panels = append(panels, panel{Title: title, Location: relative(base, f.File) + ":" + strconv.Itoa(f.Line),
				Language: "go", Lines: excerpt(readFile(f.File), f.Line)})
		}
	}
	if tp, ok := p.templatePanel(base, err); ok {
		panels = append(panels, tp)
	}
	if len(panels) == 0 {
		return nil
	}
	body, ok := withSource(res.Body, panels, errorType(err))
	if !ok {
		return nil
	}
	res.Body = body
	return res
}

// templateAt matches where a template failed: "template: NAME:LINE:COL:".
// A live template's NAME is its file, as the app's Templates hold it.
var templateAt = regexp.MustCompile(`template: ([^\s:"]+\.html):(\d+):`)

// fileAt matches the file and line live's own checks name.
var fileAt = regexp.MustCompile(`([^\s:"]+\.html):(\d+):`)

// templatePanel is the source around the deepest template line err
// names: the template that failed, past the ones that called it.
func (p *Package) templatePanel(base string, err error) (panel, bool) {
	var m []string
	if all := templateAt.FindAllStringSubmatch(err.Error(), -1); len(all) > 0 {
		m = all[len(all)-1]
	} else if m = fileAt.FindStringSubmatch(err.Error()); m == nil {
		return panel{}, false
	}
	line, _ := strconv.Atoi(m[2])
	var src []byte
	rerr := fs.ErrNotExist
	if p.engine != nil {
		src, rerr = p.engine.TemplateSource(m[1])
	}
	if rerr != nil {
		src = readFile(filepath.Join(base, m[1]))
	}
	lines := excerpt(src, line)
	if lines == nil {
		return panel{}, false
	}
	return panel{Title: "Template", Location: m[1] + ":" + m[2], Language: "html", Lines: lines}, true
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

// panel is a source panel of the framework's debug page.
type panel struct {
	Title, Location, Language string
	Lines                     []sourceLine
}

// withSource is page with panels before its other diagnostics, the
// first panel's location under the title, and kind as its type in
// place of liveError. ok is false when page isn't the debug page
// withSource knows.
func withSource(page []byte, panels []panel, kind string) ([]byte, bool) {
	i := bytes.Index(page, diagnostics)
	if i < 0 {
		return nil, false
	}
	i += len(diagnostics)
	var html bytes.Buffer
	for _, p := range panels {
		if err := sourcePanel.Execute(&html, p); err != nil {
			return nil, false
		}
	}
	out := make([]byte, 0, len(page)+html.Len()+len(panels[0].Location))
	out = append(out, page[:i]...)
	out = append(out, html.Bytes()...)
	out = append(out, page[i:]...)
	out = bytes.Replace(out, emptyAt, []byte(`location">`+template.HTMLEscapeString(panels[0].Location)+`</div>`), 1)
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
                    <div data-language="{{.Language}}" class="source-code text-sm bg-neutral-50 border-t border-neutral-100 dark:bg-neutral-900 dark:border-white/10"><pre><code>{{range .Lines}}<span class="source-line"{{if .Current}} aria-current="true"{{end}}><span class="line-number">{{.Number}}</span>{{.Text}}</span>{{end}}</code></pre></div>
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

// readFile is file's source, or nil when it can't be read.
func readFile(file string) []byte {
	src, _ := os.ReadFile(file)
	return src
}

// excerpt is the source around line of src, or nil when src has none.
func excerpt(src []byte, line int) []sourceLine {
	if src == nil {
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
		case "*fmt.wrapError", "*livelaravel.liveError", "*live.callerError", "*live.placedError":
			if next != nil {
				err = next
				continue
			}
			if name == "*live.placedError" {
				return "*template.Error"
			}
		}
		return name
	}
}
