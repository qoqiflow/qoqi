package monomorph

import (
	"strings"

	"github.com/qoqiflow/qoqi/internal/ast"
	"github.com/qoqiflow/qoqi/internal/errors"
	"github.com/qoqiflow/qoqi/internal/resolve"
	"github.com/qoqiflow/qoqi/internal/token"
	"github.com/qoqiflow/qoqi/internal/types"
)

// Error codes for monomorphization
const (
	ErrUnboundedGenerics     = "E3001" // Generic function/type used but type arguments cannot be inferred
	ErrInfiniteInstantiation = "E3002" // Recursive generic types causing infinite instantiation
	ErrTypeArgMismatch       = "E3003" // Number of type arguments doesn't match number of type parameters
)

// maxRounds is how many times what is made may make more before the
// program is taken to make ever more: generic functions and methods made
// for types, calling each other. What bounds the types they are made for
// (maxNesting, and the cycles found among generic functions) ends them
// long before.
const maxRounds = 1000

// InstantiationKey uniquely identifies a monomorphized instance.
// We use a string representation for the key to make it comparable.
type InstantiationKey string

// Instantiation tracks a single monomorphized instance.
type Instantiation struct {
	Key      InstantiationKey
	BaseName string
	TypeArgs []types.Type
	Decl     ast.Node // Original generic declaration (*ast.FnDecl or *ast.StructDecl)
	UseSites []ast.Node
}

// MakeInstantiationKey creates an instantiation key from a base name and type arguments.
func MakeInstantiationKey(baseName string, typeArgs []types.Type) InstantiationKey {
	var parts []string
	parts = append(parts, baseName)
	for _, t := range typeArgs {
		parts = append(parts, typeKey(t))
	}
	return InstantiationKey(strings.Join(parts, "::"))
}

// typeKey writes a type with the type arguments of the structs and enums
// in it: first<Box<Int>> and first<Box<String>> are two copies, which
// cast and reflect on different types, though their values are the same
// Box when the program runs.
func typeKey(t types.Type) string {
	switch t := t.(type) {
	case *types.StructType:
		if len(t.TypeArgs) > 0 && len(t.TypeParams) == 0 {
			args := make([]string, len(t.TypeArgs))
			for i, arg := range t.TypeArgs {
				args[i] = typeKey(arg)
			}
			return t.Name + "<" + strings.Join(args, ", ") + ">"
		}
	case *types.ArrayType:
		return "[" + typeKey(t.ElementType) + "]"
	case *types.UnionType:
		members := make([]string, len(t.Types))
		for i, member := range t.Types {
			members[i] = typeKey(member)
		}
		return "(" + strings.Join(members, " | ") + ")"
	case *types.FunctionType:
		params := make([]string, len(t.Params))
		for i, param := range t.Params {
			params[i] = typeKey(param)
		}
		variadic := ""
		if t.IsVariadic {
			variadic = "..."
		}
		return "fn(" + strings.Join(params, ", ") + variadic + ") -> " + typeKey(t.ReturnType)
	}
	return t.String()
}

// MonomorphizationInfo contains information about the monomorphization process.
type MonomorphizationInfo struct {
	// Maps instantiation keys to their generated declarations
	Generated map[InstantiationKey]ast.Node
}

func NewMonomorphizationInfo() *MonomorphizationInfo {
	return &MonomorphizationInfo{
		Generated: make(map[InstantiationKey]ast.Node),
	}
}

// Monomorphizer performs the monomorphization transformation.
type Monomorphizer struct {
	prog         *ast.Program
	typeInfo     *types.Info
	resolveTable *resolve.Table
	errs         *errors.Handler
	sourceLines  map[int]string

	// Tracks all discovered instantiations, and the order they were found
	// in, so that the generated program does not depend on map order
	instantiations map[InstantiationKey]*Instantiation
	order          []InstantiationKey

	// Tracks generated monomorphic functions/types
	generated map[InstantiationKey]ast.Node

	// Original generic declarations (by name)
	generics map[string]ast.Node

	// Tracks which instantiations we're currently generating (for cycle detection)
	generating map[InstantiationKey]bool

	// The methods made again for types (see methods.go): how many type
	// parameters each struct and enum has; the templates of those made for
	// their own types, by struct and name, and the names of what was made,
	// by what it was made for; the templates of those made for the types
	// of the values, by struct, the types the program makes values of, by
	// struct and in the order found, and what was made for them
	params        map[string]int
	ownTemplates  map[string]map[string]*template
	madeOwn       map[string]string
	madeNames     map[string]bool
	typeTemplates map[string][]*template
	instances     map[string][]instance
	instanced     map[string]bool
	copied        map[string]bool

	// The names made of the keys of instances, and the keys of the names:
	// what tells apart two keys that would be written the same
	mangled   map[InstantiationKey]string
	mangledBy map[string]InstantiationKey
}

// NewMonomorphizer creates a new monomorphizer.
func NewMonomorphizer(
	prog *ast.Program,
	typeInfo *types.Info,
	resolveTable *resolve.Table,
	errs *errors.Handler,
) *Monomorphizer {
	return &Monomorphizer{
		prog:           prog,
		typeInfo:       typeInfo,
		resolveTable:   resolveTable,
		errs:           errs,
		sourceLines:    make(map[int]string),
		instantiations: make(map[InstantiationKey]*Instantiation),
		generated:      make(map[InstantiationKey]ast.Node),
		generics:       make(map[string]ast.Node),
		generating:     make(map[InstantiationKey]bool),
	}
}

// SetSourceLines sets the source lines for error reporting.
func (m *Monomorphizer) SetSourceLines(lines map[int]string) {
	m.sourceLines = lines
}

// Monomorphize performs the monomorphization transformation.
// Returns the transformed program and monomorphization info.
func (m *Monomorphizer) Monomorphize() (*ast.Program, *MonomorphizationInfo) {
	// Collect all generic declarations
	m.collectGenerics()
	m.collectTemplates()
	m.rounds()

	// Build the result info
	info := NewMonomorphizationInfo()
	info.Generated = m.generated

	return m.prog, info
}

// Continue makes what the program needs since Monomorphize, with what is
// known of it now: the types it looks at as values, which reflection
// makes values of, have the methods made for the types of their values;
// and the functions the compiler writes for reflection call methods and
// functions that may be made for types (see compiler/reflect.go). It
// works from the declarations as they were before anything was rewritten,
// as the first time. It says whether it made anything.
func (m *Monomorphizer) Continue(typeInfo *types.Info, resolveTable *resolve.Table) (*ast.Program, bool) {
	m.typeInfo, m.resolveTable = typeInfo, resolveTable
	m.noteDeclared(typeInfo)
	return m.prog, m.rounds()
}

// rounds makes generic functions and methods for their types until
// nothing more is made: a method made for its types may call a generic
// function with them, and a function made for its types make a value of
// a type whose methods are then made for it.
func (m *Monomorphizer) rounds() bool {
	any := false
	for round := 0; ; round++ {
		made := m.giveDefaults()
		made = m.specializeOwn() || made
		made = m.instantiate() || made
		before := len(m.generated)

		// Phase 1: Discover all instantiations
		m.discoverInstantiations()

		// Phase 2: Resolve dependencies and determine instantiation order
		orderedKeys := m.resolveDependencies()

		// Phase 3: Generate monomorphized instances
		for _, key := range orderedKeys {
			m.generateInstance(key)
		}

		// Phase 4: Rewrite call sites
		m.rewriteCallSites()

		if m.errs.HasErrors() || !made && len(m.generated) == before {
			break
		}
		any = true
		if round == maxRounds {
			m.errs.ReportErrorFromToken(ErrInfiniteInstantiation,
				"the generic functions and methods of the program are made for ever more types",
				token.Token{}, m.sourceLines)
			break
		}
	}
	return any
}

// collectGenerics collects all generic function and struct declarations.
func (m *Monomorphizer) collectGenerics() {
	for _, decl := range m.prog.Decls {
		switch d := decl.(type) {
		case *ast.FnDecl:
			if len(d.TypeParams) > 0 {
				// As it is now: what it is made from, again in each round,
				// before its calls are rewritten
				m.generics[d.Name] = (&ast.Cloner{}).Fn(d)
			}
		case *ast.StructDecl:
			if len(d.TypeParams) > 0 {
				m.generics[d.Name] = d
			}
		}
	}
}
