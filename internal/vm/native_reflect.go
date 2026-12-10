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
	case code == "fn":
		return "Function", nil
	case strings.HasPrefix(code, "trait:"):
		return "Trait", []string{strings.TrimPrefix(code, "trait:")}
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
	}
	return kind, append([]string{name}, args...)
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
	case strings.HasPrefix(code, "trait:"):
		return strings.TrimPrefix(code, "trait:")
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
		return code[:at] + "<" + strings.Join(args, ", ") + ">"
	}
	return code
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
	if decl == nil {
		return nil, fmt.Errorf("%s is not a struct or an enum the program looks at", code)
	}
	return decl, nil
}

// made calls the function the compiler wrote to make a value: a default,
// an annotation.
func (vm *VM) made(name string) (Value, error) {
	proto := vm.prototypeOf(name)
	if proto < 0 {
		return NewNull(), fmt.Errorf("the program has no function %s", name)
	}
	fn, _, err := vm.heap.AllocFunction(vm.chunk, proto, 0)
	if err != nil {
		return NewNull(), err
	}
	value, err := vm.CallValue(vm.pin(valueOf(&fn.header)), nil)
	if err != nil {
		return NewNull(), err
	}
	return vm.pin(value), nil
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

func (vm *VM) madeAll(names []string) (Value, error) {
	values := make([]Value, 0, len(names))
	for _, name := range names {
		v, err := vm.made(name)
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

// matches reports whether a value is one of the type of a code, as far as
// the runtime can tell: the values of an array are looked at, the type
// arguments of a struct are not, and any value is one of a trait.
func (vm *VM) matches(v Value, code string) bool {
	switch {
	case code == "Any" || code == "fn" && isFunction(v) || strings.HasPrefix(code, "trait:"):
		return true
	case code == "Null":
		return v.IsNull()
	case code == "Int":
		return v.IsInt()
	case code == "Float":
		return v.IsNumber()
	case code == "Bool":
		return v.IsBool()
	case code == "String":
		t, ok := heapType(v)
		return ok && t == ObjTypeString
	case code == "fn":
		return false
	case strings.HasPrefix(code, "?"):
		return v.IsNull() || vm.matches(v, code[1:])
	case strings.HasPrefix(code, "[") && strings.HasSuffix(code, "]"):
		t, ok := heapType(v)
		if !ok || t != ObjTypeArray {
			return false
		}
		items := (*ArrayObj)(unsafe.Pointer(v.AsHeapPtr()))
		element := code[1 : len(code)-1]
		for i := 0; i < items.Len(); i++ {
			if !vm.matches(items.Get(i), element) {
				return false
			}
		}
		return true
	case strings.HasPrefix(code, "(") && strings.HasSuffix(code, ")"):
		for _, member := range splitCodes(code[1:len(code)-1], '|') {
			if vm.matches(v, member) {
				return true
			}
		}
		return false
	}
	o := objectOf(v)
	if o == nil {
		return false
	}
	name := code
	if at := strings.IndexByte(code, '<'); at > 0 {
		name = code[:at]
	}
	if o.shape.variant {
		return strings.HasPrefix(o.shape.typeName, name+".")
	}
	return o.shape.typeName == name
}

// valueCode is the code of the type of a value, as far as the runtime can
// tell: a value of a generic struct is known by its name alone, and is
// the one told for any type arguments (Box<Any>); an array is [Any].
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
	name := o.shape.typeName
	if o.shape.variant {
		name = name[:strings.LastIndexByte(name, '.')]
	}
	if vm.declared(name) != nil || vm.chunk == nil {
		return name
	}
	for code, decl := range vm.chunk.Types {
		if decl.Name != name {
			continue
		}
		erased := true
		for _, arg := range decl.Args {
			erased = erased && arg == "Any"
		}
		if erased {
			return code
		}
	}
	return name
}

// invoke calls a method of a type through the function the compiler wrote
// for it, once what it is given is checked: [null, what it returns], or
// [why it was not called, null].
func (vm *VM) invoke(decl *TypeDecl, i int, target Value, given *ArrayObj) (Value, error) {
	refuse := func(format string, args ...any) (Value, error) {
		why, err := vm.pinnedString(fmt.Sprintf(format, args...))
		if err != nil {
			return NewNull(), err
		}
		return vm.newArrayOf([]Value{why, NewNull()})
	}
	if i < 0 || i >= len(decl.Methods) {
		return NewNull(), fmt.Errorf("%s has no method %d", decl.Code, i)
	}
	m := decl.Methods[i]
	called := written(decl.Code) + "." + m.Name
	switch {
	case m.Generic:
		return refuse("%s has type parameters of its own, which nothing says here", called)
	case m.Call == "":
		return refuse("%s is not pub", called)
	case given.Len() != len(m.Params):
		return refuse("%s takes %d arguments, given %d", called, len(m.Params), given.Len())
	case !m.Static && !vm.matches(target, decl.Code):
		return refuse("%s is called on %s, given %s", called, written(decl.Code), typeName(target))
	}
	for j, p := range m.Params {
		if arg := given.Get(j); !vm.matches(arg, p.Code) {
			return refuse("%s: %s is %s, given %s", called, p.Name, written(p.Code), typeName(arg))
		}
	}
	proto := vm.prototypeOf(m.Call)
	if proto < 0 {
		return NewNull(), fmt.Errorf("the program has no function %s", m.Call)
	}
	fn, _, err := vm.heap.AllocFunction(vm.chunk, proto, 0)
	if err != nil {
		return NewNull(), err
	}
	result, err := vm.CallValue(vm.pin(valueOf(&fn.header)), []Value{target, valueOf(&given.header)})
	if err != nil {
		return NewNull(), err
	}
	return vm.newArrayOf([]Value{NewNull(), vm.pin(result)})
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
		// invoke(code, i, value, arguments): see VM.invoke
		native{"invoke", 4, func(vm *VM, args []Value) (Value, error) {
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
			return vm.invoke(decl, int(i), args[2], given)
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
		// defaultOf(code, i): the default value of the i-th field
		native{"defaultOf", 2, func(vm *VM, args []Value) (Value, error) {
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
			return vm.made(decl.Fields[i].Default)
		}},
		// annotationsOf(code, i): the annotations of the i-th field, or of
		// the type itself for -1
		native{"annotationsOf", 2, func(vm *VM, args []Value) (Value, error) {
			decl, err := vm.declaredArg(args, 0)
			if err != nil {
				return NewNull(), err
			}
			i, err := argInt(args, 1)
			if err != nil {
				return NewNull(), err
			}
			if i < 0 {
				return vm.madeAll(decl.Annotations)
			}
			if int(i) >= len(decl.Fields) {
				return NewNull(), fmt.Errorf("%s has no field %d", decl.Code, i)
			}
			return vm.madeAll(decl.Fields[i].Annotations)
		}},
		// make(code, values): a value of a struct, its fields given in
		// the order they are declared. A priv field has its default value,
		// whatever it is given: only the module of the struct sets it.
		native{"make", 2, func(vm *VM, args []Value) (Value, error) {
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
			values := make(map[string]Value, len(decl.Fields))
			for i, f := range decl.Fields {
				if !f.Private {
					values[f.Name] = given.Get(i)
					continue
				}
				if f.Default == "" {
					return NewNull(), fmt.Errorf("%s has a priv field without a default value, %s: only its module makes a value of it", decl.Code, f.Name)
				}
				v, err := vm.made(f.Default)
				if err != nil {
					return NewNull(), err
				}
				values[f.Name] = v
			}
			return vm.newObject(decl.Name, false, values)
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
				return vm.newObject(decl.Name+"."+name, true, values)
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

// newObject makes a value of a struct, or of a variant of an enum, with
// its fields set in the order of their names.
func (vm *VM) newObject(typeName string, variant bool, values map[string]Value) (Value, error) {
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
	return vm.pin(valueOf(&obj.header)), nil
}
