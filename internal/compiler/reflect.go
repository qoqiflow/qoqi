package compiler

import (
	"fmt"
	"sort"

	"github.com/qoqiflow/qoqi/internal/ast"
	"github.com/qoqiflow/qoqi/internal/types"
	"github.com/qoqiflow/qoqi/internal/vm"
)

// The types a program looks at as values are told to the runtime.
//
// The checker finds them: what the calls of a generic extern function are
// for, std.reflect.codeOf<Config>(), and the structs and enums these name
// (see types/reflect.go). Here each becomes a declaration of the
// bytecode. The default value of a field, and each annotation, is an
// expression: the runtime has it as a function of its own, written here,
// which it calls when it needs the value. A program that looks at no type
// has none of this.

// reflectPrefix starts the names of the functions written here.
const reflectPrefix = types.ReflectPrefix

// declareTypes writes the functions of the types the checker found, adds
// them to the program, and returns what the bytecode says of the types.
// Callers says whether it wrote any that calls a method: such a call may
// be of a method made again for each type, made then (see
// monomorph/methods.go).
func declareTypes(prog *ast.Program, info *types.Info, callers *bool) map[string]*vm.TypeDecl {
	if len(info.Declared) == 0 {
		return nil
	}
	codes := make([]string, 0, len(info.Declared))
	for code := range info.Declared {
		codes = append(codes, code)
	}
	sort.Strings(codes)

	made := 0
	write := func(module, what string, returns *ast.Type, value ast.Expr, cloner *ast.Cloner) string {
		made++
		at := ast.BaseNode{Pos: value.Token().Pos, Tok: value.Token()}
		fn := &ast.FnDecl{
			BaseNode:   at,
			Name:       fmt.Sprintf("%s%d", reflectPrefix, made),
			CopyOf:     what,
			ReturnType: cloner.Type(returns),
			Module:     module,
			Kept:       true,
			Body: &ast.BlockStmt{BaseNode: at, Stmts: []ast.Stmt{
				&ast.ReturnStmt{BaseNode: at, Value: cloner.Expr(value)},
			}},
		}
		prog.Decls = append(prog.Decls, fn)
		return fn.Name
	}
	annotations := func(module, of string, list []ast.Expr) []string {
		var names []string
		for _, annotation := range list {
			literal, ok := annotation.(*ast.StructInitExpr)
			if !ok {
				continue
			}
			returns := &ast.Type{BaseNode: literal.BaseNode, Kind: ast.TypeBasic, Name: literal.Name, Generics: literal.TypeArgs}
			names = append(names, write(module, "an annotation of "+of, returns, literal, &ast.Cloner{}))
		}
		return names
	}

	decls := make(map[string]*vm.TypeDecl, len(codes))
	for _, code := range codes {
		d := info.Declared[code]
		decl := &vm.TypeDecl{
			Code:        d.Code,
			Name:        d.Name,
			Args:        d.Args,
			Enum:        d.Enum,
			Annotations: annotations(d.Module, d.Name, d.Annotations),
		}
		var fields []*ast.Field
		if !d.Enum {
			fields = structFields(prog, d.Name)
		}
		for i, field := range d.Fields {
			f := vm.FieldDecl{
				Name:        field.Name,
				Code:        field.Code,
				Private:     field.Private,
				Annotations: annotations(d.Module, d.Name+"."+field.Name, field.Annotations),
			}
			if field.Default != nil && i < len(fields) {
				// For a generic struct, written for the types of this one
				f.Default = write(d.Module, "the default value of "+d.Name+"."+field.Name, fields[i].Type, field.Default, &ast.Cloner{Types: d.Subst})
			}
			decl.Fields = append(decl.Fields, f)
		}
		for _, variant := range d.Variants {
			decl.Variants = append(decl.Variants, vm.VariantDecl{Name: variant.Name, Values: variant.Values})
		}
		for _, m := range d.Methods {
			method := vm.MethodDecl{
				Name:    m.Name,
				Returns: m.Returns,
				Static:  m.Static,
				Public:  m.Public,
				Generic: m.Generic,
				Trait:   m.Trait,
			}
			for _, p := range m.Params {
				method.Params = append(method.Params, vm.ParamDecl{Name: p.Name, Code: p.Code})
			}
			// What is not pub is called only in its module, or in the
			// program's own, as written
			if !m.Generic && (m.Public || d.Module == "") {
				made++
				fn := methodCaller(fmt.Sprintf("%s%d", reflectPrefix, made), d, m)
				prog.Decls = append(prog.Decls, fn)
				method.Call = fn.Name
				*callers = true
			}
			decl.Methods = append(decl.Methods, method)
		}
		decl.Traits = d.Traits
		decls[code] = decl
	}
	return decls
}

// methodCaller writes the function that calls a method of a type for
// reflect.Method.call, given the value it is called on and its arguments,
// which the runtime has checked against the types of its parameters:
//
//	fn __reflect.4(target: Any, arguments: [Any]) -> Any {
//	    return (target as Box<Int>).put(arguments[0] as Int);
//	}
func methodCaller(name string, d *types.Declared, m types.DeclaredMethod) *ast.FnDecl {
	at := ast.BaseNode{Pos: m.Decl.Token().Pos, Tok: m.Decl.Token()}
	basic := func(name string) *ast.Type { return &ast.Type{BaseNode: at, Kind: ast.TypeBasic, Name: name} }
	ident := func(name string) *ast.Ident { return &ast.Ident{BaseNode: at, Name: name} }
	cloner := &ast.Cloner{Types: m.Subst}

	var args []ast.Expr
	for i, param := range m.Decl.Params {
		args = append(args, &ast.CastExpr{
			BaseNode: at,
			Expr:     &ast.IndexExpr{BaseNode: at, Expr: ident("arguments"), Index: &ast.Literal{BaseNode: at, Value: fmt.Sprint(i), Kind: "int"}},
			Type:     cloner.Type(param.Type),
		})
	}
	var callee ast.Expr
	if m.Static {
		callee = &ast.Ident{BaseNode: at, Name: m.Callee, TypeArgs: m.TypeArgs}
	} else {
		self := (&ast.Cloner{}).Type(d.Self)
		callee = &ast.MemberExpr{BaseNode: at, Expr: &ast.CastExpr{BaseNode: at, Expr: ident("target"), Type: self}, Name: m.Name}
	}
	call := &ast.CallExpr{BaseNode: at, Func: callee, Args: args}

	var body []ast.Stmt
	if returns := m.Decl.ReturnType; returns == nil || returns.Kind == ast.TypeBasic && (returns.Name == "Void" || returns.Name == "void") {
		body = []ast.Stmt{
			&ast.ExprStmt{BaseNode: at, Expr: call},
			&ast.ReturnStmt{BaseNode: at, Value: &ast.Literal{BaseNode: at, Value: "null", Kind: "null"}},
		}
	} else {
		body = []ast.Stmt{&ast.ReturnStmt{BaseNode: at, Value: call}}
	}
	return &ast.FnDecl{
		BaseNode: at,
		Name:     name,
		CopyOf:   "what calls " + d.Name + "." + m.Name,
		Params: []*ast.Param{
			{BaseNode: at, Name: "target", Type: basic("Any")},
			{BaseNode: at, Name: "arguments", Type: &ast.Type{BaseNode: at, Kind: ast.TypeArray, ElemType: basic("Any")}},
		},
		ReturnType: basic("Any"),
		Module:     d.Module,
		Kept:       true,
		Body:       &ast.BlockStmt{BaseNode: at, Stmts: body},
	}
}

// structFields returns the fields of the struct of that name.
func structFields(prog *ast.Program, name string) []*ast.Field {
	for _, decl := range prog.Decls {
		if s, ok := decl.(*ast.StructDecl); ok && s.Name == name {
			return s.Fields
		}
	}
	return nil
}
