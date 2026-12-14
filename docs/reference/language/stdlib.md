# The Standard Library

The library is built into `qoqi`. There is nothing to install and no project file is needed: any program can import its modules.

```rust
import std.dict;

fn main() -> Int {
    let counts = dict.empty<Int>();
    for word in "to be or not to be".words() {
        counts.set(word, (counts.get(word) ?? 0) + 1);
    }
    println(counts.keys(), counts.values());      // ["to", "be", "or", "not"] [2, 2, 1, 1]
    return 0;
}
```

Whole programs built on it: a [report on a web server's log](../../../examples/logs/main.qi), a [sales report](../../../examples/sales/main.qi) from a CSV file, a [report on issues](../../../examples/issues/main.qi) read from JSON into structs, [invoices](../../../examples/invoices/main.qi) from packages, and the [flows](../../../examples/flows) of a shop and of subscriptions.

The helpers that only compute are `const fn`s: durations (`5.days()`), numbers, texts, encodings, options, results and arrays. A constant can be made of them: `const RETENTION = 5.days();`, `const SLUG = "Hello World".lower().replace(" ", "-");`. Those that read the clock or take a function are ordinary functions.

| Module | For |
|--------|-----|
| [`std.math`](#stdmath) | Numbers, conversion between `Int` and `Float` |
| [`std.strings`](#stdstrings) | Taking text apart, searching, changing, parsing numbers |
| [`std.arrays`](#stdarrays) | Functions on arrays: slice, map, filter, sort, ... |
| [`std.list`](#stdlist) | `List<T>`: an array with methods |
| [`std.dict`](#stddict) | `Dict<V>`: values found by a text key |
| [`std.map`](#stdmap) | `Map<K, V>`: values found by a key of any type |
| [`std.option`](#stdoption) | Chaining steps on values that may be `null` |
| [`std.result`](#stdresult) | `Result<T, E>`, surviving a failure with `attempt`, traces |
| [`std.runtime`](#stdruntime) | The current program, task, flow, step and call site |
| [`std.context`](#stdcontext) | Typed application values for a call and the tasks it starts |
| [`std.trace`](#stdtrace) | Typed events and timed spans in programs, flows and steps |
| [`std.io`](#stdio) | Reading input, files, the environment |
| [`std.time`](#stdtime) | The clock, dates, waiting, measuring |
| [`std.random`](#stdrandom) | Random numbers, identifiers |
| [`std.path`](#stdpath) | Paths taken apart and put together |
| [`std.fs`](#stdfs) | Folders: listing, walking, creating, copying |
| [`std.os`](#stdos) | Program arguments, exit, running other programs |
| [`std.log`](#stdlog) | Messages about what a program does, with levels and values, as text or JSON |
| [`std.format`](#stdformat) | Numbers, sizes, durations and tables written for people |
| [`std.money`](#stdmoney) | Amounts of money in whole cents: the trait `Money` and a struct per currency (`Usd`, `Eur`, `Xaf`, ...), explicit rounding, shares that lose no cent |
| [`std.json`](#stdjson) | Reading, searching and writing JSON; JSON read into structs and written from them |
| [`std.reflect`](#stdreflect) | Types as values: their fields, methods, default values and annotations |
| [`std.regex`](#stdregex) | Regular expressions |
| [`std.csv`](#stdcsv) | Tables as text |
| [`std.set`](#stdset) | `Set<T>`: values without repeats |
| [`std.semver`](#stdsemver) | Versions, 1.4.2, and the constraints on them, `^1.2 \|\| ^2.0` |
| [`std.encoding`, `std.hash`](#stdencoding-and-stdhash) | Base64, hex, URL encoding; SHA, MD5, HMAC |
| [`std.http`](#stdhttp) | Asking web servers, and being one; files, forms, OAuth2, AWS signatures |
| [`std.agent`](#stdagent) | Typed conversations, tool calls, approvals, budgets and durable turns |
| [`std.llm`](#stdllm) | Language models: texts, data of a type, tools, answers as they come, images and PDFs; Anthropic and OpenAI |
| [`std.url`](#stdurl) | Addresses taken apart, changed and resolved |
| [`std.sql`](#stdsql) | Databases: SQLite, Postgres and MySQL, rows and transactions |
| [`std.task`](#stdtask) | Doing several things at once: tasks and channels |
| [`std.flow`](../../concepts/flows.md) | [Embedded engines and daemon clients](../../concepts/flows.md#running-flows-from-main), flows that wait for days, steps, [inboxes and their addresses](../../concepts/waiting.md#messages-from-outside), [trials](../../guides/testing-flows.md) |
| [`std.compiler`](#stdcompiler) | Asking the compiler about a program: its mistakes, its declarations, what a name is |
| [`std.test`](#stdtest) | Tests and checks; what `qoqi test` runs |
| [`std.layout`](#stdlayout) | Text laid out to fit a width |
| [`std.formatter`](#stdformatter) | The formatter of Qoqi: what `qoqi fmt` runs |
| [`std.ops`](#stdops) | The traits behind operators, loops and brackets; `sorted`, `max`, `join` for any type that has them |

The modules are imported and used like any other ([modules.md](modules.md)): `import std.path;` then `path.dir(file)`, or `import std.path.{dir};` then `dir(file)`. The methods of arrays, texts and numbers need no import (see below).

`print`, `println`, `toString`, `push` and `panic` are not part of the library: they are builtins, available without an import.

## Conventions

**Methods, not functions.** What the library does to an array, a text or a number is a method of it: `items.filter(wanted)`, `name.trim()`, `x.sqrt()`. The tables of `std.arrays` and `std.strings` below list them as `name(receiver, arguments)`, and that of `std.math` as the methods they are: the receiver is what stands before the dot, so `take(items, count)` is called as `items.take(count)`. Nothing is imported for a method: these three modules are part of any program that calls one of their methods. An import is only for the few functions that have nothing to stand on: `arrays.range`, `arrays.fill`, `arrays.flatten`, `arrays.unzip`, `strings.fromCode`, and the constants `math.pi` and `math.e`. A method is handed to another function as any function is, by its name: `texts.map(String.parseInt)` calls `parseInt` on each text, and `keys.map(users.get)` calls `get` of that dictionary.

**Nothing instead of failure.** A function that may have no answer returns an optional, and `null` means "none": the position of something not found, the first item of an empty array, a text that is not a number. Where there is a reason worth knowing, as for a file that cannot be read, it returns a [`Result`](#stdresult) with the reason in it. The type checker then makes sure the program deals with it:

```rust
let n = line.parseInt();      // Int?
if n != null { total += n; }         // an Int in here
let port = text.parseInt() ?? 8080;
```

**A failure is for a mistake in the program.** Asking for characters 2 to 9 of a three-letter text, the square root of a negative number, or a random number below zero stops the program, like an index out of bounds does. The message names the function as the program called it and the line that called it:

```
[ERROR] R0007: std.strings.substring: range 0..5 is outside a text of 3 characters
  --> main.qi:8:19 in function 'shorten'
     |
 8 |     return name.substring(0, 5) + "...";
     |                   ^^^^^^^^^^
  called from main.qi:13:13 in function 'main'
```

That holds however deep in the library the failure happened: the lines of the library are left out, and what is named is the function the program called, `std.csv.parseWith` for a separator it cannot use, not the private one that found out.

**Arrays are not changed** by the functions of `std.arrays`; they return new ones. The exceptions say so (`pop`, `removeAt`, `insertAt`, `clear`, `swap`, `random.shuffle`). A `List` is the reverse: its methods change it, unless they return a new list.

**Ranges** are given as `from, to`: `from` is included, `to` is not. Positions count from 0. In texts they count characters, not bytes, like `text[i]` and `text.len()`.

---

## `std.math`

An `Int` is taken for a `Float` where one is expected, and the two work together as `Float`s (`1 + 2.5` is `3.5`), so `toFloat` is rarely needed: it is there for when the conversion should be seen. Going to an `Int` is never implicit, and there are four ways to lose the fraction.

What there is to do with a number is a method of it: `n.abs()`,
`x.sqrt()`, `price.round()`. Only the constants `math.pi` and `math.e` need
`import std.math;`.

| Method | Result |
|--------|--------|
| `n.toFloat() -> Float` | The same number, as a `Float` |
| `x.floor() -> Int` | The largest whole number not above `x`: `2.7.floor()` is 2, `(-2.7).floor()` is -3 |
| `x.ceil() -> Int` | The smallest whole number not below `x`: `2.1.ceil()` is 3 |
| `x.round() -> Int` | The nearest whole number; halves go away from zero: `2.5.round()` is 3 |
| `x.trunc() -> Int` | `x` without its fraction: `(-2.7).trunc()` is -2 |

The four fail if the number does not fit in an `Int`.

**Whole numbers**

| Method | Result |
|--------|--------|
| `n.abs()` | `n` without its sign |
| `n.min(m)`, `n.max(m)` | The smaller, the larger |
| `n.clamp(low, high)` | `n`, or the nearest limit if it is outside them |
| `n.sign()` | -1, 0 or 1 |
| `n.pow(exponent)` | `n` multiplied by itself `exponent` times. A negative exponent gives 0, except for 1 and -1. Fails past what an `Int` holds, as `*` does: `2.pow(47)` |
| `n.gcd(m)` | Greatest common divisor, never negative: `12.gcd(18)` is 6 |
| `n.lcm(m)` | Least common multiple: `4.lcm(6)` is 12 |
| `n.isEven()`, `n.isOdd()` | |
| `n.sqrt() -> Float` | Square root. Fails for a negative number |
| `n.toString()` | The number as a text |

**Numbers with a fraction**

| Method | Result |
|--------|--------|
| `math.pi`, `math.e` | The constants |
| `x.abs()`, `x.min(y)`, `x.max(y)` | As for whole numbers |
| `x.clamp(low, high)` | `x`, or the nearest limit if it is outside them |
| `x.sign() -> Int` | -1, 0 or 1; 0 for zero and for a `Float` that is not a number |
| `x.sqrt()` | Square root. Fails for a negative number |
| `x.pow(y)` | `x` raised to `y`, which need not be whole: `2.0.pow(0.5)` |
| `x.exp()`, `x.log()` | e raised to `x`; the natural logarithm, which fails for zero and negative numbers |
| `x.sin()`, `x.cos()`, `x.tan()` | Angles in radians |
| `y.atan2(x)` | The angle of the point (x, y), from -π to π |
| `x.radians()`, `x.degrees()` | From degrees to radians, and back |
| `x.toString()` | The number as a text |

```rust
// The length of the diagonal of a 3 by 4 rectangle
let a = 3;
let b = 4;
let diagonal = (a * a + b * b).sqrt();    // 5.0
```

---

## `std.strings`

| Function | Result |
|----------|--------|
| `len(text) -> Int` | How many characters the text has. This is the only way to ask: a text has no `.length` |
| `byteLength(text) -> Int` | How many bytes it takes in UTF-8: `"é"` is one character and two bytes |

**Taking apart**

| Function | Result |
|----------|--------|
| `substring(text, from, to) -> String` | The characters from `from` up to, not including, `to`. Fails if the range is not inside the text |
| `from(text, from)` | From a position to the end |
| `first(text, count)`, `last(text, count)` | The first or last `count` characters; the whole text if it is shorter |
| `split(text, separator) -> [String]` | The pieces between occurrences of the separator: `split("a,b", ",")` is `["a", "b"]`. An empty separator gives the characters |
| `chars(text) -> [String]` | The characters |
| `lines(text) -> [String]` | The lines, without their line ends |
| `words(text) -> [String]` | What is between spaces, tabs and line ends |

**Putting together**

| Function | Result |
|----------|--------|
| `join(parts, separator) -> String` | The parts with the separator between them. `[Int]` and `[Float]` have it too: `[1, 2, 3].join(", ")` is `"1, 2, 3"` |
| `repeat(text, count)` | The text `count` times over. Fails for a negative count |
| `padLeft(text, width, fill = " ")`, `padRight(text, width, fill = " ")` | The text with `fill` before or after it, up to `width` characters: `"7".padLeft(3, "0")` is `"007"` |
| `reverse(text)` | The characters in the opposite order |

Building a long text piece by piece with `+=` copies everything so far at each step. Collect the pieces in an array and `join` them once.

**Searching**

| Function | Result |
|----------|--------|
| `indexOf(text, part) -> Int?` | Where `part` first occurs, or `null` |
| `cut(text, separator) -> (String, String)?` | What is before the first separator, and what is after it: `let (name, value) = "port=80".cut("=") ?? ("", "");` |
| `lastIndexOf(text, part) -> Int?` | Where it last occurs, or `null` |
| `contains(text, part)`, `startsWith(text, start)`, `endsWith(text, end)` | |
| `count(text, part) -> Int` | How many times `part` occurs, not counting overlaps |

**Changing**

| Function | Result |
|----------|--------|
| `replace(text, old, with)` | Every occurrence of `old` replaced. Fails if `old` is empty |
| `upper(text)`, `lower(text)` | |
| `capitalize(text)` | The first character in upper case |
| `trim(text)` | Without the spaces, tabs and line ends at both ends |
| `trimStart(text)`, `trimEnd(text)` | Without them at the start only, or at the end only: `"  a b  ".trimStart()` is `"a b  "` |

**Asking**

| Function | Result |
|----------|--------|
| `isEmpty(text)` | No characters at all |
| `isBlank(text)` | Empty, or only spaces, tabs and line ends |
| `isDigits(text)` | Every character is a digit, and there is at least one |
| `isLetters(text)`, `isAlphanumeric(text)` | Every character is a letter of any alphabet (`"été"`), or a letter or a digit; `false` for `""` |
| `isSpaces(text)` | Every character is a space, a tab or a line end; `false` for `""`, which `isBlank` accepts |
| `isUpper(text)`, `isLower(text)` | There are letters, all capitals or none: `"HTTP/2".isUpper()` |

What a lexer asks of the character it is at: `if c.isLetters() || c == "_" { ... }`.

**Numbers and characters**

| Function | Result |
|----------|--------|
| `parseInt(text) -> Int?` | The whole number the text spells, or `null`: `parseInt("42")`, `parseInt(" -7 ")`. Spaces around it are ignored |
| `parseFloat(text) -> Float?` | Likewise, for a number written the plain way: a sign or none, digits with a point among them or not, an exponent or none. `"2.5"`, `"-1e3"`, `".5"` and `"5."` are numbers; `"nan"`, `"inf"`, `"1_000"` and `"0x1p4"` are not |
| `code(text) -> Int` | The number of the first character: `code("A")` is 65. Fails for `""` |
| `fromCode(code) -> String` | The character with that number: `fromCode(65)` is `"A"` |
| `hash(text) -> Int` | A number that is the same for equal texts and almost always different otherwise. Never negative |

Going the other way, any value becomes text with the builtin `toString`.

```rust
let line = "name = Ada Lovelace";
let at = line.indexOf("=");
if at != null {
    let key = line.first(at).trim();          // "name"
    let value = line.from(at + 1).trim();     // "Ada Lovelace"
}
```

---

## `std.arrays`

Generic functions on plain arrays. Type arguments are inferred: `[1, 2, 3].reversed()`. Where there is nothing to infer from, write them: `[].first()`.

| Function | Result |
|----------|--------|
| `len<T>(items) -> Int` | How many items the array holds. This is the only way to ask: an array has no `.length` |

**Making**

| Function | Result |
|----------|--------|
| `range(from, to) -> [Int]` | The whole numbers from `from` up to, not including, `to` |
| `fill<T>(count, value) -> [T]` | `count` times the same value. This is how to get an array of a given size |
| `copy<T>(items)` | A new array with the same items |
| `slice<T>(items, from, to)` | The items from `from` up to, not including, `to`. Positions outside the array are brought back to its ends |
| `concat<T>(first, second)` | One after the other |
| `reversed<T>(items)` | |
| `without<T>(items, index)` | Without the item at `index`. An index outside the array changes nothing |
| `inserted<T>(items, index, value)` | With `value` at `index`, the rest moved up. An index at or past the end puts it at the end; a negative one changes nothing |

**Changing the array itself**

| Function | Does |
|----------|------|
| `pop<T>(items) -> T?` | Takes the last item out and returns it; `null` for an empty array. Takes the same time however long the array is |
| `removeAt<T>(items, index) -> T?` | Takes the item at `index` out and returns it, the items after it moving down. `null`, and nothing changed, if there is none there |
| `insertAt<T>(items, index, value)` | Puts `value` at `index`, the items from there on moving up. An index at or past the end puts it at the end; a negative one changes nothing, as with `inserted` |
| `clear<T>(items)` | Takes every item out |

With `push`, these make an array a stack (`push`, `pop`) or a queue (`push`, `removeAt(items, 0)`). They change the array they are given, so everything that holds it sees the change, and they make no new array: one made shorter keeps the room it had, to grow into again.

```rust
let stack = [1, 2];
stack.push(3);
let top = stack.pop();          // 3, an Int?; stack is [1, 2]
stack.insertAt(0, 0);         // [0, 1, 2]
let first = stack.removeAt(0);

while !stack.isEmpty() {        // until nothing is left
    let item = stack.pop();
}
```

Two things to know:

- **`null` from an array of optionals.** In a `[Int?]` an item can itself be `null`, and `pop` then gives `null` for that item as it does for an empty array. Ask `isEmpty` (or `len`) before, as the loop above does, instead of waiting for `null`.
- **Not inside `for ... in` over the same array, to go over what is left.** That loop goes over the items there when it began, those pushed after not among them, and ends where it is when the array is made shorter under it: the items that moved into a place it passed are not seen. Use `while` with an index that only moves on when nothing was removed, go down from the end, or loop over `items.copy()`:

```rust
let i = 0;
while i < tasks.len() {
    if tasks[i].done { tasks.removeAt(i); } else { i++; }
}
```

**One item**

| Function | Result |
|----------|--------|
| `first<T>(items) -> T?`, `last<T>(items) -> T?` | `null` for an empty array |
| `at<T>(items, index) -> T?` | The item there, or `null`. `items[index]` fails instead |
| `find<T>(items, wanted) -> T?` | The first item the function accepts |
| `findIndex<T>(items, wanted) -> Int?` | Its position |
| `indexOf<T>(items, wanted) -> Int?` | The position of the first item equal to `wanted`, or `null` |

**Asking**

| Function | Result |
|----------|--------|
| `isEmpty<T>(items)` | |
| `contains<T>(items, wanted)` | An item is equal to `wanted` |
| `any<T>(items, wanted)` | The function accepts at least one item |
| `all<T>(items, wanted)` | The function accepts every item. True for an empty array |
| `count<T>(items, wanted) -> Int` | How many it accepts |

**Every item**

| Function | Result |
|----------|--------|
| `map<T, U>(items, convert) -> [U]` | What the function makes of each item |
| `filter<T>(items, wanted) -> [T]` | The items the function accepts |
| `fold<T, A>(items, start, combine) -> A` | One value from all the items: starts with `start`, then `combine(value so far, item)` for each |
| `reduce<T>(items, combine) -> T?` | The items combined two by two from the first, `combine(so far, item)`; `null` for none |
| `each<T>(items, action)` | Calls the function with each item |

**Order**

| Function | Result |
|----------|--------|
| `sorted<T>(items, before) -> [T]` | In order, where `before(a, b)` says whether `a` must come first. Items equal in that order keep the order they had |
| `swap<T>(items, a, b)` | **Changes the array**: the two items change places |

**Numbers and texts**

| Function | Result |
|----------|--------|
| `sum(numbers) -> Int` | |
| `smallest(numbers) -> Int?`, `largest(numbers) -> Int?` | `null` for an empty array |
| `sortedNumbers(numbers)`, `sortedTexts(texts)` | Smallest first; alphabetical |

These are methods of `[Int]`, and all but `sortedTexts` of `[Float]` as well, giving a `Float`: `prices.sum()`, `areas.largest()`. `[Int]`, `[Float]` and `[String]` also take `sorted()` without a function, smallest first or alphabetical, and with one like any array: `scores.sorted((a, b) -> a > b)` for the largest first.

**Pieces and groups**

| Function | Result |
|----------|--------|
| `take(items, count)`, `drop(items, count)` | The first `count` items; all but those |
| `chunks(items, size) -> [[T]]` | Pieces of `size`, the last one shorter if it does not divide |
| `flatten(arrays) -> [T]`, `flatMap(items, convert)` | |
| `groupBy(items, name) -> Dict<[T]>` | The items sorted into groups by a text worked out from each |
| `countBy(items, name) -> Dict<Int>` | How many items give each text |
| `unique(items)`, `uniqueBy(items, name)` | Without repeats; the first of each is kept. `unique` is for `[String]`, `[Int]` and `[Float]` |
| `partition(items, wanted) -> ([T], [T])` | The items a function accepts, and the others: `let (even, odd) = numbers.partition(n -> n.isEven());` |
| `zip(first, second) -> [(A, B)]` | The items of two arrays side by side, as many as the shorter has |
| `unzip(pairs) -> ([A], [B])` | The other way round |
| `sortedBy<R: Ordered>(items, rank: fn(T) -> R)` | In the order of a value worked out from each, smallest first: a number, a text, anything [`Ordered`](#stdops). `people.sortedBy(p -> p.name)`, `people.sortedBy(p -> p.height)` |
| `sortedByText(items, name)` | The same, for a text |
| `maxBy<R: Ordered>(items, rank) -> T?`, `minBy<R: Ordered>(items, rank) -> T?` | The item ranked highest, or lowest; the first of several ranked the same. `null` for an empty array |
| `sumOf(items, amount) -> Int` | |

**Equal**, for `indexOf` and `contains`, means what `==` means: numbers, texts and booleans are equal when they have the same value, arrays and structs when what they hold is, and a type that implements `Equal` when its `equals` says so.

```rust
let people = [Person { name: "Ada", age: 36 }, Person { name: "Linus", age: 21 }];

let adults = people.filter(p -> p.age >= 18);
let names = adults.map(p -> p.name);
let oldestFirst = people.sorted((a, b) -> a.age > b.age);
let totalAge = people.fold(0, (sum, p) -> sum + p.age);
```

---

## `std.list`

`List<T>` is an array in a struct, with the functions of `std.arrays` as methods. Calls read left to right and can be chained.

```rust
import std.list;

let names = list.of(["ada", "linus"]);
names.add("grace");
let long = names.filter(n -> n.len() > 3).sorted((a, b) -> a < b);
println(long);                          // ["grace", "linus"]: a list prints as an array does

for name in names { println(name); }    // a list goes where an array does
names[0] = "Ada";                       // as with an array, a position that is not there stops the program
println(names[0]);
```

| Function | Result |
|----------|--------|
| `list.empty<T>() -> List<T>` | An empty list. The type has to be written |
| `list.of<T>(items) -> List<T>` | A list of the items of an array. The list has its own copy |

**Methods that change the list**

They change the array the list holds, as the functions of [`std.arrays`](#stdarrays) that change an array do. As there, do not take items out of a list inside a `for ... in` over that same list: the loop counted them before it started. Loop over `names.toArray()`, or use `while` with `names.len()`.

| Method | Does |
|--------|------|
| `add(value)`, `addAll(values)` | Adds at the end |
| `set(index, value)` | Replaces the item there. Fails if there is none |
| `insert(index, value)` | Puts `value` at `index`, moving the rest up. An index at or past the end adds it at the end; a negative one changes nothing |
| `removeAt(index) -> T?` | Takes the item out and returns it; `null` if there is none there |
| `pop() -> T?` | Takes out the last item; `null` for an empty list |
| `clear()` | |
| `sort(before)` | Puts the list itself in order |

**Methods that read**

| Method | Result |
|--------|--------|
| `len()`, `isEmpty()` | |
| `get(index) -> T?` | The item there, or `null` |
| `first() -> T?`, `last() -> T?` | |
| `find(wanted) -> T?`, `findIndex(wanted) -> Int?` | |
| `contains(value)`, `indexOf(value) -> Int?` | By equality; see [`std.arrays`](#stdarrays) |
| `any(wanted)`, `all(wanted)`, `count(wanted)` | |
| `maxBy<R: Ordered>(rank) -> T?`, `minBy<R: Ordered>(rank) -> T?` | As for arrays |
| `fold<A>(start, combine) -> A`, `reduce(combine) -> T?` | |
| `sumOf(amount) -> Int` | |
| `countBy(name) -> Dict<Int>` | How many items give each text |
| `each(action)` | |
| `toArray() -> [T]` | An array of the items; changing it does not change the list |

**Methods that return a new list**

`map<U>(convert)`, `filter(wanted)`, `sorted(before)`, `sortedBy(rank)`, `reversed()`, `slice(from, to)`, `take(count)`, `drop(count)`, `flatMap<U>(convert)`, `uniqueBy(name)`, `concat(other: List<T>)`, `copy()`. They do what the methods of arrays of the same names do, and return a `List`; so do those that give several: `chunks(size) -> List<List<T>>`, `partition(wanted) -> (List<T>, List<T>)`, `groupBy(name) -> Dict<List<T>>`.

`map` and `fold` have a type parameter of their own, for what they produce. It is worked out from the function passed, or can be written: `names.map<Int>(n -> n.len())`.

A list prints as an array does, `[1, 2, 3]`, alone, inside another value and in `"${...}"`.

---

## `std.dict`

`Dict<V>` (a dictionary) finds values by a text key: finding a key takes about the same time however many there are.

Its keys and values are two arrays, in the order the keys were set. Up to eight keys are simply looked through, so a small dictionary is three objects and costs next to nothing to make; a program can have one per record, per scope, per request. Past eight the machine keeps an index of where each key is.

```rust
let ages = {"ada": 36, "linus": 21};     // a literal, or:
let more = dict.empty<Int>();
more.set("grace", 85);

let age = ages.get("ada");          // Int?
if age != null { println(age + 1); }
println(ages.get("nobody") ?? 0);
```

| Function / method | Result |
|-------------------|--------|
| `{"ada": 36}`, `dict.of(pairs) -> Dict<V>` | A dictionary of entries; a literal with texts for keys is a `Dict`, and `let d: Dict<Int> = {};` an empty one |
| `dict.empty<V>() -> Dict<V>` | An empty dictionary. The type of the values has to be written |
| `set(key, value)` | Sets the value of a key, replacing the one it had |
| `get(key) -> V?` | The value, or `null` if the key has none |
| `getOr(key, fallback) -> V` | The value, or the fallback |
| `update(key, start, change)` | Sets the key to what a function makes of its value, or of `start` if it has none. Counting: `counts.update(word, 0, n -> n + 1)` |
| `getOrSet(key, make) -> V` | The value, set first to what `make()` gives if the key has none. Grouping: `groups.getOrSet(letter, () -> []).push(word)` |
| `has(key) -> Bool` | |
| `remove(key) -> Bool` | Removes a key; whether it was there |
| `len()`, `isEmpty()` | |
| `keys() -> [String]` | The keys, in the order they were first set |
| `sortedKeys() -> [String]` | In alphabetical order |
| `entries() -> [(String, V)]` | Each key with its value: `for (name, age) in ages.entries() { ... }` |
| `values() -> [V]` | The values, in the order of their keys |
| `each(action)` | Calls `action(key, value)` for each |
| `copy() -> Dict<V>` | A dictionary of its own with the same entries: setting a key of one leaves the other alone |

A dictionary takes brackets and loops: `ages["ada"]` is what `get` gives, a value or `null`; `ages["ada"] = 36;` is `set`; and `for name in ages { ... }` goes through the keys. Counting reads `counts[word] = (counts[word] ?? 0) + 1;`. Two dictionaries are `==` when they have the same keys with equal values, and one prints as its literal: `{"ada": 36}`.

Keys are compared exactly: `"a"` and `"A"` are two keys, and `""` is a key.

The values can be of any type, including arrays, structs and other dictionaries (`dict.empty<Dict<Int>>()`). For keys that are not texts, there is [`Map`](#stdmap).

```rust
// Group words by their first letter
let groups = dict.empty<[String]>();
for word in words {
    groups.getOrSet(word.first(1), () -> []).push(word);
}
```

## `std.map`

`Map<K, V>` finds values by a key of any type: a number, a value of an enum, a struct, a tuple. Two keys are the same key when they are written the same, as `toString` writes them, and are `==`: so `1` and `"1"` are two keys of a `Map<Int | String, V>`. It takes brackets and loops as a `Dict` does, and prints as its literal: `{(1, 1): "ada"}`.

```rust
let seats = {(1, 1): "ada", (1, 2): "alan"};   // keys that are not texts: a Map
seats[(2, 1)] = "grace";
let counts = map.empty<Fruit, Int>();
for fruit in basket { counts.update(fruit, 0, n -> n + 1); }
let scores: Map<Player, Int> = {};
```

| Function / method | Result |
|-------------------|--------|
| `{key: value}`, `map.of(pairs) -> Map<K, V>` | A map of entries; a key given twice has the value given last |
| `map.empty<K, V>() -> Map<K, V>` | An empty map |
| `set`, `get`, `getOr`, `getOrSet`, `update`, `has`, `remove`, `len`, `isEmpty` | As for `Dict`, with `K` for `String` |
| `keys() -> [K]`, `values() -> [V]`, `entries() -> [(K, V)]`, `each(action)` | In the order the keys were first set |
| `copy() -> Map<K, V>` | A map of its own with the same entries |

A `Map` has no `sortedKeys`, which is a `Dict`'s: keys of any type have no alphabetical order. `keys().sortedBy(...)` puts them in one.

A key is found by how it is written, then by `==` among the keys written the same way: finding one takes about the same time however many there are.

---

## `std.option`

Functions on optionals: `T?`, a value or `null`. They carry "or nothing" through a series of steps, so that each step does not need its own null test.

```rust
import std.option;

// Without: one test per step
let line = io.readLine();
if line != null {
    let n = line.parseInt();
    if n != null {
        println(n * 2);
    }
}

// With: each step runs only if the one before gave a value
let doubled = option.map(option.then(io.readLine(), text -> text.parseInt()), n -> n * 2);
```

| Function | Result |
|----------|--------|
| `map<T, U>(value: T?, convert: fn(T) -> U) -> U?` | The value turned into another, or `null` if there was none |
| `then<T, U>(value: T?, step: fn(T) -> U?) -> U?` | The same, for a step that may itself have no answer |
| `filter<T>(value: T?, wanted) -> T?` | The value if the function accepts it, `null` otherwise |
| `mapOr<T, U>(value: T?, fallback: U, convert) -> U` | The value turned into another, or `fallback` |
| `or<T>(first: T?, second: T?) -> T?` | The first value if there is one, otherwise the second |
| `orElse<T>(value: T?, make: fn() -> T) -> T` | The value, or what the function makes. Unlike `value ?? fallback`, the fallback is only worked out when needed |
| `each<T>(value: T?, action)` | Calls the function with the value, if there is one |
| `isSome<T>(value)`, `isNone<T>(value)` | |
| `expect<T>(value: T?, message: String) -> T` | The value, or the program stops with the message |
| `okOr<T, E>(value: T?, failure: E) -> Result<T, E>` | `Ok` with the value, or `Err` with the failure when there is none |
| `values<T>(items: [T?]) -> [T]` | The items of an array that are not `null` |

All of them but `values` are also methods of every optional, with no import: `users.get(key).map(u -> u.name)`, `io.env("HOME").expect("HOME is not set")`. They are written `impl<T> T? { ... }`, which a program can use for methods of its own.

`map` is for a step that always has an answer (`fn(Int) -> String`), `then` for one that may not (`fn(String) -> Int?`). Using `map` with the second kind would give an optional of an optional; `then` keeps it flat.

What comes out is an ordinary optional: `??` gives it a fallback, and a test against `null` makes it a plain value inside the test.

```rust
// The name of a user's manager, through two lookups and a field that may be null
let manager = option.then(users.get(key), u -> u.manager);
let found = option.then(manager, users.get);
println(option.mapOr(found, "no manager", u -> u.name));
```

Type arguments are worked out from the values and functions passed. A function is passed by its name, `toString`, and so is a method: of a type, `String.parseInt` or `String.trim`, which takes the text as its argument, or of a value, `users.get`, which looks in that dictionary. `option.then(io.readLine(), String.parseInt)` reads as the steps it takes.

There is no separate `Option` type with `Some` and `None`: `T?` is that type, and the type checker already refuses to use one as a plain value. These functions add the chaining.

---

## `std.result`

For failures: returning one with its reason, and surviving one that would stop the program. The whole subject is in [errors.md](error-handling.md); this is the reference.

**`Result<T, E>`**: `enum Result<T, E> { Ok(T), Err(E) }`, the value a function produced or the reason there is none. A `Result<Void, E>` is for an action that has nothing to give back: `Ok()` is its success. The name `Result` needs no import: every file has it, unless it declares a `Result` of its own. The rest of the module (`attempt`, `Failure`, `Kind`) is imported as usual.

| Method | Gives |
|--------|-------|
| `isOk()`, `isErr()` | |
| `value() -> T?`, `reason() -> E?` | One or the other, or `null` |
| `or(fallback) -> T` | The value, or the fallback |
| `orElse(make: fn(E) -> T) -> T` | The value, or what the function makes of the reason: `io.readFile(path).orElse(error -> "(${error.describe()})")`. Unlike `or`, worked out only when needed |
| `map<U>(convert)`, `mapErr<F>(convert)` | The value, or the reason, turned into another |
| `then<U>(step) -> Result<U, E>` | A next step that can fail too |
| `expect(message) -> T` | The value; stops the program if there is none |

`or` and `orElse` are named as those of an optional are: `or` takes the fallback itself, `orElse` a function that makes it.

| Function | Gives |
|----------|-------|
| `collect<T, E>(items: [Result<T, E>]) -> Result<[T], E>` | `Ok` with the values of all the results, in their order, or the first `Err` among them: `result.collect(lines.map(parseOrder))?` |

**Failures that stop the program**

| Function | Does |
|----------|------|
| `attempt<T>(action: fn() -> T) -> Result<T, Failure>` | Runs the function; if it stops, the program goes on and the failure is returned |
| `guard(action: fn() -> Void) -> Failure?` | The same, for a function run for what it does |
| `stack(skip: Int) -> [Location]` | The calls in progress, innermost first, leaving out `skip` of them: for an error of your own that says where it comes from |
| `trace(message, stack) -> String` | The message and the calls, over several lines |

| Type | Holds |
|------|-------|
| `Failure` | `kind: Kind`, `message`, `at: Location`, `stack: [Location]`; `describe()`, `trace()`. It prints as `describe()` writes it |
| `Kind` | `Panic`, `Bounds`, `Cast`, `Arithmetic`, `Depth`, `Memory`, `Library`, `Other` |
| `Location` | `function`, `file`, `line`, `column`; `describe()` |

The builtin `panic(values...)`, which stops the program, needs no import.

---

## `std.runtime`

`runtime.context()` returns a snapshot of the task making the call. A helper can skip its own frame to report the line of the program that called it.

```qoqi
import std.runtime;

fn report(message: String) {
    let ctx = runtime.context(1);
    println(ctx.caller?.function, ctx.flow?.id, ctx.step?.attempt, message);
}

fn main() {
    report("ready");  // main null null ready
}
```

| Function | Result |
| --- | --- |
| `context(skip: Int = 0) -> Context` | A fresh snapshot. Changing it leaves the running program's context alone. |
| `inFlow() -> Bool` | True inside a running flow, including its steps. |
| `inStep() -> Bool` | True inside a step run by the flow runtime, including tasks the step starts. |

The two checks work without walking the stack. The same methods on a `Context` check the snapshot instead.

| Field of `Context` | Meaning |
| --- | --- |
| `program: ProgramInfo` | `name: String?` is the deployment name or the entry filename without `.qi`. `version: String?` is the executing program's fingerprint. Either can be absent in an embedded machine. |
| `task: TaskInfo` | `id: Int` is [`task.current()`](#stdtask). `parent: Int?` identifies the spawning task within this machine. `name: String` is its logical path. |
| `flow: FlowInfo?` | The instance's `id`, flow type `name`, `version`, optional parent instance ID `parent`, last `stage` (initially null) and number of stages passed `pass`. A step can execute newer code than its instance. |
| `step: StepInfo?` | The active step's `name`, `key` and `attempt`, starting at 1. The last two agree with `flow.key()` and `flow.attempt()`. |
| `caller: result.Location?` | The call site in this task, or null when `skip` is negative or beyond the stack. |
| `cancellation: String?` | The reason already received through `flow.cancelled()`, or the cancellation reason while undoing work. Reading it never consumes a signal. |

Calling a `step fn` from `main` leaves both `flow` and `step` null. Calling one from another step keeps the outer step's identity. A [trial](../../guides/testing-flows.md) runs a real flow in memory. Replacement functions supplied by a test run in the test's own machine.

Use the logical flow and step keys to correlate effects. Task numbers, source locations and code versions can change on a replay or deployment. Keep those for diagnostics. The compiler checks effects in both branches of an `if`, even when its condition is `runtime.inFlow()`.

---

## `std.context`

A caller can supply a value to the functions it calls without passing it through every intermediate function. The declared type is the key. Give values with different meanings their own types, even if both hold a string.

```qoqi
import std.context;
import std.task;

struct Tenant { id: String; }

fn tenant() -> String {
    return context.get<Tenant>()?.id ?? "none";
}

fn main() {
    let child = context.with(Tenant { id: "north" }, fn() -> task.Task<String> {
        println(context.with(Tenant { id: "south" }, tenant));  // south
        return task.start(tenant);
    });

    println(tenant());                        // none
    println((wait child).expect("tenant"));   // north
}
```

| Function | What it does |
| --- | --- |
| `with<T, R>(value: T, action: fn() -> R) -> R` | Bind `T` while running `action`. Restore the previous binding on return or failure. |
| `get<T>() -> T?` | Read the nearest binding for exactly `T`, or null. |
| `has<T>() -> Bool` | Test whether `T` is bound, including a bound null. |
| `isEmpty() -> Bool` | Test whether the task has any bindings. |
| `current() -> Context` | Capture the current bindings for later. |
| `empty() -> Context` | Make an empty context. Use `context.empty().run(work)` to start a scope without inherited values. |
| `bind<R>(action: fn() -> R) -> fn() -> R` | Return a callback that uses the bindings present when it was made. |

On a captured context, `get<T>()` and `has<T>()` inspect its bindings. `saved.with(value)` derives a new context and leaves `saved` unchanged. `saved.run(action)` installs exactly those bindings for the call and returns the action's result. For example, `context.empty().with<String?>(null)` has a binding for `String?` and none for `String`.

**Tasks.** A task inherits the bindings at the call to `task.start` or `task.run`. Rebinding a type in one task leaves its siblings alone. The values themselves keep their usual reference semantics. Tasks can still share a mutable value.

**Flows.** An active scope survives a wait and resumption. Values in a suspended flow can be saved with it, so keep credentials out of the context. A durable step or a child flow starts with its own empty context. Pass the required data as ordinary arguments or flow fields, then use `context.with` inside the step or child. This makes the inputs available on a retry and when another version runs the step. See [`std.runtime`](#stdruntime) for the execution metadata supplied by the runtime.

---

## `std.trace`

Use `emit` for a single event and `withSpan` to measure an operation. Both work in plain programs, flows and steps.

```qoqi
import std.trace;

struct ModelUsage { input: Int; output: Int; }

fn main() {
    trace.withSpan("analysis", fn(op: trace.Span) {
        op.set("model", "demo");
        trace.emit(ModelUsage { input: 40, output: 10 });
    });
}
```

The program writes two JSON lines to standard error. The event is named `ModelUsage` and its `data` contains the two counts. The completed span carries the same `spanId`, the model in `data` and elapsed wall time in `durationMs`, including waits.

| Function | Behavior |
| --- | --- |
| `trace.emit(value)` | Uses the declared type name and `json.encode(value)`. |
| `trace.measure(name, value, unit = "", key = "")` | Records a numeric sample. The value is a `Float`. Its attributes are those of the context. |
| `trace.withAttributes(attributes, action)` | Gives the measures recorded during `action`, and in the tasks it starts, these attributes, a `Dict<String>`: `{"model": "claude-haiku-5-5"}`. Those of an outer call are kept; an inner one wins on a name they share. |
| `trace.total(name, over)` | Adds up the samples of a measure the instances of this program recorded over the last `over`, a `Duration`, whatever their flow: what a budget is checked against. Read in a step; outside a flow it is `0`. |
| `trace.withSpan(name, action)` | Passes the active span to `action`, returns its result and closes the span with `defer`, including on panic. Nested spans have a `parentSpanId`. |
| `trace.current()` | Returns the innermost scoped span or `null`. |
| `trace.span(name)` | Starts a manual measurement. Call `defer op.end();` after creating it. This leaves the current binding unchanged. |
| `op.set(key, value)` | Saves a JSON attribute. A later value replaces an earlier one. |
| `op.end()` | Emits the completed span once. Further calls to `set` and `end` have no effect. |
| `trace.withConsole(action)` | Publishes traces from a plain program to the daemon for the duration of the call. |
| `trace.withSink(write, action)` | Sends the records to a synchronous `fn(Json) -> Void` during `action` and returns the action's result. Useful for testing. |

The records include the program, task and call site, plus the flow, stage, step and attempt when available. For spans this describes where the span started. Scoped spans and sinks use [`std.context`](#stdcontext). Tasks inherit the scope. A durable step or child flow starts with its own scope.

**In the console**, select **Event log → Trace** or filter an execution's timeline by **Trace**. Search by event name or span ID. Expand a record to inspect the data and source location. The [support agent](../../../examples/agent/README.md) shows how to opt in to a summary per turn.

**Storage.** The daemon journals explicit trace records independently of ordinary output. The private service sets `QOQI_TRACE=0` to suppress publication to the daemon journal and live feed. Custom sinks are unaffected. Exclude secrets, prompts and personal data. The default destination replaces records larger than 16 KiB with a size warning. A custom sink receives the original JSON value. Records may repeat after a retry or replay, and a crash may lose buffered records. Use the stored step result for decisions and billing.

### Sending traces from a plain program

Start `qoqi serve`, then run this file with `qoqi run main.qi`. No deployment is needed.

```qoqi
import std.trace;

struct ModelUsage { tokens: Int; }

fn main() {
    trace.withConsole(fn() {
        trace.withSpan("analysis", fn(op: trace.Span) {
            op.set("model", "demo");
            trace.emit(ModelUsage { tokens: 12 });
            trace.measure("session.cost", 0.0042, "USD");
        });
    });
}
```

In **Event log**, choose **Programs** under **Source**. Follow the session link to see just this call's records. Each `withConsole` call creates a fresh session. Tasks inherit it through `std.context`. The action returns its usual result. After the call, the previous destination applies again.

The library uses `QOQI_PATH/daemon.json` (by default `~/.qoqi/daemon.json`). For a remote daemon, provide both `QOQI_URL` and `QOQI_TOKEN` in the environment. A URL supplied this way never receives a token from the local file. Use HTTPS except for a loopback daemon. Keep the token private and send only records that console users may read.

Each [request](../http-api.md#post-apitracessession) waits for a response for up to two seconds. If discovery fails the current destination stays active. If a request fails, the library writes the record and subsequent records in this scope to standard error. A client with `QOQI_TRACE=0` skips the network entirely. Use `withConsole` in ordinary code. Flows already publish via their runtime and the compiler restricts file and network access in flow code.

### Measuring a session

`trace.measure` uses the same destination as `emit`, including a custom sink or standard error outside a flow. A plain program can keep the lines with `qoqi run main.qi 2>session.jsonl` if it writes no other diagnostics. Only `withConsole` opts into sending records to the daemon.

```qoqi
import std.trace;

fn main() {
    trace.measure("session.cost", 0.0042, "USD");
}
```

The amount is an example. [`std.llm`](#stdllm) exposes token counts through `reply.usage` and cumulative counts through `chat.usage`. Calculate the amount using the provider's rates and its accounting for cached tokens. For durable business records, keep the amount and currency in the step result. Measurements are for reporting.

Emit a final session total once per flow execution or program session. **Analytics** groups measurements by name and unit. For each flow execution or program session, only the first value with a given name, unit and key contributes to the total. Program samples contribute to the overall totals and are excluded when a specific flow is selected. The default key is empty. To sum individual calls, give each a different stable key, such as `trace.measure("model.cost", cost, "USD", "turn-${turn}")`. Reusing the key on a retry avoids double counting. Each publication can still appear in the event log. Ordinary events and span attributes do not contribute automatically.

In a flow, the console keeps each sample with the program, the flow and its attributes, and `trace.total` adds them up for the program: what `llm.Model.budget` reads. The journal is indexed every few moments, so the daemon also counts the samples it saw itself since it started, and a total is the larger of the two.

```qoqi
step fn charge(order: Order) -> Result<Charge, Decline> {
    let charge = gateway.charge(order.id, order.cents, flow.key())?;

    trace.withAttributes({"region": order.region}, fn() {
        trace.measure("shop.revenue", order.cents.toFloat() / 100.0, "USD", flow.key());
    });

    return Ok(charge);
}
```

The daemon retains the full journal for 30 days. It keeps the numeric sample, name, unit, flow, time and a hash of its identity for 732 days to cover the longest reporting window. Use short, consistent names and units (up to 255 UTF-8 bytes each). `QOQI_TRACE=0` disables collection of new measurements along with other traces.

---

## `std.io`

Output goes through the builtins `print` and `println`. Reading and writing a file can fail for reasons outside the program; those functions return a [`Result`](#stdresult) and never stop the program.

| Function | Result |
|----------|--------|
| `readLine() -> String?` | A line of input, without its line end. `null` at the end of the input |
| `readBytes(count) -> String?` | The next `count` bytes of the input, as a text: for input that says first how long it is. `null` if the input ends before |
| `ask(question) -> String?` | Prints the question, then reads the answer |
| `readLines() -> [String]` | Every remaining line of the input |
| `readFile(path) -> Result<String, Error>` | The whole content of a file, or why it cannot be read |
| `readFileLines(path) -> Result<[String], Error>` | Its lines |
| `readBase64(path) -> Result<String, Error>` | The bytes of a file in base64, whatever they are, without being read as a text: an image or a PDF put in a JSON document |
| `writeFile(path, text) -> Result<Int, Error>` | Writes the text, replacing what was in the file. How many characters were written |
| `appendFile(path, text) -> Result<Int, Error>` | Adds to the end of the file, creating it if needed |
| `exists(path) -> Bool` | |
| `remove(path) -> Result<String, Error>` | Deletes a file, or a folder that is empty. Gives the path. A folder with all it holds: [`fs.removeAll`](#stdfs) |
| `printError(text)` | Writes to the error output. No line end is added |
| `env(name) -> String?` | An environment variable, or `null` if it is not set |

An `io.Error` says what kind of failure it was, for the program to act on, and the rest for telling a person:

| Field | |
|-------|---|
| `kind: ErrorKind` | `NotFound`, `PermissionDenied`, `IsDirectory`, `NotDirectory`, `AlreadyExists`, `Other` |
| `operation` | What was being done: `"read"`, `"write"`, `"append"`, `"remove"`; from [`std.fs`](#stdfs) `"inspect"` (`info`), `"list"`, `"walk"` (`walk`, `find`), `"create"` (`makeDir`, `makeTempDir`), `"remove"` (`removeAll`), `"rename"`, `"copy"`; from [`std.os`](#stdos) `"run"` |
| `path` | As it was given |
| `message` | As the operating system puts it: `no such file or directory` |
| `stack: [Location]` | Where the program asked for the file |

`describe()` gives one sentence (`cannot read notes.txt: no such file or directory`), `trace()` adds where. An `Error` is [`Show`](#stdops): `println(error)` and `"${error}"` write the sentence, and so does `expect` when it stops.

Input is what the user types, or what is piped in: `qoqi run sum.qi < numbers.txt`.

```rust
import std.io;
import std.io.{ErrorKind};
import std.strings;

fn main() -> Int {
    match io.readFile("notes.txt") {
        case Ok(content): {
            for i, line in content.lines() {
                println(toString(i + 1).padLeft(4), line);
            }
        }
        case Err(error): {
            match error.kind {
                case ErrorKind.NotFound: { println("no notes yet"); }
                default: { io.printError(error.describe() + "\n"); return 1; }
            }
        }
    }
    return 0;
}
```

When the reason does not matter: `io.readFile(path).or("")`.

Paths are relative to the directory the program is run from, not to the program's file. For a file that comes with the program, start from [`os.program()`](#stdos).

---

## `std.time`

| Function | Result |
|----------|--------|
| `now() -> Int` | The time now, a moment: milliseconds since 1 January 1970 |
| `seconds() -> Int` | The same, in whole seconds |
| `ticks() -> Int` | Microseconds since the program started. For measuring: it never jumps when the clock is set |
| `after(length) -> After` | That long from now, to wait for: `wait time.after(2.seconds())` |
| `until(moment) -> After` | A moment, to wait for: `wait time.until(renewal)`. One that has passed is ready at once |
| `since(moment) -> Duration` | How long ago a moment was |
| `stopwatch() -> Stopwatch` | Starts measuring |

A `Stopwatch` has `microseconds()`, `milliseconds()` and `restart()`.

```rust
let watch = time.stopwatch();
work();
println("took", watch.milliseconds(), "ms");
```

### Lengths of time

A length of time is a `Duration`, written as what it is: a number and its unit. A number alone is not one, so that seconds are never taken for milliseconds: `time.after(500)` does not compile, and says to write `500.milliseconds()`.

```rust
wait time.after(2.days());
let renewal = 30.days().fromNow();
wait time.until(renewal);
println(90.minutes(), 1.5.hours() > 80.minutes());      // 1 h 30 min true
```

| Method | Result |
|--------|--------|
| `n.milliseconds()`, `seconds()`, `minutes()`, `hours()`, `days()`, `weeks()` | A `Duration` of that many: `2.days()`. On a `Float`, `seconds()` to `days()`, to the nearest millisecond: `1.5.hours()` |
| `inMilliseconds()`, `inSeconds()`, `inMinutes()`, `inHours()`, `inDays()` | How long it is in a unit, the rest dropped: `90.minutes().inHours()` is `1` |
| `fromNow() -> Int` | The moment that long from now |
| `after(moment) -> Int`, `before(moment) -> Int` | The moment that long after or before another: `3.days().after(started)` |
| `times(count) -> Duration` | So many of it: `self.day.times(30)` |
| `isZero()` | |
| `+`, `-`, `<`, `==`, `toString` | `Duration` is `Add`, `Subtract`, `Ordered`, `Equal` and `Show`: `1.days() + 3.hours()`, and one prints as people say it, `1 day 3 h` |

A moment and a length are not added with `+`: `+` adds two values of one type. `30.days().fromNow()` and `3.days().after(started)` say which is which.

In a flow's fields, from the command line or the pages, a `Duration` is a text with its unit: `"90s"`, `"1h30m"`, `"2d"`, `"250ms"`.

### Dates

A moment is a number, which is what `now` gives. A `Date` is that moment told the way people do, in some time zone.

| Function / method | Result |
|-------------------|--------|
| `time.today() -> Date` | Now, where the program runs |
| `time.utc(moment)`, `time.local(moment)` | A moment as told in UTC, or where the program runs |
| `time.date(year, month, day)`, `dateTime(year, month, day, hour, minute, second)` | In UTC. Numbers out of range carry over: the 32nd of January is the 1st of February |
| `time.parse(text) -> Date?` | Reads `2026-10-13`, `2026-10-13 14:30`, `2026-10-13T14:30:00.250+02:00` (or `+0200`), and the dates of e-mail and of web server logs. The date is told in UTC, whatever zone the text names |
| `timestamp() -> Int` | The moment |
| `atOffset(minutes) -> Date` | The same moment told at a fixed offset from UTC: `atOffset(120)` is `+02:00`, `atOffset(-330)` is `-05:30`. It stays at that offset when moved, across the dates summer time begins or ends |
| `format(pattern)`, `iso()`, `isoTime()` | See below; `2026-10-13`; `2026-10-13T14:30:00Z`, with the milliseconds when there are some, `2026-10-13T14:30:00.250+02:00` |
| `zone() -> String` | The offset as written in a date: `Z` for UTC, `+02:00`, `-05:30` |
| `plus(length)`, `plusDays(n)`, `plusMonths(n)`, `startOfDay()` | New dates: `plus(36.hours())`, a negative length going back |
| `daysUntil(other) -> Int` | Days of the calendar, not lengths of 24 hours |
| `isBefore(other)`, `isAfter(other)`, `isSameDay(other)` | |
| `time.daysIn(year, month)`, `isLeapYear(year)`, `monthName(month)` | |
| `<`, `==`, `compare`, `toString` | `Date` is `Ordered`, `Equal` and `Show`: dates compare as the moments they are, whatever zone each is told in, so `ops.sorted(dates)` and `ops.largest(dates)` work, and one prints as `isoTime()` writes it |

A `Date` has the fields `year`, `month` (1 for January), `day`, `hour`, `minute`, `second`, `millisecond`, `weekday` (an enum, `Weekday.Monday` to `Weekday.Sunday`, with `name()` and `isWeekend()`), `dayOfYear` and `offset` (minutes ahead of UTC).

In a pattern for `format`:

| | | | |
|---|---|---|---|
| `YYYY` 2026 | `YY` 26 | `MMMM` October | `MMM` Oct |
| `MM` 10 | `M` 10 | `DD` 03 | `D` 3 |
| `dddd` Tuesday | `ddd` Tue | `HH` 09 | `H` 9 |
| `hh` 09 (of 12) | `h` 9 | `A` AM | `mm` 05 |
| `ss` 07 | `SSS` 042 | `Z` +02:00 | `[text]` kept as it is |

```rust
let today = time.today();
println(today.format("dddd D MMMM YYYY"));       // Tuesday 13 October 2026
println(today.plusDays(30).iso(), today.daysUntil(time.date(2027, 1, 1)));
```

---

## `std.random`

| Function | Result |
|----------|--------|
| `seed(n)` | Makes the numbers that follow the same on every run, for the same `n` |
| `below(limit) -> Int` | From 0 up to, not including, `limit`. Fails if the limit is below 1 |
| `between(low, high) -> Int` | From `low` to `high`, both included. Fails if `low` is above `high` |
| `float() -> Float` | From 0.0 up to, not including, 1.0 |
| `chance(probability) -> Bool` | True with that probability: `chance(0.25)` one time in four |
| `pick<T>(items) -> T?` | One of the items; `null` for an empty array |
| `shuffle<T>(items)` | **Changes the array**: puts its items in a random order |
| `uuid() -> String` | A random identifier: `3f2b8c1e-9d4a-4f6b-8a1c-0e5d7b9f2a4c`, from the secure generator: `seed` does not repeat it |
| `token(bytes) -> String` | A secret nobody can guess, in hexadecimal: `token(16)` for a session |

Without `seed` the numbers differ on every run. With it they repeat, which is what a test or a replay needs.

These numbers are for games and simulations. They are not fit for passwords or keys: `uuid` and `token` are, coming from the secure generator of the system.

---

## `std.path`

Paths taken apart and put together. Nothing here touches the disk. The separator is that of the system the program runs on.

| Function | Result |
|----------|--------|
| `join(parts) -> String` | The parts put together and tidied: `join(["a", "b/", "../c.txt"])` is `a/c.txt` |
| `inside(folder, name) -> String` | `inside("notes", "todo.txt")` is `notes/todo.txt` |
| `base(path)`, `dir(path)` | The last part; all but the last part |
| `extension(path)` | With its dot: `.txt`, `.gz` for `archive.tar.gz`; `""` if there is none. The dots a name starts with are not one: `.bashrc` has none |
| `stem(path)` | The last part without its extension: `.bashrc` for `.bashrc` |
| `withExtension(path, extension)` | `withExtension("a/b.md", ".html")` is `a/b.html`; `withExtension(".bashrc", ".bak")` is `.bashrc.bak` |
| `parts(path) -> [String]` | `"a/b/c.txt"` gives `["a", "b", "c.txt"]` |
| `clean(path)` | The shortest path that means the same |
| `isAbsolute(path)`, `absolute(path)` | |
| `matches(pattern, name) -> Bool` | `*` stands for any characters, `?` for one: `matches("*.txt", "todo.txt")` |
| `relative(from, to) -> String?` | The path from a folder to another path: `relative("app/src", "app/lib")` is `../lib`; `null` where there is none, as between two drives |
| `separator()` | `/`, or `\` on Windows |

---

## `std.fs`

Folders and the files in them. Reading and writing the *content* of a file is in [`std.io`](#stdio). Like there, what can fail returns a `Result` whose reason is an `io.Error`.

| Function | Result |
|----------|--------|
| `list(folder) -> Result<[Entry], Error>` | What a folder holds, sorted by name; one level |
| `walk(folder) -> Result<[String], Error>` | The path of every file under it, however deep |
| `find(folder, pattern) -> Result<[String], Error>` | Those whose name fits: `fs.find("src", "*.qi")` |
| `info(path) -> Result<Entry, Error>` | What is known about one file or folder |
| `isDir(path)`, `isFile(path)` | |
| `makeDir(folder) -> Result<String, Error>` | Creates it and the folders above it. One already there is fine |
| `removeAll(path) -> Result<String, Error>` | Deletes a file, or a folder with all it holds. Nothing there is fine |
| `rename(from, to)`, `copy(from, to)` | Give the new path |
| `currentDir()`, `tempDir()` | |
| `makeTempDir(prefix) -> Result<String, Error>` | A new, empty folder for the program's own use |

An `Entry` has `name`, `path`, `kind` (`Kind.File` or `Kind.Dir`), `size` in bytes (0 for a folder), `modified` (a moment, as `time.now`), and `isFile()`, `isDir()`.

```rust
match fs.list("notes") {
    case Ok(entries): {
        for entry in entries { println(entry.name, format.bytes(entry.size)); }
    }
    case Err(error): { println(error.describe()); }     // cannot list notes: no such file or directory
}
```

---

## `std.os`

| Function | Result |
|----------|--------|
| `args() -> [String]` | What followed the program on the command line: `qoqi run notes.qi add milk` gives `["add", "milk"]` |
| `program() -> String` | The file the program was run from. Files that come with a program are found from it: `path.inside(path.dir(os.program()), "data.csv")` |
| `exit(status)` | Ends the program now. Nothing after it runs, not even an `attempt` around it |
| `platform()` | `"linux"`, `"darwin"`, `"windows"` |
| `hostname()` | |
| `environment() -> Dict<String>` | Every environment variable. One alone: `io.env` |
| `run(program, arguments) -> Result<Output, Error>` | Runs another program and waits for it |
| `runWithInput(program, arguments, input)` | The same, with a text for it to read |
| `command(program, arguments) -> Command` | A program to run, told a part at a time: `.inDir(folder)`, `.env(name, value)`, `.withInput(text)`, then `.run()`, which gives what `run` gives |

An `Output` has `status`, `out`, `err`, and `succeeded()`, `lines()`. A program that ran and reports a failure is not an error: look at `output.status`. The error is for a program that could not be started.

```rust
let status = os.command("git", ["status", "--short"])
    .inDir("checkout")
    .env("GIT_TERMINAL_PROMPT", "0")       // added to the environment it inherits
    .run()?;
```

**Arguments on the command line.** What follows the file is for the program, except the options of `qoqi` itself (`--heap-mb`, `--max-depth`). After a lone `--` everything is for the program:

```
qoqi run todo.qi add "Buy milk" --due=2026-10-20
qoqi run --heap-mb=64 report.qi -- --heap-mb=this-one-is-mine
qoqi run . list                 # a project: name its folder, then the arguments
```

**Being asked to stop.** `os.signals() -> Channel<String>` gives the signals the program is sent, as they come: `"interrupt"` for Ctrl-C, `"terminate"` for `kill` or a service manager stopping it. Once a program listens, they no longer stop it: it stops its own way, and a second Ctrl-C stops it at once. Waiting for a signal does not keep a program alive whose other tasks are done.

```rust
let stop = os.signals();
task.run(fn() {
    let name = wait stop.receive();
    log.info("stopping", {"signal": name});
    server.close();                       // what is being answered is answered first
});
```


---

## `std.log`

```rust
import std.log;

log.info("list saved", {"items": 12, "file": path});
log.warn("slow answer", {"ms": 950});
log.error("cannot reach the database", {"reason": error.describe()});
```

```text
2026-10-16T09:41:07.120Z INFO list saved items=12 file=todo.json
```

The messages go to the error output, so that what the program prints stays its result. A value with a space, a quote or an `=` in it is written in quotes, so the line reads back.

| Function | |
|----------|--------|
| `debug`, `info`, `warn`, `error` `(message, fields = {})` | A message at that level, with the values that go with it: a `Dict<Any>` |
| `setLevel(level)` | Messages below it are not written: `log.Level.Debug`, `Info` (at first), `Warn`, `Error` |
| `useJson()`, `useText()` | One line of JSON per message, `{"time": ..., "level": "info", "message": ..., and the values}`, for messages that are collected and searched; or text, as at first |
| `writeTo(write)` | The lines go to a function instead: a file, a list a test looks at |
| `with(fields) -> Logger` | A logger that adds these values to every message: `let request = log.with({"id": id});` in a handler, then `request.info("answered")` |

A `Logger` has `debug`, `info`, `warn`, `error`, `with` and `write(level, message, fields)`; the level, the form and where the lines go are those of the module, shared by every logger.

---

## `std.format`

Numbers and tables written for people.

Every function rounds the same way, to the nearest with a half going away
from zero, as `Float.round()` does: `fixed(2.5, 0)` is `3`, `fixed(-2.5, 0)`
is `-3`, `money(0.125)` is `0.13`. The number is rounded as it is written,
so `fixed(1.005, 2)` is `1.01`, though the Float nearest 1.005 is a little
below it. A number that rounds to zero has no minus sign. The rounding
comes before the unit is chosen: `duration(59999)` is `1m 00s`, not
`60.0s`, and `bytes(1048575)` is `1.0 MB`, not `1024.0 KB`.

| Function | Result |
|----------|--------|
| `fixed(x, digits)` | `fixed(3.14159, 2)` is `3.14`, `fixed(1.0, 2)` is `1.00` |
| `grouped(n)`, `groupedWith(n, separator)` | `1,234,567` |
| `money(amount)` | `1,234,567.50` |
| `percent(share, digits)` | `percent(0.125, 1)` is `12.5%` |
| `padded(n, width)` | `padded(7, 3)` is `007` |
| `hex(n)`, `binary(n)`, `inBase(n, base)`, `fromBase(text, base) -> Int?` | |
| `bytes(size)` | `512 B`, `1.5 MB` |
| `duration(milliseconds)` | `350ms`, `2.5s`, `1m 05s`, `1h 02m 03s`, `3d 04h`; the last unit written is rounded |
| `ordinal(n)` | `1st`, `2nd`, `11th`, `22nd` |
| `plural(count, one, many)` | `1 file`, `3 files` |
| `pad(text, width, align)` | `Align.Left`, `Align.Right`, `Align.Center` |
| `table(titles, rows) -> String` | Columns as wide as their widest value; a column of numbers is set to the right, numbers as this module writes them included (`-1,234`, `5,862.69`, `12.5%`) |
| `tableWith(titles, aligns, rows)` | The same, saying how each column is set |
| `bar(value, largest, width)` | A bar of a chart, in `#` |

```rust
print(format.table(["name", "age"], [["ada", "36"], ["grace", "45"]]));
```
```
name   age
-----  ---
ada     36
grace   45
```

---

## `std.money`

Amounts of money, as Martin Fowler's Money pattern has them: a whole number of the currency's smallest unit, and a currency. There is no `Float` in an amount, so no cent is ever lost or made up: `0.1.eur() + 0.2.eur()` is `0.30 EUR`.

`Money` is a trait. Each currency is a struct that implements it: `Usd`, `Eur`, `Gbp`, `Jpy`, `Chf`, `Cad`, `Xaf`, `Xof`. The currency is in the type, so the compiler keeps currencies apart. A function that takes a `Usd` takes dollars and nothing else, `1.usd() + 1.eur()` does not compile, and a function that takes any amount says so with the trait.

```rust
import std.money;
import std.money.{Money, Rounding, Usd, Xaf};

const fee = 500.xaf();                      // Xaf: 500 FCFA, a constant
const price = 19.usd();                     // Usd: 19.00 USD
const shipping = Usd { amount: 499 };       // 4.99 USD, from cents

fn pay(amount: Usd) { ... }                 // dollars only: pay(fee) does not compile
fn describe(amount: Money) -> String { return amount.format(); }       // any currency
fn doubled<M: Money>(amount: M) -> M { return amount.times(2); }       // any, and the same back

let total = price.times(3) + shipping;      // 61.99 USD
let tax = total.multiply(0.1925, Rounding.HalfUp);     // 11.93 USD
println(total.format(), total.allocate([70, 30]));     // $61.99 [43.40 USD, 18.59 USD]
```

Each currency struct has one field, `amount: Int`, counted in the smallest unit: `Usd { amount: 1999 }` is 19.99 USD and `Xaf { amount: 500 }` is 500 FCFA. Each one is `Add`, `Subtract`, `Equal`, `Ordered` and `Show`, all of them const fns but `show`. So `const total = price + shipping;` is a constant, `ops.sorted` and `ops.largest` work, and an amount prints as accounts write it: `1999.50 USD`, `500 XAF`.

| Function | Result |
|----------|--------|
| `n.usd()`, `eur()`, `gbp()`, `jpy()`, `chf()`, `cad()`, `xaf()`, `xof()` | `n` whole units of the currency: `20.eur()` is 20.00 EUR, `500.xaf()` is 500 FCFA. They are const fns on an `Int`. On a `Float`, `usd()`, `eur()`, `gbp()`, `chf()` and `cad()` round to the nearest cent: `19.99.usd()` |
| `money.USD`, `EUR`, `GBP`, `JPY`, `CHF`, `CAD`, `XAF`, `XOF` | Zero in each currency. Use them where a function needs to be told the currency: `money.total(lines, money.XAF)` |
| `money.total(items, currency)` | The sum of amounts of one currency, and zero for none |
| `money.parse(text, currency)` | An amount as a person writes it: `money.parse("1,250.50", money.USD)` gives a `Usd?`. It reads `"-5"` and `"1 250"`. Separators of thousands go between groups of three, so `"12,50"` is `null` rather than 1250. It also gives `null` for more digits after the point than the currency has, and for text that is not a number |
| `money.digits(code)`, `money.scale(digits)` | `digits` is the number of digits after the point under ISO 4217: 2 for USD, 0 for JPY, XAF and XOF, 3 for KWD and BHD, 4 for CLF, and 2 for a code it does not list. `scale` is the number of smallest units in one: 100, or 1. Both are const fns |
| `money.symbol(code)` | `$`, `€`, `£`, `¥`, `CA$`, `FCFA`, `CFA`, or the code itself |

What a `Money` has, whatever the currency:

| Method | Result |
|--------|--------|
| `amount()`, `currency()`, `withAmount(amount)` | The amount in the smallest unit, the ISO 4217 code (`"USD"`), and another amount of the same currency. These three are what a currency implements |
| `digits()` | `money.digits` of its code. A currency may give its own |
| `times(count)`, `negated()`, `abs()` | `5.usd().times(3)` is 15.00 USD |
| `multiply(factor, rounding)` | The amount times a factor, rounded as asked: `price.multiply(0.1925, Rounding.HalfUp)`. The factor is read to nine decimals and the product is worked out exactly from them, never through a `Float` |
| `ratio(numerator, denominator, rounding)` | The amount times a fraction, exactly: `price.ratio(1, 3, Rounding.Down)` |
| `allocate(ratios)` | Shares by ratios of whole numbers, with not a cent lost: `100.usd().allocate([1, 1, 1])` is 33.34, 33.33 and 33.33. The cents that the shares cannot hold whole go one each to the first shares with a ratio |
| `split(parts)` | Equal shares: `10.usd().split(3)` is 3.34, 3.33, 3.33 |
| `exchanged(into, rate, rounding)` | The value in the currency of `into`, whose own amount does not count. `rate` is what one unit of this currency is worth in that one: `100.eur().exchanged(money.XAF, 655.957, Rounding.HalfUp)` is a `Xaf` of 65596 |
| `isZero()`, `isPositive()`, `isNegative()` | |
| `format(thousands = ",", point = ".")` | As people read it: `$1,999.50`, `-£0.05`, `¥3`, `500 FCFA`, `4.00 CHF`. `format(".", ",")` is `€1.999,50` and `format(" ")` is `1 250 000 FCFA` |
| `decimal()` | As a machine reads it, without separators: `1999.50`, `-0.05`, `500` |

`Rounding` says how an amount that falls between two amounts the currency can hold becomes one of them, as Java's `BigDecimal` does: `HalfEven` (banker's rounding, where a half goes to the even neighbour), `HalfUp` (a half away from zero), `HalfDown`, `Up` (away from zero), `Down` (towards zero), `Ceiling` and `Floor`. There is no default: whoever multiplies says how to round.

Another currency is a struct of the program that implements the three methods. It then has everything else:

```rust
struct Ngn { amount: Int; }                 // the Nigerian naira, in kobo
impl Money for Ngn {
    fn amount() -> Int { return self.amount; }
    fn currency() -> String { return "NGN"; }
    fn withAmount(amount: Int) -> Ngn { return Ngn { amount: amount }; }
}
```

Its operators are the program's to implement too: `impl Add for Ngn { const fn plus(...) }`, and the same for `Subtract`, `Equal`, `Ordered` and `Show`.

An amount is data. Each currency implements `json.Encode` and `json.Decode`, so `json.encode` writes `{"amount": 1999, "currency": "USD"}`, even of an amount known only as a `Money`. `json.decode<Usd>` reads that back, and refuses an amount in another currency or one that does not say its currency: `expected an amount in USD, found one in EUR`. A flow's fields and a step's arguments and results are not written through `std.json`: there, an amount is `{"amount": 1999}`, and its type gives the currency. So the pages, `qoqi start` and the applications that carry out steps use that object, and `qoqi gen` writes a type for each currency a step uses (`Usd`, `Xaf`, ...) for Go, PHP and TypeScript. For a whole program, see [money.qi](../../../examples/money.qi).

---

## `std.json`

A document is a value of an enum, so a `match` takes it apart and the compiler checks every kind is handled:

```rust
pub enum Json { Null, Bool(Bool), Number(Float), String(String), Array([Json]), Object(Dict<Json>) }
```

| Function / method | Result |
|-------------------|--------|
| `json.parse(text) -> Result<Json, ParseError>` | The error has `message`, `line`, `column`, `describe()`, which is also how it prints. A number no `Float` holds, `1e400`, is an error too |
| `get(key) -> Json?`, `at(index) -> Json?` | Into an object, into an array |
| `find(path) -> Json?` | Keys and positions separated by dots: `find("user.tags.0")`. A key with a dot in it is out of its reach: `get("a.b")` |
| `text()`, `number()`, `int()`, `bool()`, `items()`, `fields()` | The value if it is of that kind, else `null` |
| `isNull()` | |
| `a == b`, `a != b` | By content: the same kind of value, equal items in the same order, equal values under the same keys |
| `stringify()`, `pretty()` | On one line; over several, indented by two spaces. `println(document)` and `"${document}"` write it as `stringify` does |
| `prettyWith(indent)` | Over several lines, each level indented by `indent`: `"    "`, `"\t"` |
| `json.text(value)`, `json.int(n)`, `json.number(n)`, `json.bool(value)`, `json.texts(items)`, `json.ints(items)`, `json.array(items, convert)` | Making documents: `json.array(prices, json.number)` |
| `json.object()` | An object built a key at a time: `.text(k, v)`, `.int`, `.number`, `.bool`, `.none`, `.set(k, json)`, then `.done()`. What `done` gives stays as it is when the builder goes on |
| `json.textOf`, `intOf`, `numberOf`, `boolOf`, `itemsOf` | The same accessors as functions, to hand to `map` and the like |

```rust
let document = json.parse(text).expect("a document");
let name = document.get("name")?.text() ?? "nobody";
let firstTag = document.find("user.tags.0")?.text();

let reply = json.object().text("name", name).int("visits", 3).set("tags", json.texts(tags)).done();
println(reply.stringify());         // {"name":"ada","visits":3,"tags":["a","b"]}
```

The keys of an object stay in the order they were written. Numbers are `Float`s; `int()` gives one that is whole and that an `Int` holds, up to 140737488355327 either side of 0, and `null` for `1e15`.

### Into structs, and back

| Function | Result |
|----------|--------|
| `json.decode<T>(text) -> Result<T, DecodeError>` | The value of type `T` the text describes |
| `json.decodeValue<T>(document: Json) -> Result<T, DecodeError>` | The same, from a document already read |
| `json.encode(value) -> Json` | A value as a document |

```rust
struct Issue {
    @json.Key { name: "issue_key" }
    key: String;
    fields: Fields;
    labels: [String] = [];
}
struct Fields { summary: String; status: Status?; }
struct Status { name: String; }

let issue = json.decode<Issue>(text)?;
println(issue.fields.status?.name ?? "none");
println(json.encode(issue).stringify());  // {"issue_key":"MC-1","fields":{...},"labels":[]}
```

An object fills a struct by the names of its fields:

- a key the struct does not have is passed over;
- a field that is optional, `T?`, is `null` when its key is missing or `null`;
- a field with a default value keeps it when its key is missing;
- any other field has to be there: `key: missing`.

`Int`, `Float`, `String` and `Bool` are read from their kind of JSON (an `Int` from a whole number only), `[T]`, `List<T>` and `Set<T>` from an array, `Dict<V>` from an object, `Map<K, V>` from an object when `K` is `String` and from an array of `[key, value]` pairs otherwise, a union from the first of its types that fits, and a field of type `Json` or `Any` takes the document as it is. A field written `priv` keeps its default value; a struct with a `priv` field that has none cannot be read, which `decode` says. A variant of an enum that holds nothing is read from its name, `"High"`, one that holds values from `{"Circle": [1.5]}`, a tuple from an array: what `encode` writes of them.

Two annotations change how a field is read and written:

| Annotation | |
|------------|--|
| `@json.Key { name: "issue_key" }` | The key of the field in a document, when it is not its name |
| `@json.Skip` | The field is neither read nor written: it keeps its default value, or is `null` when it is optional. One that has neither cannot be skipped, which `decode` says |

### Types that write and read themselves

A type that implements `json.Encode` is written by its `toJson` instead of from its fields. A type that implements `json.Decode` is read by its static fn `fromJson` instead. This applies wherever the value is: at the top of a document, in a field, in an array, or known only as `Any` or by a trait. It works for an enum as well as a struct.

```rust
struct Cents { n: Int; }

impl json.Encode for Cents {
    fn toJson() -> Json { return Json.String("${self.n}c"); }          // "1250c"
}

impl json.Decode for Cents {
    static fn fromJson(document: Json) -> Result<Cents, String> {
        let n = document.text()?.replace("c", "").parseInt();
        if n == null { return Err("expected a text like 1250c, found ${document}"); }
        return Ok(Cents { n: n });
    }
}
```

| Trait | |
|-------|--|
| `json.Encode` | `fn toJson() -> Json`: what `encode` writes of a value |
| `json.Decode` | `static fn fromJson(document: Json) -> Result<Self, String>`: the value a document stands for, or why it does not stand for one. `decode` reports that reason at the place of the value: `lines[1]: expected a text like 1250c, found 12` |

A type may implement one of them and not the other. One that writes itself its own way usually reads itself too. `decode` reaches the `fromJson` of the types it reads, and nothing more: a flow that decodes JSON reaches the world only if one of those does.

A `DecodeError` has `path` and `message`, and prints as both: `fields.status.name: expected String, found Number`, `labels[1]: expected String, found Number`. A text that is not JSON gives the error of `parse`, with an empty path.

`encode` writes a struct as an object of its fields, in the order they are declared and without the `priv` ones, and the collections of the library as `decode` reads them. What is known only as `Any`, or by a trait, is written from what it is when the program runs: a struct then has its fields in the order of their names, and `@json.Key` and `@json.Skip` are not seen.

Both are written in Qoqi, on [`std.reflect`](#stdreflect): what a type is made of is asked once, then kept. Reading into a struct costs about one and a half times what the same reading written by hand costs (`test/bench/programs/decode.qi` and `decodechain.qi`).

---

## `std.reflect`

A type, as a value. `reflect.typeOf<T>()` says what `T` is made of:

```rust
import std.reflect;

struct Issue {
    @Label { text: "the key" }
    key: String;
    labels: [String] = [];
}

for field in reflect.typeOf<Issue>().fields() {
    println(field.name, field.type, field.hasDefault());  // key String false, labels [String] true
}
```

| `Type` | |
|--------|--|
| `kind() -> Kind` | `Int`, `Float`, `String`, `Bool`, `Null`, `Any`, `Array`, `Optional`, `Union`, `Function`, `Trait`, `Struct` or `Enum` |
| `name() -> String` | A struct, an enum or a trait without its type arguments, `std.dict.Dict`; any other type as it is written, `Int?` |
| `element() -> Type?` | What an array holds, what an optional value is when it is not `null` |
| `args() -> [Type]` | The type arguments of a struct, an enum or a trait, the members of a union |
| `fields() -> [Field]` | The fields of a struct, in the order they are declared |
| `variants() -> [Variant]` | The variants of an enum: `name`, and `values`, the types of what it holds |
| `annotations() -> [Any]`, `annotation<A>() -> A?` | The annotations written before the struct or the enum |
| `module() -> String` | The module a struct, an enum or a trait is declared in, as it is imported: `std.dict`; `""` for the program's own and any other type |
| `methods() -> [Method]`, `method(name) -> Method?` | The methods of a struct or an enum, and the functions of its type (`static`), in the order they are written, those of its traits after its own. Of a type of the library, only those the program calls |
| `traits() -> [Type]` | The traits a struct or an enum implements |
| `reader() -> (fn(Any) -> Any)?` | What reads a value of a type that implements `json.Decode`: its `fromJson`, given a `Json`, which gives a `Result` of the type. `null` for any other type. `json.decode` calls it |
| `make(values: [Any]) -> Any` | A value of the struct, from the values of its fields in their order. A `priv` field has its default value whatever it is given. Nothing is checked: cast what is made, `as T`, before using it. A value of a generic struct carries the type, `Box<Int>`, when what it is given is of the types the type arguments give its fields; otherwise it carries none, as one made of data |
| `variant(name, values) -> Any` | A value of the enum |
| `code() -> String` | A text that names the type, the same for the same type |

| `Field` | |
|---------|--|
| `name`, `type` | |
| `isPrivate()`, `hasDefault()` | |
| `defaultValue() -> Any` | Made anew each time it is asked, `null` when there is none |
| `annotations() -> [Any]`, `annotation<A>() -> A?` | The annotations written before the field: `field.annotation<json.Key>()?.name` |
| `get(value) -> Any` | What the field holds in a value of the struct; `null` for a `priv` one |

| `Method` | |
|----------|--|
| `name`, `params`, `returns` | `params` are `Param`s, with `name` and `type`; `returns` is `Null` for a method that returns nothing |
| `isStatic()`, `isPublic()`, `isGeneric()` | `isPublic` is true of a `pub` method and of one of a trait |
| `fromTrait() -> Type?` | The trait the method is written for, `null` for one of the type's own |
| `call(value, args: [Any]) -> Result<Any, String>` | Calls it on a value of its type, `null` for a function of the type, with its arguments in order |

A method prints as it is written, `deposit(amount: Int) -> Int`. `call` checks what it is given against the types of the method before calling it, as `is` does: the type arguments of a generic struct, the parameters of a function, each type of a union however nested, a tuple item by item, a trait by what implements it. A method a parameter of which is of a type no test can tell (a function taking a union) is not called. It says why it did not call it: `Account.deposit: amount is Int, given String`, the wrong number of arguments, a value of another type, a value given to a function of the type, which is called with `null`. It does not call a method with type parameters of its own, which nothing would say, nor one that is not `pub` of a type (struct or enum) of another module than the program's own. A method that fails, fails as it would called in the code.

```rust
let deposit = reflect.typeOf<Account>().method("deposit")!;
println(deposit.call(account, [100]));  // Ok(100)
```

`reflect.typeOfValue(value: Any) -> Type` is the type of a value as it is known when the program runs: a value of a struct or an enum is of the type it was made of, type arguments included, `Box<Int>`, whether made by a literal, a generic function, `json.decode` or `make`; one whose type arguments nothing says, made of data (a flow state written before values carried them), is of its type for any, `Box<Any>`. An array is `[Any]`. Its methods take what that type takes.

`reflect.shapeOf(value: Any) -> Shape?` needs no type: it says what a value of a struct or an enum is made of when the program runs, `Shape.Struct(name, fields)` without the `priv` fields, or `Shape.Variant(enum, variant, values)`.

`reflect.identical(a, b)` asks whether two names are of the one value, not two that are equal: an array changed through one is changed through the other.

Reflection reads and writes no `priv` field, in the module of the struct as elsewhere.

**Annotations** are structs declared with `@Annotation`, written before a declaration with `@` and a struct literal of constants ([spec.md](spec.md#annotations)):

```rust
import std.reflect.{Annotation, Target};

@Annotation { on: [Target.Field] }
pub struct Label { text: String; }
```

`Annotation` has `on`, where the annotation may be written (`Target.Struct`, `Target.Field`, `Target.Function`, `Target.Enum`; all of them by default), and `repeatable`, whether it may be written more than once on one declaration (`false`). The compiler reads both: `on` is written as an array of targets and `repeatable` as `true` or `false`, not through a constant (`E2048`).

**In a generic method.** A value of a generic type carries the type it was made of, `Box<Int>`, and a method called on it is the one of that type, however the value is known: as a `Box<Int>`, through a trait it implements, as `Any` and cast. A method that asks what its type parameters are (`typeOf<T>()`, `json.decode<T>`) is made again for each type the program names, and so is one that calls it on `self` or on a value whose type names them, a lambda inside it or the method taken as a value (`let f = box.what`) included; the one called is the one made for the type the value carries. A test or a cast to them (`value is T`, `value as T`, `case [T]:`) and a value made of them (`Box<Box<T>> { v: self }`) read them from `self`, in the methods of the library's own generic types as well, so these are compiled once. A value whose type arguments nothing says is answered as one of its type for any: `T` is `Any`, and a struct a test names (`x is Box<T>`) is told by what it holds. A method that makes a value of a larger type from `self` each time it is called (`Box<Box<T>> { v: self }`), over and over, stops the program past 64 nested type arguments rather than lose track of them.

**What it costs.** A program carries what it says of types only for the types it asks `typeOf` of, and the types they are made of: one that asks nothing carries nothing. The default values and the annotations are made by small functions of their own, run when they are asked for. The methods are told only to a program that asks for them (`methods()`, `method(name)`, `traits()`), with a small function for each that calls it, which keeps the method in the program. `reader()`, which `json.decode` calls, is the `fromJson` of a type that implements `json.Decode`, and nothing else. One that asks `typeOfValue` carries what is said of all its structs and enums. What is asked is what the program reaches from its own functions and from the default values and annotations of its types, not the names it writes: a method of its own named `method` asks nothing. The functions of the runtime say what they need with `@Needs { what: Need.Methods }` written before them in `std.reflect`, which the compiler reads.

**Is it reflection?** It is less than the reflection of Java or Go. A type is asked for by its name in the code, `typeOf<T>()`, and only those types and what they are made of are known when the program runs; a value tells the type it was made of (`typeOfValue`), type arguments included. Nothing can be added to a type, and a `priv` field is neither read nor written. What a program does with what it learns, `json.decode` for one, is Qoqi like any other.

---

## `std.regex`

Regular expressions, in the syntax of RE2: no look-behind and no back-references, and a search that always takes time proportional to the text. `\w`, `\d` and `\b` know the letters and digits of English only.

| Function / method | Result |
|-------------------|--------|
| `regex.compile(pattern) -> Result<Regex, PatternError>` | Checks a pattern. The error has `pattern`, `message` and `describe()`, which is also how it prints |
| `regex.must(pattern) -> Regex` | The same for a pattern written in the program: a wrong one stops it |
| `matches(text) -> Bool` | Whether it fits somewhere |
| `find(text) -> Match?`, `findAll(text) -> [Match]` | |
| `capture(text) -> [String]?` | What the groups of the first match took |
| `all(text) -> [String]` | The text of every match |
| `replace(text, with)` | `$1` is what the first group took, `$0` the whole match, `${name}` a named group |
| `replaceWith(text, convert)` | Each match replaced by what a function makes of it |
| `split(text) -> [String]` | The pieces between the matches |
| `regex.escape(text)` | A text as a pattern that matches exactly it |

A `Match` has `text`, `start`, `end` (positions in characters), `groups` (what each group took, the first at 0), and `group(n)`, which counts as `$n` does in a replacement: `group(0)` is the whole match, `group(1)` the first group; `named(name)` is for a group written `(?P<name>...)`.

In a text of a program a backslash is written twice, and `${` would start a value to insert: write `"\\d+"` and `"\${name}"`. In a replacement a name runs on as far as letters, digits and `_` go, so `$1_x` is the group named `1_x`, which there is none of: the first group followed by `_x` is written `"\${1}_x"`.

```rust
let date = regex.must("(\\d{4})-(\\d{2})-(\\d{2})");
date.replace("on 2026-10-13", "$3/$2/$1")           // on 13/10/2026
```

---

## `std.csv`

| Function / method | Result |
|-------------------|--------|
| `csv.parse(text) -> Result<[[String]], ParseError>` | The rows, each an array of its values |
| `csv.parseWith(text, separator)` | With `";"` or `"\t"` |
| `csv.write(rows)`, `csv.writeWith(rows, separator)` | Rows as text, quoting what needs it |
| `csv.table(text) -> Result<Table, ParseError>` | The first row names the columns; every row must have a value for each |
| `table.column(name) -> [String]?`, `cell(row, name) -> String?` | |
| `table.records() -> [Dict<String>]` | Each row as a dictionary from column to value |
| `table.where(wanted) -> Table` | The rows a function accepts |
| `table.write()`, `len()`, `header`, `rows` | |

A `ParseError` has `message`, `line` and `column`, the line being the one the row starts on in the text, whatever values over several lines or blank lines come before it, and `describe()`, which is also how it prints. A byte-order mark in front of the text, which some programs write, is passed over.

---

## `std.set`

Values without repeats, of any type. A set is the keys of a [`Map`](#stdmap), and tells its items apart as a `Map` tells its keys: two items are the same when they are written the same and are `==`. One made with `set.by` tells them apart by the text its function gives alone. It prints as its items in braces: `{"a", "b"}`.

| Function / method | Result |
|-------------------|--------|
| `set.empty<T>()`, `set.texts()`, `set.numbers()` | Empty sets |
| `set.of(items)` | From an array of anything: `set.of(["a", "b"])`, `set.of([3, 1, 3])`, `set.of(points)` |
| `set.by(key)` | Of anything, given how to tell two apart; two items are the same when `key` gives the same text: `set.by(fn(name: String) -> String { return name.lower(); })` |
| `add(item) -> Bool`, `addAll(items)`, `remove(item) -> Bool`, `has(item)` | `add` says whether the item was new |
| `len()`, `isEmpty()`, `items()`, `copy()` | Items come in the order they were first added |
| `union(other)`, `intersection(other)`, `difference(other)`, `filter(wanted)` | New sets |
| `isSubsetOf(other)`, `a == b` | Two sets are equal when they hold the same items, in whatever order |
| `for item in set` | Goes through the items |

---

## `std.semver`

Versions numbered the semantic way, `major.minor.patch`, and the constraints written on them in the syntax of Composer and npm. The [package manager](packages.md) chooses versions with it.

```rust
import std.semver;

let installed = semver.parse("v1.4.2").expect("a version");
let wanted = semver.constraint("^1.2 || ^2.0").expect("a constraint");

wanted.allows(installed)                       // true
semver.highest(available, wanted)              // the newest that fits, or null
installed < semver.parse("1.10.0").expect("")  // true: by the numbers, not the letters
```

| Function / method | Result |
|-------------------|--------|
| `semver.parse(text) -> Result<Version, ParseError>` | `1.4.2`, `v2`, `1.4` (2.0.0, 1.4.0), `2.0.0-beta.3`, `1.0.0+build.7` |
| `semver.constraint(text) -> Result<Constraint, ParseError>` | See the table below |
| `semver.highest(versions, constraint) -> Version?` | The newest the constraint accepts |
| `semver.sorted(versions)` | Oldest first |
| `semver.caret(version) -> String` | The constraint to require a version with: `^1.4` for 1.4.2, `^0.3.1` for 0.3.1 |
| `version.major`, `minor`, `patch`, `pre`, `build` | `pre` is the parts after `-`: `["beta", "3"]` |
| `version.isPrerelease()`, `release()` | `release()` leaves out what follows the patch |
| `version.nextMajor()`, `nextMinor()`, `nextPatch()` | |
| `<`, `==`, `toString`, ... | `Version` is `Ordered`, `Equal` and `Show`. A pre-release comes before its release; the build plays no part |
| `constraint.allows(version)`, `isAny()` | |

| Constraint | Accepts |
|------------|---------|
| `1.2.3`, `=1.2.3` | That version |
| `^1.2.3`, `^0.3.1`, `^0.0.3` | Up to the next change of the first number that is not 0: `<2.0.0`, `<0.4.0`, `<0.0.4` |
| `~1.2`, `~1.2.3` | The last number written may grow: `<2.0.0`; `<1.3.0` |
| `1.2.*`, `1.2`, `1.x`, `*` | Every version that starts so |
| `>=1.2 <2.0`, `>=1.2, <2.0`, `!=1.5.0` | Comparisons that all hold |
| `1.0 - 2.1` | `>=1.0.0 <2.2.0` |
| `^1.0 \|\| ^2.0`, `^1.0 \| ^2.0` | Either |

A pre-release is accepted only by a range that names a pre-release of the same version, so that `^1.0` never takes `2.0.0-beta.1`, nor `1.3.0-rc.1`.

A number is written without zeros in front, as semver.org has it: `01.2.3` and `1.0.0-alpha.01` are not versions, `0.1.0` and `1.0.0-0a` are. A `ParseError` says why, with `describe()`, which is also how it prints.

---

## `std.encoding` and `std.hash`

| Function | Result |
|----------|--------|
| `encoding.toBase64(text)`, `fromBase64(encoded) -> String?` | Reading back gives `null` for a text not in that encoding; with its padding of `=` or without |
| `toBase64Url`, `fromBase64Url` | The variant that is safe in an address, written without padding and read with it or without |
| `toHex`, `fromHex` | Two hexadecimal digits per byte |
| `toUrl`, `fromUrl` | As a value in the query of an address |
| `toHtml`, `fromHtml` | Safe in a page: `<`, `>`, `&`, `'` and `"` as `&lt;` and the like. Whatever a visitor typed goes through `toHtml` before `http.html` |
| `bytes(text) -> [Int]`, `fromBytes(bytes) -> String` | The bytes of a text in UTF-8, and the text made of some bytes. Bytes that are not UTF-8 stay as they are, as in a text `fromHex` gives |
| `hash.sha256(text)`, `sha1`, `md5` | Hexadecimal digits |
| `hash.crc32(text) -> Int` | |
| `hash.hmacSha256(key, text)` | A signature |
| `hash.sha256Raw(text)`, `hmacSha256Raw(key, text)` | The 32 bytes themselves, not in hexadecimal: the key of the next signature when one is made of another (AWS), or what `toBase64` takes for a signature given in base64 |
| `hash.equal(a, b) -> Bool` | Whether two secrets are the same, in a time that does not depend on where they differ: how a signature received is checked |
| `hash.matches(text, sha256Sum) -> Bool` | Whether the text has that `sha256`: for checking a download against its published sum |

These hashes are made to be fast: they are for telling contents apart and for signing, not for storing passwords.

---

## `std.url`

```rust
import std.url;

let page = url.parse("https://shop.example:8443/search?q=red+shoes&page=2#top").expect("an address");
page.host                       // "shop.example"
page.port                       // 8443, an Int?
page.param("q")                 // "red shoes": decoded
page.withParam("page", "3")     // a new Url; println writes it out encoded
page.resolve("../help")         // a link found on that page, made whole: Result<Url, ParseError>
```

A `Url` is a struct with every part: `scheme`, `user: String?`, `host`, `port: Int?`, `path` (decoded), `query: [(String, String)]` in the order written, `fragment: String?`. One can be written as a literal, `url.Url { scheme: "https", host: "api.example", path: "/v1/users" }`, and the parts that need it are encoded when it is written out.

| Function | Result |
|----------|--------|
| `url.parse(text) -> Result<Url, ParseError>` | A relative address (`/a?b=c`, `../d`) is one too, with no scheme and no host |
| `url.queryOf(text) -> [(String, String)]` | `"a=1&b=x+y"` taken apart and decoded |
| `u.param(name) -> String?`, `u.params(name) -> [String]` | The first value of a name in the query; all of them |
| `u.withParam(name, value)`, `u.withoutParam(name)`, `u.withPath(path)` | A new `Url` |
| `u.resolve(link) -> Result<Url, ParseError>` | A link against this address, as a browser does |
| `u.origin()` | `"https://shop.example:8443"` |
| `u.isAbsolute()` | It has a scheme |
| `u.queryText()`, `u.toString()` | Written out, encoded |

---

## `std.http`

**Asking a server.**

```rust
match http.get("https://example.com/api/users/1") {
    case Ok(response): { println(response.status, response.body); }
    case Err(error): { println(error.describe()); }
}

let created = http.to(Method.Post, url).header("Authorization", token).json(document).timeout(5000).send();
```

A server that answers "not found" has answered: that is a `Response` with status 404. An `Error` is for when there was no answer at all, and its `kind` says why: `Timeout`, `Refused`, `UnknownHost`, `BadUrl`, `Other`, and for a server of your own that cannot listen, `InUse` when the port is taken. `error.describe()` says it in a sentence, which is also how an `Error` prints: `no answer from https://example.com/x: ...`, or for a server `cannot listen on port 8080: the port is taken`.

| Function / method | Result |
|-------------------|--------|
| `http.get(url)`, `post(url, body, contentType)`, `postJson(url, document)` | `Result<Response, Error>` |
| `http.to(method, url)` | A request built a part at a time: `.header`, `.query`, `.body`, `.json`, `.fields`, `.file`, `.form`, `.saveTo`, `.auth`, `.timeout`, then `.send()`, or `.stream()` to read the answer as it comes |
| `http.download(url, path)` | `.saveTo(path)` with ten minutes to do it |
| `response.status`, `body`, `headers` | Header names are in lower case |
| `response.ok()`, `header(name)`, `json()` | |

**Files and forms.** A file goes to a server and comes from one as it is read, however large, never held whole in memory; a body held in memory weighs 32 MB at most.

```rust
http.to(Method.Put, url).file("clip.mp4").timeout(600000).send()           // the body: video/mp4, its length told
let form = http.form().field("title", "Demo").file("video", "clip.mp4");
http.to(Method.Post, url).form(form).send()                                 // multipart/form-data, its length told
http.download(url, "clip.mp4")                                              // written whole, or not at all
http.to(Method.Post, tokenUrl).fields({"grant_type": "client_credentials"}).send()   // application/x-www-form-urlencoded
```

| Method | Result |
|--------|--------|
| `call.file(path)` | The file as the body, its type told by its name unless a `Content-Type` header says otherwise |
| `call.form(form)`, `http.form().field(name, value).file(name, path, contentType = "")` | A form; a file's type is told by its name when none is given, and the server is told its name without the folders |
| `call.fields(values: Dict<String>)` | Names and values, encoded as a form without files |
| `call.saveTo(path)` | The body of an answer that goes well is written to the file, by way of a file next to it renamed at the end, and the `Response` has an empty body; the body of any other answer is given, to say what went wrong |

The timeout is that of the whole exchange: a large file needs more than the 30 seconds a call has. A file that cannot be read is an `Error` of kind `Other` that names it.

**Reading an answer as it comes.** `call.stream()` gives the answer as soon as its headers have come, a `Stream` whose body is read a line or an event at a time, as a server that streams sends it: Server-Sent Events, a language model writing its answer. Reading waits for what has not come yet while the other [tasks](#stdtask) go on.

```rust
let answer = http.to(Method.Post, url).header("Accept", "text/event-stream").json(question).stream()?;
defer answer.close();                         // a stream left half read is closed
let event = answer.nextEvent()?;
while event != null {
    println(event.name, event.data);
    event = answer.nextEvent()?;
}
```

| Method | Result |
|--------|--------|
| `call.stream() -> Result<Stream, Error>` | The answer, its body still to read. The timeout is how long to wait for the headers, then for each line |
| `stream.status`, `headers`, `url`, `ok()`, `header(name)` | As a `Response` has them |
| `stream.nextLine() -> Result<String?, Error>` | The next line, without its end (`\n`, `\r\n` or `\r`); `null` at the end of the body |
| `stream.nextEvent() -> Result<Event?, Error>` | The next event of Server-Sent Events: `name` (`"message"` unless the server says another), `data` (its lines joined by `\n`), `id` (the last the server gave). Comments are passed over, and so is an event the body ends in the middle of; `null` at the end |
| `stream.events(capacity = 16) -> Channel<Event>` | The events sent to a [channel](#stdtask) by a task of their own as they come; the channel is closed at the end of the body, or when it cannot be read further, which `stream.failure()` then says |
| `stream.response() -> Result<Response, Error>` | What is left of the body read whole, and the answer as `send` would have given it: for an answer that did not go well, whose body says why |
| `stream.close()` | Stops reading; what is left is not read. The end of the body, and a body that cannot be read further, close the stream too |

A body that stops before its end, the connection gone, is an `Error` of kind `Other`; a line that does not come in time, one of kind `Timeout`: `nothing came for 30000 ms`.

**Proving who asks.** `call.auth(a)` applies what proves who sends the call as it is sent, after everything else is set: an `Auth`, a trait whose `sign(call) -> Result<Call, Error>` a program can implement for another scheme.

```rust
http.to(Method.Get, url).auth(http.bearer(token)).send()
http.to(Method.Get, url).auth(http.basic("ada", password)).send()
http.to(Method.Get, url).auth(http.apiKey("x-api-key", key)).send()          // or in the query: apiKey("key", key, true)
```

*OAuth2.* A client asks the server for a token and keeps it until a minute before it runs out:

```rust
let api = http.clientCredentials(tokenUrl, clientId, secret, ["read"]);      // a service acting for itself
http.to(Method.Get, url).auth(api).send()

let person = http.refreshing(tokenUrl, clientId, secret, refreshToken);      // acting for a person
person.refreshToken()                                                         // the one to keep: a server may replace it with each token
```

A person agrees once, in their browser: send them to `http.authorizeUrl(endpoint, clientId, redirectUri, scopes, state, http.pkce())`, keep the `Pkce` and the `state` (`random.token(16)`), and when the server sends the browser back to `redirectUri` with a code and the same state, `client.exchangeCode(code, redirectUri, pkce.verifier)` gives the first token and the refresh token.

| Function / method | Result |
|-------------------|--------|
| `client.token() -> Result<Token, Error>` | The token kept, or a new one: `access`, `type`, `expiresAt: Int?`, `refresh: String?`, `scope` |
| `client.secretInHeader()` | The client proves itself with `Authorization: Basic` rather than in the body, as the server's documentation says |
| `client.with(name, value)` | One more value with each request for a token: `audience`, `resource` |
| `client.forget()` | The next call asks for a new token, as after an answer 401 |
| `http.pkce() -> Pkce` | A `verifier` the client keeps and its `challenge` (S256) |

A server that gives no token is an `Error` of kind `Other` that says what it said: `no token (status 401): invalid_client: ...`.

*AWS Signature Version 4*, for S3 and the stores that took it up (Cloudflare R2, Backblaze B2, MinIO, Scaleway):

```rust
let store = http.sigv4(key, secret, "auto", "s3");                            // region, service; sessionToken = "" for a key of its own
http.to(Method.Put, "https://${account}.r2.cloudflarestorage.com/videos/clip.mp4").file("clip.mp4").auth(store).send()
store.presign(Method.Get, address, 1.hours())                                 // an address anyone can use for an hour, without the key
```

A text body is signed; a file or a form is sent `UNSIGNED-PAYLOAD`, which S3 allows, so that it is read once, as it is sent. `signAt(call, moment)` and `presignAt(method, address, valid, moment)` sign as at a moment, for tests.

**Being one.** A handler is a function from a `Request` to a `Response`. A `Router` chooses one from the method and the path:

```rust
let app = http.router();
app.get("/hello/:name", fn(request: Request) -> Response {
    return http.text("hello, ${request.params.get("name") ?? "you"}");
});
app.post("/notes", createNote);
http.serve(8080, app.handler()).expect("a free port");
```

| Function / method | Result |
|-------------------|--------|
| `http.serve(port, handler, host = "127.0.0.1")` | Answers every request, each in a [task](#stdtask) of its own, for as long as the program runs. It returns only if the port cannot be listened on: nothing can close the server it makes |
| `http.listen(port, host = "127.0.0.1") -> Result<Server, Error>` | Port 0 lets the system choose: `server.port`. `server.host` is the IP listened on |
| `server.handleAll(handler)` | Answers every request, each in a task of its own, until the server is closed |
| `server.handle(count, handler)`, `next()`, `reply(response)` | That many requests one after the other, or one at a time by hand. `next()` is `null` once the server is closed |
| `server.nextWithin(milliseconds) -> Request?` | `next`, giving up after that long: `null` if no request came |
| `server.answer(request, response)` | Answers a request `next` gave, whichever it was: several can be in progress |
| `server.close()` | Stops taking requests, waits for those in progress to be answered, ten seconds at most, then closes |
| `router.get`, `post`, `put`, `patch`, `delete`, `on(method, path, handler)` | `:name` takes one part of the path into `request.params`; a last `*` takes the rest, as `"rest"` |
| `router.answer(request) -> Response` | The answer, without a server: how routes are tested |
| `http.request(method, address, body = "") -> Request` | A request as a server hands it over, to give `router.answer`: `http.request(Method.Get, "/notes?tag=work")`. No headers; its sender is `"test"` |
| `http.methodOf(name) -> Method?` | `methodOf("post")` is `Method.Post`, whatever the case; `method.name()` is `"POST"` |
| `http.queryOf(text) -> Dict<String>` | `"a=1&b=x+y"` as a dictionary, decoded |
| `http.text(body)`, `html(body)`, `sendJson(status, document)`, `respond(status, body)`, `notFound()`, `redirect(to)` | Answers |
| `http.files(folder)` | A handler that serves the files of a folder, named by what a route's `*` takes: `app.get("/static/*", http.files("public"))`. A folder gives its `index.html`; the content type comes from the extension; what is not there, or tries to leave the folder with `..`, is 404 |
| `response.with(name, value)` | One more header |
| `request.method`, `path`, `query`, `headers`, `body`, `params`, `sender`, `header(name)`, `json()` | |

A path nobody takes is answered with 404, one taken only for other methods with 405. A `HEAD` request that no route takes for `HEAD` is answered by the `GET` route of its path, with that route's status and headers and no body. A handler that stops, by a `panic` or any other failure, does not stop the server: its request is answered with 500 and the failure goes to the error output.

`request.query` holds one value for a name: in `?a=1&a=2`, the last, `"2"`. For all of them, read the address with [`std.url`](#stdurl): `url.queryOf(text)` keeps every pair in order, and `u.params("a")` gives `["1", "2"]`.

**Stopping a server.** `serve` answers for as long as the program runs. A server that is to stop is listened on, answered with `handleAll` in a task, and closed:

```rust
let server = http.listen(8080).expect("a free port");
let serving = task.run(fn() { server.handleAll(app.handler()); });
// ... until it is time to stop
server.close();     // the requests in progress are answered first
wait serving;       // handleAll has returned
```

While it closes, a request that comes in, or one still unanswered after ten seconds, is answered 503, `the server is closing`. Once `close` returns, the port is free.

With `serve` and `handleAll` a handler that waits, for another server or for the clock, does not keep the other requests waiting; handlers still run one at a time between their waits ([tasks.md](tasks.md)). `handle` answers one request after the other.

**Where a server listens.** On this machine only, `127.0.0.1`, unless told another host, an IP or a name: `"0.0.0.0"` is every interface of IPv4, `"::"` every interface of IPv6. A webhook receiver that a container or another machine must reach listens on one of these:

```rust
http.serve(8080, app.handler(), "0.0.0.0").expect("a free port");
```

A server listening on another address than `127.0.0.1` can be asked by anyone who can reach the machine: check who asks (a token, a signature) before doing what they ask. A host that is not one is an `Error` of kind `BadUrl`, a name no machine has `UnknownHost`, an address that is not this machine's `Other`; the error says `cannot listen on port 8080 of 10.1.2.3: ...`.


---

## `std.agent`

An agent is a model, what it is told, the tools it may use and what it may spend, kept as data: a flow keeps it through a crash and a new version. The model is an [`llm.Model`](#models-that-carry-out-open-steps), the same that carries out an open step: short, another when it fails, within a budget over the day. The [support flow](../../../examples/agent/support.qi) shows the whole of it; the offline demo runs with `qoqi run examples/agent console`.

```qoqi
import std.agent;
import std.flow;
import std.flow.{Per};
import std.llm.{Model};
import std.money;
import std.money.{Usd};

const sonnet = Model.Anthropic("claude-sonnet-5-5").orElse(Model.Anthropic("claude-haiku-5-5")).budget(20.usd(), Per.Day);
const desk = flow.queue("desk");

struct Ticket { order: String; }

step fn delivery(ticket: Ticket) -> String { ... }
step fn openCase(order: String, summary: String) -> Result<String, String>;

fn escalate(ticket: Ticket, args: Escalation) -> Result<String, String> {
    return openCase(ticket.order, args.summary) by desk;
}

impl Flow<agent.Outcome<Resolution>> for Support {
    fn run() -> agent.Outcome<Resolution> {
        let support = agent.withContext(sonnet, Ticket { order: self.order })
            .named("support")
            .instructions("Check delivery before answering. Open at most one case.")
            .actionWith(delivery, "Read the current shipment status")
            .toolWith(escalate, "Open one support case", agent.approvedBy(self.approvals, 24.hours()))
            .budget(agent.Budget { turns: 6, cost: Usd { amount: 5 } });

        return agent.answer(support, self.question);
    }
}
```

| Call | Behaviour |
| --- | --- |
| `agent.new(model)` | An `Agent<Void>`: its tools are given only what the model asks with |
| `agent.withContext(model, context)` | An `Agent<C>`: its tools may also be given `context`, which the model never chooses |
| `.instructions(text)`, `.named(name)` | The system text, and the agent's name in what llm traces (`"agent"` unless named) |
| `.maxTokens(n)`, `.effort(e)`, `.cached()` | At most `n` tokens a reply (4096), how much the model thinks (`"low"` to `"max"`), the instructions and tools kept in the provider's cache |
| `.tool(f, description, approval)` | A tool given what the model asks with: `f` takes a struct whose fields are the arguments, described with `@llm.Describe` |
| `.action(f, ...)`, `.toolWith(f, ...)`, `.actionWith(f, ...)` | A tool without arguments, one given the context then the arguments, one given only the context |
| `.budget(budget)`, `.trace(mode)` | What one answer may take, and what the trace says of each turn |
| `agent.answer<T>(agent, question)` | In `run`: the answer, a stage passed on each turn, so that an instance moves to a new version between two turns |
| `agent.ask<T>(agent, question)` | The same anywhere else: in `main`, a test, a function |
| `agent.start<T, C>(agent, question)` | A `Run`, for a loop of your own: `while run.going() { stage turn; run.next(); }`, then `run.outcome()`. `run.last()`, `run.turns()`, `run.toolErrors()`, `run.usage()` and `run.cost()` read it; `run.end()` stops it with `Stop.Ended` |
| `agent.approvedBy(inbox, within)` | The approval of a tool: each call waits for an `agent.Review` in the inbox, `agent.approve(call, by)` or `agent.deny(call, note, by)`, at most `within` |

A tool is a named function, never a closure: a named function is data. Its name, in snake case (`openCase` is `open_case`), is what the model calls. A `step fn` as a tool is a step: kept, keyed and replaceable in a trial. A tool that calls an open step has it carried out by what it is called `by`: a queue of the project, the application of another team, or a model. A tool that returns `Err` tells the model it failed; one that panics is a failure the model is told of as well.

`agent.Budget` defaults to 8 turns, 16 tool calls and 8192 output tokens; `tokens`, `time` and `cost`, a `Usd`, are limits when set. The cost is by the prices `std.llm` knows of the models (`reply.dollars`); a cost limit stops the answer with `Stop.MissingPrice` when a model llm knows no price of answers. A budget of the model, `model.budget(20.usd(), Per.Day)`, is another thing: what every instance of the program spent on it over the day.

The `Outcome<T>` is the answer, a `Result<T, agent.Stop>`, with the usage, `dollars` (a Float) and `cost()` (a `Usd`, to the next cent), the turns and the reviews: a flow returns it as it is. Each call of the model is the step `agent.complete`: in a flow, its reply is kept, and a failure for a while is tried again later with `flow.retry`. What it used is traced by llm as `llm.tokens` and `llm.dollars`, with the attributes `model` and `agent`.

`agent.Trace.Summary` emits an `agent.Activity` event and spans for each turn through [std.trace](#stdtrace); `agent.Trace.Content` adds the question, the answer and the tools' input and output, which may hold personal data. The default is `Trace.Off`. The **Agents** page of the console groups the turns by execution and session.

In a test, `llm.script([...])` is a model that answers its replies in turn: `agent.calls(tool, args, id)` asks for a tool, `agent.answers(value)` gives the answer.

## `std.llm`

Asking a language model for a text, for data of a type, or for a task it carries out with the tools a program gives it.

```rust
let model = llm.anthropic();                                  // claude-opus-5-5, the key in ANTHROPIC_API_KEY
let text = model.ask("A two-line welcome for ${name}")?;

struct Notice {
    @llm.Describe { text: "At most 40 characters" }
    title: String;
    body: String;
    urgent: Bool;
}
let notice = model.extract<Notice>("A notice for this order: ${order}")?;
```

`extract` asks for an answer in the shape of the type, worked out from the type with [`std.reflect`](#stdreflect), and reads it with `json.decodeValue`. An answer that does not fit is sent back to the model with what is wrong, three times in all unless told otherwise: `extract<Notice>(prompt, 5)`. A struct is an object with every field required (`null` for an optional one); an enum whose variants hold nothing is one of their names; `@json.Key` and `@json.Skip` are followed; `@llm.Describe` says what a field or a struct is for. Anything but a struct is asked inside an object, and given back as it is: `extract<[String]>(...)`.

**Tools.** A tool is a function of one argument, a struct whose fields are what the model gives it. What the model gives is read into the struct before the function runs; one that does not fit, or a function that fails, is said to the model, which may try again. What the function returns goes back as JSON, or as it is for a `String`.

```rust
struct Lookup { orderId: String; }

let status = llm.tool("order_status", "The status of an order", fn(asked: Lookup) -> String {
    return orders.statusOf(asked.orderId);
});
let chat = model.chat().system("You answer the customers of a shop.").tool(status);
let answer = chat.send("Where is my order 1042?")?;     // the tools run until the model has an answer
chat.usage                                              // the tokens of every call so far
```

| Function / method | Result |
|-------------------|--------|
| `llm.anthropic(model = "claude-opus-5-5", key = "", address = "")` | A `Client` of a model of Anthropic. The key is `ANTHROPIC_API_KEY` and the address `ANTHROPIC_BASE_URL` unless given. The models that take them are given server-side fallbacks: a request one of them declines is answered by another in the same call |
| `llm.openai(model, key = "", address = "https://api.openai.com/v1")` | A `Client` of a model of a service that answers as OpenAI's chat completions do: OpenAI with the key in `OPENAI_API_KEY`, or another at its address (Mistral, Groq, vLLM, Ollama) |
| `llm.fake(respond: fn(Request) -> Reply)` | A model that answers what a function says, without the network: for tests. `llm.answer(text)` and `llm.asking(calls)` make its replies |
| `llm.client(provider, model)` | A `Client` of a provider of the program's own: a struct that implements `llm.Provider` (`name()`, `complete(request)`, and `stream` if it streams). Its reply may set `dollars`; otherwise llm counts it by the prices it knows |
| `model.withSystem(text)`, `withEffort("low" ... "max")`, `withMaxTokens(n)`, `cached()` | The same model, changed. `cached` keeps the system text and the tools in the provider's cache |
| `model.ask(prompt, attachments = []) -> Result<String, Error>`, `extract<T>(prompt, attempts = 3, attachments = []) -> Result<T, Error>` | One question, with the images and documents it shows |
| `model.stream(prompt, each: fn(Event) -> Void, attachments = []) -> Result<String, Error>` | One question, the answer given to `each` as it comes |
| `model.chat() -> Chat` | A conversation: `.system(text)`, `.tool(tool)`, `send(text, attachments = [])`, `sendFor<T>(text, attempts = 3, attachments = [])`, `stream(text, each, attachments = [])`, `reply()` for one call without the tools run; `messages`, `usage`, `maxTurns` (10) |
| `model.complete(request) -> Result<Reply, Error>`, `completeStreaming(request, each)` | One request as it is: `Reply` has `text`, `calls`, `stop`, `usage`, `model`, `raw` |
| `llm.image(path) -> Result<Attachment, Error>`, `document(path)`, `imageAt(url)`, `documentAt(url)` | An image or a PDF, of the disk or at an address |
| `llm.user(text, attachments = [])`, `assistant(text)` | Messages, to build a conversation by hand |
| `llm.tool<A, R>(name, description, action: fn(A) -> R) -> Tool` | A tool |
| `llm.schemaOf<T>() -> Json` | The JSON Schema a model is told for a type |

**Streaming.** `stream` gives what comes to a function as it comes, then the whole answer, as `send` would: the text, the tools run between the calls, the usage of every call in `chat.usage`. What the function is given is an `Event`: `Text(piece)`, a piece of the answer's text; `Thinking(piece)`, a piece of the model's thinking when the provider shows it; `Calling(call)`, a tool the model asks for, once what it gives the tool is whole; `Called(result)`, what a tool gave.

```rust
let answer = chat.stream("Write the description of this video", fn(event: Event) {
    match event {
        case Event.Text(piece): { print(piece); }
        case Event.Calling(call): { log.info("tool", {"name": call.name}); }
        default: {}
    }
})?;
```

The reply a stream puts together is the one the provider gives without streaming: Anthropic's events (`message_start`, `content_block_start`, the deltas of text, thinking, signatures and tool inputs, `message_delta`, `message_stop`) are made into the document of the Messages API, the blocks of thinking with it, which go back to the model as they came; OpenAI's chunks are made into a chat completion, the pieces of each tool's arguments put together by its index, the usage asked for in a last chunk (`stream_options.include_usage`). A provider that does not stream, as `llm.fake`, gives the whole answer at once. A stream that fails before anything came is made again as a call is; one that fails after, an `error` event in the middle of it or a body that stops (`Network`: `the answer ended before it was whole`), is an `Error`, so that the function is never given the same pieces twice.

**Images and documents.** A message may show the model images (PNG, JPEG, GIF, WebP) and PDFs, given whole in base64 or by their address:

```rust
let scan = llm.document("invoice.pdf")?;                   // read from the disk, in base64
let photo = llm.image("parcel.jpg")?;
let total = model.extract<Total>("The total of this invoice", 3, [scan])?;
let said = chat.send("Is the parcel damaged?", [photo, llm.imageAt("https://example.com/label.png")])?;
```

An `Attachment` has its `media` (`Media.Image` or `Media.Document`), its `type` (`"image/png"`, `"application/pdf"`), its content in base64 in `data` or its address in `url`, and the `name` of its file. Anthropic is sent blocks `image` and `document` of `source` `base64` or `url`; OpenAI a content in parts, the text then an `image_url` for each image, with a `data:` address for one given whole, and a `file` for each PDF, which it takes whole only. The file is read into base64 by the runtime (`io.readBase64`), its bytes never read as a text. A file of another kind is an `Error` of kind `BadRequest`, one that cannot be read of kind `Other`.

**Failures.** A call that fails for a while, too many requests (429), the service overloaded (529) or failing (5xx), the network, is made again `model.retries` times (2), after what the service says to wait or a little longer each time, as long as it says it may be. What still fails is an `Error`: its `kind` (`Network`, `Auth`, `RateLimited`, `Overloaded`, `Server`, `BadRequest`, `TooLarge`, `Refused`, `Shape`, `Other`), `status`, `message`, `retryAfter: Int?` in milliseconds, and `retryable()`. In a flow, a model is asked in a step, like anything else that reaches the network; a step that gets a retryable error can call `flow.retry(error.describe(), (error.retryAfter ?? 30000).milliseconds())`, which waits without holding anything.

A model that declines (`Stop.Refusal`) is an `Error` of kind `Refused`; an answer cut short (`Stop.MaxTokens`) one of kind `Other` that says to give it more tokens.

What `llm.anthropic`, `llm.openai` and `llm.fake` give is a `Client`: the program holds it, and calls it. It was named `Model` before; `Model` is now the model as a value of data, below.

### Models that carry out open steps

`Model` is an enum: a model named, and what is made of it. It is data, so a flow keeps it, and it implements `std.flow.Carrier`, so it carries out an [open step](../../concepts/steps.md#open-steps-the-call-says-who-carries-it-out): `write(invoice, 0) by writer`. Its methods are const fns: a constant can be made of them.

```rust
import std.llm.{Model};
import std.flow.{Per};
import std.money;

const opus = Model.Anthropic("claude-opus-5-5");
const writer = Model.Anthropic("claude-haiku-5-5").short(800).orElse(opus.budget(5.usd(), Per.Day));
const nightly = writer.batched(6.hours());
```

| Variant, or const fn | What it carries out the step with |
|----------------------|-----------------------------------|
| `Model.Anthropic(name)`, `Model.OpenAI(name)` | The model of that name, the key and the address as `llm.anthropic` and `llm.openai` read them |
| `model.short(tokens)` | The same, the answer in so many tokens at most |
| `model.orElse(other)` | `other` when the first fails, an answer cut short included: `haiku.short(800).orElse(opus)` is Haiku when 800 tokens are enough, and Opus, not short, when they are not |
| `model.budget(limit, Per.Day)` | The model while what the program spent on models over the last day, by `trace.total("llm.dollars", ...)`, hour or month (`Per.Hour`, `Per.Day`, `Per.Month`) is under `limit`, a [`Usd`](#stdmoney) such as `20.usd()` (to the nearest cent); past it, a failure: the model an `orElse` around it gives, or the step is not carried out |
| `model.batched(within)` | Sent in a batch of Anthropic's Message Batches, at half the price, the step waiting `within` at most for it |
| `llm.script(replies)`, `Model.Scripted(replies)` | The replies, in turn of one conversation, without the network: for tests |
| `Model.Custom(provider, name)` | The model of that name of a provider of the program's own, as `llm.client` asks it. The provider is kept with the flow, so it is data: every type that implements `llm.Provider` holds numbers, texts and structs of those, never a function (`F0004`) |

`model.complete(request)` asks it outside a step's carrier, as its settings say: what an agent does each turn. The reply says which model answered (`reply.model`) and what it cost (`reply.dollars`); a model past its budget fails with `ErrorKind.OverBudget`.

The model is asked the step's `@llm.Describe`, or "Carry out" and its name, then what it was given as JSON, and told the shape of what it returns, as `extract` is. Each call traces what it cost, with `trace.measure`: `llm.tokens` (`{token}`) and `llm.dollars` (`USD`, from the price of the model, a `Usd` per million tokens; a Float, since one call often costs a fraction of a cent), with the attribute `model`, under the key of the step. The console shows them ([measures](../../guides/production.md#measures)). A failure that may pass, a 429, a 529, the network, is the step asking to be run again (`flow.retry`).

A step carried out by a model waits for its batch inside the step: a daemon that restarts sends it again.

---

## `std.sql`

```rust
import std.sql;
import std.sql.{Value};

let db = sql.open("shop.db").expect("the database");
defer db.close();

db.exec("CREATE TABLE IF NOT EXISTS parcels (id TEXT PRIMARY KEY, city TEXT, grams INTEGER)")?;
db.exec("INSERT INTO parcels VALUES (?, ?, ?)", [Value.Text("p-1"), Value.Text("Lyon"), Value.Int(1200)])?;

for row in db.query("SELECT id, grams FROM parcels WHERE city = ?", [Value.Text("Lyon")])? {
    println(row.text("id"), row.int("grams"));        // p-1 1200
}
```

A database is a file of SQLite (a path, or `:memory:`), or a server, by its address: `postgres://user:secret@host:5432/shop`, `mysql://user:secret@host:3306/shop`, what follows `?` passed to the server (`?sslmode=require`, `?tls=true`). A program is the same on all three: a parameter is written `?` everywhere, and Postgres is given `$1`, `$2`. Waiting for the database lets the other tasks go on.

| | |
|---|---|
| `sql.open(address) -> Result<Db, Error>` | A file that is not there is made |
| `db.exec(statement, params = []) -> Result<Int, Error>` | A statement that gives no rows: how many rows it changed |
| `db.query(statement, params = []) -> Result<[Row], Error>` | The rows a statement gives |
| `db.one(statement, params = []) -> Result<Row?, Error>` | The first row, `null` when there is none |
| `db.begin() -> Result<Tx, Error>` | A transaction: `tx.exec`, `tx.query`, `tx.one` as on `db`, then `tx.commit() -> Result<Void, Error>` or `tx.rollback()` |
| `db.transaction(fn(tx: Tx) -> Result<T, Error>) -> Result<T, Error>` | Committed when the function gives `Ok`, rolled back when it gives `Err` |
| `db.kind()`, `db.close()` | `"sqlite"`, `"postgres"` or `"mysql"`; closing twice is closing once |
| `row.text(column) -> String?`, `int`, `float`, `bool` | `null` when the column is `NULL`, of another kind, or not there; `bool` takes 0 and 1, as SQLite and MySQL keep a truth |
| `row.get(column) -> Value?`, `row.isNull(column)`, `row.columns()` | The value as it came; `println(row)` shows `{id: "p-1", grams: 1200}` |

A `Value` is `Null`, `Int(Int)`, `Float(Float)`, `Text(String)` or `Bool(Bool)`, given as parameters and found in rows. A decimal comes as an `Int` when it is whole (`SUM`, `COUNT` on Postgres and MySQL), a `Float` otherwise; a number beyond an `Int` as its digits, a `Text`; a moment as a text of ISO 8601; bytes that are not text as `\x` and their hex.

In a transaction, a statement that fails leaves the transaction as it was, on every database (Postgres is given a savepoint around each). A table made, changed or dropped in a transaction is so in it on SQLite and Postgres; MySQL, which would commit the transaction for it, has it done beside, at once. `Error` has a `kind`: `Unreachable`, `Query` (the words, a table or a column), `Constraint` (a key taken, a `NULL`, a reference), `Conflict`, `Closed` or `Other`, and a `message`. `Conflict` is the database ending a transaction for another that ran at the same time: nothing more runs in it, its commit fails, and the work is to be done again in a new one.

In a flow, a database is the world: it is reached from a step. A step that writes only to the database the flows are kept in asks for it with `flow.store()`, and what it writes is kept with what it returns, in one transaction ([flow.md](../../concepts/steps.md#steps-in-the-stores-database)).

A depot's parcels, run on each of the three: [`test/e2e/cases/sql_depot.qi`](../../../test/e2e/cases/sql_depot.qi).

---

## `std.ops`

The traits that give a struct or an enum the syntax of the builtin types, and what a generic function asks of its type parameters. They are explained, with how to implement them, in [traits.md](traits.md#operators-loops-and-brackets).

| Trait | Method to write | Gives |
|-------|-----------------|-------|
| `Equal` | `equals(other: Self) -> Bool` | `==`, `!=` |
| `Ordered` | `compare(other: Self) -> Int` | `<`, `<=`, `>`, `>=`; `isBefore`, `isAfter` |
| `Add`, `Subtract`, `Multiply`, `Divide` | `plus`, `minus`, `times`, `dividedBy` | `+ - * /`, `+=` ... |
| `Show` | `show() -> String` | What `println`, `toString` and `"${...}"` write, for the value alone and wherever it is held: in an array, a field, an enum, a tuple |
| `Iterable<T>` | `iterate() -> [T]` | `for item in value` |
| `Indexed<K, V>`, `IndexedSet<K, V>` | `at(key) -> V`, `put(key, value)` | `value[key]`, `value[key] = v;` |

`Int`, `Float`, `String` and `Bool` implement `Equal` and `Show`; all but `Bool` implement `Ordered`.

### `Range`

What `0..10` is when it is kept instead of looped over: `let teens = 13..20;`. A struct, made by writing a range (no import is needed for that; `import std.ops.{Range};` to name the type). It knows its numbers without holding them, and a loop over one counts.

| Field or method | |
|-----------------|--|
| `from`, `to`, `inclusive`, `by` | The ends as written, whether `to` is one of the numbers (`..=`), and the step, 1 unless `step` said otherwise |
| `step(by: Int) -> Range` | One number every `by`: `(0..10).step(3)` is 0, 3, 6, 9. Below 0 it goes down from `from`: `(10..0).step(-2)` is 10, 8, 6, 4, 2. A step of 0 stops the program |
| `reversed() -> Range` | The same numbers, from the last to the first |
| `len() -> Int`, `isEmpty() -> Bool` | How many numbers. A range that cannot move towards its end (`10..0`) holds none |
| `first() -> Int?`, `last() -> Int?` | `null` when there is none |
| `contains(n: Int) -> Bool` | Whether `n` is one of them, the step counted |
| `toArray() -> [Int]`, `map<U>(f) -> [U]`, `filter(wanted) -> [Int]` | The numbers, or what a function makes or keeps of them |

It is written as its range: `0..10`, `(0..=10).step(5)`.

For any type that implements the trait named:

| Function | Result |
|----------|--------|
| `max<T: Ordered>(a, b)`, `min(a, b)` | The first when neither comes first |
| `largest<T: Ordered>(items) -> T?`, `smallest(items) -> T?` | `null` for an empty array |
| `sorted<T: Ordered>(items) -> [T]` | From first to last; equal items keep their order |
| `contains<T: Equal>(items, wanted)`, `indexOf(items, wanted) -> Int?` | |
| `same<T: Equal>(first, second) -> Bool` | Equal items in the same order |
| `join<T: Show>(items, separator) -> String` | The texts of the items |

```rust
import std.ops;
import std.ops.{Ordered};

struct Version { major: Int; minor: Int; }
impl Ordered for Version {
    fn compare(other: Version) -> Int {
        if self.major != other.major { return self.major - other.major; }
        return self.minor - other.minor;
    }
}

let newest = ops.largest(versions);
if newest != null && newest > installed { ... }
```

### Templates

A `Template` is a text written with `${...}` in it, kept in its pieces: `parts`, what was written around the values (one more than there are values), and `values`, what each `${...}` gave, as text. `text()` puts them together. A function whose parameter is a `Template` gets those, where one taking a `String` would get the text:

```rust
fn shout(t: Template) -> String { ... }
shout("hello ${name}, ${count} times");   // parts ["hello ", ", ", " times"], values [name, count]
```

The function can then tell what the program wrote from what was put in it, which is how a query or a page can escape what is put in them.

A text written in the program becomes a `Template` wherever that is the type it must have: an argument, a variable or a field declared `Template`, a `return` from a function that returns one, an item of a `[Template]`. So a command can be kept, built by a function or carried in a struct:

```rust
struct Job { name: String; command: Template; }

fn deploy(target: String) -> Template { return "make deploy ENV=${target}"; }

let jobs = [Job { name: "lint", command: "composer pint-test" }, Job { name: "deploy", command: deploy(env) }];
for job in jobs { sh.run(job.command); }
```

Like `Result`, the name `Template` needs no import. A `String` made elsewhere is refused where a `Template` is expected, since nothing would then say which of it was written and which was put in. Everywhere else, `"${...}"` is a `String` as always, and `t.text()` turns a `Template` into one.

---

## `std.task`

Functions running at the same time, and channels between them. All of it, with how a program of several tasks ends, is in [tasks.md](tasks.md).

```rust
let pages = wait task.map(urls, url -> http.get(url));     // all asked at once

let lines = task.channel<String>(16);
task.run(fn() {
    for name in files { wait lines.send(io.readFile(name).or("")); }
    lines.close();
});
lines.each(fn(text: String) { println(text.len()); });
```

One task runs at a time, until it waits: for a task, a channel, the clock, the network, a line of input, another program. What a task waits for in the program is written `wait`: `wait job`, `wait lines.receive()`, `wait time.after(500.milliseconds())`, and `wait match { ... }` for the first of several. Tasks share everything and need no locks, as long as a change does not have a wait in its middle.

| Function / method | Result |
|-------------------|--------|
| `task.start(work) -> Task<T>` | Runs `work` on its own; returns at once |
| `task.run(action) -> Task<Bool>` | The same for a function that returns nothing |
| `wait task -> Result<T, Failure>` | What it returned, or the failure that stopped it |
| `task.isDone()` | |
| `wait task.all(tasks) -> Result<[T], Failure>` | Every value in order, or the first failure |
| `wait task.settle(tasks) -> [Result<T, Failure>]` | How each ended |
| `wait task.map(items, work) -> Result<[U], Failure>` | One task per item |
| `task.pause()`, `task.current()` | Lets the others have a turn; the number of the task that asks |
| `task.channel<T>(capacity) -> Channel<T>` | Capacity 0: a send waits for its receive |
| `wait channel.send(value)`, `wait channel.receive() -> T?`, `close()` | `receive` gives `null` once closed and empty |
| `channel.each(action)`, `drain()`, `len()`, `isClosed()` | |
| `wait match { case let v = channel.receive(): ...; case time.after(2.seconds()): ... }` | Whichever comes first: [tasks.md](tasks.md#the-first-of-several-wait-match) |
| `Waitable<T>` | What `wait` waits for; a type of the program can implement it: [tasks.md](tasks.md#waitables) |

A task that stops does not stop the program: whoever waits for it gets the failure. If nobody ever does, the failure ends the program once the other tasks are done. Tasks that all wait for each other end it with error `R0009`.

---

## `std.compiler`

The front of the compiler, asked about a program instead of told to run it. Every function takes the path of a file and its text: the text is what is looked at, the path says where its modules are and how places are named.

```rust
let source = io.readFile("main.qi").expect("a file");
for problem in compiler.check("main.qi", source) {
    println(problem.describe());        // main.qi:4:9: error E1001: undefined identifier 'totl'
}
```

| Function | Result |
|----------|--------|
| `compiler.check(path, source) -> [Problem]` | Errors and warnings: `severity`, `code`, `message`, `at`, `endColumn`, `suggestion` |
| `compiler.symbols(path, source) -> [Symbol]` | What the file declares: `kind`, `name`, `detail`, `container`, `line`, `column` |
| `compiler.describe(path, source, line, column) -> Description?` | The name at that place: its `signature`, the `doc` above its declaration, where it is `declared` |
| `compiler.complete(path, source, line, column) -> [Suggestion]` | What could be written there: after a dot, what the value before it has. The line being typed need not make sense |
| `compiler.open(path, text)`, `close(path)` | A file being edited: importing it gives this text, not what is on disk |

Lines and columns count from 1, columns in characters. `describe` answers `null` for a program with errors that keep it from being understood; `complete` then works from the file without the line being typed.

It is what the [language server](editor.md) is written with, and serves as well for a linter or a documentation generator: [`internal/lsp/server.qi`](../../../internal/lsp/server.qi) is the longest example.

---

## `std.test`

```rust
import std.test;

fn main() -> Int {
    return test.suite("prices")
        .test("a total adds up", fn() { test.equal(total([1, 2, 3]), 6); })
        .test("an empty basket costs nothing", fn() { test.equal(total([]), 0); })
        .run().exitCode();
}
```
```
prices
  ok    a total adds up
  FAIL  an empty basket costs nothing
        expected 0, got 1
        at prices.qi:6
1 passed, 1 failed
```

A check that does not hold stops its test; the suite goes on with the next and reports at the end. So does any other failure in a test: an index out of bounds is a failed test, not the end of the run.

| Function / method | |
|-------------------|---|
| `test.suite(name)`, `.test(name, body)` | |
| `.run() -> Report` | Runs and prints. `.check()` runs without printing |
| `report.ok()`, `passed()`, `failed()`, `exitCode()`, `lines()`, `results` | |
| `equal(got, want)`, `notEqual` | As `==` has it: by what the values hold, arrays and structs too |
| `same(got, want)` | Two arrays with equal items in the same order; a failure says which item differs |
| `near(got, want, tolerance)` | For numbers with a point |
| `isTrue(condition, what)`, `isFalse` | |
| `present(value, what) -> T`, `absent(value, what)` | For optionals; `present` gives the value |
| `contains(text, part)` | |
| `fails(kind, action) -> Failure` | The function must stop with a failure of that [kind](error-handling.md#surviving-attempt) |
| `fail(message)` | For a check of your own |

### Test files: `qoqi test`

A suite needs a `main` that builds it. `qoqi test` writes that `main` for you: put the tests in a file whose name ends in `_test.qi`, one function each, named `test...`.

```rust
// prices_test.qi
import std.test;
import shop.prices;

fn testATotalAddsUp() {
    test.equal(prices.total([1, 2, 3]), 6);
}

fn testAnEmptyBasketCostsNothing() {
    test.equal(prices.total([]), 0);
}
```
```text
$ qoqi test
shop/prices_test.qi
  ok    a total adds up
  ok    an empty basket costs nothing
2 passed
```

| | |
|---|---|
| `qoqi test` | Every test file under the current folder, however deep. Folders whose name starts with a dot are left out |
| `qoqi test shop prices_test.qi` | The test files under these folders, and these files |
| `qoqi test --filter=basket` | Only the tests whose name holds the text, whatever its case |

A test is a function at the top of a test file whose name starts with `test`, that takes nothing and gives nothing back. It is reported by the words of its name: `testReadsJSONText` is "reads JSON text". The other functions of the file are helpers, and so is a `testData()` that returns something.

Each test file is a program of its own, with the modules of its [project](../configuration.md) in reach, and no `main`. Without a project file, module paths start at the folder `qoqi test` runs in: from the folder that holds `shop`, `shop/prices_test.qi` imports `shop.prices`. The tests of a file run in the order they are written; one that fails does not stop the next. The status of `qoqi test` is 0 when every test passed, and 1 when one failed or a file could not be run: it does not compile, or a test ended the program with `os.exit`.

The example flows have test files: `qoqi test examples/flows`.

---

## `std.layout`

Text laid out to fit a width. What is to be written is described once, as a document: pieces of text, and the places where a line may end. Writing it out decides which of those places are used.

```rust
import std.layout;
import std.layout.{Doc};

fn list(items: [Doc]) -> Doc {
    return layout.group(layout.concat([
        layout.text("["),
        layout.indent(layout.concat([Doc.Soft, layout.join(items, layout.concat([layout.text(","), Doc.Line]))])),
        Doc.Soft,
        layout.text("]"),
    ]));
}

print(layout.render(list(words), 80, 4));     // [one, two, three], or an item to a line
```

A group is written on one line if it fits, and otherwise every line end directly in it is taken: all or none. Groups inside it decide for themselves.

| | |
|---|---|
| `layout.text(text)`, `concat(parts)`, `join(items, separator)` | Text, and documents one after the other |
| `layout.group(doc)` | On one line if it fits. `layout.broken(doc)` takes its line ends whether it fits or not |
| `layout.indent(doc)` | The lines that start inside it start one step further in |
| `Doc.Line`, `Doc.Soft` | Where a line may end: a space, or nothing, in a group that fits |
| `Doc.Hard` | Where a line ends. Two in a row leave an empty line; more leave no more than that |
| `Doc.IfBroken(taken, fitting)` | One document or the other, by whether the group around it fits: the comma after a last item |
| `layout.fill(items)` | Items separated by commas that fill each line before starting the next |
| `Doc.Trailing(comment)` | A comment for the end of the line, wherever that comes to be; those of lines that follow each other start in one column |
| `Doc.Item(doc, open)`, `Doc.Gap` | Things written under each other: one that comes to take several lines gets an empty line around it |
| `Doc.Verbatim(text, indent)` | Text over several lines, written as it is |
| `layout.render(doc, width, step) -> String` | The text: lines of `width` characters at most where it can be helped, `step` spaces a level |
| `layout.forces(doc) -> Bool` | Whether it holds a line end that is always taken |

It is what the formatter is written with, and serves as well for printing JSON, a query, or a program in another language.

---

## `std.formatter`

The formatter of Qoqi as a function: the one [`qoqi fmt`](formatting.md) and the language server run.

```rust
import std.formatter;

match formatter.format(source) {
    case Ok(tidy): { io.writeFile("main.qi", tidy); }
    case Err(problem): { println(problem.describe()); }      // 12:5: expected ';', found 'let'
}
```

| | |
|---|---|
| `formatter.format(source) -> Result<String, Problem>` | The text of a program, formatted. A text that is formatted already comes back as it is |
| `Problem` | Where the text stops reading as a program: `line`, `column`, `message`, `describe()` |
| `formatter.width`, `formatter.step` | 100 and 4: how long a line may be, how far a level is indented |

What it decides is in [formatting.md](formatting.md). It needs a text whose brackets close and whose statements end; names and types it does not look at.

---

## How It Is Built

The library has two halves.

**Qoqi source.** Each module is a `.qi` file in `internal/stdlib/lib/`, compiled into the `qoqi` binary. Most of the library is written here, in the language itself: `gcd`, `sorted`, all of `List` and `Dict`. These are ordinary modules; a program importing one gets its functions compiled along with its own.

**Native functions.** What cannot be written in Qoqi, because it needs the machine (files, the clock) or would be too slow (searching a text), is declared in the module without a body:

```rust
pub extern fn sqrt(x: Float) -> Float;
```

and provided by a Go function of the machine (`internal/natives`) registered under the function's full name, `std.math.sqrt`. See [`extern fn`](modules.md#functions-the-runtime-provides). One with type parameters, `extern fn codeOf<T>() -> String`, is given what they stand for before its arguments: this is how `std.reflect` has types as values.

The package `std` is found like any [package](../configuration.md#packages-modules-from-somewhere-else); the only difference is that its folder is inside the binary. In messages its files appear as `<std>/strings.qi`. A project that lists a package named `std` in its `qoqi.json` gets that one instead, whole.

**Natives hand back simple things.** A native function does not make a struct or a value of an enum: those are made by compiled code, which knows what each must hold. The one exception is `std.reflect`, whose `make` follows what the program says of the struct. So a native returns a number, a text, or arrays of them, and the Qoqi half of the module builds the types the program sees. `json.parse` is the clearest case: Go checks the text and lists its tokens, and thirty lines of Qoqi build the tree of `Json` values from them. An operation that fails gives `null` and keeps the reason, which the Qoqi half fetches to build its error value.

**The web server** is split the same way, for another reason: only one task of a program runs at a time. Go accepts connections and reads requests, each in its own goroutine, and queues them; the program takes them one at a time, works out each answer in Qoqi, in a task of its own if it wants several in progress, and hands it back under the number of its request.

**Tasks** are mostly Qoqi as well. The machine provides tasks by number and three things to do with them: suspend the one that asks, resume another, wait for one to end. `Task<T>` and `Channel<T>` are written on those, which is how they come to be typed and collected like any other struct ([tasks.md](tasks.md#how-it-works)).

A folder called `std` among a program's own modules is not reachable as `std.something`: the name belongs to the library.
