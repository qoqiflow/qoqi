// The heap and its collector.
//
// Objects lie one after the other from heap_lo to heap_top, each with its
// size in its header. The collector marks what the roots reach and sweeps
// the rest into lists of free blocks, by size; it never moves an object,
// so a value the host or a frame holds stays where it is.
//
// It never runs in the middle of anything. A function that is about to
// allocate asks for room first (gc_room); when there is none, the program
// unwinds (R_GC): every function on the way writes its registers into a
// frame, and the host calls rt_collect with all of them in the frames.
// The roots are then the frames, the globals, what the host pinned, and
// what the runtime keeps; nothing is in a register of the machine.
#include "rt.h"

u32 heap_lo, heap_top;

static u32 heap_end;          // the end of the memory
static u64 used;              // bytes in objects, free blocks not counted
static u64 next_gc;           // a collection is asked for past this
static u64 limit;             // more than this fails the program
static u32 inhibited;         // no collection may be asked for
static u64 collections;

#define MIN_GC (4ULL << 20)
#define CLASSES 65            // free lists for 16..512 bytes, by 8
static u32 free_lists[CLASSES];
static u32 free_large;

typedef struct {
	Hdr h;
	u32 next;
} Free;

static u32 align8(u32 n) { return (n + 7) & ~7u; }

// grow_to makes the memory reach end. It grows by half of what it has at
// least: the host copies the memory when it grows, so growing a little at
// a time would copy it again and again.
static void grow_to(u32 end) {
	while (heap_end < end) {
		u32 pages = (end - heap_end + 65535) / 65536;
		u32 half = heap_end / 65536 / 2;
		if (pages < half) {
			pages = half;
		}
		if (pages < 16) {
			pages = 16;
		}
		if (__builtin_wasm_memory_grow(0, pages) == (unsigned long)-1) {
			__builtin_trap();
		}
		heap_end += pages * 65536;
	}
}

static void put_free(u32 at, u32 size) {
	Free *f = (Free *)at;
	f->h.type = T_FREE;
	f->h.flags = 0;
	f->h.aux = 0;
	f->h.size = size;
	if (size / 8 < CLASSES) {
		f->next = free_lists[size / 8];
		free_lists[size / 8] = at;
	} else {
		f->next = free_large;
		free_large = at;
	}
}

static u32 take(u32 size) {
	if (size / 8 < CLASSES && free_lists[size / 8]) {
		u32 at = free_lists[size / 8];
		free_lists[size / 8] = ((Free *)at)->next;
		return at;
	}
	// A large block, or a part of one
	u32 *link = &free_large;
	while (*link) {
		Free *f = (Free *)*link;
		if (f->h.size == size || f->h.size >= size + 16) {
			u32 at = *link, rest = f->h.size - size;
			*link = f->next;
			if (rest) {
				put_free(at + size, rest);
			}
			return at;
		}
		link = &f->next;
	}
	u32 at = heap_top;
	grow_to(heap_top + size);
	heap_top += size;
	return at;
}

// gc_alloc makes an object. It never collects: whoever allocates asked
// for room first.
void *gc_alloc(u32 type, u32 bytes) {
	u32 size = align8(bytes < 16 ? 16 : bytes);
	u32 at = take(size);
	memset((void *)at, 0, size);
	Hdr *h = (Hdr *)at;
	h->type = (u8)type;
	h->size = size;
	used += size;
	return h;
}

// gc_room says whether bytes more may be allocated before a collection.
// When not, the program is told to unwind for one.
static u64 wanted; // what the allocation that asked for a collection wants
static u64 collected = ~0ull; // what was in use as the last collection ended
static int tight;              // and it left too little room

int gc_room(u32 bytes) {
	if (inhibited) {
		return 1;
	}
	if (tight && used == collected) {
		// A collection has just run, and left too little: the allocation
		// that asked for it fails, where it is, which attempt catches;
		// the program unwinds for that, not for another collection
		tight = 0;
		failf(K_MEMORY, "out of memory: %u bytes in use, %u more requested, limit %u", (u32)used, bytes, (u32)limit);
		return 0;
	}
	if (limit && used + bytes > limit) {
		wanted = bytes;
		return 0;
	}
	if (used + bytes <= next_gc) {
		return 1;
	}
	wanted = bytes;
	return 0;
}

// gc_fits says whether a value of bytes could ever be held: a text made
// of others (a rope) holds few, but is as long as they are.
int gc_fits(u64 bytes) {
	if (limit && bytes > limit) {
		failf(K_MEMORY, "out of memory: a text of %u bytes, limit %u", (u32)(bytes > 0xFFFFFFFFu ? 0xFFFFFFFFu : bytes), (u32)limit);
		return 0;
	}
	return 1;
}

EXPORT(rt_inhibit) void rt_inhibit(u32 on) {
	if (on) {
		inhibited++;
	} else if (inhibited) {
		inhibited--;
	}
}

EXPORT(rt_set_limit) void rt_set_limit(u64 bytes) { limit = bytes; }

// The memory has the size it has: a machine took it up as another left it,
// or as a frozen one had it.
EXPORT(rt_memory_grown) void rt_memory_grown(void) { heap_end = __builtin_wasm_memory_size(0) * 65536; }

// ---- Roots ----

#define MAX_PINS 4096
static Value pins[MAX_PINS];
static u32 npins;

void gc_pin(Value v) {
	if (npins < MAX_PINS) {
		pins[npins++] = v;
	}
}
void gc_unpin(u32 n) { npins = n <= npins ? npins - n : 0; }

EXPORT(rt_pin) void rt_pin(Value v) { gc_pin(v); }
EXPORT(rt_unpin) void rt_unpin(u32 n) { gc_unpin(n); }
EXPORT(rt_pins) u32 rt_pins(void) { return npins; }

// Globals: what ONCE made, by number.
static Value *globals;
static u32 nglobals;

EXPORT(rt_globals) void rt_globals(u32 n) {
	globals = (Value *)((Buf *)gc_alloc(T_BUF, 8 + 8 * n))->items;
	((Hdr *)globals - 1)->flags |= F_PERM;
	nglobals = n;
	for (u32 i = 0; i < n; i++) {
		globals[i] = 0; // 0 is a Float: not made yet is told by the flag
	}
}

static u8 *made;

EXPORT(rt_once_get) Value rt_once_get(u32 i) {
	if (i < nglobals && made[i]) {
		return globals[i];
	}
	return 0;
}

EXPORT(rt_once_made) u32 rt_once_made(u32 i) { return i < nglobals && made[i]; }

void freeze_value(Value v);

EXPORT(rt_once_set) Value rt_once_set(u32 i, Value v, u32 frozen) {
	if (i < nglobals) {
		globals[i] = v;
		made[i] = 1;
		if (frozen) {
			freeze_value(v);
		}
	}
	return v;
}

EXPORT(rt_init_once) void rt_init_once(u32 n) {
	rt_globals(n);
	Buf *b = gc_alloc(T_BUF, 8 + n + 1);
	b->h.flags |= F_PERM;
	made = (u8 *)b->items;
}

// Shapes are never freed: all of them are kept here, and their keys and
// type names are roots.
static Shape *all_shapes[1 << 16];
static u32 nshapes;
void gc_keep_shape(Shape *s) {
	if (nshapes < (1 << 16)) {
		all_shapes[nshapes++] = s;
	}
}

// The frames of the stack of the program while it unwinds (see wasmgen).
static u8 *frames;
static u32 frames_cap, frames_sp;

EXPORT(rt_frame_push) u32 rt_frame_push(u32 size) {
	if (frames_sp + size > frames_cap) {
		u32 cap = frames_cap ? frames_cap * 2 : 1 << 16;
		while (cap < frames_sp + size) {
			cap *= 2;
		}
		Buf *b = gc_alloc(T_BUF, 8 + cap);
		b->h.flags |= F_PERM;
		if (frames) {
			memcpy(b->items, frames, frames_sp);
			((Hdr *)frames - 1)->flags &= ~F_PERM; // freed by the next sweep
		}
		frames = (u8 *)b->items;
		frames_cap = cap;
	}
	u32 at = (u32)frames + frames_sp;
	frames_sp += size;
	// A function keeps only the locals alive where it suspends: the words
	// of the others are zero, which the collector reads as no value
	memset((void *)at, 0, size);
	return at;
}

EXPORT(rt_frame_pop) u32 rt_frame_pop(u32 size) {
	frames_sp -= size;
	u32 at = (u32)frames + frames_sp;
	if (frames_sp == 0) {
		// The last frame: the call it was in is made again, for real
		MODE = M_RUN;
		REASON = R_NONE;
	}
	return at;
}

EXPORT(rt_frames_size) u32 rt_frames_size(void) { return frames_sp; }
EXPORT(rt_frames_at) u32 rt_frames_at(void) { return (u32)frames; }

// Frames of tasks that do not have the turn (tasks.c)
void tasks_roots(void (*mark)(Value));
// Values the runtime keeps (errors.c, text.c)
void errors_roots(void (*mark)(Value));
void methods_roots(void (*mark)(Value));

// ---- Mark ----

#define STACK_MAX (1 << 15) // more is traced again from the heap
static u32 mark_stack[STACK_MAX];
static u32 msp;
static int overflowed;

static int in_heap(u32 p) { return p >= heap_lo && p < heap_top && (p & 7) == 0; }

static void mark_ptr(u32 p) {
	if (!in_heap(p)) {
		return;
	}
	Hdr *h = (Hdr *)p;
	if (h->type == T_FREE || (h->flags & F_MARK)) {
		return;
	}
	h->flags |= F_MARK;
	switch (h->type) {
	case T_ARRAY:
	case T_OBJECT:
	case T_FUNC:
	case T_CELL:
	case T_ROPE:
	case T_SHAPE:
	case T_INDEX:
		break;
	default:
		return; // it holds nothing: a text, a buffer (its array traces it)
	}
	if (msp < STACK_MAX) {
		mark_stack[msp++] = p;
	} else {
		overflowed = 1;
	}
}

static void mark_value(Value v) {
	if (is_heap(v)) {
		mark_ptr((u32)(v & PAYLOAD));
	}
}

static void mark_values(Value *vs, u32 n) {
	for (u32 i = 0; i < n; i++) {
		mark_value(vs[i]);
	}
}

static void trace(Hdr *h) {
	switch (h->type) {
	case T_ARRAY: {
		Array *a = (Array *)h;
		if (a->buf) {
			mark_ptr((u32)a->buf);
			mark_values(a->buf->items, a->len);
		}
		break;
	}
	case T_OBJECT: {
		Object *o = (Object *)h;
		if (o->slots) {
			mark_ptr((u32)o->slots);
			mark_values(o->slots->items, o->len);
		}
		break;
	}
	case T_FUNC: {
		Func *f = (Func *)h;
		mark_ptr((u32)f->name);
		mark_values(f->ups, f->nups);
		break;
	}
	case T_CELL:
		mark_value(((Cell *)h)->value);
		break;
	case T_ROPE: {
		Rope *r = (Rope *)h;
		if (r->left) {
			mark_ptr((u32)r->left);
			mark_ptr((u32)r->right);
		}
		if (r->flat) {
			mark_ptr((u32)r->flat);
		}
		break;
	}
	case T_SHAPE: {
		Shape *s = (Shape *)h;
		mark_ptr((u32)s->type);
		mark_ptr((u32)s->of);
		mark_ptr((u32)s->shown);
		if (s->keys) {
			mark_ptr((u32)s->keys - 8);
			for (u32 i = 0; i < s->nkeys; i++) {
				mark_ptr((u32)s->keys[i]);
			}
		}
		break;
	}
	case T_INDEX: {
		// A table of (key, position) pairs in a buffer: aux says nothing,
		// the buffer is the first word
		Buf **table = (Buf **)(h + 1);
		if (*table) {
			mark_ptr((u32)*table);
			Value *items = (*table)->items;
			u32 n = ((*table)->h.size - 8) / 8;
			for (u32 i = 0; i < n; i++) {
				mark_value(items[i]);
			}
		}
		break;
	}
	}
}

static void drain(void) {
	for (;;) {
		while (msp) {
			trace((Hdr *)mark_stack[--msp]);
		}
		if (!overflowed) {
			return;
		}
		// What did not fit in the stack: every marked object is traced
		// again, which reaches what it holds
		overflowed = 0;
		for (u32 p = heap_lo; p < heap_top; p += ((Hdr *)p)->size) {
			if (((Hdr *)p)->flags & F_MARK) {
				trace((Hdr *)p);
				while (msp) {
					trace((Hdr *)mark_stack[--msp]);
				}
			}
		}
	}
}

// ---- Collect ----

// free_run frees what the sweep found dead, zeros: a frozen program keeps
// the memory that is not as it started, and freed memory is as it was.
static void free_run(u32 at, u32 size) {
	memset((void *)(at + sizeof(Free)), 0, size - sizeof(Free));
	put_free(at, size);
}

EXPORT(rt_collect) void rt_collect(void) {
	collections++;
	msp = 0;
	overflowed = 0;
	// Everything that is never freed holds what it holds
	for (u32 p = heap_lo; p < heap_top; p += ((Hdr *)p)->size) {
		Hdr *h = (Hdr *)p;
		if (h->flags & F_PERM) {
			h->flags |= F_MARK;
			trace(h);
		}
	}
	for (u32 i = 0; i < nshapes; i++) {
		trace(&all_shapes[i]->h);
	}
	// The frames hold registers and states: a word that is a heap value
	// is a register
	mark_values((Value *)frames, frames_sp / 8);
	mark_values(globals, nglobals);
	mark_values(pins, npins);
	tasks_roots(mark_value);
	errors_roots(mark_value);
	methods_roots(mark_value);
	drain();

	// Sweep, joining free neighbours
	positions_forget();
	for (u32 i = 0; i < CLASSES; i++) {
		free_lists[i] = 0;
	}
	free_large = 0;
	used = 0;
	u32 run = 0, runsize = 0;
	for (u32 p = heap_lo; p < heap_top;) {
		Hdr *h = (Hdr *)p;
		u32 size = h->size;
		if (h->type != T_FREE && (h->flags & F_MARK)) {
			h->flags &= ~F_MARK;
			used += size;
			if (runsize) {
				free_run(run, runsize);
				runsize = 0;
			}
		} else {
			if (!runsize) {
				run = p;
			}
			runsize += size;
		}
		p += size;
	}
	if (runsize) {
		if (run + runsize == heap_top) {
			memset((void *)run, 0, runsize);
			heap_top = run; // the end is given back to the bump
		} else {
			free_run(run, runsize);
		}
	}
	next_gc = used * 2 > MIN_GC ? used * 2 : MIN_GC;
}

// After a collection, whether the program may go on. When what is alive
// is past the limit, it goes on all the same: the allocation that asked
// for the collection fails as it asks again (gc_room), nothing allocated
// since, where attempt can catch it.
EXPORT(rt_after_collect) u32 rt_after_collect(u32 more) {
	if (more > wanted) {
		wanted = more;
	}
	// Too little room is less than what was asked for and a sixteenth
	// of the limit: past that, collections would follow one another and
	// free next to nothing each, the program crawling to its end
	collected = used;
	tight = limit && used + wanted + limit / 16 > limit;
	if (tight) {
		wanted = 0;
		return 1;
	}
	if (used + wanted > next_gc) {
		next_gc = used + wanted + MIN_GC;
	}
	wanted = 0;
	return 1;
}

EXPORT(rt_used) u64 rt_used(void) { return used; }
EXPORT(rt_collections) u64 rt_collections(void) { return collections; }

// Values the host keeps across calls of the program: a handle is an index
// in a table of pins that are never unpinned in order.
EXPORT(rt_init) void rt_init(u32 lo) {
	heap_lo = heap_top = (lo + 7) & ~7u;
	heap_end = __builtin_wasm_memory_size(0) * 65536;
	if (heap_end < heap_lo) {
		heap_end = heap_lo;
	}
	next_gc = MIN_GC;
	MODE = M_RUN;
	REASON = R_NONE;
}

// A place in memory for the host to write into: a text it hands over.
static u8 *scratch;
static u32 scratch_cap;

EXPORT(rt_scratch) u32 rt_scratch(u32 n) {
	if (n > scratch_cap) {
		u32 cap = scratch_cap ? scratch_cap : 4096;
		while (cap < n) {
			cap *= 2;
		}
		rt_inhibit(1);
		Buf *b = gc_alloc(T_BUF, 8 + cap);
		rt_inhibit(0);
		b->h.flags |= F_PERM;
		if (scratch) {
			((Hdr *)scratch - 1)->flags &= ~F_PERM;
		}
		scratch = (u8 *)b->items;
		scratch_cap = cap;
	}
	return (u32)scratch;
}

// The frames of a failure that ended the program: dropped.
EXPORT(rt_frames_reset) void rt_frames_reset(void) { frames_sp = 0; }

// For tasks.c: the frames of the task that unwound, and putting another's
// back.
u8 *frames_data(u32 *size) {
	*size = frames_sp;
	return frames;
}
void frames_set(const u8 *data, u32 size) {
	frames_sp = 0;
	u32 at = rt_frame_push(size);
	memcpy((void *)at, data, size);
}
void frames_clear(void) { frames_sp = 0; }

// Where the heap ends: what a frozen program keeps of the memory.
EXPORT(rt_heap_top) u32 rt_heap_top(void) { return heap_top; }
