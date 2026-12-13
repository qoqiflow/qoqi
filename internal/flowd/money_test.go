package flowd_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/qoqiflow/qoqi/internal/compiler"
	lerrors "github.com/qoqiflow/qoqi/internal/errors"
	"github.com/qoqiflow/qoqi/internal/flowd"
	"github.com/qoqiflow/qoqi/internal/flowgen"
)

const tuition = `
import std.flow.{Flow};
import std.money;
import std.money.{Money};

struct Tuition { student: String; fee: Money; }

impl Flow<Money> for Tuition {
    fn run() -> Money {
        return charge(self.student, self.fee);
    }
}

step fn charge(student: String, amount: Money) -> Money by billing;

fn main() {}
`

// An amount of std.money is data a person writes, and an application
// reads, as {"amount": 1999, "currency": "USD"}: in the fields of a flow,
// the arguments of a step, and the types qoqi gen writes.
func TestMoneyIsDataAtTheBoundary(t *testing.T) {
	errs := lerrors.NewHandler()
	result := compiler.CompileOptions(tuition, "tuition.qi", compiler.Options{Queues: []string{"billing"}}, errs)
	for _, d := range errs.Diagnostics {
		if d.Severity == lerrors.SeverityError {
			t.Fatalf("unexpected diagnostic:\n%s", d.String())
		}
	}
	schema := flowd.SchemaOf("tuition.qi", result.AST, nil)

	money := schema.Types["std.money.Money"]
	if money == nil || money.Kind != "struct" || len(money.Fields) != 2 {
		t.Fatalf("expected Money described as a struct of two fields, got %+v", money)
	}
	if f := money.Fields[0]; f.Name != "amount" || f.Type.Kind != "int" {
		t.Errorf("amount: %+v", f)
	}
	if f := money.Fields[1]; f.Name != "currency" || f.Type.Kind != "string" {
		t.Errorf("currency: %+v", f)
	}
	if !strings.Contains(money.Doc, "smallest unit") {
		t.Errorf("its doc, read from the library: %q", money.Doc)
	}

	got, err := schema.Conform("Tuition", json.RawMessage(`{"student": "ada", "fee": {"amount": 50000, "currency": "XAF"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"$type":"Tuition","student":"ada","fee":{"$type":"std.money.Money","amount":50000,"currency":"XAF"}}`; string(got) != want {
		t.Errorf("conformed:\nwant %s\ngot  %s", want, got)
	}
	if _, err := schema.Conform("Tuition", json.RawMessage(`{"student": "ada", "fee": {"amount": 500.5, "currency": "XAF"}}`)); err == nil || !strings.Contains(err.Error(), "fee.amount") {
		t.Errorf("an amount that is not whole is refused, and the message says where: %v", err)
	}

	b := flowd.Boundary{Schema: schema}
	args, err := b.Args("charge", json.RawMessage(`{"student": "ada", "amount": {"$type": "std.money.Money", "amount": 50000, "currency": "XAF"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"student":"ada","amount":{"amount":50000,"currency":"XAF"}}`; string(args) != want {
		t.Errorf("the arguments of a step:\nwant %s\ngot  %s", want, args)
	}

	ts, err := flowgen.TS(schema, flowgen.Options{Source: "tuition.qi"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(ts), "export interface Money {") || !strings.Contains(string(ts), "amount: number") {
		t.Errorf("TypeScript has no Money:\n%s", ts)
	}
	golang, err := flowgen.Go(schema, "billing", flowgen.Options{Source: "tuition.qi"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(golang), "type Money struct {") || !strings.Contains(string(golang), "Amount ") {
		t.Errorf("Go has no Money:\n%s", golang)
	}
}
