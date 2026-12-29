package main

// contents is the site's menu. The first of a page's sections is the page
// itself; a "###" section named here leaves the "##" it stands under.
func contents() []group {
	ref := func(name, title, summary string, sections ...string) *page {
		if len(sections) == 0 {
			sections = []string{title}
		}
		return &page{Slug: name, Title: title, Summary: summary, sections: sections}
	}
	return []group{
		{"Laravel for Go", []*page{
			{Slug: "getting-started", Title: "Getting started", Summary: "Add a live page to a Laravel for Go app, from install to test.", from: "docs/getting-started.md"},
			ref("laravel", "Setup and views", "What the installer adds, routes, view helpers and Inertia.", "In a go.laravel.com app"),
			ref("auth", "Auth and services", "The user, permissions and your services in every event.", "Auth and services in every callback"),
			ref("laravel-responses", "Responses", "Return a web.Response from a handler.", "Laravel responses"),
			ref("debugging", "Debugging", "Find a mistake from the terminal, by hand or with a coding agent."),
			ref("testing", "Testing", "Drive a page from a Go test.", "Testing live pages"),
		}},
		{"Basics", []*page{
			ref("install", "Install and upgrade", "The commands for each kind of app.", "Install"),
			ref("how-it-works", "How it works", "From the first request to a patch, and the lifecycle methods."),
			ref("errors", "Errors", "What the visitor sees, and what you see in development."),
		}},
		{"Pages", []*page{
			ref("templates", "Templates at a glance", "Everything a template may hold, on one page."),
			ref("events", "Events", "Clicks, submits and inputs that call Go methods."),
			ref("event-options", "Event options", "Debounce, keys, loading states and transitions."),
			ref("template-syntax", "Template syntax", "Go expressions, bound attributes, conditions and loops.", "Go syntax in templates"),
			ref("navigation", "Navigation", "Move between pages without a full reload."),
			ref("layouts", "Layouts", "The document around a page."),
			ref("page-scripts", "Page scripts", "Browser state in a page's own script."),
			ref("loading", "Slow data", "Suspense, deferred values and background work.", "Loading after the first paint"),
		}},
		{"Forms", []*page{
			ref("forms", "Forms", "Validate, show errors and keep what was typed.", "Forms", "A component that is its form", "Submit a component form over HTTP"),
			ref("route-forms", "Forms that post to a route", "Plain Laravel forms, posted in the background."),
			ref("rows", "Rows", "Lists of fields the user adds to."),
			ref("uploads", "Uploads", "Files, with progress."),
		}},
		{"Components", []*page{
			ref("components", "Components", "Props, slots and imports."),
			ref("live-components", "Live components", "Components with their own state and events."),
			ref("component-rules", "Component rules", "Hooks, props and naming in detail."),
			ref("component-scripts", "Component scripts", "Browser code beside a component."),
			ref("component-script-rules", "Component script rules", "What a component script can rely on."),
			ref("islands", "Islands", "React and Vue inside a live page."),
			{Slug: "ui-kit", Title: "UI kit", Summary: "Ready-made buttons, fields, dialogs and tables.", from: "ui/README.md"},
		}},
		{"Realtime", []*page{
			ref("updates", "Updates from the server", "Watch a model, publish, listen and presence."),
			ref("streams", "Streams", "Feeds and logs that grow without bound."),
			ref("transports", "Transports", "HTTP, server-sent events and websockets."),
			ref("reconnects", "Browser and reconnects", "What happens when the connection drops."),
		}},
		{"Tools and operation", []*page{
			ref("live-command", "The live command", "Develop, build, format and upgrade."),
			ref("editor", "Editor support", "Completion, errors and quick fixes.", "Editor support (VS Code)"),
			ref("config", "Config", "Every engine option."),
			ref("observability", "Observability", "Logs, metrics and traces."),
			ref("performance", "Performance", "What is sent, kept and skipped."),
		}},
		{"Other Go apps", []*page{
			{Slug: "without-laravel", Title: "Without Laravel", Summary: "Use live pages with plain net/http.", from: "docs/without-laravel.md"},
		}},
	}
}
