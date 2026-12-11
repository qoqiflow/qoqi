package monomorph

import (
	"fmt"
	"strings"

	"github.com/qoqiflow/qoqi/internal/ast"
)

// Methods made again for each type they are used with.
//
// A value of a generic struct carries no type arguments when the program
// runs: one struct, Box, serves every Box<T>, and one method serves every
// Box<T> it is called on. A method that casts to a type parameter of its
// impl, or of its own (impl<T> Box<T> { fn get() -> T { return self.v as
// T; } }), would check nothing then. Such a method is made again for each
// type it is called with, as a generic function is: Box.get$Int, which
// casts to Int. The checker said, of each call of one, what it is called
// on (MemberExpr.Receiver); a call whose receiver is known here, in the
// program or in a function made for its types, goes to the method made
// for them.

// needed is a method made again for each type, with its impl, kept as it
// was before anything of the program was rewritten.
type needed struct {
	impl     *ast.ImplDecl
	method   *ast.FnDecl
	pristine *ast.FnDecl

	// Whether it asks what its type parameters are, itself or through a
	// method it calls: what only a value whose types are known can answer
	asks bool
}

// collectSpecialized finds the methods made again for each type: those
// that cast to, test or ask what a type parameter is (ast.MadeForEachType),
// and those that call one of these on a value whose type names one, as
// `self.what()` does, or take it as a value: they are made for the types
// too, to call the right one. A method of a trait is not made for its
// types: it is called through the trait too, on a value whose types are
// not known. One whose answer depends on them (ast.AsksTypes), itself or
// through a method it calls, is an error; one that only casts, itself or
// through what it calls, is compiled once, its casts checking what they
// can.
func (m *Monomorphizer) collectSpecialized() {
	m.specialized = map[string]map[string]*needed{}
	m.madeMethods = map[string]string{}
	m.madeNames = map[string]bool{}
	needsTypes := m.needingTypes()

	add := func(impl *ast.ImplDecl, method *ast.FnDecl, asks bool) {
		if m.specialized[impl.StructName] == nil {
			m.specialized[impl.StructName] = map[string]*needed{}
		}
		m.specialized[impl.StructName][method.Name] = &needed{impl: impl, method: method, pristine: (&ast.Cloner{}).Fn(method), asks: asks}
	}
	var impls []*ast.ImplDecl
	for _, decl := range m.prog.Decls {
		if impl, ok := decl.(*ast.ImplDecl); ok {
			impls = append(impls, impl)
		}
	}
	for _, impl := range impls {
		if impl.TraitName != "" {
			continue
		}
		for _, method := range impl.Methods {
			if ast.MadeForEachType(method, impl, needsTypes) {
				add(impl, method, ast.AsksTypes(method, ast.ParamsOf(method, impl), needsTypes))
			}
		}
	}
	// What calls them, until none is found; and whether what each calls
	// asks, until that is known of all
	for changed := true; changed; {
		changed = false
		for _, impl := range impls {
			if impl.TraitName != "" {
				continue
			}
			for _, method := range impl.Methods {
				params := ast.ParamsOf(method, impl)
				made := m.specialized[impl.StructName][method.Name]
				if made == nil {
					if call := m.callsSpecialized(method, params, false); call != nil {
						add(impl, method, m.callsSpecialized(method, params, true) != nil)
						changed = true
					}
					continue
				}
				if !made.asks && m.callsSpecialized(method, params, true) != nil {
					made.asks = true
					changed = true
				}
			}
		}
	}
	for _, impl := range impls {
		if impl.TraitName == "" {
			continue
		}
		for _, method := range impl.Methods {
			params := ast.ParamsOf(method, impl)
			at := ast.Node(nil)
			if ast.AsksTypes(method, params, needsTypes) {
				at = method
			} else if call := m.callsSpecialized(method, params, true); call != nil {
				at = call
			}
			if at == nil {
				continue
			}
			suggestion := "Ask it in a method of the type's own and call that where the types are known"
			if len(impl.TypeParams) > 0 {
				suggestion = "Ask it in a method of the type's own, impl<" + strings.Join(impl.TypeParams, ", ") + "> " + impl.StructName + "<" + strings.Join(impl.TypeParams, ", ") + "> { ... }, and call that where the types are known"
			}
			m.errs.ReportErrorWithSuggestion(ErrTypesUnknown,
				fmt.Sprintf("%s.%s, of the trait %s, asks what its type parameters are, which a value called through the trait does not carry", impl.StructName, method.Name, impl.TraitName),
				suggestion, at.Token(), m.sourceLines)
		}
	}
}

// callsSpecialized returns a call, in a method, of a method made for its
// types, or that method taken as a value, on a value or with types that
// name one of the type parameters given; of one that asks what they are
// only, when asking; nil if there is none.
func (m *Monomorphizer) callsSpecialized(method *ast.FnDecl, params map[string]bool, asking bool) *ast.MemberExpr {
	if len(params) == 0 || method.Body == nil {
		return nil
	}
	var found *ast.MemberExpr
	ast.Walk(method.Body, func(e ast.Expr) {
		member, ok := e.(*ast.MemberExpr)
		if !ok || found != nil || member.Receiver == nil {
			return
		}
		recv := member.Receiver
		for recv.Kind == ast.TypeOption && recv.ElemType != nil {
			recv = recv.ElemType
		}
		if made := m.specialized[recv.Name][member.Name]; made == nil || asking && !made.asks {
			return
		}
		mentions := ast.Mentions(member.Receiver, params)
		for _, arg := range member.TypeArgs {
			mentions = mentions || ast.Mentions(arg, params)
		}
		if mentions {
			found = member
		}
	}, func(ast.Stmt) {})
	return found
}

// needingTypes are the names of the functions that need to know what
// their type parameters are: a generic extern function, which is given
// their codes (reflect.codeOf<T>), and a generic function that calls one
// with types naming its own (reflect.typeOf<T>, json.decode<T>).
func (m *Monomorphizer) needingTypes() map[string]bool {
	needs := map[string]bool{}
	var fns []*ast.FnDecl
	for _, decl := range m.prog.Decls {
		// Not the copies in m.generics: the names of these are resolved
		if fn, ok := decl.(*ast.FnDecl); ok && len(fn.TypeParams) > 0 && fn.Body != nil {
			fns = append(fns, fn)
		}
	}
	// The extern ones are not declarations of the program: the calls say
	for _, fn := range fns {
		ast.Walk(fn.Body, func(e ast.Expr) {
			call, ok := e.(*ast.CallExpr)
			if !ok {
				return
			}
			ident, ok := call.Func.(*ast.Ident)
			if !ok || m.resolveTable == nil {
				return
			}
			if sym := m.resolveTable.Defs[ident]; sym != nil {
				if decl, ok := sym.Decl.(*ast.FnDecl); ok && decl.Extern && len(decl.TypeParams) > 0 {
					needs[ident.Name] = true
				}
			}
		}, func(ast.Stmt) {})
	}
	for changed := true; changed; {
		changed = false
		for _, fn := range fns {
			if !needs[fn.Name] && ast.CastsToParams(&ast.FnDecl{TypeParams: fn.TypeParams, Body: fn.Body}, nil, needs) {
				needs[fn.Name] = true
				changed = true
			}
		}
	}
	return needs
}

// specializeMethods makes the methods the calls whose receiver is known
// go to, and sends those calls there. It says whether it made any.
func (m *Monomorphizer) specializeMethods() bool {
	made := false
	visit := func(fn *ast.FnDecl, params []string) {
		if fn.Body == nil {
			return
		}
		inScope := map[string]bool{}
		for _, p := range params {
			inScope[p] = true
		}
		for _, p := range fn.TypeParams {
			inScope[p] = true
		}
		ast.Walk(fn.Body, func(e ast.Expr) {
			member, ok := e.(*ast.MemberExpr)
			if !ok || member.Receiver == nil || ast.Mentions(member.Receiver, inScope) {
				return
			}
			if name, fresh := m.specializedCall(member); name != "" {
				member.Name, member.TypeArgs, member.Receiver = name, nil, nil
				made = made || fresh
			}
		}, func(ast.Stmt) {})
	}
	// What is made here is visited the next time, when it is in the impl
	decls := append([]ast.Decl(nil), m.prog.Decls...)
	for _, decl := range decls {
		switch d := decl.(type) {
		case *ast.FnDecl:
			visit(d, nil)
		case *ast.ImplDecl:
			for _, method := range append([]*ast.FnDecl(nil), d.Methods...) {
				visit(method, d.TypeParams)
			}
		}
	}
	return made
}

// specializedCall is the name of the method made for what a call is
// called on and with, made if it was not: "" when the method is not one
// made again for each type, or what it is called with is not all said.
func (m *Monomorphizer) specializedCall(member *ast.MemberExpr) (name string, fresh bool) {
	recv := member.Receiver
	for recv.Kind == ast.TypeOption && recv.ElemType != nil {
		recv = recv.ElemType
	}
	n := m.specialized[recv.Name][member.Name]
	if n == nil {
		return "", false
	}
	if len(recv.Generics) != len(n.impl.TypeParams) || len(member.TypeArgs) != len(n.method.TypeParams) {
		return "", false
	}
	subst := map[string]*ast.Type{}
	var said []string
	for i, p := range n.impl.TypeParams {
		subst[p] = recv.Generics[i]
		said = append(said, recv.Generics[i].String())
	}
	for i, p := range n.method.TypeParams {
		subst[p] = member.TypeArgs[i]
		said = append(said, member.TypeArgs[i].String())
	}
	key := recv.Name + "." + member.Name + "<" + strings.Join(said, ", ") + ">"
	if made, ok := m.madeMethods[key]; ok {
		return made, false
	}
	name = ast.CopyName(member.Name, mangleTypes(said))
	for n, base := 2, name; m.madeNames[name]; n++ {
		// Two lists of types may be written the same: [Int]? and [Int?]
		name = fmt.Sprintf("%s_%d", base, n)
	}
	m.madeNames[name] = true
	cloner := &ast.Cloner{Types: subst}
	copy := cloner.Fn(n.pristine)
	copy.Name, copy.TypeParams, copy.CopyOf = name, nil, n.method.Name
	n.impl.Methods = append(n.impl.Methods, copy)
	m.madeMethods[key] = name
	return name, true
}

// mangleTypes writes types as a part of a name: what is not a letter or
// a digit an underscore.
func mangleTypes(said []string) string {
	var b strings.Builder
	for _, c := range strings.Join(said, ",") {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
			b.WriteRune(c)
		} else {
			b.WriteRune('_')
		}
	}
	return b.String()
}
