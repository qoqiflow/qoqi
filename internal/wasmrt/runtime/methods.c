// The methods of the types of the program, and the function values the
// runtime hands out: one value per function, made when the program
// starts, as the VM makes one object per function that captures nothing.
#include "rt.h"

// A method of a type: of, for a method made again for the values that
// carry some type arguments ("Box<Int>"), the code of that type; NULLPTR
// for the method of every value of the type.
typedef struct {
	String *type;
	String *name;
	String *of;
	u32 func; // its number among the functions (rt_func_value)
} Method;

#define MAX_METHODS 8192
static Method methods[MAX_METHODS];
static u32 nmethods;

static Value *funcs;
static u32 nfuncs;

EXPORT(rt_init_funcs) void rt_init_funcs(u32 n) {
	Buf *b = gc_alloc(T_BUF, 8 + 8 * n);
	b->h.flags |= F_PERM;
	funcs = b->items;
	nfuncs = n;
	for (u32 i = 0; i < n; i++) {
		funcs[i] = V_NULL;
	}
}

// The value of function i: its index in the table, and how it is called.
EXPORT(rt_def_func) void rt_def_func(u32 i, u32 index, u32 arity, Value name) {
	Func *f = gc_alloc(T_FUNC, sizeof(Func));
	f->h.flags |= F_PERM;
	f->index = index;
	f->arity = arity;
	f->name = string_of(name);
	funcs[i] = mk_ptr(f);
}

EXPORT(rt_func_value) Value rt_func_value(u32 i) { return i < nfuncs ? funcs[i] : V_NULL; }

// The methods of each type, by selector: the number wasmgen gave the name
// of a method asked for on a value. A shape of the type holds its table,
// and the generated code reads the method there. The values that carry
// type arguments some methods were made again for have a table of their
// own: the type's, with those in place (made when a shape first asks).
typedef struct {
	String *type;
	String *of;
	Value *table;
	u32 merged; // of a table of its own: the type's methods are in it
} TypeMethods;

#define MAX_TYPES 4096
static TypeMethods types[MAX_TYPES];
static u32 ntypes, nselectors;

EXPORT(rt_init_selectors) void rt_init_selectors(u32 n) { nselectors = n; }

static int same(String *a, String *b) { return a == b || (a && b && string_eq(a, b)); }

// The length of the name of the type whose methods the values of a root
// shape have: the struct's, or, for a variant ("Enum.Variant"), the
// enum's.
static u32 owner_len(String *type, u32 variant) {
	u32 n = type->len;
	if (variant) {
		while (n > 0 && type->data[n - 1] != '.') {
			n--;
		}
		if (n > 0) {
			n--;
		}
	}
	return n;
}

// Whether a type a method is of is the owner of a root shape's values.
static int owns(String *mtype, String *type, u32 variant) {
	if (!variant) {
		return same(mtype, type);
	}
	u32 n = owner_len(type, variant);
	return mtype && mtype->len == n && __builtin_memcmp(mtype->data, type->data, n) == 0;
}

static TypeMethods *table_of(String *type, u32 variant, String *of) {
	for (u32 i = 0; i < ntypes; i++) {
		if (types[i].type == type && types[i].of == of && !variant) {
			return &types[i];
		}
	}
	for (u32 i = 0; i < ntypes; i++) {
		if (owns(types[i].type, type, variant) && same(types[i].of, of)) {
			return &types[i];
		}
	}
	return NULLPTR;
}

static TypeMethods *new_table(String *type, String *of) {
	if (ntypes >= MAX_TYPES) {
		return NULLPTR;
	}
	rt_inhibit(1);
	Buf *b = gc_alloc(T_BUF, 8 + 8 * nselectors);
	rt_inhibit(0);
	b->h.flags |= F_PERM;
	for (u32 i = 0; i < nselectors; i++) {
		b->items[i] = 0;
	}
	TypeMethods *t = &types[ntypes++];
	t->type = type;
	t->of = of;
	t->table = b->items;
	t->merged = 0;
	return t;
}

// The table of the values of a type, carrying the type arguments of of
// (or none): NULLPTR for a type without methods asked for on a value.
Value *methods_of_type(String *type, u32 variant, String *of) {
	if (!type) {
		return NULLPTR;
	}
	TypeMethods *base = table_of(type, variant, NULLPTR);
	if (!of) {
		return base ? base->table : NULLPTR;
	}
	TypeMethods *own = table_of(type, variant, of);
	if (!own) {
		return base ? base->table : NULLPTR;
	}
	if (!own->merged) {
		own->merged = 1;
		if (base) {
			for (u32 i = 0; i < nselectors; i++) {
				if (!own->table[i]) {
					own->table[i] = base->table[i];
				}
			}
		}
	}
	return own->table;
}

// selector: the method's number among those asked for, or -1 for one only
// the runtime looks for by name (a show). of: see Method.
EXPORT(rt_def_method) void rt_def_method(Value type, Value name, u32 func, i32 selector, Value of) {
	String *t = string_of(type), *o = string_of(of);
	if (nmethods < MAX_METHODS) {
		methods[nmethods].type = t;
		methods[nmethods].name = string_of(name);
		methods[nmethods].of = o;
		methods[nmethods].func = func;
		nmethods++;
	}
	if (selector < 0 || (u32)selector >= nselectors) {
		return;
	}
	TypeMethods *found = table_of(t, 0, o);
	if (!found) {
		found = new_table(t, o);
	}
	if (found) {
		found->table[selector] = rt_func_value(func);
	}
}

// The method of a name of the values of a root shape: the one made for
// the type arguments they carry, else the one of the type.
i32 method_of(Shape *root, String *name) {
	if (!root->type) {
		return -1;
	}
	for (int pass = root->of ? 0 : 1; pass < 2; pass++) {
		String *of = pass == 0 ? root->of : NULLPTR;
		// The same texts first: the compiler makes each once
		for (u32 i = 0; i < nmethods; i++) {
			if (methods[i].name == name && methods[i].type == root->type && methods[i].of == of) {
				return (i32)i;
			}
		}
		for (u32 i = 0; i < nmethods; i++) {
			Method *m = &methods[i];
			if (same(m->name, name) && owns(m->type, root->type, root->variant) && same(m->of, of)) {
				return (i32)i;
			}
		}
	}
	return -1;
}

Value method_value(i32 m) { return rt_func_value(methods[m].func); }

// GETMETHOD: the method of a name of the type of a value.
EXPORT(rt_get_method) Value rt_get_method(Value v, Value name) {
	Object *o = object_of(v);
	String *n = string_of(name);
	i32 m = o ? method_of(o->shape->root, n) : -1;
	if (m < 0) {
		return failf(K_OTHER, "%T has no method '%S'", v, n);
	}
	return method_value(m);
}

void methods_roots(void (*mark)(Value)) { (void)mark; }
