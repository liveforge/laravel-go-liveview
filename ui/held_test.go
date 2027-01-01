package ui_test

import (
	"strings"
	"testing"
	"testing/fstest"

	live "github.com/liveforge/laravel-go-liveview"
)

// A click elsewhere on a page leaves the kit's table alone: fifty rows
// drawn again take seventy times as long. Something added to DataTable, or
// to what its cells often draw, that the engine can't follow ends that, and
// is named here.
func TestTableIsNotDrawnForAClickElsewhere(t *testing.T) {
	e, err := live.New(live.Config{Templates: fstest.MapFS{"real.html": {Data: []byte(realTpl)}}})
	if err != nil {
		t.Fatal(err)
	}
	e.Page(func() any { return &realPage{N: 2} })
	for _, line := range e.Untracked() {
		if strings.Contains(line, "<DataTable>") || strings.Contains(line, "keeps its table drawing") {
			t.Error(line)
		}
	}
}
