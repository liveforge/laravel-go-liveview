package live

import (
	"html/template"
	"slices"
	"text/template/parse"
)

// Blocks. Every template is in one set, where a name is one template, but
// a {{define}} belongs to the view that writes it: two pages that extend a
// layout each fill its {{block "content"}} for themselves. So a view that
// uses a name several files define gets copies of its own of what it
// includes, named name@view, reading the blocks as Go's parser would have
// them: its own first, then those of the views it includes.

// fileBlocks are a file's templates as parsed: main, what it renders as,
// and what it defines.
type fileBlocks struct {
	main  string
	trees map[string]*parse.Tree
}

func parseBlocks(main, file, body string) (fileBlocks, error) {
	tr := parse.New(main)
	tr.Mode = parse.SkipFuncCheck
	trees := map[string]*parse.Tree{}
	_, err := tr.Parse(body, "{{", "}}", trees)
	for _, tr := range trees {
		tr.ParseName = file
	}
	return fileBlocks{main: main, trees: trees}, err
}

// isolateBlocks gives each view its own of the blocks several files define.
func isolateBlocks(t *template.Template, files []fileBlocks) error {
	owners, shared := map[string]int{}, map[string]bool{}
	byMain := map[string]fileBlocks{}
	for _, f := range files {
		byMain[f.main] = f
		for name := range f.trees {
			if name == f.main || name == f.main+":live" || name == f.main+":own" {
				continue
			}
			if owners[name]++; owners[name] > 1 {
				shared[name] = true
			}
		}
	}
	if len(shared) == 0 {
		return nil
	}
	for _, f := range files {
		// The names as f sees them, and what it reaches through them.
		sees := map[string]*parse.Tree{}
		uses := map[string][]string{}
		take := func(from fileBlocks) {
			for name, tr := range from.trees {
				if sees[name] == nil {
					sees[name] = tr
				}
			}
		}
		take(f)
		var visit func(name string)
		visit = func(name string) {
			tr := sees[name]
			if tr == nil {
				if inc, ok := byMain[name]; ok && !isComponentTemplate(name) {
					take(inc)
					tr = sees[name]
				}
			}
			if tr == nil || uses[name] != nil || tr.Root == nil {
				return
			}
			uses[name] = []string{}
			blockNames(tr.Root, func(n string, _ func(string)) {
				uses[name] = append(uses[name], n)
				visit(n)
			})
		}
		own := []string{f.main, f.main + ":live", f.main + ":own"}
		for name := range f.trees {
			if len(name) > 5 && name[:5] == "slot:" {
				own = append(own, name) // drawn by name, and f's alone
			}
		}
		slices.Sort(own)
		for _, name := range own {
			visit(name)
		}
		// Those that come to a shared name are copied for f.
		private := map[string]bool{}
		for changed := true; changed; {
			changed = false
			for name, to := range uses {
				if private[name] {
					continue
				}
				if shared[name] || slices.ContainsFunc(to, func(n string) bool { return private[n] }) {
					private[name], changed = true, true
				}
			}
		}
		for name := range private {
			tr := sees[name].Copy()
			blockNames(tr.Root, func(n string, rename func(string)) {
				if private[n] && !slices.Contains(own, n) {
					rename(n + "@" + f.main)
				}
			})
			at := name
			if !slices.Contains(own, name) {
				at += "@" + f.main
			}
			tr.Name = at
			if _, err := t.AddParseTree(at, tr); err != nil {
				return err
			}
		}
	}
	return nil
}

func isComponentTemplate(name string) bool { return len(name) > 2 && name[:2] == "x-" }

// blockNames calls fn with each template n names, by {{template}} or
// {{render}}, and what renames it there.
func blockNames(n parse.Node, fn func(name string, rename func(string))) {
	walk(n, true, func(n parse.Node, _ bool) {
		switch n := n.(type) {
		case *parse.TemplateNode:
			fn(n.Name, func(to string) { n.Name = to })
		case *parse.CommandNode:
			if len(n.Args) < 2 {
				return
			}
			id, ok := n.Args[0].(*parse.IdentifierNode)
			s, ok2 := n.Args[1].(*parse.StringNode)
			if ok && ok2 && id.Ident == "render" {
				fn(s.Text, func(to string) { s.Text = to })
			}
		}
	})
}
