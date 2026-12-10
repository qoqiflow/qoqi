package types

import (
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

// ErrGenericExtern is a generic extern function used without being
// called, or called without its types known.
const ErrGenericExtern = "E2049"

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

	// What the type parameters of the declaration stand for here, to
	// write the default values of its fields for these types
	Subst map[string]*ast.Type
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

// DeclaredVariant is a variant of an enum, with the codes of its values.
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
		c.declare(t)
	}
	c.info.TypeCodes[e] = codes
}

// declare tells the runtime of the structs and enums a type names, and of
// the ones these name.
func (c *Checker) declare(t Type) {
	switch t := t.(type) {
	case *ArrayType:
		c.declare(t.ElementType)
	case *UnionType:
		for _, member := range t.Types {
			c.declare(member)
		}
	case *StructType:
		code := c.TypeCode(t)
		if _, done := c.info.Declared[code]; done {
			return
		}
		for _, arg := range t.TypeArgs {
			c.declare(arg)
		}
		if decl := c.structs[t.Name]; decl != nil {
			c.declareStruct(code, t, decl)
		} else if decl := c.enums[t.Name]; decl != nil {
			c.declareEnum(code, t, decl)
		}
	}
}

func (c *Checker) declaredHead(code string, t *StructType, params []string, module string, annotations []ast.Expr) *Declared {
	d := &Declared{Code: code, Name: t.Name, Module: module, Annotations: annotations}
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

func (c *Checker) declareStruct(code string, t *StructType, decl *ast.StructDecl) {
	d := c.declaredHead(code, t, decl.TypeParams, decl.Module, decl.Annotations)
	var named []Type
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
		c.declare(typ)
	}
}

func (c *Checker) declareEnum(code string, t *StructType, decl *ast.EnumDecl) {
	d := c.declaredHead(code, t, decl.TypeParams, "", decl.Annotations)
	d.Enum = true
	bindings := make(map[string]Type, len(decl.TypeParams))
	for i, param := range decl.TypeParams {
		if i < len(t.TypeArgs) {
			bindings[param] = t.TypeArgs[i]
		}
	}
	restore := c.bind(bindings)
	var named []Type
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
		c.declare(typ)
	}
}
