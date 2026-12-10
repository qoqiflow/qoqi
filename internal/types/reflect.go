package types

import (
	"sort"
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
//	(Int|String)                            any other union
//	fn                                      a function
//	trait:std.ops.Show                      a value known by its trait
//	Point, std.dict.Dict<Int>               a struct or an enum, with its type arguments
//
// The structs and enums a code names, and the ones their fields and
// variants name in turn, are declared to the runtime: Info.Declared.

// ReflectPrefix starts the names of the functions the compiler writes for
// the types the runtime is told of: their default values, annotations and
// methods (see compiler/reflect.go). std.reflect calls them.
const ReflectPrefix = "__reflect."

// What each of those functions makes, which starts what it is said to be
// (FnDecl.CopyOf): "the default value of Settings.count".
const (
	ReflectDefault    = "the default value of "
	ReflectAnnotation = "an annotation of "
	ReflectCaller     = "what calls "
)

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
)

// NeedsOf reads what a function says it needs with @Needs, by the name of
// the variant: Methods for @Needs { what: Need.Methods }. Only the standard
// library declares functions of the runtime: of another, nothing.
func NeedsOf(fn *ast.FnDecl) map[string]bool {
	if fn == nil || !fn.Extern || fn.Module != "std" && !strings.HasPrefix(fn.Module, "std.") {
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

// MadeFor is the kind of function of the compiler's (ReflectPrefix) a need
// has the runtime call: "" for a need that has it call none.
func MadeFor(need string) string {
	switch need {
	case NeedDefaults:
		return ReflectDefault
	case NeedAnnotations:
		return ReflectAnnotation
	case NeedCallers:
		return ReflectCaller
	}
	return ""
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
	// runs: with `is`, or, for a union, against each of its types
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

// testable reports whether a value can be tested against a type when the
// program runs: with `is`, or, for a union, `is` each of its types.
func (c *Checker) testable(t Type) bool {
	if union, ok := t.(*UnionType); ok {
		if _, ok := c.castDescriptor(t); ok {
			return true
		}
		for _, member := range union.Types {
			if _, ok := c.castDescriptor(member); !ok {
				return false
			}
		}
		return true
	}
	_, ok := c.castDescriptor(t)
	return ok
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
		c.declare(t, nil)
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
			testable := c.testable(typ)
			m.Params = append(m.Params, DeclaredParam{Name: param.Name, Code: c.TypeCode(typ), Testable: testable})
			if !m.Generic {
				named = append(named, typ)
			}
		}
		m.Returns = "Null"
		if fn.ReturnType != nil {
			typ := c.resolveType(fn.ReturnType)
			m.Returns = c.TypeCode(typ)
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
				if method.CopyOf != "" || strings.HasPrefix(method.Name, "__") {
					continue // Made by the compiler: for some types, to show it
				}
				describe(method, d.TypeParams, DeclaredMethod{
					Name:   method.Name,
					Public: method.Pub || d.TraitName != "",
					Trait:  d.TraitName,
				})
			}
		case *ast.FnDecl:
			prefix := ast.StaticName(t.Name, "")
			name := strings.TrimPrefix(d.Name, prefix)
			if name == d.Name || name == "" || strings.ContainsAny(name, ".:") || strings.HasPrefix(name, "__") || d.CopyOf != "" {
				continue // Not a function of this type's own
			}
			describe(d, d.TypeParams[:min(len(d.TypeParams), len(params))], DeclaredMethod{
				Name:   name,
				Static: true,
				Public: d.Pub,
				Callee: d.Name,
			})
		}
	}
	// Those of its traits after its own, as they are written
	sort.SliceStable(methods, func(i, j int) bool { return methods[i].Trait == "" && methods[j].Trait != "" })
	return methods, traits, named
}

type DeclaredVariant struct {
	Name   string
	Values []string
}

// TypeCode returns the code of a type.
func (c *Checker) TypeCode(t Type) string {
	switch t := t.(type) {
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
		return "[" + c.TypeCode(t.ElementType) + "]"
	case *FunctionType:
		return "fn"
	case *BehaviorType:
		return "trait:" + t.Name
	case *StructType:
		if len(t.TypeArgs) == 0 {
			return t.Name
		}
		args := make([]string, len(t.TypeArgs))
		for i, arg := range t.TypeArgs {
			args[i] = c.TypeCode(arg)
		}
		return t.Name + "<" + strings.Join(args, ",") + ">"
	case *UnionType:
		if value := withoutNull(t); hasNull(t) && value != nil {
			if _, nested := value.(*UnionType); !nested {
				return "?" + c.TypeCode(value)
			}
		}
		members := make([]string, len(t.Types))
		for i, member := range t.Types {
			members[i] = c.TypeCode(member)
		}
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
		codes[i] = c.TypeCode(t)
		if endless := c.declare(t, nil); endless != "" {
			c.errorf(ident.Token(), ErrEndlessTypes,
				"%s is made of ever larger types: %s holds a field of a larger one, and so on forever, which cannot be looked at as values",
				c.TypeCode(t), endless)
			return
		}
	}
	c.info.TypeCodes[e] = codes
}

// declare tells the runtime of the structs and enums a type names, and of
// the ones these name. Inside is the declarations being told, outermost
// first: it returns the name of the one that keeps being told inside
// itself with larger types, or "".
func (c *Checker) declare(t Type, inside []string) string {
	switch t := t.(type) {
	case *ArrayType:
		return c.declare(t.ElementType, inside)
	case *UnionType:
		for _, member := range t.Types {
			if endless := c.declare(member, inside); endless != "" {
				return endless
			}
		}
	case *StructType:
		code := c.TypeCode(t)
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
			if endless := c.declare(arg, inside); endless != "" {
				return endless
			}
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
	_, d.Testable = c.castDescriptor(t)
	for i, arg := range t.TypeArgs {
		d.Args = append(d.Args, c.TypeCode(arg))
		if i < len(params) {
			if d.Subst == nil {
				d.Subst = make(map[string]*ast.Type)
			}
			d.Subst[params[i]] = TypeToAST(arg, ast.BaseNode{})
		}
	}
	c.info.Declared[code] = d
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
			Code:        c.TypeCode(typ),
			Private:     field.Private,
			Default:     field.Default,
			Annotations: field.Annotations,
		})
		named = append(named, typ)
	}
	for _, typ := range named {
		if endless := c.declare(typ, inside); endless != "" {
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
			v.Values = append(v.Values, c.TypeCode(typ))
			named = append(named, typ)
		}
		d.Variants = append(d.Variants, v)
	}
	restore()
	for _, typ := range named {
		if endless := c.declare(typ, inside); endless != "" {
			return endless
		}
	}
	return ""
}
