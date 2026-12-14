package compiler

import (
	"strings"
	"testing"

	"github.com/qoqiflow/qoqi/internal/errors"
)

// A constant made by const fns is made once, the first time the program
// uses it, as a struct is; a const fn called with values of the program
// is an ordinary call.
func TestConstFns(t *testing.T) {
	expectOutput(t, `
		import std.time;

		enum Per { Hour, Day }
		enum Model { Named(String), Short(Model, Int), OrElse(Model, Model), Budgeted(Model, Float, Per) }

		impl Model {
			pub const fn short(tokens: Int) -> Model { return Model.Short(self, tokens); }
			pub const fn orElse(other: Model) -> Model { return Model.OrElse(self, other); }
			pub const fn budget(dollars: Float, per: Per) -> Model { return Model.Budgeted(self, dollars, per); }

			fn describe() -> String {
				match self {
					case Named(name): { return name; }
					case Short(inner, tokens): { return "${inner.describe()} in ${tokens} tokens"; }
					case OrElse(first, second): { return "${first.describe()}, else ${second.describe()}"; }
					case Budgeted(inner, dollars, _): { return "${inner.describe()}, ${dollars}$ a day"; }
				}
			}
		}

		const fn twice(n: Int) -> Int { return n * 2; }

		struct Point { x: Int; y: Int; }
		impl Point {
			pub static const fn at(x: Int) -> Point { return Point { x: x, y: 0 }; }
			const static fn zero() -> Point { return Point.at(0); }
		}
		const ORIGIN = Point.zero();
		const THREE = Point.at(twice(1) + 1);

		const opus = Model.Named("opus");
		const haiku = Model.Named("haiku").short(twice(400)).orElse(opus).budget(20.0, Per.Day);
		const LONG = 6.hours();
		const SIZE = twice(21);
	`, `
		println(haiku.describe());
		println(LONG.inMinutes(), SIZE);
		println(ORIGIN.x, THREE.x, Point.at(5).x);
		let n = 3;
		println(opus.short(twice(n)).describe());
	`, "haiku in 800 tokens, else opus, 20$ a day\n360 42\n0 3 5\nopus in 6 tokens\n")
}

// The helpers of the library that only compute are const fns: durations,
// numbers, texts, encodings, options, results and arrays that are built
// without a function passed in. A constant can be made with them.
func TestConstantsMadeWithTheLibrary(t *testing.T) {
	expectOutput(t, `
		import std.time;
		import std.math;
		import std.encoding;

		const RETENTION = 5.days();
		const GRACE = 90.minutes() + 30.seconds();
		const SHOUT = "  hello  ".trim().upper();
		const PARTS = "a,b,c".split(",");
		const SLUG = "Hello World".lower().replace(" ", "-");
		const PADDED = "7".padLeft(3, "0");
		const ROOT = 16.0.sqrt();
		const LIMIT = 10.clamp(0, 5);
		const TOKEN = encoding.toBase64("qoqi");
		const SECOND = [3, 1, 2].reversed().first();
		const NAME = "ada".capitalize();
	`, `
		println(RETENTION.inHours(), GRACE.inSeconds());
		println(SHOUT, PARTS.len(), SLUG, PADDED);
		println(ROOT, LIMIT, TOKEN, SECOND ?? 0, NAME);
	`, "120 5430\nHELLO 3 hello-world 007\n4 5 cW9xaQ== 2 Ada\n")
}

// What only reaches outside the program is not a const fn, and cannot make
// a constant: the time it is now. Nor can an operator a trait gives a
// meaning with a method that is not a const fn.
func TestConstantsNotMadeWithTheLibrary(t *testing.T) {
	for _, src := range []string{
		"import std.time;\nconst NOW = time.now();\nfn main() -> Int { return 0; }\n",
		"import std.time;\nconst LATER = 2.days().fromNow();\nfn main() -> Int { return 0; }\n",
		"import std.ops.{Add};\nstruct Money { cents: Int; }\nimpl Add for Money { fn plus(other: Money) -> Money { return Money { cents: self.cents + other.cents }; } }\nconst TWO = Money { cents: 1 } + Money { cents: 1 };\nfn main() -> Int { return 0; }\n",
	} {
		errs := errors.NewHandler()
		Compile(src, "test.qi", errs)
		if !errs.HasErrors() {
			t.Errorf("expected an error for:\n%s", src)
		}
	}
}

// An open step is called with what carries it out, after `by`; `by` goes
// with nothing else.
func TestCarrierErrors(t *testing.T) {
	const decls = `
		import std.flow.{Call, Carrier};
		import std.json.{Json};
		struct Echo { word: String; }
		impl Carrier for Echo {
			fn carry(call: Call) -> Result<Json, String> { return Ok(Json.Null); }
		}
		step fn hello(name: String) -> String;
		step fn plain(name: String) -> String { return name; }
	`
	tests := []struct {
		name string
		src  string
		code string
		want string
	}{
		{"an open step called without its carrier", `fn main() { let a = hello("ada"); }`, "E2050", "hello is an open step: its call says what carries it out"},
		{"a step with a body called by a carrier", `fn main() { let a = plain("ada") by Echo { word: "hi" }; }`, "E2050", "`by` after a call says what carries out an open step"},
		{"a carrier that is not one", `fn main() { let a = hello("ada") by 3; }`, "E2036", "Int does not implement Carrier"},
		{"a carrier that is not data", `struct Live { answer: fn() -> Json; }
			impl Carrier for Live {
				fn carry(call: Call) -> Result<Json, String> { return Ok(self.answer()); }
			}
			fn main() { let a = hello("ada") by Live { answer: () -> Json.Null }; }`, "F0004", "what carries out hello is kept with the flow, and has to be data: Live is a function"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			errs := errors.NewHandler()
			Compile(decls+tt.src, "test.qi", errs)
			for _, d := range errs.Diagnostics {
				if d.Code == tt.code && strings.Contains(d.Message, tt.want) {
					return
				}
			}
			t.Errorf("expected %s containing %q, got %v", tt.code, tt.want, errs.Diagnostics)
		})
	}
}
