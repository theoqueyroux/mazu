// Package activity says whether a service may be stopped.
package activity

// State is what a service is doing. The zero value counts as busy, so forgetting to
// decide, an unknown answer or a failed check never stops a service.
type State int

// The states a service can report.
const (
	Unknown State = iota
	Busy
	Idle
)

// MayStop reports whether stopping the service interrupts nothing.
func (s State) MayStop() bool { return s == Idle }
