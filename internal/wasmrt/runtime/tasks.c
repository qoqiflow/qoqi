// Tasks: each has a stack of frames of its own while it does not have
// the turn (see docs/internals/wasm.md). Not written yet.
#include "rt.h"

void text_roots(void (*mark)(Value));
void equal_roots(void (*mark)(Value));
void natives_roots(void (*mark)(Value));

void tasks_roots(void (*mark)(Value)) {
	text_roots(mark);
	equal_roots(mark);
	natives_roots(mark);
}
