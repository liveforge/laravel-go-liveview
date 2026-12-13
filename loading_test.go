package live

import (
	"strings"
	"testing"
)

func TestLoadingAttrs(t *testing.T) {
	e, err := engineWith(t, map[string]string{
		"todo.html": `<span lv-loading="Save">Saving…</span><button lv-loading.attr="disabled" lv-loading="Save" @click="Save">Save</button><i lv-loading lv-loading.remove>idle</i>`,
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := e.render(&todo{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, `<span lv-loading="Save" hidden>`) {
		t.Fatalf("a plain lv-loading starts hidden: %s", got)
	}
	if strings.Count(got, "hidden") != 1 {
		t.Fatalf("only the plain one: %s", got)
	}
}

func TestJSTextAndSet(t *testing.T) {
	c, err := parseJS(`text('#status', 'Saving…')`)
	if err != nil || c.Op != "text" || c.Target != "#status" || c.Arg != "Saving…" {
		t.Fatalf("text: %+v %v", c, err)
	}
	c, err = parseJS(`set('#save', 'disabled', '')`)
	if err != nil || c.Op != "set_attr" || c.Arg.([]string)[0] != "disabled" {
		t.Fatalf("set: %+v %v", c, err)
	}
	if _, err := parseJS(`txt('#a', 'b')`); err == nil || !strings.Contains(err.Error(), "text") {
		t.Fatalf("did you mean: %v", err)
	}
}
