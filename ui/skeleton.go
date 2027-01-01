package ui

import live "github.com/liveforge/laravel-go-liveview"

// Skeleton stands in for content that is loading: lines of text, a
// circle (an avatar) or a block (an image, a chart). A class sizes it.
// Suspense's <slot:fallback> is where it usually goes.
//
//	<Skeleton lines="3" />
//	<Skeleton shape="circle" class="size-10" />
//	<Skeleton shape="block" class="h-40" />
type Skeleton struct {
	live.Component
	live.Pure
	Shape SkeletonShape `default:"line"`
	// Lines is how many lines a line skeleton draws; the last is shorter.
	Lines int `default:"1"`
}

// SkeletonShape is what a Skeleton stands in for.
type SkeletonShape string

const (
	LineShape   SkeletonShape = "line"   // a line of text
	CircleShape SkeletonShape = "circle" // an avatar or icon
	BlockShape  SkeletonShape = "block"  // an image, a chart, a card
)

func (SkeletonShape) Values() []SkeletonShape {
	return []SkeletonShape{LineShape, CircleShape, BlockShape}
}

// Rows are the lines to draw: true for the last, drawn shorter.
func (s *Skeleton) Rows() []bool {
	n := max(s.Lines, 1)
	rows := make([]bool, n)
	if n > 1 {
		rows[n-1] = true
	}
	return rows
}
