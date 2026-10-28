package wasmgen

// What a call can do to the program besides returning, which decides what
// the code after it checks (see gen.go).
type class int

const (
	cPure    class = iota // returns, always
	cThrow                // may fail: the program unwinds, never to come back
	cSuspend              // may also collect, wait or yield: the program unwinds to come back
)

// An intrinsic is a function of the runtime the generated code calls.
// Its parameters and result, one letter each: l an i64 (a value), i an
// i32.
type intrinsic struct {
	params string
	result string // "", "l" or "i"
	class  class
}

var intrinsics = map[string]intrinsic{
	"rt_add":     {"ll", "l", cSuspend}, // joins texts
	"rt_sub":     {"ll", "l", cThrow},
	"rt_mul":     {"ll", "l", cThrow},
	"rt_div":     {"ll", "l", cThrow},
	"rt_mod":     {"ll", "l", cThrow},
	"rt_neg":     {"l", "l", cThrow},
	"rt_not":     {"l", "l", cThrow},
	"rt_bits":    {"lli", "l", cThrow},
	"rt_compare": {"lli", "l", cThrow},
	"rt_equal":   {"ll", "l", cThrow},

	"rt_equal_begin":   {"", "", cPure},
	"rt_equal_end":     {"", "", cPure},
	"rt_equal_need_a":  {"", "l", cPure},
	"rt_equal_need_b":  {"", "l", cPure},
	"rt_equal_need_fn": {"", "l", cPure},
	"rt_equal_provide": {"lll", "", cPure},

	"rt_format":          {"li", "l", cSuspend},
	"rt_format_begin":    {"", "", cPure},
	"rt_format_end":      {"", "", cPure},
	"rt_format_need_obj": {"", "l", cPure},
	"rt_format_need_fn":  {"", "l", cPure},
	"rt_format_provide":  {"ll", "", cPure},

	"rt_get_index":    {"ll", "l", cSuspend}, // a character is a new text
	"rt_set_index":    {"lll", "l", cThrow},
	"rt_len":          {"l", "l", cThrow},
	"rt_push":         {"ll", "l", cSuspend},
	"rt_push_fn":      {"ll", "l", cSuspend},
	"rt_get_field":    {"ll", "l", cThrow},
	"rt_set_field":    {"lll", "l", cSuspend},
	"rt_get_field_ic": {"lli", "l", cThrow},
	"rt_set_field_ic": {"llli", "l", cSuspend},
	"rt_init_field":   {"lll", "", cPure},
	"rt_get_method":   {"ll", "l", cThrow},
	"rt_is_type":      {"ll", "l", cPure},
	"rt_is":           {"ll", "l", cPure},
	"rt_is_name":      {"lli", "l", cPure},
	"rt_slice":        {"lllll", "l", cSuspend},

	"rt_new_object": {"ili", "l", cSuspend},
	"rt_new_array":  {"i", "l", cSuspend},
	"rt_new_func":   {"iili", "l", cSuspend},
	"rt_new_cell":   {"l", "l", cSuspend},
	"rt_func_value": {"i", "l", cPure},
	"rt_callee":     {"li", "i", cThrow},

	"rt_once_made": {"i", "i", cPure},
	"rt_once_get":  {"i", "l", cPure},
	"rt_once_set":  {"ili", "l", cPure},

	"rt_overflow": {"", "l", cThrow},
	"rt_div_zero": {"", "l", cThrow},
	"rt_rethrow":  {"", "l", cThrow},
	"rt_trace":    {"i", "", cPure},
	"rt_catch":    {"i", "", cPure},

	"rt_arr_cut_last":    {"l", "l", cThrow},
	"rt_arr_cut_at":      {"ll", "l", cThrow},
	"rt_arr_put_at":      {"lll", "l", cSuspend},
	"rt_arr_cut_all":     {"l", "l", cThrow},
	"rt_dict_find":       {"lll", "l", cThrow},
	"rt_dict_indexed":    {"l", "l", cSuspend},
	"rt_dict_index_put":  {"lll", "l", cSuspend},
	"rt_dict_index_drop": {"ll", "l", cThrow},
	"rt_protect_ok":      {"l", "", cPure},
	"rt_protect_failed":  {"", "", cPure},
	"rt_outcome":         {"", "l", cPure},

	"rt_frame_push": {"i", "i", cPure},
	"rt_frame_pop":  {"i", "i", cPure},
}

// Natives the runtime does itself: they change what they are given.
var nativeIntrinsics = map[string]string{
	"std.arrays.cutLast": "rt_arr_cut_last",
	"std.arrays.cutAt":   "rt_arr_cut_at",
	"std.arrays.putAt":   "rt_arr_put_at",
	"std.arrays.cutAll":  "rt_arr_cut_all",
	"std.dict.find":      "rt_dict_find",
	"std.dict.indexed":   "rt_dict_indexed",
	"std.dict.indexPut":  "rt_dict_index_put",
	"std.dict.indexDrop": "rt_dict_index_drop",
	"std.result.outcome": "rt_outcome",
}

// Host functions whose class is not a native's: what they can do.
var hostClasses = map[string]class{
	"std.result.callers":  cSuspend, // the program unwinds to see its calls
	"std.task.yield":      cSuspend, // a task gives the turn by unwinding
	"std.task.suspend":    cSuspend,
	"std.task.suspendFor": cSuspend,
	"print":               cThrow,
	"print_line":          cThrow,
	"panic":               cThrow,
	"__cast":              cThrow,
	"__is":                cThrow,
}

// A native copies its result into the heap with the collector held off,
// so it never suspends the program; it can fail.
func hostClass(name string) class {
	if c, ok := hostClasses[name]; ok {
		return c
	}
	return cThrow
}

// The operations done in the generated code when they can be, and the
// function of the runtime that does them otherwise.
var fastOps = map[string]string{
	"get_index":  "rt_get_index",
	"set_index":  "rt_set_index",
	"len":        "rt_len",
	"push":       "rt_push",
	"get_field":  "rt_get_field_ic",
	"set_field":  "rt_set_field_ic",
	"is_name":    "rt_is_name",
	"get_method": "rt_get_method",
}
