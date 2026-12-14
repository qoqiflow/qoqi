package flowd

import (
	"encoding/json"
	"testing"
)

func TestBoundarySkipsRemovedKeys(t *testing.T) {
	b := Boundary{Schema: &Schema{Steps: []*StepInfo{{Name: "send", Params: []*Field{{Name: "d", Type: &Type{Kind: "dict", Elem: &Type{Kind: "int"}}}}}}}}
	data, err := b.Args("send", json.RawMessage(`{"d":{"$type":"std.dict.Dict","keys":["b","a","c"],"values":[2,1,3],"count":2,"index":null,"dead":[false,true,false],"removed":1}}`))
	if err != nil || string(data) != `{"d":{"b":2,"c":3}}` {
		t.Fatalf("sent %s error=%v", data, err)
	}
}

func TestUnionChecksEveryValue(t *testing.T) {
	u := &Type{Kind: "union", Text: "Int | String", Of: []*Type{{Kind: "int"}, {Kind: "string"}}}
	s := &Schema{Flows: []*FlowInfo{{Name: "Choice", Fields: []*Field{{Name: "value", Type: u}}}}}
	for _, v := range []string{`"yes"`, "3"} {
		if _, err := s.Conform("Choice", []byte(`{"value":`+v+`}`)); err != nil {
			t.Fatal(err)
		}
	}
	for _, v := range []string{"true", "null", "3.5", "[]", "{}"} {
		if _, err := s.Conform("Choice", []byte(`{"value":`+v+`}`)); err == nil {
			t.Errorf("accepted %s", v)
		}
	}
}

func TestOverflowEndsStreamForResync(t *testing.T) {
	h := newHub()
	stream := h.subscribe()
	for i := 0; i <= cap(stream); i++ {
		h.send(Event{Kind: "instance"})
	}
	for range cap(stream) {
		<-stream
	}
	select {
	case _, ok := <-stream:
		if ok {
			t.Fatal("still receiving")
		}
	default:
		t.Fatal("stream left open after lost update")
	}
	h.unsubscribe(stream)
}
