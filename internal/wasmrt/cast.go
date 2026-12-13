package wasmrt

import (
	"fmt"
	"strings"

	"github.com/qoqiflow/qoqi/internal/codes"
)

// Casts and tests of types the runtime leaves to the host: those of
// functions, those of generic types, whose values carry their type
// arguments or are told by what they hold, and the messages of the casts
// that fail. The rules are the VM's (internal/vm/cast.go): a descriptor
// is parsed once, and asked of the values themselves, in the program's
// memory.

// castType is a parsed cast descriptor.
type castType struct {
	kind   string      // "int", ..., "any", "function", "array", "optional", "union", "struct", "fn", "void"
	text   string      // the descriptor this was parsed from
	elem   *castType   // array elements, the value of an optional, or what a fn returns
	names  []string    // struct: the accepted struct names
	fields []castField // struct: its fields, in the type of a function
	of     string      // struct: the code of the type, of a generic one

	// struct, made of a code (see caster.codeOf): the struct or enum
	// whose values it accepts, and whether a value carrying its type is
	// told by what it holds, as one carrying none is
	base  string
	loose bool

	// struct: what the values of of hold, by variant (see heldBy)
	held map[string]heldFields

	params   []*castType // fn: parameter types; union: its members
	variadic bool        // fn: the last parameter takes any number of arguments

	c *caster
}

type castField struct {
	name string
	typ  *castType
}

type heldFields struct {
	fields []castField
	known  bool
}

// caster reads descriptors and codes for a machine, each once.
type caster struct {
	m        *Machine
	types    map[string]*castType
	checking map[checkKey]bool
}

type checkKey struct {
	at  uint32
	typ *castType
}

func (m *Machine) caster() *caster {
	if m.casts == nil {
		m.casts = &caster{m: m, types: map[string]*castType{}}
	}
	return m.casts
}

// typeFor is the parsed form of a descriptor.
func (c *caster) typeFor(descriptor string) (*castType, error) {
	if t, ok := c.types[descriptor]; ok {
		return t, nil
	}
	t, rest, err := c.parse(descriptor)
	if err != nil {
		return nil, err
	}
	if rest != "" {
		return nil, fmt.Errorf("invalid cast descriptor %q", descriptor)
	}
	c.types[descriptor] = t
	return t, nil
}

func (c *caster) parse(s string) (*castType, string, error) {
	t, rest, err := c.parseNode(s)
	if err == nil {
		t.text = s[:len(s)-len(rest)]
		t.c = c
	}
	return t, rest, err
}

func (c *caster) parseNode(s string) (*castType, string, error) {
	invalid := func() (*castType, string, error) {
		return nil, "", fmt.Errorf("invalid cast descriptor near %q", s)
	}
	switch {
	case strings.HasPrefix(s, "?"):
		elem, rest, err := c.parse(s[1:])
		if err != nil {
			return nil, "", err
		}
		return &castType{kind: "optional", elem: elem}, rest, nil
	case strings.HasPrefix(s, "["):
		elem, rest, err := c.parse(s[1:])
		if err != nil {
			return nil, "", err
		}
		if !strings.HasPrefix(rest, "]") {
			return invalid()
		}
		return &castType{kind: "array", elem: elem}, rest[1:], nil
	case strings.HasPrefix(s, "{"):
		return c.parseStruct(s[1:])
	case strings.HasPrefix(s, "<"):
		t := &castType{kind: "union"}
		rest := s[1:]
		for {
			member, after, err := c.parse(rest)
			if err != nil {
				return nil, "", err
			}
			t.params = append(t.params, member)
			switch {
			case strings.HasPrefix(after, "|"):
				rest = after[1:]
			case strings.HasPrefix(after, ">"):
				return t, after[1:], nil
			default:
				return invalid()
			}
		}
	case strings.HasPrefix(s, "fn("):
		return c.parseFn(s[3:])
	}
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

func (c *caster) parseFn(s string) (*castType, string, error) {
	t := &castType{kind: "fn"}
	invalid := fmt.Errorf("invalid cast descriptor near %q", s)
	for !strings.HasPrefix(s, ")") {
		if strings.HasPrefix(s, "...") {
			t.variadic = true
			s = s[3:]
		}
		param, rest, err := c.parse(s)
		if err != nil {
			return nil, "", err
		}
		t.params = append(t.params, param)
		switch {
		case strings.HasPrefix(rest, ",") && !t.variadic && !strings.HasPrefix(rest, ",)"):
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
	ret, rest, err := c.parse(s[3:])
	if err != nil {
		return nil, "", err
	}
	t.elem = ret
	return t, rest, nil
}

func (c *caster) parseStruct(s string) (*castType, string, error) {
	t := &castType{kind: "struct"}
	end := strings.IndexAny(s, ":}#")
	if end < 0 {
		return nil, "", fmt.Errorf("invalid cast descriptor near %q", s)
	}
	if end > 0 {
		t.names = strings.Split(s[:end], "|")
	}
	if s[end] == '#' {
		closing := strings.IndexByte(s, '}')
		if closing < 0 || closing == end+1 || end == 0 {
			return nil, "", fmt.Errorf("invalid cast descriptor near %q", s)
		}
		t.of = s[end+1 : closing]
		return t, s[closing+1:], nil
	}
	if s[end] == '}' {
		return t, s[end+1:], nil
	}
	rest := s[end+1:]
	for {
		eq := strings.Index(rest, "=")
		if eq <= 0 {
			return nil, "", fmt.Errorf("invalid cast descriptor near %q", rest)
		}
		fieldType, after, err := c.parse(rest[eq+1:])
		if err != nil {
			return nil, "", err
		}
		t.fields = append(t.fields, castField{name: rest[:eq], typ: fieldType})
		switch {
		case strings.HasPrefix(after, ","):
			rest = after[1:]
		case strings.HasPrefix(after, "}"):
			return t, after[1:], nil
		default:
			return nil, "", fmt.Errorf("invalid cast descriptor near %q", after)
		}
	}
}

// String renders the type the way it is written in source.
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
			return codes.Written(t.of)
		}
		if t.base != "" {
			return codes.Written(t.base)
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

func (t *castType) tuple() string {
	if len(t.names) != 1 || !strings.HasPrefix(t.names[0], codes.TuplePrefix) {
		return ""
	}
	items := make([]string, len(t.fields))
	for i, field := range t.fields {
		items[i] = field.typ.String()
	}
	return "(" + strings.Join(items, ", ") + ")"
}

func (t *castType) fieldName(name string) string {
	if name != "" && name[0] >= '0' && name[0] <= '9' {
		if strings.HasPrefix(t.of, codes.TuplePrefix) {
			return "item " + name
		}
		return "value " + name
	}
	return "field '" + name + "'"
}

func (c *caster) isFunc(v uint64) bool {
	k, ok := c.m.heapKind(v)
	return ok && k == tFunc
}

// matches reports whether a value has the type.
func (t *castType) matches(v uint64) bool {
	m := t.c.m
	k, heap := m.heapKind(v)
	switch t.kind {
	case "any":
		return true
	case "int":
		return isInt(v)
	case "float":
		return isFloat(v)
	case "bool":
		return isBool(v)
	case "null":
		return isNull(v)
	case "string":
		return heap && k == tString
	case "function":
		return heap && k == tFunc
	case "fn":
		return heap && k == tFunc && t.signatureFits(m.funcSignature(v))
	case "optional":
		return isNull(v) || t.elem.matches(v)
	case "union":
		for _, member := range t.params {
			if member.matches(v) {
				return true
			}
		}
		return false
	case "array":
		if !heap || k != tArray {
			return false
		}
		for _, item := range m.arrayItems(v) {
			if !t.elem.matches(item) {
				return false
			}
		}
		return true
	case "struct":
		o, ok := m.typed(v)
		if !ok || !t.accepts(o) {
			return false
		}
		ok, _ = t.typedBy(o, false)
		return ok
	}
	return false
}

// typedBy reports whether an object of one of the names of a struct type
// is of the type with its type arguments, and, when asked to explain,
// why it is not.
func (t *castType) typedBy(o object, explain bool) (bool, string) {
	m := t.c.m
	carried := m.objOf(o)
	if t.of == "" || carried == t.of {
		return true, ""
	}
	if carried != "" && !m.objVariant(o) && !t.loose {
		// A struct is of the type it carries, which is not this one
		return false, ""
	}
	fields, ok := t.heldBy(variantOf(m.objTypeName(o), m.objVariant(o)))
	if !ok {
		return false, "nothing says what it holds"
	}
	if len(fields) == 0 {
		return true, ""
	}
	c := t.c
	key := checkKey{o.at, t}
	if c.checking[key] {
		return true, ""
	}
	if c.checking == nil {
		c.checking = map[checkKey]bool{}
	}
	c.checking[key] = true
	defer delete(c.checking, key)
	for _, field := range fields {
		value, _ := m.objGet(o, field.name)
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

func variantOf(typeName string, variant bool) string {
	if !variant {
		return ""
	}
	return typeName[strings.LastIndexByte(typeName, '.')+1:]
}

func declarationOf(typeName string, variant bool) string {
	if !variant {
		return typeName
	}
	return typeName[:max(strings.LastIndexByte(typeName, '.'), 0)]
}

func (t *castType) accepts(o object) bool {
	m := t.c.m
	if t.base != "" {
		return declarationOf(m.objTypeName(o), m.objVariant(o)) == t.base
	}
	return t.named(m.objTypeName(o))
}

func (t *castType) named(typeName string) bool {
	for _, name := range t.names {
		if name == typeName {
			return true
		}
	}
	return false
}

// heldBy is what a value of a generic struct type holds, of the variant
// named for an enum, with the types its type arguments give.
func (t *castType) heldBy(variant string) ([]castField, bool) {
	if found, done := t.held[variant]; done {
		return found.fields, found.known
	}
	if t.held == nil {
		t.held = map[string]heldFields{}
	}
	var found heldFields
	name, args := codes.Args(t.of)
	if decl := t.c.m.res.Held[name]; decl != nil && len(args) == decl.Params {
		values, known := decl.Fields, !decl.Enum
		for _, v := range decl.Variants {
			if v.Name == variant {
				values, known = v.Values, true
			}
		}
		found.known = known
		for _, v := range values {
			found.fields = append(found.fields, castField{name: v.Name, typ: t.c.codeOf(codes.WithArgs(v.Code, args), t.loose)})
		}
	}
	t.held[variant] = found
	return found.fields, found.known
}

// codeOf is the type a code stands for, as a descriptor would parse to;
// loose, the type whose structs tell a value by what it holds whatever
// type it carries.
func (c *caster) codeOf(code string, loose bool) *castType {
	key := "#" + code
	if loose {
		key = "~" + code
	}
	if t, ok := c.types[key]; ok {
		return t
	}
	t := c.readCode(code, loose)
	t.text, t.c = key, c
	c.types[key] = t
	return t
}

func (c *caster) readCode(code string, loose bool) *castType {
	switch code {
	case "Int", "Float", "String", "Bool", "Null", "Any":
		return &castType{kind: strings.ToLower(code)}
	case "fn":
		return &castType{kind: "function"}
	}
	switch {
	case strings.HasPrefix(code, "fn("):
		return &castType{kind: "function"}
	case strings.HasPrefix(code, "?"):
		return &castType{kind: "optional", elem: c.codeOf(code[1:], loose)}
	case strings.HasPrefix(code, "[") && strings.HasSuffix(code, "]"):
		return &castType{kind: "array", elem: c.codeOf(code[1:len(code)-1], loose)}
	case strings.HasPrefix(code, "(") && strings.HasSuffix(code, ")"):
		t := &castType{kind: "union"}
		for _, member := range codes.Split(code[1:len(code)-1], '|') {
			t.params = append(t.params, c.codeOf(member, loose))
		}
		return t
	case strings.HasPrefix(code, "trait:"):
		trait := code[len("trait:"):]
		name, _ := codes.Args(trait)
		for _, key := range []string{trait, name} {
			if descriptor, ok := c.m.res.Traits[key]; ok {
				if t, err := c.typeFor(descriptor); err == nil {
					return t
				}
			}
		}
		return &castType{kind: "struct"}
	}
	name, args := codes.Args(code)
	t := &castType{kind: "struct", base: name, loose: loose}
	if len(args) > 0 {
		t.of = code
	}
	return t
}

// naming is the member of a union, or of a union or an optional in it,
// that is the struct type accepting an object: nil if there is none.
func (t *castType) naming(o object) *castType {
	switch t.kind {
	case "struct":
		if t.accepts(o) {
			return t
		}
	case "optional":
		return t.elem.naming(o)
	case "union":
		for _, member := range t.params {
			if found := member.naming(o); found != nil {
				return found
			}
		}
	}
	return nil
}

// only is the member of a union that alone takes values of the kind of a
// value, whatever they hold; nil if there is none, or more than one.
func (t *castType) only(v uint64) *castType {
	m := t.c.m
	k, heap := m.heapKind(v)
	if !heap {
		return nil
	}
	if k == tObject {
		o, ok := m.typed(v)
		if !ok {
			return nil
		}
		return t.naming(o)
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
			if k == tArray {
				found, count = member, count+1
			}
		case "fn":
			if k == tFunc {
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

// mismatch explains why a value does not have the type, or returns "".
func (t *castType) mismatch(v uint64) string {
	if t.matches(v) {
		return ""
	}
	m := t.c.m
	k, heap := m.heapKind(v)
	ok := false
	switch t.kind {
	case "any":
		ok = true
	case "int":
		ok = isInt(v)
	case "float":
		ok = isFloat(v)
	case "bool":
		ok = isBool(v)
	case "null":
		ok = isNull(v)
	case "string":
		ok = heap && k == tString
	case "function":
		ok = heap && k == tFunc
	case "fn":
		if !heap || k != tFunc {
			break
		}
		return t.signatureMismatch(m.funcSignature(v))
	case "optional":
		if isNull(v) {
			return ""
		}
		return t.elem.mismatch(v)
	case "union":
		if member := t.only(v); member != nil {
			return member.mismatch(v)
		}
	case "array":
		if !heap || k != tArray {
			break
		}
		for i, item := range m.arrayItems(v) {
			if why := t.elem.mismatch(item); why != "" {
				return fmt.Sprintf("element %d: %s", i, why)
			}
		}
		return ""
	case "struct":
		o, isObj := m.typed(v)
		if !isObj || !t.accepts(o) {
			break
		}
		if ok, why := t.typedBy(o, true); ok || why != "" {
			return why
		}
	}
	if ok {
		return ""
	}
	return fmt.Sprintf("%s is not %s", m.valueTypeName(v), withArticle(t.String()))
}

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

func (t *castType) signatureFits(signature string) bool {
	actual := t.signature(signature)
	return actual != nil && actual.usableAs(t)
}

func (t *castType) signature(signature string) *castType {
	if signature == "" {
		return nil
	}
	actual, err := t.c.typeFor(signature)
	if err != nil || actual.kind != "fn" {
		return nil
	}
	return actual
}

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
			if !u.named(name) {
				return false
			}
		}
		return len(u.fields) == 0 || t.text == u.text
	}
	return true
}

func withArticle(name string) string {
	if strings.HasPrefix(name, "a ") {
		return name
	}
	if strings.ContainsRune("AEIOU", rune(name[0])) {
		return "an " + name
	}
	return "a " + name
}

// selfType is the type of a test written in a method compiled for any
// type of a generic struct or enum, for the value it is called on (see
// internal/vm/cast.go).
func (c *caster) selfType(descriptor string, self uint64) (*castType, error) {
	_, code, ok := strings.Cut(strings.TrimPrefix(descriptor, "#"), "=")
	if !ok || !strings.HasPrefix(descriptor, "#") {
		return nil, fmt.Errorf("invalid cast descriptor %q", descriptor)
	}
	var args []string
	if o, ok := c.m.typed(self); ok {
		_, args = codes.Args(c.m.objOf(o))
	}
	return c.codeOf(codes.WithArgs(code, args), len(args) == 0), nil
}

// castTo is a cast: nil when the value has the type, why not otherwise.
func (c *caster) castTo(v uint64, t *castType) error {
	why := t.mismatch(v)
	if why == "" {
		return nil
	}
	name := c.m.valueTypeName(v)
	if why != fmt.Sprintf("%s is not %s", name, withArticle(t.String())) {
		return fmt.Errorf("cannot cast %s to %s: %s", name, t, why)
	}
	return fmt.Errorf("cannot cast %s to %s", name, t)
}

// maxCarriedDepth is how deep the type arguments of a type a value is
// given while the program runs may be nested (see carry).
const maxCarriedDepth = 64

// carry makes a value of a generic struct, made in a method compiled for
// any type, carry the type it is of, read from the type arguments self
// carries; of a self that carries none, the value carries none either.
func (c *caster) carry(v uint64, descriptor string, self uint64) error {
	m := c.m
	o, ok := m.typed(v)
	owner, ownerOK := m.typed(self)
	if !ok || !ownerOK || m.objOf(owner) == "" {
		return nil
	}
	_, code, ok := strings.Cut(descriptor, "=")
	if !ok {
		return nil
	}
	_, args := codes.Args(m.objOf(owner))
	made := codes.WithArgs(code, args)
	if codes.Depth(made) > maxCarriedDepth {
		name, _ := codes.Args(made)
		return fmt.Errorf("a %s whose type arguments are nested more than %d deep: a program that makes a value of a larger type from each one before makes types without end", codes.Written(name), maxCarriedDepth)
	}
	m.stamp(o, made)
	return nil
}

// stamp makes an object carry the type of a code.
func (m *Machine) stamp(o object, of string) {
	m.rtCall("rt_inhibit", 1)
	defer m.rtCall("rt_inhibit", 0)
	m.rtCall("rt_stamp", kindHeap|uint64(o.at), m.newString(of), m.newString(codes.Written(of)))
}
