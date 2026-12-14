package live

import (
	"strings"
	"testing"
)

func TestTeleport(t *testing.T) {
	e, err := engineWith(t, map[string]string{"todo.html": `<div><Teleport to="body"><FocusTrap><div role="dialog"><button @click="Save">ok</button></div></FocusTrap></Teleport></div>`})
	if err != nil {
		t.Fatal(err)
	}
	got, err := e.render(&todo{})
	if err != nil {
		t.Fatal(err)
	}
	want := `<div><lv-teleport to="body"><lv-focus-trap><div role="dialog"><button lv-click="Save">ok</button></div></lv-focus-trap></lv-teleport></div>`
	if !strings.Contains(got, want) {
		t.Fatalf("got\n  %s\nwant\n  %s", got, want)
	}
	_, err = engineWith(t, map[string]string{"todo.html": "<div>\n<Teleport>x</Teleport></div>"})
	if err == nil || !strings.Contains(err.Error(), `todo.html:2: <Teleport> needs a target: <Teleport to="body">`) {
		t.Fatalf("no target: %v", err)
	}
}

func TestJSCommands(t *testing.T) {
	for src, want := range map[string]string{
		`js.show('#m', 'fade')`:        `{"op":"show","target":"#m","arg":"fade"}`,
		`js.toggleClass('#m', 'open')`: `{"op":"toggle_class","target":"#m","arg":"open"}`,
		`js.toggleAttr('#m', 'open')`:  `{"op":"toggle_attr","target":"#m","arg":"open"}`,
		`js.focusFirst('#m')`:          `{"op":"focus_first","target":"#m"}`,
		`js.patch('/orders?page=2')`:   `{"op":"patch","arg":"/orders?page=2"}`,
	} {
		c, err := parseJS(strings.TrimPrefix(src, "js."))
		if err != nil {
			t.Fatal(src, err)
		}
		if got := jsonOf(c); got != want {
			t.Errorf("%s: %s, want %s", src, got, want)
		}
	}
	for src, want := range map[string]string{
		`toglle('#m')`:         `no command js.toglle (did you mean toggle?)`,
		`addClass('#m')`:       `js.addClass takes a selector and a value`,
		`show('#m', 'a', 'b')`: `js.show takes a selector, and a transition if you like`,
	} {
		if _, err := parseJS(src); err == nil || err.Error() != want {
			t.Errorf("%s: %v, want %s", src, err, want)
		}
	}
}
