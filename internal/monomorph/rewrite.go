package monomorph

import (
	"github.com/qoqiflow/qoqi/internal/ast"
	"github.com/qoqiflow/qoqi/internal/types"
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
		m.giveGenericDefaults(e)
		// A literal of a generic struct keeps its name and type arguments.
		// Type annotations refer to the struct the same way (`Box<Int>`),
		// and its methods belong to `Box`; renaming only the literal would
		// make the value a different type from every place it is used.
		// Values carry no type arguments at runtime, so one struct serves
		// all instantiations.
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

// giveGenericDefaults writes into a literal of a generic struct, given its
// types, the default values of the fields it leaves out, as they read for
// those types: `name: String = nameOf<T>()` of H<Int> { v: 1 } calls the
// nameOf made for Int. Left to the struct, they would be its own, where
// what T is is not known.
func (m *Monomorphizer) giveGenericDefaults(e *ast.StructInitExpr) {
	decl, isGeneric := m.generics[e.Name].(*ast.StructDecl)
	if !isGeneric || len(e.TypeArgs) != len(decl.TypeParams) {
		return
	}
	for _, t := range e.TypeArgs {
		if !m.known(t) {
			return // In a generic function: given in each copy of it
		}
	}
	typeArgs := m.convertASTTypesToTypes(e.TypeArgs)
	cloner := m.cloner(m.createSubstitution(decl.TypeParams, typeArgs))
	for _, field := range decl.Fields {
		if _, given := e.Fields[field.Name]; given || field.Default == nil {
			continue
		}
		value := cloner.Expr(field.Default)
		m.rewriteExprCallSites(value)
		if e.Fields == nil {
			e.Fields = map[string]ast.Expr{}
		}
		e.Fields[field.Name] = value
	}
}

// known reports whether a type, as written, names only types the program
// has: not the type parameters of what it is written in.
func (m *Monomorphizer) known(t *ast.Type) bool {
	if t == nil {
		return true
	}
	if t.Kind == ast.TypeBasic {
		if _, primitive := m.astTypeToType(&ast.Type{Kind: ast.TypeBasic, Name: t.Name}).(*types.PrimitiveType); !primitive {
			if _, defined := m.typeInfo.Defs[t.Name]; !defined {
				return false
			}
		}
	}
	for _, inner := range append(append(append([]*ast.Type{t.ElemType, t.ReturnType}, t.Generics...), t.UnionTypes...), t.ParamTypes...) {
		if !m.known(inner) {
			return false
		}
	}
	return true
}
