package devtool

import (
	_ "embed"
	"path/filepath"
	"strings"
)

// A go.laravel.com app keeps skills for coding agents in .agents/skills,
// and AGENTS.md lists them. The skill for live pages points to the docs
// of the installed version, so it stays right when the app upgrades.

//go:embed skill.md
var skillText string

const skillFile = ".agents/skills/live-pages/SKILL.md"

const skillLine = "- `live-pages` — Live pages and components (`go`/`html` pairs, `livelaravel.Page` routes): version-matched docs, `live vet`, `livetest` and debugging a running page."

// addSkill writes the skill in an app that has skills, once: from then
// on it is the app's to change.
func addSkill(e *edits, root string) (bool, error) {
	p := filepath.Join(root, filepath.FromSlash(skillFile))
	if !exists(filepath.Join(root, ".agents", "skills")) || e.exists(p) {
		return false, nil
	}
	if err := e.write(p, []byte(skillText)); err != nil {
		return false, err
	}
	agents := filepath.Join(root, "AGENTS.md")
	b, err := e.read(agents)
	if err != nil || strings.Contains(string(b), "live-pages") {
		return true, nil
	}
	lines := strings.Split(string(b), "\n")
	last := -1
	for i, l := range lines {
		if strings.HasPrefix(l, "- `") && exists(filepath.Join(root, ".agents", "skills", strings.Split(l, "`")[1])) {
			last = i
		}
	}
	if last < 0 {
		return true, nil // its list of skills isn't the framework's
	}
	lines = append(lines[:last+1], append([]string{skillLine}, lines[last+1:]...)...)
	return true, e.write(agents, []byte(strings.Join(lines, "\n")))
}
