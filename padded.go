package live

import (
	"fmt"
	"log/slog"
	"strconv"
	"sync"

	"github.com/paulmanoni/laravel-go-liveview/internal/tmplcheck"
)

var paddedSeen sync.Map

// warnPadded logs, once each, the strings src compares with a space at
// their edge ({{if eq .Layout " grid"}}): never true, and usually an HTML
// formatter's doing. Development only; it isn't an error, as a space may
// be meant.
func warnPadded(name, src string) {
	for _, p := range tmplcheck.PaddedStrings(src) {
		key := name + ":" + strconv.Itoa(p.At) + ":" + p.Text
		if _, dup := paddedSeen.LoadOrStore(key, true); dup {
			continue
		}
		slog.Warn(fmt.Sprintf("live: %s:%d: %s", name, line(src, p.At), p.Message()))
	}
}
