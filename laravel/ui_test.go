package livelaravel_test

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	live "github.com/liveforge/laravel-go-liveview"
	livelaravel "github.com/liveforge/laravel-go-liveview/laravel"
	"go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
)

// Shelf is a page whose template sits in resources/views, as live install
// sets an app up.
type Shelf struct{ live.Component }

// livelaravel.New in the app's Packages is the one import: the ui kit
// comes with it, for templates in Config.Templates as for co-located ones.
func TestTheUIKitComesWithThePackage(t *testing.T) {
	views := fstest.MapFS{"shelf.html": {Data: []byte(`<main>
<script setup>
  import {
    Badge,
    Button,
  } from "live/ui"
</script>
<Button>Restock</Button><Badge tone="success">In stock</Badge>
</main>`)}}
	a, err := laravel.New(laravel.Options{
		Config:   laraveltest.Config(),
		Env:      config.NewEnv(nil),
		Packages: []laravel.Package{livelaravel.New(livelaravel.Config{Templates: views})},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			livelaravel.Live("/shelf", &Shelf{})
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	srv := httptest.NewServer(a)
	defer srv.Close()
	res, err := srv.Client().Get(srv.URL + "/shelf")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if out := string(b); res.StatusCode != 200 || !strings.Contains(out, `class="lu-button"`) || !strings.Contains(out, "Restock") || !strings.Contains(out, "lu-tone-success") {
		t.Fatalf("%d\n%s", res.StatusCode, out)
	}
}
