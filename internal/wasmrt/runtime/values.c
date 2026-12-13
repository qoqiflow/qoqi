// Texts, arrays, objects and their shapes, functions and cells.
#include "rt.h"

void *memcpy(void *dst, const void *src, unsigned long n) {
	u8 *d = dst;
	const u8 *s = src;
	while (n--) {
		*d++ = *s++;
	}
	return dst;
}

void *memmove(void *dst, const void *src, unsigned long n) {
	u8 *d = dst;
	const u8 *s = src;
	if (d < s) {
		while (n--) {
			*d++ = *s++;
		}
	} else {
		d += n;
		s += n;
		while (n--) {
			*--d = *--s;
		}
	}
	return dst;
}

int memcmp(const void *a, const void *b, unsigned long n) {
	const u8 *x = a, *y = b;
	for (unsigned long i = 0; i < n; i++) {
		if (x[i] != y[i]) {
			return x[i] < y[i] ? -1 : 1;
		}
	}
	return 0;
}

void *memset(void *dst, int c, unsigned long n) {
	u8 *d = dst;
	while (n--) {
		*d++ = (u8)c;
	}
	return dst;
}

static Hdr *hdr_of(Value v) { return is_heap(v) ? (Hdr *)ptr_of(v) : NULLPTR; }

static String *flatten(Rope *r);

String *string_of(Value v) {
	Hdr *h = hdr_of(v);
	if (!h) {
		return NULLPTR;
	}
	if (h->type == T_STRING) {
		return (String *)h;
	}
	return h->type == T_ROPE ? flatten((Rope *)h) : NULLPTR;
}

int is_text(Value v) {
	Hdr *h = hdr_of(v);
	return h && (h->type == T_STRING || h->type == T_ROPE);
}

// ---- Ropes ----

// The stack flatten walks a rope with: what is left to write, last first.
static u32 rope_stack_small[1024];
static u32 *rope_stack = rope_stack_small;
static u32 rope_cap = 1024;

static void rope_push(u32 *sp, u32 h) {
	if (*sp == rope_cap) {
		// Deeper than ever: a buffer of the heap, freed by the next sweep
		Buf *b = gc_alloc(T_BUF, 8 + 8 * rope_cap);
		memcpy(b->items, rope_stack, 4 * rope_cap);
		rope_stack = (u32 *)b->items;
		rope_cap *= 2;
	}
	rope_stack[(*sp)++] = h;
}

// flatten writes a rope out, from its end: a text built a part at a time
// is a rope whose left is a rope, which the walk goes down without the
// stack growing. It allocates without asking for room: the collector does
// not run here, the next allocation that asks has it run.
static String *flatten(Rope *r) {
	if (r->flat) {
		return r->flat;
	}
	String *s = new_string(NULLPTR, r->len);
	s->runes = r->runes;
	u32 end = r->len, sp = 0;
	rope_push(&sp, (u32)r);
	while (sp) {
		Hdr *h = (Hdr *)rope_stack[--sp];
		if (h->type == T_ROPE && !((Rope *)h)->flat) {
			rope_push(&sp, (u32)((Rope *)h)->left);
			rope_push(&sp, (u32)((Rope *)h)->right);
			continue;
		}
		String *part = h->type == T_ROPE ? ((Rope *)h)->flat : (String *)h;
		end -= part->len;
		memcpy(s->data + end, part->data, part->len);
	}
	if (rope_stack != rope_stack_small) {
		rope_stack = rope_stack_small;
		rope_cap = 1024;
	}
	r->flat = s;
	r->left = r->right = NULLPTR;
	return s;
}

static i32 runes_of_text(Hdr *h) { return ((String *)h)->runes; }

Value join_texts(Value a, Value b) {
	Hdr *ha = ptr_of(a), *hb = ptr_of(b);
	u32 total = ((String *)ha)->len + ((String *)hb)->len;
	if (total < ROPE_MIN) {
		return concat(string_of(a), string_of(b));
	}
	if (!gc_fits((u64)((String *)ha)->len + ((String *)hb)->len)) {
		return 0;
	}
	if (!gc_room(sizeof(Rope))) {
		return signal_gc();
	}
	Rope *r = gc_alloc(T_ROPE, sizeof(Rope));
	r->len = total;
	i32 ra = runes_of_text(ha), rb = runes_of_text(hb);
	r->runes = ra >= 0 && rb >= 0 ? ra + rb : -1;
	r->left = ha;
	r->right = hb;
	return mk_ptr(r);
}

EXPORT(rt_flat) u32 rt_flat(Value v) { return (u32)string_of(v); }
Array *array_of(Value v) {
	Hdr *h = hdr_of(v);
	return h && h->type == T_ARRAY ? (Array *)h : NULLPTR;
}
Object *object_of(Value v) {
	Hdr *h = hdr_of(v);
	return h && h->type == T_OBJECT ? (Object *)h : NULLPTR;
}
Func *func_of(Value v) {
	Hdr *h = hdr_of(v);
	return h && h->type == T_FUNC ? (Func *)h : NULLPTR;
}

// ---- Texts ----

String *new_string(const u8 *data, u32 len) {
	String *s = gc_alloc(T_STRING, sizeof(String) + len);
	s->len = len;
	s->runes = -1;
	if (data) {
		memcpy(s->data, data, len);
	}
	return s;
}

u32 string_runes(String *s) {
	if (s->runes < 0) {
		u32 n = 0;
		for (u32 i = 0; i < s->len; i++) {
			if ((s->data[i] & 0xC0) != 0x80) {
				n++;
			}
		}
		s->runes = (i32)n;
	}
	return (u32)s->runes;
}

// Where the last position asked of a text outside ASCII was: a text read
// in order, or by pieces near each other, is walked from there and not
// from its start. A collection forgets it, the text's place possibly given
// to another.
static String *pos_text;
static u32 pos_rune, pos_byte;

void positions_forget(void) { pos_text = 0; }

// The byte where the character at a position starts; the length for the
// end.
u32 string_offset(String *s, u32 i) {
	if ((u32)s->runes == s->len) {
		return i < s->len ? i : s->len;
	}
	u32 n = 0, b = 0;
	if (s == pos_text && pos_byte <= s->len) {
		if (i >= pos_rune) {
			n = pos_rune;
			b = pos_byte;
		} else if (i > pos_rune / 2) {
			// Nearer from there, backwards
			n = pos_rune;
			b = pos_byte;
			while (n > i && b > 0) {
				b--;
				while (b > 0 && (s->data[b] & 0xC0) == 0x80) {
					b--;
				}
				n--;
			}
			pos_rune = n;
			pos_byte = b;
			return b;
		}
	}
	for (; b < s->len; b++) {
		if ((s->data[b] & 0xC0) != 0x80) {
			if (n == i) {
				pos_text = s;
				pos_rune = n;
				pos_byte = b;
				return b;
			}
			n++;
		}
	}
	return s->len;
}

int string_eq(String *a, String *b) {
	if (a == b) {
		return 1;
	}
	if (a->len != b->len) {
		return 0;
	}
	for (u32 i = 0; i < a->len; i++) {
		if (a->data[i] != b->data[i]) {
			return 0;
		}
	}
	return 1;
}

int string_cmp(String *a, String *b) {
	u32 n = a->len < b->len ? a->len : b->len;
	for (u32 i = 0; i < n; i++) {
		if (a->data[i] != b->data[i]) {
			return a->data[i] < b->data[i] ? -1 : 1;
		}
	}
	return a->len < b->len ? -1 : a->len > b->len ? 1 : 0;
}

EXPORT(rt_string) Value rt_string(const u8 *data, u32 len) {
	if (!gc_room(sizeof(String) + len)) {
		return signal_gc();
	}
	return mk_ptr(new_string(data, len));
}

// For the host: where the bytes of a text are, and how many.
EXPORT(rt_string_data) u32 rt_string_data(Value v) {
	String *s = string_of(v);
	return s ? (u32)s->data : 0;
}
EXPORT(rt_string_len) u32 rt_string_len(Value v) {
	String *s = string_of(v);
	return s ? s->len : 0;
}

// ---- Arrays ----

EXPORT(rt_new_array) Value rt_new_array(u32 cap) {
	if (cap > 1 << 16) {
		cap = 1 << 16; // only a hint
	}
	if (!gc_room(sizeof(Array) + 8 + 8 * cap)) {
		return signal_gc();
	}
	Array *a = gc_alloc(T_ARRAY, sizeof(Array));
	if (cap) {
		a->buf = gc_alloc(T_BUF, 8 + 8 * cap);
		a->cap = cap;
	}
	return mk_ptr(a);
}

// Room for one more: false when a collection is wanted first.
static int room_for_one(Buf **buf, u32 len, u32 *cap) {
	if (len < *cap) {
		return 1;
	}
	u32 ncap = *cap < 4 ? 4 : *cap * 2;
	if (!gc_room(8 + 8 * ncap)) {
		return 0;
	}
	Buf *b = gc_alloc(T_BUF, 8 + 8 * ncap);
	if (*buf) {
		memcpy(b->items, (*buf)->items, 8 * len);
	}
	*buf = b;
	*cap = ncap;
	return 1;
}

int array_push(Array *a, Value v) {
	if (!room_for_one(&a->buf, a->len, &a->cap)) {
		return 0;
	}
	a->buf->items[a->len++] = v;
	return 1;
}

// ---- Shapes and objects ----

void gc_keep_shape(Shape *s);

static Shape *roots[4096];
static u32 nroots;
static Shape *plain;

static int same_text(String *a, String *b) {
	return a == b || (a && b && string_eq(a, b));
}

Shape *root_shape(String *type, int variant, String *of, String *shown) {
	if (!type) {
		if (!plain) {
			plain = gc_alloc(T_SHAPE, sizeof(Shape));
			plain->h.flags |= F_PERM;
			plain->root = plain;
			gc_keep_shape(plain);
		}
		return plain;
	}
	// The same text first (the compiler makes each once), then the same
	// characters (a name the host made)
	for (u32 i = 0; i < nroots; i++) {
		if (roots[i]->type == type && roots[i]->variant == (u32)variant && roots[i]->of == of) {
			return roots[i];
		}
	}
	for (u32 i = 0; i < nroots; i++) {
		if (string_eq(roots[i]->type, type) && roots[i]->variant == (u32)variant && same_text(roots[i]->of, of)) {
			return roots[i];
		}
	}
	Shape *s = gc_alloc(T_SHAPE, sizeof(Shape));
	s->h.flags |= F_PERM;
	s->type = type;
	s->variant = (u32)variant;
	s->of = of;
	s->shown = shown ? shown : of;
	s->root = s;
	s->methods = methods_of_type(type, (u32)variant, of);
	gc_keep_shape(s);
	if (nroots < 4096) {
		roots[nroots++] = s;
	}
	return s;
}

i32 shape_slot(Shape *s, String *key) {
	for (u32 i = 0; i < s->nkeys; i++) {
		if (s->keys[i] == key) {
			return (i32)i;
		}
	}
	for (u32 i = 0; i < s->nkeys; i++) {
		if (string_eq(s->keys[i], key)) {
			return (i32)i;
		}
	}
	return -1;
}

Shape *shape_with(Shape *s, String *key) {
	for (Shape *c = s->child; c; c = c->sibling) {
		String *last = c->keys[c->nkeys - 1];
		if (last == key || string_eq(last, key)) {
			return c;
		}
	}
	Shape *c = gc_alloc(T_SHAPE, sizeof(Shape));
	c->h.flags |= F_PERM;
	c->type = s->type;
	c->variant = s->variant;
	c->of = s->of;
	c->shown = s->shown;
	c->root = s->root;
	c->methods = s->methods;
	c->nkeys = s->nkeys + 1;
	Buf *keys = gc_alloc(T_BUF, 8 + 4 * c->nkeys);
	keys->h.flags |= F_PERM;
	c->keys = (String **)keys->items;
	for (u32 i = 0; i < s->nkeys; i++) {
		c->keys[i] = s->keys[i];
	}
	c->keys[s->nkeys] = key;
	c->sibling = s->child;
	s->child = c;
	gc_keep_shape(c);
	return c;
}

Value object_get(Object *o, String *key, int *found) {
	i32 slot = shape_slot(o->shape, key);
	*found = slot >= 0;
	return slot >= 0 ? o->slots->items[slot] : V_NULL;
}

// object_set sets a field, adding it if the object has none of that name.
// False when a collection is wanted first.
int object_set(Object *o, String *key, Value v) {
	i32 slot = shape_slot(o->shape, key);
	if (slot >= 0) {
		o->slots->items[slot] = v;
		return 1;
	}
	if (!gc_room(sizeof(Shape) + 8 + 4 * (o->shape->nkeys + 1) + 8 + 8 * (o->cap * 2 + 4))) {
		return 0;
	}
	room_for_one(&o->slots, o->len, &o->cap);
	o->shape = shape_with(o->shape, key);
	o->slots->items[o->len++] = v;
	return 1;
}

// kind: 0 a plain object, 1 a value of a struct, 2 a value of an enum
// The object and its slots are made as one: the slots are a buffer that
// follows the object in the same block of the heap. Should the object grow
// past them, it gets a buffer of its own.
// of and shown: the type the value carries, by its code and as written,
// or null (see Shape).
EXPORT(rt_new_object) Value rt_new_object(u32 kind, Value name, Value of, Value shown, u32 nfields) {
	u32 size = sizeof(Object) + (nfields ? 8 + 8 * nfields : 0);
	if (!gc_room(size + sizeof(Shape))) {
		return signal_gc();
	}
	Shape *s = root_shape(kind ? string_of(name) : NULLPTR, kind == 2, kind ? string_of(of) : NULLPTR, kind ? string_of(shown) : NULLPTR);
	Object *o = gc_alloc(T_OBJECT, size);
	o->shape = s;
	if (nfields) {
		Buf *b = (Buf *)(o + 1);
		b->h.type = T_BUF;
		b->h.size = 8 + 8 * nfields;
		o->slots = b;
		o->cap = nfields;
	}
	return mk_ptr(o);
}

// A struct made where it was made before: with the shape it had once its
// fields were set, which the site keeps (rt_site_done). The generated code
// sets each field in its slot.
EXPORT(rt_new_site) Value rt_new_site(Shape **site, u32 kind, Value name, Value of, Value shown, u32 nfields) {
	Shape *s = *site;
	if (!s) {
		return rt_new_object(kind, name, of, shown, nfields);
	}
	u32 size = sizeof(Object) + 8 + 8 * nfields;
	if (!gc_room(size)) {
		return signal_gc();
	}
	Object *o = gc_alloc(T_OBJECT, size);
	o->shape = s;
	Buf *b = (Buf *)(o + 1);
	b->h.type = T_BUF;
	b->h.size = 8 + 8 * nfields;
	o->slots = b;
	o->cap = o->len = nfields;
	for (u32 i = 0; i < nfields; i++) {
		b->items[i] = V_NULL;
	}
	return mk_ptr(o);
}

EXPORT(rt_site_done) void rt_site_done(Shape **site, Value v, u32 nfields) {
	Object *o = object_of(v);
	if (o && o->len == nfields && o->shape->nkeys == nfields) {
		*site = o->shape;
	}
}

// ---- Functions and cells ----

EXPORT(rt_new_func) Value rt_new_func(u32 index, u32 arity, Value name, u32 nups) {
	if (!gc_room(sizeof(Func) + 8 * nups)) {
		return signal_gc();
	}
	Func *f = gc_alloc(T_FUNC, sizeof(Func) + 8 * nups);
	f->index = index;
	f->arity = arity;
	f->name = string_of(name);
	f->nups = nups;
	for (u32 i = 0; i < nups; i++) {
		f->ups[i] = V_NULL;
	}
	return mk_ptr(f);
}

EXPORT(rt_new_cell) Value rt_new_cell(Value v) {
	if (!gc_room(sizeof(Cell))) {
		return signal_gc();
	}
	Cell *c = gc_alloc(T_CELL, sizeof(Cell));
	c->value = v;
	return mk_ptr(c);
}

// ---- Constants ----

// freeze_value makes a value, and everything it holds, read-only.
void freeze_value(Value v) {
	Value pending[256];
	u32 n = 0;
	pending[n++] = v;
	while (n) {
		Value x = pending[--n];
		if (!is_heap(x)) {
			continue;
		}
		Hdr *h = ptr_of(x);
		if (h->flags & (F_FROZEN | F_STATIC)) {
			continue;
		}
		h->flags |= F_FROZEN;
		if (h->type == T_ARRAY) {
			Array *a = (Array *)h;
			for (u32 i = 0; i < a->len && n < 256; i++) {
				pending[n++] = a->buf->items[i];
			}
		} else if (h->type == T_OBJECT) {
			Object *o = (Object *)h;
			for (u32 i = 0; i < o->len && n < 256; i++) {
				pending[n++] = o->slots->items[i];
			}
		}
	}
}

// ---- Names of types, for messages ----

const char *type_name(Value v, u32 *len) {
	const char *s;
	if (is_int(v)) {
		s = "Int";
	} else if (is_bool(v)) {
		s = "Bool";
	} else if (is_null(v)) {
		s = "null";
	} else if (is_number(v)) {
		s = "Float";
	} else {
		Hdr *h = ptr_of(v);
		switch (h->type) {
		case T_STRING:
		case T_ROPE:
			s = "String";
			break;
		case T_ARRAY:
			s = "array";
			break;
		case T_OBJECT: {
			Shape *sh = ((Object *)h)->shape;
			if (sh->shown && !sh->variant) {
				// A struct carrying its type arguments: Box<Int>
				*len = sh->shown->len;
				return (const char *)sh->shown->data;
			}
			if (sh->type) {
				*len = sh->type->len;
				return (const char *)sh->type->data;
			}
			s = "struct";
			break;
		}
		case T_FUNC:
			s = "function";
			break;
		case T_INDEX:
			s = "index";
			break;
		default:
			s = "unknown";
		}
	}
	*len = cstrlen(s);
	return s;
}

// __carry: an object made to carry the type of a code (of, as written
// shown), the fields it has kept as they are. False when a collection is
// wanted first.
EXPORT(rt_stamp) u32 rt_stamp(Value v, Value of, Value shown) {
	Object *o = object_of(v);
	if (!o || !o->shape->root->type) {
		return 1;
	}
	Shape *old = o->shape;
	if (!gc_room((sizeof(Shape) + 8 + 4 * (old->nkeys + 1)) * (old->nkeys + 1))) {
		return 0;
	}
	Shape *s = root_shape(old->root->type, old->variant, string_of(of), string_of(shown));
	for (u32 i = 0; i < old->nkeys; i++) {
		s = shape_with(s, old->keys[i]);
	}
	o->shape = s;
	return 1;
}
