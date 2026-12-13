package core

// Place is where one task of a frozen program is.
type Place struct {
	Task    string       `json:"task"`              // its name: "0", "0/task#2"
	Waiting string       `json:"waiting,omitempty"` // the native it waits in, or "step"
	Until   int64        `json:"until,omitempty"`   // when the clock wakes it, in milliseconds since 1970
	Ready   bool         `json:"ready,omitempty"`   // woken, waiting for its turn
	Started bool         `json:"started"`           // false: made, not run yet
	Failed  string       `json:"failed,omitempty"`  // ended with a failure nobody took
	Frames  []PlaceFrame `json:"frames,omitempty"`  // innermost first
}

// PlaceFrame is one call a task is in.
type PlaceFrame struct {
	Function string `json:"function"`
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty"`
	Column   int    `json:"column,omitempty"`
}
