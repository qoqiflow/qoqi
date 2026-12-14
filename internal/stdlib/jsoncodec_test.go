package stdlib_test

import "testing"

// A type that implements json.Encode and json.Decode says how it is
// written and read, wherever it is: at the top, in a field, in an array,
// known only as Any; an enum as well as a struct.
func TestJsonWrittenAndReadByTheType(t *testing.T) {
	expect(t, `
		import std.json;
		import std.json.{Json};

		// Written "12c" rather than {"n": 12}
		struct Cents { n: Int; }
		impl json.Encode for Cents {
			fn toJson() -> Json { return Json.String("${self.n}c"); }
		}
		impl json.Decode for Cents {
			static fn fromJson(document: Json) -> Result<Cents, String> {
				let text = document.text();
				if text == null || !text.endsWith("c") {
					return Err("expected a text like 12c, found ${document}");
				}
				let n = text.substring(0, text.len() - 1).parseInt();
				if n == null { return Err("${text} is not a number of cents"); }
				return Ok(Cents { n: n });
			}
		}

		// An enum written as a letter
		enum Size { Small, Large }
		impl json.Encode for Size {
			fn toJson() -> Json { return Json.String(if self == Size.Small { "S" } else { "L" }); }
		}
		impl json.Decode for Size {
			static fn fromJson(document: Json) -> Result<Size, String> {
				return match document.text() {
					case "S": Ok(Size.Small);
					case "L": Ok(Size.Large);
					default: Err("expected S or L");
				};
			}
		}

		// Only written its own way: read from its fields
		struct Note { text: String; }
		impl json.Encode for Note {
			fn toJson() -> Json { return json.object().text("text", self.text.upper()).done(); }
		}

		struct Order { id: String; price: Cents; lines: [Cents]; size: Size; note: Note?; }`, `
		let order = Order { id: "a", price: Cents { n: 1250 }, lines: [Cents { n: 1 }, Cents { n: 2 }], size: Size.Large, note: Note { text: "fast" } };
		let text = json.encode(order).stringify();
		println(text);
		let back = json.decode<Order>(text).expect("an order");
		println(back.price.n, back.lines.len(), back.size == Size.Large, back.note?.text);
		println(json.decode<Cents>("\"7c\"").expect("cents").n, json.encode(Cents { n: 3 }));

		let any: [Any] = [Cents { n: 4 }, Size.Small];
		println(json.encode(any));

		println(json.decode<Order>("{\"id\": \"a\", \"price\": 12, \"lines\": [], \"size\": \"S\"}").reason());
		println(json.decode<Order>("{\"id\": \"a\", \"price\": \"1c\", \"lines\": [\"2c\", \"xc\"], \"size\": \"S\"}").reason());
		println(json.decode<Order>("{\"id\": \"a\", \"price\": \"1c\", \"lines\": [], \"size\": \"M\"}").reason());`,
		`{"id":"a","price":"1250c","lines":["1c","2c"],"size":"L","note":{"text":"FAST"}}`,
		"1250 2 true FAST",
		`7 "3c"`,
		`["4c","S"]`,
		"price: expected a text like 12c, found 12",
		"lines[1]: xc is not a number of cents",
		"size: expected S or L",
	)
}
