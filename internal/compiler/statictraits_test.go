package compiler

import (
	"strings"
	"testing"

	"github.com/qoqiflow/qoqi/internal/errors"
)

// A trait may ask for a static fn: each type that implements it writes
// its own, called on the type, and found through reflection by a program
// that knows the type only by its trait.
func TestStaticFnsOfTraits(t *testing.T) {
	expectModulesOutput(t, sources{
		"main.qi": `import std.reflect;
import other.{Parse, Grams};

struct Cents { n: Int; }

impl Parse for Cents {
    fn name() -> String { return "cents"; }
    static fn parse(text: String) -> Cents { return Cents { n: text.parseInt() ?? 0 }; }
}

fn parsed(type: reflect.Type, text: String) -> Any {
    return type.method("parse")!.call(null, [text]).expect("a parse");
}

fn main() -> Int {
    let c = Cents.parse("42");
    let g = Grams.parse("7");
    let named: Parse = c;
    println(c.n, g.g, named.name());
    println(parsed(reflect.typeOf<Cents>(), "5"), parsed(reflect.typeOf<Grams>(), "6"));
    let method = reflect.typeOf<Grams>().method("parse")!;
    println(method.isStatic(), method.isPublic());
    return 0;
}
`,
		// In another module, the static fn of a trait is called as a pub one
		"other.qi": `pub trait Parse {
    fn name() -> String;
    static fn parse(text: String) -> Self;
}

pub struct Grams { g: Int; }

impl Parse for Grams {
    fn name() -> String { return "grams"; }
    static fn parse(text: String) -> Grams { return Grams { g: text.parseInt() ?? 0 }; }
}
`,
	}, "42 7 cents\n{n: 5} {g: 6}\ntrue true\n")
}

func TestStaticFnsOfTraitsErrors(t *testing.T) {
	const trait = `
		trait Parse {
			fn name() -> String;
			static fn parse(text: String) -> Self;
		}
		struct Cents { n: Int; }
	`
	tests := []struct {
		name string
		src  string
		code string
		want string
	}{
		{"a static fn not written", `impl Parse for Cents { fn name() -> String { return ""; } }`,
			"E2012", "implementation missing required method 'parse' from trait 'Parse'"},
		{"a method where the trait asks for a static fn", `impl Parse for Cents {
				fn name() -> String { return ""; }
				fn parse(text: String) -> Cents { return Cents { n: 1 }; }
			}`, "E2013", "'parse' is a method here, and a static fn in trait 'Parse'"},
		{"a static fn where the trait asks for a method", `impl Parse for Cents {
				static fn name() -> String { return ""; }
				static fn parse(text: String) -> Cents { return Cents { n: 1 }; }
			}`, "E2013", "'name' is a static fn here, and a method in trait 'Parse'"},
		{"a static fn of another signature", `impl Parse for Cents {
				fn name() -> String { return ""; }
				static fn parse(text: Int) -> Cents { return Cents { n: text }; }
			}`, "E2013", "parameter 'text' has type Int, trait requires String"},
		{"a static fn called on a value", `impl Parse for Cents {
				fn name() -> String { return ""; }
				static fn parse(text: String) -> Cents { return Cents { n: 1 }; }
			}
			fn f(p: Parse) { let x = p.parse("1"); }`, "E2015", "'parse' is a static fn of trait Parse: it is called on a type that implements it"},
		{"a static fn of a trait with a body", `trait Make { static fn make() -> Self { return panic("no"); } }`,
			"E2013", "static fn 'make' of trait 'Make' has a body"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			errs := errors.NewHandler()
			Compile(trait+tt.src+"\nfn main() {}\n", "test.qi", errs)
			for _, d := range errs.Diagnostics {
				if d.Code == tt.code && strings.Contains(d.Message, tt.want) {
					return
				}
			}
			t.Errorf("expected %s containing %q, got %v", tt.code, tt.want, errs.Diagnostics)
		})
	}
}
