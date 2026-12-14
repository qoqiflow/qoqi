package wasmgen

import (
	"fmt"

	"github.com/qoqiflow/qoqi/internal/ir"
)

// Helpers the generated code calls: functions of the program written here
// rather than in Qoqi, because they call the program back. The runtime
// writes a value as a text, or compares two, until it meets a value whose
// type says how (Show, Equal); it stops there and says which, the helper
// calls the method and hands its answer over, and the runtime starts
// again. A method may fail, so the helper ends what it began on the way
// out (a defer, in the IR's terms).

const (
	helperShow = "$show" // v as print writes it

	// The host function the protect helper tells a failure to (see
	// protectHelper)
	hostProtectFailed = "$protect_failed"
	helperText        = "$text"    // v as toString and "${v}" write it
	helperEq          = "$equal"   // a == b
	helperProtect     = "$protect" // std.result.protect: run f, keeping a failure
	HelperCall0       = "$call0"   // f(): what a task runs, called by the host
)

// MaxHostCall is how many arguments a function value the host calls
// takes at most (HelperCall).
const MaxHostCall = 8

// HelperCall is the helper that calls a function value with n arguments,
// for the host: f(a1, ..., an).
func HelperCall(n int) string { return fmt.Sprintf("$call%d", n) }

func (g *gen) helpers() []*lfn {
	hs := []*lfn{
		g.formatHelper(helperShow, 0),
		g.formatHelper(helperText, 1),
		g.equalHelper(),
		g.protectHelper(),
		g.call0Helper(),
	}
	for n := 1; n <= MaxHostCall; n++ {
		hs = append(hs, g.callHelper(n))
	}
	return hs
}

func newHelper(name string, params int) *lfn {
	f := &lfn{name: name, types: map[int]string{}, captured: map[int]bool{}, byID: map[int]*block{}}
	for i := 0; i < params; i++ {
		f.params = append(f.params, f.reg())
	}
	return f
}

// A step called through a function value asks the flow runtime exactly
// like a direct call. Outside a flow or inside a step, stepCall falls
// through to the original body.
func (g *gen) stepHelper(fn *ir.Function) *lfn {
	f := newHelper("$step "+fn.Name, len(fn.Params))
	l := lowerer{g: g, out: f, cur: f.newBlock()}
	args := make([]arg, len(f.params))
	for i, p := range f.params {
		args[i] = r(p)
	}
	result := f.reg()
	l.stepCall(fn, result, args)
	l.emit(&inst{k: kRet, args: []arg{r(result)}})
	return f
}

// b0: format_begin(); try b4, b1
// b1: s = format(v, asText); brzero s, b2, b3
// b2: o = need_obj(); f = need_fn(); t = f(o); provide(o, t); jmp b1
// b3: endtry; format_end(); ret s
// b4: format_end(); rethrow
func (g *gen) formatHelper(name string, asText int) *lfn {
	f := newHelper(name, 1)
	val := f.params[0]
	b0, b1, b2, b3, b4 := f.newBlock(), f.newBlock(), f.newBlock(), f.newBlock(), f.newBlock()
	s, o, fn, t := f.reg(), f.reg(), f.reg(), f.reg()

	b0.insts = []*inst{
		{k: kRT, name: "rt_format_begin"},
		{k: kTry, t1: b4.id, t2: b1.id},
	}
	b1.insts = []*inst{
		{k: kRT, dest: s, name: "rt_format", args: []arg{r(val), raw(asText)}},
		{k: kBrZero, args: []arg{r(s)}, t1: b2.id, t2: b3.id},
	}
	b2.insts = []*inst{
		{k: kRT, dest: o, name: "rt_format_need_obj"},
		{k: kRT, dest: fn, name: "rt_format_need_fn"},
		{k: kDyn, dest: t, args: []arg{r(fn), r(o)}},
		{k: kRT, name: "rt_format_provide", args: []arg{r(o), r(t)}},
		{k: kJmp, t1: b1.id},
	}
	b3.insts = []*inst{
		{k: kEndTry},
		{k: kRT, name: "rt_format_end"},
		{k: kRet, args: []arg{r(s)}},
	}
	b4.insts = []*inst{
		{k: kRT, name: "rt_format_end"},
		{k: kRT, name: "rt_rethrow"},
		{k: kRet},
	}
	return f
}

// b0: equal_begin(); try b4, b1
// b1: e = equal(a, b); brzero e, b2, b3
// b2: x = need_a(); y = need_b(); f = need_fn(); q = f(x, y); provide(x, y, q); jmp b1
// b3: endtry; equal_end(); ret e
// b4: equal_end(); rethrow
func (g *gen) equalHelper() *lfn {
	f := newHelper(helperEq, 2)
	a, b := f.params[0], f.params[1]
	b0, b1, b2, b3, b4 := f.newBlock(), f.newBlock(), f.newBlock(), f.newBlock(), f.newBlock()
	e, x, y, fn, q := f.reg(), f.reg(), f.reg(), f.reg(), f.reg()

	b0.insts = []*inst{
		{k: kRT, name: "rt_equal_begin"},
		{k: kTry, t1: b4.id, t2: b1.id},
	}
	b1.insts = []*inst{
		{k: kRT, dest: e, name: "rt_equal", args: []arg{r(a), r(b)}},
		{k: kBrZero, args: []arg{r(e)}, t1: b2.id, t2: b3.id},
	}
	b2.insts = []*inst{
		{k: kRT, dest: x, name: "rt_equal_need_a"},
		{k: kRT, dest: y, name: "rt_equal_need_b"},
		{k: kRT, dest: fn, name: "rt_equal_need_fn"},
		{k: kDyn, dest: q, args: []arg{r(fn), r(x), r(y)}},
		{k: kRT, name: "rt_equal_provide", args: []arg{r(x), r(y), r(q)}},
		{k: kJmp, t1: b1.id},
	}
	b3.insts = []*inst{
		{k: kEndTry},
		{k: kRT, name: "rt_equal_end"},
		{k: kRet, args: []arg{r(e)}},
	}
	b4.insts = []*inst{
		{k: kRT, name: "rt_equal_end"},
		{k: kRT, name: "rt_rethrow"},
		{k: kRet},
	}
	return f
}

// protect runs a function, and says whether it completed: what it gave is
// kept for std.result.outcome, how it failed for std.result.failure. A
// program asking to end is not a failure: nothing catches it.
//
//	b0: try b2, b1
//	b1: x = f(); protect_ok(x); endtry; ret true
//	b2: host.$protect_failed(); ret false
//
// The host has the program unwind there to see the calls in progress: a
// failure's trace goes on past where attempt took it.
func (g *gen) protectHelper() *lfn {
	f := newHelper(helperProtect, 1)
	fn := f.params[0]
	b0, b1, b2 := f.newBlock(), f.newBlock(), f.newBlock()
	x := f.reg()
	b0.insts = []*inst{{k: kTry, t1: b2.id, t2: b1.id}}
	b1.insts = []*inst{
		{k: kDyn, dest: x, args: []arg{r(fn)}},
		{k: kRT, name: "rt_protect_ok", args: []arg{r(x)}},
		{k: kEndTry},
		{k: kRet, args: []arg{v(valueTrue)}},
	}
	b2.insts = []*inst{
		{k: kHost, name: hostProtectFailed},
		{k: kRet, args: []arg{v(valueFalse)}},
	}
	return f
}

// call0 calls a function value without arguments: where a task starts.
func (g *gen) call0Helper() *lfn {
	f := newHelper(HelperCall0, 1)
	b := f.newBlock()
	x := f.reg()
	b.insts = []*inst{
		{k: kDyn, dest: x, args: []arg{r(f.params[0])}},
		{k: kRet, args: []arg{r(x)}},
	}
	return f
}

// callHelper calls a function value with n arguments: what the host calls
// a value of the program with (wasmrt.Host.Call).
func (g *gen) callHelper(n int) *lfn {
	f := newHelper(HelperCall(n), 1+n)
	b := f.newBlock()
	x := f.reg()
	args := make([]arg, 0, 1+n)
	for _, p := range f.params {
		args = append(args, r(p))
	}
	b.insts = []*inst{
		{k: kDyn, dest: x, args: args},
		{k: kRet, args: []arg{r(x)}},
	}
	return f
}
