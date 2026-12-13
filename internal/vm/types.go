package vm

import "github.com/qoqiflow/qoqi/internal/ir"

// What a program tells the runtime of its types: see internal/ir/types.go.
type (
	TypeDecl    = ir.TypeDecl
	FieldDecl   = ir.FieldDecl
	VariantDecl = ir.VariantDecl
	MethodDecl  = ir.MethodDecl
	ParamDecl   = ir.ParamDecl
	HeldDecl    = ir.HeldDecl
	HeldValue   = ir.HeldValue
	HeldVariant = ir.HeldVariant
)
