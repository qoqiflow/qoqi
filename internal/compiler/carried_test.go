package compiler

import (
	"strings"
	"testing"
)

// TestTestsByCarriedTypes checks that a value made of a generic struct is
// of the type it was made of and of no other: a Box<Int> is not a
// Box<Any>, which could be given a String, nor a Box<String>, and a
// Box<Any> is never a Box<Int>, whatever it holds. A value of a generic
// enum, which nothing changes, is of every type what it holds is of.
func TestTestsByCarriedTypes(t *testing.T) {
	expectOutput(t, `
		struct Box<T> { value: T; }
		enum Opt<T> { Some(T), None }
	`, `
		let x: Any = Box<Int> { value: 3 };
		println(x is Box<Int>, x is Box<Any>, x is Box<Int?>, x is Box<Int | String>, x is Box<String>);
		let y: Any = Box<Any> { value: 1 };
		println(y is Box<Int>, y is Box<Any>, (x as Box<Int>).value);
		let three: Opt<Int> = Opt.Some(3);
		let some: Any = three;
		println(some is Opt<Int>, some is Opt<Any>, some is Opt<Int?>, some is Opt<String>);
	`, `true false false false false
false true 3
true true true false
`)
}

// TestTypeOfValueIsExact checks that the type of a value is the one it
// was made of, through literals, json.decode and the collections of the
// library, made in generic code that knows its types only when it runs.
func TestTypeOfValueIsExact(t *testing.T) {
	expectOutput(t, `
		import std.json;
		import std.dict.{Dict};
		import std.list.{List};
		import std.set.{Set};
		import std.map.{Map};
		struct Box<T> { value: T; }
	`, `
		println(json.decode<Dict<[Bool]>>("{\"a\": [true]}"), json.encode({"x": 1, "y": 2}));
		println(reflect.typeOfValue(json.decode<Dict<Int>>("{\"a\": 1}").value()));
		println(reflect.typeOfValue(json.decode<List<Int>>("[1, 2]").value()));
		println(reflect.typeOfValue(json.decode<Set<String>>("[\"a\"]").value()));
		println(reflect.typeOfValue(json.decode<Map<Int, String>>("[[1, \"a\"]]").value()));
		let b: Any = json.decode<Box<Int>>("{\"value\": 3}").value();
		println(reflect.typeOfValue(b), b is Box<Int>, b is Box<String>);
	`, `Ok({"a": [true]}) {"x":1,"y":2}
std.dict.Dict<Int>
std.list.List<Int>
std.set.Set<String>
std.map.Map<Int, String>
Box<Int> true false
`)
}

// TestTraitMethodsOfEachInstantiation checks that a value known by a
// trait it implements answers with the types it was made of.
func TestTraitMethodsOfEachInstantiation(t *testing.T) {
	expectOutput(t, `
		trait Kind { fn kind() -> String; fn holds(x: Any) -> Bool; }
		struct Box<T> { value: T; }
		impl<T> Kind for Box<T> {
			fn kind() -> String { return "${reflect.typeOf<T>()} ${self.value}"; }
			fn holds(x: Any) -> Bool { return x is T && self.value != null; }
		}
	`, `
		let all: [Kind] = [Box<Int> { value: 1 }, Box<[String]> { value: ["a"] }, Box<Int?> { value: 2 }];
		for k in all {
			println(k.kind(), k.holds(1), k.holds(["b"]), k.holds(null));
		}
	`, `Int 1 true false false
[String] ["a"] false true false
Int? 2 true false true
`)
}

// TestTypesAskedThroughSelf checks the type parameters a method reads from
// the value it is called on: through values made in the method from those
// parameters however deep, through a generic function given them, and in
// a match on an array of them.
func TestTypesAskedThroughSelf(t *testing.T) {
	expectOutput(t, `
		struct Box<T> { v: T?; }
		impl<T> Box<T> {
			fn has(x: Any) -> Bool { return x is T && self.v != null; }
			fn wrap() -> Box<Box<T>> { return Box<Box<T>> { v: self }; }
		}
		trait Has { fn viaFree(x: Any) -> Bool; fn viaMatch(x: Any) -> String; }
		struct Bag<T> { items: [T]; }
		fn helper<T>(b: Bag<T>, x: Any) -> Bool { return x is T && b.items.len() >= 0; }
		impl<T> Bag<T> {
			fn freely(x: Any) -> Bool { return helper<T>(self, x); }
			fn matching(x: Any) -> String {
				match x { case [T]: return "array of T ${self.items.len()}"; default: return "other"; }
			}
		}
		impl<T> Has for Bag<T> {
			fn viaFree(x: Any) -> Bool { return helper<T>(self, x); }
			fn viaMatch(x: Any) -> String {
				match x { case [T]: return "array of T ${self.items.len()}"; default: return "other"; }
			}
		}
	`, `
		let b = Box<Int> { v: 1 };
		let w = b.wrap().wrap().wrap().wrap().wrap().wrap().wrap().wrap().wrap().wrap().wrap().wrap().wrap().wrap().wrap();
		let inner: Any = b.wrap();
		println(w.has("a"), w.has(1), b.has(1), b.has("a"), inner is Box<Box<Int>>, inner is Box<Box<String>>);
		let bag = Bag<String> { items: [] };
		println(bag.freely(1), bag.freely("a"), bag.matching(["a"]), bag.matching([1]));
		let h: Has = bag;
		println(h.viaFree(1), h.viaFree("a"), h.viaMatch(["a"]), h.viaMatch([1]));
	`, `false false true false true false
false true array of T 0 other
false true array of T 0 other
`)
}

// TestDeepTypesAreChecked checks that what a value holds is checked
// however deep its types go and however many fields it has.
func TestDeepTypesAreChecked(t *testing.T) {
	big := "struct Big<T> {"
	for i := 1; i < 70; i++ {
		big += " f" + toText(i) + ": Int = 0;"
	}
	big += " f70: T; }"
	expectOutput(t, `
		import std.json;
		struct A<T> { v: T; } struct B<T> { v: T; } struct C<T> { v: T; } struct D<T> { v: T; } struct E<T> { v: T; }
		`+big+`
	`, `
		println(json.decode<A<B<C<D<E<Int>>>>>>("{\"v\":{\"v\":{\"v\":{\"v\":{\"v\":\"x\"}}}}}"));
		println(json.decode<A<B<C<D<E<Int>>>>>>("{\"v\":{\"v\":{\"v\":{\"v\":{\"v\":5}}}}}"));
		println(json.decode<Big<Int>>("{\"f70\": \"x\"}") is Ok, json.decode<Big<Int>>("{\"f70\": 3}") is Ok);
		let e: Any = E<String> { v: "s" };
		let a: Any = A<Any> { v: B<Any> { v: C<Any> { v: D<Any> { v: e } } } };
		let deep: Any = A<B<C<D<E<String>>>>> { v: B<C<D<E<String>>>> { v: C<D<E<String>>> { v: D<E<String>> { v: E<String> { v: "s" } } } } };
		println(a is A<Any>, a is A<B<C<D<E<Int>>>>>, deep is A<B<C<D<E<Int>>>>>, deep is A<B<C<D<E<String>>>>>, deep is A<B<C<D<E<Any>>>>>);
	`, `Err(v.v.v.v.v: expected Int, found String)
Ok({v: {v: {v: {v: {v: 5}}}}})
false true
true false false true false
`)
}

// TestFunctionTypesInTypeArguments checks that types made of different
// function types are different types.
func TestFunctionTypesInTypeArguments(t *testing.T) {
	expectOutput(t, `
		struct Box<T> { v: T; }
		impl<T> Box<T> { fn what() -> String { return "${reflect.typeOf<T>()} ${self.v != null}"; } }
	`, `
		let a = Box<fn(Int) -> Int> { v: fn(x: Int) -> Int { return x; } };
		let b = Box<fn() -> String> { v: fn() -> String { return "s"; } };
		println(a.what(), b.what());
		let x: Any = a;
		println(x is Box<fn(Int) -> Int>, x is Box<fn() -> String>);
		println(reflect.typeOfValue(a), reflect.typeOfValue(b));
	`, `fn(Int) -> Int true fn() -> String true
true false
Box<fn(Int) -> Int> Box<fn() -> String>
`)
}

// TestConstantsOfGenericStructs checks the defaults of a generic struct
// made in a constant.
func TestConstantsOfGenericStructs(t *testing.T) {
	expectOutput(t, `
		fn nameOf<T>() -> String { return reflect.typeOf<T>().name(); }
		struct H<T> { name: String = nameOf<T>(); }
		const G = H<Float> {};
	`, `
		println(G.name);
	`, `Float
`)
}

// TestTracesSayTypesAsWritten checks that where a failure happened is said
// with the types as the program writes them, never as the copies of
// generic functions made for them are named.
func TestTracesSayTypesAsWritten(t *testing.T) {
	expectOutput(t, `
		import std.result.{Result, attempt};
		fn first<T>(xs: [T]) -> T { return xs[5]; }
		struct Sac<T> { v: Any; }
		impl<T> Sac<T> {
			fn prendre() -> T { return self.v as T; }
			fn comme<U>() -> U { return self.v as U; }
		}
		fn where(f: fn() -> Any) -> String {
			match attempt(f) {
				case Result.Ok(v): return "ok ${v}";
				case Result.Err(e): return e.at.function;
			}
		}
	`, `
		let sac = Sac<String> { v: "a" };
		println(where(fn() -> Any { return first<Sac<Int>>([]); }));
		println(where(fn() -> Any { return sac.prendre(); }));
		println(where(fn() -> Any { return sac.comme<Int>(); }));
		println(where(fn() -> Any { return (Sac<Int> { v: "a" }).prendre(); }));
	`, `first<Sac<Int>>
ok a
Sac.comme<Int>
Sac<Int>.prendre
`)
}

// TestTypesMadeOverAndOver checks that a program making a value of a
// larger type from each one before is exact as deep as its types go, and
// stops, saying why, past the depth the machine keeps types to, rather
// than answer for its values as for values of a type unknown.
func TestTypesMadeOverAndOver(t *testing.T) {
	decls := `
		trait Wrapping { fn wrapped() -> Wrapping; fn holds(x: Any) -> Bool; }
		struct Box<T> { v: T?; }
		impl<T> Wrapping for Box<T> {
			fn wrapped() -> Wrapping { return Box<Box<T>> { v: self }; }
			fn holds(x: Any) -> Bool { return x is T && self.v != null; }
		}
	`
	expectOutput(t, decls, `
		let w: Wrapping = Box<Int> { v: 1 };
		for i in 0..40 {
			w = w.wrapped();
		}
		println(w.holds("a"), w.holds(1));
	`, `false false
`)
	_, _, err := runProgram(t, "import std.arrays;\n"+decls+`
fn main() -> Int {
	let w: Wrapping = Box<Int> { v: 1 };
	for i in 0..200 { w = w.wrapped(); }
	return 0;
}
`)
	if err == nil || !strings.Contains(err.Error(), "nested more than 64 deep") {
		t.Errorf("expected the program to stop past the depth, got %v", err)
	}
}

// TestEqualityWhateverTheTypeArguments checks that two values of one
// variant holding equal values are equal, whatever type arguments each
// was made with.
func TestEqualityWhateverTheTypeArguments(t *testing.T) {
	expectOutput(t, `
		enum Opt<T> { Some(T), None }
		fn wrap(x: Any) -> Opt<Any> { return Opt.Some(x); }
	`, `
		let a: Opt<Any> = wrap(1);
		let b: Opt<Any> = Opt.Some(1);
		let none: Opt<String> = Opt.None;
		let other: Opt<Int> = Opt.None;
		let p: Any = none;
		let q: Any = other;
		println(a == b, p == q, a == wrap(2));
	`, `true true false
`)
}

// TestTypesAskedInsideLambdas checks that a lambda written in a method
// reads the type parameters of its impl as the method does, in the copy
// compiled for any type as well.
func TestTypesAskedInsideLambdas(t *testing.T) {
	expectOutput(t, `
		struct Box<T> { v: T?; }
		impl<T> Box<T> {
			fn has(x: Any) -> Bool { let f = (y: Any) -> y is T; return f(x) && self.v != null; }
			fn wrap() -> Box<Box<T>> { return Box<Box<T>> { v: self }; }
		}
	`, `
		let b = Box<Int> { v: 1 };
		let w = b.wrap().wrap().wrap().wrap().wrap().wrap().wrap().wrap().wrap().wrap().wrap().wrap().wrap().wrap().wrap();
		println(w.has("a"), w.has(1), b.has(1), b.has("a"));
	`, `false false true false
`)
}

// TestTraitArgumentsInTypes checks that types whose type arguments are
// one trait of different type arguments are different types.
func TestTraitArgumentsInTypes(t *testing.T) {
	expectOutput(t, `
		trait Conv<T> { fn conv() -> T; }
		struct N { n: Int; }
		impl Conv<Int> for N { fn conv() -> Int { return self.n; } }
		struct Box<T> { v: T; }
	`, `
		let x: Any = Box<Conv<Int>> { v: N { n: 1 } };
		println(x is Box<Conv<String>>, x is Box<Conv<Int>>, reflect.typeOfValue(x));
		println(reflect.typeOfValue(x).args()[0].args(), reflect.typeOfValue(x).args()[0].name());
	`, `false true Box<Conv<Int>>
[Int] Conv
`)
}

// TestWritesThroughTestsKeepTypesTrue checks that a value tested for a
// type it is not cannot be written through as one: a Box<Int> is never a
// Box<Int?>, so null cannot be put in it.
func TestWritesThroughTestsKeepTypesTrue(t *testing.T) {
	expectOutput(t, `
		struct Box<T> { v: T; }
		fn clear(b: Box<Int?>) { b.v = null; }
	`, `
		let x: Any = Box<Int> { v: 1 };
		if x is Box<Int?> { clear(x); }
		println(x is Box<Int>, (x as Box<Int>).v);
	`, `true 1
`)
}

// TestUnionsInAnyOrder checks that a type written with the members of a
// union in another order is the same type when the program runs.
func TestUnionsInAnyOrder(t *testing.T) {
	expectOutput(t, `
		struct Box<T> { v: T; }
	`, `
		let x: Any = Box<Int | String> { v: 1 };
		let y: Any = Box<(String | Int)?> { v: null };
		println(x is Box<String | Int>, y is Box<(Int | String)?>, reflect.typeOfValue(x));
	`, `true true Box<Int | String>
`)
}

// TestTypesAskedOfValuesMadeOfData checks a method called on a value
// whose type arguments nothing says: what its type parameters are is not
// known, and a struct its tests name is told by what it holds.
func TestTypesAskedOfValuesMadeOfData(t *testing.T) {
	expectOutput(t, `
		struct Box<T> { v: T; }
		impl<T> Box<T> {
			fn same(x: Any) -> Bool { return x is Box<T> && self.v != null; }
		}
	`, `
		let made = reflect.typeOf<Box<Int>>().make(["s"]);
		if made is Box<String> {
			println(reflect.typeOfValue(made), made.same(Box<Int> { v: 1 }), made.same(3));
		}
	`, `Box<Any> true false
`)
}
