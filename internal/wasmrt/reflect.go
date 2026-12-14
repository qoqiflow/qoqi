package wasmrt

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/qoqiflow/qoqi/internal/codes"
	"github.com/qoqiflow/qoqi/internal/ir"
	"github.com/qoqiflow/qoqi/internal/natives"
)

// std.reflect, and the typing of what json.decode makes: types as values.
//
// A type is its code: "Int", "[Point]", "std.dict.Dict<Int>". What a
// struct or an enum is made of is in the declarations the program
// carries (wasmgen.Result.Types). What reads them gives data; what reads
// or makes values works on the values themselves, in the program's
// memory: a field read is
// the value the struct holds, not a copy. What the compiler wrote to make
// a value (a default, an annotation) or to call a method is handed to the
// program as a function, which the program calls (reflect.qi).

// CallerTarget and CallerUntestable are what the function the compiler
// writes to call a method answers of an argument it refuses, beside its
// position (see compiler/reflect.go).
const (
	callerTarget     = -1
	callerUntestable = -2
)

// reflectNative is a function of std.reflect or of std.json that types
// values, or nil.
func (m *Machine) reflectNative(name string) func(args []uint64) uint64 {
	fn, ok := reflectNatives[name]
	if !ok {
		return nil
	}
	return func(args []uint64) uint64 {
		m.rtCall("rt_inhibit", 1)
		defer m.rtCall("rt_inhibit", 0)
		r, err := fn(m, args)
		if err != nil {
			m.raiseNative(name, err)
			return 0
		}
		return r
	}
}

var reflectNatives map[string]func(m *Machine, args []uint64) (uint64, error)

func init() {
	reflectNatives = map[string]func(m *Machine, args []uint64) (uint64, error){
		// codeOf<T>() is given the code of T before its arguments
		"std.reflect.codeOf": func(m *Machine, args []uint64) (uint64, error) {
			return args[0], nil
		},
		// functionName(f): the name of a function that captures nothing,
		// or null for a closure
		"std.reflect.functionName": func(m *Machine, args []uint64) (uint64, error) {
			v, err := m.toGo(args[0], 0)
			if err != nil {
				return nullBits, nil
			}
			f, ok := v.(*natives.Func)
			if !ok || f.Closure {
				return nullBits, nil
			}
			return m.newString(f.Name), nil
		},
		// callable1(f) and callable2(f): the function itself, for a caller
		// that checked its signature when the function was registered
		"std.reflect.callable0": func(m *Machine, args []uint64) (uint64, error) {
			return args[0], nil
		},
		"std.reflect.callable1": func(m *Machine, args []uint64) (uint64, error) {
			return args[0], nil
		},
		"std.reflect.callable2": func(m *Machine, args []uint64) (uint64, error) {
			return args[0], nil
		},
		"std.reflect.identical": func(m *Machine, args []uint64) (uint64, error) {
			return boolBits(args[0] == args[1]), nil
		},
		"std.reflect.valueCode": func(m *Machine, args []uint64) (uint64, error) {
			return m.newString(m.valueCode(args[0])), nil
		},
		"std.reflect.writtenOf": func(m *Machine, args []uint64) (uint64, error) {
			code, err := m.textArg(args, 0)
			if err != nil {
				return 0, err
			}
			return m.newString(codes.Written(code)), nil
		},
		"std.reflect.kindOf": func(m *Machine, args []uint64) (uint64, error) {
			code, err := m.textArg(args, 0)
			if err != nil {
				return 0, err
			}
			kind, _ := m.codeParts(code)
			return m.newString(kind), nil
		},
		"std.reflect.partsOf": func(m *Machine, args []uint64) (uint64, error) {
			code, err := m.textArg(args, 0)
			if err != nil {
				return 0, err
			}
			_, parts := m.codeParts(code)
			return m.fromGo(natives.Strings(parts)), nil
		},
		// fieldsOf(code): for each field, [name, code, priv, has a default]
		"std.reflect.fieldsOf": func(m *Machine, args []uint64) (uint64, error) {
			decl, err := m.declaredArg(args, 0)
			if err != nil {
				return 0, err
			}
			fields := &natives.Array{}
			for _, f := range decl.Fields {
				fields.Items = append(fields.Items, &natives.Array{Items: []natives.Value{f.Name, f.Code, f.Private, f.Default != ""}})
			}
			return m.fromGo(fields), nil
		},
		// variantsOf(code): for each variant, [name, [codes of its values]]
		"std.reflect.variantsOf": func(m *Machine, args []uint64) (uint64, error) {
			decl, err := m.declaredArg(args, 0)
			if err != nil {
				return 0, err
			}
			variants := &natives.Array{}
			for _, v := range decl.Variants {
				variants.Items = append(variants.Items, &natives.Array{Items: []natives.Value{v.Name, natives.Strings(v.Values)}})
			}
			return m.fromGo(variants), nil
		},
		// methodsOf(code): for each method, [name, [[parameter, code],
		// ...], code of the result, static, pub, generic, trait, callable]
		"std.reflect.methodsOf": func(m *Machine, args []uint64) (uint64, error) {
			decl, err := m.declaredArg(args, 0)
			if err != nil {
				return 0, err
			}
			methods := &natives.Array{}
			for _, method := range decl.Methods {
				params := &natives.Array{}
				for _, p := range method.Params {
					params.Items = append(params.Items, natives.Strings([]string{p.Name, p.Code}))
				}
				methods.Items = append(methods.Items, &natives.Array{Items: []natives.Value{
					method.Name, params, method.Returns, method.Static, method.Public, method.Generic, method.Trait, method.Call != "",
				}})
			}
			return m.fromGo(methods), nil
		},
		"std.reflect.traitsOf": func(m *Machine, args []uint64) (uint64, error) {
			decl, err := m.declaredArg(args, 0)
			if err != nil {
				return 0, err
			}
			return m.fromGo(natives.Strings(decl.Traits)), nil
		},
		// defaultMaker(code, i): what makes the default value of the i-th
		// field
		"std.reflect.defaultMaker": func(m *Machine, args []uint64) (uint64, error) {
			decl, err := m.declaredArg(args, 0)
			if err != nil {
				return 0, err
			}
			i, err := m.intArg(args, 1)
			if err != nil {
				return 0, err
			}
			if i < 0 || int(i) >= len(decl.Fields) || decl.Fields[i].Default == "" {
				return 0, fmt.Errorf("%s has no default value for field %d", decl.Code, i)
			}
			return m.funcNamed(decl.Fields[i].Default)
		},
		// defaultMakers(code): what makes the default value of each priv
		// field that has one; [] for a type the program does not look at
		"std.reflect.defaultMakers": func(m *Machine, args []uint64) (uint64, error) {
			code, err := m.textArg(args, 0)
			if err != nil {
				return 0, err
			}
			decl := m.res.Types[code]
			var names []string
			if decl != nil && decl.Looked && !decl.Enum {
				for _, f := range decl.Fields {
					if f.Private && f.Default != "" {
						names = append(names, f.Default)
					}
				}
			}
			return m.funcsNamed(names)
		},
		// readersOf(code): what reads a value of the type from JSON, its
		// fromJson of std.json.Decode, alone in the array; [] for a type
		// that does not read itself, or that the program does not look at
		"std.reflect.readersOf": func(m *Machine, args []uint64) (uint64, error) {
			code, err := m.textArg(args, 0)
			if err != nil {
				return 0, err
			}
			var names []string
			if decl := m.res.Types[code]; decl != nil && decl.Looked && decl.Reader != "" {
				names = append(names, decl.Reader)
			}
			return m.funcsNamed(names)
		},
		// annotationMakers(code, i): what makes the annotations of the
		// i-th field, or of the type itself for -1
		"std.reflect.annotationMakers": func(m *Machine, args []uint64) (uint64, error) {
			decl, err := m.declaredArg(args, 0)
			if err != nil {
				return 0, err
			}
			i, err := m.intArg(args, 1)
			if err != nil {
				return 0, err
			}
			if i < 0 {
				return m.funcsNamed(decl.Annotations)
			}
			if int(i) >= len(decl.Fields) {
				return 0, fmt.Errorf("%s has no field %d", decl.Code, i)
			}
			return m.funcsNamed(decl.Fields[i].Annotations)
		},
		// make(code, values, defaults): a value of a struct, its fields
		// given in the order they are declared, its priv fields the
		// defaults the program made
		"std.reflect.make": func(m *Machine, args []uint64) (uint64, error) {
			decl, err := m.declaredArg(args, 0)
			if err != nil {
				return 0, err
			}
			if decl.Enum {
				return 0, fmt.Errorf("%s is an enum: a value of it is one of its variants", decl.Code)
			}
			given, err := m.arrayArg(args, 1)
			if err != nil {
				return 0, err
			}
			if len(given) != len(decl.Fields) {
				return 0, fmt.Errorf("%s has %d fields, given %d values", decl.Code, len(decl.Fields), len(given))
			}
			defaults, err := m.arrayArg(args, 2)
			if err != nil {
				return 0, err
			}
			values := make(map[string]uint64, len(decl.Fields))
			made := 0
			for i, f := range decl.Fields {
				if !f.Private {
					values[f.Name] = given[i]
					continue
				}
				if f.Default == "" {
					return 0, fmt.Errorf("%s has a priv field without a default value, %s: only its module makes a value of it", decl.Code, f.Name)
				}
				if made >= len(defaults) {
					return 0, fmt.Errorf("%s is given no default value for %s", decl.Code, f.Name)
				}
				values[f.Name] = defaults[made]
				made++
			}
			return m.newObjectOf(decl, decl.Name, false, values), nil
		},
		// variant(code, name, values): a value of an enum
		"std.reflect.variant": func(m *Machine, args []uint64) (uint64, error) {
			decl, err := m.declaredArg(args, 0)
			if err != nil {
				return 0, err
			}
			name, err := m.textArg(args, 1)
			if err != nil {
				return 0, err
			}
			given, err := m.arrayArg(args, 2)
			if err != nil {
				return 0, err
			}
			for _, v := range decl.Variants {
				if v.Name != name {
					continue
				}
				if len(given) != len(v.Values) {
					return 0, fmt.Errorf("%s.%s has %d values, given %d", decl.Name, name, len(v.Values), len(given))
				}
				values := make(map[string]uint64, len(v.Values))
				for i := range v.Values {
					values[strconv.Itoa(i)] = given[i]
				}
				return m.newObjectOf(decl, decl.Name+"."+name, true, values), nil
			}
			return 0, fmt.Errorf("%s has no variant %s", decl.Name, name)
		},
		// get(value, field): a field of a struct value, null for a priv one
		"std.reflect.get": func(m *Machine, args []uint64) (uint64, error) {
			name, err := m.textArg(args, 1)
			if err != nil {
				return 0, err
			}
			o, ok := m.typed(args[0])
			if !ok || m.objVariant(o) || m.hidden(m.objTypeName(o), name) {
				return nullBits, nil
			}
			v, _ := m.objGet(o, name)
			return v, nil
		},
		// look(value): ["struct", name, field, value, ...] without its
		// priv fields, or ["variant", "Enum.Variant", values...]; null for
		// any other value
		"std.reflect.look": func(m *Machine, args []uint64) (uint64, error) {
			o, ok := m.typed(args[0])
			if !ok {
				return nullBits, nil
			}
			typeName := m.objTypeName(o)
			kind := "struct"
			if m.objVariant(o) {
				kind = "variant"
			}
			arr := m.rtCall("rt_new_array", 4)
			m.rtCall("rt_push", arr, m.newString(kind))
			m.rtCall("rt_push", arr, m.newString(typeName))
			if m.objVariant(o) {
				// Its values by position, whatever order they were set in
				for i := 0; ; i++ {
					v, ok := m.objGet(o, strconv.Itoa(i))
					if !ok {
						break
					}
					m.rtCall("rt_push", arr, v)
				}
				return arr, nil
			}
			for i, key := range m.objKeys(o) {
				if m.hidden(typeName, key) {
					continue
				}
				m.rtCall("rt_push", arr, m.newString(key))
				m.rtCall("rt_push", arr, m.objSlot(o, i))
			}
			return arr, nil
		},
		// callerOf(code, i, value, arguments): [null, the function that
		// calls the method], or [why it may not be called, null]
		"std.reflect.callerOf": func(m *Machine, args []uint64) (uint64, error) {
			decl, err := m.declaredArg(args, 0)
			if err != nil {
				return 0, err
			}
			i, err := m.intArg(args, 1)
			if err != nil {
				return 0, err
			}
			given, err := m.arrayArg(args, 3)
			if err != nil {
				return 0, err
			}
			why, err := m.refusal(decl, int(i), args[2], given)
			if err != nil {
				return 0, err
			}
			if why != "" {
				return m.answered(why, nullBits), nil
			}
			fn, err := m.funcNamed(decl.Methods[i].Call)
			if err != nil {
				return 0, err
			}
			return m.answered("", fn), nil
		},
		// invoked(code, i, value, arguments, answer): what the caller of a
		// method answered, as Method.call gives it
		"std.reflect.invoked": func(m *Machine, args []uint64) (uint64, error) {
			decl, err := m.declaredArg(args, 0)
			if err != nil {
				return 0, err
			}
			i, err := m.intArg(args, 1)
			if err != nil {
				return 0, err
			}
			if i < 0 || int(i) >= len(decl.Methods) {
				return 0, fmt.Errorf("%s has no method %d", decl.Code, i)
			}
			given, err := m.arrayArg(args, 3)
			if err != nil {
				return 0, err
			}
			method := decl.Methods[i]
			answer, err := m.arrayArg(args, 4)
			if err != nil || len(answer) != 2 {
				return 0, fmt.Errorf("%s gave no answer", method.Call)
			}
			if answer[0] == trueBits {
				return m.answered("", answer[1]), nil
			}
			called := codes.Written(decl.Code) + "." + method.Name
			which := -2
			if isInt(answer[1]) {
				which = int(unboxInt(answer[1]))
			}
			switch {
			case which == callerTarget:
				return m.answered(fmt.Sprintf("%s is called on %s, given %s", called, codes.Written(decl.Code), m.valueTypeName(args[2])), nullBits), nil
			case which == callerUntestable || which < 0 || which >= len(method.Params) || which >= len(given):
				return m.answered(fmt.Sprintf("%s takes a value whose type cannot be tested when the program runs", called), nullBits), nil
			}
			p := method.Params[which]
			return m.answered(fmt.Sprintf("%s: %s is %s, given %s", called, p.Name, codes.Written(p.Code), m.valueTypeName(given[which])), nullBits), nil
		},
		// typed(code, value): a value decode just made, carrying the type
		// of the code when what it holds is of that type
		"std.json.typed": func(m *Machine, args []uint64) (uint64, error) {
			code, err := m.textArg(args, 0)
			if err != nil {
				return 0, err
			}
			typed, _ := m.retyped(args[1], code, map[uint32]bool{})
			return typed, nil
		},
		// untyped(value): a value of a generic type as one that carries no
		// type arguments, to be read by what it holds
		"std.json.untyped": func(m *Machine, args []uint64) (uint64, error) {
			return m.untyped(args[0], map[uint32]uint64{}), nil
		},
	}
}

func boolBits(b bool) uint64 {
	if b {
		return trueBits
	}
	return falseBits
}

func (m *Machine) textArg(args []uint64, i int) (string, error) {
	if k, ok := m.heapKind(args[i]); !ok || k != tString {
		return "", fmt.Errorf("argument %d must be a String, got %s", i+1, m.valueTypeName(args[i]))
	}
	return m.stringAt(args[i]), nil
}

func (m *Machine) intArg(args []uint64, i int) (int64, error) {
	if !isInt(args[i]) {
		return 0, fmt.Errorf("argument %d must be an Int, got %s", i+1, m.valueTypeName(args[i]))
	}
	return unboxInt(args[i]), nil
}

func (m *Machine) arrayArg(args []uint64, i int) ([]uint64, error) {
	if k, ok := m.heapKind(args[i]); !ok || k != tArray {
		return nil, fmt.Errorf("argument %d must be an array, got %s", i+1, m.valueTypeName(args[i]))
	}
	return m.arrayItems(args[i]), nil
}

// declaredArg is the struct or enum of the code given, which the program
// looks at.
func (m *Machine) declaredArg(args []uint64, i int) (*ir.TypeDecl, error) {
	code, err := m.textArg(args, i)
	if err != nil {
		return nil, err
	}
	decl := m.res.Types[code]
	if decl == nil || !decl.Looked {
		return nil, fmt.Errorf("%s is not a struct or an enum the program looks at", code)
	}
	return decl, nil
}

// funcNamed is the value of a function of the program, by its name.
func (m *Machine) funcNamed(name string) (uint64, error) {
	if m.funcIndex == nil {
		m.funcIndex = make(map[string]int, len(m.res.Funcs))
		for i, f := range m.res.Funcs {
			m.funcIndex[f.Name] = i
		}
	}
	i, ok := m.funcIndex[name]
	if !ok {
		return 0, fmt.Errorf("the program has no function %s", name)
	}
	return m.rtCall("rt_func_value", uint64(i)), nil
}

func (m *Machine) funcsNamed(names []string) (uint64, error) {
	arr := m.rtCall("rt_new_array", uint64(len(names)))
	for _, name := range names {
		fn, err := m.funcNamed(name)
		if err != nil {
			return 0, err
		}
		m.rtCall("rt_push", arr, fn)
	}
	return arr, nil
}

// answered is [why, null] or, when why is "", [null, value].
func (m *Machine) answered(why string, value uint64) uint64 {
	arr := m.rtCall("rt_new_array", 2)
	if why == "" {
		m.rtCall("rt_push", arr, nullBits)
		m.rtCall("rt_push", arr, value)
		return arr
	}
	m.rtCall("rt_push", arr, m.newString(why))
	m.rtCall("rt_push", arr, nullBits)
	return arr
}

// refusal says why a method may not be called through reflection with
// what it is given, before its caller is: "" when it may.
func (m *Machine) refusal(decl *ir.TypeDecl, i int, target uint64, given []uint64) (string, error) {
	if i < 0 || i >= len(decl.Methods) {
		return "", fmt.Errorf("%s has no method %d", decl.Code, i)
	}
	method := decl.Methods[i]
	called := codes.Written(decl.Code) + "." + method.Name
	switch {
	case method.Generic:
		return fmt.Sprintf("%s has type parameters of its own, which nothing says here", called), nil
	case method.Call == "":
		return fmt.Sprintf("%s is not pub", called), nil
	case method.Static && !isNull(target):
		return fmt.Sprintf("%s is a function of the type: it is called with null, given %s", called, m.valueTypeName(target)), nil
	case len(given) != len(method.Params):
		return fmt.Sprintf("%s takes %d arguments, given %d", called, len(method.Params), len(given)), nil
	}
	return "", nil
}

// hidden reports whether a field of a struct is priv.
func (m *Machine) hidden(structName, field string) bool {
	for _, name := range m.res.Private[structName] {
		if name == field {
			return true
		}
	}
	return false
}

// codeParts splits a code into its kind and the codes or names it is made
// of.
func (m *Machine) codeParts(code string) (kind string, parts []string) {
	switch {
	case code == "Int" || code == "Float" || code == "String" || code == "Bool" || code == "Null" || code == "Any":
		return code, nil
	case code == "fn" || strings.HasPrefix(code, "fn("):
		return "Function", nil
	case strings.HasPrefix(code, "trait:"):
		name, args := codes.Args(strings.TrimPrefix(code, "trait:"))
		return "Trait", append([]string{name}, args...)
	case strings.HasPrefix(code, "?"):
		return "Optional", []string{code[1:]}
	case strings.HasPrefix(code, "[") && strings.HasSuffix(code, "]"):
		return "Array", []string{code[1 : len(code)-1]}
	case strings.HasPrefix(code, "(") && strings.HasSuffix(code, ")"):
		return "Union", codes.Split(code[1:len(code)-1], '|')
	}
	name, args := code, []string(nil)
	if at := strings.IndexByte(code, '<'); at > 0 && strings.HasSuffix(code, ">") {
		name, args = code[:at], codes.Split(code[at+1:len(code)-1], ',')
	}
	kind = "Struct"
	if decl := m.res.Types[code]; decl != nil && decl.Enum {
		kind = "Enum"
	} else if held := m.res.Held[name]; held != nil && held.Enum {
		kind = "Enum"
	}
	return kind, append([]string{name}, args...)
}

// valueCode is the code of the type of a value: a value of a generic
// struct or enum that carries no type arguments is told as the type for
// any (Box<Any>); an array carries no type of its items, [Any].
func (m *Machine) valueCode(v uint64) string {
	switch {
	case isInt(v):
		return "Int"
	case isBool(v):
		return "Bool"
	case isNull(v):
		return "Null"
	case isFloat(v):
		return "Float"
	}
	switch k, _ := m.heapKind(v); k {
	case tFunc:
		return "fn"
	case tString:
		return "String"
	case tArray:
		return "[Any]"
	}
	o, ok := m.typed(v)
	if !ok {
		return "Any"
	}
	if of := m.objOf(o); of != "" {
		return of
	}
	name := declarationOf(m.objTypeName(o), m.objVariant(o))
	if n := m.typeParams(name); n > 0 {
		return name + "<Any" + strings.Repeat(",Any", n-1) + ">"
	}
	return name
}

// typeParams is how many type parameters the struct or enum of a name
// has, as far as the declarations of the program say.
func (m *Machine) typeParams(name string) int {
	if held := m.res.Held[name]; held != nil {
		return held.Params
	}
	for _, decl := range m.res.Types {
		if decl.Name == name {
			return len(decl.Args)
		}
	}
	return 0
}

// newObjectOf makes a value of a declared struct, or of a variant of a
// declared enum, with its fields set in the order of their names; of a
// generic type, carrying the type arguments of the declaration when what
// it is given is of the types they say.
func (m *Machine) newObjectOf(decl *ir.TypeDecl, typeName string, variant bool, values map[string]uint64) uint64 {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	made := m.newObject(typeName, variant, "", keys, func(key string) uint64 { return values[key] })
	if len(decl.Args) == 0 {
		return made
	}
	typed, _ := m.retyped(made, decl.Code, map[uint32]bool{})
	return typed
}

// newObject makes an object of the fields given, carrying the type of the
// code of, or none for "".
func (m *Machine) newObject(typeName string, variant bool, of string, keys []string, value func(key string) uint64) uint64 {
	kind := uint64(1)
	if variant {
		kind = 2
	}
	carried, shown := uint64(nullBits), uint64(nullBits)
	if of != "" {
		carried, shown = m.newString(of), m.newString(codes.Written(of))
	}
	obj := m.rtCall("rt_new_object", kind, m.newString(typeName), carried, shown, uint64(len(keys)))
	for _, key := range keys {
		m.rtCall("rt_init_field", obj, m.newString(key), value(key))
	}
	return obj
}

// retyped is a value of a struct or an enum carrying the type of a code
// of its declaration, when what it holds is of the types that code gives
// its fields: a shallow copy of it, unless it carries that type already;
// the values it holds of generic types are retyped the same way. Any
// other value is given back as it is.
func (m *Machine) retyped(v uint64, code string, inside map[uint32]bool) (uint64, bool) {
	o, ok := m.typed(v)
	if !ok {
		return v, false
	}
	if m.objOf(o) == code {
		return v, true
	}
	t := m.caster().codeOf(code, false)
	if t.kind != "struct" || t.of == "" || !t.accepts(o) || inside[o.at] {
		return v, false
	}
	fields, known := t.heldBy(variantOf(m.objTypeName(o), m.objVariant(o)))
	if !known {
		return v, false
	}
	inside[o.at] = true
	defer delete(inside, o.at)

	changed := map[string]uint64{}
	for _, field := range fields {
		value, _ := m.objGet(o, field.name)
		if field.typ.matches(value) {
			continue
		}
		held, ok := m.typed(value)
		if !ok {
			return v, false
		}
		member := field.typ.naming(held)
		if member == nil || member.of == "" {
			return v, false
		}
		typed, ok := m.retyped(value, member.of, inside)
		if !ok {
			return v, false
		}
		changed[field.name] = typed
	}
	keys := m.objKeys(o)
	slots := map[string]uint64{}
	for i, key := range keys {
		slots[key] = m.objSlot(o, i)
		if typed, ok := changed[key]; ok {
			slots[key] = typed
		}
	}
	return m.newObject(m.objTypeName(o), m.objVariant(o), code, keys, func(key string) uint64 { return slots[key] }), true
}

// untyped is a value of a generic struct seen as one whose type arguments
// nothing says: a shallow copy of it that carries none, the structs of
// generic types its fields hold seen the same way. Any other value is
// given back as it is.
func (m *Machine) untyped(v uint64, done map[uint32]uint64) uint64 {
	o, ok := m.typed(v)
	if !ok || m.objOf(o) == "" || m.objVariant(o) {
		return v
	}
	if copied, ok := done[o.at]; ok {
		return copied
	}
	keys := m.objKeys(o)
	copied := m.newObject(m.objTypeName(o), false, "", nil, nil)
	done[o.at] = copied
	for i, key := range keys {
		m.rtCall("rt_init_field", copied, m.newString(key), m.untyped(m.objSlot(o, i), done))
	}
	return copied
}
