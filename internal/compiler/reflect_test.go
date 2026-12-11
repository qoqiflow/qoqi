package compiler

import (
	"bytes"
	"strings"
	"testing"

	"github.com/qoqiflow/qoqi/internal/errors"
	"github.com/qoqiflow/qoqi/internal/vm"
)

// TestReflection checks types as values: what std.reflect says of a
// struct, an enum and the types built in, the default values and the
// annotations the program carries, and values made from them.
func TestReflection(t *testing.T) {
	expectOutput(t, `
		import std.reflect;
		import std.reflect.{Annotation, Target, Kind, Shape};

		@Annotation { on: [Target.Field, Target.Struct] }
		struct Label { text: String = "none"; }

		@Annotation { on: [Target.Field] }
		struct Hidden {}

		@Label { text: "an issue" }
		struct Issue {
			@Label { text: "the key" }
			@Hidden
			key: String;
			labels: [String] = ["new"];
			priv secret: Int = 7;
			points: Float?;
			counts: Dict<Int> = {};
		}

		struct Box<T> { items: [T] = []; size: Int = 0; }
		struct Either { value: Int | String; }
		enum Shape2 { Circle(Float), Empty }
	`, `
		let issue = reflect.typeOf<Issue>();
		println(issue, issue.kind(), issue.name(), issue.annotation<Label>()?.text);
		for field in issue.fields() {
			println(field.name, field.type, field.type.kind(), field.hasDefault(), field.isPrivate(), field.annotations().len(), field.annotation<Label>()?.text, field.annotation<Hidden>() != null);
		}
		println(issue.fields()[1].defaultValue(), issue.fields()[0].defaultValue());

		// A priv field has its default, whatever it is given
		let made = issue.make(["MC-1", ["a"], 99, 2.5, issue.fields()[4].defaultValue()]) as Issue;
		println(made.key, made.labels, made.points, made.counts.len());
		println(issue.fields()[0].get(made), issue.fields()[2].get(made));
		match reflect.shapeOf(made) {
			case Shape.Struct(name, fields): { println(name, fields.keys()); }
			default: {}
		}

		// Types built in, and made of others
		println(reflect.typeOf<[Int?]>(), reflect.typeOf<[Int?]>().element(), reflect.typeOf<[Int?]>().element()!.element());
		let either = reflect.typeOf<Either>().fields()[0].type;
		println(reflect.typeOf<Dict<Int>>().name(), reflect.typeOf<Dict<Int>>().args(), either, either.kind(), either.args());
		println(reflect.typeOf<Box<Int>>(), reflect.typeOf<Box<Int>>().fields()[0].type, reflect.typeOf<Box<String>>().fields()[0].type);
		let box = reflect.typeOf<Box<Int>>();
		println((box.make([box.fields()[0].defaultValue(), 3]) as Box<Int>).size);
		let shape = reflect.typeOf<Shape2>();
		println(shape.kind(), shape.variants().map(v -> "${v.name}${v.values}"), shape.variant("Circle", [1.5]) as Shape2, shape.variant("Empty", []) as Shape2);
		println(reflect.typeOf<Issue>() == issue, reflect.typeOf<String>().fields().len(), reflect.typeOf<Bool>().kind() == Kind.Bool);
	`, `Issue Struct Issue an issue
key String String false false 2 the key true
labels [String] Array true false 0 null false
secret Int Int true true 0 null false
points Float? Optional false false 0 null false
counts std.dict.Dict<Int> Struct true false 0 null false
["new"] null
MC-1 ["a"] 2.5 0
MC-1 null
Issue ["counts", "key", "labels", "points"]
[Int?] Int? Int
std.dict.Dict [Int] Int | String Union [Int, String]
Box<Int> [Int] [String]
3
Enum ["Circle[Float]", "Empty[]"] Circle(1.5) Empty
true 0 true
`)
}

// TestDecode checks json.decode: structs filled by the names of their
// fields, what a missing key or a null gives, and where an error is.
func TestDecode(t *testing.T) {
	expectOutput(t, `
		import std.json.{Json};

		struct Status { name: String; }
		struct Fields { summary: String; status: Status?; points: Float = 0.0; }
		struct Issue {
			key: String;
			fields: Fields;
			labels: [String] = [];
			counts: Dict<Int> = {};
			raw: Json?;
			done: Bool = false;
		}
		struct Node { name: String; children: [Node] = []; }
		struct Either { value: Int | String; }
	`, `
		let text = """
			{"key": "MC-1", "extra": 3, "fields": {"summary": "fix it", "status": {"name": "Open"}, "points": 2},
			 "labels": ["a", "b"], "counts": {"x": 1}, "raw": {"any": [1]}}
			""";
		let issue = json.decode<Issue>(text).value()!;
		println(issue.key, issue.fields.summary, issue.fields.status?.name ?? "none", issue.fields.points, issue.labels, issue.counts, issue.raw, issue.done);
		let bare = json.decode<Issue>("{\"key\": \"MC-2\", \"fields\": {\"summary\": \"s\", \"status\": null}}").value()!;
		println(bare.key, bare.fields.status, bare.labels, bare.counts, bare.raw, bare.fields.points);
		println(json.decode<Issue>("{\"key\": \"MC-3\", \"fields\": {\"summary\": 1}}"));
		println(json.decode<Issue>("{\"key\": \"MC-3\", \"fields\": {\"summary\": \"s\", \"status\": {\"name\": 4}}}"));
		println(json.decode<Issue>("{\"fields\": {}}"));
		println(json.decode<Issue>("{\"key\": \"k\", \"fields\": {\"summary\": \"s\"}, \"labels\": [\"a\", 2]}"));
		println(json.decode<Issue>("[1]"));
		println(json.decode<Issue>("{oops"));
		let tree = json.decode<Node>("{\"name\": \"root\", \"children\": [{\"name\": \"leaf\"}]}").value()!;
		println(tree.children[0].name, tree.children[0].children.len());
		println(json.decode<[Int]>("[1, 2, 3]"), json.decode<Int>("2.5"), json.decode<Dict<[Bool]>>("{\"a\": [true]}"), json.decode<String?>("null"));
		let document = json.parse("{\"name\": \"doc\"}").value()!;
		println(json.decodeValue<Node>(document).value()!.name, json.decode<Either>("{\"value\": \"two\"}").value()!.value, json.decode<Either>("{\"value\": true}"));
	`, `MC-1 fix it Open 2 ["a", "b"] {"x": 1} {"any":[1]} false
MC-2 null [] {} null 0
Err(fields.summary: expected String, found Number)
Err(fields.status.name: expected String, found Number)
Err(key: missing)
Err(labels[1]: expected String, found Number)
Err(expected Object, found Array)
Err(line 1, column 2: invalid character 'o' looking for beginning of object key string)
leaf 0
Ok([1, 2, 3]) Err(expected Int, found 2.5) Ok({"a": [true]}) Ok(null)
doc two Err(value: expected Int | String, found Bool)
`)
}

// TestDecodeAnnotationsAndEnums checks @json.Key and @json.Skip, priv
// fields, and enums and tuples read back from what encode writes.
func TestDecodeAnnotationsAndEnums(t *testing.T) {
	expectOutput(t, `
		enum Shape { Circle(Float), Rect(Float, Float), Empty }

		struct Item {
			@json.Key { name: "item_id" }
			id: String;
			@json.Skip
			cache: Int = 42;
			shape: Shape;
			pair: (Int, String)?;
			priv secret: String = "s";
			extra: Any;
		}
	`, `
		let item = json.decode<Item>("{\"item_id\": \"A\", \"cache\": 1, \"shape\": {\"Rect\": [2, 3]}, \"pair\": [1, \"x\"], \"secret\": \"no\", \"extra\": [1]}").value()!;
		println(item.id, item.cache, item.shape, item.pair, item.extra);
		println(json.encode(item).stringify());
		println(json.decode<Shape>("\"Empty\""), json.decode<Shape>("\"Circle\""), json.decode<Shape>("{\"Nope\": []}"), json.decode<Shape>("{\"Rect\": [1]}"));
		println(json.decode<[Shape]>(json.encode([Shape.Circle(1.5), Shape.Empty]).stringify()));
		println(json.decode<Item>("{\"id\": \"A\"}"));
		let anything: Any = item;
		println(json.encode(anything).stringify());
	`, `A 42 Rect(2, 3) (1, "x") [1]
{"item_id":"A","shape":{"Rect":[2,3]},"pair":[1,"x"],"extra":[1]}
Ok(Empty) Err(Shape has no variant Circle that holds nothing) Err(Shape has no variant Nope) Err(Rect: expected 2 values, found 1)
Ok([Circle(1.5), Empty])
Err(item_id: missing)
{"cache":42,"extra":[1],"id":"A","pair":[1,"x"],"shape":{"Rect":[2,3]}}
`)
}

// TestEncode checks json.encode of the values built in, of structs (in
// the order of their fields, without the priv ones) and of enums.
func TestEncode(t *testing.T) {
	expectOutput(t, `
		enum Shape { Circle(Float), Rect(Float, Float), Empty }
		pub struct Account { owner: String; priv balance: Int = 0; tags: [String] = ["a"]; }
	`, `
		println(json.encode(Account { owner: "ada" }));
		println(json.encode([Shape.Rect(2.0, 3.0), Shape.Empty, Shape.Circle(1.5)]));
		println(json.encode({"x": 1, "y": 2}), json.encode((1, "a")), json.encode<Any>(null), json.encode(2.5), json.encode(json.parse("[true]").value()));
		let m: Int? = null;
		println(json.encode({"m": m}));
	`, `{"owner":"ada","tags":["a"]}
[{"Rect":[2,3]},"Empty",{"Circle":[1.5]}]
{"x":1,"y":2} [1,"a"] null 2.5 [true]
{"m":null}
`)
}

// TestTypesOnlyWhereAsked checks that a program carries the declarations
// of the types it looks at, and only those: one that reads JSON without
// decode carries none.
func TestTypesOnlyWhereAsked(t *testing.T) {
	compile := func(src string) *vm.Chunk {
		t.Helper()
		errs := errors.NewHandler()
		result := Compile(src, "test.qi", errs)
		for _, d := range errs.Diagnostics {
			t.Fatalf("unexpected diagnostic:\n%s", d.String())
		}
		return result.Chunk
	}

	plain := compile(`struct P { x: Int = 1; } fn main() { println(json.parse("[1]"), P {}); }`)
	if len(plain.Types) != 0 {
		t.Errorf("a program that looks at no type carries %d", len(plain.Types))
	}

	chunk := compile(`
		struct Inner { n: Int = 3; }
		struct Outer { inner: Inner; names: [String] = []; }
		struct Unused { x: Int; }
		fn main() { println(json.decode<Outer>("{}")); }
	`)
	var codes []string
	for code := range chunk.Types {
		codes = append(codes, code)
	}
	for _, want := range []string{"Outer", "Inner"} {
		if chunk.Types[want] == nil {
			t.Errorf("expected the declaration of %s, got %v", want, codes)
		}
	}
	if chunk.Types["Unused"] != nil {
		t.Errorf("a type the program does not look at is declared: %v", codes)
	}
	if f := chunk.Types["Inner"].Fields[0]; f.Name != "n" || f.Code != "Int" || f.Default == "" {
		t.Errorf("unexpected field of Inner: %+v", f)
	}

	// What the bytecode says of them is read back as it was written, and
	// the program runs from it
	data, err := vm.SerializeChunk(chunk)
	if err != nil {
		t.Fatal(err)
	}
	back, err := vm.DeserializeChunk(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(back.Types) != len(chunk.Types) {
		t.Fatalf("expected %d declarations read back, got %d", len(chunk.Types), len(back.Types))
	}
	for code, decl := range chunk.Types {
		got := back.Types[code]
		if got == nil || got.Name != decl.Name || len(got.Fields) != len(decl.Fields) || len(got.Variants) != len(decl.Variants) || got.Enum != decl.Enum {
			t.Errorf("%s read back as %+v, written %+v", code, got, decl)
		}
	}
	var out bytes.Buffer
	machine := vm.NewVM()
	machine.SetOutput(&out)
	if _, err := machine.Exec(back); err != nil {
		t.Fatal(err)
	}
	if want := "Err(inner: missing)\n"; out.String() != want {
		t.Errorf("expected %q, got %q", want, out.String())
	}
	for code, decl := range chunk.Types {
		if len(decl.Methods) != 0 || len(decl.Traits) != 0 {
			t.Errorf("a program that asks for no method carries those of %s", code)
		}
	}

	// The methods only where they are asked for, with what calls them
	methods := compile(`
		struct Point { x: Int = 0; }
		impl Point { pub fn moved(by: Int) -> Point { return Point { x: self.x + by }; } }
		fn main() { println(reflect.typeOf<Point>().methods()); }
	`)
	point := methods.Types["Point"]
	if point == nil || len(point.Methods) != 1 || point.Methods[0].Call == "" || point.Methods[0].Params[0].Code != "Int" {
		t.Fatalf("expected the method of Point with what calls it, got %+v", point)
	}
	if len(methods.Types) != 1 {
		t.Errorf("expected only Point declared, got %d types", len(methods.Types))
	}
	data, err = vm.SerializeChunk(methods)
	if err != nil {
		t.Fatal(err)
	}
	back, err = vm.DeserializeChunk(data)
	if err != nil {
		t.Fatal(err)
	}
	if got := back.Types["Point"]; got == nil || len(got.Methods) != 1 || got.Methods[0].Name != "moved" || got.Methods[0].Call != point.Methods[0].Call || got.Methods[0].Returns != "Point" {
		t.Errorf("the methods of Point read back as %+v", got)
	}

	// Every type when the type of any value is asked
	all := compile(`
		struct Point { x: Int = 0; }
		struct Unused { y: Int; }
		fn main() { println(reflect.typeOfValue(Point {})); }
	`)
	if all.Types["Point"] == nil || all.Types["Unused"] == nil {
		t.Errorf("expected every struct of the program declared")
	}

	// A method of the program named as one of reflection's asks nothing:
	// what is asked is what the program reaches, not the names it writes
	named := compile(`
		struct Req { verb: String = "GET"; }
		impl Req { fn method(name: String) -> String { return self.verb + name; } }
		struct Tool { n: Int = 0; }
		fn main() { println(reflect.typeOf<Tool>().fields().len(), Req {}.method("x")); }
	`)
	if tool := named.Types["Tool"]; tool == nil || len(tool.Methods) != 0 {
		t.Errorf("a program that writes .method carries the methods of Tool: %+v", tool)
	}
	for _, proto := range named.Prototypes {
		if strings.HasPrefix(proto.Name, "std.reflect.Method") {
			t.Errorf("a program that lists no method carries %s", proto.Name)
		}
	}

	// A variable of the library is carried by the programs that use it
	parsing := compile(`fn main() { println(json.parse("[1]")); }`)
	for _, proto := range parsing.Prototypes {
		if strings.Contains(proto.Name, "Slot") || strings.Contains(proto.Name, "std.reflect") {
			t.Errorf("a program that only parses carries %s", proto.Name)
		}
	}
}

// TestMadeForTypesThroughCalls checks that a method that calls one made
// for its types, on itself or in a function of its own, is made for them
// too; and that one of a trait asking them is an error.
func TestMadeForTypesThroughCalls(t *testing.T) {
	expectOutput(t, `
		struct Box<T> { item: T; }
		impl<T> Box<T> {
			fn what() -> String { return "${reflect.typeOf<T>()}"; }
			fn describe() -> String { return "a box of " + self.what(); }
			fn deep() -> String { return self.describe() + "!"; }
			fn viaLambda() -> String { let f = () -> self.what(); return f(); }
		}
		struct W {}
		impl W {
			fn name<T>() -> String { return "${reflect.typeOf<T>()}"; }
			fn twice<T>() -> String { return self.name<T>() + self.name<[T]>(); }
		}
	`, `
		let b = Box<Int> { item: 1 };
		let s = Box<String> { item: "a" };
		println(b.deep(), s.deep());
		println(b.viaLambda(), s.viaLambda());
		let w = W {};
		println(w.twice<Int>(), w.twice<String>(), w.name<[Int]?>(), w.name<[Int?]>());
	`, `a box of Int! a box of String!
Int String
Int[Int] String[String] [Int]? [Int?]
`)

	errs := errors.NewHandler()
	Compile(`
		import std.ops.{Show};
		struct Box<T> { item: T; }
		impl<T> Box<T> { fn what() -> String { return "${reflect.typeOf<T>()}"; } }
		impl<T> Show for Box<T> { fn show() -> String { return self.what(); } }
		fn main() { println(Box<Int> { item: 1 }); }
	`, "test.qi", errs)
	if len(errs.Diagnostics) == 0 || errs.Diagnostics[0].Code != "E2049" || !strings.Contains(errs.Diagnostics[0].Message, "Box.show, of the trait std.ops.Show") {
		t.Fatalf("expected E2049 for Box.show, got %v", errs.Diagnostics)
	}
}

// TestUnionsAsTypeArguments checks that a union given as a type argument
// stays one, and that copies whose names would be the same are two.
func TestUnionsAsTypeArguments(t *testing.T) {
	expectOutput(t, `
		struct Box<T> { item: T; }
		impl<T> Box<T> { fn size() -> Int { return 0; } }
		fn isIt<T>(v: Any) -> Bool { return v is T; }
	`, `
		println(reflect.typeOf<Int | String>(), reflect.typeOf<Int | String>().kind());
		println(json.decode<Int | String>("5"), Box<Int | String> { item: 1 }.size());
		let f: Any = (s: String) -> 1;
		println(isIt<fn(Int) -> Int>(f), isIt<fn(String) -> Int>(f));
	`, `Int | String Union
Ok(5) 0
false true
`)
}

// TestCallRefusals checks that a method called through reflection with
// what it does not take says so, and is not called.
func TestCallRefusals(t *testing.T) {
	expectOutput(t, `
		struct Box<T> { item: T; }
		struct Acc { total: Int = 0; }
		impl Acc {
			pub fn uni(c: Int | String) -> String { return "${c}"; }
			pub fn f(g: fn(Int) -> Int) -> Int { return g(1); }
			pub fn box(b: Box<Int>) -> Int { return b.item + 1; }
			pub static fn mk(n: Int) -> Acc { return Acc { total: n }; }
		}
		fn call(name: String, target: Any, args: [Any]) {
			println(reflect.typeOf<Acc>().method(name)!.call(target, args));
		}
	`, `
		let a = Acc {};
		call("uni", a, ["a"]);
		call("uni", a, [1.5]);
		call("f", a, [(x: Int) -> x + 1]);
		call("f", a, [(x: String) -> x.len()]);
		call("box", a, [Box<Int> { item: 1 }]);
		call("box", a, [Box<String> { item: "a" }]);
		call("mk", null, [3]);
		call("mk", a, [3]);
	`, `Ok("a")
Err("Acc.uni: c is Int | String, given Float")
Ok(2)
Err("Acc.f: g is fn, given function")
Ok(2)
Err("Acc.box: b is Box<Int>, given Box")
Ok({total: 3})
Err("Acc.mk is a function of the type: it is called with null, given Acc")
`)
}

// TestAnnotationErrors checks what is said of annotations that cannot be.
func TestAnnotationErrors(t *testing.T) {
	prelude := `import std.reflect.{Annotation, Target};
@Annotation { on: [Target.Field] }
pub struct Key { name: String; }
@Annotation { repeatable: true }
pub struct Note { text: String = ""; }
pub struct Plain { x: Int = 0; }
const PREFIX = "is";
`
	tests := []struct {
		name string
		src  string
		code string
		msg  string
		hint string
	}{
		{"written twice", "struct S { @Key { name: \"a\" } @Key { name: \"b\" } x: Int; }", "E2048", "@Key is written twice here", "@Annotation { repeatable: true }"},
		{"not an annotation", "struct S { @Plain x: Int; }", "E2048", "Plain is not an annotation", "@Annotation pub struct Plain"},
		{"not a constant", "struct S { @Key { name: toString(1) } x: Int; }", "E2032", "an annotation is made of constants", ""},
		{"in the wrong place", "@Key { name: \"x\" } fn f() {}", "E2048", "@Key goes on a field, not on a function", "Target.Function"},
		{"a field it does not have", "struct S { @Key { label: \"x\" } x: Int; }", "E2014", "struct Key has no field 'label'", ""},
		{"a field it needs", "struct S { @Key x: Int; }", "E2018", "name", ""},
		{"not a struct", "struct S { @PREFIX x: Int; }", "", "", ""},
		{"before an import", "@Note\nimport std.math;", "E0001", "", ""},
		{"targets not written", "const FIELDS = [Target.Field];\n@Annotation { on: FIELDS } pub struct Tag {}", "E2048", "the on of @Annotation is written as an array of targets", "on: [Target.Field"},
		{"repeatable not written", "const TWICE = true;\n@Annotation { repeatable: TWICE } pub struct Tag {}", "E2048", "the repeatable of @Annotation is written as true or false", "repeatable: true"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			errs := errors.NewHandler()
			Compile(prelude+tt.src+"\nfn main() {}\n", "test.qi", errs)
			if !errs.HasErrors() {
				t.Fatal("expected a diagnostic, got none")
			}
			d := errs.Diagnostics[0]
			if (tt.code != "" && d.Code != tt.code) || !strings.Contains(d.Message, tt.msg) {
				t.Errorf("expected %s containing %q, got %s: %s", tt.code, tt.msg, d.Code, d.Message)
			}
			if !strings.Contains(d.Suggestion, tt.hint) {
				t.Errorf("expected a suggestion containing %q, got %q", tt.hint, d.Suggestion)
			}
		})
	}

	// Several, repeatable, constants made of constants
	errs := errors.NewHandler()
	Compile(prelude+"@Note { text: PREFIX + \"sue\" } @Note struct S { @Key { name: PREFIX } x: Int; }\nfn main() {}\n", "test.qi", errs)
	for _, d := range errs.Diagnostics {
		t.Errorf("unexpected diagnostic:\n%s", d.String())
	}
}

// TestTypesInGenericMethods checks that a method of a generic struct that
// asks what its type parameter is, reflect.typeOf<T>() or
// json.decode<T>(), is made for each type it is called on, and knows it.
func TestTypesInGenericMethods(t *testing.T) {
	expectOutput(t, `
		struct Box<T> { text: String; }
		impl<T> Box<T> {
			fn kind() -> String { return "${reflect.typeOf<T>()} ${self.text}"; }
			fn read() -> String { return "${json.decode<T>(self.text)}"; }
		}
	`, `
		println(Box<Int> { text: "2" }.kind(), Box<[String]> { text: "[]" }.kind());
		println(Box<Int> { text: "2" }.read(), Box<[String]> { text: "[\"a\"]" }.read(), Box<Bool> { text: "2" }.read());
	`, `Int 2 [String] []
Ok(2) Ok(["a"]) Err(expected Bool, found Number)
`)
}

// TestDecodeRefusals checks the structs decode cannot make, which it says
// instead of making a value with a field left null, and the collections of
// the library, read and written as JSON writes them.
func TestDecodeRefusals(t *testing.T) {
	expectOutput(t, `
		import std.list.{List};
		import std.set.{Set};
		import std.map.{Map};

		struct Skipped { @json.Skip n: Int; m: Int? ; }
		struct SkippedOptional { @json.Skip n: Int?; }
		struct Secret { name: String; priv code: Int; }
		struct Bag {
			names: List<String>;
			tags: Set<String>;
			counts: Map<String, Int>;
			byId: Map<Int, String>;
		}
	`, `
		println(json.decode<Skipped>("{\"n\": 1}"), json.decode<SkippedOptional>("{\"n\": 1}"));
		println(json.decode<Secret>("{\"name\": \"a\", \"code\": 2}"));
		let text = "{\"names\": [\"a\", \"b\"], \"tags\": [\"x\", \"x\", \"y\"], \"counts\": {\"a\": 1}, \"byId\": [[1, \"one\"], [2, \"two\"]]}";
		let bag = json.decode<Bag>(text).value()!;
		println(bag.names.len(), bag.tags.len(), bag.counts.get("a"), bag.byId.get(2));
		println(json.encode(bag).stringify());
		println(json.decode<Bag>(json.encode(bag).stringify()).value()!.byId.get(1));
		println(json.decode<Bag>("{\"names\": {}, \"tags\": [], \"counts\": {}, \"byId\": []}"));
		println(json.decode<Bag>("{\"names\": [], \"tags\": [], \"counts\": {}, \"byId\": [[1]]}"));
	`, `Err(Skipped cannot be read: its field n is skipped and has no default value) Ok({n: null})
Err(Secret cannot be read: its field code is priv and has no default value)
2 2 1 two
{"names":["a","b"],"tags":["x","y"],"counts":{"a":1},"byId":[[1,"one"],[2,"two"]]}
one
Err(names: expected Array, found Object)
Err(byId[0]: expected [key, value], found Array)
`)
}

// TestMethods checks the methods of a type as values: what they are, and
// calling them, checked against their parameters.
func TestMethods(t *testing.T) {
	expectOutput(t, `
		import std.ops.{Show};

		struct Account { owner: String; balance: Int = 0; }

		impl Account {
			pub fn deposit(amount: Int) -> Int {
				self.balance += amount;
				return self.balance;
			}
			fn describe() -> String { return "${self.owner}: ${self.balance}"; }
			fn reset() { self.balance = 0; }
			static fn open(owner: String) -> Account { return Account { owner: owner }; }
			fn pick<T>(x: T) -> T { return x; }
		}

		impl Show for Account {
			fn show() -> String { return self.describe(); }
		}

		struct Box<T> { v: T; }
		impl<U> Box<U> {
			fn get() -> U { return self.v; }
			fn put(v: U) { self.v = v; }
			fn kind() -> String { return "${reflect.typeOf<U>()}"; }
		}
	`, `
		let account = reflect.typeOf<Account>();
		for method in account.methods() {
			println(method, method.isPublic(), method.isStatic(), method.isGeneric(), method.fromTrait());
		}
		println(account.traits(), account.module(), reflect.typeOf<Dict<Int>>().module(), reflect.typeOf<Int>().module() == "");

		let a = Account { owner: "ada" };
		let deposit = account.method("deposit")!;
		println(deposit.call(a, [100]), a.balance, deposit.params[0].name, deposit.returns);
		println(deposit.call(a, ["x"]));
		println(deposit.call(a, []));
		println(deposit.call("not one", [1]));
		println(account.method("reset")!.call(a, []), a.balance, account.method("nope"));
		println(account.method("pick")!.call(a, [1]));
		println(account.method("open")!.call(null, ["bob"]));

		let box = Box<Int> { v: 1 };
		let boxes = reflect.typeOf<Box<Int>>();
		println(boxes.methods());
		println(boxes.method("put")!.call(box, [5]), box.v, boxes.method("put")!.call(box, ["no"]));
		println(boxes.method("kind")!.call(box, []), boxes.method("get")!.call(box, []));
	`, `deposit(amount: Int) -> Int true false false null
describe() -> String false false false null
reset() false false false null
static open(owner: String) -> Account false true false null
pick(x: Any) -> Any false false true null
show() -> String true false false std.ops.Show
[std.ops.Show]  std.dict true
Ok(100) 100 amount Int
Err("Account.deposit: amount is Int, given String")
Err("Account.deposit takes 1 arguments, given 0")
Err("Account.deposit is called on Account, given String")
Ok(null) 0 null
Err("Account.pick has type parameters of its own, which nothing says here")
Ok(bob: 0)
[get() -> Int, put(v: Int), kind() -> String]
Ok(null) 5 Err("Box<Int>.put: v is Int, given String")
Ok("Int") Ok(5)
`)
}

// TestTypeOfValue checks the type of a value known as Any.
func TestTypeOfValue(t *testing.T) {
	expectOutput(t, `
		struct Point { x: Int; y: Int; }
		struct Box<T> { v: T; }
		enum Light { Red, Green }
		impl Point {
			fn sum() -> Int { return self.x + self.y; }
		}
	`, `
		let values: [Any] = [Point { x: 1, y: 2 }, Box<String> { v: "a" }, Light.Green, [1], 2.5, 3, "s", true, null];
		for value in values {
			println(reflect.typeOfValue(value), reflect.typeOfValue(value).kind());
		}
		let point: Any = Point { x: 1, y: 2 };
		let type = reflect.typeOfValue(point);
		println(type.fields().map(f -> f.name), type.method("sum")!.call(point, []));
	`, `Point Struct
Box<Any> Struct
Light Enum
[Any] Array
Float Float
Int Int
String String
Bool Bool
Null Null
["x", "y"] Ok(3)
`)
}

// TestEndlessTypes checks that a type made of ever larger types, looked at
// as a value, is said and not told forever.
func TestEndlessTypes(t *testing.T) {
	errs := errors.NewHandler()
	Compile(`
struct Nest<T> { value: T; inner: Nest<[T]>?; }
fn main() { println(reflect.typeOf<Nest<Int>>()); }
`, "test.qi", errs)
	if len(errs.Diagnostics) == 0 || errs.Diagnostics[0].Code != "E3002" || !strings.Contains(errs.Diagnostics[0].Message, "Nest<Int> is made of ever larger types") {
		t.Fatalf("expected E3002 for Nest<Int>, got %v", errs.Diagnostics)
	}
}

// TestTypeTestsOfEveryType checks that `is` tells the types a value may be
// of when the program runs: unions however nested, the traits the
// machine's own types implement, tuples and generic enums by what they
// hold.
func TestTypeTestsOfEveryType(t *testing.T) {
	expectOutput(t, `
		import std.ops.{Show};
		import std.result.{Result};
		struct Box<T> { item: T; }
	`, `
		let mixed: [Int | String] = [1, "x"];
		let ok: Result<Int, String> = Result.Ok(3);
		let values: [Any] = [1, 1.5, mixed, Box<Int | String> { item: "s" }, (1, "a"), ("a", 1), ok];
		for v in values {
			println(v is (Int | String), v is [Int | String], v is Box<Int | String>, v is (Int | String)?, v is Show, v is (Int, String), v is Result<Int, String>);
		}
	`, `true false false true true false false
false false false false true false false
false true false false false false false
false false true false false false false
false false false false false true false
false false false false false false false
false false false false false false true
`)
}

// TestCallChecksNestedTypes checks that a method called through reflection
// is given only what its parameters take, however their types are made.
func TestCallChecksNestedTypes(t *testing.T) {
	expectOutput(t, `
		import std.ops.{Show};
		struct Box<T> { item: T; }
		struct K {}
		impl K {
			pub fn arr(a: [Int | String]) -> Int { return a.len(); }
			pub fn opt(o: (Int | String)?) -> String { return "${o}"; }
			pub fn shown(s: Show) -> String { return s.show(); }
			pub fn tup(p: (Int, String)) -> String { return "${p}"; }
		}
		impl<T> Box<T> { pub fn get() -> T { return self.item; } }
		fn call(name: String, args: [Any]) {
			println(reflect.typeOf<K>().method(name)!.call(K {}, args));
		}
	`, `
		let mixed: [Int | String] = [1, "x"];
		call("arr", [mixed]);
		call("arr", [[true]]);
		call("opt", [null]);
		call("opt", [1.5]);
		call("shown", [3]);
		call("tup", [(1, "a")]);
		call("tup", [("a", 1)]);
		let get = reflect.typeOf<Box<Int | String>>().method("get")!;
		println(get.call(Box<Int | String> { item: 1 }, []), get.call(Box<Float> { item: 1.0 }, []));
	`, `Ok(2)
Err("K.arr: a is [Int | String], given array")
Ok("null")
Err("K.opt: o is Int | String | Null, given Float")
Ok("3")
Ok("(1, \"a\")")
Err("K.tup: p is (Int, String), given tuple")
Ok(1) Err("Box<Int | String>.get is called on Box<Int | String>, given Box")
`)
}

// TestWhatIsAskedOutsideFunctions checks that what the default value of a
// field asks of types is told, and that what it calls is made for them.
func TestWhatIsAskedOutsideFunctions(t *testing.T) {
	expectOutput(t, `
		struct Point { x: Int = 0; }
		impl Point { pub fn moved(by: Int) -> Point { return Point { x: self.x + by }; } }
		struct Holder {
			names: [String] = reflect.typeOfValue(Point {}).methods().map(m -> m.name);
			fields: Int = reflect.typeOf<Point>().fields().len();
		}
	`, `
		let h = Holder {};
		println(h.names, h.fields);
	`, `["moved"] 1
`)
}

// TestTraitMethodsThatOnlyCast checks that a method of a trait that calls
// one that only casts to a type parameter is not refused: it asks nothing.
func TestTraitMethodsThatOnlyCast(t *testing.T) {
	expectOutput(t, `
		trait Named { fn label() -> String; }
		struct Bag<T> { items: [Any]; }
		impl<T> Bag<T> { fn first() -> T { return self.items[0] as T; } }
		impl<T> Named for Bag<T> { fn label() -> String { return "first ${self.first()}"; } }
		fn tell(n: Named) -> String { return n.label(); }
	`, `
		let b = Bag<Int> { items: [4] };
		println(b.label(), tell(b));
	`, `first 4 first 4
`)
}

// TestMethodValuesAndDeclaredNames checks that a method made for its types,
// taken as a value, is the one for those types, and that a copy made for
// types is not named as something the program declares.
func TestMethodValuesAndDeclaredNames(t *testing.T) {
	expectOutput(t, `
		struct Box<T> { item: T; }
		impl<T> Box<T> { fn what() -> String { return "${reflect.typeOf<T>()}"; } }
		fn f<T>(x: T) -> String { return "f<${reflect.typeOf<T>()}>"; }
		fn f_Int(x: Int) -> String { return "plain"; }
	`, `
		let b = Box<Int> { item: 1 };
		let what = b.what;
		println(what(), f<Int>(1), f_Int(1));
	`, `Int f<Int> plain
`)
}

// TestMethodsCallingThoseMadeForTypes checks that a method calling one
// made for its types, which tests or casts to them, is made for them too:
// it answers for the types of the value it is called on.
func TestMethodsCallingThoseMadeForTypes(t *testing.T) {
	expectOutput(t, `
		import std.result.{attempt, Result};
		struct Bag<T> { items: [Any]; }
		impl<T> Bag<T> {
			fn has(x: Any) -> Bool { return x is T; }
			fn hasVia(x: Any) -> Bool { return self.has(x); }
			fn count() -> Int { return self.items.filter(x -> self.hasVia(x)).len(); }
			fn get(i: Int) -> T { return self.items[i] as T; }
			fn getVia(i: Int) -> T { return self.get(i); }
			fn tester() -> fn(Any) -> Bool { return self.has; }
		}
	`, `
		let b = Bag<String> { items: [1, "a", 2.5, "b"] };
		let test = b.tester();
		println(b.hasVia(1), b.hasVia("x"), b.count(), test(1), test("y"), b.getVia(1));
		let r = attempt(() -> b.getVia(0));
		println(r is Result.Err);
	`, `false true 2 false true a
true
`)

	errs := errors.NewHandler()
	Compile(`
		trait Checks { fn accepts(x: Any) -> Bool; }
		struct Bag<T> { items: [Any]; }
		impl<T> Bag<T> { fn has(x: Any) -> Bool { return x is T; } }
		impl<T> Checks for Bag<T> { fn accepts(x: Any) -> Bool { return self.has(x); } }
		fn main() { println(Bag<Int> { items: [] }.accepts(1)); }
	`, "test.qi", errs)
	if len(errs.Diagnostics) == 0 || errs.Diagnostics[0].Code != "E2049" {
		t.Fatalf("expected E2049 for Bag.accepts, whose answer depends on T, got %v", errs.Diagnostics)
	}
}

// TestDefaultsOfGenericStructs checks that the default values of the
// fields of a generic struct are those of its types, in a literal and in a
// generic function, each literal with values of its own.
func TestDefaultsOfGenericStructs(t *testing.T) {
	expectOutput(t, `
		fn nameOf<T>() -> String { return reflect.typeOf<T>().name(); }
		struct Point { x: Int = 0; }
		impl Point { pub fn moved() -> Point { return self; } }
		struct H<T> {
			v: T;
			name: String = nameOf<T>();
			methods: Int = reflect.typeOf<Point>().methods().len();
			tags: [String] = [];
		}
		fn make<T>(v: T) -> H<T> { return H<T> { v: v }; }
	`, `
		let a = H<Int> { v: 1 };
		a.tags.push("x");
		let b = H<String> { v: "s" };
		println(a.name, a.methods, a.tags, b.name, b.tags, make<Bool>(true).name);
	`, `Int 1 ["x"] String [] Bool
`)
}

// TestCopiesAreNotNamedAsVariables checks that a copy of a generic
// function made for types is never named as a variable the program has.
func TestCopiesAreNotNamedAsVariables(t *testing.T) {
	expectOutput(t, `
		fn f<T>(x: T) -> String { return "f ${x}"; }
		let f_Int = 7;
		fn g(f_String: String) -> String { return f<String>(f_String); }
	`, `
		let f_Bool = "local";
		println(f<Int>(f_Int), g("p"), f<String>(f_Bool), f<Bool>(true));
	`, `f 7 f p f local f true
`)
}
