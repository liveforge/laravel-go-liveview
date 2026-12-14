package live

import (
	"fmt"
	"runtime"
	"sort"
	"strings"
	"sync"
)

// sent is what the live command found the module sending: the type
// names of its live.Send calls, and the packages its registration files
// declared them for.
var sent = struct {
	sync.Mutex
	names map[string]bool
	pkgs  map[string]bool
}{names: map[string]bool{}, pkgs: map[string]bool{}}

// Sends records the names of the types the module sends with Send, so
// a <script setup>'s on("Name", fn) is checked when its template loads.
// The live command's registration file calls it, once per package, when
// it could read the type of every Send in the module; nothing else
// needs to.
func Sends(names ...string) struct{} {
	pc, _, _, ok := runtime.Caller(1)
	if !ok {
		return struct{}{}
	}
	pkg := strings.TrimSuffix(callerPackage(runtime.FuncForPC(pc).Name()), "_test")
	sent.Lock()
	defer sent.Unlock()
	sent.pkgs[pkg] = true
	for _, n := range names {
		sent.names[n] = true
	}
	return struct{}{}
}

// checkOn reports an on("Name") that no Send of the module sends, for a
// component of a package the live command declared sends for.
func checkOn(pkg, name string) string {
	sent.Lock()
	defer sent.Unlock()
	if !sent.pkgs[pkg] || sent.names[name] {
		return ""
	}
	names := make([]string, 0, len(sent.names))
	for n := range sent.names {
		names = append(names, n)
	}
	sort.Strings(names)
	hint := didYouMean(name, names)
	if hint == "" && len(names) > 0 {
		hint = "; it sends " + strings.Join(names, ", ")
	}
	return fmt.Sprintf("on(%q): no live.Send in the module sends a %s%s", name, name, hint)
}
