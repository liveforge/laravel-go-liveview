package live

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"
)

// A native HTML redirect carries one-shot data. Reading the destination
// again would lose it, and a full navigation would lose the focused input.
func TestStatelessFormInBrowser(t *testing.T) {
	chrome := chromePath()
	if chrome == "" {
		t.Skip("no Chrome or Chromium")
	}
	const page = `<form action="/save" enctype="multipart/form-data"><input id="name" name="name"><input type="file" name="file"></form>
<p id="status"></p>
<script inline>
window.addEventListener("load", () => {
 const f = document.querySelector("form"), input = document.querySelector("#name");
 const send = text => {
   const files = new DataTransfer();
   files.items.add(new File([text], "upload.txt"));
   f.elements.file.files = files.files;
   f.requestSubmit();
 };
 input.focus();
 send("12345");
 if (!document.querySelector(".lv-toast")) return;
 send("1234");
 const observer = new MutationObserver(() => {
   if (document.querySelector("#status")?.textContent === "saved") {
     observer.disconnect();
     if (document.activeElement === input) document.body.setAttribute("data-test", "passed");
   }
 });
 observer.observe(document.body, {subtree:true,childList:true,characterData:true});
});
</script>`
	e, err := New(Config{MaxUpload: 4, Templates: fstest.MapFS{"action_page.html": {Data: []byte(page)}}})
	if err != nil {
		t.Fatal(err)
	}
	var posts, gets atomic.Int32
	mux := http.NewServeMux()
	mux.Handle("/_live/", e.Runtime())
	mux.Handle("GET /{$}", e.Page(Proto(&plainFormPage{})))
	mux.HandleFunc("POST /save", func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		if r.Header.Get("Accept") != "text/html" || r.Header.Get(FormHeader) != "" || r.Header.Get("X-Live-Session") != "" {
			t.Errorf("unexpected headers: %v", r.Header)
		}
		f, h, err := r.FormFile("file")
		if err != nil {
			t.Error(err)
			return
		}
		defer f.Close()
		if h.Size != 4 {
			t.Errorf("sent %d bytes", h.Size)
		}
		http.Redirect(w, r, "/done", http.StatusSeeOther)
	})
	mux.HandleFunc("GET /done", func(w http.ResponseWriter, r *http.Request) {
		gets.Add(1)
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<html><body><form><input id="name" name="name"><input type="file" name="file"></form><p id="status">saved</p></body></html>`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, chrome, "--headless=new", "--disable-gpu", "--user-data-dir="+t.TempDir(), "--virtual-time-budget=5000", "--dump-dom", srv.URL).CombinedOutput()
	if err != nil || posts.Load() != 1 || gets.Load() != 1 || !strings.Contains(string(out), `data-test="passed"`) {
		t.Fatalf("Chrome: %v, posts %d, gets %d\n%s", err, posts.Load(), gets.Load(), out)
	}
}

// A socket that never opens must not hold up either submission.
func TestComponentPostInBrowser(t *testing.T) {
	chrome := chromePath()
	if chrome == "" {
		t.Skip("no Chrome or Chromium")
	}
	const script = `<script inline>
 window.WebSocket = class { close() {} };
 window.EventSource = class { close() {} }; // an open stream holds Chrome's virtual time
 window.addEventListener("load", () => {
 const form=document.querySelector("form"), field=form.elements.name;
 field.value="draft";
 let sent=false;
 const obs=new MutationObserver(()=>{
 if(form.hasAttribute("aria-busy")) return;
 if(!sent && field.getAttribute("aria-invalid")==="true" && field.value==="draft" && document.activeElement===field){
 sent=true;
 field.value="good";
 form.requestSubmit();
 }else if(sent && document.querySelector("b").textContent==="good" && !field.hasAttribute("aria-invalid")){
 obs.disconnect();
 document.body.setAttribute("data-test","passed");
 }
 });
 obs.observe(document.body,{attributes:true,subtree:true,childList:true,characterData:true});
 form.requestSubmit();
 form.requestSubmit();
 });
 </script>`
	e, err := engineWith(t, map[string]string{"postpage.html": postTemplate + script})
	if err != nil {
		t.Fatal(err)
	}
	e.cfg.Transport = "websocket"
	var posts atomic.Int32
	mux := http.NewServeMux()
	mux.Handle("/_live/", e.Runtime())
	mux.Handle("GET /{$}", e.Page(Proto(&postPage{})))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/_live/f/") { // not the join HTTP stands in with
			posts.Add(1)
		}
		mux.ServeHTTP(w, r)
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, chrome, "--headless=new", "--disable-gpu", "--user-data-dir="+t.TempDir(), "--virtual-time-budget=5000", "--dump-dom", srv.URL).CombinedOutput()
	if err != nil || posts.Load() != 2 || !strings.Contains(string(out), `data-test="passed"`) {
		t.Fatalf("Chrome: %v posts %d\n%s", err, posts.Load(), out)
	}
}
