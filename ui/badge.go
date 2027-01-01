package ui

import live "github.com/liveforge/laravel-go-liveview"

// Badge is a short status or count: a pill in the tone of what it says.
//
//	<Badge tone="success">Approved</Badge>
//	<Badge tone="warning" variant="outline" dot>Pending</Badge>
type Badge struct {
	live.Component
	live.Pure
	Tone    Tone         `default:"neutral"`
	Variant BadgeVariant `default:"soft"`
	// Dot puts a dot of the tone's colour before the label.
	Dot      bool
	Icon     live.Node
	Children live.Node
}

// BadgeVariant is how strongly a Badge shows its tone.
type BadgeVariant string

const (
	SoftBadge    BadgeVariant = "soft"    // a tint of the tone: the usual look
	SolidBadge   BadgeVariant = "solid"   // filled with the tone, for what must stand out
	OutlineBadge BadgeVariant = "outline" // a border only, quiet in dense tables
)

func (BadgeVariant) Values() []BadgeVariant {
	return []BadgeVariant{SoftBadge, SolidBadge, OutlineBadge}
}

// Classes are the badge's classes by its tone and variant.
func (b *Badge) Classes() string {
	tone, variant := b.Tone, b.Variant
	if tone == "" {
		tone = Neutral
	}
	if variant == "" {
		variant = SoftBadge
	}
	return "lu-badge lu-badge-" + string(variant) + " lu-tone-" + string(tone)
}
