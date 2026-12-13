package compiler

import (
	"strings"
	"testing"

	"github.com/qoqiflow/qoqi/internal/errors"
)

// An operator on structs whose method is a const fn makes a constant, as
// the call of that method does: made once, the first time it is used.
func TestConstantsMadeWithOperators(t *testing.T) {
	expectOutput(t, `
		import std.ops.{Add, Subtract, Ordered};

		struct Cents { n: Int; }
		impl Add for Cents { const fn plus(o: Cents) -> Cents { return Cents { n: self.n + o.n }; } }
		impl Subtract for Cents { const fn minus(o: Cents) -> Cents { return Cents { n: self.n - o.n }; } }
		impl Ordered for Cents { const fn compare(o: Cents) -> Int { return self.n - o.n; } }

		const fn twice(c: Cents) -> Cents { return c + c; }

		const PRICE = Cents { n: 1999 };
		const FEE = Cents { n: 250 };
		const TOTAL = PRICE + FEE - Cents { n: 49 };
		const DOUBLE = twice(TOTAL);
		const DEAR = PRICE > FEE;
	`, `
		println(TOTAL.n, DOUBLE.n, DEAR);
		let c = Cents { n: 1 };
		println(twice(c).n);
	`, "2200 4400 true\n2\n")
}

func TestConstantsMadeWithOperatorsErrors(t *testing.T) {
	const decls = `
		import std.ops.{Add};
		struct Cents { n: Int; }
		impl Add for Cents { fn plus(o: Cents) -> Cents { return Cents { n: self.n + o.n }; } }
	`
	tests := []struct {
		name string
		src  string
		code string
		want string
	}{
		{"an operator whose method is not a const fn", `const TOTAL = Cents { n: 1 } + Cents { n: 2 };`,
			"E2032", "+ calls plus, which is not a const fn"},
		{"a const fn that calls one through an operator", `const fn twice(c: Cents) -> Cents { return c + c; }`,
			"E2051", "twice is a const fn, and + calls plus, which is not one"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			errs := errors.NewHandler()
			Compile(decls+tt.src+"\nfn main() {}\n", "test.qi", errs)
			for _, d := range errs.Diagnostics {
				if d.Code == tt.code && strings.Contains(d.Message, tt.want) {
					return
				}
			}
			t.Errorf("expected %s containing %q, got %v", tt.code, tt.want, errs.Diagnostics)
		})
	}
}
