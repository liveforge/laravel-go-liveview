package live

import (
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"strconv"
	"strings"
)

// A template is compiled before Go parses it: its scripts go, a component
// tag becomes a call, and a slot's content a template of its own. So the
// line Go's errors name isn't the file's. In Dev the compiled text says
// where its pieces come from, in comments the parser drops, and an error
// is told with the file's own line.

var (
	lineMark    = regexp.MustCompile(`\{\{/\*@(\d+)\*/\}\}`)
	parsedAt    = regexp.MustCompile(`template: ([^\s:"]+\.html):(\d+):(?:(\d+):)?`)
	executing   = regexp.MustCompile(`template: ([^\s:"]+\.html):(\d+): executing "[^"]*" at <(.*?)>:`)
	singleQuote = regexp.MustCompile(`malformed character constant: '([^'\n]*)'`)
)

const brokenCall = "error calling lvBroken: "

func markLine(n int) string { return "{{/*@" + strconv.Itoa(n) + "*/}}" }

// trimBody is a compiled template without the space around it, its first
// mark kept right.
func trimBody(out string) string {
	m := lineMark.FindStringSubmatchIndex(out)
	if m == nil || m[0] != 0 {
		return strings.TrimSpace(out)
	}
	n, _ := strconv.Atoi(out[m[2]:m[3]])
	rest := strings.TrimLeft(out[m[1]:], " \t\r\n")
	n += strings.Count(out[m[1]:len(out)-len(rest)], "\n")
	return markLine(n) + strings.TrimRight(rest, " \t\r\n")
}

// fileLine is the file's line for a place in its compiled text; col is
// -1 when the error doesn't say.
func fileLine(compiled string, line, col int) int {
	at := 0
	for n := 1; n < line; n++ {
		k := strings.IndexByte(compiled[at:], '\n')
		if k < 0 {
			break
		}
		at += k + 1
	}
	if col > 0 {
		at = min(at+col, len(compiled))
	}
	var mark []int
	for _, m := range lineMark.FindAllStringSubmatchIndex(compiled, -1) {
		if m[0] > at && mark != nil {
			break
		}
		mark = m
		if m[0] > at {
			break // the first there is
		}
	}
	if mark == nil {
		return line
	}
	n, _ := strconv.Atoi(compiled[mark[2]:mark[3]])
	if mark[1] < at {
		n += strings.Count(compiled[mark[1]:at], "\n")
	}
	return n
}

// parseProblem is Go's parse error of file's compiled text, with the
// file's line and what usually helps.
func parseProblem(file, compiled, msg string) string {
	m := parsedAt.FindStringSubmatchIndex(msg)
	if m == nil {
		return file + ": " + msg
	}
	line, _ := strconv.Atoi(msg[m[4]:m[5]])
	msg = strings.TrimSpace(msg[m[1]:])
	if lineMark.MatchString(compiled) {
		line = fileLine(compiled, line, -1)
	}
	if q := singleQuote.FindStringSubmatch(msg); q != nil {
		msg = fmt.Sprintf("a template's text takes double quotes or backticks: \"%s\", not '%s'", q[1], q[1])
	}
	return fmt.Sprintf("%s:%d: %s", file, line, msg)
}

// placedError is a template's error with the lines of its files.
type placedError struct {
	err error
	msg string
}

func (e *placedError) Error() string        { return e.msg }
func (e *placedError) Is(target error) bool { return errors.Is(e.err, target) }
func (e *placedError) As(target any) bool   { return errors.As(e.err, target) }

// Unwrap is the app's own error, past the ones that only say which
// template called which; nil when the template itself is wrong.
func (e *placedError) Unwrap() error {
	err := e.err
	for err != nil && strings.Contains(err.Error(), "template: ") {
		err = errors.Unwrap(err)
	}
	if err == nil || strings.Contains(e.err.Error(), brokenCall) {
		return nil
	}
	return err
}

// placed is err with the files' own lines in place of the compiled ones.
func (e *Engine) placed(err error) error {
	if err == nil {
		return nil
	}
	was := err.Error()
	// A template that doesn't load is told by what is wrong with it, not
	// by the page that found out.
	if i := strings.LastIndex(was, brokenCall); i >= 0 {
		return &placedError{err: err, msg: was[i+len(brokenCall):]}
	}
	compiled := e.compiled.Load()
	if compiled == nil {
		return err
	}
	msg := parsedAt.ReplaceAllStringFunc(was, func(s string) string {
		m := parsedAt.FindStringSubmatch(s)
		text, ok := (*compiled)[m[1]]
		if !ok {
			return s
		}
		line, _ := strconv.Atoi(m[2])
		col := -1
		if m[3] != "" {
			col, _ = strconv.Atoi(m[3])
		}
		return fmt.Sprintf("template: %s:%d:", m[1], fileLine(text, line, col))
	})
	all := executing.FindAllStringSubmatchIndex(msg, -1)
	if all == nil {
		return err
	}
	// The template that failed, without those that called it.
	m := all[len(all)-1]
	expr := strings.ReplaceAll(strings.ReplaceAll(msg[m[6]:m[7]], "$lvd", ""), "lvCtx $ ", "")
	return &placedError{err: err, msg: fmt.Sprintf("%s:%s: %s, at {{%s}}", msg[m[2]:m[3]], msg[m[4]:m[5]], strings.TrimSpace(msg[m[1]:]), expr)}
}

// TemplateSource is the source of a template by the name its errors give:
// its path in Config.Templates, or under its package's import path.
func (e *Engine) TemplateSource(name string) ([]byte, error) {
	fsys, _ := templateFS(e.cfg.Templates, e.cfg.Dev)
	return fs.ReadFile(fsys, name)
}

// hole is a comment holding the place of what was taken out.
var hole = regexp.MustCompile(`\{\{/\*\s*\*/\}\}`)

// holeFor is a text that draws nothing, as long as s and with its lines.
func holeFor(s string) string {
	blank := func(s string) string {
		return strings.Map(func(r rune) rune {
			if r == '\n' {
				return r
			}
			return ' '
		}, strings.ToValidUTF8(s, " "))
	}
	if len(s) < 8 || strings.TrimSpace(s) == "" {
		return blank(s)
	}
	b := []byte(s[4 : len(s)-4])
	for i, c := range b {
		if c != '\n' {
			b[i] = ' '
		}
	}
	return "{{/*" + string(b) + "*/}}"
}
