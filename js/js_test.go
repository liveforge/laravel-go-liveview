package js_test

import (
	"encoding/json"
	"testing"

	live "github.com/paulmanoni/laravel-go-liveview"
	"github.com/paulmanoni/laravel-go-liveview/js"
)

func TestCmd(t *testing.T) {
	cases := map[string]live.JS{
		`{"op":"show","target":"#m","arg":"fade"}`:                       js.Show("#m").Transition("fade"),
		`{"op":"set_attr","target":"#m","arg":["aria-expanded","true"]}`: js.SetAttr("#m", "aria-expanded", "true"),
		`{"op":"focus_first","target":"#m"}`:                             js.FocusFirst("#m"),
		`{"op":"visit","arg":"/orders"}`:                                 js.Navigate("/orders"),
		`{"op":"add_class","target":"#m","arg":"open"}`:                  js.AddClass("#m", "open").Transition("ignored"),
		`{"op":"hide","target":"#m"}`:                                    live.Command{Op: "hide", Target: "#m"},
	}
	for want, c := range cases {
		b, err := json.Marshal(c.JS()[0])
		if err != nil || string(b) != want {
			t.Errorf("got %s %v, want %s", b, err, want)
		}
	}
	// A Cmd marshals as its command inside a live.Send message.
	b, _ := json.Marshal(struct{ Then js.Cmd }{js.Focus("#name")})
	if string(b) != `{"Then":{"op":"focus","target":"#name"}}` {
		t.Errorf("in a message: %s", b)
	}
}
