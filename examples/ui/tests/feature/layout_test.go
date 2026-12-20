package feature

import (
	"testing"

	"github.com/liveforge/laravel-go-liveview/laravel/livetest"

	"app/tests"
)

func TestRowsLayColsOnTwelveColumns(t *testing.T) {
	page := livetest.Visit(t, tests.New(t).Client, "/layout").AssertOK()
	if page.Count("[data-example=page] .lu-row.lu-gap-md.lu-align-stretch .lu-col") != 6 {
		t.Error("the page's row")
	}
	if page.Count(".lu-col.lu-col-12.lu-col-md-8.lu-row-span-2") != 1 || page.Count(".lu-col.lu-col-6.lu-col-md-4") != 2 {
		t.Error("spans from md and the row span")
	}
	if page.Count("[data-example=spans] .lu-col") != 11 || page.Count(".lu-col-4.lu-col-start-5") != 1 {
		t.Error("spans and start")
	}
	if page.Count(".lu-row.lu-gap-lg.lu-align-center .lu-col-6.lu-col-lg-3") != 4 {
		t.Error("lg spans")
	}
}
