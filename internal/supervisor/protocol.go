package supervisor

import "time"

// Request is what mazu asks its agent on macOS, as one JSON value for each connection.
type Request struct {
	Do       Action
	Services []string  `json:",omitempty"`
	At       time.Time `json:",omitzero"` // For Plan.
}

// Action names a request.
type Action string

// The requests. HoldThem lasts until the connection is closed.
const (
	Ask       Action = "ask"
	HoldThem  Action = "hold"
	KeepThem  Action = "keep"
	CheckThem Action = "check"
	StopThem  Action = "stop"
	Settle    Action = "settle"
	Plan      Action = "plan"
	Listen    Action = "listen"  // Also after a restart, until StopAll.
	Reopen    Action = "reopen"  // Listens where the configuration says now, if at all.
	CutOff    Action = "cut-off" // Like Reopen, and ends the connections through what it closes.
	StopAll   Action = "stop-all"
	Renew     Action = "renew"
)

// Answer is the reply. The lists follow the order of Request.Services.
type Answer struct {
	Error  string  `json:",omitempty"`
	States []State `json:",omitempty"`
	InUse  []bool  `json:",omitempty"`
}
