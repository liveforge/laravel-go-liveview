package livelaravel_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"regexp"
	"strings"
	"testing"

	livelaravel "github.com/paulmanoni/laravel-go-liveview/laravel"
	"go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"net/http/httptest"
)

// LevelForm is a framework form, as r.Validate takes.
type LevelForm struct {
	Name  string `json:"name"`
	Level int64  `json:"level"`
}

func (f *LevelForm) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, rule.Max(10)),
		rule.Field(&f.Level, rule.Required),
	)
}

type Levels struct{ Saved string }

func (p *Levels) Save(ctx context.Context, f LevelForm) error {
	p.Saved = f.Name
	return nil
}

func TestLiveFormUsesTheFrameworkRules(t *testing.T) {
	lv := livelaravel.New(livelaravel.Config{Templates: os.DirFS("testdata")})
	a, err := laravel.New(laravel.Options{
		Config: laraveltest.Config(), Env: config.NewEnv(nil), Packages: []laravel.Package{lv},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			livelaravel.Live("/levels", &Levels{})
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	srv := httptest.NewServer(a)
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	res, err := client.Get(srv.URL + "/levels")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	sid := regexp.MustCompile(`data-lv-session="([^"]+)"`).FindStringSubmatch(string(body))[1]
	post := func(msg string) map[string]any {
		req, _ := http.NewRequest("POST", srv.URL+"/_live/s/"+sid, strings.NewReader(msg))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", srv.URL)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out []map[string]any
		json.NewDecoder(res.Body).Decode(&out)
		return out[0]
	}
	post(`{"t":"join","s":"` + sid + `"}`)
	r := post(`{"t":"event","ref":1,"name":"Save","args":{"name":"","level":""}}`)
	errs, _ := r["errors"].(map[string]any)
	if errs["name"] == nil || errs["level"] == nil || !strings.Contains(mustJSON(r["trees"]), "name field is required") {
		t.Fatalf("invalid: %v", r)
	}
	r = post(`{"t":"event","ref":2,"name":"Save","args":{"name":"far too long a name","level":"3"}}`)
	if errs, _ = r["errors"].(map[string]any); errs["name"] == nil || errs["level"] != nil {
		t.Fatalf("max: %v", r)
	}
	r = post(`{"t":"event","ref":3,"name":"Save","args":{"name":"PhD","level":"3"}}`)
	if r["valid"] != true || !strings.Contains(mustJSON(r["trees"]), "PhD") {
		t.Fatalf("valid: %v", r)
	}
}

func mustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }
