// The runtime that lives inside the WebAssembly module of a program: its
// heap, its collector, and the work on values the generated code hands
// over (see docs/internals/wasm.md).
//
// Built without a C library: clang --target=wasm32 -nostdlib (see Makefile).
#ifndef QOQI_RT_H
#define QOQI_RT_H

typedef unsigned char u8;
typedef unsigned short u16;
typedef unsigned int u32;
typedef int i32;
typedef unsigned long long u64;
typedef long long i64;
typedef u64 Value;

#define EXPORT(name) __attribute__((export_name(#name)))
#define IMPORT(mod, name) __attribute__((import_module(#mod), import_name(#name)))
#define NULLPTR ((void *)0)

// ---- Values: NaN-boxed, exactly as internal/vm/value.go ----

#define EXP_MASK 0x7FF0000000000000ULL
#define TAG_MASK 0x000F000000000000ULL
#define PAYLOAD 0x0000FFFFFFFFFFFFULL
#define KIND_MASK (EXP_MASK | TAG_MASK)
#define K_BOOL (EXP_MASK | 0x0001000000000000ULL)
#define K_INT (EXP_MASK | 0x0002000000000000ULL)
#define K_HEAP (EXP_MASK | 0x0003000000000000ULL)
#define K_NULL (EXP_MASK | 0x0004000000000000ULL)
#define CANONICAL_NAN (EXP_MASK | 1ULL)

#define V_NULL K_NULL
#define V_TRUE (K_BOOL | 1ULL)
#define V_FALSE K_BOOL

#define MAX_INT ((i64)((1LL << 47) - 1))
#define MIN_INT ((i64)(-(1LL << 47)))

static inline int is_int(Value v) { return (v & KIND_MASK) == K_INT; }
static inline int is_bool(Value v) { return (v & KIND_MASK) == K_BOOL; }
static inline int is_null(Value v) { return (v & KIND_MASK) == K_NULL; }
static inline int is_heap(Value v) { return (v & KIND_MASK) == K_HEAP; }
static inline int is_number(Value v) { return (v & EXP_MASK) != EXP_MASK || (v & TAG_MASK) == 0; }
static inline i64 int_of(Value v) { return ((i64)(v << 16)) >> 16; }
static inline Value mk_int(i64 n) { return K_INT | ((u64)n & PAYLOAD); }
static inline Value mk_bool(int b) { return b ? V_TRUE : V_FALSE; }
static inline double float_of(Value v) { return __builtin_bit_cast(double, v); }
static inline Value mk_float(double f) { return f != f ? CANONICAL_NAN : __builtin_bit_cast(Value, f); }
static inline void *ptr_of(Value v) { return (void *)(u32)(v & PAYLOAD); }
static inline Value mk_ptr(const void *p) { return K_HEAP | (u64)(u32)p; }

// ---- Objects ----

enum {
	T_FREE = 0,
	T_STRING = 1,
	T_ARRAY = 2,
	T_OBJECT = 3,
	T_FUNC = 4,
	T_CELL = 5,
	T_BUF = 6,    // the elements of an array, the slots of an object
	T_SHAPE = 7,  // never freed
	T_INDEX = 8,  // where the keys of a large dictionary are
	T_HOST = 9,   // a value the host keeps (a handle)
	T_ROPE = 10,  // a long text joined of two, not written out yet
};

enum {
	F_MARK = 1,
	F_FROZEN = 2, // what a constant holds: nothing may change it
	F_STATIC = 4, // made by the compiler, outside the heap
	F_PERM = 8,   // in the heap, never freed
};

typedef struct {
	u8 type;
	u8 flags;
	u16 aux;
	u32 size; // the whole object, header included, a multiple of 8
} Hdr;

typedef struct {
	Hdr h;
	u32 len;   // bytes
	i32 runes; // characters, -1 until counted
	u8 data[];
} String;

typedef struct {
	Hdr h;
	Value items[];
} Buf;

// A text made by joining two long ones is the two, until its bytes are
// asked for (string_of): then they are written out once, kept in flat.
// len and runes are where a String has them.
typedef struct {
	Hdr h;
	u32 len;
	i32 runes;
	Hdr *left, *right; // texts or ropes; NULLPTR once written out
	String *flat;
} Rope;

#define ROPE_MIN 1024

typedef struct {
	Hdr h;
	u32 len;
	u32 cap;
	Buf *buf; // NULLPTR while cap is 0
} Array;

typedef struct Shape Shape;
struct Shape {
	Hdr h;
	String *type;   // the struct, or "Enum.Variant"; NULLPTR for a plain object
	u32 variant;    // a value of an enum
	Shape *root;    // the shape without fields
	u32 nkeys;
	String **keys;  // the fields, in the order they were set
	Shape *child;   // the shapes with one more field
	Shape *sibling; // the next shape with the same parent
	Value *methods; // the methods of the type, by selector (methods.c), or NULLPTR
	// The type the values are of with its type arguments, by its code
	// ("Box<Int>", "Option<Int>" for Option.Some(1)), and that type as a
	// program writes it, for messages: NULLPTR for a value of a type that
	// has none, or whose type arguments nothing says. Last, so that what
	// the generated code and the host read is where it was
	String *of;
	String *shown;
};

typedef struct {
	Hdr h;
	Shape *shape;
	u32 len;
	u32 cap;
	Buf *slots;
} Object;

typedef struct {
	Hdr h;
	u32 index;  // in the table of functions
	u32 arity;
	String *name;
	u32 nups;
	Value ups[]; // cells
} Func;

typedef struct {
	Hdr h;
	Value value;
} Cell;

// ---- Fixed places the generated code reads ----

#define MODE (*(volatile u32 *)16)
#define REASON (*(volatile u32 *)20)

// The guards of the generated code (wasmgen/guard.go): how deep calls
// nest and how deep they may, and what the program may still run. The
// host sets the limits, and empties FUEL with STOP set to interrupt it.
#define DEPTH (*(volatile u32 *)24)
#define DEPTH_LIMIT (*(volatile u32 *)28)
#define FUEL (*(volatile i64 *)32)
#define STOP (*(volatile u32 *)40)

enum { M_RUN = 0, M_UNWIND = 1, M_REWIND = 2 };

// Why the program unwinds. Below R_SUSPEND, nothing is taken up again:
// the frames are dropped.
enum {
	R_NONE = 0,
	R_THROW = 1,
	R_EXIT = 2,
	R_STOP = 3, // out of fuel, or interrupted: nothing catches it
	R_SUSPEND = 8,
	R_GC = 8,
	R_WAIT = 9,
	R_YIELD = 10,
	R_TRACE = 11,
};

// Kinds of failure, as vm.ErrorKind.
enum {
	K_PANIC = 1,
	K_BOUNDS = 2,
	K_CAST = 3,
	K_ARITH = 4,
	K_DEPTH = 5,
	K_MEMORY = 6,
	K_LIBRARY = 7,
	K_OTHER = 8,
	K_DEADLOCK = 9,
	K_INTERNAL = 10,
	K_INTERRUPTED = 11,
	K_BUDGET = 12,
};

// ---- Between the files ----

void *memcpy(void *dst, const void *src, unsigned long n);
void *memset(void *dst, int c, unsigned long n);
void *memmove(void *dst, const void *src, unsigned long n);

// heap.c
void *gc_alloc(u32 type, u32 bytes);
int gc_room(u32 bytes);
void gc_pin(Value v);
void gc_unpin(u32 n);
void rt_inhibit(u32 on);
extern u32 heap_lo, heap_top;

// values.c
String *new_string(const u8 *data, u32 len);
String *string_of(Value v);
int is_text(Value v);              // a text, written out or not
Value join_texts(Value a, Value b); // texts both: a rope when long
Value concat(String *a, String *b);
Array *array_of(Value v);
Object *object_of(Value v);
Func *func_of(Value v);
u32 string_runes(String *s);
int string_eq(String *a, String *b);
int string_cmp(String *a, String *b);
Shape *root_shape(String *type, int variant, String *of, String *shown);
Shape *shape_with(Shape *s, String *key);
i32 shape_slot(Shape *s, String *key);
Value object_get(Object *o, String *key, int *found);
int object_set(Object *o, String *key, Value v);
int array_push(Array *a, Value v);
const char *type_name(Value v, u32 *len);

// errors.c
Value fail(u32 kind, const char *msg);
Value failf(u32 kind, const char *fmt, ...);
Value signal_gc(void);
void fail_where_collected(u32 kind, const char *msg, u32 used, u32 wanted, u32 limit);

// text.c
typedef struct {
	u8 *data;
	u32 len, cap;
} Text;
void text_init(Text *t);
void text_put(Text *t, const void *p, u32 n);
void text_str(Text *t, const char *s);
void text_int(Text *t, i64 n);
void text_float(Text *t, double f);
void text_free(Text *t);
u32 cstrlen(const char *s);

// Host functions the runtime calls (internal/wasmrt/host.go)
IMPORT(host, format_float) u32 host_format_float(double f, u8 *buf);
IMPORT(host, quote) u32 host_quote(const u8 *src, u32 len, u8 *dst, u32 cap);

// methods.c
i32 method_of(Shape *root, String *name);
Value *methods_of_type(String *type, u32 variant, String *of);
Value method_value(i32 m);

#endif
