package compiler

import (
	"fmt"
	"sort"

	"github.com/qoqiflow/qoqi/internal/ast"
	"github.com/qoqiflow/qoqi/internal/resolve"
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
	write := func(module, need, what string, returns *ast.Type, value ast.Expr, cloner *ast.Cloner) string {
		made++
		at := ast.BaseNode{Pos: value.Token().Pos, Tok: value.Token()}
		fn := &ast.FnDecl{
			BaseNode:   at,
			Name:       fmt.Sprintf("%s%d", reflectPrefix, made),
			CopyOf:     what,
			Reflects:   need,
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
			names = append(names, write(module, types.NeedAnnotations, "an annotation of "+of, returns, literal, &ast.Cloner{}))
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
				f.Default = write(d.Module, types.NeedDefaults, "the default value of "+d.Name+"."+field.Name, fields[i].Type, field.Default, &ast.Cloner{Types: d.Subst})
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

// askedOfTypes finds what the program asks of its types beyond what they
// are made of: whether it reaches the natives that list methods, or that
// name the type of any value. What it reaches is found from its own
// functions and from the default values and annotations of the types
// (run when a value is made or looked at), through the calls and the
// functions taken as values; a method called on a value of a known struct
// is that struct's, one called through a trait, on Any or on a value that
// may be null every method of that name. A program that writes
// request.method asks nothing of reflect.Type.method.
func askedOfTypes(prog *ast.Program, table *resolve.Table, info *types.Info) types.Reflection {
	methods := map[string]map[string][]*ast.FnDecl{} // by struct, then name
	byName := map[string][]*ast.FnDecl{}
	var roots []ast.Node
	function := func(fn *ast.FnDecl) []ast.Node {
		nodes := []ast.Node{}
		for _, annotation := range fn.Annotations {
			nodes = append(nodes, annotation)
		}
		for _, param := range fn.Params {
			if param.Default != nil {
				nodes = append(nodes, param.Default)
			}
		}
		if fn.Body != nil {
			nodes = append(nodes, fn.Body)
		}
		return nodes
	}
	for _, decl := range prog.Decls {
		switch d := decl.(type) {
		case *ast.FnDecl:
			if !ast.InLibrary(d.Module) {
				roots = append(roots, function(d)...)
			}
		case *ast.ImplDecl:
			if methods[d.StructName] == nil {
				methods[d.StructName] = map[string][]*ast.FnDecl{}
			}
			for _, m := range d.Methods {
				methods[d.StructName][m.Name] = append(methods[d.StructName][m.Name], m)
				byName[m.Name] = append(byName[m.Name], m)
				if !ast.InLibrary(m.Module) {
					roots = append(roots, function(m)...)
				}
			}
		case *ast.StructDecl:
			for _, annotation := range d.Annotations {
				roots = append(roots, annotation)
			}
			for _, field := range d.Fields {
				if field.Default != nil {
					roots = append(roots, field.Default)
				}
				for _, annotation := range field.Annotations {
					roots = append(roots, annotation)
				}
			}
		case *ast.EnumDecl:
			for _, annotation := range d.Annotations {
				roots = append(roots, annotation)
			}
		}
	}

	var asks types.Reflection
	reached := map[*ast.FnDecl]bool{}
	queue := roots
	reach := func(fn *ast.FnDecl) {
		if fn == nil || reached[fn] {
			return
		}
		reached[fn] = true
		if fn.Extern {
			needs := types.NeedsOf(fn)
			asks.Methods = asks.Methods || needs[types.NeedMethods]
			asks.AllTypes = asks.AllTypes || needs[types.NeedEveryType]
			return
		}
		queue = append(queue, function(fn)...)
	}
	for len(queue) > 0 {
		node := queue[0]
		queue = queue[1:]
		ast.Walk(node, func(e ast.Expr) {
			switch e := e.(type) {
			case *ast.Ident:
				if sym := table.Defs[e]; sym != nil {
					if decl, ok := sym.Decl.(*ast.FnDecl); ok {
						reach(decl)
					}
				}
			case *ast.MemberExpr:
				if s := structOf(info.Types[e.Expr]); s != "" {
					for _, m := range methods[s][e.Name] {
						reach(m)
					}
					return
				}
				for _, m := range byName[e.Name] {
					reach(m)
				}
			}
		}, func(ast.Stmt) {})
	}
	return asks
}

// structOf is the name of the struct or enum a value is known to be of;
// "" when it is known by a trait, as Any, as a union, maybe null (whose
// methods may be those of T?), or not at all.
func structOf(t types.Type) string {
	if s, ok := t.(*types.StructType); ok {
		return s.Name
	}
	return ""
}

// methodCaller writes the function that calls a method of a type for
// reflect.Method.call, given the value it is called on and its arguments,
// as many as it has parameters (the runtime has counted them). It tests
// the value and each argument against its type, as `is` does, before it
// casts them: [true, what the method returns], or [false, which was not]:
// the position of an argument, CallerTarget for the value, or
// CallerUntestable when a type cannot be tested, which nothing then calls.
//
//	fn __reflect.4(target: Any, arguments: [Any]) -> [Any] {
//	    if !(target is Box<Int>) { return [false, -1]; }
//	    if !(arguments[0] is Int) { return [false, 0]; }
//	    return [true, (target as Box<Int>).put(arguments[0] as Int)];
//	}
func methodCaller(name string, d *types.Declared, m types.DeclaredMethod) *ast.FnDecl {
	at := ast.BaseNode{Pos: m.Decl.Token().Pos, Tok: m.Decl.Token()}
	basic := func(name string) *ast.Type { return &ast.Type{BaseNode: at, Kind: ast.TypeBasic, Name: name} }
	ident := func(name string) *ast.Ident { return &ast.Ident{BaseNode: at, Name: name} }
	number := func(n int) ast.Expr {
		if n < 0 {
			return &ast.UnaryExpr{BaseNode: at, Op: "-", Expr: &ast.Literal{BaseNode: at, Value: fmt.Sprint(-n), Kind: "int"}}
		}
		return &ast.Literal{BaseNode: at, Value: fmt.Sprint(n), Kind: "int"}
	}
	truth := func(b bool) ast.Expr { return &ast.Literal{BaseNode: at, Value: fmt.Sprint(b), Kind: "bool"} }
	answer := func(values ...ast.Expr) ast.Stmt {
		return &ast.ReturnStmt{BaseNode: at, Value: &ast.ArrayLiteralExpr{BaseNode: at, Elements: values}}
	}
	caller := func(body []ast.Stmt) *ast.FnDecl {
		return &ast.FnDecl{
			BaseNode: at,
			Name:     name,
			CopyOf:   "what calls " + d.Name + "." + m.Name,
			Reflects: types.NeedCallers,
			Params: []*ast.Param{
				{BaseNode: at, Name: "target", Type: basic("Any")},
				{BaseNode: at, Name: "arguments", Type: &ast.Type{BaseNode: at, Kind: ast.TypeArray, ElemType: basic("Any")}},
			},
			ReturnType: &ast.Type{BaseNode: at, Kind: ast.TypeArray, ElemType: basic("Any")},
			Module:     d.Module,
			Kept:       true,
			Body:       &ast.BlockStmt{BaseNode: at, Stmts: body},
		}
	}
	testable := d.Testable || m.Static
	for _, param := range m.Params {
		testable = testable && param.Testable
	}
	if !testable {
		return caller([]ast.Stmt{answer(truth(false), number(CallerUntestable))})
	}

	var body []ast.Stmt
	check := func(value ast.Expr, typ *ast.Type, which int) {
		body = append(body, &ast.IfStmt{
			BaseNode: at,
			Cond:     &ast.UnaryExpr{BaseNode: at, Op: "!", Expr: &ast.TypeTestExpr{BaseNode: at, Expr: value, Type: typ}},
			Then:     &ast.BlockStmt{BaseNode: at, Stmts: []ast.Stmt{answer(truth(false), number(which))}},
		})
	}
	argument := func(i int) ast.Expr {
		return &ast.IndexExpr{BaseNode: at, Expr: ident("arguments"), Index: number(i)}
	}
	cloner := &ast.Cloner{Types: m.Subst}

	var callee ast.Expr
	if m.Static {
		callee = &ast.Ident{BaseNode: at, Name: m.Callee, TypeArgs: m.TypeArgs}
	} else {
		check(ident("target"), (&ast.Cloner{}).Type(d.Self), CallerTarget)
		callee = &ast.MemberExpr{BaseNode: at, Expr: &ast.CastExpr{BaseNode: at, Expr: ident("target"), Type: (&ast.Cloner{}).Type(d.Self)}, Name: m.Name}
	}
	var args []ast.Expr
	for i, param := range m.Decl.Params {
		check(argument(i), cloner.Type(param.Type), i)
		args = append(args, &ast.CastExpr{BaseNode: at, Expr: argument(i), Type: cloner.Type(param.Type)})
	}
	call := &ast.CallExpr{BaseNode: at, Func: callee, Args: args}

	if returns := m.Decl.ReturnType; returns == nil || returns.Kind == ast.TypeBasic && (returns.Name == "Void" || returns.Name == "void") {
		body = append(body,
			&ast.ExprStmt{BaseNode: at, Expr: call},
			answer(truth(true), &ast.Literal{BaseNode: at, Value: "null", Kind: "null"}))
	} else {
		body = append(body, answer(truth(true), call))
	}
	return caller(body)
}

// What a function made by methodCaller answers, instead of the position
// of an argument, when the value is not of the type, and when a type
// cannot be tested. The runtime reads the same (vm/native_reflect.go).
const (
	CallerTarget     = -1
	CallerUntestable = -2
)

// structFields returns the fields of the struct of that name.
func structFields(prog *ast.Program, name string) []*ast.Field {
	for _, decl := range prog.Decls {
		if s, ok := decl.(*ast.StructDecl); ok && s.Name == name {
			return s.Fields
		}
	}
	return nil
}
