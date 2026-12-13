package types

import (
	"github.com/qoqiflow/qoqi/internal/ast"
	"github.com/qoqiflow/qoqi/internal/resolve"
)

// An open step, `step fn personalize(person: Person) -> Push;`, has
// neither a body nor a queue: each call says what carries it out, after
// `by`, `personalize(person) by haiku`. The parser gives the carrier to
// the step as its last argument (see parser.openStep).

// ErrCarrier is a call of an open step that does not say what carries it
// out, or a `by` after the call of anything else.
const ErrCarrier = "E2050"

// checkCarrier checks the `by` of a call. It reports whether the call can
// be checked as any other.
func (c *Checker) checkCarrier(e *ast.CallExpr) bool {
	decl := c.calledFn(e)
	open := decl != nil && decl.Open
	switch {
	case open && e.By == nil:
		name := decl.Name
		if decl.CopyOf != "" {
			name = decl.CopyOf
		}
		name = lastName(name)
		c.errorfWithSuggestion(e.Token(), ErrCarrier,
			"Say it after the call: "+name+"(...) by model, a value of a type that implements std.flow.Carrier",
			"%s is an open step: its call says what carries it out", name)
		c.checkArgsOnly(e)
		return false
	case !open && e.By != nil:
		c.errorfWithSuggestion(e.By.Token(), ErrCarrier,
			"Remove `by`, or declare the step open, with neither a body nor a queue: step fn name(...) -> T;",
			"`by` after a call says what carries out an open step, and this is not the call of one")
		e.Args = e.Args[:len(e.Args)-1]
		e.By = nil
		c.checkArgsOnly(e)
		return false
	}
	return true
}

// calledFn is the function a call names, if it names one.
func (c *Checker) calledFn(e *ast.CallExpr) *ast.FnDecl {
	ident, ok := e.Func.(*ast.Ident)
	if !ok {
		return nil
	}
	sym := c.table.Defs[ident]
	if sym == nil || sym.Kind != resolve.SymbolFunc {
		return nil
	}
	decl, _ := sym.Decl.(*ast.FnDecl)
	return decl
}

func lastName(name string) string {
	for i := len(name) - 1; i >= 0; i-- {
		if name[i] == '.' {
			return name[i+1:]
		}
	}
	return name
}

// A const fn, `const fn short(tokens: Int) -> Model`, reaches nothing
// outside the program and calls only other const fns, values of enums
// and texts made with ${...}: given constants, it gives the same value
// every time, and a constant may call it.

// ErrConstFn is a const fn that calls what is not one.
const ErrConstFn = "E2051"

// checkConstFn checks the body of a const fn.
func (c *Checker) checkConstFn(d *ast.FnDecl) {
	if !d.Const || d.Body == nil {
		return
	}
	if d.Step || d.Extern {
		c.errorf(d.Token(), ErrConstFn, "a step or an extern fn reaches outside the program, and cannot be a const fn")
		return
	}
	ast.Walk(d.Body, func(n ast.Expr) {
		if binary, ok := n.(*ast.BinaryExpr); ok {
			if c.operatorConstFn(binary) == nil {
				method := c.info.OperatorMethods[binary]
				c.errorfWithSuggestion(binary.Token(), ErrConstFn,
					"Call only const fns from it, or remove `const` from "+d.Name,
					"%s is a const fn, and %s calls %s, which is not one", d.Name, binary.Op, method)
			}
			return
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return
		}
		if isInterpolation(call) || c.isVariantRef(variantCallee(call)) || c.constCallee(call) != nil {
			return
		}
		if ident, ok := call.Func.(*ast.Ident); ok && (ident.Name == "panic" || ident.Name == "toString") {
			return
		}
		c.errorfWithSuggestion(call.Token(), ErrConstFn,
			"Call only const fns from it, or remove `const` from "+d.Name,
			"%s is a const fn, and calls %s, which is not one", d.Name, call.Func.String())
	}, func(ast.Stmt) {})
}

// operatorConstFn is what an operator calls, given that it is a const
// fn: the operator itself (a stand-in, never nil) when it calls nothing,
// on numbers and texts; the method when it is a const fn; nil when the
// operator calls a method that is not one.
func (c *Checker) operatorConstFn(e *ast.BinaryExpr) any {
	method, ok := c.info.OperatorMethods[e]
	if !ok {
		return e
	}
	left := c.info.Types[e.Left]
	if left == nil {
		return e
	}
	decl := c.methodDecl(left, method)
	if decl == nil || !decl.Const {
		return nil
	}
	return decl
}

// constCallee is the const fn a call calls, if it calls one.
func (c *Checker) constCallee(e *ast.CallExpr) *ast.FnDecl {
	var decl *ast.FnDecl
	switch callee := e.Func.(type) {
	case *ast.Ident:
		decl = c.calledFn(e)
	case *ast.MemberExpr:
		if self := c.typeNamed(callee.Expr); self != nil {
			decl = c.methodDecl(self, callee.Name)
		} else if recv := c.info.Types[callee.Expr]; recv != nil {
			decl = c.methodDecl(recv, callee.Name)
		}
	}
	if decl == nil || !decl.Const {
		return nil
	}
	return decl
}
