package live

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

type located struct{}

func (l *located) Mount(ctx context.Context, r *http.Request) error { // mountLine
	return errors.New("no rows")
}

func (l located) Total() (int, error) { return 0, errors.New("no total") } // totalLine

func (l *located) Save(ctx context.Context) error {
	var m map[string]int
	m["x"] = 1 // panicLine
	return nil
}

// lineOf is the line of this file that ends with the comment // mark.
func lineOf(t *testing.T, mark string) string {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for i, line := range strings.Split(string(src), "\n") {
		if strings.HasSuffix(line, "// "+mark) {
			return "caller_test.go:" + strconv.Itoa(i+1)
		}
	}
	t.Fatalf("no line marked %s", mark)
	return ""
}

func at(t *testing.T, err error) string {
	t.Helper()
	f, ok := Frame(err)
	if !ok {
		t.Fatalf("%v: no frame", err)
	}
	return filepath.Base(f.File) + ":" + strconv.Itoa(f.Line)
}

// An error from the app's code says where: the method that returned it,
// or the line that panicked, not the engine's call.
func TestFrame(t *testing.T) {
	l := &located{}
	err := callHook(reflect.ValueOf(l), "Mount", context.Background(), nil)
	if got, want := at(t, err), lineOf(t, "mountLine"); got != want {
		t.Errorf("Mount: %s, want %s", got, want)
	}
	if err.Error() != "no rows" || errors.Unwrap(err).Error() != "no rows" {
		t.Errorf("the error reads as the app's: %v", err)
	}

	_, err = fieldOf(reflect.ValueOf(l), "Total")
	if got, want := at(t, err), lineOf(t, "totalLine"); got != want {
		t.Errorf("Total, a method of the value: %s, want %s", got, want)
	}

	s := &Session{}
	err = s.call(context.Background(), l, "Save", nil)
	if got, want := at(t, err), lineOf(t, "panicLine"); got != want {
		t.Errorf("panic: %s, want %s", got, want)
	}

	if _, ok := Frame(errors.New("plain")); ok {
		t.Error("a plain error has no frame")
	}
}
