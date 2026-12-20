package ui

// Tone is what a status says: Badge, Toast and the like take one.
type Tone string

const (
	Neutral Tone = "neutral" // plain information, no judgement
	Info    Tone = "info"    // worth knowing: in review, scheduled
	Success Tone = "success" // done or passed: approved, paid
	Warning Tone = "warning" // needs attention soon: expiring, pending
	Danger  Tone = "danger"  // failed or refused: rejected, overdue
)

func (Tone) Values() []Tone { return []Tone{Neutral, Info, Success, Warning, Danger} }
