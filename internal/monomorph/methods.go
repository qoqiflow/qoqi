package monomorph

import (
	"fmt"
	"sort"
	"strings"

	"github.com/qoqiflow/qoqi/internal/ast"
	"github.com/qoqiflow/qoqi/internal/types"
)

// Methods made again for the types they are used with.
//
// A method of a generic struct or enum is compiled once, for any type: one
// Box.get serves every Box<T>. That is enough for a method that only
// moves values about. One that reads a type parameter when the program
// runs (ast.Reads: it casts to it, tests for it, asks what it is, calls a
// generic function with it, makes a value of a type that names it) does
// something else for each type, and is made again for each, in two ways:
//
//   - For the type parameters of its impl, by the values. A value of a
//     generic type carries its type with its type arguments (vm.Shape),
//     and every such type the program makes values of is known here: what
//     its struct literals and variants say (ast.StructInitExpr.Made), and
//     the types it looks at as values, which reflection makes values of.
//     The method is made for each: Box.get$Box<Int>, where T is Int. A
//     call finds on the value the one made for its type, whether it is
//     written on a Box<Int>, on a trait the Box implements or on Any; the
//     method compiled for any type remains, for a value whose type
//     arguments nothing says (see vm.chunkCache.methodNamed).
//
//   - For its own type parameters, by the calls: `box.as<Int>()` says
//     them. The method is made for the types each call says, Box.as$Int,
//     and the call goes there. This is for the methods of the type's own
//     impl, called on a value known to be of that type: through a trait,
//     nothing says which method the call is of.
//
// A method of both kinds is made for its own types first, and what is
// made is in turn made for each type of its values.

// template is a method made again for types, with its impl, kept as it
// was before anything of the program was rewritten.
type template struct {
	impl     *ast.ImplDecl
	name     string // The name it is called by
	pristine *ast.FnDecl
}

// instance is a generic struct or enum with type arguments the program
// makes values of: the code its values carry, and the arguments written.
type instance struct {
	code string
	args []*ast.Type
}

// maxNesting is how deep the types a method is made for may be nested. A
// method that makes a value of a larger type of its own (impl<T> Box<T>
// with a wrap() -> Box<Box<T>>) would be made forever: past this depth
// the method compiled for any type serves. That one reads the type
// parameters of its impl from self where it tests, casts or makes a value
// of them (types.selfDescriptor), so what it does is the same.
const maxNesting = 12

// collectTemplates finds the methods made again for types: those of the
// impls of generic structs and enums that read a type parameter of the
// impl, and those of a type's own impl that read one of their own.
func (m *Monomorphizer) collectTemplates() {
	m.params = map[string]int{}
	m.ownTemplates = map[string]map[string]*template{}
	m.typeTemplates = map[string][]*template{}
	m.instances = map[string][]instance{}
	m.instanced = map[string]bool{}
	m.copied = map[string]bool{}
	m.madeOwn = map[string]string{}
	m.madeNames = map[string]bool{}

	for _, decl := range m.prog.Decls {
		switch d := decl.(type) {
		case *ast.StructDecl:
			m.params[d.Name] = len(d.TypeParams)
		case *ast.EnumDecl:
			m.params[d.Name] = len(d.TypeParams)
		}
	}
	for _, decl := range m.prog.Decls {
		impl, ok := decl.(*ast.ImplDecl)
		if !ok {
			continue
		}
		for _, method := range impl.Methods {
			m.collectTemplate(impl, method)
		}
	}
}

// collectTemplate notes a method as one made again for types, if it is.
func (m *Monomorphizer) collectTemplate(impl *ast.ImplDecl, method *ast.FnDecl) {
	if method.Body == nil || len(method.For) > 0 {
		return
	}
	own := map[string]bool{}
	for _, p := range method.TypeParams {
		own[p] = true
	}
	outer := map[string]bool{}
	for _, p := range impl.TypeParams {
		if !own[p] {
			outer[p] = true
		}
	}
	var made *template
	note := func() *template {
		if made == nil {
			made = &template{impl: impl, name: method.Name, pristine: (&ast.Cloner{}).Fn(method)}
		}
		return made
	}
	if impl.TraitName == "" && ast.ReadsAny(method.Body, own) {
		if m.ownTemplates[impl.StructName] == nil {
			m.ownTemplates[impl.StructName] = map[string]*template{}
		}
		m.ownTemplates[impl.StructName][method.Name] = note()
	}
	if n := m.params[impl.StructName]; n > 0 && n == len(impl.TypeParams) && ast.ReadsAny(method.Body, outer) {
		m.typeTemplates[impl.StructName] = append(m.typeTemplates[impl.StructName], note())
	}
}

// eachBody calls visit for every function of the program that is compiled
// as it is written, with the type parameters in scope in it: what a type
// written there must not name to be known.
func (m *Monomorphizer) eachBody(visit func(body ast.Node, inScope map[string]bool)) {
	scope := func(lists ...[]string) map[string]bool {
		names := map[string]bool{}
		for _, list := range lists {
			for _, name := range list {
				names[name] = true
			}
		}
		return names
	}
	// What is made here is visited the next time, when it is in the program
	decls := append([]ast.Decl(nil), m.prog.Decls...)
	for _, decl := range decls {
		switch d := decl.(type) {
		case *ast.FnDecl:
			if d.Body != nil {
				visit(d.Body, scope(d.TypeParams))
			}
		case *ast.ImplDecl:
			for _, method := range append([]*ast.FnDecl(nil), d.Methods...) {
				if method.Body == nil {
					continue
				}
				if len(method.For) > 0 {
					// The type parameters of the impl are said in it
					visit(method.Body, scope(method.TypeParams))
				} else {
					visit(method.Body, scope(d.TypeParams, method.TypeParams))
				}
			}
		case *ast.StructDecl:
			if len(d.TypeParams) == 0 {
				for _, field := range d.Fields {
					if field.Default != nil {
						visit(field.Default, nil)
					}
				}
			}
		case *ast.ConstDecl:
			// const G = H<Float> {}: made as any other value
			if d.Value != nil {
				visit(d.Value, nil)
			}
		}
	}
}

// specializeOwn makes, for the calls that say the types of a method that
// reads its own type parameters, the method for these types, and sends
// the calls there. It says whether it made any.
func (m *Monomorphizer) specializeOwn() bool {
	made := false
	m.eachBody(func(body ast.Node, inScope map[string]bool) {
		ast.Walk(body, func(e ast.Expr) {
			member, ok := e.(*ast.MemberExpr)
			if !ok || member.Receiver == nil || len(member.TypeArgs) == 0 {
				return
			}
			for _, arg := range member.TypeArgs {
				if ast.Mentions(arg, inScope) || nesting(arg) > maxNesting {
					return
				}
			}
			if name, fresh := m.ownCopy(member); name != "" {
				member.Name, member.TypeArgs = name, nil
				made = made || fresh
			}
		}, func(ast.Stmt) {})
	})
	return made
}

// ownCopy is the name of the method made for the types a call says, made
// if it was not: "" when the method is not one made again for its own
// types.
func (m *Monomorphizer) ownCopy(member *ast.MemberExpr) (name string, fresh bool) {
	recv := member.Receiver
	for recv.Kind == ast.TypeOption && recv.ElemType != nil {
		recv = recv.ElemType
	}
	t := m.ownTemplates[recv.Name][member.Name]
	if t == nil || len(member.TypeArgs) != len(t.pristine.TypeParams) {
		return "", false
	}
	subst := map[string]*ast.Type{}
	var said []string
	for i, p := range t.pristine.TypeParams {
		subst[p] = member.TypeArgs[i]
		said = append(said, member.TypeArgs[i].String())
	}
	key := recv.Name + "." + member.Name + "<" + strings.Join(said, ", ") + ">"
	if made, ok := m.madeOwn[key]; ok {
		return made, false
	}
	name = ast.CopyName(member.Name, mangleTypes(said))
	for n, base := 2, name; m.madeNames[recv.Name+"."+name]; n++ {
		// Two lists of types may be written the same: [Int]? and [Int?]
		name = fmt.Sprintf("%s_%d", base, n)
	}
	m.madeNames[recv.Name+"."+name] = true
	m.madeOwn[key] = name

	copy := (&ast.Cloner{Types: subst}).Fn(t.pristine)
	copy.Name, copy.TypeParams, copy.Bounds, copy.CopyOf = name, nil, nil, t.pristine.Name
	copy.Written = t.impl.StructName + "." + member.Name + "<" + strings.Join(said, ", ") + ">"
	t.impl.Methods = append(t.impl.Methods, copy)
	// What is made may read the type parameters of its impl too: it is
	// then made for each type of its values, as its template is
	m.collectTemplate(t.impl, copy)
	return name, true
}

// instantiate makes, for each generic type the program makes values of,
// the methods that read the type parameters of their impl. It says
// whether it made any.
func (m *Monomorphizer) instantiate() bool {
	note := func(made *ast.Type, inScope map[string]bool) {
		if made == nil || ast.Mentions(made, inScope) {
			return
		}
		m.noteInstance(made)
	}
	m.eachBody(func(body ast.Node, inScope map[string]bool) {
		ast.Walk(body, func(e ast.Expr) {
			switch e := e.(type) {
			case *ast.StructInitExpr:
				note(e.Made, inScope)
			case *ast.MemberExpr:
				note(e.Made, inScope)
			}
		}, func(ast.Stmt) {})
	})

	made := false
	names := make([]string, 0, len(m.instances))
	for name := range m.instances {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		// A template made in this pass is made for the types found so far
		for i := 0; i < len(m.typeTemplates[name]); i++ {
			t := m.typeTemplates[name][i]
			for _, inst := range m.instances[name] {
				made = m.typeCopy(t, inst) || made
			}
		}
	}
	return made
}

// noteInstance notes a generic struct or enum with type arguments, as
// written, as one the program makes values of.
func (m *Monomorphizer) noteInstance(made *ast.Type) {
	if made.Kind != ast.TypeBasic || len(made.Generics) == 0 || m.params[made.Name] != len(made.Generics) {
		return
	}
	if nesting(made) > maxNesting || m.typeInfo.CodeOf == nil {
		return
	}
	code := m.typeInfo.CodeOf(made)
	if code == "" || m.instanced[code] {
		return
	}
	m.instanced[code] = true
	m.instances[made.Name] = append(m.instances[made.Name], instance{code: code, args: made.Generics})
}

// noteDeclared notes the generic types the program looks at as values:
// reflection makes values of them (reflect.Type.make, json.decode).
func (m *Monomorphizer) noteDeclared(info *types.Info) {
	codes := make([]string, 0, len(info.Declared))
	for code := range info.Declared {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	for _, code := range codes {
		if d := info.Declared[code]; d.Self != nil {
			m.noteInstance(d.Self)
		}
	}
}

// typeCopy makes a method for the values of a type, unless it is made
// already: the template with the type parameters of its impl replaced,
// named after the template and the code the values carry.
func (m *Monomorphizer) typeCopy(t *template, inst instance) bool {
	name := ast.CopyName(t.name, inst.code)
	key := t.impl.StructName + "." + name
	if m.copied[key] || len(inst.args) != len(t.impl.TypeParams) {
		return false
	}
	m.copied[key] = true

	subst := map[string]*ast.Type{}
	for i, p := range t.impl.TypeParams {
		subst[p] = inst.args[i]
	}
	for _, p := range t.pristine.TypeParams {
		// A type parameter of its own of the same name is another
		delete(subst, p)
	}
	copy := (&ast.Cloner{Types: subst}).Fn(t.pristine)
	copy.Name, copy.Template = name, t.name
	copy.For = (&ast.Cloner{}).Type(&ast.Type{Kind: ast.TypeBasic, Name: t.impl.StructName, Generics: inst.args}).Generics
	method := t.name
	if t.pristine.Written != "" {
		method = strings.TrimPrefix(t.pristine.Written, t.impl.StructName+".")
	}
	copy.Written = (&ast.Type{Kind: ast.TypeBasic, Name: t.impl.StructName, Generics: inst.args}).String() + "." + method
	if copy.CopyOf == "" {
		copy.CopyOf = t.pristine.Name
	}
	t.impl.Methods = append(t.impl.Methods, copy)
	return true
}

// nesting is how deep a written type is nested: 1 for Int, 2 for [Int]
// and Box<Int>.
func nesting(t *ast.Type) int {
	if t == nil {
		return 0
	}
	deepest := 0
	for _, inner := range append(append(append([]*ast.Type{t.ElemType, t.ReturnType}, t.Generics...), t.UnionTypes...), t.ParamTypes...) {
		if depth := nesting(inner); depth > deepest {
			deepest = depth
		}
	}
	return deepest + 1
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
