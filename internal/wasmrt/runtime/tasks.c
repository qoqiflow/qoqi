// Tasks: each has a stack of frames of its own while it does not have the
// turn. A task gives the turn by unwinding (R_YIELD), like a collection
// does; the host puts its frames aside here (rt_task_save), where the
// collector sees them, and takes another's back (rt_task_load) to rewind
// it. The scheduler is the host's (internal/wasmrt/tasks.go).
#include "rt.h"

void text_roots(void (*mark)(Value));
void equal_roots(void (*mark)(Value));
void natives_roots(void (*mark)(Value));
u8 *frames_data(u32 *size);
void frames_set(const u8 *data, u32 size);
void frames_clear(void);

typedef struct {
	Value fn;    // what it runs, until it ends
	Buf *frames; // where it is, while it does not have the turn
	u32 size;
	u32 used;
} Task;

#define MAX_TASKS 16384
static Task tasks[MAX_TASKS];
static u32 ntasks; // one past the highest slot used

EXPORT(rt_task_new) void rt_task_new(u32 slot, Value fn) {
	if (slot < MAX_TASKS) {
		tasks[slot].fn = fn;
		tasks[slot].size = 0;
		tasks[slot].used = 1;
		if (slot >= ntasks) {
			ntasks = slot + 1;
		}
	}
}

EXPORT(rt_task_save) void rt_task_save(u32 slot) {
	u32 size;
	u8 *data = frames_data(&size);
	Task *t = &tasks[slot];
	if (!t->frames || ((t->frames->h.size - 8) < size)) {
		rt_inhibit(1);
		Buf *b = gc_alloc(T_BUF, 8 + size);
		rt_inhibit(0);
		b->h.flags |= F_PERM;
		if (t->frames) {
			t->frames->h.flags &= ~F_PERM;
		}
		t->frames = b;
	}
	memcpy(t->frames->items, data, size);
	t->size = size;
	frames_clear();
}

EXPORT(rt_task_load) void rt_task_load(u32 slot) {
	Task *t = &tasks[slot];
	frames_set(t->frames ? (const u8 *)t->frames->items : NULLPTR, t->size);
	t->size = 0;
}

EXPORT(rt_task_free) void rt_task_free(u32 slot) {
	Task *t = &tasks[slot];
	if (t->frames) {
		t->frames->h.flags &= ~F_PERM;
	}
	t->frames = NULLPTR;
	t->fn = V_NULL;
	t->size = 0;
	t->used = 0;
}

void tasks_roots(void (*mark)(Value)) {
	text_roots(mark);
	equal_roots(mark);
	natives_roots(mark);
	for (u32 i = 0; i < ntasks; i++) {
		if (!tasks[i].used) {
			continue;
		}
		mark(tasks[i].fn);
		if (tasks[i].frames) {
			Value *words = tasks[i].frames->items;
			for (u32 j = 0; j < tasks[i].size / 8; j++) {
				mark(words[j]);
			}
		}
	}
}
