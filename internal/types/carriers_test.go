package types

import (
	"strings"
	"testing"
)

// A constant may call a const fn with constants, and a const fn called
// with values of the program is an ordinary call.
func TestConstFnsAccepted(t *testing.T) {
	tests := []struct {
		name string
		src  string
	}{
		{"a function of the program", `const fn twice(n: Int) -> Int { return n * 2; }
			const SIZE = twice(21);
			fn main() -> Int { let n = 4; return twice(n) + SIZE; }`},
		{"methods of an enum, chained", `enum Model { Named(String), Short(Model, Int), OrElse(Model, Model) }
			impl Model {
				const fn short(tokens: Int) -> Model { return Model.Short(self, tokens); }
				const fn orElse(other: Model) -> Model { return Model.OrElse(self, other); }
			}
			const opus = Model.Named("opus");
			const haiku = Model.Named("haiku").short(800).orElse(opus);
			fn main() -> Int { let m = haiku.short(3); return 0; }`},
		{"a const fn calling another", `const fn twice(n: Int) -> Int { return n * 2; }
			const fn four(n: Int) -> Int { return twice(twice(n)); }
			const N = four(1);`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if msgs, _, _ := checkSource(t, tt.src); len(msgs) != 0 {
				t.Errorf("expected no errors, got %v", msgs)
			}
		})
	}
}

func TestConstFnsRejected(t *testing.T) {
	tests := []struct {
		name string
		src  string
		code string
		want string
	}{
		{"a const fn that calls a function", `fn size() -> Int { return 1; }
			const fn twice() -> Int { return size() * 2; }`, ErrConstFn, "twice is a const fn, and calls size, which is not one"},
		{"a const fn that prints", `const fn noisy(n: Int) -> Int { println(n); return n; }`, ErrConstFn, "calls println"},
		{"a constant given what is worked out", `const fn twice(n: Int) -> Int { return n * 2; }
			fn size() -> Int { return 1; }
			const N = twice(size());`, ErrNotConstant, "has to be known when the program is compiled"},
		{"a method that is not const", `struct P { x: Int; } impl P { fn moved() -> P { return P { x: self.x + 1 }; } }
			const ORIGIN = P { x: 0 }.moved();`, ErrNotConstant, "has to be known when the program is compiled"},
		{"a static fn that is not const", `struct P { x: Int; } impl P { static fn zero() -> P { return P { x: 0 }; } }
			const ORIGIN = P.zero();`, ErrNotConstant, "has to be known when the program is compiled"},
		{"a static const fn that calls a static fn", `struct P { x: Int; } impl P {
				static fn now() -> P { return P { x: 1 }; }
				static const fn zero() -> P { return P.now(); } }`, ErrConstFn, "calls P.now, which is not one"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			diags := checkSourceDiagnostics(t, tt.src)
			for _, d := range diags {
				if d.Code == tt.code && strings.Contains(d.Message, tt.want) {
					return
				}
			}
			t.Errorf("expected %s containing %q, got %v", tt.code, tt.want, diags)
		})
	}
}
