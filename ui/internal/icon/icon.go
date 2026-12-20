// Package icon draws the icons the kit's components use (Lucide's shapes), so a kit
// template needs no icon helper from the app.
package icon

import (
	"fmt"
	"html/template"
)

var paths = map[string]string{
	"spinner":          `<path fill="none" stroke="currentColor" stroke-linecap="round" stroke-width="2" d="M12 3a9 9 0 1 0 9 9"/>`,
	"check":            stroke(`<path d="M20 6 9 17l-5-5"/>`),
	"minus":            stroke(`<path d="M5 12h14"/>`),
	"x":                stroke(`<path d="M18 6 6 18M6 6l12 12"/>`),
	"chevron-down":     stroke(`<path d="m6 9 6 6 6-6"/>`),
	"chevron-left":     stroke(`<path d="m15 18-6-6 6-6"/>`),
	"chevron-right":    stroke(`<path d="m9 18 6-6-6-6"/>`),
	"chevrons-up-down": stroke(`<path d="m7 15 5 5 5-5M7 9l5-5 5 5"/>`),
	"arrow-up":         stroke(`<path d="m5 12 7-7 7 7M12 19V5"/>`),
	"arrow-down":       stroke(`<path d="M12 5v14M19 12l-7 7-7-7"/>`),
	"search":           stroke(`<circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/>`),
	"info":             stroke(`<circle cx="12" cy="12" r="10"/><path d="M12 16v-4M12 8h.01"/>`),
	"circle-check":     stroke(`<circle cx="12" cy="12" r="10"/><path d="m9 12 2 2 4-4"/>`),
	"triangle-alert":   stroke(`<path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3"/><path d="M12 9v4M12 17h.01"/>`),
	"circle-x":         stroke(`<circle cx="12" cy="12" r="10"/><path d="m15 9-6 6M9 9l6 6"/>`),
	"inbox":            stroke(`<path d="M22 12h-6l-2 3h-4l-2-3H2"/><path d="M5.45 5.11 2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11z"/>`),
}

// stroke wraps an outline icon's shapes in the shared stroke style.
func stroke(shapes string) string {
	return `<g fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">` + shapes + `</g>`
}

// SVG is the named icon, 1em square unless class sizes it.
func SVG(name, class string) template.HTML {
	return template.HTML(fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" width="1em" height="1em" class="%s" aria-hidden="true">%s</svg>`,
		template.HTMLEscapeString(class), paths[name]))
}
