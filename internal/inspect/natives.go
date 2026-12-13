package inspect

import (
	"fmt"
	"strconv"

	"github.com/qoqiflow/qoqi/internal/natives"
	"github.com/qoqiflow/qoqi/internal/vm"
)

// The natives of the module std.compiler. As every native they hand back
// simple things, texts in arrays; the module builds its structs from them.
// Each is written once over its arguments, texts and numbers, and given
// to both backends.

// compilerNative answers with texts, or nothing (nil and no texts).
type compilerNative struct {
	args  []byte // 's' for a text, 'n' for a number
	texts bool   // it answers with texts, not nothing
	fn    func(s []string, n []int) []string
}

var compilerNatives = map[string]compilerNative{
	// Per diagnostic: severity, code, message, file, line, column, the
	// column after its last character, suggestion
	"diagnose": {[]byte("ss"), true, func(s []string, n []int) []string {
		var parts []string
		for _, d := range Check(s[0], s[1]) {
			parts = append(parts, d.Severity, d.Code, d.Message, absolute(d.File),
				strconv.Itoa(d.Line), strconv.Itoa(d.Column), strconv.Itoa(d.EndColumn), d.Suggestion)
		}
		return parts
	}},
	// Per declaration: kind, name, detail, container, line, column
	"outline": {[]byte("ss"), true, func(s []string, n []int) []string {
		var parts []string
		for _, d := range Outline(s[0], s[1]) {
			parts = append(parts, d.Kind, d.Name, d.Detail, d.Container, strconv.Itoa(d.Line), strconv.Itoa(d.Column))
		}
		return parts
	}},
	// Nothing, or: signature, doc, file, line, column of the declaration,
	// then the first column of the name asked about and the one after it
	"describeAt": {[]byte("ssnn"), true, func(s []string, n []int) []string {
		d := Describe(s[0], s[1], n[2], n[3])
		if d == nil {
			return nil
		}
		// A declaration inside the library is given a file to open
		return []string{
			d.Signature, d.Doc, OnDisk(d.File), strconv.Itoa(d.Line), strconv.Itoa(d.Column),
			strconv.Itoa(d.StartColumn), strconv.Itoa(d.EndColumn),
		}
	}},
	// Per suggestion: label, kind, detail
	"completeAt": {[]byte("ssnn"), true, func(s []string, n []int) []string {
		var parts []string
		for _, c := range Complete(s[0], s[1], n[2], n[3]) {
			parts = append(parts, c.Label, c.Kind, c.Detail)
		}
		return parts
	}},
	"overlay": {[]byte("ss"), false, func(s []string, n []int) []string {
		Overlay(s[0], s[1])
		return nil
	}},
	"forget": {[]byte("s"), false, func(s []string, n []int) []string {
		Forget(s[0])
		return nil
	}},
}

// read reads the arguments of a native, as it says they are.
func (c compilerNative) read(arg func(i int) (string, bool), num func(i int) (int64, bool)) ([]string, []int, error) {
	s, n := make([]string, len(c.args)), make([]int, len(c.args))
	for i, kind := range c.args {
		switch kind {
		case 's':
			v, ok := arg(i)
			if !ok {
				return nil, nil, fmt.Errorf("argument %d must be a String", i+1)
			}
			s[i] = v
		case 'n':
			v, ok := num(i)
			if !ok {
				return nil, nil, fmt.Errorf("argument %d must be an Int", i+1)
			}
			n[i] = int(v)
		}
	}
	return s, n, nil
}

func init() {
	for name, c := range compilerNatives {
		c := c
		vm.RegisterNative("std.compiler."+name, len(c.args), func(machine *vm.VM, args []vm.Value) (vm.Value, error) {
			s, n, err := c.read(func(i int) (string, bool) {
				v, err := vm.ArgString(args, i)
				return v, err == nil
			}, func(i int) (int64, bool) {
				v, err := vm.ArgInt(args, i)
				return v, err == nil
			})
			if err != nil {
				return vm.NewNull(), err
			}
			parts := c.fn(s, n)
			if !c.texts {
				return vm.NewNull(), nil
			}
			return machine.NewStringArray(parts)
		})
		natives.Register("std.compiler."+name, len(c.args), func(_ *natives.Context, args []natives.Value) (natives.Value, error) {
			s, n, err := c.read(func(i int) (string, bool) {
				v, ok := args[i].(string)
				return v, ok
			}, func(i int) (int64, bool) {
				v, ok := args[i].(int64)
				return v, ok
			})
			if err != nil {
				return nil, err
			}
			parts := c.fn(s, n)
			if !c.texts {
				return nil, nil
			}
			a := &natives.Array{Items: make([]natives.Value, len(parts))}
			for i, p := range parts {
				a.Items[i] = p
			}
			return a, nil
		})
	}
}
