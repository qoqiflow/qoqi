// Failures: what stops the program, and what defer and attempt see of it.
//
// A failure sets MODE to unwind with R_THROW: every function on the way
// returns, telling rt_trace where it was, unless it has a handler there
// (a defer), which takes the failure (rt_catch) and passes it on when its
// cleanup is done (rt_rethrow).
#include "rt.h"

typedef struct {
	u32 kind;
	Text msg;
	u32 trace[64];
	u32 reps[64]; // how many times more each came in a row: a recursion
	u32 ntrace;  // positions kept, innermost first
	u32 frames;  // how many there were
} Failure;

static Failure current;
static Failure pending[64];
static u32 npending;
static Value fail_value; // a failure as a value, for attempt

static void set_message(Failure *f, const u8 *msg, u32 len) {
	f->msg.len = 0;
	text_put(&f->msg, msg, len);
}

static void start(u32 kind) {
	current.kind = kind;
	current.ntrace = 0;
	current.frames = 0;
	MODE = M_UNWIND;
	REASON = R_THROW;
}

Value fail(u32 kind, const char *msg) {
	set_message(&current, (const u8 *)msg, cstrlen(msg));
	start(kind);
	return 0;
}

Value failf(u32 kind, const char *fmt, ...) {
	__builtin_va_list ap;
	__builtin_va_start(ap, fmt);
	Text *t = &current.msg;
	t->len = 0;
	for (const char *p = fmt; *p; p++) {
		if (*p != '%') {
			text_put(t, p, 1);
			continue;
		}
		switch (*++p) {
		case 's': {
			const char *s = __builtin_va_arg(ap, const char *);
			text_str(t, s);
			break;
		}
		case 'S': {
			String *s = __builtin_va_arg(ap, String *);
			if (s) {
				text_put(t, s->data, s->len);
			}
			break;
		}
		case 'd':
			text_int(t, __builtin_va_arg(ap, i64));
			break;
		case 'u':
			text_int(t, __builtin_va_arg(ap, u32));
			break;
		case 'T': {
			u32 len;
			const char *name = type_name(__builtin_va_arg(ap, Value), &len);
			text_put(t, name, len);
			break;
		}
		case '%':
			text_put(t, "%", 1);
			break;
		}
	}
	__builtin_va_end(ap);
	start(kind);
	return 0;
}

// The program unwinds to have its memory collected: where it is is noted
// on the way, for the failure it is if what is alive is past the limit.
Value signal_gc(void) {
	current.ntrace = 0;
	current.frames = 0;
	MODE = M_UNWIND;
	REASON = R_GC;
	return 0;
}

// The program is past its limit, after a collection: the failure is where
// the collection was asked for.
void fail_where_collected(u32 kind, const char *msg, u32 used, u32 wanted, u32 limit) {
	u32 ntrace = current.ntrace, frames = current.frames;
	failf(kind, msg, used, wanted, limit);
	current.ntrace = ntrace;
	current.frames = frames;
}

// A function the failure passes through: where it was.
EXPORT(rt_trace) void rt_trace(u32 pos) {
	if (REASON != R_THROW && REASON != R_TRACE && REASON != R_YIELD && REASON != R_GC && REASON != R_STOP) {
		return;
	}
	if (current.ntrace > 0 && current.trace[current.ntrace - 1] == pos) {
		current.reps[current.ntrace - 1]++;
	} else if (current.ntrace < 64) {
		current.reps[current.ntrace] = 0;
		current.trace[current.ntrace++] = pos;
	}
	current.frames++;
}

static void copy(Failure *dst, Failure *src) {
	dst->kind = src->kind;
	dst->msg.len = 0;
	text_put(&dst->msg, src->msg.data, src->msg.len);
	dst->ntrace = src->ntrace;
	dst->frames = src->frames;
	for (u32 i = 0; i < src->ntrace; i++) {
		dst->trace[i] = src->trace[i];
		dst->reps[i] = src->reps[i];
	}
}

// A handler takes the failure: the program goes on there, the failure put
// aside until the handler passes it on. Where the handler is counts as a
// place the failure went through.
EXPORT(rt_catch) void rt_catch(u32 pos) {
	rt_trace(pos);
	if (npending < 64) {
		copy(&pending[npending++], &current);
	}
	MODE = M_RUN;
	REASON = R_NONE;
}

EXPORT(rt_rethrow) Value rt_rethrow(void) {
	if (!npending) {
		return fail(K_OTHER, "RETHROW without a failure to pass on");
	}
	copy(&current, &pending[--npending]);
	MODE = M_UNWIND;
	REASON = R_THROW;
	return 0;
}

// The program asks to end (std.os.exit): nothing catches it.
EXPORT(rt_exit) Value rt_exit(void) {
	MODE = M_UNWIND;
	REASON = R_EXIT;
	return 0;
}

// For the host: the failure.
EXPORT(rt_fail_kind) u32 rt_fail_kind(void) { return current.kind; }
EXPORT(rt_fail_msg) u32 rt_fail_msg(void) { return (u32)current.msg.data; }
EXPORT(rt_fail_msg_len) u32 rt_fail_msg_len(void) { return current.msg.len; }
EXPORT(rt_fail_ntrace) u32 rt_fail_ntrace(void) { return current.ntrace; }
EXPORT(rt_fail_frames) u32 rt_fail_frames(void) { return current.frames; }
EXPORT(rt_fail_trace) u32 rt_fail_trace(u32 i) { return i < current.ntrace ? current.trace[i] : 0; }
EXPORT(rt_fail_reps) u32 rt_fail_reps(u32 i) { return i < current.ntrace ? current.reps[i] : 0; }

// For the host: a failure of its own doing (a native refused its
// arguments), with its message in memory.
EXPORT(rt_fail) Value rt_fail(u32 kind, const u8 *msg, u32 len) {
	set_message(&current, msg, len);
	start(kind);
	return 0;
}

// For the host: it ends the failure itself (attempt took it).
EXPORT(rt_clear) void rt_clear(void) {
	MODE = M_RUN;
	REASON = R_NONE;
}

void errors_roots(void (*mark)(Value)) { mark(fail_value); }

// ---- Failures the generated code raises ----

EXPORT(rt_overflow) Value rt_overflow(void) { return fail(K_ARITH, "integer overflow"); }

// The guards (wasmgen/guard.go): calls nested too deep fail, as any
// failure; the program out of fuel, or interrupted, stops.
EXPORT(rt_too_deep) Value rt_too_deep(void) { return failf(K_DEPTH, "stack overflow: max call depth %u exceeded", DEPTH_LIMIT); }
IMPORT(host, refuel) i64 host_refuel(void);

// The program used up its slice of fuel: the host gives the next (it
// returns 0, and the program goes on), or none, and it stops (1).
EXPORT(rt_no_fuel) Value rt_no_fuel(void) {
	if (!STOP) {
		i64 more = host_refuel();
		if (more > 0) {
			FUEL = more - 1;
			return 0;
		}
	}
	if (STOP) {
		fail(K_INTERRUPTED, "interrupted");
	} else {
		fail(K_BUDGET, "the program ran for more than the steps it may");
	}
	REASON = R_STOP;
	return 1;
}
EXPORT(rt_div_zero) Value rt_div_zero(void) { return fail(K_ARITH, "division by zero"); }
EXPORT(rt_panic) Value rt_panic(Value text) {
	String *s = string_of(text);
	if (s) {
		set_message(&current, s->data, s->len);
	} else {
		set_message(&current, (const u8 *)"panic", 5);
	}
	start(K_PANIC);
	return 0;
}

// ---- attempt: a failure kept as a value ----

static Failure protected_failure;

// The function attempt ran failed, and its handler took the failure: it
// is kept for std.result.failure.
EXPORT(rt_protect_failed) void rt_protect_failed(void) {
	if (npending) {
		copy(&protected_failure, &pending[--npending]);
	}
}

EXPORT(rt_prot_kind) u32 rt_prot_kind(void) { return protected_failure.kind; }
EXPORT(rt_prot_msg) u32 rt_prot_msg(void) { return (u32)protected_failure.msg.data; }
EXPORT(rt_prot_msg_len) u32 rt_prot_msg_len(void) { return protected_failure.msg.len; }
EXPORT(rt_prot_ntrace) u32 rt_prot_ntrace(void) { return protected_failure.ntrace; }
EXPORT(rt_prot_trace) u32 rt_prot_trace(u32 i) { return i < protected_failure.ntrace ? protected_failure.trace[i] : 0; }
EXPORT(rt_prot_reps) u32 rt_prot_reps(u32 i) { return i < protected_failure.ntrace ? protected_failure.reps[i] : 0; }
EXPORT(rt_prot_clear) void rt_prot_clear(void) { protected_failure.kind = 0; }

// ---- The calls in progress: the program unwinds, every function
// noting where it is, and comes back ----

EXPORT(rt_start_trace) Value rt_start_trace(void) {
	current.ntrace = 0;
	current.frames = 0;
	MODE = M_UNWIND;
	REASON = R_TRACE;
	return 0;
}

// A task gives the turn: the program unwinds, every function noting where
// it is (for a deadlock, which says where the tasks wait).
EXPORT(rt_yield) Value rt_yield(void) {
	current.ntrace = 0;
	current.frames = 0;
	MODE = M_UNWIND;
	REASON = R_YIELD;
	return 0;
}
