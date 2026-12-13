package devtool

import "testing"

func TestGitRef(t *testing.T) {
	for v, want := range map[string]string{
		"v0.13.0":                               "v0.13.0",
		"v0.13.1-0.20261213073000-4c872f749b41": "4c872f749b41",
	} {
		if got := gitRef(v); got != want {
			t.Errorf("gitRef(%q) = %q, want %q", v, got, want)
		}
	}
}
