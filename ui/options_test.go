package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// styles is every stylesheet of the kit, as one text.
func styles(t *testing.T) string {
	files, err := filepath.Glob("css/components/*.css")
	if err != nil || len(files) == 0 {
		t.Fatal("no stylesheets", err)
	}
	var b strings.Builder
	for _, f := range files {
		css, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(css)
	}
	return b.String()
}

// Every option but a default has its class in the CSS.
func TestEveryOptionHasItsStyle(t *testing.T) {
	css := styles(t)
	has := func(class string) {
		t.Helper()
		if !strings.Contains(css, "."+class+" ") && !strings.Contains(css, "."+class+",") && !strings.Contains(css, "."+class+"\n") && !strings.Contains(css, "."+class+":") && !strings.Contains(css, "."+class+"[") {
			t.Errorf("no .%s in the CSS", class)
		}
	}
	for _, v := range Primary.Values() {
		if v != Primary {
			has("lu-button-" + string(v))
		}
	}
	for _, s := range Medium.Values() {
		if s != Medium {
			has("lu-button-" + string(s))
		}
	}
	for _, v := range Neutral.Values() {
		has("lu-tone-" + string(v))
	}
	for _, v := range SoftBadge.Values() {
		has("lu-badge-" + string(v))
	}
	for _, v := range Horizontal.Values() {
		has("lu-separator-" + string(v))
		has("lu-button-group-" + string(v))
	}
	for _, v := range LineShape.Values() {
		has("lu-skeleton-" + string(v))
	}
	for _, v := range BottomRight.Values() {
		has("lu-toaster-" + string(v))
	}
	for _, v := range MediumGap.Values() {
		has("lu-gap-" + string(v))
	}
	for _, v := range AlignStretch.Values() {
		has("lu-align-" + string(v))
	}
	for _, n := range Span(0).Values() {
		has(fmt.Sprintf("lu-col-%d", n))
		has(fmt.Sprintf("lu-col-md-%d", n))
		has(fmt.Sprintf("lu-col-lg-%d", n))
		has(fmt.Sprintf("lu-col-start-%d", n))
	}
	for _, n := range RowSpan(0).Values() {
		has(fmt.Sprintf("lu-row-span-%d", n))
	}
	for _, v := range MediumDialog.Values() {
		has("lu-dialog-" + string(v))
	}
	for _, v := range LineTabs.Values() {
		has("lu-tabs-" + string(v))
	}
	for _, v := range NeutralItem.Values() {
		if v != NeutralItem {
			has("lu-menu-" + string(v))
		}
	}
	for _, v := range BodyText.Values() {
		switch v {
		case QuoteText:
			has("lu-quote")
		case CodeText:
			has("lu-code")
		default:
			has("lu-text-" + string(v))
		}
	}
}

func TestClasses(t *testing.T) {
	for _, c := range []struct {
		v    ButtonVariant
		s    ButtonSize
		want string
	}{
		{"", "", "lu-button"},
		{Primary, Medium, "lu-button"},
		{Outline, Small, "lu-button lu-button-outline lu-button-sm"},
		{Destructive, IconOnly, "lu-button lu-button-destructive lu-button-icon"},
	} {
		b := Button{Variant: c.v, Size: c.s}
		if got := b.Classes(); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.v, c.s, got, c.want)
		}
	}
}
