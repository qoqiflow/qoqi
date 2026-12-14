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
import std.money.{Xaf};

struct Tuition { student: String; fee: Xaf; }

impl Flow<Xaf> for Tuition {
    fn run() -> Xaf {
        return charge(self.student, self.fee);
    }
}

step fn charge(student: String, amount: Xaf) -> Xaf by billing;

fn main() {}
`

// An amount of std.money is data a person writes, and an application
// reads, as {"amount": 50000}, its currency being its type: in the fields
// of a flow, the arguments of a step, and the types qoqi gen writes.
func TestMoneyIsDataAtTheBoundary(t *testing.T) {
	errs := lerrors.NewHandler()
	result := compiler.CompileOptions(tuition, "tuition.qi", compiler.Options{Queues: []string{"billing"}}, errs)
	for _, d := range errs.Diagnostics {
		if d.Severity == lerrors.SeverityError {
			t.Fatalf("unexpected diagnostic:\n%s", d.String())
		}
	}
	schema := flowd.SchemaOf("tuition.qi", result.AST, nil)

	xaf := schema.Types["std.money.Xaf"]
	if xaf == nil || xaf.Kind != "struct" || len(xaf.Fields) != 1 || xaf.Fields[0].Name != "amount" || xaf.Fields[0].Type.Kind != "int" {
		t.Fatalf("expected Xaf described as a struct of its amount, got %+v", xaf)
	}
	if !strings.Contains(xaf.Doc, "CFA franc of Central Africa") {
		t.Errorf("its doc, read from the library: %q", xaf.Doc)
	}

	got, err := schema.Conform("Tuition", json.RawMessage(`{"student": "ada", "fee": {"amount": 50000}}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"$type":"Tuition","student":"ada","fee":{"$type":"std.money.Xaf","amount":50000}}`; string(got) != want {
		t.Errorf("conformed:\nwant %s\ngot  %s", want, got)
	}
	if _, err := schema.Conform("Tuition", json.RawMessage(`{"student": "ada", "fee": {"amount": 500.5}}`)); err == nil || !strings.Contains(err.Error(), "fee.amount") {
		t.Errorf("an amount that is not whole is refused, and the message says where: %v", err)
	}

	b := flowd.Boundary{Schema: schema}
	args, err := b.Args("charge", json.RawMessage(`{"student": "ada", "amount": {"$type": "std.money.Xaf", "amount": 50000}}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"student":"ada","amount":{"amount":50000}}`; string(args) != want {
		t.Errorf("the arguments of a step:\nwant %s\ngot  %s", want, args)
	}

	ts, err := flowgen.TS(schema, flowgen.Options{Source: "tuition.qi"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(ts), "export interface Xaf {") || !strings.Contains(string(ts), "amount: number") {
		t.Errorf("TypeScript has no Xaf:\n%s", ts)
	}
	golang, err := flowgen.Go(schema, "billing", flowgen.Options{Source: "tuition.qi"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(golang), "type Xaf struct {") || !strings.Contains(string(golang), "Amount ") {
		t.Errorf("Go has no Xaf:\n%s", golang)
	}
}
