// Package codes reads the codes of types, as the type checker writes them
// (see types/reflect.go) and the runtime is told of them: "Int", "[Point]",
// "?String", "(Int|String)", "std.dict.Dict<Int>", "fn(Int,String):Bool",
// "trait:std.ops.Show". A value of a generic struct or enum carries the
// code of its type, with its type arguments.
package codes

import (
	"strconv"
	"strings"
)

// TuplePrefix starts the names of the enums tuples are values of.
const TuplePrefix = "__Tuple"

// CopyMark is what follows, in the name of a function, the name of the
// one it is a copy of, made for types: "first$Int", "Box.get$Box<Int>".
const CopyMark = "$"

// Made splits the name an instruction that makes a value carries (the
// name of the type, or for a generic type whose type arguments are known
// there its code, followed for an enum by the variant: "Point",
// "Shape.Circle", "Box<Int>", "Option<Int>.Some") into the name its
// values are known by, "Option.Some", and the code of their type with its
// type arguments, "Option<Int>", or "".
func Made(made string) (typeName, of string) {
	open := strings.IndexByte(made, '<')
	if open < 0 {
		return made, ""
	}
	end := strings.LastIndexByte(made, '>') + 1
	return made[:open] + made[end:], made[:end]
}

// Args splits the code of a struct or an enum into its name and the
// codes of its type arguments.
func Args(code string) (string, []string) {
	open := strings.IndexByte(code, '<')
	if open <= 0 || !strings.HasSuffix(code, ">") {
		return code, nil
	}
	return code[:open], Split(code[open+1:len(code)-1], ',')
}

// Split splits a list of codes at the separators that are not inside one
// of them.
func Split(list string, sep byte) []string {
	var parts []string
	depth, start := 0, 0
	for i := 0; i < len(list); i++ {
		switch list[i] {
		case '<', '[', '(':
			depth++
		case '>', ']', ')':
			depth--
		case sep:
			if depth == 0 {
				parts = append(parts, list[start:i])
				start = i + 1
			}
		}
	}
	return append(parts, list[start:])
}

// WithArgs is a code of what a generic type holds, in which $0, $1 stand
// for its type parameters, with the codes of its type arguments for them;
// "Any" for one it is not given.
func WithArgs(held string, args []string) string {
	if !strings.Contains(held, "$") {
		return held
	}
	var b strings.Builder
	for i := 0; i < len(held); i++ {
		if held[i] != '$' {
			b.WriteByte(held[i])
			continue
		}
		end := i + 1
		for end < len(held) && held[end] >= '0' && held[end] <= '9' {
			end++
		}
		n, err := strconv.Atoi(held[i+1 : end])
		if err != nil || n >= len(args) {
			b.WriteString("Any")
		} else {
			b.WriteString(args[n])
		}
		i = end - 1
	}
	return b.String()
}

// Depth is how deep the type arguments of a code are nested.
func Depth(code string) int {
	depth, deepest := 0, 0
	for i := 0; i < len(code); i++ {
		switch code[i] {
		case '<':
			depth++
			deepest = max(deepest, depth)
		case '>':
			depth--
		}
	}
	return deepest
}

// Fn splits the code of a function type, "fn(Int,String):Bool", into the
// codes of its parameters and of what it returns.
func Fn(code string) ([]string, string) {
	depth := 0
	for i := len("fn"); i < len(code); i++ {
		switch code[i] {
		case '<', '[', '(':
			depth++
		case '>', ']', ')':
			depth--
			if depth == 0 && code[i] == ')' {
				inside := code[len("fn("):i]
				var params []string
				if inside != "" {
					params = Split(inside, ',')
				}
				return params, strings.TrimPrefix(code[i+1:], ":")
			}
		}
	}
	return nil, "Any"
}

// Written is how a code is written in a program: "Int?" for "?Int",
// "Box<Int, String>" for "Box<Int,String>", "(Int, String)" for a tuple.
func Written(code string) string {
	switch {
	case strings.HasPrefix(code, "fn("):
		params, returns := Fn(code)
		for i, param := range params {
			if strings.HasPrefix(param, "...") {
				params[i] = "..." + Written(param[3:])
			} else {
				params[i] = Written(param)
			}
		}
		return "fn(" + strings.Join(params, ", ") + ") -> " + Written(returns)
	case strings.HasPrefix(code, "trait:"):
		return Written(strings.TrimPrefix(code, "trait:"))
	case strings.HasPrefix(code, "?"):
		inner := Written(code[1:])
		if strings.HasPrefix(code[1:], "(") {
			return "(" + inner + ")?"
		}
		return inner + "?"
	case strings.HasPrefix(code, "[") && strings.HasSuffix(code, "]"):
		return "[" + Written(code[1:len(code)-1]) + "]"
	case strings.HasPrefix(code, "(") && strings.HasSuffix(code, ")"):
		members := Split(code[1:len(code)-1], '|')
		for i, member := range members {
			members[i] = Written(member)
		}
		return strings.Join(members, " | ")
	}
	if at := strings.IndexByte(code, '<'); at > 0 && strings.HasSuffix(code, ">") {
		args := Split(code[at+1:len(code)-1], ',')
		for i, arg := range args {
			args[i] = Written(arg)
		}
		if strings.HasPrefix(code, TuplePrefix) {
			return "(" + strings.Join(args, ", ") + ")"
		}
		return code[:at] + "<" + strings.Join(args, ", ") + ">"
	}
	return code
}
