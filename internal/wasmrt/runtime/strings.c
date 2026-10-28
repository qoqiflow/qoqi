// The natives of std.strings the runtime does itself, as
// internal/vm/native_strings.go does them. Each gives the word 0 for what
// it leaves to the host: a text with characters outside ASCII where what
// Go's unicode package says matters (case, spaces), and the failures,
// whose messages are the VM's.
#include "rt.h"

u32 string_offset(String *s, u32 i);

static int ascii(String *s) {
	for (u32 i = 0; i < s->len; i++) {
		if (s->data[i] >= 0x80) {
			return 0;
		}
	}
	return 1;
}

static Value str_made(const u8 *data, u32 len, i32 runes) {
	if (!gc_room(sizeof(String) + len)) {
		return signal_gc();
	}
	String *r = new_string(data, len);
	r->runes = runes;
	return mk_ptr(r);
}

EXPORT(rt_str_byte_length) Value rt_str_byte_length(Value v) {
	String *s = string_of(v);
	return s ? mk_int(s->len) : 0;
}

static Value cased(Value v, int up) {
	String *s = string_of(v);
	if (!s || !ascii(s)) {
		return 0;
	}
	if (!gc_room(sizeof(String) + s->len)) {
		return signal_gc();
	}
	String *r = new_string(s->data, s->len);
	r->runes = (i32)s->len;
	for (u32 i = 0; i < r->len; i++) {
		u8 c = r->data[i];
		if (up && c >= 'a' && c <= 'z') {
			r->data[i] = c - 32;
		} else if (!up && c >= 'A' && c <= 'Z') {
			r->data[i] = c + 32;
		}
	}
	return mk_ptr(r);
}

EXPORT(rt_str_upper) Value rt_str_upper(Value v) { return cased(v, 1); }
EXPORT(rt_str_lower) Value rt_str_lower(Value v) { return cased(v, 0); }

static int space(u8 c) { return c == ' ' || c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == '\r'; }

// how: 1 the start, 2 the end, 3 both. A character outside ASCII at an end
// may be a space by Unicode: the host decides.
static Value trimmed(Value v, int how) {
	String *s = string_of(v);
	if (!s) {
		return 0;
	}
	u32 from = 0, to = s->len;
	if (how & 1) {
		while (from < to && space(s->data[from])) {
			from++;
		}
		if (from < to && s->data[from] >= 0x80) {
			return 0;
		}
	}
	if (how & 2) {
		while (to > from && space(s->data[to - 1])) {
			to--;
		}
		if (to > from && s->data[to - 1] >= 0x80) {
			return 0;
		}
	}
	if (from == 0 && to == s->len) {
		return v;
	}
	i32 runes = s->runes >= 0 ? s->runes - (i32)(s->len - (to - from)) : -1;
	return str_made(s->data + from, to - from, runes);
}

EXPORT(rt_str_trim) Value rt_str_trim(Value v) { return trimmed(v, 3); }
EXPORT(rt_str_trim_start) Value rt_str_trim_start(Value v) { return trimmed(v, 1); }
EXPORT(rt_str_trim_end) Value rt_str_trim_end(Value v) { return trimmed(v, 2); }

static u32 runes_in(const u8 *data, u32 n) {
	u32 r = 0;
	for (u32 i = 0; i < n; i++) {
		if ((data[i] & 0xC0) != 0x80) {
			r++;
		}
	}
	return r;
}

static i32 str_find(String *s, String *part, int last) {
	if (part->len > s->len) {
		return -1;
	}
	if (part->len == 0) {
		return last ? (i32)s->len : 0;
	}
	u32 n = s->len - part->len;
	if (last) {
		for (u32 i = n + 1; i-- > 0;) {
			if (__builtin_memcmp(s->data + i, part->data, part->len) == 0) {
				return (i32)i;
			}
		}
		return -1;
	}
	for (u32 i = 0; i <= n; i++) {
		if (s->data[i] == part->data[0] && __builtin_memcmp(s->data + i, part->data, part->len) == 0) {
			return (i32)i;
		}
	}
	return -1;
}

static Value str_index(Value v, Value p, int last) {
	String *s = string_of(v), *part = string_of(p);
	if (!s || !part) {
		return 0;
	}
	i32 at = str_find(s, part, last);
	if (at < 0) {
		return V_NULL;
	}
	return mk_int(runes_in(s->data, (u32)at));
}

EXPORT(rt_str_index_of) Value rt_str_index_of(Value v, Value p) { return str_index(v, p, 0); }
EXPORT(rt_str_last_index_of) Value rt_str_last_index_of(Value v, Value p) { return str_index(v, p, 1); }

EXPORT(rt_str_substring) Value rt_str_substring(Value v, Value vfrom, Value vto) {
	String *s = string_of(v);
	if (!s || !is_int(vfrom) || !is_int(vto)) {
		return 0;
	}
	i64 from = int_of(vfrom), to = int_of(vto), n = string_runes(s);
	if (from < 0 || to > n || from > to) {
		return 0; // the host says it, as the VM does
	}
	if (from == 0 && to == n) {
		return v;
	}
	u32 a = string_offset(s, (u32)from), b = string_offset(s, (u32)to);
	return str_made(s->data + a, b - a, (i32)(to - from));
}

EXPORT(rt_str_split) Value rt_str_split(Value v, Value vsep) {
	String *s = string_of(v), *sep = string_of(vsep);
	if (!s || !sep || sep->len == 0) {
		return 0;
	}
	// How many parts, and how large they are, first: then all of it is
	// made at once, the room asked for once
	u32 parts = 1;
	for (u32 i = 0; i + sep->len <= s->len;) {
		if (__builtin_memcmp(s->data + i, sep->data, sep->len) == 0) {
			parts++;
			i += sep->len;
		} else {
			i++;
		}
	}
	u32 bytes = sizeof(Array) + 8 + 8 * parts + parts * (sizeof(String) + 8) + s->len;
	if (!gc_room(bytes)) {
		return signal_gc();
	}
	Array *a = gc_alloc(T_ARRAY, sizeof(Array));
	a->buf = gc_alloc(T_BUF, 8 + 8 * parts);
	a->cap = parts;
	u32 start = 0;
	for (u32 i = 0; i + sep->len <= s->len;) {
		if (__builtin_memcmp(s->data + i, sep->data, sep->len) == 0) {
			a->buf->items[a->len++] = mk_ptr(new_string(s->data + start, i - start));
			i += sep->len;
			start = i;
		} else {
			i++;
		}
	}
	a->buf->items[a->len++] = mk_ptr(new_string(s->data + start, s->len - start));
	return mk_ptr(a);
}

EXPORT(rt_str_join) Value rt_str_join(Value vparts, Value vsep) {
	Array *parts = array_of(vparts);
	String *sep = string_of(vsep);
	if (!parts || !sep) {
		return 0;
	}
	u32 size = 0;
	for (u32 i = 0; i < parts->len; i++) {
		String *p = string_of(parts->buf->items[i]);
		if (!p) {
			return 0;
		}
		size += p->len + (i ? sep->len : 0);
	}
	if (!gc_room(sizeof(String) + size)) {
		return signal_gc();
	}
	String *r = new_string(NULLPTR, size);
	u32 at = 0;
	for (u32 i = 0; i < parts->len; i++) {
		if (i) {
			memcpy(r->data + at, sep->data, sep->len);
			at += sep->len;
		}
		String *p = string_of(parts->buf->items[i]);
		memcpy(r->data + at, p->data, p->len);
		at += p->len;
	}
	return mk_ptr(r);
}

EXPORT(rt_str_replace) Value rt_str_replace(Value v, Value vold, Value vwith) {
	String *s = string_of(v), *old = string_of(vold), *with = string_of(vwith);
	if (!s || !old || !with || old->len == 0) {
		return 0;
	}
	u32 count = 0;
	for (u32 i = 0; i + old->len <= s->len;) {
		if (__builtin_memcmp(s->data + i, old->data, old->len) == 0) {
			count++;
			i += old->len;
		} else {
			i++;
		}
	}
	if (!count) {
		return v;
	}
	u32 size = s->len - count * old->len + count * with->len;
	if (!gc_room(sizeof(String) + size)) {
		return signal_gc();
	}
	String *r = new_string(NULLPTR, size);
	u32 at = 0;
	for (u32 i = 0; i < s->len;) {
		if (i + old->len <= s->len && __builtin_memcmp(s->data + i, old->data, old->len) == 0) {
			memcpy(r->data + at, with->data, with->len);
			at += with->len;
			i += old->len;
		} else {
			r->data[at++] = s->data[i++];
		}
	}
	return mk_ptr(r);
}

EXPORT(rt_str_repeat) Value rt_str_repeat(Value v, Value vn) {
	String *s = string_of(v);
	if (!s || !is_int(vn)) {
		return 0;
	}
	i64 n = int_of(vn);
	if (n < 0 || (n > 0 && (u64)s->len * (u64)n > (1u << 30))) {
		return 0;
	}
	u32 size = s->len * (u32)n;
	if (!gc_room(sizeof(String) + size)) {
		return signal_gc();
	}
	String *r = new_string(NULLPTR, size);
	for (i64 k = 0; k < n; k++) {
		memcpy(r->data + k * s->len, s->data, s->len);
	}
	if (s->runes >= 0) {
		r->runes = s->runes * (i32)n;
	}
	return mk_ptr(r);
}

EXPORT(rt_str_hash) Value rt_str_hash(Value v) {
	String *s = string_of(v);
	if (!s) {
		return 0;
	}
	u64 h = 14695981039346656037ULL;
	for (u32 i = 0; i < s->len; i++) {
		h ^= s->data[i];
		h *= 1099511628211ULL;
	}
	return mk_int((i64)(h & (u64)MAX_INT));
}
