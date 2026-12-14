package natives_test

import (
	"crypto/sha256"
	"fmt"
	"math"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/qoqiflow/qoqi/internal/natives"
)

// The natives here give the results and the failures the VM gave, for
// every native that is a function of its arguments: called with values of
// every kind, in every place. What the VM gave is kept in
// testdata/asthevm.txt, a digest of every call by native, from when the
// VM was there to ask.

// Left out are those that are not: they reach the world (the folder
// they run in too), draw, or keep something between calls.

func pool() []natives.Value {
	return []natives.Value{
		nil, true, false, int64(0), int64(3), int64(-2), int64(1 << 40), 2.5, -0.0, math.NaN(), math.Inf(1), 1e300,
		"", "a", "abc", "héllo wörld", "  x y  ", "1,2,3", "12", "-7", "3.5e2", "aGVsbG8=", "%41b", "&lt;a&gt;",
		"[1, {\"a\": null}]", "a\nb\nc", "^a+$", "(a)(b)?", "x:y", ".", "/tmp/a.txt", "http://u@h:8/p?q=1#f",
		natives.Strings([]string{"a", "b"}), natives.Strings(nil), natives.Ints([]int64{104, 105}),
		&natives.Array{Items: []natives.Value{natives.Strings([]string{"x", "y,z"}), natives.Strings([]string{"1"})}},
		&natives.Array{Items: []natives.Value{int64(2000), int64(2), int64(30), int64(10), int64(4), int64(5), int64(6)}},
		&natives.Object{Type: "Point", Keys: []string{"x", "y"}, Values: []natives.Value{int64(1), "two"}},
	}
}

func show(v natives.Value) string {
	switch v := v.(type) {
	case *natives.Array:
		parts := make([]string, len(v.Items))
		for i, item := range v.Items {
			parts[i] = show(item)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case *natives.Object:
		parts := make([]string, len(v.Keys))
		for i, k := range v.Keys {
			parts[i] = k + ": " + show(v.Values[i])
		}
		return v.Type + "{" + strings.Join(parts, ", ") + "}"
	case float64:
		if math.IsNaN(v) {
			return "NaN"
		}
	}
	return fmt.Sprintf("%#v", v)
}

func TestTheNativesAsTheVM(t *testing.T) {
	// The reference time.fields and time.moment calls were made in UTC.
	local := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = local })
	environment := map[string]string{"std.os.platform": runtime.GOOS, "std.fs.tempDir": os.TempDir()}
	kept, err := os.ReadFile("testdata/asthevm.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{}
	var names []string
	for _, line := range strings.Split(strings.TrimSpace(string(kept)), "\n") {
		name, digest, _ := strings.Cut(line, " ")
		want[name] = digest
		names = append(names, name)
	}
	c := natives.NewContext()
	values := pool()
	calls, differ, results := 0, 0, 0
	for _, name := range names {
		if !natives.Has(name) {
			t.Errorf("%s: no such native", name)
			continue
		}
		if value, ok := environment[name]; ok {
			if got, err := natives.Call(c, name, nil); err != nil || got != value {
				t.Errorf("%s = %v, %v, want %q", name, got, err, value)
			}
			continue
		}
		hash := sha256.New()
		arity := -1
		for _, n := range []int{0, 1, 2, 3, 4, 5, 7} {
			if _, err := natives.Call(c, name, make([]natives.Value, n)); err == nil || !strings.HasPrefix(err.Error(), "expects ") {
				arity = n
				break
			}
		}
		if arity < 0 {
			t.Errorf("%s: no arity found", name)
			continue
		}
		var tuples [][]natives.Value
		switch {
		case arity == 0:
			tuples = [][]natives.Value{{}}
		case arity <= 2:
			var gen func(prefix []natives.Value)
			gen = func(prefix []natives.Value) {
				if len(prefix) == arity {
					tuples = append(tuples, append([]natives.Value(nil), prefix...))
					return
				}
				for _, v := range values {
					gen(append(prefix, v))
				}
			}
			gen(nil)
		default:
			// One place at a time takes every value, the others a few
			for place := 0; place < arity; place++ {
				for _, v := range values {
					for _, rest := range []natives.Value{"abc", int64(2), natives.Strings([]string{"a"})} {
						tuple := make([]natives.Value, arity)
						for i := range tuple {
							tuple[i] = rest
						}
						tuple[place] = v
						tuples = append(tuples, tuple)
					}
				}
			}
		}
		for _, tuple := range tuples {
			got, gotErr := natives.Call(c, name, tuple)
			calls++
			if gotErr == nil && got != nil {
				results++
			}
			ge := ""
			if gotErr != nil {
				ge = gotErr.Error()
			}
			fmt.Fprintf(hash, "%s\x00%s\n", show(got), ge)
		}
		if digest := fmt.Sprintf("%x", hash.Sum(nil)); digest != want[name] {
			differ++
			t.Errorf("%s gives other results or failures than the VM did", name)
		}
	}
	t.Logf("%d calls, %d with a result, %d differ", calls, results, differ)
	if results < calls/10 {
		t.Errorf("too few results to compare")
	}
}
