package vm

// TypeDecl is what a program tells the runtime of a struct or an enum it
// looks at as a value (see std.reflect): the types of its fields, their
// default values and its annotations. Only the types a program reaches
// through reflection are told, by the code of the type (see
// types/reflect.go): "Point", "std.dict.Dict<Int>".
//
// A default value, or the value of an annotation, is made by a function
// of the program that takes nothing: its name is given here.
type TypeDecl struct {
	Code        string
	Name        string   // The struct or the enum, without type arguments
	Args        []string // The codes of its type arguments
	Enum        bool
	Annotations []string // The functions that make its annotations
	Fields      []FieldDecl
	Variants    []VariantDecl

	// Told when the program asks for them (reflect.Type.methods()): the
	// methods of the type, and the traits it implements
	Methods []MethodDecl
	Traits  []string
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
