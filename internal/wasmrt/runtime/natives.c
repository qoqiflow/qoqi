// The natives of the standard library that work on what they are given,
// in place, so cannot be run on a copy in the host: std.arrays, which
// shortens an array, and std.dict, whose index is an object of its own.
// (internal/vm/native_arrays.go, native_dict.go)
#include "rt.h"

static const char *FROZEN_ARRAY = "cannot change what a constant holds: it is the same value wherever the constant is used. Change a copy (arrays.copy, or a new struct)";

static Array *arg_array(const char *native, Value v, u32 n) {
	Array *a = array_of(v);
	if (!a) {
		failf(K_LIBRARY, "%s: argument %u must be an array, got %T", native, n, v);
	}
	return a;
}

static int writable(const char *native, Array *a) {
	if (a->h.flags & F_FROZEN) {
		failf(K_LIBRARY, "%s: %s", native, FROZEN_ARRAY);
		return 0;
	}
	return 1;
}

static void remove_at(Array *a, u32 at) {
	for (u32 i = at; i + 1 < a->len; i++) {
		a->buf->items[i] = a->buf->items[i + 1];
	}
	a->buf->items[a->len - 1] = V_NULL;
	a->len--;
}

EXPORT(rt_arr_cut_last) Value rt_arr_cut_last(Value v) {
	Array *a = arg_array("std.arrays.cutLast", v, 1);
	if (!a || !writable("std.arrays.cutLast", a)) {
		return 0;
	}
	if (a->len) {
		remove_at(a, a->len - 1);
	}
	return V_NULL;
}

EXPORT(rt_arr_cut_at) Value rt_arr_cut_at(Value v, Value index) {
	Array *a = arg_array("std.arrays.cutAt", v, 1);
	if (!a || !writable("std.arrays.cutAt", a)) {
		return 0;
	}
	if (!is_int(index)) {
		return failf(K_LIBRARY, "std.arrays.cutAt: argument 2 must be an Int, got %T", index);
	}
	i64 i = int_of(index);
	if (i >= 0 && i < a->len) {
		remove_at(a, (u32)i);
	}
	return V_NULL;
}

EXPORT(rt_arr_put_at) Value rt_arr_put_at(Value v, Value index, Value item) {
	Array *a = arg_array("std.arrays.putAt", v, 1);
	if (!a || !writable("std.arrays.putAt", a)) {
		return 0;
	}
	if (!is_int(index)) {
		return failf(K_LIBRARY, "std.arrays.putAt: argument 2 must be an Int, got %T", index);
	}
	i64 i = int_of(index);
	if (i < 0) {
		return V_NULL;
	}
	u32 at = i < a->len ? (u32)i : a->len;
	if (!array_push(a, V_NULL)) {
		return signal_gc();
	}
	for (u32 k = a->len - 1; k > at; k--) {
		a->buf->items[k] = a->buf->items[k - 1];
	}
	a->buf->items[at] = item;
	return V_NULL;
}

EXPORT(rt_arr_cut_all) Value rt_arr_cut_all(Value v) {
	Array *a = arg_array("std.arrays.cutAll", v, 1);
	if (!a || !writable("std.arrays.cutAll", a)) {
		return 0;
	}
	for (u32 i = 0; i < a->len; i++) {
		a->buf->items[i] = V_NULL;
	}
	a->len = 0;
	return V_NULL;
}

// ---- The index of a dictionary: where each key is ----
//
// An open table of (key, position) pairs. An empty pair has the word 0 as
// key, one whose key was dropped has false.

typedef struct {
	Hdr h;
	Buf *table;
	u32 count; // pairs in use, dropped ones included
	u32 cap;   // pairs the table has, a power of two
} Index;

static u32 hash(String *s) {
	u32 h = 2166136261u;
	for (u32 i = 0; i < s->len; i++) {
		h = (h ^ s->data[i]) * 16777619u;
	}
	return h;
}

static Index *index_of(Value v) {
	if (!is_heap(v)) {
		return NULLPTR;
	}
	Hdr *h = ptr_of(v);
	return h->type == T_INDEX ? (Index *)h : NULLPTR;
}

static String *arg_string(const char *native, Value v, u32 n) {
	String *s = string_of(v);
	if (!s) {
		failf(K_LIBRARY, "%s: argument %u must be a String, got %T", native, n, v);
	}
	return s;
}

// The pair a key is at, or where it would go.
static u32 slot(Index *ix, String *key) {
	u32 mask = ix->cap - 1, i = hash(key) & mask;
	i32 grave = -1;
	for (;;) {
		Value k = ix->table->items[2 * i];
		if (k == 0) {
			return grave >= 0 ? (u32)grave : i;
		}
		if (k == V_FALSE) {
			if (grave < 0) {
				grave = (i32)i;
			}
		} else if (string_eq(string_of(k), key)) {
			return i;
		}
		i = (i + 1) & mask;
	}
}

static int found(Index *ix, u32 i) {
	Value k = ix->table->items[2 * i];
	return k != 0 && k != V_FALSE;
}

static u32 room(u32 n) {
	u32 cap = 8;
	while (cap < n * 2) {
		cap *= 2;
	}
	return cap;
}

static void put(Index *ix, Value key, Value at) {
	u32 i = slot(ix, string_of(key));
	if (!found(ix, i)) {
		if (ix->table->items[2 * i] == 0) {
			ix->count++;
		}
		ix->table->items[2 * i] = key;
	}
	ix->table->items[2 * i + 1] = at;
}

static int grow(Index *ix) {
	if ((ix->count + 1) * 2 <= ix->cap) {
		return 1;
	}
	u32 cap = ix->cap * 2;
	if (!gc_room(8 + 16 * cap)) {
		return 0;
	}
	Buf *old = ix->table;
	u32 oldcap = ix->cap;
	ix->table = gc_alloc(T_BUF, 8 + 16 * cap);
	ix->cap = cap;
	ix->count = 0;
	for (u32 i = 0; i < oldcap; i++) {
		Value k = old->items[2 * i];
		if (k != 0 && k != V_FALSE) {
			put(ix, k, old->items[2 * i + 1]);
		}
	}
	return 1;
}

EXPORT(rt_dict_find) Value rt_dict_find(Value keys, Value index, Value key) {
	String *k = arg_string("std.dict.find", key, 3);
	if (!k) {
		return 0;
	}
	if (!is_null(index)) {
		Index *ix = index_of(index);
		if (!ix) {
			return failf(K_LIBRARY, "std.dict.find: argument 2 must be the index of a dictionary, got %T", index);
		}
		u32 i = slot(ix, k);
		return found(ix, i) ? ix->table->items[2 * i + 1] : mk_int(-1);
	}
	Array *a = arg_array("std.dict.find", keys, 1);
	if (!a) {
		return 0;
	}
	for (u32 i = 0; i < a->len; i++) {
		String *held = string_of(a->buf->items[i]);
		if (held && string_eq(held, k)) {
			return mk_int(i);
		}
	}
	return mk_int(-1);
}

EXPORT(rt_dict_indexed) Value rt_dict_indexed(Value keys) {
	Array *a = arg_array("std.dict.indexed", keys, 1);
	if (!a) {
		return 0;
	}
	u32 cap = room(a->len + 1);
	if (!gc_room(sizeof(Index) + 8 + 16 * cap)) {
		return signal_gc();
	}
	Index *ix = gc_alloc(T_INDEX, sizeof(Index));
	ix->table = gc_alloc(T_BUF, 8 + 16 * cap);
	ix->cap = cap;
	for (u32 i = 0; i < a->len; i++) {
		if (string_of(a->buf->items[i])) {
			put(ix, a->buf->items[i], mk_int(i));
		}
	}
	return mk_ptr(ix);
}

EXPORT(rt_dict_index_put) Value rt_dict_index_put(Value index, Value key, Value at) {
	Index *ix = index_of(index);
	if (!ix) {
		return failf(K_LIBRARY, "std.dict.indexPut: argument 1 must be the index of a dictionary, got %T", index);
	}
	if (!arg_string("std.dict.indexPut", key, 2)) {
		return 0;
	}
	if (!is_int(at)) {
		return failf(K_LIBRARY, "std.dict.indexPut: argument 3 must be an Int, got %T", at);
	}
	if (!grow(ix)) {
		return signal_gc();
	}
	put(ix, key, at);
	return V_NULL;
}

EXPORT(rt_dict_index_drop) Value rt_dict_index_drop(Value index, Value key) {
	Index *ix = index_of(index);
	if (!ix) {
		return failf(K_LIBRARY, "std.dict.indexDrop: argument 1 must be the index of a dictionary, got %T", index);
	}
	String *k = arg_string("std.dict.indexDrop", key, 2);
	if (!k) {
		return 0;
	}
	u32 i = slot(ix, k);
	if (found(ix, i)) {
		ix->table->items[2 * i] = V_FALSE;
		ix->table->items[2 * i + 1] = V_NULL;
	}
	return V_NULL;
}

// ---- std.result: attempt ----

static Value outcome;

EXPORT(rt_protect_ok) void rt_protect_ok(Value v) { outcome = v; }
EXPORT(rt_outcome) Value rt_outcome(void) {
	Value v = outcome;
	outcome = V_NULL;
	return v;
}

void natives_roots(void (*mark)(Value)) { mark(outcome); }
