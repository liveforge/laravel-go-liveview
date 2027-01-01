package ui

import (
	"strconv"
	"strings"

	live "github.com/liveforge/laravel-go-liveview"
)

// Row lays its Cols out on a grid of twelve columns, as a form or a
// dashboard does. A Col takes a span of them, and wraps to the next line
// when the row is full:
//
//	<Row>
//	  <Col span="12" md="8">The order's lines</Col>
//	  <Col span="12" md="4" row-span="2">Its summary</Col>
//	  <Col span="6" md="4">Shipping</Col>
//	  <Col span="6" md="4">Payment</Col>
//	</Row>
type Row struct {
	live.Component
	Gap      Gap      `default:"md"`
	Align    RowAlign `default:"stretch"`
	Children live.Node
}

// Gap is the space between a Row's columns and lines.
type Gap string

const (
	NoGap     Gap = "none"
	SmallGap  Gap = "sm"
	MediumGap Gap = "md"
	LargeGap  Gap = "lg"
)

func (Gap) Values() []Gap { return []Gap{NoGap, SmallGap, MediumGap, LargeGap} }

// RowAlign places a Row's columns in the height of their line.
type RowAlign string

const (
	AlignStretch RowAlign = "stretch" // as tall as the line: cards side by side
	AlignTop     RowAlign = "start"
	AlignCenter  RowAlign = "center"
	AlignBottom  RowAlign = "end"
)

func (RowAlign) Values() []RowAlign {
	return []RowAlign{AlignStretch, AlignTop, AlignCenter, AlignBottom}
}

// Col is a column of a Row: Span of its twelve columns (all of them by
// default), MD and LG from the medium (768px) and large (1024px) screen
// up, Start the column it begins at, and RowSpan the lines it is tall.
type Col struct {
	live.Component
	live.Pure
	Span     Span `default:"12"`
	MD       Span `live:"md"`
	LG       Span `live:"lg"`
	Start    Span
	RowSpan  RowSpan
	Children live.Node
}

// Span is a number of a Row's twelve columns.
type Span int

func (Span) Values() []Span { return []Span{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12} }

// RowSpan is the number of a Row's lines a Col takes.
type RowSpan int

func (RowSpan) Values() []RowSpan { return []RowSpan{1, 2, 3, 4, 5, 6} }

// Classes are the Col's span, start and row span.
func (c *Col) Classes() string {
	cls := []string{"lu-col", "lu-col-" + strconv.Itoa(int(c.Span))}
	if c.MD > 0 {
		cls = append(cls, "lu-col-md-"+strconv.Itoa(int(c.MD)))
	}
	if c.LG > 0 {
		cls = append(cls, "lu-col-lg-"+strconv.Itoa(int(c.LG)))
	}
	if c.Start > 0 {
		cls = append(cls, "lu-col-start-"+strconv.Itoa(int(c.Start)))
	}
	if c.RowSpan > 1 {
		cls = append(cls, "lu-row-span-"+strconv.Itoa(int(c.RowSpan)))
	}
	return strings.Join(cls, " ")
}
