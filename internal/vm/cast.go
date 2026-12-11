package vm

import (
	"fmt"
	"strconv"
	"strings"
	"unsafe"
)

// Casts (`value as Type`) are verified by the __cast host function against
// a descriptor of the type, produced by the type checker:
//
//	int float bool string null   that kind of value
//	any                          anything
//	function                     any function
//	[D]                          an array whose elements all match D
//	?D                           null, or what D says
//	<D|D>                        what one of them says (a union)
//	{A|B}                        a value of struct A or B
//	{A#C}                        a value of the generic struct A whose type,
//	                             with its type arguments, has the code C:
//	                             {Box#Box<Int>}
//	{E.V|E.W#C}                  a value of the generic enum E, of the code C
//	{A:f=D,g=D}                  in the type of a function, a struct A whose
//	                             fields f and g are of these types
//	fn(D,D)->D                   a function usable with that signature
//	fn(D,...D)->void             ...variadic, returning nothing
//
// The fn form is also how a compiled function records its own type (in its
// prototype), which is what a cast to a function type is compared with.
//
// A value of a generic struct or enum carries its type with its type
// arguments, by its code (see Shape.of), and a test of it against {A#C}
// compares that with the code C:
//
//   - a struct is of the type it carries and of no other: a Box<Int> is
//     not a Box<Any>, nor a Box<Int?>. A struct can be written, and a
//     Box<Int> taken for a Box<Any> could be given a String through it,
//     after which it would still say it is a Box<Int>;
//   - an enum is of the type asked when it carries it, or when the values
//     it holds are of the types the variant has there: a value of an enum
//     is never changed, so Option.Some(1), made as an Option<Int>, is also
//     an Option<Int?> and an Option<Any>;
//   - a value whose type arguments nothing says (made of data: a flow
//     state written before values carried them, a $type JSON object, what
//     reflect make was given that does not fit) is told by what it holds,
//     as an enum is. It claims no type, so what is written into it later
//     is seen by the next test.
//
// What a value of a generic type holds is derived, for the type asked,
// from what the program says its declaration holds (Chunk.Held), when a
// value is tested against it: a type made of ever larger ones of itself
// is followed as deep as the value goes, and no deeper.

// castType is a parsed cast descriptor.
type castType struct {
	kind   string      // "int", ..., "any", "function", "array", "optional", "union", "struct", "fn", "void"
	text   string      // the descriptor this was parsed from
	elem   *castType   // array elements, the value of an optional, or what a fn returns
	names  []string    // struct: the accepted struct names
	fields []castField // struct: its fields, in the type of a function
	of     string      // struct: the code of the type, of a generic one

	// struct, made of a code (see VM.codeCast): the struct or enum whose
	// values it accepts, and whether a value carrying its type is told by
	// what it holds, as one carrying none is (see VM.selfType)
	base  string
	loose bool

	// struct: where what the values of of hold is looked up, and what
	// was found there, by variant (see heldBy)
	vm        *VM
	held      map[string]heldFields
	heldChunk *Chunk

	params   []*castType // fn: parameter types; union: its members
	variadic bool        // fn: the last parameter takes any number of arguments

	// fn, of no machine: the signatures of functions read, by text
	signatures map[string]*castType
}

type castField struct {
	name string
	typ  *castType
}

// parseCastType parses a descriptor. Descriptors come from the compiler, so
// a malformed one is reported as an error rather than recovered from.
func parseCastType(descriptor string) (*castType, error) {
	typ, rest, err := parseCastPrefix(descriptor)
	if err != nil {
		return nil, err
	}
	if rest != "" {
		return nil, fmt.Errorf("invalid cast descriptor %q", descriptor)
	}
	return typ, nil
}

// parseCastPrefix parses one descriptor from the start of s and returns
// what follows it.
func parseCastPrefix(s string) (*castType, string, error) {
	typ, rest, err := parseCastNode(s)
	if err == nil {
		typ.text = s[:len(s)-len(rest)]
	}
	return typ, rest, err
}

func parseCastNode(s string) (*castType, string, error) {
	invalid := func() (*castType, string, error) {
		return nil, "", fmt.Errorf("invalid cast descriptor near %q", s)
	}

	switch {
	case strings.HasPrefix(s, "?"):
		elem, rest, err := parseCastPrefix(s[1:])
		if err != nil {
			return nil, "", err
		}
		return &castType{kind: "optional", elem: elem}, rest, nil

	case strings.HasPrefix(s, "["):
		elem, rest, err := parseCastPrefix(s[1:])
		if err != nil {
			return nil, "", err
		}
		if !strings.HasPrefix(rest, "]") {
			return invalid()
		}
		return &castType{kind: "array", elem: elem}, rest[1:], nil

	case strings.HasPrefix(s, "{"):
		return parseCastStruct(s[1:])

	case strings.HasPrefix(s, "<"):
		typ := &castType{kind: "union"}
		rest := s[1:]
		for {
			member, after, err := parseCastPrefix(rest)
			if err != nil {
				return nil, "", err
			}
			typ.params = append(typ.params, member)
			switch {
			case strings.HasPrefix(after, "|"):
				rest = after[1:]
			case strings.HasPrefix(after, ">"):
				return typ, after[1:], nil
			default:
				return invalid()
			}
		}

	case strings.HasPrefix(s, "fn("):
		return parseCastFn(s[3:])
	}

	// A plain word
	end := 0
	for end < len(s) && s[end] >= 'a' && s[end] <= 'z' {
		end++
	}
	switch word := s[:end]; word {
	case "int", "float", "bool", "string", "null", "any", "function", "void":
		return &castType{kind: word}, s[end:], nil
	}
	return invalid()
}

// parseCastFn parses what follows "fn(": the parameters, ")->" and the
// return type.
func parseCastFn(s string) (*castType, string, error) {
	typ := &castType{kind: "fn"}
	invalid := fmt.Errorf("invalid cast descriptor near %q", s)

	for !strings.HasPrefix(s, ")") {
		if strings.HasPrefix(s, "...") {
			typ.variadic = true
			s = s[3:]
		}
		param, rest, err := parseCastPrefix(s)
		if err != nil {
			return nil, "", err
		}
		typ.params = append(typ.params, param)

		switch {
		case strings.HasPrefix(rest, ",") && !typ.variadic && !strings.HasPrefix(rest, ",)"):
			s = rest[1:]
		case strings.HasPrefix(rest, ")"):
			s = rest
		default:
			return nil, "", invalid
		}
	}

	if !strings.HasPrefix(s, ")->") {
		return nil, "", invalid
	}
	ret, rest, err := parseCastPrefix(s[3:])
	if err != nil {
		return nil, "", err
	}
	typ.elem = ret
	return typ, rest, nil
}

// parseCastStruct parses the inside of {A|B}, {A#C} or {A:f=D,g=D}.
func parseCastStruct(s string) (*castType, string, error) {
	typ := &castType{kind: "struct"}

	end := strings.IndexAny(s, ":}#")
	if end < 0 {
		return nil, "", fmt.Errorf("invalid cast descriptor near %q", s)
	}
	if end > 0 {
		typ.names = strings.Split(s[:end], "|")
	}
	if s[end] == '#' {
		// The code of the type, to the end: it holds no brace
		closing := strings.IndexByte(s, '}')
		if closing < 0 || closing == end+1 || end == 0 {
			return nil, "", fmt.Errorf("invalid cast descriptor near %q", s)
		}
		typ.of = s[end+1 : closing]
		return typ, s[closing+1:], nil
	}
	if s[end] == '}' {
		return typ, s[end+1:], nil
	}

	// Field list
	rest := s[end+1:]
	for {
		eq := strings.Index(rest, "=")
		if eq <= 0 {
			return nil, "", fmt.Errorf("invalid cast descriptor near %q", rest)
		}
		fieldType, after, err := parseCastPrefix(rest[eq+1:])
		if err != nil {
			return nil, "", err
		}
		typ.fields = append(typ.fields, castField{name: rest[:eq], typ: fieldType})

		switch {
		case strings.HasPrefix(after, ","):
			rest = after[1:]
		case strings.HasPrefix(after, "}"):
			return typ, after[1:], nil
		default:
			return nil, "", fmt.Errorf("invalid cast descriptor near %q", after)
		}
	}
}

// String renders the type the way it is written in source, for messages.
func (t *castType) String() string {
	switch t.kind {
	case "int":
		return "Int"
	case "float":
		return "Float"
	case "bool":
		return "Bool"
	case "string":
		return "String"
	case "any":
		return "Any"
	case "void":
		return "Void"
	case "fn":
		params := make([]string, len(t.params))
		for i, param := range t.params {
			params[i] = param.String()
		}
		if t.variadic {
			params[len(params)-1] = "..." + params[len(params)-1]
		}
		return "fn(" + strings.Join(params, ", ") + ") -> " + t.elem.String()
	case "array":
		return "[" + t.elem.String() + "]"
	case "optional":
		return t.elem.String() + "?"
	case "union":
		members := make([]string, len(t.params))
		for i, member := range t.params {
			members[i] = member.String()
		}
		return strings.Join(members, " | ")
	case "struct":
		if t.of != "" {
			return written(t.of)
		}
		if t.base != "" {
			return written(t.base)
		}
		if len(t.names) == 0 {
			return "a type nothing implements"
		}
		if tuple := t.tuple(); tuple != "" {
			return tuple
		}
		return strings.Join(t.names, " or ")
	}
	return t.kind
}

// tuple is a tuple's type as it is written, (Int, String), or "" for a
// type that is not one.
func (t *castType) tuple() string {
	if len(t.names) != 1 || !strings.HasPrefix(t.names[0], tuplePrefix) {
		return ""
	}
	items := make([]string, len(t.fields))
	for i, field := range t.fields {
		items[i] = field.typ.String()
	}
	return "(" + strings.Join(items, ", ") + ")"
}

// fieldName is where a field is, in a message: its name, or for what a
// variant holds, its place.
func (t *castType) fieldName(name string) string {
	if name != "" && name[0] >= '0' && name[0] <= '9' {
		if strings.HasPrefix(t.of, tuplePrefix) {
			return "item " + name
		}
		return "value " + name
	}
	return "field '" + name + "'"
}

// matches reports whether a value has the type. It is what `is` asks and
// what a cast checks first: it makes nothing, so a cast that holds costs
// no more than the walk; only one that fails is explained, by mismatch.
func (t *castType) matches(v Value) bool {
	heapKind, isHeap := heapType(v)
	switch t.kind {
	case "any":
		return true
	case "int":
		return v.IsInt()
	case "float":
		return v.IsNumber()
	case "bool":
		return v.IsBool()
	case "null":
		return v.IsNull()
	case "string":
		return isHeap && heapKind == ObjTypeString
	case "function":
		return isHeap && (heapKind == ObjTypeFunction || heapKind == ObjTypeExternFunction)
	case "fn":
		return isHeap && (heapKind == ObjTypeFunction || heapKind == ObjTypeExternFunction) &&
			t.signatureFits(functionSignature(v))
	case "optional":
		return v.IsNull() || t.elem.matches(v)
	case "union":
		for _, member := range t.params {
			if member.matches(v) {
				return true
			}
		}
		return false
	case "array":
		if !isHeap || heapKind != ObjTypeArray {
			return false
		}
		arr := (*ArrayObj)(unsafe.Pointer(v.AsHeapPtr()))
		for i := 0; i < arr.Len(); i++ {
			if !t.elem.matches(arr.Get(i)) {
				return false
			}
		}
		return true
	case "struct":
		if !isHeap || heapKind != ObjTypeObject {
			return false
		}
		obj := (*ObjectObj)(unsafe.Pointer(v.AsHeapPtr()))
		if !t.accepts(obj.shape) {
			return false
		}
		ok, _ := t.typed(obj, false)
		return ok
	}
	return false
}

// checking is a value being told by what it holds against a type: one
// that holds itself is of the type if the rest of it is.
type checking struct {
	obj *ObjectObj
	typ *castType
}

// typed reports whether an object of one of the names of a struct type is
// of the type, with its type arguments (see the rules at the top of this
// file), and, when asked to explain, why it is not: "" when nothing more
// is to be said than that it is not.
func (t *castType) typed(obj *ObjectObj, explain bool) (bool, string) {
	if t.of == "" || obj.shape.of == t.of {
		return true, ""
	}
	if t.vm == nil {
		return false, ""
	}
	if obj.shape.of != "" && !obj.shape.variant && !t.loose {
		// A struct is of the type it carries, which is not this one
		return false, ""
	}

	fields, ok := t.heldBy(variantOf(obj.shape))
	if !ok {
		return false, "nothing says what it holds"
	}
	if len(fields) == 0 {
		return true, ""
	}
	key := checking{obj, t}
	if t.vm.checking[key] {
		return true, ""
	}
	if t.vm.checking == nil {
		t.vm.checking = make(map[checking]bool)
	}
	t.vm.checking[key] = true
	defer delete(t.vm.checking, key)
	for _, field := range fields {
		value, present := obj.Get(field.name)
		if !present {
			value = NewNull()
		}
		if !explain {
			if !field.typ.matches(value) {
				return false, ""
			}
		} else if why := field.typ.mismatch(value); why != "" {
			return false, fmt.Sprintf("%s: %s", t.fieldName(field.name), why)
		}
	}
	return true, ""
}

// variantOf is the name of the variant a value of an enum is, "" for a
// value of a struct.
func variantOf(shape *Shape) string {
	if !shape.variant {
		return ""
	}
	return shape.typeName[strings.LastIndexByte(shape.typeName, '.')+1:]
}

// declarationOf is the name of the struct or enum the values of a shape
// are of.
func declarationOf(shape *Shape) string {
	if !shape.variant {
		return shape.typeName
	}
	return shape.typeName[:max(strings.LastIndexByte(shape.typeName, '.'), 0)]
}

// accepts reports whether a struct type takes the values of a shape by
// their name: one of its names, or, of a type made of a code, any value
// of its declaration.
func (t *castType) accepts(shape *Shape) bool {
	if t.base != "" {
		return declarationOf(shape) == t.base
	}
	return t.names_(shape.typeName)
}

// heldBy is what a value of a generic struct type holds, of the variant
// named for an enum: its fields, or its values by place, with the types
// they have for the type arguments of its code. Only those whose types
// name a type parameter are there. It reports false when the program
// says nothing of the declaration. What is found is kept with the type.
func (t *castType) heldBy(variant string) ([]castField, bool) {
	vm := t.vm
	if vm == nil || vm.chunk == nil {
		return nil, false
	}
	if t.heldChunk != vm.chunk {
		t.held = make(map[string]heldFields)
		t.heldChunk = vm.chunk
	}
	if found, done := t.held[variant]; done {
		return found.fields, found.known
	}

	var found heldFields
	name, args := codeArgs(t.of)
	if decl := vm.chunk.Held[name]; decl != nil && len(args) == decl.Params {
		values, known := decl.Fields, !decl.Enum
		for _, v := range decl.Variants {
			if v.Name == variant {
				values, known = v.Values, true
			}
		}
		found.known = known
		for _, v := range values {
			found.fields = append(found.fields, castField{name: v.Name, typ: vm.codeCastOf(withArgs(v.Code, args), t.loose)})
		}
	}
	t.held[variant] = found
	return found.fields, found.known
}

// heldFields is what heldBy found for a type.
type heldFields struct {
	fields []castField
	known  bool
}

// codeArgs splits the code of a struct or an enum into its name and the
// codes of its type arguments.
func codeArgs(code string) (string, []string) {
	open := strings.IndexByte(code, '<')
	if open <= 0 || !strings.HasSuffix(code, ">") {
		return code, nil
	}
	return code[:open], splitCodes(code[open+1:len(code)-1], ',')
}

// withArgs is a code of what a generic type holds (see HeldDecl) with the
// codes of its type arguments for $0, $1 and so on.
func withArgs(held string, args []string) string {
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

// codeCast is the type a code stands for, as a cast descriptor would
// parse to (see types/reflect.go for codes): a struct or an enum as one
// accepting the values of its declaration, of the code when it has type
// arguments; a trait as what the program says its values are tested
// against. Each code is read once.
func (vm *VM) codeCast(code string) *castType {
	return vm.codeCastOf(code, false)
}

// codeCastOf is codeCast, or, when loose, the type whose structs tell a
// value by what it holds whatever type it carries: what a test reads
// from a value that carries no type arguments (see selfType).
func (vm *VM) codeCastOf(code string, loose bool) *castType {
	key := "#" + code
	if loose {
		key = "~" + code
	}
	if typ, cached := vm.castTypes[key]; cached {
		return typ
	}
	typ := vm.readCode(code, loose)
	typ.text = key
	vm.castTypes[key] = typ
	return typ
}

func (vm *VM) readCode(code string, loose bool) *castType {
	switch code {
	case "Int", "Float", "String", "Bool", "Null", "Any":
		return &castType{kind: strings.ToLower(code)}
	case "fn":
		return &castType{kind: "function"}
	}
	switch {
	case strings.HasPrefix(code, "fn("):
		// Of what a value holds, any function: a function records its
		// signature as a cast descriptor, not as a code. A type argument
		// carried is told by its code, compared whole
		return &castType{kind: "function"}
	case strings.HasPrefix(code, "?"):
		return &castType{kind: "optional", elem: vm.codeCastOf(code[1:], loose)}
	case strings.HasPrefix(code, "[") && strings.HasSuffix(code, "]"):
		return &castType{kind: "array", elem: vm.codeCastOf(code[1:len(code)-1], loose)}
	case strings.HasPrefix(code, "(") && strings.HasSuffix(code, ")"):
		typ := &castType{kind: "union"}
		for _, member := range splitCodes(code[1:len(code)-1], '|') {
			typ.params = append(typ.params, vm.codeCastOf(member, loose))
		}
		return typ
	case strings.HasPrefix(code, "trait:"):
		if vm.chunk != nil {
			// By the trait with its type arguments, else by its name
			trait := code[len("trait:"):]
			name, _ := codeArgs(trait)
			for _, key := range []string{trait, name} {
				if descriptor, ok := vm.chunk.Traits[key]; ok {
					if typ, err := vm.castTypeFor(descriptor); err == nil {
						return typ
					}
				}
			}
		}
		return &castType{kind: "struct", vm: vm}
	}
	name, args := codeArgs(code)
	typ := &castType{kind: "struct", base: name, vm: vm, loose: loose}
	if len(args) > 0 {
		typ.of = code
	}
	return typ
}

// naming is the member of a union, or of a union or an optional in it,
// that is the struct type accepting values of a shape: nil if there is
// none.
func (t *castType) naming(shape *Shape) *castType {
	switch t.kind {
	case "struct":
		if t.accepts(shape) {
			return t
		}
	case "optional":
		return t.elem.naming(shape)
	case "union":
		for _, member := range t.params {
			if found := member.naming(shape); found != nil {
				return found
			}
		}
	}
	return nil
}

// only is the member of a union, or of a union or an optional in it,
// that alone takes values of the kind of a value, whatever they hold:
// the struct type of its name, the one array type, the one function
// type. nil if there is none, or more than one.
func (t *castType) only(v Value) *castType {
	heapKind, isHeap := heapType(v)
	if !isHeap {
		return nil
	}
	if heapKind == ObjTypeObject {
		return t.naming((*ObjectObj)(unsafe.Pointer(v.AsHeapPtr())).shape)
	}
	var found *castType
	count := 0
	var visit func(*castType)
	visit = func(member *castType) {
		switch member.kind {
		case "optional":
			visit(member.elem)
		case "union":
			for _, inner := range member.params {
				visit(inner)
			}
		case "array":
			if heapKind == ObjTypeArray {
				found, count = member, count+1
			}
		case "fn":
			if heapKind == ObjTypeFunction || heapKind == ObjTypeExternFunction {
				found, count = member, count+1
			}
		}
	}
	visit(t)
	if count != 1 {
		return nil
	}
	return found
}

// names_ reports whether a struct type accepts values of the type named.
func (t *castType) names_(typeName string) bool {
	for _, name := range t.names {
		if name == typeName {
			return true
		}
	}
	return false
}

// mismatch explains why a value does not have the type, or returns "" if it
// does. A problem inside an array or struct is prefixed with where it is:
// "element 2: String is not an Int".
//
// The check follows the descriptor, which is a finite tree, so it ends even
// on a value that contains itself.
func (t *castType) mismatch(v Value) string {
	if t.matches(v) {
		return ""
	}
	heapKind, isHeap := heapType(v)

	ok := false
	switch t.kind {
	case "any":
		ok = true
	case "int":
		ok = v.IsInt()
	case "float":
		ok = v.IsNumber()
	case "bool":
		ok = v.IsBool()
	case "null":
		ok = v.IsNull()
	case "string":
		ok = isHeap && heapKind == ObjTypeString
	case "function":
		ok = isHeap && (heapKind == ObjTypeFunction || heapKind == ObjTypeExternFunction)

	case "fn":
		if !isHeap || (heapKind != ObjTypeFunction && heapKind != ObjTypeExternFunction) {
			break
		}
		return t.signatureMismatch(functionSignature(v))

	case "optional":
		if v.IsNull() {
			return ""
		}
		return t.elem.mismatch(v)

	case "union":
		// A value of one of the types, wrong inside, is told why: of the
		// variant of an enum it is, of the struct it is, of the one array
		// or function type there, however deep in unions and optionals
		if member := t.only(v); member != nil {
			return member.mismatch(v)
		}

	case "array":
		if !isHeap || heapKind != ObjTypeArray {
			break
		}
		arr := (*ArrayObj)(unsafe.Pointer(v.AsHeapPtr()))
		for i := 0; i < arr.Len(); i++ {
			if why := t.elem.mismatch(arr.Get(i)); why != "" {
				return fmt.Sprintf("element %d: %s", i, why)
			}
		}
		return ""

	case "struct":
		if !isHeap || heapKind != ObjTypeObject {
			break
		}
		obj := (*ObjectObj)(unsafe.Pointer(v.AsHeapPtr()))
		if !t.accepts(obj.shape) {
			break
		}
		if ok, why := t.typed(obj, true); ok || why != "" {
			return why
		}
	}

	if ok {
		return ""
	}
	return fmt.Sprintf("%s is not %s", typeName(v), withArticle(t.String()))
}

// functionSignature returns the recorded type of a function value, or "".
func functionSignature(v Value) string {
	ptr := unsafe.Pointer(v.AsHeapPtr())
	if (*ObjHeader)(ptr).Type == ObjTypeExternFunction {
		return (*ExternFunctionObj)(ptr).signature
	}
	return (*FunctionObj)(ptr).Proto().Signature
}

// signatureMismatch explains why a function with the given signature cannot
// be used as a function of type t, or returns "".
func (t *castType) signatureMismatch(signature string) string {
	if signature == "" {
		return "the function has no recorded type"
	}
	actual := t.signature(signature)
	if actual == nil {
		return "the function has no usable type"
	}
	if !actual.usableAs(t) {
		return fmt.Sprintf("it is a %s", actual)
	}
	return ""
}

// signatureFits reports whether a function with the given signature can
// be used as a function of type t, making nothing to say why not.
func (t *castType) signatureFits(signature string) bool {
	actual := t.signature(signature)
	return actual != nil && actual.usableAs(t)
}

// signature is the type a function records of itself, read: nil when it
// records none it can be used by. A function is asked many times, of few
// types: each is read once, by the machine or by the type asking.
func (t *castType) signature(signature string) *castType {
	if signature == "" {
		return nil
	}
	if t.vm != nil {
		actual, err := t.vm.castTypeFor(signature)
		if err != nil || actual.kind != "fn" {
			return nil
		}
		return actual
	}
	if t.signatures == nil {
		t.signatures = make(map[string]*castType)
	}
	actual, read := t.signatures[signature]
	if !read {
		actual, _ = parseCastType(signature)
		if actual != nil && actual.kind != "fn" {
			actual = nil
		}
		t.signatures[signature] = actual
	}
	return actual
}

// usableAs reports whether a function of type f can stand in for one of
// type want: it must accept what want's callers pass and return what they
// expect.
func (f *castType) usableAs(want *castType) bool {
	if len(f.params) != len(want.params) || f.variadic != want.variadic {
		return false
	}
	for i := range want.params {
		if !want.params[i].subtypeOf(f.params[i]) {
			return false
		}
	}
	return f.elem.subtypeOf(want.elem)
}

// subtypeOf reports whether every value of type t is also one of type u.
func (t *castType) subtypeOf(u *castType) bool {
	if u.kind == "any" {
		return true
	}
	if t.kind == "union" {
		for _, member := range t.params {
			if !member.subtypeOf(u) {
				return false
			}
		}
		return true
	}
	if u.kind == "union" {
		for _, member := range u.params {
			if t.subtypeOf(member) {
				return true
			}
		}
		return false
	}
	if u.kind == "optional" {
		switch t.kind {
		case "null":
			return true
		case "optional":
			return t.elem.subtypeOf(u.elem)
		}
		return t.subtypeOf(u.elem)
	}
	if t.kind != u.kind {
		return false
	}

	switch t.kind {
	case "array":
		return t.elem.subtypeOf(u.elem)
	case "fn":
		return t.usableAs(u)
	case "struct":
		if len(t.names) == 0 {
			return false
		}
		for _, name := range t.names {
			accepted := false
			for _, other := range u.names {
				accepted = accepted || name == other
			}
			if !accepted {
				return false
			}
		}
		// Field requirements only compare as a whole
		return len(u.fields) == 0 || t.text == u.text
	}
	return true // Same scalar kind
}

// withArticle prefixes a type name for a sentence: "an Int", "a String".
func withArticle(name string) string {
	if strings.HasPrefix(name, "a ") {
		return name
	}
	if strings.ContainsRune("AEIOU", rune(name[0])) {
		return "an " + name
	}
	return "a " + name
}

// cast implements __cast: it returns the value if it has the described
// type and an error saying why not otherwise.
func (vm *VM) cast(v Value, descriptor string) (Value, error) {
	typ, err := vm.castTypeFor(descriptor)
	if err != nil {
		return NewNull(), err
	}
	return vm.castTo(v, typ)
}

// selfType is the type of a test written in a method compiled for any
// type of a generic struct or enum, for the value it is called on: the
// descriptor is "#", the names of the type parameters of the impl, "="
// and the code of the type with $0, $1 for them ("#T=[$0]"), which the
// type arguments the value carries say. Of a value that carries none,
// made of data (the fields of a flow, what a step returned), what T is
// is not known: T reads as Any, and a struct the type names is told by
// what it holds, whatever type it carries, so a Box<Int> is a Box<T>.
func (vm *VM) selfType(descriptor string, self Value) (*castType, error) {
	_, code, ok := strings.Cut(strings.TrimPrefix(descriptor, "#"), "=")
	if !ok || !strings.HasPrefix(descriptor, "#") {
		return nil, fmt.Errorf("invalid cast descriptor %q", descriptor)
	}
	var args []string
	if obj := objectOf(self); obj != nil {
		_, args = codeArgs(obj.shape.of)
	}
	return vm.codeCastOf(withArgs(code, args), len(args) == 0), nil
}

// carry makes a value of a generic struct, made in a method compiled for
// any type, carry the type it is of: the descriptor is as selfType reads
// it, of the type made. Of a self that carries no type arguments, the
// value carries none either. A type nested deeper than maxCarriedDepth
// stops the program: answering for it as for a type unknown would answer
// wrong.
func (vm *VM) carry(v Value, descriptor string, self Value) error {
	obj, owner := objectOf(v), objectOf(self)
	if obj == nil || owner == nil || owner.shape.of == "" {
		return nil
	}
	_, code, ok := strings.Cut(descriptor, "=")
	if !ok {
		return nil
	}
	_, args := codeArgs(owner.shape.of)
	made := withArgs(code, args)
	if codeDepth(made) > maxCarriedDepth {
		name, _ := codeArgs(made)
		return fmt.Errorf("a %s whose type arguments are nested more than %d deep: a program that makes a value of a larger type from each one before makes types without end", written(name), maxCarriedDepth)
	}
	vm.stamp(obj, made)
	return nil
}

// maxCarriedDepth is how deep the type arguments of a type a value is
// given while the program runs (see carry) may be nested. Every type a
// value carries is kept by the machine for as long as it runs, each by
// its code, which grows with the depth.
const maxCarriedDepth = 64

// codeDepth is how deep the type arguments of a code are nested.
func codeDepth(code string) int {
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

// stamp makes an object carry the type of a code, the fields it has kept
// as they are.
func (vm *VM) stamp(obj *ObjectObj, of string) {
	shape := vm.heap.RootShapeOf(obj.shape.typeName, obj.shape.variant, of)
	for _, key := range obj.shape.keys {
		shape = shape.with(key)
	}
	obj.shape = shape
}

// castTo is cast, of a type already read.
func (vm *VM) castTo(v Value, typ *castType) (Value, error) {
	why := typ.mismatch(v)
	if why == "" {
		return v, nil
	}

	// When the reason says more than "X is not a T" (which part of the
	// value did not fit, or what the function's type is), add it
	if why != fmt.Sprintf("%s is not %s", typeName(v), withArticle(typ.String())) {
		return NewNull(), fmt.Errorf("cannot cast %s to %s: %s", typeName(v), typ, why)
	}
	return NewNull(), fmt.Errorf("cannot cast %s to %s", typeName(v), typ)
}

// castTypeFor returns the parsed form of a descriptor, parsing each
// distinct descriptor once.
func (vm *VM) castTypeFor(descriptor string) (*castType, error) {
	if typ, cached := vm.castTypes[descriptor]; cached {
		return typ, nil
	}
	typ, err := parseCastType(descriptor)
	if err != nil {
		return nil, err
	}
	typ.bind(vm)
	vm.castTypes[descriptor] = typ
	return typ, nil
}

// bind tells the struct types of a descriptor where the declarations of
// the types are found.
func (t *castType) bind(vm *VM) {
	if t == nil {
		return
	}
	t.vm = vm
	t.elem.bind(vm)
	for _, param := range t.params {
		param.bind(vm)
	}
	for _, field := range t.fields {
		field.typ.bind(vm)
	}
}
