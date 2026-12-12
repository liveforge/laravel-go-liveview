package live

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

// A failure the visitor can't fix is logged; a panic's stack too, in
// development. PublicErrors aren't.
func TestReport(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	e := &Engine{cfg: Config{Dev: true}}
	e.errorText(&PublicError{Msg: "bad input"})
	e.errorText(errors.New("db down"))
	e.errorText(func() (err error) {
		defer func() { err = recovered("live: Save panicked: %v", recover()) }()
		panic("boom")
	}())
	out := buf.String()
	if strings.Contains(out, "bad input") || !strings.Contains(out, "db down") || !strings.Contains(out, "Save panicked: boom") || !strings.Contains(out, "stack=") {
		t.Fatal(out)
	}
}
