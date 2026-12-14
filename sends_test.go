package live

import (
	"strings"
	"testing"
)

func TestOnCheckedAgainstSends(t *testing.T) {
	load := func(src string) error {
		_, err := New(Config{Templates: scriptFS(src)})
		return err
	}
	// Without the live command's list, on() isn't checked.
	if err := load(`<i></i><script setup>on("ChartPonts", (m) => m)</script>`); err != nil {
		t.Fatal(err)
	}
	Sends("ChartPoints", "Ticked")
	t.Cleanup(func() {
		sent.Lock()
		sent.names, sent.pkgs = map[string]bool{}, map[string]bool{}
		sent.Unlock()
	})
	cases := map[string]string{
		"<i></i>\n<script setup>\non(\"ChartPonts\", (m) => m)</script>":             `sparkline.html:3: on("ChartPonts"): no live.Send in the module sends a ChartPonts (did you mean ChartPoints?)`,
		`<i></i><script setup>on("Zzz", (m) => m)</script>`:                          `sends ChartPoints, Ticked`,
		`<i></i><script setup>on("ChartPoints", (m) => m); on('Ticked', f)</script>`: ``,
		`<i></i><script setup>Live.on("Other", f); // on("Nope")
</script>`: ``,
	}
	for src, want := range cases {
		err := load(src)
		switch {
		case want == "" && err != nil:
			t.Errorf("%q: %v", src, err)
		case want != "" && (err == nil || !strings.Contains(err.Error(), want)):
			t.Errorf("%q: got %v, want %s", src, err, want)
		}
	}
}
