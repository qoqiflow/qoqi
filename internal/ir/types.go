package ir

// TypeDecl is what a program tells the runtime of a struct or an enum it
// looks at as a value (see std.reflect), by the code of the type (see
// types/reflect.go): "Point", "std.dict.Dict<Int>". Looked says all that
// reflection reads is told: the types of its fields, their default values
// and its annotations. One found once the program is compiled is told by
// its fields alone.
//
// A default value, or the value of an annotation, is made by a function
// of the program that takes nothing: its name is given here.
type TypeDecl struct {
	Code   string
	Name   string   // The struct or the enum, without type arguments
	Args   []string // The codes of its type arguments
	Enum   bool
	Looked bool // Reached through std.reflect

	Annotations []string // The functions that make its annotations
	Fields      []FieldDecl
	Variants    []VariantDecl

	// Told when the program asks for them (reflect.Type.methods()): the
	// methods of the type, and the traits it implements
	Methods []MethodDecl
	Traits  []string

	// The function that reads a value of it from JSON, when it implements
	// std.json.Decode: it calls Type.fromJson. "" if none
	Reader string
}

// FieldDecl is a field of a struct.
type FieldDecl struct {
	Name        string
	Code        string
	Private     bool
	Default     string // The function that makes its default value, "" if none
	Annotations []string
}

// VariantDecl is a variant of an enum, with the codes of its values.
type VariantDecl struct {
	Name   string
	Values []string
}

// MethodDecl is a method of a struct or an enum, or a function of its type
// (static), with the codes of its parameters and of what it returns.
type MethodDecl struct {
	Name    string
	Params  []ParamDecl
	Returns string
	Static  bool
	Public  bool   // pub, or of a trait
	Generic bool   // with type parameters of its own
	Trait   string // The trait it is of, "" for one of the type's own

	// The function that calls it, given the value it is called on (null
	// for a static one) and an array of its arguments: "" when it cannot
	// be called so, generic or not pub outside the program's own module
	Call string
}

// ParamDecl is a parameter of a method.
type ParamDecl struct {
	Name string
	Code string
}

// HeldDecl is what a program tells the runtime of a generic struct or
// enum, by its name, for the tests of values against its types: what its
// fields, or the values of its variants, hold, as codes in which $0, $1
// stand for its type parameters ("[$0]", "?Nest<[$0]>"). Of a value whose
// type arguments nothing says, what it holds is tested against the codes
// these give for the type asked (see internal/wasmrt/cast.go). Only what names a type
// parameter is told.
type HeldDecl struct {
	Name     string
	Params   int
	Enum     bool
	Fields   []HeldValue
	Variants []HeldVariant
}

// HeldValue is a field of a generic struct, or a value of a variant by
// its place ("0"), and the code of what it holds.
type HeldValue struct {
	Name string
	Code string
}

// HeldVariant is a variant of a generic enum, with what its values hold.
type HeldVariant struct {
	Name   string
	Values []HeldValue
}

// CallerTarget and CallerUntestable are what the function the compiler
// writes to call a method answers of an argument it refuses, beside its
// position (see compiler/reflect.go): the value the method is called on,
// or a type no test tells.
const (
	CallerTarget     = -1
	CallerUntestable = -2
)
