package devtool

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// edits are the file changes of one setup run. Each write is made at
// once, or, in a dry run, kept to be shown; a write that changes nothing
// is no change. Reads see the run's own writes.
type edits struct {
	root  string
	dry   bool
	check bool              // live doctor's: what an app may leave out isn't a problem
	was   map[string]string // a changed file's text before the run ("" when new)
	now   map[string][]byte
	order []string
}

func newEdits(root string, dry bool) *edits {
	return &edits{root: root, dry: dry, was: map[string]string{}, now: map[string][]byte{}}
}

func (e *edits) read(p string) ([]byte, error) {
	if b, ok := e.now[p]; ok {
		return b, nil
	}
	return os.ReadFile(p)
}

func (e *edits) exists(p string) bool {
	_, ok := e.now[p]
	return ok || exists(p)
}

func (e *edits) write(p string, b []byte) error {
	old, err := e.read(p)
	if err == nil && bytes.Equal(old, b) {
		return nil
	}
	if _, seen := e.was[p]; !seen {
		e.was[p] = string(old)
		e.order = append(e.order, p)
	}
	e.now[p] = b
	if e.dry {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, b, 0o644)
}

func (e *edits) changed() bool { return len(e.order) > 0 }

// report writes a step's line: + for a change a dry run would make,
// else ✓.
func (e *edits) report(w io.Writer, changed bool, format string, args ...any) {
	mark := "✓"
	if e.dry && changed {
		mark = "+"
	}
	fmt.Fprintf(w, "  "+mark+" "+format+"\n", args...)
}

// show writes each changed file's diff.
func (e *edits) show(w io.Writer) {
	for _, p := range e.order {
		rel, err := filepath.Rel(e.root, p)
		if err != nil {
			rel = p
		}
		if e.was[p] == "" {
			fmt.Fprintf(w, "\n+++ %s (new)\n", rel)
		} else {
			fmt.Fprintf(w, "\n--- %s\n+++ %s\n", rel, rel)
		}
		lineDiff(w, e.was[p], string(e.now[p]))
	}
}

// lineDiff writes the lines that differ, with a line of context around
// each run of changes.
func lineDiff(w io.Writer, a, b string) {
	x, y := splitLines(a), splitLines(b)
	// The longest common subsequence, by dynamic programming: the files
	// it is used on are small.
	n, m := len(x), len(y)
	lcs := make([][]int, n+1)
	for i := range lcs {
		lcs[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if x[i] == y[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	type line struct {
		op   byte
		text string
	}
	var ops []line
	i, j := 0, 0
	for i < n || j < m {
		switch {
		case i < n && j < m && x[i] == y[j]:
			ops = append(ops, line{' ', x[i]})
			i, j = i+1, j+1
		case j < m && (i == n || lcs[i][j+1] >= lcs[i+1][j]):
			ops = append(ops, line{'+', y[j]})
			j++
		default:
			ops = append(ops, line{'-', x[i]})
			i++
		}
	}
	shown := make([]bool, len(ops))
	for k, o := range ops {
		if o.op != ' ' {
			for c := max(0, k-1); c <= min(len(ops)-1, k+1); c++ {
				shown[c] = true
			}
		}
	}
	gap := false
	for k, o := range ops {
		if !shown[k] {
			gap = true
			continue
		}
		if gap {
			fmt.Fprintln(w, "  …")
			gap = false
		}
		fmt.Fprintf(w, "%c %s\n", o.op, o.text)
	}
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}
