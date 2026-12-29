package devtool

import (
	"fmt"
	"strings"
	"testing"
)

func TestFormHints(t *testing.T) {
	const src = `<!-- <form action="/ignored"> -->
<form action="/save"><Input required /><input required></form>
<form method="patch" novalidate><input required></form>
<form lv-action="save"><input required></form>
<form method="get" action="/search"></form>
<form method="post" @submit="Save"></form>
<form lv-native method="post"></form>
<form target="_blank" action="/else"></form>
<form action="https://example.com"></form>
<script>const x = '<form action="/ignored">'</script>`
	var out strings.Builder
	formHints(src, func(line int, msg string) { fmt.Fprintf(&out, "orders.html:%d: %s\n", line, msg) })
	got := out.String()
	if strings.Count(got, "lv-native") != 2 || strings.Count(got, "novalidate") != 2 || !strings.Contains(got, "orders.html:2:") || !strings.Contains(got, "orders.html:4:") {
		t.Fatal(got)
	}
}
