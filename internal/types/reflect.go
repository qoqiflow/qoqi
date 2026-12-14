package types

import (
	"sort"
	"strconv"
	"strings"

	"github.com/qoqiflow/qoqi/internal/ast"
	"github.com/qoqiflow/qoqi/internal/resolve"
)

// A type as a value.
//
// A call of an extern function with type parameters, `codeOf<T>()`, is
// given what each type parameter stands for as a text, before its
// arguments: the code of the type. Once generic functions are copied for
// their types every such call names concrete types, and the runtime has
// them as values (see std.reflect).
//
// The code of a type is written:
//
//	Int, Float, String, Bool, Null, Any     the types built in
//	[Int]                                   an array
//	?String                                 an optional value
//	(Int|String)                            any other union, its members
//	                                        in the order of their codes,
//	                                        Null last
//	fn(Int,String):Bool                     a function, of what it takes
//	                                        and returns (Null for nothing),
//	                                        ...Int for a variadic one
//	fn                                      a function of a type unknown
//	trait:std.ops.Show, trait:Conv<Int>     a value known by its trait,
//	                                        with its type arguments
//	Point, std.dict.Dict<Int>               a struct or an enum, with its type arguments
//
// The structs and enums a code names, and the ones their fields and
// variants name in turn, are declared to the runtime: Info.Declared.
//
// The same code is what a value of a generic struct or enum carries of
// its type when the program runs (see vm.Shape): Box<Int>. A test of a
// value against such a type compares codes. What the declaration holds is
// told too, written with $0, $1 for its type parameters, by which the
// runtime tells a value that carries no type arguments by what it holds
// (see hold).

// ReflectPrefix starts the names of the functions the compiler writes for
// the types the runtime is told of: their default values, annotations and
// methods (see compiler/reflect.go). std.reflect calls them.
const ReflectPrefix = "__reflect."

// NeedsStruct is the annotation a function of the runtime is declared with
// to say what it needs the compiler to give the program (std.reflect.Need).
const NeedsStruct = "std.reflect.Needs"

// The needs it may say.
const (
	NeedMethods     = "Methods"
	NeedEveryType   = "EveryType"
	NeedDefaults    = "Defaults"
	NeedAnnotations = "Annotations"
	NeedCallers     = "Callers"
	NeedReaders     = "Readers"
)

// Decoding is the trait of a type that reads itself from JSON, and the
// static fn it asks for: what a reader of the type calls (NeedReaders).
const (
	Decoding     = "std.json.Decode"
	DecodingFn   = "fromJson"
	DecodingFrom = "std.json.Json"
)

// NeedsOf reads what a function says it needs with @Needs, by the name of
// the variant: Methods for @Needs { what: Need.Methods }. Only the standard
// library declares functions of the runtime: of another, nothing.
func NeedsOf(fn *ast.FnDecl) map[string]bool {
	if fn == nil || !fn.Extern || !ast.InLibrary(fn.Module) {
		return nil
	}
	var needs map[string]bool
	for _, annotation := range fn.Annotations {
		literal, ok := annotation.(*ast.StructInitExpr)
		if !ok || literal.Name != NeedsStruct {
			continue
		}
		var need string
		switch what := literal.Fields["what"].(type) {
		case *ast.MemberExpr:
			need = what.Name
		case *ast.Ident:
			need = shortName(what.Name)
		case *ast.VariantExpr:
			need = what.Variant
		}
		if need != "" {
			if needs == nil {
				needs = map[string]bool{}
			}
			needs[need] = true
		}
	}
	return needs
}

// ErrGenericExtern is a generic extern function used without being
// called, or called without its types known.
const ErrGenericExtern = "E2049"

// ErrEndlessTypes is a type whose fields name ever larger types of the
// one declaration: struct Nest<T> { inner: Nest<[T]>?; }. The runtime
// would be told of them forever.
const ErrEndlessTypes = "E3002"

// endlessDepth is how many types of the one declaration, each inside the
// one before, are told before they are taken to go on forever.
const endlessDepth = 16

// Declared is what the runtime is told of a struct or an enum.
type Declared struct {
	Code   string
	Name   string   // The struct or the enum, without type arguments
	Args   []string // The codes of its type arguments
	Enum   bool
	Module string

	Annotations []ast.Expr
	Fields      []DeclaredField
	Variants    []DeclaredVariant

	// Its methods and the traits it implements, when the program asks
	// for them (Reflection.Methods)
	Methods []DeclaredMethod
	Traits  []string

	// What the type parameters of the declaration stand for here, to
	// write the default values of its fields for these types
	Subst map[string]*ast.Type
	// The type, written, and whether a value can be tested against it
	Self     *ast.Type
	Testable bool
}

// DeclaredField is a field of a struct, with the code of its type for
// the type arguments of the struct.
type DeclaredField struct {
	Name        string
	Code        string
	Private     bool
	Default     ast.Expr // nil if the field has none
	Annotations []ast.Expr
}

// DeclaredMethod is a method of a struct or an enum, or a function of its
// type (static), with the codes of its parameters and of what it returns
// for the type arguments of the type.
type DeclaredMethod struct {
	Name    string
	Params  []DeclaredParam
	Returns string
	Static  bool
	Public  bool   // pub, or of a trait
	Generic bool   // with type parameters of its own: nothing says them
	Trait   string // The trait it is of, "" for one of the type's own

	Decl   *ast.FnDecl
	Callee string // A function of the type: the name it is called by
	// What the type parameters of its impl stand for here, written
	Subst    map[string]*ast.Type
	TypeArgs []*ast.Type // For a function of the type, those it is called with
}

// DeclaredParam is a parameter of a method.
type DeclaredParam struct {
	Name string
	Code string
	// Whether a value can be tested against its type when the program
	// runs, with `is`
	Testable bool
}

// Reflection is what a program asks of its types beyond what they are
// made of, which costs it more: what the runtime is told, and what the
// compiler writes for it (see compiler/reflect.go).
type Reflection struct {
	// The methods of the types told, and the traits they implement:
	// reflect.Type.methods(), traits()
	Methods bool
	// Every struct and enum of the program, the generic ones for any type
	// arguments: reflect.typeOfValue(value) names the type of any value
	AllTypes bool
}

// Reflect says what the program is known to ask of its types: the checker
// tells the runtime that too.
func (c *Checker) Reflect(r Reflection) {
	c.reflection = r
}

// declareAll tells the runtime of every struct and enum of the program:
// a generic one for any type arguments, Box<Any>, which is what a value of
// it is known as when nothing says more.
func (c *Checker) declareAll() {
	var names []string
	for name := range c.structs {
		names = append(names, name)
	}
	for name := range c.enums {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		var params []string
		if decl := c.structs[name]; decl != nil {
			params = decl.TypeParams
		} else {
			params = c.enums[name].TypeParams
		}
		t := &StructType{Name: name, BaseName: name}
		for range params {
			t.TypeArgs = append(t.TypeArgs, Any)
		}
		c.declare(t, true, nil)
	}
}

// methodsOf finds the methods of a struct or an enum, and the functions of
// its type, for its type arguments; and the traits it implements.
func (c *Checker) methodsOf(t *StructType, params []string) ([]DeclaredMethod, []string, []Type) {
	var methods []DeclaredMethod
	var traits []string
	var named []Type
	describe := func(fn *ast.FnDecl, outer []string, m DeclaredMethod) {
		own := make(map[string]Type)
		m.Subst = make(map[string]*ast.Type)
		for i, param := range outer {
			if i < len(t.TypeArgs) {
				own[param] = t.TypeArgs[i]
				m.Subst[param] = TypeToAST(t.TypeArgs[i], ast.BaseNode{})
				if m.Static {
					m.TypeArgs = append(m.TypeArgs, m.Subst[param])
				}
			}
		}
		for _, param := range fn.TypeParams {
			if _, said := own[param]; !said {
				own[param] = NewTypeParam(param)
				m.Generic = true
			}
		}
		restore := c.bind(own)
		for _, param := range fn.Params {
			typ := c.resolveType(param.Type)
			_, testable := c.castDescriptor(typ)
			m.Params = append(m.Params, DeclaredParam{Name: param.Name, Code: TypeCode(typ), Testable: testable})
			if !m.Generic {
				named = append(named, typ)
			}
		}
		m.Returns = "Null"
		if fn.ReturnType != nil {
			typ := c.resolveType(fn.ReturnType)
			m.Returns = TypeCode(typ)
			if !m.Generic {
				named = append(named, typ)
			}
		}
		restore()
		m.Decl = fn
		methods = append(methods, m)
	}
	for _, decl := range c.prog.Decls {
		switch d := decl.(type) {
		case *ast.ImplDecl:
			if d.StructName != t.Name {
				continue
			}
			if d.TraitName != "" {
				traits = append(traits, d.TraitName)
			}
			for _, method := range d.Methods {
				if method.CopyOf != "" || method.Hidden {
					continue // Made by the compiler: for some types, to show it
				}
				describe(method, d.TypeParams, DeclaredMethod{
					Name:   method.Name,
					Public: method.Pub || d.TraitName != "",
					Trait:  d.TraitName,
				})
			}
		case *ast.FnDecl:
			if d.StaticOf != t.Name || d.CopyOf != "" {
				continue // Not a function of this type's own
			}
			name := strings.TrimPrefix(d.Name, ast.StaticName(t.Name, ""))
			describe(d, d.TypeParams[:min(len(d.TypeParams), len(params))], DeclaredMethod{
				Name:   name,
				Static: true,
				Public: d.Pub,
				Callee: d.Name,
			})
		}
	}
	// Those of its traits after its own, each in the order they are
	// written: a function of the type is declared apart from the methods
	// The files in the order their methods are found, those of each file
	// in the order they are written
	files := map[string]int{}
	for _, m := range methods {
		if _, seen := files[m.Decl.Position().File]; !seen {
			files[m.Decl.Position().File] = len(files)
		}
	}
	sort.SliceStable(methods, func(i, j int) bool {
		a, b := methods[i], methods[j]
		if (a.Trait == "") != (b.Trait == "") {
			return a.Trait == ""
		}
		pa, pb := a.Decl.Position(), b.Decl.Position()
		if pa.File != pb.File {
			return files[pa.File] < files[pb.File]
		}
		return pa.Line < pb.Line || pa.Line == pb.Line && pa.Col < pb.Col
	})
	return methods, traits, named
}

type DeclaredVariant struct {
	Name   string
	Values []string
}

// TypeCode returns the code of a type.
func (c *Checker) TypeCode(t Type) string {
	return TypeCode(t)
}

// TypeCode returns the code of a type.
func TypeCode(t Type) string {
	return codeWith(t, nil)
}

// codeWith is the code of a type in which the type parameters named are
// written $0, $1 and so on, by their place (see Held).
func codeWith(t Type, params []string) string {
	switch t := t.(type) {
	case *TypeParam:
		for i, param := range params {
			if param == t.Name {
				return "$" + strconv.Itoa(i)
			}
		}
	case *PrimitiveType:
		switch t.Name {
		case PrimitiveInt:
			return "Int"
		case PrimitiveFloat:
			return "Float"
		case PrimitiveBool:
			return "Bool"
		case PrimitiveString:
			return "String"
		case PrimitiveNull, PrimitiveVoid:
			return "Null"
		}
	case *ArrayType:
		return "[" + codeWith(t.ElementType, params) + "]"
	case *FunctionType:
		takes := make([]string, len(t.Params))
		for i, param := range t.Params {
			takes[i] = codeWith(param, params)
		}
		if t.IsVariadic && len(takes) > 0 {
			takes[len(takes)-1] = "..." + takes[len(takes)-1]
		}
		returns := "Null"
		if t.ReturnType != nil {
			returns = codeWith(t.ReturnType, params)
		}
		return "fn(" + strings.Join(takes, ",") + "):" + returns
	case *BehaviorType:
		if len(t.TypeArgs) == 0 {
			return "trait:" + t.Name
		}
		args := make([]string, len(t.TypeArgs))
		for i, arg := range t.TypeArgs {
			args[i] = codeWith(arg, params)
		}
		return "trait:" + t.Name + "<" + strings.Join(args, ",") + ">"
	case *StructType:
		if len(t.TypeArgs) == 0 {
			return t.Name
		}
		args := make([]string, len(t.TypeArgs))
		for i, arg := range t.TypeArgs {
			args[i] = codeWith(arg, params)
		}
		return t.Name + "<" + strings.Join(args, ",") + ">"
	case *UnionType:
		if value := withoutNull(t); hasNull(t) && value != nil {
			if _, nested := value.(*UnionType); !nested {
				return "?" + codeWith(value, params)
			}
		}
		// In one order whatever the order written, so that a type has
		// one code: Int | String and String | Int are one type. Null
		// comes last, as it is written
		members := make([]string, len(t.Types))
		for i, member := range t.Types {
			members[i] = codeWith(member, params)
		}
		sort.Slice(members, func(i, j int) bool {
			if (members[i] == "Null") != (members[j] == "Null") {
				return members[j] == "Null"
			}
			return members[i] < members[j]
		})
		return "(" + strings.Join(members, "|") + ")"
	}
	return "Any"
}

// concrete reports whether a type names no type parameter: whether it is
// known what it is when the program runs.
func concrete(t Type) bool {
	switch t := t.(type) {
	case *TypeParam:
		return false
	case *ArrayType:
		return concrete(t.ElementType)
	case *StructType:
		for _, arg := range t.TypeArgs {
			if !concrete(arg) {
				return false
			}
		}
		return len(t.TypeParams) == 0
	case *UnionType:
		for _, member := range t.Types {
			if !concrete(member) {
				return false
			}
		}
	}
	return true
}

// Carried returns the code a value of a type carries when the program
// runs, or "": only a value of a generic struct or enum whose type
// arguments are all known carries one.
func Carried(t Type) string {
	st, ok := t.(*StructType)
	if !ok || len(st.TypeArgs) == 0 || !known(st) {
		return ""
	}
	return TypeCode(st)
}

// known reports whether a type is known in full where it is written: it
// names no type parameter, and nothing the checker could not work out.
func known(t Type) bool {
	switch t := t.(type) {
	case nil:
		return false
	case *PrimitiveType:
		return t.Name != PrimitiveUnknown
	case *TypeParam:
		return false
	case *ArrayType:
		return known(t.ElementType)
	case *StructType:
		for _, arg := range t.TypeArgs {
			if !known(arg) {
				return false
			}
		}
		return len(t.TypeParams) == 0
	case *BehaviorType:
		for _, arg := range t.TypeArgs {
			if !known(arg) {
				return false
			}
		}
	case *UnionType:
		for _, member := range t.Types {
			if !known(member) {
				return false
			}
		}
	}
	return !t.Equals(Self)
}

// codeOf is Info.CodeOf: the code of a type written outside any function,
// where no type parameter is in scope, or "" if it is not known in full.
func (c *Checker) codeOf(written *ast.Type) string {
	if written == nil {
		return ""
	}
	t := c.resolveType(written)
	if !known(t) || !c.declaredIn(t) {
		return ""
	}
	return TypeCode(t)
}

// declaredIn reports whether every struct and enum a type names is one
// the program declares: a name that is none is a type parameter of
// somewhere else.
func (c *Checker) declaredIn(t Type) bool {
	switch t := t.(type) {
	case *ArrayType:
		return c.declaredIn(t.ElementType)
	case *StructType:
		if c.structs[t.Name] == nil && c.enums[t.Name] == nil {
			return false
		}
		for _, arg := range t.TypeArgs {
			if !c.declaredIn(arg) {
				return false
			}
		}
	case *BehaviorType:
		for _, arg := range t.TypeArgs {
			if !c.declaredIn(arg) {
				return false
			}
		}
	case *UnionType:
		for _, member := range t.Types {
			if !c.declaredIn(member) {
				return false
			}
		}
	}
	return true
}

// made notes the type of a value of a generic struct or enum made at a
// node, written, for the stages that copy the node for other types (see
// ast.StructInitExpr.Made); nil for any other value. A program that asks
// for the type of any value is told of the type too.
func (c *Checker) made(t Type, at ast.BaseNode) *ast.Type {
	st, ok := t.(*StructType)
	if !ok || len(st.TypeArgs) == 0 {
		return nil
	}
	for _, arg := range st.TypeArgs {
		if containsUnknown(arg) {
			return nil
		}
	}
	if c.reflection.AllTypes && known(st) {
		c.declare(st, true, nil)
	}
	return TypeToAST(st, at)
}

// containsUnknown reports whether a type has in it something the checker
// could not work out.
func containsUnknown(t Type) bool {
	switch t := t.(type) {
	case nil:
		return true
	case *ArrayType:
		return containsUnknown(t.ElementType)
	case *StructType:
		for _, arg := range t.TypeArgs {
			if containsUnknown(arg) {
				return true
			}
		}
	case *UnionType:
		for _, member := range t.Types {
			if containsUnknown(member) {
				return true
			}
		}
	}
	return isUnknown(t)
}

// genericExtern returns the declaration of the extern function with type
// parameters an identifier names, or nil.
func (c *Checker) genericExtern(ident *ast.Ident) *ast.FnDecl {
	sym := c.table.Defs[ident]
	if sym == nil || sym.Kind != resolve.SymbolFunc {
		return nil
	}
	fn, ok := sym.Decl.(*ast.FnDecl)
	if !ok || !fn.Extern || len(fn.TypeParams) == 0 {
		return nil
	}
	return fn
}

// recordTypeCodes gives a call of a generic extern function the codes of
// the types it is for, once they are known.
func (c *Checker) recordTypeCodes(e *ast.CallExpr, ident *ast.Ident, fn *ast.FnDecl) {
	if len(ident.TypeArgs) != len(fn.TypeParams) {
		c.errorfWithSuggestion(ident.Token(), ErrGenericExtern,
			"Write the types: "+shortName(fn.Name)+"<"+strings.Join(fn.TypeParams, ", ")+">(...)",
			"nothing says what the types of this call of %s are", shortName(fn.Name))
		return
	}
	codes := make([]string, len(ident.TypeArgs))
	for i, arg := range ident.TypeArgs {
		t := c.resolveType(arg)
		if !concrete(t) {
			return // Inside a generic function: known in each of its copies
		}
		codes[i] = TypeCode(t)
		if endless := c.declare(t, true, nil); endless != "" {
			c.errorf(ident.Token(), ErrEndlessTypes,
				"%s is made of ever larger types: %s holds a field of a larger one, and so on forever, which cannot be looked at as values",
				TypeCode(t), endless)
			return
		}
	}
	c.info.TypeCodes[e] = codes
}

// declare tells the runtime of the structs and enums a type names, and of
// the ones these name, for the program to look at them as values
// (std.reflect). Inside is the declarations being told, outermost first:
// it returns the name of the one that keeps being told inside itself with
// larger types, or "". The second argument is kept for the callers that
// say they look at the type.
func (c *Checker) declare(t Type, _ bool, inside []string) string {
	switch t := t.(type) {
	case *ArrayType:
		return c.declare(t.ElementType, true, inside)
	case *UnionType:
		for _, member := range t.Types {
			if endless := c.declare(member, true, inside); endless != "" {
				return endless
			}
		}
	case *StructType:
		code := TypeCode(t)
		if _, done := c.info.Declared[code]; done {
			return ""
		}
		times := 0
		for _, name := range inside {
			if name == t.Name {
				times++
			}
		}
		if times >= endlessDepth {
			return t.Name
		}
		inside = append(inside, t.Name)
		for _, arg := range t.TypeArgs {
			if endless := c.declare(arg, true, inside); endless != "" {
				return endless
			}
		}
		if len(t.TypeArgs) > 0 {
			// What it holds, for the values made of data (reflect.make)
			c.hold(t)
		}
		if decl := c.structs[t.Name]; decl != nil {
			return c.declareStruct(code, t, decl, inside)
		} else if decl := c.enums[t.Name]; decl != nil {
			return c.declareEnum(code, t, decl, inside)
		}
	}
	return ""
}

func (c *Checker) declaredHead(code string, t *StructType, params []string, module string, annotations []ast.Expr) *Declared {
	d := &Declared{Code: code, Name: t.Name, Module: module, Annotations: annotations, Self: TypeToAST(t, ast.BaseNode{})}
	c.info.Declared[code] = d
	_, d.Testable = c.castDescriptor(t)
	for i, arg := range t.TypeArgs {
		d.Args = append(d.Args, TypeCode(arg))
		if i < len(params) {
			if d.Subst == nil {
				d.Subst = make(map[string]*ast.Type)
			}
			d.Subst[params[i]] = TypeToAST(arg, ast.BaseNode{})
		}
	}
	return d
}

func (c *Checker) declareStruct(code string, t *StructType, decl *ast.StructDecl, inside []string) string {
	d := c.declaredHead(code, t, decl.TypeParams, decl.Module, decl.Annotations)
	var named []Type
	if c.reflection.Methods {
		d.Methods, d.Traits, named = c.methodsOf(t, decl.TypeParams)
	}
	for _, field := range decl.Fields {
		typ, _ := c.fieldType(t, field.Name)
		d.Fields = append(d.Fields, DeclaredField{
			Name:        field.Name,
			Code:        TypeCode(typ),
			Private:     field.Private,
			Default:     field.Default,
			Annotations: field.Annotations,
		})
		named = append(named, typ)
	}
	for _, typ := range named {
		if endless := c.declare(typ, true, inside); endless != "" {
			return endless
		}
	}
	return ""
}

func (c *Checker) declareEnum(code string, t *StructType, decl *ast.EnumDecl, inside []string) string {
	d := c.declaredHead(code, t, decl.TypeParams, decl.Module, decl.Annotations)
	d.Enum = true
	var named []Type
	if c.reflection.Methods {
		d.Methods, d.Traits, named = c.methodsOf(t, decl.TypeParams)
	}
	bindings := make(map[string]Type, len(decl.TypeParams))
	for i, param := range decl.TypeParams {
		if i < len(t.TypeArgs) {
			bindings[param] = t.TypeArgs[i]
		}
	}
	restore := c.bind(bindings)
	for _, variant := range decl.Variants {
		v := DeclaredVariant{Name: variant.Name}
		for _, value := range variant.Values {
			typ := c.resolveType(value)
			v.Values = append(v.Values, TypeCode(typ))
			named = append(named, typ)
		}
		d.Variants = append(d.Variants, v)
	}
	restore()
	for _, typ := range named {
		if endless := c.declare(typ, true, inside); endless != "" {
			return endless
		}
	}
	return ""
}

// Held is what the runtime is told of a generic struct or enum, by its
// name, for the tests of values against its types: what its fields, or
// the values of its variants by place, hold, as codes in which $0, $1
// stand for its type parameters. Only what names one is told. The runtime
// derives from it what a value of any of its types holds, as deep as the
// value goes (see vm/cast.go): nothing here is bounded by how deep a
// type is.
type Held struct {
	Name     string
	Params   int
	Enum     bool
	Fields   []HeldValue
	Variants []HeldVariant
}

// HeldValue is a field, or a value of a variant by its place ("0"), and
// the code of what it holds.
type HeldValue struct {
	Name string
	Code string
}

// HeldVariant is a variant of a generic enum, with what its values hold.
type HeldVariant struct {
	Name   string
	Values []HeldValue
}

// hold tells the runtime what the generic structs and enums a type names
// hold, and those their fields name in turn, once each; and what a value
// of each trait named is tested against.
func (c *Checker) hold(t Type) {
	switch t := t.(type) {
	case *ArrayType:
		c.hold(t.ElementType)
	case *UnionType:
		for _, member := range t.Types {
			c.hold(member)
		}
	case *BehaviorType:
		// By its name, for any type arguments, and by its code when it
		// has known ones (Conv<Int>), which only the values implementing
		// it with those arguments are
		if _, done := c.info.Traits[t.Name]; !done {
			c.info.Traits[t.Name], _ = c.castDescriptor(&BehaviorType{Name: t.Name})
		}
		if len(t.TypeArgs) > 0 && known(t) {
			key := strings.TrimPrefix(TypeCode(t), "trait:")
			if _, done := c.info.Traits[key]; !done {
				c.info.Traits[key], _ = c.castDescriptor(t)
			}
		}
		for _, arg := range t.TypeArgs {
			c.hold(arg)
		}
	case *StructType:
		for _, arg := range t.TypeArgs {
			c.hold(arg)
		}
		if _, done := c.info.Held[t.Name]; done {
			return
		}
		var params []string
		var held *Held
		if decl := c.structs[t.Name]; decl != nil && len(decl.TypeParams) > 0 {
			params = decl.TypeParams
			held = &Held{Name: t.Name, Params: len(params)}
			c.info.Held[t.Name] = held
			restore := c.bindParams(params)
			for _, field := range decl.Fields {
				if mentionsAny(field.Type, params) {
					typ := c.resolveType(field.Type)
					held.Fields = append(held.Fields, HeldValue{Name: field.Name, Code: codeWith(typ, params)})
					defer c.hold(typ)
				}
			}
			restore()
		} else if decl := c.enums[t.Name]; decl != nil && len(decl.TypeParams) > 0 {
			params = decl.TypeParams
			held = &Held{Name: t.Name, Params: len(params), Enum: true}
			c.info.Held[t.Name] = held
			restore := c.bindParams(params)
			for _, variant := range decl.Variants {
				v := HeldVariant{Name: variant.Name}
				for i, value := range variant.Values {
					if mentionsAny(value, params) {
						typ := c.resolveType(value)
						v.Values = append(v.Values, HeldValue{Name: strconv.Itoa(i), Code: codeWith(typ, params)})
						defer c.hold(typ)
					}
				}
				held.Variants = append(held.Variants, v)
			}
			restore()
		}
	}
}

// bindParams binds the type parameters of a declaration to themselves,
// to resolve the types it writes with them, until what it returns is
// called.
func (c *Checker) bindParams(params []string) func() {
	bindings := make(map[string]Type, len(params))
	for _, param := range params {
		bindings[param] = NewTypeParam(param)
	}
	return c.bind(bindings)
}

// carriedCode is the code a test of a value against a generic struct or
// enum compares with the one the value carries, or "" when the type has
// no type arguments, or they are not all known: it is then told by its
// name alone. What the type holds is told to the runtime (see hold).
func (c *Checker) carriedCode(t *StructType, params int) string {
	if params == 0 || len(t.TypeArgs) != params || !known(t) {
		return ""
	}
	c.hold(t)
	return TypeCode(t)
}
