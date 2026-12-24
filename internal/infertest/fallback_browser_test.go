package infertest

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	live "github.com/liveforge/laravel-go-liveview"
)

// network stands between the browser and the server, and does to a
// websocket what a bad network or proxy does.
type network struct {
	to string

	mu     sync.Mutex
	ws     string // "", "refused", "silent" or "slow"
	down   bool   // nothing gets through
	posts  int    // messages sent over HTTP
	opened int
	cut    []func()
	done   chan struct{}
}

func (n *network) serve(l net.Listener) {
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		go n.carry(c)
	}
}

func (n *network) carry(browser net.Conn) {
	defer browser.Close()
	in := bufio.NewReader(browser)
	for {
		r, err := http.ReadRequest(in)
		if err != nil {
			return
		}
		n.mu.Lock()
		ws, down := n.ws, n.down
		socket := r.URL.Path == "/_live/ws"
		if r.Method == "POST" {
			n.posts++
		}
		n.mu.Unlock()
		if down {
			return
		}
		if socket && ws == "refused" {
			io.WriteString(browser, "HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
			return
		}
		if socket && ws == "slow" {
			time.Sleep(2500 * time.Millisecond)
		}
		server, err := net.Dial("tcp", n.to)
		if err != nil {
			return
		}
		if !socket {
			r.Header.Set("Connection", "close")
			r.Write(server)
			go func() { io.Copy(io.Discard, in); server.Close() }()
			io.Copy(browser, server)
			server.Close()
			return
		}
		r.Write(server)
		n.mu.Lock()
		n.opened++
		// The browser's end goes; the server isn't told.
		n.cut = append(n.cut, func() { browser.Close() })
		n.mu.Unlock()
		answer := bufio.NewReader(server)
		if ws == "silent" {
			res, err := http.ReadResponse(answer, r)
			if err == nil {
				res.Write(browser)
			}
			io.Copy(io.Discard, browser)
			<-n.done
			server.Close()
			return
		}
		go io.Copy(server, in)
		io.Copy(browser, answer)
		<-n.done // the server's end stays open
		server.Close()
		return
	}
}

const fallbackScript = `
<script inline>
window.addEventListener("load", async () => {
  const q = (s) => document.querySelector(s);
  const ask = async (p) => (await fetch(p)).text();
  const say = (m) => fetch("/say?m=" + encodeURIComponent(m));
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  const count = () => +q("#tally b").textContent;
  // inc clicks, and takes how long the answer took.
  const inc = async (within, what) => {
    const want = count() + 1, from = performance.now();
    q("#inc").click();
    while (count() !== want) {
      if (performance.now() - from > within) throw Error(what + ": no answer in " + within + "ms");
      await sleep(5);
    }
  };
  try { STEPS; say("passed"); } catch (e) { say("failed: " + e.message + " count " + count()); }
});
</script>`

func TestHTTPStandsInForAWebsocket(t *testing.T) {
	chrome := ""
	for _, p := range []string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "google-chrome", "chromium", "chromium-browser"} {
		if at, err := exec.LookPath(p); err == nil {
			chrome = at
			break
		}
	}
	if chrome == "" {
		t.Skip("no Chrome or Chromium")
	}
	for name, c := range map[string]struct{ ws, steps string }{
		"up": {"", `
			await inc(1000, "first"); await inc(1000, "second");
			if (await ask("/net?posts") !== "0") throw Error("HTTP was used with a websocket up");`},
		"refused": {"refused", `
			await inc(1000, "first"); await inc(500, "second"); await inc(500, "third");`},
		"opens and says nothing": {"silent", `
			await inc(1000, "first"); await inc(500, "second");
			
			for (let n = 0; n < 12; n++) { await sleep(700); await inc(800, "later, click " + n); }`},
		"slow to open": {"slow", `
			await inc(1000, "before it is up");
			await sleep(4000);
			const posts = await ask("/net?posts");
			await inc(500, "once it is up"); await inc(500, "again");
			if (await ask("/net?posts") !== posts) throw Error("still on HTTP with the websocket up");`},
		"dropped, then refused": {"", `
			await inc(1000, "first");
			await ask("/net?ws=refused&cut"); await inc(1500, "after the drop"); await inc(500, "again");
			await ask("/net?ws="); await sleep(7000);
			const posts = await ask("/net?posts");
			await inc(500, "back on the websocket");
			if (await ask("/net?posts") !== posts) throw Error("the websocket didn't take over again");`},
		"dropped, the server not told": {"", `
			await inc(1000, "first");
			await ask("/net?cut"); await sleep(600); await inc(1500, "on another websocket");`},
		"no network for a while": {"", `
			await inc(1000, "first");
			fetch("/net?down=11000"); await sleep(300);
			const want = count() + 1; q("#inc").click();
			await sleep(11000);
			for (let n = 0; n < 1200 && count() !== want; n++) await sleep(10);
			if (count() !== want) throw Error("the click made offline is lost");
			await inc(1500, "after it");`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			files := templates(nil)
			board, _ := files.Open("board.html")
			b, _ := io.ReadAll(board)
			page := strings.Replace(string(b), "</main>", "</main>"+strings.Replace(fallbackScript, "STEPS", c.steps, 1), 1)
			e, err := live.New(live.Config{Templates: templates(map[string]string{"board.html": page})})
			if err != nil {
				t.Fatal(err)
			}
			said, loads := make(chan string, 4), 0
			n := &network{ws: c.ws, done: make(chan struct{})}
			mux := http.NewServeMux()
			mux.Handle("/_live/", e.Runtime())
			shown := e.Page(live.Proto(&Board{}))
			mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { loads++; shown.ServeHTTP(w, r) })
			mux.HandleFunc("GET /say", func(w http.ResponseWriter, r *http.Request) { said <- r.FormValue("m") })
			mux.HandleFunc("GET /net", func(w http.ResponseWriter, r *http.Request) {
				n.mu.Lock()
				defer n.mu.Unlock()
				q := r.URL.Query()
				if q.Has("ws") {
					n.ws = q.Get("ws")
				}
				if ms, err := strconv.Atoi(q.Get("down")); err == nil {
					n.down = true
					time.AfterFunc(time.Duration(ms)*time.Millisecond, func() { n.mu.Lock(); n.down = false; n.mu.Unlock() })
				}
				if q.Has("cut") || q.Has("down") {
					for _, f := range n.cut {
						f()
					}
					n.cut = nil
				}
				if q.Has("posts") {
					io.WriteString(w, strconv.Itoa(n.posts))
				}
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()
			defer close(n.done)
			u, _ := url.Parse(srv.URL)
			n.to = u.Host
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			go n.serve(l)
			profile, err := os.MkdirTemp("", "live-net-")
			if err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(profile)
			cmd := exec.Command(chrome, "--headless=new", "--disable-gpu", "--no-sandbox", "--no-first-run", "--user-data-dir="+profile, "--remote-debugging-port=0", "http://"+l.Addr().String()+"/")
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { cmd.Process.Kill(); cmd.Wait() }()
			select {
			case m := <-said:
				if m != "passed" {
					t.Fatal(m)
				}
			case <-time.After(60 * time.Second):
				t.Fatal("the page said nothing")
			}
			if loads != 1 {
				t.Errorf("the page was loaded %d times", loads)
			}
		})
	}
}
