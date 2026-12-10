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
