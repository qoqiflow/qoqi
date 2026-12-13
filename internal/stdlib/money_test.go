package stdlib_test

import "testing"

const moneyImports = `
	import std.money;
	import std.money.{Money, Rounding};
	import std.json;
	import std.ops;`

// Amounts are whole numbers of the smallest unit, made from whole units,
// from cents or from text, and written as accounts and as people read
// them, in each currency's number of digits.
func TestMoneyIsMadeAndWritten(t *testing.T) {
	expect(t, moneyImports+`
		const fee = 500.xaf();
		const price = 19.usd();
		const cents = money.minor(1999, money.USD);
		const total = price + cents - 1.usd();
		const free = money.zero(money.EUR);`, `
		println(fee, price, cents, total, free);
		println(20.eur(), 3.gbp(), 1000.jpy(), 7.chf(), 12.cad(), 2500.xof(), money.of(5, "KWD"), money.of(5, "BRL"));
		println(money.digits("USD"), money.digits("JPY"), money.digits("XAF"), money.digits("XOF"), money.digits("BHD"), money.digits("CLF"), money.digits("ZZZ"));
		println(19.99.usd(), 0.1.eur() + 0.2.eur(), (-2.5).cad());
		println(money.minor(123456789, "USD").format(), 1250000.xaf().format(" "), 1234567.eur().format(".", ","));
		println(money.minor(-5, "GBP").format(), 3.jpy().format(), 500.xof().format(), 4.chf().format(), money.minor(1234, "KWD").format());
		println(money.minor(-1999, "USD").decimal(), 500.xaf().decimal(), money.minor(5, "USD").decimal());
		println(money.parse("1,250.50", "USD"), money.parse("  -0.05 ", "GBP"), money.parse("1 250", "XAF"), money.parse(".5", "EUR"), money.parse("+7", "CHF"));
		println(money.parse("19.999", "USD"), money.parse("12.5", "XAF"), money.parse("abc", "USD"), money.parse("", "USD"), money.parse("1.2.3", "USD"), money.parse("-", "USD"), money.parse(".", "USD"));
		println(free.isZero(), price.isPositive(), price.negated().isNegative(), price.negated().abs() == price);`,
		"500 XAF 19.00 USD 19.99 USD 37.99 USD 0.00 EUR",
		"20.00 EUR 3.00 GBP 1000 JPY 7.00 CHF 12.00 CAD 2500 XOF 5.000 KWD 5.00 BRL",
		"2 0 0 0 3 4 2",
		"19.99 USD 0.30 EUR -2.50 CAD",
		"$1,234,567.89 1 250 000 FCFA €1.234.567,00",
		"-£0.05 ¥3 500 CFA 4.00 CHF 1.234 KWD",
		"-19.99 500 0.05",
		"1250.50 USD -0.05 GBP 1250 XAF 0.50 EUR 7.00 CHF",
		"null null null null null null null",
		"true true true true",
	)
}

// Sums, differences, products and comparisons stay in one currency; a
// product that falls between two cents is rounded as asked.
func TestMoneyArithmetic(t *testing.T) {
	expect(t, moneyImports, `
		let total = 19.usd().times(3) + money.minor(99, money.USD);
		println(total, total.multiply(0.1925, Rounding.HalfUp), total.multiply(1.5, Rounding.HalfEven));
		println(money.total([1.eur(), 2.eur(), money.minor(50, "EUR")], "EUR"), money.total([], "XAF"));

		let modes = [Rounding.HalfEven, Rounding.HalfUp, Rounding.HalfDown, Rounding.Up, Rounding.Down, Rounding.Ceiling, Rounding.Floor];
		for cents in [25, 35, -25, 21, -21, 29, -29] {
			let row: [String] = [];
			for mode in modes {
				row.push(money.minor(cents, "USD").ratio(1, 10, mode).amount.toString());
			}
			println(cents, row);
		}

		// Exact, where a * b alone would not fit in an Int
		println(money.minor(140000000000000, "USD").ratio(333333333, 1000000000, Rounding.HalfEven));
		println(money.minor(100, "USD").ratio(-1, 3, Rounding.Floor), money.minor(-100, "USD").ratio(1, -3, Rounding.Floor));

		println(100.eur().exchanged(money.XAF, 655.957, Rounding.HalfUp), 65596.xaf().exchanged(money.EUR, 0.00152449, Rounding.HalfEven));
		println(1000.jpy().exchanged(money.USD, 0.0064, Rounding.Down), money.of(1, "KWD").exchanged(money.USD, 3.25, Rounding.HalfUp));

		println(5.usd() < 6.usd(), 5.usd() == 5.usd(), 0.usd() == 0.eur(), 5.usd() != 6.usd());
		println(ops.sorted([3.usd(), 1.usd(), 2.usd()]), ops.largest([3.xaf(), 10.xaf()]));`,
		"57.99 USD 11.16 USD 86.98 USD",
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
		"6.40 USD 3.25 USD",
		"true true false true",
		"[1.00 USD, 2.00 USD, 3.00 USD] 10 XAF",
	)
}

// Shares never lose or make up a cent: what the parts cannot hold whole
// goes one cent each to the first shares that have a ratio.
func TestMoneyAllocation(t *testing.T) {
	expect(t, moneyImports, `
		println(100.usd().allocate([1, 1, 1]), 10.usd().split(3));
		println(money.minor(5, "USD").allocate([3, 7]), money.minor(-1000, "USD").split(3));
		println(57.99.usd().allocate([70, 30]), 100.xaf().allocate([0, 1, 2]), 1.xaf().split(4));

		let parts = money.minor(1000003, "EUR").allocate([13, 29, 7, 51]);
		println(money.total(parts, "EUR"));`,
		"[33.34 USD, 33.33 USD, 33.33 USD] [3.34 USD, 3.33 USD, 3.33 USD]",
		"[0.02 USD, 0.03 USD] [-3.34 USD, -3.33 USD, -3.33 USD]",
		"[40.60 USD, 17.39 USD] [0 XAF, 34 XAF, 66 XAF] [1 XAF, 0 XAF, 0 XAF, 0 XAF]",
		"10000.03 EUR",
	)
}

// An amount is written to JSON and read from it as its two fields.
func TestMoneyAsJson(t *testing.T) {
	expect(t, moneyImports+`
		struct Invoice { id: String; total: Money; lines: [Money]; }`, `
		let invoice = Invoice { id: "A-1", total: 1500.xaf(), lines: [1000.xaf(), 500.xaf()] };
		let text = json.encode(invoice).stringify();
		println(text);
		let back = json.decode<Invoice>(text).expect("an invoice");
		println(back.total == invoice.total, back.lines, json.decode<Money>("{\"amount\": 1999, \"currency\": \"USD\"}").expect("money"));
		println(json.decode<Money>("{\"amount\": 19.99, \"currency\": \"USD\"}").reason());`,
		`{"id":"A-1","total":{"amount":1500,"currency":"XAF"},"lines":[{"amount":1000,"currency":"XAF"},{"amount":500,"currency":"XAF"}]}`,
		"true [1000 XAF, 500 XAF] 19.99 USD",
		"amount: expected Int, found 19.99",
	)
}

// Two currencies are never mixed, and an allocation that makes no sense
// says why.
func TestMoneyMisuse(t *testing.T) {
	expectFailure(t, moneyImports, `println(1.usd() + 1.eur());`, "cannot add EUR to USD: exchange one for the other first")
	expectFailure(t, moneyImports, `println(1.usd() - 1.eur());`, "cannot subtract EUR from USD")
	expectFailure(t, moneyImports, `println(1.usd() < 1.eur());`, "cannot compare USD with EUR")
	expectFailure(t, moneyImports, `println(money.total([1.usd(), 1.eur()], "USD"));`, "cannot add EUR to USD")
	expectFailure(t, moneyImports, `println(1.usd().allocate([]));`, "cannot allocate 1.00 USD to no shares")
	expectFailure(t, moneyImports, `println(1.usd().allocate([1, -1]));`, "by a negative ratio, -1")
	expectFailure(t, moneyImports, `println(1.usd().allocate([0, 0]));`, "ratios that are all zero")
	expectFailure(t, moneyImports, `println(1.usd().split(0));`, "cannot split 1.00 USD in 0 parts")
	expectFailure(t, moneyImports, `println(1.usd().ratio(1, 0, Rounding.Down));`, "cannot divide 1.00 USD by zero")
	expectFailure(t, moneyImports, `println(1.usd().exchanged("EUR", 0.0, Rounding.Down));`, "cannot exchange 1.00 USD at a rate of 0")
}
