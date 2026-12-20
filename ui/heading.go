package ui

import live "github.com/liveforge/laravel-go-liveview"

// Heading is a heading in the kit's type scale, h1 to h4. Typography is
// running text in one of its styles. For long content (an article,
// a product's description) put the class lu-prose on its container instead.
//
//	<Heading level="1">Orders</Heading>
//	<Typography variant="lead">Everything customers bought this month.</Typography>
type Heading struct {
	live.Component
	Level    HeadingLevel `default:"2"`
	Children live.Node
}

// HeadingLevel is a heading's rank, as h1 to h4.
type HeadingLevel int

func (HeadingLevel) Values() []HeadingLevel { return []HeadingLevel{1, 2, 3, 4} }

// Typography is running text in one of the kit's styles.
type Typography struct {
	live.Component
	Variant  TextVariant `default:"body"`
	Children live.Node
}

// TextVariant is a style of running text.
type TextVariant string

const (
	BodyText  TextVariant = "body"  // a paragraph
	LeadText  TextVariant = "lead"  // the larger opening line of a page
	LargeText TextVariant = "large" // a short line to stand out
	SmallText TextVariant = "small" // fine print, a caption
	MutedText TextVariant = "muted" // secondary information
	QuoteText TextVariant = "quote" // a quotation, as a blockquote
	CodeText  TextVariant = "code"  // code or an identifier, inline
)

func (TextVariant) Values() []TextVariant {
	return []TextVariant{BodyText, LeadText, LargeText, SmallText, MutedText, QuoteText, CodeText}
}
