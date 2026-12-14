package natives

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// --- Data ---
//
// What a step is given and returns, and the fields of a flow, written as
// JSON a person can read and another program can write:
//
//	Int, Bool, String     a number, a boolean, a text
//	Float                 a number with a point or an exponent, 2.0;
//	                      {"$float": "NaN"} and the infinities
//	                      a String whose bytes are not UTF-8: {"$bytes": base64}
//	null                  null
//	an array              an array
//	a struct              an object, with "$type": {"$type": "Point", "x": 1}
//	a value of an enum    the same, its type "Enum.Variant", with "$variant": true
//	a generic one         kept by the runtime (KeptDataOf), the same with its
//	                      type arguments: "$of": "Box<Int>"
//	the index of a dict   {"$index": {"key": position, ...}}
//	a named function      {"$fn": "support.delivery", "$signature": "fn(Ticket) -> String"}
//
// A named function is found again by its name and signature; a function
// that captures variables is not data. Data holds no object twice. It is what the runtime of
// flows writes and reads, byte for byte.

// DataOf writes a value as data.
func DataOf(v Value) ([]byte, error) {
	return writeData(v, false)
}

// KeptDataOf writes a value as data the runtime keeps for itself, the
// variables of a stage: a value of a generic type with its type
// arguments, which its methods read back. Without them, a value kept at a
// stage and taken up by a new version would not know its T.
func KeptDataOf(v Value) ([]byte, error) {
	return writeData(v, true)
}

func writeData(v Value, kept bool) ([]byte, error) {
	out, err := dataOf(v, map[any]bool{}, kept)
	if err != nil {
		return nil, err
	}
	return json.Marshal(out)
}

// maxDataDepth is how deep data may be nested: as deep as encoding/json
// reads it back.
const maxDataDepth = 10000

func dataOf(v Value, inside map[any]bool, kept bool) (any, error) {
	switch v := v.(type) {
	case int64:
		return v, nil
	case bool:
		return v, nil
	case nil:
		return nil, nil
	case float64:
		switch {
		case math.IsNaN(v):
			return map[string]string{"$float": "NaN"}, nil
		case math.IsInf(v, 1):
			return map[string]string{"$float": "+Inf"}, nil
		case math.IsInf(v, -1):
			return map[string]string{"$float": "-Inf"}, nil
		}
		text := strconv.FormatFloat(v, 'g', -1, 64)
		if !strings.ContainsAny(text, ".eE") {
			text += ".0"
		}
		return json.Number(text), nil
	case string:
		if !utf8.ValidString(v) {
			// JSON holds UTF-8: bytes that are not would come back changed
			return ordered{keys: []string{"$bytes"}, values: map[string]any{"$bytes": base64.StdEncoding.EncodeToString([]byte(v))}}, nil
		}
		return v, nil
	case *Func:
		if v.Closure || v.Name == "" {
			return nil, fmt.Errorf("a function that captures variables is not data: only a named function is")
		}
		return ordered{keys: []string{"$fn", "$signature"}, values: map[string]any{"$fn": v.Name, "$signature": v.Signature}}, nil
	}
	if inside[v] {
		return nil, fmt.Errorf("a value that holds itself is not data")
	}
	if len(inside) >= maxDataDepth {
		return nil, fmt.Errorf("a value nested more than %d deep is not data", maxDataDepth)
	}
	inside[v] = true
	defer delete(inside, v)
	switch v := v.(type) {
	case *Array:
		items := make([]any, 0, len(v.Items))
		for _, item := range v.Items {
			d, err := dataOf(item, inside, kept)
			if err != nil {
				return nil, err
			}
			items = append(items, d)
		}
		return items, nil
	case *Object:
		fields := ordered{keys: []string{"$type"}, values: map[string]any{"$type": v.Type}}
		if v.Variant {
			fields.add("$variant", true)
		}
		if kept && v.Of != "" {
			fields.add("$of", v.Of)
		}
		for i, key := range v.Keys {
			d, err := dataOf(v.Values[i], inside, kept)
			if err != nil {
				return nil, fmt.Errorf("%v, in the field %s of %s", err, key, v.Type)
			}
			fields.add(key, d)
		}
		return fields, nil
	case *Index:
		keys := make([]string, 0, len(v.At))
		for k := range v.At {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		at := ordered{}
		for _, k := range keys {
			at.add(keyOut(k), v.At[k])
		}
		return ordered{keys: []string{"$index"}, values: map[string]any{"$index": at}}, nil
	}
	return nil, fmt.Errorf("cannot write %v as data", v)
}

// ordered is an object of JSON whose keys keep their order: the fields of
// a struct, in the order of its declaration.
type ordered struct {
	keys   []string
	values map[string]any
}

func (o *ordered) add(key string, value any) {
	if o.values == nil {
		o.values = map[string]any{}
	}
	if _, ok := o.values[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.values[key] = value
}

func (o ordered) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, key := range o.keys {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(key)
		b.Write(k)
		b.WriteByte(':')
		v, err := json.Marshal(o.values[key])
		if err != nil {
			return nil, err
		}
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// readOrdered reads one value of JSON, its objects as ordered.
func readOrdered(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch tok := tok.(type) {
	case json.Delim:
		switch tok {
		case '{':
			o := &ordered{values: map[string]any{}}
			for dec.More() {
				keyTok, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, _ := keyTok.(string)
				value, err := readOrdered(dec)
				if err != nil {
					return nil, err
				}
				o.add(key, value)
			}
			_, err := dec.Token()
			return o, err
		case '[':
			items := []any{}
			for dec.More() {
				item, err := readOrdered(dec)
				if err != nil {
					return nil, err
				}
				items = append(items, item)
			}
			_, err := dec.Token()
			return items, err
		}
	}
	return tok, nil
}

// ValueOfData makes a value of data DataOf wrote, or another program did.
func ValueOfData(data []byte) (Value, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	decoded, err := readOrdered(dec)
	if err != nil {
		return nil, fmt.Errorf("cannot read data %s: %v", data, err)
	}
	return valueOfData(decoded)
}

func valueOfData(d any) (Value, error) {
	switch d := d.(type) {
	case nil:
		return nil, nil
	case bool:
		return d, nil
	case json.Number:
		text := string(d)
		if strings.ContainsAny(text, ".eE") {
			f, err := strconv.ParseFloat(text, 64)
			if err != nil {
				return nil, err
			}
			return f, nil
		}
		n, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			return nil, err
		}
		if n < MinInt || n > MaxInt {
			return nil, fmt.Errorf("the whole number %d does not fit in an Int", n)
		}
		return n, nil
	case string:
		return d, nil
	case []any:
		a := &Array{Items: make([]Value, 0, len(d))}
		for _, item := range d {
			iv, err := valueOfData(item)
			if err != nil {
				return nil, err
			}
			a.Items = append(a.Items, iv)
		}
		return a, nil
	case *ordered:
		if b, ok := d.values["$bytes"].(string); ok && len(d.keys) == 1 {
			raw, err := base64.StdEncoding.DecodeString(b)
			if err != nil {
				return nil, fmt.Errorf("a text of bytes: %v", err)
			}
			return string(raw), nil
		}
		if f, ok := d.values["$float"]; ok {
			switch fmt.Sprint(f) {
			case "NaN":
				return math.NaN(), nil
			case "+Inf":
				return math.Inf(1), nil
			case "-Inf":
				return math.Inf(-1), nil
			}
			return nil, fmt.Errorf("a float %v", f)
		}
		if at, ok := d.values["$index"].(*ordered); ok {
			i := &Index{At: make(map[string]int32, len(at.keys))}
			for _, k := range at.keys {
				n, err := strconv.Atoi(fmt.Sprint(at.values[k]))
				if err != nil {
					return nil, err
				}
				key, err := keyIn(k)
				if err != nil {
					return nil, err
				}
				i.At[key] = int32(n)
			}
			return i, nil
		}
		if name, ok := d.values["$fn"].(string); ok {
			signature, _ := d.values["$signature"].(string)
			return &Func{Name: name, Signature: signature}, nil
		}
		typeName, _ := d.values["$type"].(string)
		variant, _ := d.values["$variant"].(bool)
		of, _ := d.values["$of"].(string)
		// In the order the compiler lays a struct out, by name: an object
		// made of data has the shape of one the program makes
		var fields []string
		for _, key := range d.keys {
			if !strings.HasPrefix(key, "$") {
				fields = append(fields, key)
			}
		}
		sort.Strings(fields)
		o := &Object{Type: typeName, Variant: variant, Of: of}
		for _, key := range fields {
			fv, err := valueOfData(d.values[key])
			if err != nil {
				return nil, err
			}
			o.Keys = append(o.Keys, key)
			o.Values = append(o.Values, fv)
		}
		return o, nil
	}
	return nil, fmt.Errorf("cannot make a value of %v", d)
}

// GivenOf is what a step is given, as data: nil for an argument that is
// not (Step.Given).
func GivenOf(args []Value) [][]byte {
	given := make([][]byte, len(args))
	for i, a := range args {
		if data, err := DataOf(a); err == nil {
			given[i] = data
		}
	}
	return given
}

// bytesKey marks a key written in base64: a key of an index whose bytes
// are not UTF-8, which JSON would change, or one that starts so itself.
const bytesKey = "$bytes:"

// keyOut is a key of an index as JSON holds it.
func keyOut(k string) string {
	if !utf8.ValidString(k) || strings.HasPrefix(k, bytesKey) {
		return bytesKey + base64.StdEncoding.EncodeToString([]byte(k))
	}
	return k
}

// keyIn is a key of an index as keyOut wrote it.
func keyIn(k string) (string, error) {
	rest, ok := strings.CutPrefix(k, bytesKey)
	if !ok {
		return k, nil
	}
	raw, err := base64.StdEncoding.DecodeString(rest)
	if err != nil {
		return "", fmt.Errorf("a key of bytes %q: %v", k, err)
	}
	return string(raw), nil
}
