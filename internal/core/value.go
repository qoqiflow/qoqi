// Package core holds what every machine that runs a program shares
// with what drives it: the values it hands out, its failures, where its
// tasks wait, and what the runtime of flows and the queues of steps say
// to each other.
package core

import "github.com/qoqiflow/qoqi/internal/natives"

// Value is a value of a program handed out by its machine, as natives
// has it: nil, a bool, an int64, a float64, a string, a *natives.Array,
// a *natives.Object, a *natives.Func.
type Value = natives.Value

// NewNull is the null value.
func NewNull() Value { return nil }
