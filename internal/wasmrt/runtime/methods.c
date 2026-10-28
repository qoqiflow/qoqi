// The methods of the types of the program, and the function values the
// runtime hands out: one value per function, made when the program
// starts, as the VM makes one object per function that captures nothing.
#include "rt.h"

typedef struct {
	String *type;
	String *name;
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
// and the generated code reads the method there.
typedef struct {
	String *type;
	Value *table;
} TypeMethods;

#define MAX_TYPES 4096
static TypeMethods types[MAX_TYPES];
static u32 ntypes, nselectors;

EXPORT(rt_init_selectors) void rt_init_selectors(u32 n) { nselectors = n; }

Value *methods_of_type(String *type) {
	if (!type) {
		return NULLPTR;
	}
	for (u32 i = 0; i < ntypes; i++) {
		if (types[i].type == type) {
			return types[i].table;
		}
	}
	for (u32 i = 0; i < ntypes; i++) {
		if (string_eq(types[i].type, type)) {
			return types[i].table;
		}
	}
	return NULLPTR;
}

// selector: the method's number among those asked for, or -1 for one only
// the runtime looks for by name (a show)
EXPORT(rt_def_method) void rt_def_method(Value type, Value name, u32 func, i32 selector) {
	if (nmethods < MAX_METHODS) {
		methods[nmethods].type = string_of(type);
		methods[nmethods].name = string_of(name);
		methods[nmethods].func = func;
		nmethods++;
	}
	if (selector < 0 || (u32)selector >= nselectors) {
		return;
	}
	Value *table = methods_of_type(string_of(type));
	if (!table && ntypes < MAX_TYPES) {
		Buf *b = gc_alloc(T_BUF, 8 + 8 * nselectors);
		b->h.flags |= F_PERM;
		table = b->items;
		types[ntypes].type = string_of(type);
		types[ntypes].table = table;
		ntypes++;
	}
	if (table) {
		table[selector] = rt_func_value(func);
	}
}

i32 method_of(Shape *root, String *name) {
	if (!root->type) {
		return -1;
	}
	// The same texts first: the compiler makes each once
	for (u32 i = 0; i < nmethods; i++) {
		if (methods[i].name == name && methods[i].type == root->type) {
			return (i32)i;
		}
	}
	for (u32 i = 0; i < nmethods; i++) {
		Method *m = &methods[i];
		if ((m->name == name || string_eq(m->name, name)) && (m->type == root->type || string_eq(m->type, root->type))) {
			return (i32)i;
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


