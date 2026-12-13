// What the instructions of the IR do, for the cases the
// generated code does not do itself: it adds two Ints, and calls rt_add
// for anything else.
#include "rt.h"

Value concat(String *a, String *b);
void rt_inhibit(u32 on);
IMPORT(host, fmod) double host_fmod(double x, double y);
u32 string_offset(String *s, u32 i);

static void put_debug(Text *t, Value v);

// A message of the VM about operands of the wrong kind:
// "SUB requires numeric operands, got: Int(1) - Bool(true)"
static Value arith_error(const char *name, const char *symbol, Value a, Value b) {
	Text t;
	text_init(&t);
	text_str(&t, name);
	text_str(&t, " requires numeric operands, got: ");
	put_debug(&t, a);
	text_str(&t, " ");
	text_str(&t, symbol);
	text_str(&t, " ");
	put_debug(&t, b);
	text_put(&t, "", 1);
	Value r = fail(K_OTHER, (const char *)t.data);
	text_free(&t);
	return r;
}

// Value.String of the VM, for its messages
static void put_debug(Text *t, Value v) {
	if (is_number(v)) {
		text_str(t, "Number(");
		text_float(t, float_of(v));
		text_str(t, ")");
	} else if (is_int(v)) {
		text_str(t, "Int(");
		text_int(t, int_of(v));
		text_str(t, ")");
	} else if (is_bool(v)) {
		text_str(t, v == V_TRUE ? "Bool(true)" : "Bool(false)");
	} else if (is_null(v)) {
		text_str(t, "Null");
	} else {
		String *s = string_of(v);
		if (s) {
			text_str(t, "String(");
			text_put(t, s->data, s->len);
			text_str(t, ")");
		} else {
			text_str(t, "HeapPtr");
		}
	}
}

static int numbers(Value a, Value b, double *x, double *y) {
	if (is_number(a) && is_number(b)) {
		*x = float_of(a);
		*y = float_of(b);
		return 1;
	}
	if (is_number(a) && is_int(b)) {
		*x = float_of(a);
		*y = (double)int_of(b);
		return 1;
	}
	if (is_int(a) && is_number(b)) {
		*x = (double)int_of(a);
		*y = float_of(b);
		return 1;
	}
	return 0;
}

static Value int_result(i64 n) {
	if (n < MIN_INT || n > MAX_INT) {
		return fail(K_ARITH, "integer overflow");
	}
	return mk_int(n);
}

EXPORT(rt_add) Value rt_add(Value a, Value b) {
	double x, y;
	if (is_int(a) && is_int(b)) {
		return int_result(int_of(a) + int_of(b));
	}
	if (numbers(a, b, &x, &y)) {
		return mk_float(x + y);
	}
	if (!is_text(a)) {
		return arith_error("ADD", "+", a, b);
	}
	if (!is_text(b)) {
		return failf(K_OTHER, "ADD cannot concatenate String and %T", b);
	}
	return join_texts(a, b);
}

EXPORT(rt_sub) Value rt_sub(Value a, Value b) {
	double x, y;
	if (is_int(a) && is_int(b)) {
		return int_result(int_of(a) - int_of(b));
	}
	if (numbers(a, b, &x, &y)) {
		return mk_float(x - y);
	}
	return arith_error("SUB", "-", a, b);
}

EXPORT(rt_mul) Value rt_mul(Value a, Value b) {
	double x, y;
	if (is_int(a) && is_int(b)) {
		i64 n = int_of(a), m = int_of(b);
		u64 un = n < 0 ? (u64)(-n) : (u64)n, um = m < 0 ? (u64)(-m) : (u64)m;
		if (un && um > (1ULL << 47) / un) {
			return fail(K_ARITH, "integer overflow");
		}
		return int_result(n * m);
	}
	if (numbers(a, b, &x, &y)) {
		return mk_float(x * y);
	}
	return arith_error("MUL", "*", a, b);
}

EXPORT(rt_div) Value rt_div(Value a, Value b) {
	double x, y;
	if (is_int(a) && is_int(b)) {
		if (int_of(b) == 0) {
			return fail(K_ARITH, "division by zero");
		}
		return int_result(int_of(a) / int_of(b));
	}
	if (numbers(a, b, &x, &y)) {
		return mk_float(x / y);
	}
	return arith_error("DIV", "/", a, b);
}

// math.Mod, from the host: exact, which x - trunc(x/y)*y is not
static double fmod_(double x, double y) { return host_fmod(x, y); }

EXPORT(rt_mod) Value rt_mod(Value a, Value b) {
	double x, y;
	if (is_int(a) && is_int(b)) {
		if (int_of(b) == 0) {
			return fail(K_ARITH, "division by zero");
		}
		return mk_int(int_of(a) % int_of(b));
	}
	if (numbers(a, b, &x, &y)) {
		return mk_float(fmod_(x, y));
	}
	return arith_error("MOD", "%", a, b);
}

EXPORT(rt_neg) Value rt_neg(Value a) {
	if (is_int(a)) {
		return int_result(-int_of(a));
	}
	if (is_number(a)) {
		return mk_float(-float_of(a));
	}
	Text t;
	text_init(&t);
	text_str(&t, "NEG requires numeric operand, got: ");
	put_debug(&t, a);
	text_put(&t, "", 1);
	Value r = fail(K_OTHER, (const char *)t.data);
	text_free(&t);
	return r;
}

EXPORT(rt_not) Value rt_not(Value a) {
	if (!is_bool(a)) {
		Text t;
		text_init(&t);
		text_str(&t, "NOT requires boolean operand, got: ");
		put_debug(&t, a);
		text_put(&t, "", 1);
		Value r = fail(K_OTHER, (const char *)t.data);
		text_free(&t);
		return r;
	}
	return mk_bool(a != V_TRUE);
}

static Value bit_error(const char *name, const char *symbol, Value a, Value b) {
	Text t;
	text_init(&t);
	text_str(&t, name);
	text_str(&t, " requires integer operands, got: ");
	put_debug(&t, a);
	text_str(&t, " ");
	text_str(&t, symbol);
	text_str(&t, " ");
	put_debug(&t, b);
	text_put(&t, "", 1);
	Value r = fail(K_OTHER, (const char *)t.data);
	text_free(&t);
	return r;
}

// op: 0 &, 1 |, 2 ^, 3 <<, 4 >>
EXPORT(rt_bits) Value rt_bits(Value a, Value b, u32 op) {
	static const char *names[] = {"BAND", "BOR", "BXOR", "SHL", "SHR"};
	static const char *symbols[] = {"&", "|", "^", "<<", ">>"};
	if (!is_int(a) || !is_int(b)) {
		return bit_error(names[op], symbols[op], a, b);
	}
	i64 n = int_of(a), m = int_of(b);
	switch (op) {
	case 0:
		return mk_int(n & m);
	case 1:
		return mk_int(n | m);
	case 2:
		return mk_int(n ^ m);
	case 4:
		if (m < 0) {
			return fail(K_OTHER, "SHR shift count must be non-negative");
		}
		return mk_int(n >> (m > 63 ? 63 : m));
	}
	if (m < 0) {
		return fail(K_OTHER, "SHL shift count must be non-negative");
	}
	if (n == 0) {
		return a;
	}
	if (m >= 48) {
		return fail(K_ARITH, "integer overflow");
	}
	i64 shifted = n << m;
	if ((shifted >> m) != n) {
		return fail(K_ARITH, "integer overflow");
	}
	return int_result(shifted);
}

// ---- Comparisons ----

// op: 0 <, 1 <=, 2 >, 3 >=
EXPORT(rt_compare) Value rt_compare(Value a, Value b, u32 op) {
	static const char *names[] = {"LT", "LE", "GT", "GE"};
	static const char *symbols[] = {"<", "<=", ">", ">="};
	double x, y;
	if (is_int(a) && is_int(b)) {
		i64 n = int_of(a), m = int_of(b);
		return mk_bool(op == 0 ? n < m : op == 1 ? n <= m : op == 2 ? n > m : n >= m);
	}
	if (numbers(a, b, &x, &y)) {
		return mk_bool(op == 0 ? x < y : op == 1 ? x <= y : op == 2 ? x > y : x >= y);
	}
	String *sa = string_of(a), *sb = string_of(b);
	if (sa && sb) {
		int c = string_cmp(sa, sb);
		return mk_bool(op == 0 ? c < 0 : op == 1 ? c <= 0 : op == 2 ? c > 0 : c >= 0);
	}
	return arith_error(names[op], symbols[op], a, b);
}

// ---- Arrays, texts, objects ----

static Value bounds(i64 index, u32 length) {
	return failf(K_BOUNDS, "index out of bounds: %d (length %u)", index, length);
}

static String *chars[128];

EXPORT(rt_init_chars) void rt_init_chars(void) {
	for (u32 i = 0; i < 128; i++) {
		u8 c = (u8)i;
		chars[i] = new_string(&c, 1);
		chars[i]->runes = 1;
		chars[i]->h.flags |= F_PERM;
	}
}

static Value array_error(const char *op, Value v) {
	return failf(K_OTHER, "%s requires array, got %T", op, v);
}

static Value object_error(const char *op, Value v) {
	return failf(K_OTHER, "%s requires object, got %T", op, v);
}

static Value char_at(String *s, u32 i) {
	u32 at = string_offset(s, i), end = at + 1;
	while (end < s->len && (s->data[end] & 0xC0) == 0x80) {
		end++;
	}
	if (end - at == 1 && s->data[at] < 128) {
		return mk_ptr(chars[s->data[at]]);
	}
	if (!gc_room(sizeof(String) + end - at)) {
		return signal_gc();
	}
	String *c = new_string(s->data + at, end - at);
	c->runes = 1;
	return mk_ptr(c);
}

EXPORT(rt_get_index) Value rt_get_index(Value target, Value index) {
	if (!is_int(index)) {
		return fail(K_OTHER, "GETINDEX requires integer index");
	}
	i64 i = int_of(index);
	Array *a = array_of(target);
	if (a) {
		if (i < 0 || i >= a->len) {
			return bounds(i, a->len);
		}
		return a->buf->items[i];
	}
	String *s = string_of(target);
	if (!s) {
		return array_error("GETINDEX", target);
	}
	u32 n = string_runes(s);
	if (i < 0 || i >= n) {
		return bounds(i, n);
	}
	return char_at(s, (u32)i);
}

static const char *FROZEN = "cannot change what a constant holds: it is the same value wherever the constant is used. Change a copy (arrays.copy, or a new struct)";

EXPORT(rt_set_index) Value rt_set_index(Value target, Value index, Value v) {
	if (!is_int(index)) {
		return fail(K_OTHER, "SETELEM requires integer index");
	}
	Array *a = array_of(target);
	if (!a) {
		return array_error("SETELEM", target);
	}
	i64 i = int_of(index);
	if (i < 0 || i >= a->len) {
		return bounds(i, a->len);
	}
	if (a->h.flags & F_FROZEN) {
		return fail(K_OTHER, FROZEN);
	}
	a->buf->items[i] = v;
	return V_NULL;
}

EXPORT(rt_len) Value rt_len(Value target) {
	if (is_heap(target)) {
		Hdr *h = ptr_of(target);
		if (h->type == T_ARRAY) {
			return mk_int(((Array *)h)->len);
		}
		if (h->type == T_STRING || h->type == T_ROPE) {
			return mk_int(string_runes(string_of(target)));
		}
	}
	return array_error("ARRLEN", target);
}

EXPORT(rt_push) Value rt_push(Value target, Value v) {
	Array *a = array_of(target);
	if (!a) {
		return array_error("ARRPUSH", target);
	}
	if (a->h.flags & F_FROZEN) {
		return fail(K_OTHER, FROZEN);
	}
	if (!array_push(a, v)) {
		return signal_gc();
	}
	return V_NULL;
}

// The builtin push: the same, said as a function would
EXPORT(rt_push_fn) Value rt_push_fn(Value target, Value v) {
	if (!array_of(target)) {
		return failf(K_OTHER, "push expects an array, got %T", target);
	}
	return rt_push(target, v);
}

EXPORT(rt_get_field) Value rt_get_field(Value target, Value name) {
	Object *o = object_of(target);
	if (!o) {
		return object_error("GETFIELD", target);
	}
	int found;
	return object_get(o, string_of(name), &found);
}

EXPORT(rt_set_field) Value rt_set_field(Value target, Value name, Value v) {
	Object *o = object_of(target);
	if (!o) {
		return object_error("SETFIELD", target);
	}
	if (o->h.flags & F_FROZEN) {
		return fail(K_OTHER, FROZEN);
	}
	if (!object_set(o, string_of(name), v)) {
		return signal_gc();
	}
	return V_NULL;
}

// A value of a struct made with its fields in order: setting them never
// asks for room, it was asked for when the object was made.
EXPORT(rt_init_field) void rt_init_field(Value target, Value name, Value v) {
	Object *o = object_of(target);
	String *key = string_of(name);
	// The commonest: the next field of a struct being made, whose shape
	// was made before by the same code
	if (o->len < o->cap) {
		for (Shape *c = o->shape->child; c; c = c->sibling) {
			if (c->keys[c->nkeys - 1] == key) {
				o->shape = c;
				o->slots->items[o->len++] = v;
				return;
			}
		}
	}
	i32 slot = shape_slot(o->shape, key);
	if (slot >= 0) {
		o->slots->items[slot] = v;
		return;
	}
	if (o->len == o->cap) {
		rt_inhibit(1);
		object_set(o, key, v);
		rt_inhibit(0);
		return;
	}
	o->shape = shape_with(o->shape, key);
	o->slots->items[o->len++] = v;
}

// `value is Type` for a struct or a variant: whether its shape is of that
// name.
EXPORT(rt_is_type) Value rt_is_type(Value v, Value name) {
	Object *o = object_of(v);
	String *n = string_of(name);
	if (!o || !o->shape->root->type || !n) {
		return V_FALSE;
	}
	return mk_bool(string_eq(o->shape->root->type, n));
}

// ---- Slices: items[1..3] ----

EXPORT(rt_slice) Value rt_slice(Value target, Value vfrom, Value vto, Value vinclusive, Value vby) {
	if (!is_int(vfrom) || !is_int(vto) || !is_bool(vinclusive) || !is_int(vby)) {
		return fail(K_OTHER, "__slice: invalid arguments");
	}
	i64 from = int_of(vfrom), to = int_of(vto), by = int_of(vby);
	if (by == 0) {
		return fail(K_OTHER, "a range cannot go by steps of 0");
	}
	Array *a = array_of(target);
	String *s = string_of(target);
	i64 length;
	if (a) {
		length = a->len;
	} else if (s) {
		length = string_runes(s);
	} else {
		return failf(K_OTHER, "__slice expects an array or a text, got %T", target);
	}
	i64 end = to;
	if (vinclusive == V_TRUE) {
		end += by > 0 ? 1 : -1;
	}
	// The positions, as slicePositions has them
	i64 first, step, count = 0;
	if (by > 0) {
		if (from < 0) {
			from += (-from + by - 1) / by * by;
		}
		if (end > length) {
			end = length;
		}
		first = from;
		step = by;
		if (from < end) {
			count = (end - from + by - 1) / by;
		}
	} else {
		step = -by;
		if (from > length - 1) {
			from -= (from - (length - 1) + step - 1) / step * step;
		}
		if (end < -1) {
			end = -1;
		}
		first = from;
		if (from > end) {
			count = (from - end + step - 1) / step;
		}
		step = -step;
	}
	if (s) {
		if (by == 1 && count > 0 && first == 0 && count == length) {
			return target;
		}
		// Bytes: at most four per character
		if (!gc_room(sizeof(String) + (u32)(count * 4))) {
			return signal_gc();
		}
		String *r = new_string(NULLPTR, (u32)(count * 4));
		u32 n = 0;
		for (i64 k = 0; k < count; k++) {
			u32 at = string_offset(s, (u32)(first + k * step)), e = at + 1;
			while (e < s->len && (s->data[e] & 0xC0) == 0x80) {
				e++;
			}
			memcpy(r->data + n, s->data + at, e - at);
			n += e - at;
		}
		r->len = n;
		r->runes = (i32)count;
		return mk_ptr(r);
	}
	if (!gc_room(sizeof(Array) + 8 + 8 * (u32)count)) {
		return signal_gc();
	}
	Array *r = gc_alloc(T_ARRAY, sizeof(Array));
	if (count) {
		r->buf = gc_alloc(T_BUF, 8 + 8 * (u32)count);
		r->cap = (u32)count;
		for (i64 k = 0; k < count; k++) {
			r->buf->items[k] = a->buf->items[first + k * step];
		}
		r->len = (u32)count;
	}
	return mk_ptr(r);
}

// ---- Calls of values ----

// The function a call of a value calls: its number in the table, having
// checked that it takes nargs arguments.
EXPORT(rt_callee) u32 rt_callee(Value fn, u32 nargs) {
	Func *f = func_of(fn);
	if (!f) {
		failf(K_OTHER, "CALL requires function object, got %T", fn);
		return 0;
	}
	if (f->arity != nargs) {
		failf(K_OTHER, "function %S expects %u arguments, got %u", f->name, f->arity, nargs);
		return 0;
	}
	return f->index;
}

EXPORT(rt_cell_get) Value rt_cell_get(Value cell) { return ((Cell *)ptr_of(cell))->value; }
EXPORT(rt_cell_set) void rt_cell_set(Value cell, Value v) { ((Cell *)ptr_of(cell))->value = v; }
EXPORT(rt_upvalue) Value rt_upvalue(Value fn, u32 i) { return ((Func *)ptr_of(fn))->ups[i]; }
EXPORT(rt_set_upvalue) void rt_set_upvalue(Value fn, u32 i, Value cell) { ((Func *)ptr_of(fn))->ups[i] = cell; }

// ---- Equality ----

static int values_equal(Value a, Value b) {
	if (is_number(a) && is_number(b)) {
		return float_of(a) == float_of(b);
	}
	if (a == b) {
		return 1;
	}
	if (is_number(a) && is_int(b)) {
		return float_of(a) == (double)int_of(b);
	}
	if (is_int(a) && is_number(b)) {
		return (double)int_of(a) == float_of(b);
	}
	String *sa = string_of(a), *sb = string_of(b);
	if (sa && sb) {
		return string_eq(sa, sb);
	}
	return 0;
}

static int holds_values(Value v) {
	if (!is_heap(v)) {
		return 0;
	}
	u8 t = ((Hdr *)ptr_of(v))->type;
	return t == T_ARRAY || t == T_OBJECT;
}

// Equal methods handed over, as shows are (see text.c)
#define MAX_EQUAL 1024
static Value eq_a[MAX_EQUAL], eq_b[MAX_EQUAL];
static u8 eq_r[MAX_EQUAL];
static u32 neq, eq_marks[64], neq_marks;
static Value eq_need_a, eq_need_b, eq_need_fn;

static String EQUAL_NAME = {{T_STRING, F_STATIC, 0, sizeof(String) + 8}, 7, 7, {"__equal"}};

EXPORT(rt_equal_begin) void rt_equal_begin(void) {
	if (neq_marks < 64) {
		eq_marks[neq_marks++] = neq;
	}
}
EXPORT(rt_equal_end) void rt_equal_end(void) {
	if (neq_marks) {
		neq = eq_marks[--neq_marks];
	}
}
EXPORT(rt_equal_need_a) Value rt_equal_need_a(void) { return eq_need_a; }
EXPORT(rt_equal_need_b) Value rt_equal_need_b(void) { return eq_need_b; }
EXPORT(rt_equal_need_fn) Value rt_equal_need_fn(void) { return eq_need_fn; }
EXPORT(rt_equal_provide) void rt_equal_provide(Value a, Value b, Value r) {
	if (neq < MAX_EQUAL) {
		eq_a[neq] = a;
		eq_b[neq] = b;
		eq_r[neq] = r == V_TRUE;
		neq++;
	}
}

void equal_roots(void (*mark)(Value)) {
	for (u32 i = 0; i < neq; i++) {
		mark(eq_a[i]);
		mark(eq_b[i]);
	}
	mark(eq_need_a);
	mark(eq_need_b);
	mark(eq_need_fn);
}

// rt_equal is ==: a Bool, or 0 when an Equal method must be called first
// (rt_equal_need_a).
// The pairs == has still to compare, in memory the collector leaves alone
static Text eq_todo;

static void todo_push(Value x, Value y) {
	Value pair[2] = {x, y};
	text_put(&eq_todo, pair, sizeof pair);
}

EXPORT(rt_equal) Value rt_equal(Value a, Value b) {
	if (a == b && !is_number(a)) {
		return V_TRUE;
	}
	if (!holds_values(a) || !holds_values(b)) {
		return mk_bool(values_equal(a, b));
	}
	// Pairs still to compare, as many as the values are deep, and those
	// seen (a structure may hold itself)
	eq_todo.len = 0;
	Value seen[256];
	u32 nseen = 0;
	todo_push(a, b);
	while (eq_todo.len) {
		eq_todo.len -= 16;
		Value *pair = (Value *)(eq_todo.data + eq_todo.len);
		Value x = pair[0], y = pair[1];
		if (x == y && !is_number(x)) {
			continue;
		}
		if (!holds_values(x) || !holds_values(y)) {
			if (!values_equal(x, y)) {
				return V_FALSE;
			}
			continue;
		}
		Hdr *hx = ptr_of(x), *hy = ptr_of(y);
		if (hx->type != hy->type) {
			return V_FALSE;
		}
		int was = 0;
		for (u32 i = 0; i + 1 < nseen; i += 2) {
			if (seen[i] == x && seen[i + 1] == y) {
				was = 1;
				break;
			}
		}
		if (was) {
			continue;
		}
		if (nseen + 2 <= 256) {
			seen[nseen++] = x;
			seen[nseen++] = y;
		}
		if (hx->type == T_ARRAY) {
			Array *xs = (Array *)hx, *ys = (Array *)hy;
			if (xs->len != ys->len) {
				return V_FALSE;
			}
			for (u32 i = xs->len; i-- > 0;) {
				todo_push(xs->buf->items[i], ys->buf->items[i]);
			}
			continue;
		}
		Object *va = (Object *)hx, *vb = (Object *)hy;
		Shape *ra = va->shape->root, *rb = vb->shape->root;
		if (ra->variant != rb->variant || !((ra->type == rb->type) || (ra->type && rb->type && string_eq(ra->type, rb->type)))) {
			return V_FALSE;
		}
		i32 m = ra->type ? method_of(ra, &EQUAL_NAME) : -1;
		if (m >= 0) {
			int known = 0;
			for (u32 i = neq; i-- > 0;) {
				if (eq_a[i] == x && eq_b[i] == y) {
					if (!eq_r[i]) {
						return V_FALSE;
					}
					known = 1;
					break;
				}
			}
			if (known) {
				continue;
			}
			eq_need_a = x;
			eq_need_b = y;
			eq_need_fn = method_value(m);
			return 0;
		}
		if (va->len != vb->len) {
			return V_FALSE;
		}
		for (u32 i = va->len; i-- > 0;) {
			Value other;
			if (va->shape == vb->shape) {
				other = vb->slots->items[i];
			} else {
				int found;
				other = object_get(vb, va->shape->keys[i], &found);
				if (!found) {
					return V_FALSE;
				}
			}
			todo_push(va->slots->items[i], other);
		}
	}
	return V_TRUE;
}

// ---- Fields, with the cache of the instruction (wasmgen: inline caches)
//
// A cache is two words in the statics: a shape, and the slot of the field
// in objects of that shape. The generated code reads the slot itself when
// the object has that shape; otherwise it calls here, which finds the
// field and notes where it was.

typedef struct {
	Shape *shape;
	u32 slot;
} Cache;

EXPORT(rt_get_field_ic) Value rt_get_field_ic(Value target, Value name, Cache *cache) {
	Object *o = object_of(target);
	if (!o) {
		return object_error("GETFIELD", target);
	}
	i32 slot = shape_slot(o->shape, string_of(name));
	if (slot < 0) {
		return V_NULL;
	}
	cache->shape = o->shape;
	cache->slot = (u32)slot;
	return o->slots->items[slot];
}

EXPORT(rt_set_field_ic) Value rt_set_field_ic(Value target, Value name, Value v, Cache *cache) {
	Value r = rt_set_field(target, name, v);
	if (MODE == M_RUN) {
		Object *o = object_of(target);
		i32 slot = shape_slot(o->shape, string_of(name));
		if (slot >= 0) {
			cache->shape = o->shape;
			cache->slot = (u32)slot;
		}
	}
	return r;
}
