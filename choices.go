package live

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// writeChoices writes Config.Choices for the editor to .live/choices.json
// at the module's root, by function and argument: {"icon":{"1":[…]}}.
func writeChoices(choices map[string]func() []string) {
	root := moduleRoot()
	if root == "" {
		return
	}
	out := map[string]map[string][]string{}
	for key, names := range choices {
		fn, arg, ok := strings.Cut(key, ":")
		if !ok {
			arg = "1"
		}
		list := slices.Clone(names())
		slices.Sort(list)
		if out[fn] == nil {
			out[fn] = map[string][]string{}
		}
		out[fn][arg] = slices.Compact(list)
	}
	b, _ := json.MarshalIndent(out, "", "  ")
	dir := filepath.Join(root, ".live")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		slog.Warn("live: Config.Choices: " + err.Error())
		return
	}
	_ = os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("*\n"), 0o644)
	path := filepath.Join(dir, "choices.json")
	if old, err := os.ReadFile(path); err == nil && string(old) == string(b) {
		return
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		slog.Warn("live: Config.Choices: " + err.Error())
	}
}

// moduleRoot is the folder of the go.mod above the working directory.
func moduleRoot() string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		up := filepath.Dir(dir)
		if up == dir {
			return ""
		}
		dir = up
	}
}
