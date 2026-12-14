package natives

import "fmt"

// Engines belongs to one application. Calls may overlap while other
// Qoqi tasks run. None of them may call back into the application's VM.
type Engines interface {
	Open(address string, workers int64, upgrade, remote bool, token string) (int64, error)
	Call(handle int64, operation, id, target string, value Value, key string, timeout int64) (Value, error)
}

func engineNative(name string, count int, call func(Engines, []Value) (Value, error)) Native {
	return Native{name, count, func(c *Context, args []Value) (Value, error) {
		e := c.Engines
		var value Value
		var failure error
		if e == nil || c.FlowHost != nil || c.Step.Key != "" {
			failure = fmt.Errorf("flow engines are available in an application started with qoqi run")
		} else if err := c.blocking(func() { value, failure = call(e, args) }); err != nil {
			return nil, err
		}
		variant := "Ok"
		if failure != nil {
			variant = "Err"
			value = failure.Error()
		}
		return &Object{Type: "std.result.Result." + variant, Variant: true, Keys: []string{"0"}, Values: []Value{value}}, nil
	}}
}

func init() {
	register("std.flow",
		engineNative("engineOpen", 5, func(e Engines, a []Value) (Value, error) {
			address, ok := a[0].(string)
			workers, w := a[1].(int64)
			upgrade, u := a[2].(bool)
			remote, r := a[3].(bool)
			token, t := a[4].(string)
			if !ok || !w || !u || !r || !t {
				return nil, fmt.Errorf("invalid engine options")
			}
			return e.Open(address, workers, upgrade, remote, token)
		}),
		engineNative("engineCall", 7, func(e Engines, a []Value) (Value, error) {
			handle, h := a[0].(int64)
			op, o := a[1].(string)
			id, i := a[2].(string)
			target, t := a[3].(string)
			key, k := a[5].(string)
			timeout, m := a[6].(int64)
			if !h || !o || !i || !t || !k || !m {
				return nil, fmt.Errorf("invalid engine arguments")
			}
			return e.Call(handle, op, id, target, a[4], key, timeout)
		}))
}
