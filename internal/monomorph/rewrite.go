package monomorph

import (
	"github.com/qoqiflow/qoqi/internal/ast"
)

// rewriteCallSites rewrites all call sites to use monomorphized function names.
func (m *Monomorphizer) rewriteCallSites() {
	for _, decl := range m.prog.Decls {
		m.rewriteDeclCallSites(decl)
	}
}

func (m *Monomorphizer) rewriteDeclCallSites(decl ast.Decl) {
	switch d := decl.(type) {
	case *ast.FnDecl:
		if d.Body != nil {
			m.rewriteStmtCallSites(d.Body)
		}
	case *ast.ImplDecl:
		for _, method := range d.Methods {
			if method.Body != nil {
				m.rewriteStmtCallSites(method.Body)
			}
		}
	case *ast.StructDecl:
		if len(d.TypeParams) == 0 {
			for _, field := range d.Fields {
				if field.Default != nil {
					m.rewriteExprCallSites(field.Default)
				}
			}
		}
	case *ast.ConstDecl:
		if d.Value != nil {
			m.rewriteExprCallSites(d.Value)
		}
	}
}

func (m *Monomorphizer) rewriteStmtCallSites(stmt ast.Stmt) {
	switch s := stmt.(type) {
	case *ast.BlockStmt:
		for _, st := range s.Stmts {
			m.rewriteStmtCallSites(st)
		}
	case *ast.LetStmt:
		if s.Value != nil {
			m.rewriteExprCallSites(s.Value)
		}
	case *ast.ReturnStmt:
		if s.Value != nil {
			m.rewriteExprCallSites(s.Value)
		}
	case *ast.IfStmt:
		m.rewriteExprCallSites(s.Cond)
		m.rewriteStmtCallSites(s.Then)
		if s.Else != nil {
			m.rewriteStmtCallSites(s.Else)
		}
	case *ast.WhileStmt:
		m.rewriteExprCallSites(s.Cond)
		m.rewriteStmtCallSites(s.Body)
	case *ast.ForStmt:
		m.rewriteExprCallSites(s.Iterable)
		m.rewriteStmtCallSites(s.Body)
	case *ast.ExprStmt:
		m.rewriteExprCallSites(s.Expr)
	default:
		exprs, stmts := insideStmt(stmt)
		for _, inner := range exprs {
			m.rewriteExprCallSites(inner)
		}
		for _, inner := range stmts {
			m.rewriteStmtCallSites(inner)
		}
	}
}

func (m *Monomorphizer) rewriteExprCallSites(expr ast.Expr) {
	switch e := expr.(type) {
	case *ast.CallExpr:
		// Check if this is a call to a generic function
		if ident, ok := e.Func.(*ast.Ident); ok {
			if _, isGeneric := m.generics[ident.Name]; isGeneric {
				// Get the type arguments
				typeArgs := m.extractTypeArgsFromIdent(ident, m.generics[ident.Name])
				if typeArgs != nil {
					key := MakeInstantiationKey(ident.Name, typeArgs)
					// Rewrite the function name to the mangled name
					ident.Name = m.mangleName(key)
					// Remove type arguments
					ident.TypeArgs = nil
				}
			}
		}

		m.rewriteExprCallSites(e.Func)
		for _, arg := range e.Args {
			m.rewriteExprCallSites(arg)
		}

	case *ast.BinaryExpr:
		m.rewriteExprCallSites(e.Left)
		m.rewriteExprCallSites(e.Right)
	case *ast.UnaryExpr:
		m.rewriteExprCallSites(e.Expr)
	case *ast.CastExpr:
		m.rewriteExprCallSites(e.Expr)
	case *ast.TypeTestExpr:
		m.rewriteExprCallSites(e.Expr)
	case *ast.PatternTestExpr:
		m.rewriteExprCallSites(e.Expr)
	case *ast.FnExpr:
		if e.Body != nil {
			m.rewriteStmtCallSites(e.Body)
		}
	case *ast.MemberExpr:
		m.rewriteExprCallSites(e.Expr)
	case *ast.IndexExpr:
		m.rewriteExprCallSites(e.Expr)
		m.rewriteExprCallSites(e.Index)
	case *ast.ArrayLiteralExpr:
		for _, elem := range e.Elements {
			m.rewriteExprCallSites(elem)
		}
	case *ast.StructInitExpr:
		for _, fieldExpr := range e.Fields {
			m.rewriteExprCallSites(fieldExpr)
		}
		// A literal of a generic struct keeps its name and type arguments.
		// Type annotations refer to the struct the same way (`Box<Int>`),
		// and its methods belong to `Box`: one struct serves every type it
		// is used with, and a value carries which (see vm.Shape).
	default:
		exprs, stmts := insideExpr(expr)
		for _, inner := range exprs {
			m.rewriteExprCallSites(inner)
		}
		for _, inner := range stmts {
			m.rewriteStmtCallSites(inner)
		}
	}
}

// giveDefaults writes, into the literals of generic structs whose types
// are known, the default values of the fields they leave out (see
// giveGenericDefaults). It says whether it gave any.
func (m *Monomorphizer) giveDefaults() bool {
	given := false
	m.eachBody(func(body ast.Node, _ map[string]bool) {
		given = m.giveDefaultsIn(body) || given
	})
	return given
}

func (m *Monomorphizer) giveDefaultsIn(node ast.Node) bool {
	given := false
	ast.Walk(node, func(e ast.Expr) {
		if literal, ok := e.(*ast.StructInitExpr); ok {
			given = m.giveGenericDefaults(literal) || given
		}
	}, func(ast.Stmt) {})
	return given
}

// giveGenericDefaults writes into a literal of a generic struct, once its
// types are known, the default values of the fields it leaves out, as
// they read for those types: `name: String = nameOf<T>()` of H<Int> { v: 1 }
// calls the nameOf made for Int. Left to the struct, they would be its
// own, where what T is is not known. The types are those written, or
// those the checker found (StructInitExpr.Made): H { v: 1 } is an H<Int>.
//
// A default value never leads back to its own field, written into
// itself forever: the checker refuses that (checkEndlessDefaults).
func (m *Monomorphizer) giveGenericDefaults(e *ast.StructInitExpr) bool {
	decl, isGeneric := m.generics[e.Name].(*ast.StructDecl)
	if !isGeneric {
		return false
	}
	args := e.TypeArgs
	if len(args) == 0 && e.Made != nil {
		args = e.Made.Generics
	}
	if len(args) != len(decl.TypeParams) {
		return false
	}
	subst := make(map[string]*ast.Type, len(args))
	for i, t := range args {
		if m.typeInfo.CodeOf == nil || m.typeInfo.CodeOf(t) == "" {
			return false // In a generic function: given in each copy of it
		}
		subst[decl.TypeParams[i]] = t
	}
	cloner := &ast.Cloner{Types: subst}
	given := false
	for _, field := range decl.Fields {
		if _, written := e.Fields[field.Name]; written || field.Default == nil {
			continue
		}
		value := cloner.Expr(field.Default)
		if e.Fields == nil {
			e.Fields = map[string]ast.Expr{}
		}
		e.Fields[field.Name] = value
		given = true
	}
	return given
}
