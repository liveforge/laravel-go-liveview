package live

import (
	"strings"
	"testing"
)

// A setup script gets only the props it reads: the rest stay on the
// server, unless the script uses props as a whole.
func TestScriptsGetOnlyThePropsTheyRead(t *testing.T) {
	cases := []struct{ name, script, want string }{
		{"reads one", `draw(el, props.points); onUpdate(() => draw(el, props?.points));`,
			`data-lv-props="{&#34;points&#34;:[1]}"`},
		{"reads none", `onMount(() => el.focus());`,
			`data-lv-props="{}"`},
		{"a comment doesn't count", "// props.title\n/* props.urlKey */ " + `draw(el, props.points);`,
			`data-lv-props="{&#34;points&#34;:[1]}"`},
		{"destructured, so all", `const { points } = props; draw(el, points);`,
			`data-lv-props="{&#34;points&#34;:[1],&#34;title&#34;:&#34;&#34;,&#34;urlKey&#34;:&#34;&#34;}"`},
		{"passed whole, so all", `draw(el, props);`,
			`data-lv-props="{&#34;points&#34;:[1],&#34;title&#34;:&#34;&#34;,&#34;urlKey&#34;:&#34;&#34;}"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fs := scriptFS(`<canvas attrs></canvas><script setup>` + c.script + `</script>`)
			e, err := New(Config{Templates: fs})
			if err != nil {
				t.Fatal(err)
			}
			html, err := e.render(&sparkPage{Sales: []float64{1}})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(html, c.want) {
				t.Errorf("want %s in\n%s", c.want, html)
			}
		})
	}

	t.Run("a script in its own file gets all", func(t *testing.T) {
		fs := scriptFS(`<canvas attrs></canvas><script setup src="./lib/spark.js"></script>`)
		fs["lib/spark.js"] = fs["lib/side.js"]
		e, err := New(Config{Templates: fs})
		if err != nil {
			t.Fatal(err)
		}
		html, err := e.render(&sparkPage{Sales: []float64{1}})
		if err != nil {
			t.Fatal(err)
		}
		if want := `&#34;urlKey&#34;:&#34;&#34;`; !strings.Contains(html, want) {
			t.Errorf("want %s in\n%s", want, html)
		}
	})
}
