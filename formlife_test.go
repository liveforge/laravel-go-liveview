package live

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"
)

type editModalPage struct {
	Open   State[bool]
	Record int
}

func (*editModalPage) Template() string             { return "modal" }
func (p *editModalPage) Show(context.Context) error { p.Open.Set(true); return nil }
func (p *editModalPage) Hide(context.Context) error { p.Open.Set(false); return nil }
func (p *editModalPage) Next(context.Context) error { p.Record++; return nil }
func (p *editModalPage) Save(ctx context.Context, f levelForm) error {
	return Invalid("name", "Check name")
}
func (p *editModalPage) Other(ctx context.Context, f levelForm) error {
	return Invalid("name", "Other error")
}

type EditModal struct {
	LiveComponent
	Open     State[bool] `live:",show"`
	Children Node
}

func (m *EditModal) Close(context.Context) error { m.Open.Set(false); return nil }

var _ = Register[EditModal]()

const editForm = `<form id="edit-{{.Record}}" @submit="Save"><input name="name"><i>{{error "name" "Save"}}</i></form>`
const otherForm = `<form id="other" @submit="Other"><input name="name"><b>{{error "name" "Other"}}</b></form>`

func TestModalErrorsFollowForm(t *testing.T) {
	for _, tc := range []struct{ name, body, event string }{
		{"client state", `{{if .Open}}` + editForm + `{{end}}`, SetEvent},
		{"conditional", `{{if .Open}}` + editForm + `{{end}}`, "Hide"},
		{"hidden", `<section {{if not .Open}}hidden{{end}}>` + editForm + `</section>`, "Hide"},
		{"record", editForm, "Next"},
		{"component", `<script setup>import EditModal from "./components/edit_modal"</script><EditModal :open=".Open">` + editForm + `</EditModal>`, "Close"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, err := engineWith(t, map[string]string{"modal.html": tc.body + otherForm, "components/edit_modal.html": `<dialog>{{.Children}}</dialog>`})
			if err != nil {
				t.Fatal(err)
			}
			p := &editModalPage{}
			p.Open.Set(true)
			s, _ := newSession(e, p)
			ctx := context.Background()
			if _, err := s.renderRoot(ctx); err != nil {
				t.Fatal(err)
			}
			b := newBrowser()
			b.apply(t, s.Render().Trees)
			event := func(cid, name string, args map[string]any) Patch {
				patch := s.ComponentEvent(ctx, cid, name, args)
				if patch.Error != "" {
					t.Fatal(patch.Error)
				}
				b.apply(t, patch.Trees)
				return patch
			}
			event("", "Other", nil)
			first := event("", "Save", nil)
			second := event("", "Save", nil)
			if first.FailureID == "" || first.FailureID == second.FailureID || !strings.Contains(b.html("c0"), "Check name") {
				t.Fatal(first, second, b.html("c0"))
			}
			event("", dismissErrorsEvent, map[string]any{"id": first.FailureID})
			if !s.form("Save").Has("name") {
				t.Fatal("late close cleared newer error")
			}
			cid := ""
			if tc.event == "Close" {
				cid = "c1"
			}
			if tc.event == SetEvent {
				event(cid, tc.event, map[string]any{"field": "Open", "value": false})
			} else {
				event(cid, tc.event, nil)
			}
			event("", "Show", nil)
			if s.form("Save").Has("name") || strings.Contains(b.html("c0"), "Check name") || !strings.Contains(b.html("c0"), "Other error") {
				t.Fatal(s.errs, b.html("c0"))
			}
		})
	}
}

func TestDismissRouteFormErrors(t *testing.T) {
	e, err := actionEngine(t, `<form action="/orders" method="post" name="orders"><i>{{error "name" "orders"}}</i></form>`)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	s, _ := newSession(e, &actionPage{})
	if _, err := s.renderRoot(ctx); err != nil {
		t.Fatal(err)
	}
	s.Render()
	const body = `{"errors":{"name":["Required"]}}`
	token := e.SignReceipt(Receipt{Session: s.id, Form: "action_page.html#0", Status: 422, Path: "/orders"}, []byte(body))
	p := s.Event(ctx, ActionEvent, map[string]any{"receipt": token, "body": body, "bag": "orders"})
	if p.FailureID == "" || !s.form("orders").Has("name") {
		t.Fatal(p)
	}
	s.Event(ctx, dismissErrorsEvent, map[string]any{"id": p.FailureID})
	if s.form("orders").Has("name") {
		t.Fatal(s.errs)
	}
}

func TestModalValidationInBrowser(t *testing.T) {
	chrome := chromePath()
	if chrome == "" {
		t.Skip("no Chrome or Chromium")
	}
	const page = `<dialog><form id="edit" @submit="Save"><input name="name" aria-describedby="note"><i id="note" role="alert">{{error "name" "Save"}}</i></form></dialog>` + otherForm + `
 <script inline>
 window.addEventListener("load",async()=>{
   const q = s => document.querySelector(s);
   const d = q("dialog"), form = q("#edit"), input = form.elements.name;
   const wait = async f => {
     for (let n = 0; n < 300; n++) {
       if (f()) return;
       await new Promise(r => setTimeout(r, 10));
     }
     throw Error("timed out");
   };
   const invalid = el => el.getAttribute("aria-invalid") === "true";
   await wait(() => q(".lv-connected"));
   d.showModal();
   input.value = "draft";
   form.requestSubmit();
   await wait(() => invalid(input) && q("#note").textContent === "Check name");
   if (invalid(q("#other [name=name]"))) return;
   q("#other").requestSubmit();
   await wait(() => invalid(q("#other [name=name]")));
   d.close();
   await wait(() => !q("#note").textContent);
   d.showModal();
   if (invalid(input) || input.value !== "draft" || !invalid(q("#other [name=name]"))) return;
   form.requestSubmit();
   await wait(() => q("#note").textContent === "Check name" && !q("#note").hidden);
   form.reset();
   await wait(() => !q("#note").textContent);
   // Close before the response and reopen the same node immediately.
   form.requestSubmit();
   d.close();
   d.showModal();
   await wait(() => !form.hasAttribute("aria-busy") && !q("#note").textContent);
   if (invalid(input) || !invalid(q("#other [name=name]"))) return;
   form.requestSubmit();
   await wait(() => invalid(input));
   form.hidden = true;
   await wait(() => !q("#note").textContent);
   form.hidden = false;
   if (!invalid(input) && invalid(q("#other [name=name]"))) document.body.setAttribute("data-test", "passed");
 });
 </script>`
	for name, page := range map[string]string{
		"events": page,
		"posts":  strings.ReplaceAll(page, `@submit=`, `method="post" @submit=`),
	} {
		t.Run(name, func(t *testing.T) {
			e, err := engineWith(t, map[string]string{"modal.html": page})
			if err != nil {
				t.Fatal(err)
			}
			e.cfg.Transport = "http"
			mux := http.NewServeMux()
			mux.Handle("/_live/", e.Runtime())
			mux.Handle("/", e.Page(Proto(&editModalPage{})))
			srv := httptest.NewServer(mux)
			defer srv.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			out, err := exec.CommandContext(ctx, chrome, "--headless=new", "--disable-gpu", "--user-data-dir="+t.TempDir(), "--virtual-time-budget=8000", "--dump-dom", srv.URL).CombinedOutput()
			if err != nil || !strings.Contains(string(out), `data-test="passed"`) {
				t.Fatalf("Chrome: %v\n%s", err, out)
			}
		})
	}
}
