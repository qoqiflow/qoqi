package parser

import (
	"strings"
	"testing"

	"github.com/qoqiflow/qoqi/internal/ast"
	"github.com/qoqiflow/qoqi/internal/errors"
)

// TestParseAnnotations checks where annotations are written and what each
// is: a struct literal, `@Skip` alone being `Skip { }`.
func TestParseAnnotations(t *testing.T) {
	src := `
@Annotation { on: [Target.Field] }
@Note
pub struct Key { name: String; }

struct Issue {
    @json.Key { name: "issue_key" }
    @Skip
    key: String;
    labels: [String] = [];
}

impl Issue {
    @Mark { level: 2 }
    pub fn go() {}
}

@Mark
fn main() {}

@Kind enum Color { Red }

@Box<Int> { value: 1 } struct Boxed {}
`
	errs := errors.NewHandler()
	prog := Parse(src, "test.qi", errs)
	for _, d := range errs.Diagnostics {
		t.Fatalf("unexpected diagnostic:\n%s", d.String())
	}

	written := func(list []ast.Expr) string {
		var parts []string
		for _, e := range list {
			parts = append(parts, strings.Join(strings.Fields(e.String()), " "))
		}
		return strings.Join(parts, " | ")
	}
	var got []string
	for _, decl := range prog.Decls {
		switch d := decl.(type) {
		case *ast.StructDecl:
			got = append(got, d.Name+": "+written(d.Annotations))
			for _, f := range d.Fields {
				got = append(got, d.Name+"."+f.Name+": "+written(f.Annotations))
			}
		case *ast.FnDecl:
			got = append(got, d.Name+": "+written(d.Annotations))
		case *ast.EnumDecl:
			got = append(got, d.Name+": "+written(d.Annotations))
		case *ast.ImplDecl:
			for _, m := range d.Methods {
				got = append(got, d.StructName+"."+m.Name+": "+written(m.Annotations))
			}
		}
	}
	want := []string{
		"Key: Annotation { on: [Target.Field] } | Note { }",
		"Key.name: ",
		"Issue: ",
		`Issue.key: json.Key { name: "issue_key" } | Skip { }`,
		"Issue.labels: ",
		"Issue.go: Mark { level: 2 }",
		"main: Mark { }",
		"Color: Kind { }",
		"Boxed: Box<Int> { value: 1 }",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("want\n%s\ngot\n%s", strings.Join(want, "\n"), strings.Join(got, "\n"))
	}
}

func TestAnnotationMistakes(t *testing.T) {
	tests := []struct {
		name string
		src  string
		msg  string
	}{
		{"before an import", "@Note\nimport std.math;", "import"},
		{"before a constant", "@Note\nconst A = 1;", "only a struct, a field, a function or an enum has annotations"},
		{"a value that is not a name", "@1 struct S { }", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			errs := errors.NewHandler()
			Parse(tt.src, "test.qi", errs)
			if !errs.HasErrors() {
				t.Fatal("expected a diagnostic, got none")
			}
			if d := errs.Diagnostics[0]; !strings.Contains(d.Message, tt.msg) {
				t.Errorf("expected a message containing %q, got %q", tt.msg, d.Message)
			}
		})
	}
}
