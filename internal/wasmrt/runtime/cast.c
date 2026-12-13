// `value is Type` and `value as Type`, against the descriptor the type
// checker wrote (see internal/wasmrt/cast.go for the grammar). The runtime
// says yes or no; the host is asked only for what it cannot say (the type
// of a function) and for the message of a cast that fails.
#include "rt.h"

// Results: 1 matches, 0 does not, -1 ask the host.

static const u8 *skip(const u8 *p, const u8 *end);

static const u8 *skip_word(const u8 *p, const u8 *end) {
	while (p < end && *p >= 'a' && *p <= 'z') {
		p++;
	}
	return p;
}

// skip is past one descriptor.
static const u8 *skip(const u8 *p, const u8 *end) {
	if (p >= end) {
		return p;
	}
	switch (*p) {
	case '?':
		return skip(p + 1, end);
	case '[':
		p = skip(p + 1, end);
		return p < end ? p + 1 : p; // ]
	case '{': {
		// names, then : and fields name=D separated by commas, then };
		// or names, # and the code of a generic type, which holds no brace
		p++;
		while (p < end && *p != ':' && *p != '}' && *p != '#') {
			p++;
		}
		if (p < end && *p == '#') {
			while (p < end && *p != '}') {
				p++;
			}
			return p < end ? p + 1 : p;
		}
		if (p < end && *p == '}') {
			return p + 1;
		}
		p++; // :
		for (;;) {
			while (p < end && *p != '=') {
				p++;
			}
			p = skip(p + 1, end);
			if (p < end && *p == ',') {
				p++;
				continue;
			}
			return p < end ? p + 1 : p; // }
		}
	}
	}
	if (end - p >= 3 && p[0] == 'f' && p[1] == 'n' && p[2] == '(') {
		p += 3;
		while (p < end && *p != ')') {
			if (end - p >= 3 && p[0] == '.' && p[1] == '.' && p[2] == '.') {
				p += 3;
			}
			p = skip(p, end);
			if (p < end && *p == ',') {
				p++;
			}
		}
		p += 3; // )->
		return skip(p, end);
	}
	return skip_word(p, end);
}

static int word_is(const u8 *p, const u8 *e, const char *w) {
	u32 n = cstrlen(w);
	return (u32)(e - p) == n && __builtin_memcmp(p, w, n) == 0;
}

static int match(Value v, const u8 **pp, const u8 *end);

static int match_struct(Value v, const u8 **pp, const u8 *end) {
	const u8 *p = *pp + 1; // past {
	const u8 *names = p;
	while (p < end && *p != ':' && *p != '}' && *p != '#') {
		p++;
	}
	const u8 *names_end = p;
	*pp = skip(*pp, end);
	if (p < end && *p == '#') {
		// Of a generic type: what the value carries, or holds, is the
		// host's to tell
		Object *o = object_of(v);
		if (!o || !o->shape->type) {
			return 0;
		}
		return -1;
	}
	Object *o = object_of(v);
	if (!o || !o->shape->type) {
		return 0;
	}
	String *type = o->shape->type;
	int named = 0;
	for (const u8 *n = names; n < names_end && !named;) {
		const u8 *e = n;
		while (e < names_end && *e != '|') {
			e++;
		}
		if ((u32)(e - n) == type->len && __builtin_memcmp(n, type->data, type->len) == 0) {
			named = 1;
		}
		n = e + 1;
	}
	if (!named) {
		return 0;
	}
	if (p >= end || *p == '}') {
		return 1;
	}
	// The fields
	p++;
	for (;;) {
		const u8 *name = p;
		while (p < end && *p != '=') {
			p++;
		}
		u32 len = (u32)(p - name);
		p++;
		Value field = V_NULL;
		for (u32 i = 0; i < o->shape->nkeys; i++) {
			String *k = o->shape->keys[i];
			if (k->len == len && __builtin_memcmp(k->data, name, len) == 0) {
				field = o->slots->items[i];
				break;
			}
		}
		int r = match(field, &p, end);
		if (r != 1) {
			return r;
		}
		if (p < end && *p == ',') {
			p++;
			continue;
		}
		return 1;
	}
}

static int match(Value v, const u8 **pp, const u8 *end) {
	const u8 *p = *pp;
	if (p >= end) {
		return -1;
	}
	switch (*p) {
	case '?': {
		*pp = p + 1;
		if (is_null(v)) {
			*pp = skip(p + 1, end);
			return 1;
		}
		return match(v, pp, end);
	}
	case '[': {
		const u8 *elem = p + 1;
		*pp = skip(p, end);
		Array *a = array_of(v);
		if (!a) {
			return 0;
		}
		for (u32 i = 0; i < a->len; i++) {
			const u8 *q = elem;
			int r = match(a->buf->items[i], &q, end);
			if (r != 1) {
				return r;
			}
		}
		return 1;
	}
	case '{':
		return match_struct(v, pp, end);
	}
	if (end - p >= 3 && p[0] == 'f' && p[1] == 'n' && p[2] == '(') {
		*pp = skip(p, end);
		if (!func_of(v)) {
			return 0;
		}
		return -1; // its type is the host's to compare
	}
	const u8 *e = skip_word(p, end);
	*pp = e;
	if (word_is(p, e, "any")) {
		return 1;
	}
	if (word_is(p, e, "int")) {
		return is_int(v);
	}
	if (word_is(p, e, "float")) {
		return is_number(v);
	}
	if (word_is(p, e, "bool")) {
		return is_bool(v);
	}
	if (word_is(p, e, "null")) {
		return is_null(v);
	}
	if (word_is(p, e, "string")) {
		return string_of(v) != NULLPTR;
	}
	if (word_is(p, e, "function")) {
		return func_of(v) != NULLPTR;
	}
	return -1;
}

// rt_is: true or false, or 0 when the host must say.
EXPORT(rt_is) Value rt_is(Value v, Value descriptor) {
	String *d = string_of(descriptor);
	if (!d) {
		return 0;
	}
	const u8 *p = d->data;
	int r = match(v, &p, d->data + d->len);
	if (r < 0 || p != d->data + d->len) {
		return 0;
	}
	return mk_bool(r);
}

// `value is Name`, for a struct or a variant, with the cache of the
// instruction: the last root shape it said yes to, and the last it said
// no to (see wasmgen's fast paths).
typedef struct {
	Shape *yes;
	Shape *no;
} NameCache;

EXPORT(rt_is_name) Value rt_is_name(Value v, Value name, NameCache *cache) {
	Object *o = object_of(v);
	if (!o) {
		return V_FALSE;
	}
	Shape *root = o->shape->root;
	String *n = string_of(name);
	if (root->type && n && string_eq(root->type, n)) {
		cache->yes = root;
		return V_TRUE;
	}
	cache->no = root;
	return V_FALSE;
}
