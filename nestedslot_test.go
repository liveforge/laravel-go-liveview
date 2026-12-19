package live

import (
	"context"
	"strings"
	"testing"
)

// Holder has named slots and children, to hold other components.
type Holder struct {
	Component
	Title    Node
	Footer   Node
	Children Node
}

var _ = Register[Holder]()

type nestedPage struct {
	Rows []Order
	Cols []forCol
	Show bool
}

func (p *nestedPage) Template() string { return "nest" }

func (p *nestedPage) Change(context.Context) error {
	p.Rows = append(p.Rows, Order{3, "9"})
	p.Show = !p.Show
	return nil
}

var nestFiles = map[string]string{
	"components/table.html":   tableFiles["components/table.html"],
	"components/if_card.html": string(ifFiles["components/if_card.html"].Data),
	"components/holder.html":  `<section><h1>{{.Title}}</h1>{{.Children}}<footer>{{.Footer}}</footer></section>`,
	"nest.html": `<script setup>import Table from "./components/table"; import IfCard from "./components/if_card"; import Holder from "./components/holder"</script>
<main>
<!-- 1. A > B > slot:b: B's -->
<Holder id="one"><Table :rows="Rows"><slot:col label="ID" as="o">#{{ o.ID }}</slot:col></Table></Holder>
<!-- 2 and 5. three deep, a slot after the inner one, the same name at each level -->
<Holder><slot:title>outer</slot:title><Holder><Holder><slot:title>inner</slot:title>deep</Holder><slot:title>middle</slot:title></Holder></Holder>
<!-- 3. inside a named slot -->
<Holder><slot:footer><IfCard><slot:title>in footer</slot:title>card</IfCard></slot:footer>body</Holder>
<!-- 4. inside a repeated slot's row, reading its value -->
<Table :rows="Rows"><slot:col label="Card" as="o"><IfCard><slot:title>T{{ o.ID }}</slot:title>c</IfCard></slot:col></Table>
<!-- 6. :if, :else and :for within their own component -->
<Holder><slot:title :if="Show">shown</slot:title><slot:title :else>hidden</slot:title><Holder><slot:title :if="!Show">in-yes</slot:title><slot:title :else>in-no</slot:title></Holder></Holder>
<Holder><Table :rows="Rows"><slot:col :for="_, c := range Cols" :label="c.Label" as="o">{{ c.Prefix }}{{ o.Total }}</slot:col></Table></Holder>
</main>`,
}

// A slot tag is the nearest component's (#136).
func TestSlotTagsAreTheNearestComponents(t *testing.T) {
	e, err := engineWith(t, nestFiles)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := newSession(e, &nestedPage{Rows: []Order{{1, "5"}, {2, "7"}}, Cols: []forCol{{"Total", "$"}}})
	b := newBrowser()
	b.apply(t, s.Render().Trees)
	check := func(when string, want []string) {
		t.Helper()
		out, err := s.renderRoot(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		got := stripMarkers(out)
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: missing %s in\n%s", when, w, got)
			}
		}
	}
	check("first", []string{
		`<section id="one"><h1></h1><table><tr><th>ID</th></tr><tr><td>#1</td></tr><tr><td>#2</td></tr></table><footer></footer></section>`,
		`<section><h1>outer</h1><section><h1>middle</h1><section><h1>inner</h1>deep<footer></footer></section><footer></footer></section><footer></footer></section>`,
		`<section><h1></h1>body<footer><div class="card"><h2>in footer</h2>card</div></footer></section>`,
		`<tr><th>Card</th></tr><tr><td><div class="card"><h2>T1</h2>c</div></td></tr><tr><td><div class="card"><h2>T2</h2>c</div></td></tr>`,
		`<section><h1>hidden</h1><section><h1>in-yes</h1><footer></footer></section><footer></footer></section>`,
		`<tr><th>Total</th></tr><tr><td>$5</td></tr><tr><td>$7</td></tr>`,
	})

	p := s.Event(context.Background(), "Change", nil)
	if p.Error != "" {
		t.Fatal(p.Error)
	}
	b.apply(t, p.Trees)
	b.same(t, s)
	check("after Change", []string{
		`<td>#3</td>`,
		`<h2>T3</h2>`,
		`<section><h1>shown</h1><section><h1>in-no</h1>`,
		`<td>$9</td>`,
	})
}

func TestNestedSlotMistakes(t *testing.T) {
	for src, want := range map[string]string{
		// Holder has a footer; IfCard, where the tag is, hasn't.
		`<Holder><IfCard><slot:footer>x</slot:footer></IfCard></Holder>`: `IfCard has no slot "footer"`,
		// An :else pairs with an :if of its own component only.
		`<Holder><slot:title :if="Show">a</slot:title><IfCard><slot:title :else>b</slot:title></IfCard></Holder>`: `no :if before it`,
		`<Holder><IfCard><slot:title>x</slot:title></Holder>`:                                                     `nest.html:2: <IfCard>: no </IfCard>`,
	} {
		files := map[string]string{}
		for k, v := range nestFiles {
			files[k] = v
		}
		files["nest.html"] = `<script setup>import IfCard from "./components/if_card"; import Holder from "./components/holder"</script>
` + src
		_, err := engineWith(t, files)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %q, got %v", src, want, err)
		}
	}
}
