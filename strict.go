package live

import (
	"fmt"
	"log"
	"reflect"
	"strings"
	"testing"
)

// namedHandlers are the handler names the templates and scripts in
// handlers name: the calls the app's own markup and code make.
func namedHandlers(handlers map[string][]handlerUse) *map[string]bool {
	named := map[string]bool{}
	for _, uses := range handlers {
		for _, u := range uses {
			if u.nargs <= bindUse || strings.HasPrefix(u.name, "{{") {
				continue // a bound field, or a name the data gives
			}
			named[u.name] = true
		}
	}
	return &named
}

// browserMayCall says whether the browser may call handler name of
// target: under StrictHandlers, only one a template or script names, or
// Config.Handlers lists. Without it every handler may be called, and in
// Dev the first call of one nothing names is logged.
func (e *Engine) browserMayCall(target any, name string) error {
	if named := e.named.Load(); named != nil && (*named)[name] {
		return nil
	}
	for _, h := range e.cfg.Handlers {
		if h == name {
			return nil
		}
	}
	if !e.cfg.StrictHandlers {
		if e.cfg.Dev && !testing.Testing() { // a test calls handlers by name
			if _, seen := e.unnamedLog.LoadOrStore(name, true); !seen {
				log.Printf("live: the browser called %T.%s, which no template or script names; with Config.StrictHandlers it is refused (list it in Config.Handlers if hand-written JS calls it)", target, name)
			}
		}
		return nil
	}
	return &NoHandlerError{Name: name, Page: fmt.Sprintf("%T", target)}
}

// keptFromBrowser says a struct field is never the browser's to set:
// tagged `live:"-"` or `json:"-"`, as an event's struct argument skips
// it.
func keptFromBrowser(tag reflect.StructTag) bool {
	lt, _, _ := strings.Cut(tag.Get("live"), ",")
	return lt == "-" || tag.Get("json") == "-"
}
