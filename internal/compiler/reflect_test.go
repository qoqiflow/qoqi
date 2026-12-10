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
