# The runtime that lives in the WebAssembly module of a program. The .wasm
# is committed, so building qoqi needs no C compiler; run `make` here after
# changing a .c file, with clang 18 and wasm-ld: the CI checks that the
# committed .wasm is what they build to (.github/workflows/ci.yml).
CLANG ?= clang
CFLAGS = --target=wasm32 -O2 -nostdlib -fno-builtin -ffreestanding -mbulk-memory \
	-Wall -Wextra -Wno-unused-parameter -std=c11
LDFLAGS = -Wl,--no-entry -Wl,--export=__heap_base -Wl,--export-memory \
	-Wl,--global-base=1024 -Wl,-z,stack-size=262144 -Wl,--allow-undefined-file=host.syms

SOURCES = heap.c values.c text.c errors.c ops.c methods.c tasks.c natives.c cast.c strings.c

# One translation unit, so that the small functions every file calls
# (string_of, object_of...) are inlined everywhere
runtime.wasm: $(SOURCES) rt.h host.syms
	printf '#include "%s"\n' $(SOURCES) > all.c
	$(CLANG) $(CFLAGS) $(LDFLAGS) -o $@ all.c
	rm all.c
