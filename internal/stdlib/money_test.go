package stdlib_test

import (
	"strings"
	"testing"

	"github.com/qoqiflow/qoqi/internal/compiler"
	"github.com/qoqiflow/qoqi/internal/errors"
)

const moneyImports = `
	import std.money;
	import std.money.{Money, Rounding, Usd, Eur, Gbp, Jpy, Chf, Cad, Xaf, Xof};
	import std.json;
	import std.ops;`

// Amounts are whole numbers of the smallest unit, made from whole units,
// from cents or from text, and written as accounts and as people read
// them, in each currency's number of digits.
func TestMoneyIsMadeAndWritten(t *testing.T) {
	expect(t, moneyImports+`
		const fee = 500.xaf();
		const price = 19.usd();
		const cents = Usd { amount: 1999 };
		const total = price + cents - 1.usd();
		const dear = price > 3.usd();`, `
		println(fee, price, cents, total, money.EUR, dear);
		println(20.eur(), 3.gbp(), 1000.jpy(), 7.chf(), 12.cad(), 2500.xof());
		println(money.digits("USD"), money.digits("JPY"), money.digits("XAF"), money.digits("XOF"), money.digits("BHD"), money.digits("CLF"), money.digits("ZZZ"));
		println(19.99.usd(), 0.1.eur() + 0.2.eur(), (-2.5).cad(), 4.2.gbp(), 0.05.chf());
		println(Usd { amount: 123456789 }.format(), 1250000.xaf().format(" "), 1234567.eur().format(".", ","));
		println(Gbp { amount: -5 }.format(), 3.jpy().format(), 500.xof().format(), 4.chf().format(), 12.cad().format());
		println(Usd { amount: -1999 }.decimal(), 500.xaf().decimal(), Usd { amount: 5 }.decimal());
		println(money.parse("1,250.50", money.USD), money.parse("  -0.05 ", money.GBP), money.parse("1 250", money.XAF), money.parse(".5", money.EUR), money.parse("+7", money.CHF));
		println(money.parse("19.999", money.USD), money.parse("12.5", money.XAF), money.parse("abc", money.USD), money.parse("", money.USD), money.parse("1.2.3", money.USD), money.parse("-", money.USD), money.parse(".", money.USD));
		println(money.EUR.isZero(), price.isPositive(), price.negated().isNegative(), price.negated().abs() == price);

		// A comma is a separator of thousands only between groups of three:
		// 12,50 is not 1250
		println(money.parse("12,50", money.EUR), money.parse("1 250 000", money.XAF), money.parse("1_000", money.USD), money.parse(",250", money.USD), money.parse("1234,567", money.USD));
		println(money.scale(0), money.scale(2), money.scale(6));`,
		"500 XAF 19.00 USD 19.99 USD 37.99 USD 0.00 EUR true",
		"20.00 EUR 3.00 GBP 1000 JPY 7.00 CHF 12.00 CAD 2500 XOF",
		"2 0 0 0 3 4 2",
		"19.99 USD 0.30 EUR -2.50 CAD 4.20 GBP 0.05 CHF",
		"$1,234,567.89 1 250 000 FCFA €1.234.567,00",
		"-£0.05 ¥3 500 CFA 4.00 CHF CA$12.00",
		"-19.99 500 0.05",
		"1250.50 USD -0.05 GBP 1250 XAF 0.50 EUR 7.00 CHF",
		"null null null null null null null",
		"true true true true",
		"null 1250000 XAF 1000.00 USD null null",
		"1 100 1000000",
	)
}

// Products and shares that fall between two cents are rounded as asked,
// exactly; an amount changes currency at a rate.
func TestMoneyArithmetic(t *testing.T) {
	expect(t, moneyImports, `
		let total = 19.usd().times(3) + Usd { amount: 99 };
		println(total, total.multiply(0.1925, Rounding.HalfUp), total.multiply(1.5, Rounding.HalfEven));
		// A factor's small fraction counts, however small
		println(Usd { amount: 100 }.multiply(1.0000001, Rounding.Up), Usd { amount: 1000 }.multiply(1.0 / 3.0, Rounding.HalfEven));
		println(money.total([1.eur(), 2.eur(), Eur { amount: 50 }], money.EUR), money.total([], money.XAF));

		let modes = [Rounding.HalfEven, Rounding.HalfUp, Rounding.HalfDown, Rounding.Up, Rounding.Down, Rounding.Ceiling, Rounding.Floor];
		for cents in [25, 35, -25, 21, -21, 29, -29] {
			let row: [String] = [];
			for mode in modes {
				row.push(Usd { amount: cents }.ratio(1, 10, mode).amount.toString());
			}
			println(cents, row);
		}

		// Exact, where a * b alone would not fit in an Int
		println(Usd { amount: 140000000000000 }.ratio(333333333, 1000000000, Rounding.HalfEven));
		println(Usd { amount: 100 }.ratio(-1, 3, Rounding.Floor), Usd { amount: -100 }.ratio(1, -3, Rounding.Floor));

		println(100.eur().exchanged(money.XAF, 655.957, Rounding.HalfUp), 65596.xaf().exchanged(money.EUR, 0.00152449, Rounding.HalfEven));
		println(1000.jpy().exchanged(money.USD, 0.0064, Rounding.Down), 10.usd().exchanged(money.JPY, 156.25, Rounding.HalfUp));

		println(5.usd() < 6.usd(), 5.usd() == 5.usd(), 5.usd() != 6.usd());
		println(ops.sorted([3.usd(), 1.usd(), 2.usd()]), ops.largest([3.xaf(), 10.xaf()]));`,
		"57.99 USD 11.16 USD 86.98 USD",
		"1.01 USD 3.33 USD",
		"3.50 EUR 0 XAF",
		`25 ["2", "3", "2", "3", "2", "3", "2"]`,
		`35 ["4", "4", "3", "4", "3", "4", "3"]`,
		`-25 ["-2", "-3", "-2", "-3", "-2", "-2", "-3"]`,
		`21 ["2", "2", "2", "3", "2", "3", "2"]`,
		`-21 ["-2", "-2", "-2", "-3", "-2", "-2", "-3"]`,
		`29 ["3", "3", "3", "3", "2", "3", "2"]`,
		`-29 ["-3", "-3", "-3", "-3", "-2", "-2", "-3"]`,
		"466666666200.00 USD",
		"-0.34 USD 0.33 USD",
		"65596 XAF 100.00 EUR",
		"6.40 USD 1563 JPY",
		"true true true",
		"[1.00 USD, 2.00 USD, 3.00 USD] 10 XAF",
	)
}

// Shares never lose or make up a cent: what the parts cannot hold whole
// goes one cent each to the first shares that have a ratio.
func TestMoneyAllocation(t *testing.T) {
	expect(t, moneyImports, `
		println(100.usd().allocate([1, 1, 1]), 10.usd().split(3));
		println(Usd { amount: 5 }.allocate([3, 7]), Usd { amount: -1000 }.split(3));
		println(57.99.usd().allocate([70, 30]), 100.xaf().allocate([0, 1, 2]), 1.xaf().split(4));

		let parts = Eur { amount: 1000003 }.allocate([13, 29, 7, 51]);
		println(money.total(parts, money.EUR));`,
		"[33.34 USD, 33.33 USD, 33.33 USD] [3.34 USD, 3.33 USD, 3.33 USD]",
		"[0.02 USD, 0.03 USD] [-3.34 USD, -3.33 USD, -3.33 USD]",
		"[40.60 USD, 17.39 USD] [0 XAF, 34 XAF, 66 XAF] [1 XAF, 0 XAF, 0 XAF, 0 XAF]",
		"10000.03 EUR",
	)
}

// A function says which currency it takes: one of them, or any amount
// through the trait. A currency of the program's own gets what the
// trait gives.
func TestMoneyIsATrait(t *testing.T) {
	expect(t, moneyImports+`
		struct Ngn { amount: Int; }
		impl Money for Ngn {
			fn amount() -> Int { return self.amount; }
			fn currency() -> String { return "NGN"; }
			fn withAmount(amount: Int) -> Ngn { return Ngn { amount: amount }; }
		}
		struct Kwd { amount: Int; }
		impl Money for Kwd {
			fn amount() -> Int { return self.amount; }
			fn currency() -> String { return "KWD"; }
			fn withAmount(amount: Int) -> Kwd { return Kwd { amount: amount }; }
		}

		fn pay(amount: Usd) -> String { return "paid ${amount}"; }
		fn describe(amount: Money) -> String { return "${amount.decimal()} ${amount.currency()}"; }
		fn doubled<M: Money>(amount: M) -> M { return amount.times(2); }`, `
		println(pay(5.usd()), describe(500.xaf()), describe(Ngn { amount: 150050 }), doubled(3.eur()));
		let any: [Money] = [1.usd(), 2.eur(), Kwd { amount: 1234 }];
		println(any.map(describe), Ngn { amount: 150050 }.format(), Kwd { amount: 1234 }.split(2).map(describe));
		println(Ngn { amount: 100 }.exchanged(money.USD, 0.00065, Rounding.HalfUp));`,
		"paid 5.00 USD 500 XAF 1500.50 NGN 6.00 EUR",
		`["1.00 USD", "2.00 EUR", "1.234 KWD"] 1,500.50 NGN ["0.617 KWD", "0.617 KWD"]`,
		"0.00 USD",
	)

	// Two currencies do not mix: the compiler says so
	for _, wrong := range []struct{ body, want string }{
		{"fn pay(amount: Usd) {}\nfn main() { pay(1.eur()); }", "cannot use type std.money.Eur as argument of type std.money.Usd"},
		{"fn main() { let x = 1.usd() + 1.eur(); }", "Usd"},
		{"fn main() { let x = 1.usd() < 1.xaf(); }", "Usd"},
		{"fn main() { let x = money.total([1.usd(), 1.eur()], money.USD); }", ""},
	} {
		errs := errors.NewHandler()
		compiler.Compile(moneyImports+"\n"+wrong.body+"\n", "test.qi", errs)
		if !errs.HasErrors() {
			t.Errorf("%s: expected it refused", wrong.body)
			continue
		}
		if !strings.Contains(errs.Diagnostics[0].Message, wrong.want) {
			t.Errorf("%s: expected %q, got %s", wrong.body, wrong.want, errs.Diagnostics[0].Message)
		}
	}
}

// An amount is written to JSON with its currency, through json.Encode
// and json.Decode, and read back only in that currency.
func TestMoneyAsJson(t *testing.T) {
	expect(t, moneyImports+`
		struct Invoice { id: String; total: Xaf; lines: [Xaf]; }`, `
		let invoice = Invoice { id: "A-1", total: 1500.xaf(), lines: [1000.xaf(), 500.xaf()] };
		let text = json.encode(invoice).stringify();
		println(text);
		let back = json.decode<Invoice>(text).expect("an invoice");
		println(back.total == invoice.total, back.lines, json.decode<Usd>("{\"amount\": 1999, \"currency\": \"USD\"}").expect("money"));

		// Known only as a Money, an amount still says its currency
		let any: [Money] = [1.usd(), 2.xaf()];
		println(json.encode(any));

		println(json.decode<Usd>("{\"amount\": 19.99, \"currency\": \"USD\"}").reason());
		println(json.decode<Usd>("{\"amount\": 1999, \"currency\": \"EUR\"}").reason());
		println(json.decode<Usd>("{\"amount\": 1999}").reason());
		println(json.decode<Invoice>("{\"id\": \"A\", \"total\": 5, \"lines\": []}").reason());`,
		`{"id":"A-1","total":{"amount":1500,"currency":"XAF"},"lines":[{"amount":1000,"currency":"XAF"},{"amount":500,"currency":"XAF"}]}`,
		"true [1000 XAF, 500 XAF] 19.99 USD",
		`[{"amount":100,"currency":"USD"},{"amount":2,"currency":"XAF"}]`,
		"expected the amount as a whole number of the smallest unit of USD, \"amount\": 1999",
		"expected an amount in USD, found one in EUR",
		"expected the currency of the amount, \"currency\": \"USD\"",
		`total: expected an amount, {"amount": 1999, "currency": "XAF"}, found 5`,
	)
}

// An allocation, a division or an exchange that makes no sense says why.
func TestMoneyMisuse(t *testing.T) {
	expectFailure(t, moneyImports, `println(1.usd().allocate([]));`, "cannot allocate 1.00 USD to no shares")
	expectFailure(t, moneyImports, `println(1.usd().allocate([1, -1]));`, "by a negative ratio, -1")
	expectFailure(t, moneyImports, `println(1.usd().allocate([0, 0]));`, "ratios that are all zero")
	expectFailure(t, moneyImports, `println(1.usd().split(0));`, "cannot split 1.00 USD in 0 parts")
	expectFailure(t, moneyImports, `println(1.usd().ratio(1, 0, Rounding.Down));`, "cannot divide 1.00 USD by zero")
	expectFailure(t, moneyImports, `println(1.usd().exchanged(money.EUR, 0.0, Rounding.Down));`, "cannot exchange 1.00 USD at a rate of 0")
}
