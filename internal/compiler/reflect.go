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
const reflectPrefix = "__reflect."

// declareTypes writes the functions of the types the checker found, adds
// them to the program, and returns what the bytecode says of the types.
func declareTypes(prog *ast.Program, info *types.Info) map[string]*vm.TypeDecl {
	if len(info.Declared) == 0 {
		return nil
	}
	codes := make([]string, 0, len(info.Declared))
	for code := range info.Declared {
		codes = append(codes, code)
	}
	sort.Strings(codes)

	made := 0
	write := func(module string, returns *ast.Type, value ast.Expr, cloner *ast.Cloner) string {
		made++
		at := ast.BaseNode{Pos: value.Token().Pos, Tok: value.Token()}
		fn := &ast.FnDecl{
			BaseNode:   at,
			Name:       fmt.Sprintf("%s%d", reflectPrefix, made),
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
	annotations := func(module string, list []ast.Expr) []string {
		var names []string
		for _, annotation := range list {
			literal, ok := annotation.(*ast.StructInitExpr)
			if !ok {
				continue
			}
			returns := &ast.Type{BaseNode: literal.BaseNode, Kind: ast.TypeBasic, Name: literal.Name, Generics: literal.TypeArgs}
			names = append(names, write(module, returns, literal, &ast.Cloner{}))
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
			Annotations: annotations(d.Module, d.Annotations),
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
				Annotations: annotations(d.Module, field.Annotations),
			}
			if field.Default != nil && i < len(fields) {
				// For a generic struct, written for the types of this one
				f.Default = write(d.Module, fields[i].Type, field.Default, &ast.Cloner{Types: d.Subst})
			}
			decl.Fields = append(decl.Fields, f)
		}
		for _, variant := range d.Variants {
			decl.Variants = append(decl.Variants, vm.VariantDecl{Name: variant.Name, Values: variant.Values})
		}
		decls[code] = decl
	}
	return decls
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
