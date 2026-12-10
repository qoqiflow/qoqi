package types

import (
	"fmt"
	"strings"

	"github.com/qoqiflow/qoqi/internal/ast"
)

// Annotations: `@Key { name: "issue_key" }` before a field.
//
// An annotation is a value: a struct literal written after an @, made of
// constants as the value of a `const` is, which a program reads back
// through std.reflect. The struct is one declared as an annotation, by an
// annotation of its own:
//
//	@Annotation { on: [Target.Field] }
//	pub struct Key { name: String; }
//
// std.reflect.Annotation is one by definition, the one name the compiler
// knows; that it is annotated itself says only where it goes. What it
// holds, where the struct may be written (on) and whether twice on one
// declaration (repeatable), is read here from its literal.

// ErrAnnotation is an annotation that is not one, or is where it does not go.
const ErrAnnotation = "E2048"

// AnnotationStruct is the struct that makes a struct an annotation.
const AnnotationStruct = "std.reflect.Annotation"

// The targets of an annotation, as std.reflect.Target names them.
const (
	TargetStruct   = "Struct"
	TargetField    = "Field"
	TargetFunction = "Function"
	TargetEnum     = "Enum"
)

// checkDeclAnnotations checks the annotations of a declaration, and of its
// fields or methods.
func (c *Checker) checkDeclAnnotations(decl ast.Decl) {
	switch d := decl.(type) {
	case *ast.FnDecl:
		c.checkAnnotations(d.Annotations, TargetFunction)
	case *ast.StructDecl:
		c.checkAnnotations(d.Annotations, TargetStruct)
		for _, field := range d.Fields {
			c.checkAnnotations(field.Annotations, TargetField)
		}
	case *ast.EnumDecl:
		c.checkAnnotations(d.Annotations, TargetEnum)
	case *ast.ImplDecl:
		for _, method := range d.Methods {
			c.checkAnnotations(method.Annotations, TargetFunction)
		}
	}
}

// checkAnnotations checks the annotations written on one declaration.
func (c *Checker) checkAnnotations(list []ast.Expr, target string) {
	seen := map[string]bool{}
	for _, annotation := range list {
		literal, ok := annotation.(*ast.StructInitExpr)
		if !ok {
			c.checkExpr(annotation)
			c.errorfWithSuggestion(annotation.Token(), ErrAnnotation,
				"Write a struct after the @: @Name { field: value }, or @Name when every field has a value of its own",
				"an annotation is a value of a struct")
			continue
		}

		typ := c.checkExpr(literal)
		c.annotating = true
		c.checkConstantExpr(literal)
		c.annotating = false
		st, ok := typ.(*StructType)
		if !ok {
			continue // What is wrong with the literal was said
		}
		if st.Name == AnnotationStruct {
			c.checkMetaAnnotation(literal)
		}
		decl := c.structs[st.Name]
		meta, isAnnotation := c.annotationOf(decl)
		if !isAnnotation {
			c.errorfWithSuggestion(literal.Token(), ErrAnnotation,
				fmt.Sprintf("Declare it as one: @Annotation pub struct %s { ... }, with import std.reflect.{Annotation};", shortName(st.Name)),
				"%s is not an annotation", describe(st))
			continue
		}

		if targets := annotationTargets(meta); targets != nil && !targets[target] {
			var allowed []string
			for _, t := range []string{TargetStruct, TargetField, TargetFunction, TargetEnum} {
				if targets[t] {
					allowed = append(allowed, strings.ToLower(t))
				}
			}
			c.errorfWithSuggestion(literal.Token(), ErrAnnotation,
				"Move it to "+orList(allowed)+", or add Target."+target+" to the on of its @Annotation",
				"@%s goes on %s, not on a %s", shortName(st.Name), orList(allowed), strings.ToLower(target))
			continue
		}

		if seen[st.Name] && !annotationRepeatable(meta) {
			c.errorfWithSuggestion(literal.Token(), ErrAnnotation,
				"Write it once, or declare it with @Annotation { repeatable: true }",
				"@%s is written twice here", shortName(st.Name))
		}
		seen[st.Name] = true
	}
}

// checkMetaAnnotation checks that what @Annotation says is written so it
// can be read here, before the program runs: on as an array of targets,
// repeatable as true or false.
func (c *Checker) checkMetaAnnotation(meta *ast.StructInitExpr) {
	if on, ok := meta.Fields["on"]; ok {
		literal, isArray := on.(*ast.ArrayLiteralExpr)
		written := isArray
		if isArray {
			for _, elem := range literal.Elements {
				switch elem.(type) {
				case *ast.MemberExpr, *ast.Ident:
				default:
					written = false
				}
			}
		}
		if !written {
			c.errorfWithSuggestion(on.Token(), ErrAnnotation,
				"Write the targets themselves: on: [Target.Field, Target.Struct]",
				"the on of @Annotation is written as an array of targets, which the compiler reads")
		}
	}
	if repeatable, ok := meta.Fields["repeatable"]; ok {
		if literal, isLiteral := repeatable.(*ast.Literal); !isLiteral || literal.Value != "true" && literal.Value != "false" {
			c.errorfWithSuggestion(repeatable.Token(), ErrAnnotation,
				"Write repeatable: true or repeatable: false",
				"the repeatable of @Annotation is written as true or false, which the compiler reads")
		}
	}
}

// annotationOf returns the @Annotation literal a struct is declared with,
// and whether the struct is an annotation: std.reflect.Annotation is one,
// with or without it.
func (c *Checker) annotationOf(decl *ast.StructDecl) (*ast.StructInitExpr, bool) {
	if decl == nil {
		return nil, false
	}
	for _, annotation := range decl.Annotations {
		if literal, ok := annotation.(*ast.StructInitExpr); ok && literal.Name == AnnotationStruct {
			return literal, true
		}
	}
	return nil, decl.Name == AnnotationStruct
}

// annotationTargets reads, from the literal of @Annotation, where the
// annotation goes; nil for anywhere: the field left out, or written in a
// way that cannot be read here.
func annotationTargets(meta *ast.StructInitExpr) map[string]bool {
	if meta == nil {
		return nil
	}
	on, ok := meta.Fields["on"].(*ast.ArrayLiteralExpr)
	if !ok {
		return nil
	}
	targets := map[string]bool{}
	for _, elem := range on.Elements {
		switch e := elem.(type) {
		case *ast.MemberExpr:
			targets[e.Name] = true
		case *ast.Ident:
			targets[shortName(e.Name)] = true
		default:
			return nil
		}
	}
	return targets
}

// annotationRepeatable reads whether the annotation may be written several
// times on one declaration.
func annotationRepeatable(meta *ast.StructInitExpr) bool {
	if meta == nil {
		return false
	}
	literal, ok := meta.Fields["repeatable"].(*ast.Literal)
	return ok && literal.Value == "true"
}

// shortName is a name without its module: Key for std.json.Key.
func shortName(name string) string {
	return name[strings.LastIndex(name, ".")+1:]
}

// orList writes names as "a field", "a struct or a field".
func orList(list []string) string {
	names := make([]string, len(list))
	for i, name := range list {
		names[i] = "a " + name
	}
	if len(names) <= 1 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}
