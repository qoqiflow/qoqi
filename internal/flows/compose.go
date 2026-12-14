package flows

import (
	"strings"

	"github.com/qoqiflow/qoqi/internal/ast"
	"github.com/qoqiflow/qoqi/internal/errors"
	"github.com/qoqiflow/qoqi/internal/resolve"
)

// Compose places calls to staged helpers in the frame that can actually
// resume them. Do this after specialization, before computing stage shapes,
// migrations, captures and effects. Only a complete statement initializer,
// return or discarded call has no outstanding expression temporaries.
func Compose(prog *ast.Program, table *resolve.Table, errs *errors.Handler, lines map[int]string) bool {
	c := &checker{errs: errs, lines: lines}
	var roots, free []*ast.FnDecl
	staged := map[*ast.FnDecl]bool{}
	for _, decl := range prog.Decls {
		switch d := decl.(type) {
		case *ast.FnDecl:
			if d.Body != nil && !d.Step && d.Name != "main" && len(d.TypeParams) == 0 {
				free = append(free, d)
				if hasStage(d.Body) {
					staged[d] = true
				}
			}
		case *ast.ImplDecl:
			for _, m := range d.Methods {
				if d.TraitName == FlowTrait && m.Name == "run" {
					roots = append(roots, m)
				}
			}
		}
	}
	if len(staged) == 0 || len(roots) == 0 {
		return false
	}
	target := func(id *ast.Ident) *ast.FnDecl {
		if sym := table.Defs[id]; sym != nil {
			fn, _ := sym.Decl.(*ast.FnDecl)
			if staged[fn] {
				return fn
			}
		}
		return nil
	}
	// A helper that delegates to another staged helper is itself staged.
	for changed := true; changed; {
		changed = false
		for _, f := range free {
			if staged[f] {
				continue
			}
			ast.Walk(f.Body, func(e ast.Expr) {
				if id, ok := e.(*ast.Ident); ok && target(id) != nil {
					staged[f] = true
					changed = true
				}
			}, func(ast.Stmt) {})
		}
	}
	used, active := map[*ast.FnDecl]bool{}, map[*ast.FnDecl]bool{}
	calls := map[*ast.Ident]bool{}
	taken := map[string]bool{}
	for _, scope := range table.Scopes {
		for name := range scope.Symbols {
			taken[name] = true
		}
	}
	var expand func(*ast.FnDecl)
	expand = func(f *ast.FnDecl) {
		if f.Body == nil || used[f] {
			return
		}
		active[f] = true
		defer delete(active, f)
		// Rename bindings by declaration identity. Two frames may have a
		// variable with the same name and both values must survive a checkpoint.
		if staged[f] {
			names := map[ast.Node]string{}
			base, _, _ := strings.Cut(f.Name, "$")
			base = strings.ReplaceAll(base, ".", "_")
			rename := func(n ast.Node, name *string) {
				if *name == "_" || strings.HasPrefix(*name, "__") {
					return
				}
				fresh := base + "_" + *name
				for taken[fresh] {
					fresh += "_"
				}
				taken[fresh] = true
				names[n] = fresh
				*name = fresh
			}
			for _, p := range f.Params {
				rename(p, &p.Name)
			}
			ast.Walk(f.Body, func(ast.Expr) {}, func(s ast.Stmt) {
				if v, ok := s.(*ast.LetStmt); ok {
					rename(v, &v.Name)
				}
			})
			ast.Walk(f.Body, func(e ast.Expr) {
				if id, ok := e.(*ast.Ident); ok {
					if sym := table.Defs[id]; sym != nil && names[sym.Decl] != "" {
						id.Name = names[sym.Decl]
					}
				}
			}, func(ast.Stmt) {})
		}
		ast.Walk(f.Body, func(ast.Expr) {}, func(s ast.Stmt) {
			var value *ast.Expr
			switch st := s.(type) {
			case *ast.LetStmt:
				value = &st.Value
			case *ast.ReturnStmt:
				value = &st.Value
			case *ast.ExprStmt:
				value = &st.Expr
			default:
				return
			}
			call, ok := (*value).(*ast.CallExpr)
			if !ok {
				return
			}
			id, ok := call.Func.(*ast.Ident)
			if !ok {
				return
			}
			g := target(id)
			if g == nil || len(g.Params) != len(call.Args) {
				return
			}
			calls[id] = true
			if active[g] {
				c.stageError(id.Token(), ErrStagePlace, "a staged function cannot call itself recursively", "Use a loop with a named stage")
				return
			}
			expand(g)
			b := &ast.BlockExpr{BaseNode: call.BaseNode, Inline: g}
			for i, p := range g.Params {
				b.Stmts = append(b.Stmts, &ast.LetStmt{BaseNode: p.BaseNode, Name: p.Name, Type: p.Type, Value: call.Args[i]})
			}
			body := (&ast.Cloner{}).Block(g.Body)
			b.Stmts = append(b.Stmts, body.Stmts...)
			*value = b
		})
		if staged[f] {
			used[f] = true
		}
	}
	for _, r := range roots {
		expand(r)
	}
	if len(used) == 0 {
		return false
	}
	// A remaining reference would still need an ordinary call frame.
	for id := range table.Defs {
		if used[target(id)] && !calls[id] {
			c.stageError(id.Token(), ErrStagePlace, "a staged function needs a direct call in a flow", "Use let value = helper(...), return helper(...) or helper(...) in run")
		}
	}
	templates := map[string]bool{}
	for f := range used {
		if f.CopyOf != "" {
			templates[f.CopyOf] = true
		}
	}
	decls := make([]ast.Decl, 0, len(prog.Decls))
	for _, decl := range prog.Decls {
		if f, ok := decl.(*ast.FnDecl); ok && (used[f] || templates[f.Name]) {
			continue
		}
		decls = append(decls, decl)
	}
	prog.Decls = decls
	return true
}
