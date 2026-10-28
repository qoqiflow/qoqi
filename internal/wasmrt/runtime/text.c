// Writing values as text: what print, toString and "${v}" give, as
// internal/vm/format.go writes them.
//
// A value of a type that implements Show is written by its show, a
// function of the program, which the runtime cannot call: only generated
// code calls the program, and the program may wait or collect inside it.
// So rt_format stops at the first such value it has no text for, and
// says which (rt_format_need); the generated code calls its show, hands
// the text over (rt_format_provide) and asks again.
#include "rt.h"

u32 cstrlen(const char *s) {
	u32 n = 0;
	while (s[n]) {
		n++;
	}
	return n;
}

// ---- A text being written, in memory the collector leaves alone ----

void text_init(Text *t) {
	t->data = NULLPTR;
	t->len = 0;
	t->cap = 0;
}

static void text_grow(Text *t, u32 n) {
	if (t->len + n <= t->cap) {
		return;
	}
	u32 cap = t->cap ? t->cap * 2 : 256;
	while (cap < t->len + n) {
		cap *= 2;
	}
	Buf *b = gc_alloc(T_BUF, 8 + cap);
	b->h.flags |= F_PERM;
	if (t->data) {
		memcpy(b->items, t->data, t->len);
		((Hdr *)t->data - 1)->flags &= ~F_PERM;
	}
	t->data = (u8 *)b->items;
	t->cap = cap;
}

void text_put(Text *t, const void *p, u32 n) {
	text_grow(t, n);
	memcpy(t->data + t->len, p, n);
	t->len += n;
}

void text_str(Text *t, const char *s) { text_put(t, s, cstrlen(s)); }

void text_int(Text *t, i64 n) {
	char digits[24];
	u32 i = 24;
	u64 m = n < 0 ? (u64)(-n) : (u64)n;
	do {
		digits[--i] = (char)('0' + m % 10);
		m /= 10;
	} while (m);
	if (n < 0) {
		digits[--i] = '-';
	}
	text_put(t, digits + i, 24 - i);
}

void text_float(Text *t, double f) {
	u8 buf[40];
	u32 n = host_format_float(f, buf);
	text_put(t, buf, n);
}

void text_free(Text *t) {
	if (t->data) {
		((Hdr *)t->data - 1)->flags &= ~F_PERM;
	}
	text_init(t);
}

static void text_quote(Text *t, String *s) {
	u32 need = host_quote(s->data, s->len, NULLPTR, 0);
	text_grow(t, need);
	host_quote(s->data, s->len, t->data + t->len, need);
	t->len += need;
}

// ---- The shows handed over ----

#define MAX_SHOWN 1024
static Value shown_obj[MAX_SHOWN], shown_text[MAX_SHOWN];
static u32 nshown;
static u32 marks[64], nmarks;
static Value need_obj, need_fn;

EXPORT(rt_format_begin) void rt_format_begin(void) {
	if (nmarks < 64) {
		marks[nmarks++] = nshown;
	}
}

EXPORT(rt_format_end) void rt_format_end(void) {
	if (nmarks) {
		nshown = marks[--nmarks];
	}
}

EXPORT(rt_format_need_obj) Value rt_format_need_obj(void) { return need_obj; }
EXPORT(rt_format_need_fn) Value rt_format_need_fn(void) { return need_fn; }

EXPORT(rt_format_provide) void rt_format_provide(Value obj, Value text) {
	if (nshown < MAX_SHOWN) {
		shown_obj[nshown] = obj;
		shown_text[nshown] = text;
		nshown++;
	}
}

void text_roots(void (*mark)(Value)) {
	for (u32 i = 0; i < nshown; i++) {
		mark(shown_obj[i]);
		mark(shown_text[i]);
	}
	mark(need_obj);
	mark(need_fn);
}

static String SHOWN_NAME = {{T_STRING, F_STATIC, 0, sizeof(String) + 8}, 7, 7, {"__shown"}};

// ---- Formatting ----

#define MAX_DEPTH 8
#define MAX_LENGTH (1 << 20)

typedef struct {
	Text t;
	i64 room;
	int stopped; // a show is needed
} Formatter;

static void format_value(Formatter *f, Value v, u32 depth);

static void format_nested(Formatter *f, Value v, u32 depth) {
	u32 start = f->t.len;
	String *s = string_of(v);
	if (s) {
		text_quote(&f->t, s);
	} else {
		format_value(f, v, depth);
	}
	f->room -= (i64)(f->t.len - start) + 2;
}

static int is_func(Value v) {
	return is_heap(v) && ((Hdr *)ptr_of(v))->type == T_FUNC;
}

// The keys of a struct, sorted as Go sorts strings: by bytes.
static void sort_keys(String **keys, u32 *order, u32 n) {
	for (u32 i = 0; i < n; i++) {
		order[i] = i;
	}
	for (u32 i = 1; i < n; i++) {
		u32 x = order[i], j = i;
		while (j > 0 && string_cmp(keys[order[j - 1]], keys[x]) > 0) {
			order[j] = order[j - 1];
			j--;
		}
		order[j] = x;
	}
}

static int shown(Formatter *f, Value v, Object *o) {
	i32 m = method_of(o->shape->root, &SHOWN_NAME);
	if (m < 0) {
		return 0;
	}
	for (u32 i = nshown; i-- > 0;) {
		if (shown_obj[i] == v) {
			String *s = string_of(shown_text[i]);
			if (s) {
				text_put(&f->t, s->data, s->len);
			}
			return 1;
		}
	}
	need_obj = v;
	need_fn = method_value(m);
	f->stopped = 1;
	return 1;
}

static void format_value(Formatter *f, Value v, u32 depth) {
	if (f->stopped) {
		return;
	}
	if (is_int(v)) {
		text_int(&f->t, int_of(v));
		return;
	}
	if (is_bool(v)) {
		text_str(&f->t, v == V_TRUE ? "true" : "false");
		return;
	}
	if (is_null(v)) {
		text_str(&f->t, "null");
		return;
	}
	if (is_number(v)) {
		text_float(&f->t, float_of(v));
		return;
	}
	Hdr *h = ptr_of(v);
	switch (h->type) {
	case T_STRING:
	case T_ROPE: {
		String *s = string_of(v);
		text_put(&f->t, s->data, s->len);
		return;
	}
	case T_ARRAY: {
		if (depth >= MAX_DEPTH) {
			text_str(&f->t, "[...]");
			return;
		}
		Array *a = (Array *)h;
		text_str(&f->t, "[");
		for (u32 i = 0; i < a->len; i++) {
			if (i) {
				text_str(&f->t, ", ");
			}
			if (f->room <= 0) {
				text_str(&f->t, "...");
				break;
			}
			format_nested(f, a->buf->items[i], depth + 1);
		}
		text_str(&f->t, "]");
		return;
	}
	case T_OBJECT: {
		if (depth >= MAX_DEPTH) {
			text_str(&f->t, "{...}");
			return;
		}
		Object *o = (Object *)h;
		if (shown(f, v, o)) {
			return;
		}
		Shape *s = o->shape;
		if (s->variant) {
			// As it is made, without the enum's name: Rect(3, 4)
			String *type = s->type;
			u32 dot = 0;
			for (u32 i = 0; i < type->len; i++) {
				if (type->data[i] == '.') {
					dot = i + 1;
				}
			}
			int tuple = type->len >= 7 && __builtin_memcmp(type->data, "__Tuple", 7) == 0;
			if (!tuple) {
				text_put(&f->t, type->data + dot, type->len - dot);
			}
			u32 n = 0;
			for (;; n++) {
				char key[12];
				u32 k = 12, m = n;
				do {
					key[--k] = (char)('0' + m % 10);
					m /= 10;
				} while (m);
				i32 slot = -1;
				for (u32 j = 0; j < s->nkeys; j++) {
					String *name = s->keys[j];
					if (name->len == 12 - k && __builtin_memcmp(name->data, key + k, 12 - k) == 0) {
						slot = (i32)j;
						break;
					}
				}
				if (slot < 0) {
					break;
				}
				text_str(&f->t, n ? ", " : "(");
				if (f->room <= 0) {
					text_str(&f->t, "...");
					n++;
					break;
				}
				format_nested(f, o->slots->items[slot], depth + 1);
			}
			if (n) {
				text_str(&f->t, ")");
			} else if (tuple) {
				text_put(&f->t, type->data + dot, type->len - dot);
			}
			return;
		}
		u32 order[s->nkeys ? s->nkeys : 1];
		sort_keys(s->keys, order, s->nkeys);
		text_str(&f->t, "{");
		int first = 1;
		for (u32 i = 0; i < s->nkeys; i++) {
			Value field = o->slots->items[order[i]];
			if (is_func(field)) {
				continue; // methods attached to a value are not data
			}
			if (!first) {
				text_str(&f->t, ", ");
			}
			first = 0;
			if (f->room <= 0) {
				text_str(&f->t, "...");
				break;
			}
			String *key = s->keys[order[i]];
			text_put(&f->t, key->data, key->len);
			text_str(&f->t, ": ");
			format_nested(f, field, depth + 1);
		}
		text_str(&f->t, "}");
		return;
	}
	case T_FUNC: {
		Func *fn = (Func *)h;
		text_str(&f->t, "<fn ");
		if (fn->name) {
			text_put(&f->t, fn->name->data, fn->name->len);
		}
		text_str(&f->t, ">");
		return;
	}
	case T_INDEX:
		text_str(&f->t, "<index>");
		return;
	}
	text_str(&f->t, "<unknown>");
}

// rt_format writes a value as print does: a text, or 0 when a show is
// needed first (see rt_format_need_obj), or a collection.
EXPORT(rt_format) Value rt_format(Value v, u32 as_text) {
	if (as_text) {
		if (string_of(v)) {
			return v;
		}
	}
	Formatter f;
	text_init(&f.t);
	f.room = MAX_LENGTH;
	f.stopped = 0;
	format_value(&f, v, 0);
	if (f.stopped) {
		text_free(&f.t);
		return 0;
	}
	if (!gc_room(sizeof(String) + f.t.len)) {
		text_free(&f.t);
		return signal_gc();
	}
	String *s = new_string(f.t.data, f.t.len);
	text_free(&f.t);
	return mk_ptr(s);
}

// Joining two texts: ADD when it is not on numbers.
// rt_cat joins n texts at once, n of the six: a chain of +, which the
// checker knows are texts.
EXPORT(rt_cat) Value rt_cat(u32 n, Value a, Value b, Value c, Value d, Value e, Value f) {
	Value vs[6] = {a, b, c, d, e, f};
	u32 sum = 0;
	for (u32 i = 0; i < n; i++) {
		sum += ((String *)ptr_of(vs[i]))->len;
	}
	if (sum >= ROPE_MIN) {
		// Long: what is joined to a long text is joined first, and the
		// two make a rope; the long text is not copied
		Value rest = vs[1];
		for (u32 i = 2; i < n; i++) {
			rest = join_texts(rest, vs[i]);
			if (rest == 0) {
				return 0;
			}
		}
		return join_texts(vs[0], rest);
	}
	String *ss[6];
	u32 total = 0;
	i32 runes = 0;
	for (u32 i = 0; i < n; i++) {
		ss[i] = string_of(vs[i]);
		total += ss[i]->len;
		if (runes >= 0 && ss[i]->runes >= 0) {
			runes += ss[i]->runes;
		} else {
			runes = -1;
		}
	}
	if (!gc_room(sizeof(String) + total)) {
		return signal_gc();
	}
	String *s = new_string(NULLPTR, total);
	u32 at = 0;
	for (u32 i = 0; i < n; i++) {
		memcpy(s->data + at, ss[i]->data, ss[i]->len);
		at += ss[i]->len;
	}
	s->runes = runes;
	return mk_ptr(s);
}

Value concat(String *a, String *b) {
	if (!gc_room(sizeof(String) + a->len + b->len)) {
		return signal_gc();
	}
	String *s = new_string(NULLPTR, a->len + b->len);
	memcpy(s->data, a->data, a->len);
	memcpy(s->data + a->len, b->data, b->len);
	if (a->runes >= 0 && b->runes >= 0) {
		s->runes = a->runes + b->runes;
	}
	return mk_ptr(s);
}
