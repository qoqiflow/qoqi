package vm

import (
	"fmt"
	"sort"
	"strings"
	"unsafe"
)

// std.reflect: types as values.
//
// A type is its code (see types/reflect.go): "Int", "[Point]",
// "?String", "std.dict.Dict<Int>". What a struct or an enum is made of
// is in the declarations the program carries (Chunk.Types). These
// functions read them; std.reflect makes of them a Type a program can
// ask (reflect.qi).

// codeParts splits a code into its kind and the codes or names it is made
// of: the element of an array, the value of an optional, the members of a
// union, the type arguments of a struct or an enum (after its name).
func (vm *VM) codeParts(code string) (kind string, parts []string) {
	switch {
	case code == "Int" || code == "Float" || code == "String" || code == "Bool" || code == "Null" || code == "Any":
		return code, nil
	case code == "fn" || strings.HasPrefix(code, "fn("):
		return "Function", nil
	case strings.HasPrefix(code, "trait:"):
		name, args := codeArgs(strings.TrimPrefix(code, "trait:"))
		return "Trait", append([]string{name}, args...)
	case strings.HasPrefix(code, "?"):
		return "Optional", []string{code[1:]}
	case strings.HasPrefix(code, "[") && strings.HasSuffix(code, "]"):
		return "Array", []string{code[1 : len(code)-1]}
	case strings.HasPrefix(code, "(") && strings.HasSuffix(code, ")"):
		return "Union", splitCodes(code[1:len(code)-1], '|')
	}
	name, args := code, []string(nil)
	if at := strings.IndexByte(code, '<'); at > 0 && strings.HasSuffix(code, ">") {
		name, args = code[:at], splitCodes(code[at+1:len(code)-1], ',')
	}
	kind = "Struct"
	if decl := vm.declared(code); decl != nil && decl.Enum {
		kind = "Enum"
	} else if held := vm.heldDecl(name); held != nil && held.Enum {
		kind = "Enum"
	}
	return kind, append([]string{name}, args...)
}

// fnCode splits the code of a function type, "fn(Int,String):Bool", into
// the codes of its parameters and of what it returns.
func fnCode(code string) ([]string, string) {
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
					params = splitCodes(inside, ',')
				}
				return params, strings.TrimPrefix(code[i+1:], ":")
			}
		}
	}
	return nil, "Any"
}

// splitCodes splits a list of codes at the separators that are not inside
// one of them.
func splitCodes(list string, sep byte) []string {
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

// written is how a code is written in a program: "Int?" for "?Int".
func written(code string) string {
	switch {
	case strings.HasPrefix(code, "fn("):
		params, returns := fnCode(code)
		for i, param := range params {
			if strings.HasPrefix(param, "...") {
				params[i] = "..." + written(param[3:])
			} else {
				params[i] = written(param)
			}
		}
		return "fn(" + strings.Join(params, ", ") + ") -> " + written(returns)
	case strings.HasPrefix(code, "trait:"):
		return written(strings.TrimPrefix(code, "trait:"))
	case strings.HasPrefix(code, "?"):
		inner := written(code[1:])
		if strings.HasPrefix(code[1:], "(") {
			return "(" + inner + ")?"
		}
		return inner + "?"
	case strings.HasPrefix(code, "[") && strings.HasSuffix(code, "]"):
		return "[" + written(code[1:len(code)-1]) + "]"
	case strings.HasPrefix(code, "(") && strings.HasSuffix(code, ")"):
		members := splitCodes(code[1:len(code)-1], '|')
		for i, member := range members {
			members[i] = written(member)
		}
		return strings.Join(members, " | ")
	}
	if at := strings.IndexByte(code, '<'); at > 0 && strings.HasSuffix(code, ">") {
		args := splitCodes(code[at+1:len(code)-1], ',')
		for i, arg := range args {
			args[i] = written(arg)
		}
		if strings.HasPrefix(code, tuplePrefix) {
			return "(" + strings.Join(args, ", ") + ")"
		}
		return code[:at] + "<" + strings.Join(args, ", ") + ">"
	}
	return code
}

// heldDecl is what the program says a generic struct or enum holds, by
// its name, or nil.
func (vm *VM) heldDecl(name string) *HeldDecl {
	if vm.chunk == nil {
		return nil
	}
	return vm.chunk.Held[name]
}

// declared is what the program says of the struct or enum of a code.
func (vm *VM) declared(code string) *TypeDecl {
	if vm.chunk == nil {
		return nil
	}
	return vm.chunk.Types[code]
}

func (vm *VM) declaredArg(args []Value, i int) (*TypeDecl, error) {
	code, err := argString(args, i)
	if err != nil {
		return nil, err
	}
	decl := vm.declared(code)
	if decl == nil || !decl.Looked {
		return nil, fmt.Errorf("%s is not a struct or an enum the program looks at", code)
	}
	return decl, nil
}

// prototypeOf is the prototype of a function the compiler wrote for the
// types, found once by its name: the names of the chunk are looked up
// together the first time.
func (vm *VM) prototypeOf(name string) int {
	if vm.reflectedChunk != vm.chunk {
		vm.reflected = make(map[string]int)
		for i, proto := range vm.chunk.Prototypes {
			if strings.HasPrefix(proto.Name, "__reflect.") {
				vm.reflected[proto.Name] = i
			}
		}
		vm.reflectedChunk = vm.chunk
	}
	if proto, ok := vm.reflected[name]; ok {
		return proto
	}
	return -1
}

// maker is a function the compiler wrote for the types, as a value: the
// program calls it (std.reflect).
func (vm *VM) maker(name string) (Value, error) {
	proto := vm.prototypeOf(name)
	if proto < 0 {
		return NewNull(), fmt.Errorf("the program has no function %s", name)
	}
	fn, _, err := vm.heap.AllocFunction(vm.chunk, proto, 0)
	if err != nil {
		return NewNull(), err
	}
	return vm.pin(valueOf(&fn.header)), nil
}

func (vm *VM) makers(names []string) (Value, error) {
	values := make([]Value, 0, len(names))
	for _, name := range names {
		v, err := vm.maker(name)
		if err != nil {
			return NewNull(), err
		}
		values = append(values, v)
	}
	return vm.newArrayOf(values)
}

func (vm *VM) pinnedString(s string) (Value, error) {
	v, err := vm.newString(s)
	if err != nil {
		return NewNull(), err
	}
	return vm.pin(v), nil
}

// objectOf returns the struct or enum value a value is, or nil.
func objectOf(v Value) *ObjectObj {
	h := header(v)
	if h == nil || h.Type != ObjTypeObject {
		return nil
	}
	o := (*ObjectObj)(unsafe.Pointer(h))
	if o.shape.typeName == "" {
		return nil
	}
	return o
}

// hidden reports whether a field of a struct is priv: what reflection
// neither reads nor writes.
func (vm *VM) hidden(structName, field string) bool {
	if vm.chunk == nil {
		return false
	}
	for _, name := range vm.chunk.Private[structName] {
		if name == field {
			return true
		}
	}
	return false
}

// valueCode is the code of the type of a value. A value of a generic
// struct or enum carries its type arguments (Box<Int>); one whose type
// arguments nothing says, made of data or by code compiled for any type,
// is told as the type for any (Box<Any>). An array carries no type of its
// items: [Any].
func (vm *VM) valueCode(v Value) string {
	switch {
	case v.IsInt():
		return "Int"
	case v.IsBool():
		return "Bool"
	case v.IsNull():
		return "Null"
	case v.IsNumber():
		return "Float"
	case isFunction(v):
		return "fn"
	}
	switch t, _ := heapType(v); t {
	case ObjTypeString:
		return "String"
	case ObjTypeArray:
		return "[Any]"
	}
	o := objectOf(v)
	if o == nil {
		return "Any"
	}
	if o.shape.of != "" {
		return o.shape.of
	}
	name := o.shape.typeName
	if o.shape.variant {
		name = name[:strings.LastIndexByte(name, '.')]
	}
	if n := vm.typeParams(name); n > 0 {
		return name + "<Any" + strings.Repeat(",Any", n-1) + ">"
	}
	return name
}

// typeParams is how many type parameters the struct or enum of a name
// has, as far as the declarations of the program say: 0 for one that has
// none, or that they do not tell of.
func (vm *VM) typeParams(name string) int {
	if vm.chunk == nil {
		return 0
	}
	if held := vm.chunk.Held[name]; held != nil {
		return held.Params
	}
	if vm.arityChunk != vm.chunk {
		vm.arity = make(map[string]int, len(vm.chunk.Types))
		for _, decl := range vm.chunk.Types {
			vm.arity[decl.Name] = len(decl.Args)
		}
		vm.arityChunk = vm.chunk
	}
	return vm.arity[name]
}

// What the function the compiler writes to call a method through
// reflection answers, beside whether it may and the position of an
// argument it refuses: CallerTarget when it is the value the method is
// called on, CallerUntestable when the method takes a type no test tells.
const (
	CallerTarget     = -1
	CallerUntestable = -2
)

// callerOf is what calls a method of a type: the function the compiler
// wrote for it (see compiler/reflect.go), which tests what it is given
// against the types of the method before it calls it, [null, caller]; or
// why the method may not be called so, [why, null].
func (vm *VM) callerOf(decl *TypeDecl, i int, target Value, given *ArrayObj) (Value, error) {
	why, err := vm.refusal(decl, i, target, given)
	if err != nil {
		return NewNull(), err
	}
	if why != "" {
		return vm.answered(why, NewNull())
	}
	fn, err := vm.maker(decl.Methods[i].Call)
	if err != nil {
		return NewNull(), err
	}
	return vm.newArrayOf([]Value{NewNull(), fn})
}

// refusal says why a method may not be called through reflection with
// what it is given, before its caller is: "" when it may.
func (vm *VM) refusal(decl *TypeDecl, i int, target Value, given *ArrayObj) (string, error) {
	if i < 0 || i >= len(decl.Methods) {
		return "", fmt.Errorf("%s has no method %d", decl.Code, i)
	}
	m := decl.Methods[i]
	called := written(decl.Code) + "." + m.Name
	switch {
	case m.Generic:
		return fmt.Sprintf("%s has type parameters of its own, which nothing says here", called), nil
	case m.Call == "":
		return fmt.Sprintf("%s is not pub", called), nil
	case m.Static && !target.IsNull():
		return fmt.Sprintf("%s is a function of the type: it is called with null, given %s", called, typeName(target)), nil
	case given.Len() != len(m.Params):
		return fmt.Sprintf("%s takes %d arguments, given %d", called, len(m.Params), given.Len()), nil
	}
	return "", nil
}

// answered is what Method.call is given: [why it was not called, null],
// or [null, what the method returned].
func (vm *VM) answered(why string, value Value) (Value, error) {
	if why == "" {
		return vm.newArrayOf([]Value{NewNull(), value})
	}
	text, err := vm.pinnedString(why)
	if err != nil {
		return NewNull(), err
	}
	return vm.newArrayOf([]Value{text, NewNull()})
}

// invoked reads what the caller of a method answered: [true, what the
// method returned], or [false, the position of the argument it refused]
// (CallerTarget, CallerUntestable).
func (vm *VM) invoked(decl *TypeDecl, i int, target Value, given *ArrayObj, answer *ArrayObj) (Value, error) {
	if i < 0 || i >= len(decl.Methods) {
		return NewNull(), fmt.Errorf("%s has no method %d", decl.Code, i)
	}
	m := decl.Methods[i]
	called := written(decl.Code) + "." + m.Name
	if answer.Len() != 2 {
		return NewNull(), fmt.Errorf("%s gave no answer", m.Call)
	}
	if done := answer.Get(0); done.IsBool() && done.AsBool() {
		return vm.answered("", vm.pin(answer.Get(1)))
	}
	switch which := int(answer.Get(1).AsInt()); {
	case which == CallerTarget:
		return vm.answered(fmt.Sprintf("%s is called on %s, given %s", called, written(decl.Code), typeName(target)), NewNull())
	case which == CallerUntestable || which < 0 || which >= len(m.Params):
		return vm.answered(fmt.Sprintf("%s takes a value whose type cannot be tested when the program runs", called), NewNull())
	}
	which := int(answer.Get(1).AsInt())
	p := m.Params[which]
	return vm.answered(fmt.Sprintf("%s: %s is %s, given %s", called, p.Name, written(p.Code), typeName(given.Get(which))), NewNull())
}

func init() {
	registerNatives("std.reflect",
		// methodsOf(code): for each method, [name, [[parameter, code],
		// ...], code of the result, static, pub, generic, trait, callable]
		native{"methodsOf", 1, func(vm *VM, args []Value) (Value, error) {
			decl, err := vm.declaredArg(args, 0)
			if err != nil {
				return NewNull(), err
			}
			methods := make([]Value, 0, len(decl.Methods))
			for _, m := range decl.Methods {
				params := make([]Value, 0, len(m.Params))
				for _, p := range m.Params {
					param, err := vm.newStringArray([]string{p.Name, p.Code})
					if err != nil {
						return NewNull(), err
					}
					params = append(params, vm.pin(param))
				}
				list, err := vm.newArrayOf(params)
				if err != nil {
					return NewNull(), err
				}
				parts := []Value{vm.pin(list)}
				for _, text := range []string{m.Name, m.Returns, m.Trait} {
					v, err := vm.pinnedString(text)
					if err != nil {
						return NewNull(), err
					}
					parts = append(parts, v)
				}
				method, err := vm.newArrayOf([]Value{parts[1], parts[0], parts[2],
					NewBool(m.Static), NewBool(m.Public), NewBool(m.Generic), parts[3], NewBool(m.Call != "")})
				if err != nil {
					return NewNull(), err
				}
				methods = append(methods, vm.pin(method))
			}
			return vm.newArrayOf(methods)
		}},
		native{"traitsOf", 1, func(vm *VM, args []Value) (Value, error) {
			decl, err := vm.declaredArg(args, 0)
			if err != nil {
				return NewNull(), err
			}
			return vm.newStringArray(decl.Traits)
		}},
		// callerOf(code, i, value, arguments): see VM.callerOf
		native{"callerOf", 4, func(vm *VM, args []Value) (Value, error) {
			decl, err := vm.declaredArg(args, 0)
			if err != nil {
				return NewNull(), err
			}
			i, err := argInt(args, 1)
			if err != nil {
				return NewNull(), err
			}
			given, err := argArray(args, 3)
			if err != nil {
				return NewNull(), err
			}
			return vm.callerOf(decl, int(i), args[2], given)
		}},
		// invoked(code, i, value, arguments, answer): see VM.invoked
		native{"invoked", 5, func(vm *VM, args []Value) (Value, error) {
			decl, err := vm.declaredArg(args, 0)
			if err != nil {
				return NewNull(), err
			}
			i, err := argInt(args, 1)
			if err != nil {
				return NewNull(), err
			}
			given, err := argArray(args, 3)
			if err != nil {
				return NewNull(), err
			}
			answer, err := argArray(args, 4)
			if err != nil {
				return NewNull(), fmt.Errorf("%s gave no answer", decl.Methods[i].Call)
			}
			return vm.invoked(decl, int(i), args[2], given, answer)
		}},
		native{"valueCode", 1, func(vm *VM, args []Value) (Value, error) {
			return vm.newString(vm.valueCode(args[0]))
		}},
		native{"identical", 2, func(vm *VM, args []Value) (Value, error) {
			return NewBool(args[0] == args[1]), nil
		}},
		// codeOf<T>() is given the code of T before its arguments
		native{"codeOf", 1, func(vm *VM, args []Value) (Value, error) {
			return args[0], nil
		}},
		native{"writtenOf", 1, func(vm *VM, args []Value) (Value, error) {
			code, err := argString(args, 0)
			if err != nil {
				return NewNull(), err
			}
			return vm.newString(written(code))
		}},
		native{"kindOf", 1, func(vm *VM, args []Value) (Value, error) {
			code, err := argString(args, 0)
			if err != nil {
				return NewNull(), err
			}
			kind, _ := vm.codeParts(code)
			return vm.newString(kind)
		}},
		native{"partsOf", 1, func(vm *VM, args []Value) (Value, error) {
			code, err := argString(args, 0)
			if err != nil {
				return NewNull(), err
			}
			_, parts := vm.codeParts(code)
			return vm.newStringArray(parts)
		}},
		// fieldsOf(code): for each field, [name, code, priv, has a default]
		native{"fieldsOf", 1, func(vm *VM, args []Value) (Value, error) {
			decl, err := vm.declaredArg(args, 0)
			if err != nil {
				return NewNull(), err
			}
			fields := make([]Value, 0, len(decl.Fields))
			for _, f := range decl.Fields {
				name, err := vm.pinnedString(f.Name)
				if err != nil {
					return NewNull(), err
				}
				code, err := vm.pinnedString(f.Code)
				if err != nil {
					return NewNull(), err
				}
				field, err := vm.newArrayOf([]Value{name, code, NewBool(f.Private), NewBool(f.Default != "")})
				if err != nil {
					return NewNull(), err
				}
				fields = append(fields, field)
			}
			return vm.newArrayOf(fields)
		}},
		// variantsOf(code): for each variant, [name, [codes of its values]]
		native{"variantsOf", 1, func(vm *VM, args []Value) (Value, error) {
			decl, err := vm.declaredArg(args, 0)
			if err != nil {
				return NewNull(), err
			}
			variants := make([]Value, 0, len(decl.Variants))
			for _, v := range decl.Variants {
				name, err := vm.pinnedString(v.Name)
				if err != nil {
					return NewNull(), err
				}
				values, err := vm.newStringArray(v.Values)
				if err != nil {
					return NewNull(), err
				}
				variant, err := vm.newArrayOf([]Value{name, values})
				if err != nil {
					return NewNull(), err
				}
				variants = append(variants, variant)
			}
			return vm.newArrayOf(variants)
		}},
		// defaultMaker(code, i): what makes the default value of the
		// i-th field
		native{"defaultMaker", 2, func(vm *VM, args []Value) (Value, error) {
			decl, err := vm.declaredArg(args, 0)
			if err != nil {
				return NewNull(), err
			}
			i, err := argInt(args, 1)
			if err != nil {
				return NewNull(), err
			}
			if i < 0 || int(i) >= len(decl.Fields) || decl.Fields[i].Default == "" {
				return NewNull(), fmt.Errorf("%s has no default value for field %d", decl.Code, i)
			}
			return vm.maker(decl.Fields[i].Default)
		}},
		// defaultMakers(code): what makes the default value of each priv
		// field, null for the others; [] for a type the program does not
		// look at
		native{"defaultMakers", 1, func(vm *VM, args []Value) (Value, error) {
			code, err := argString(args, 0)
			if err != nil {
				return NewNull(), err
			}
			decl := vm.declared(code)
			if decl == nil || !decl.Looked || decl.Enum {
				return vm.newArrayOf(nil)
			}
			names := []string{}
			for _, f := range decl.Fields {
				if f.Private && f.Default != "" {
					names = append(names, f.Default)
				}
			}
			return vm.makers(names)
		}},
		// annotationMakers(code, i): what makes the annotations of the
		// i-th field, or of the type itself for -1
		native{"annotationMakers", 2, func(vm *VM, args []Value) (Value, error) {
			decl, err := vm.declaredArg(args, 0)
			if err != nil {
				return NewNull(), err
			}
			i, err := argInt(args, 1)
			if err != nil {
				return NewNull(), err
			}
			if i < 0 {
				return vm.makers(decl.Annotations)
			}
			if int(i) >= len(decl.Fields) {
				return NewNull(), fmt.Errorf("%s has no field %d", decl.Code, i)
			}
			return vm.makers(decl.Fields[i].Annotations)
		}},
		// make(code, values, defaults): a value of a struct, its fields
		// given in the order they are declared. A priv field has its
		// default value, whatever it is given: only the module of the
		// struct sets it. The defaults are made by the program, of what
		// defaultMakers gave, one for each priv field.
		native{"make", 3, func(vm *VM, args []Value) (Value, error) {
			decl, err := vm.declaredArg(args, 0)
			if err != nil {
				return NewNull(), err
			}
			if decl.Enum {
				return NewNull(), fmt.Errorf("%s is an enum: a value of it is one of its variants", decl.Code)
			}
			given, err := argArray(args, 1)
			if err != nil {
				return NewNull(), err
			}
			if given.Len() != len(decl.Fields) {
				return NewNull(), fmt.Errorf("%s has %d fields, given %d values", decl.Code, len(decl.Fields), given.Len())
			}
			defaults, err := argArray(args, 2)
			if err != nil {
				return NewNull(), err
			}
			values := make(map[string]Value, len(decl.Fields))
			made := 0
			for i, f := range decl.Fields {
				if !f.Private {
					values[f.Name] = given.Get(i)
					continue
				}
				if f.Default == "" {
					return NewNull(), fmt.Errorf("%s has a priv field without a default value, %s: only its module makes a value of it", decl.Code, f.Name)
				}
				if made >= defaults.Len() {
					return NewNull(), fmt.Errorf("%s is given no default value for %s", decl.Code, f.Name)
				}
				values[f.Name] = defaults.Get(made)
				made++
			}
			return vm.newObject(decl, decl.Name, false, values)
		}},
		// variant(code, name, values): a value of an enum
		native{"variant", 3, func(vm *VM, args []Value) (Value, error) {
			decl, err := vm.declaredArg(args, 0)
			if err != nil {
				return NewNull(), err
			}
			name, err := argString(args, 1)
			if err != nil {
				return NewNull(), err
			}
			given, err := argArray(args, 2)
			if err != nil {
				return NewNull(), err
			}
			for _, v := range decl.Variants {
				if v.Name != name {
					continue
				}
				if given.Len() != len(v.Values) {
					return NewNull(), fmt.Errorf("%s.%s has %d values, given %d", decl.Name, name, len(v.Values), given.Len())
				}
				values := make(map[string]Value, len(v.Values))
				for i := range v.Values {
					values[fmt.Sprint(i)] = given.Get(i)
				}
				return vm.newObject(decl, decl.Name+"."+name, true, values)
			}
			return NewNull(), fmt.Errorf("%s has no variant %s", decl.Name, name)
		}},
		// get(value, field): a field of a struct value, null for a priv one
		native{"get", 2, func(vm *VM, args []Value) (Value, error) {
			name, err := argString(args, 1)
			if err != nil {
				return NewNull(), err
			}
			o := objectOf(args[0])
			if o == nil || o.shape.variant || vm.hidden(o.shape.typeName, name) {
				return NewNull(), nil
			}
			if slot, ok := o.shape.index[name]; ok {
				return o.slots[slot], nil
			}
			return NewNull(), nil
		}},
		// look(value): what a value of a struct or an enum is, whatever the
		// type it is known by: ["struct", name, field, value, ...] without
		// its priv fields, or ["variant", "Enum.Variant", values...]; null
		// for any other value
		native{"look", 1, func(vm *VM, args []Value) (Value, error) {
			o := objectOf(args[0])
			if o == nil {
				return NewNull(), nil
			}
			kind := "struct"
			if o.shape.variant {
				kind = "variant"
			}
			parts := []Value{}
			for _, text := range []string{kind, o.shape.typeName} {
				v, err := vm.pinnedString(text)
				if err != nil {
					return NewNull(), err
				}
				parts = append(parts, v)
			}
			if o.shape.variant {
				// Its values by position, whatever order they were set in
				for i := 0; ; i++ {
					slot, ok := o.shape.index[fmt.Sprint(i)]
					if !ok {
						break
					}
					parts = append(parts, o.slots[slot])
				}
				return vm.newArrayOf(parts)
			}
			for i, key := range o.shape.keys {
				if vm.hidden(o.shape.typeName, key) {
					continue
				}
				name, err := vm.pinnedString(key)
				if err != nil {
					return NewNull(), err
				}
				parts = append(parts, name, o.slots[i])
			}
			return vm.newArrayOf(parts)
		}},
	)
}

// newObject makes a value of a declared struct, or of a variant of a
// declared enum, with its fields set in the order of their names. Of a
// generic type, it carries the type arguments of the declaration when
// what it is given is of the types they say (see VM.typed), and none
// otherwise: no value claims a type it does not hold.
func (vm *VM) newObject(decl *TypeDecl, typeName string, variant bool, values map[string]Value) (Value, error) {
	obj, _, err := vm.heap.AllocObjectOf(vm.heap.RootShape(typeName, variant), len(values))
	if err != nil {
		return NewNull(), err
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		obj.Set(key, values[key])
	}
	made := vm.pin(valueOf(&obj.header))
	if len(decl.Args) == 0 {
		return made, nil
	}
	return vm.typed(made, decl.Code)
}

// typed is a value of a struct or an enum, carrying the type of a code
// of its declaration, when what it holds is of the types that code gives
// its fields: a shallow copy of it, unless it carries that type already.
// The copy shares the arrays the value holds, so this is only for a value
// nothing else holds, just made: a value of reflect make, a collection
// json.decode made.
// A value it holds of another type of a generic declaration than the one
// its field has there is made to carry that one too, the same way: a
// Set<Any> whose values are all Ints is made a Set<Int>, with a Map<Int,
// Bool> in it. Any other value, or one that does not hold what the type
// says, is given back as it is.
func (vm *VM) typed(v Value, code string) (Value, error) {
	typed, _, err := vm.retyped(v, code, map[*ObjectObj]bool{})
	return typed, err
}

// untyped is a value of a generic struct seen as one whose type
// arguments nothing says: a shallow copy of it that carries none, which a
// test then tells by what it holds, as a value made of data; the structs
// of generic types its fields hold are seen the same way, so a Set<Int>
// read as a Set<Any> holds a Map read as a Map<Any, Bool>. It claims no
// type, so what it shares with the value cannot make it lie. Any other
// value is given back as it is.
func (vm *VM) untyped(v Value) (Value, error) {
	return vm.untypedIn(v, map[*ObjectObj]Value{})
}

func (vm *VM) untypedIn(v Value, done map[*ObjectObj]Value) (Value, error) {
	obj := objectOf(v)
	if obj == nil || obj.shape.of == "" || obj.shape.variant {
		return v, nil
	}
	if copied, ok := done[obj]; ok {
		return copied, nil
	}
	copied, _, err := vm.heap.AllocObjectOf(vm.heap.RootShape(obj.shape.typeName, false), len(obj.shape.keys))
	if err != nil {
		return NewNull(), err
	}
	made := vm.pin(valueOf(&copied.header))
	done[obj] = made
	for i, key := range obj.shape.keys {
		held, err := vm.untypedIn(obj.slots[i], done)
		if err != nil {
			return NewNull(), err
		}
		copied.Set(key, held)
	}
	return made, nil
}

func (vm *VM) retyped(v Value, code string, inside map[*ObjectObj]bool) (Value, bool, error) {
	obj := objectOf(v)
	if obj == nil {
		return v, false, nil
	}
	if obj.shape.of == code {
		return v, true, nil
	}
	typ := vm.codeCast(code)
	if typ.kind != "struct" || typ.of == "" || !typ.accepts(obj.shape) || inside[obj] {
		return v, false, nil
	}
	fields, known := typ.heldBy(variantOf(obj.shape))
	if !known {
		return v, false, nil
	}
	inside[obj] = true
	defer delete(inside, obj)

	changed := map[string]Value{}
	for _, field := range fields {
		value, present := obj.Get(field.name)
		if !present {
			value = NewNull()
		}
		if field.typ.matches(value) {
			continue
		}
		held := objectOf(value)
		if held == nil {
			return v, false, nil
		}
		member := field.typ.naming(held.shape)
		if member == nil || member.of == "" {
			return v, false, nil
		}
		typed, ok, err := vm.retyped(value, member.of, inside)
		if err != nil || !ok {
			return v, false, err
		}
		changed[field.name] = typed
	}

	copied, _, err := vm.heap.AllocObjectOf(vm.heap.RootShapeOf(obj.shape.typeName, obj.shape.variant, code), len(obj.shape.keys))
	if err != nil {
		return NewNull(), false, err
	}
	for i, key := range obj.shape.keys {
		value := obj.slots[i]
		if typed, ok := changed[key]; ok {
			value = typed
		}
		copied.Set(key, value)
	}
	return vm.pin(valueOf(&copied.header)), true, nil
}
