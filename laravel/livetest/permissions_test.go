package livetest_test

import (
	"context"
	"os"
	"slices"
	"testing"

	"go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"

	livelaravel "github.com/liveforge/laravel-go-liveview/laravel"
	"github.com/liveforge/laravel-go-liveview/laravel/livetest"
)

// Refunds is a page whose events need the orders.refund permission.
type Refunds struct{ Done int }

func (*Refunds) Permission() string { return "orders.refund" }

func (p *Refunds) Refund(ctx context.Context) error {
	p.Done++
	return nil
}

type staff struct {
	ID    string
	Perms []string
}

func (s staff) AuthIdentifier() string    { return s.ID }
func (s staff) AuthPassword() string      { return "" }
func (s staff) AuthRememberToken() string { return "" }
func (s staff) Can(p string) bool         { return slices.Contains(s.Perms, p) }

func refundsApp(t *testing.T) *laraveltest.Client {
	lv := livelaravel.New(livelaravel.Config{Templates: os.DirFS("testdata")})
	return laraveltest.New(t, laravel.Options{
		Config: laraveltest.Config(), Env: config.NewEnv(nil), Packages: []laravel.Package{lv},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			livelaravel.Live("/refunds", &Refunds{})
		}},
	})
}

// A Guarded page's events need its permission, as a route's middleware
// would ask: a 403 without it, whatever the browser sends.
func TestGuardedEventsNeedTheirPermission(t *testing.T) {
	client := refundsApp(t)

	clerk := livetest.Visit(t, client.ActingAs(&staff{ID: "1"}).Client, "/refunds")
	clerk.Call("Refund").AssertStatus(403).AssertError("This action is unauthorized.")
	if livetest.State[*Refunds](clerk).Done != 0 {
		t.Fatal("the handler ran without the permission")
	}

	manager := livetest.Visit(t, client.ActingAs(&staff{ID: "2", Perms: []string{"orders.refund"}}).Client, "/refunds")
	manager.Call("Refund").AssertOK()
	if got := livetest.State[*Refunds](manager).Done; got != 1 {
		t.Fatalf("done = %d, want 1", got)
	}
}

// Removal needs a permission for every kind, and a second one for
// attachments, as its Kind says.
type Removal struct {
	Kind string
	Done int
}

func (r *Removal) Permissions(context.Context) ([]string, error) {
	if r.Kind == "certificate" {
		return []string{"certificates.delete"}, nil
	}
	return []string{"attachments.remove", "certificates.delete"}, nil
}

func (r *Removal) Mount(ctx context.Context) error {
	r.Kind = livelaravel.Request(ctx).URL.Query().Get("kind")
	return nil
}

func (r *Removal) Remove(context.Context) error {
	r.Done++
	return nil
}

func removalApp(t *testing.T) *laraveltest.Client {
	lv := livelaravel.New(livelaravel.Config{Templates: os.DirFS("testdata")})
	return laraveltest.New(t, laravel.Options{
		Config: laraveltest.Config(), Env: config.NewEnv(nil), Packages: []laravel.Package{lv},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			livelaravel.Live("/removals", &Removal{})
		}},
	})
}

// GuardedBy's list follows the component's state, and every permission in
// it is needed.
func TestGuardedByEventsNeedEveryPermissionTheirStateNames(t *testing.T) {
	client := removalApp(t)
	clerk := client.ActingAs(&staff{ID: "1", Perms: []string{"certificates.delete"}}).Client

	certs := livetest.Visit(t, clerk, "/removals?kind=certificate")
	certs.Call("Remove").AssertOK()
	if got := livetest.State[*Removal](certs).Done; got != 1 {
		t.Fatalf("certificate done = %d, want 1", got)
	}

	attachments := livetest.Visit(t, clerk, "/removals?kind=attachment")
	attachments.Call("Remove").AssertStatus(403).AssertError("This action is unauthorized.")
	if livetest.State[*Removal](attachments).Done != 0 {
		t.Fatal("the handler ran with one of its two permissions")
	}

	both := client.ActingAs(&staff{ID: "2", Perms: []string{"certificates.delete", "attachments.remove"}}).Client
	livetest.Visit(t, both, "/removals?kind=attachment").Call("Remove").AssertOK()
}
