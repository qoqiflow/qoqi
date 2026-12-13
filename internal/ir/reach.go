package ir

// ShowMethod and EqualMethod are the methods the runtime itself calls: how
// a value of a type that implements Show is written when another value
// holding it is printed, and how one that implements Equal is compared.
const (
	ShowMethod  = "__shown"
	EqualMethod = "__equal"
)

// Reachable is the functions the program can come to run, in their
// order: main, the entries (the run of a flow, a migration, a step of the
// application), what they name, what that names, and so on; a method
// found on a value when the program runs (OpGetMethod) reaches the method
// of that name of every type. A program without main is kept whole.
func Reachable(prog *Program) []*Function {
	byName := make(map[string]*Function, len(prog.Functions))
	for _, fn := range prog.Functions {
		byName[fn.Name] = fn
	}
	if _, ok := byName["main"]; !ok {
		return prog.Functions
	}
	methods := map[string][]*Function{}
	for _, m := range prog.Methods {
		if fn, ok := byName[m.Func]; ok {
			methods[m.Name] = append(methods[m.Name], fn)
		}
	}
	seen := map[*Function]bool{}
	var work []*Function
	reach := func(fn *Function) {
		if fn != nil && !seen[fn] {
			seen[fn] = true
			work = append(work, fn)
		}
	}
	reach(byName["main"])
	for _, fn := range prog.Functions {
		if fn.Entry {
			reach(fn)
		}
	}
	for _, fn := range methods[ShowMethod] {
		reach(fn)
	}
	for _, fn := range methods[EqualMethod] {
		reach(fn)
	}
	for len(work) > 0 {
		fn := work[len(work)-1]
		work = work[:len(work)-1]
		for _, b := range fn.Blocks {
			for _, in := range b.Instructions {
				for _, op := range in.Operands {
					if c, ok := op.(Constant); ok {
						if s, ok := c.Val.(string); ok {
							reach(byName[s])
						}
					}
				}
				if in.Op == OpGetMethod && len(in.Operands) == 2 {
					if c, ok := in.Operands[1].(Constant); ok {
						name, _ := c.Val.(string)
						for _, m := range methods[name] {
							reach(m)
						}
					}
				}
			}
		}
	}
	var kept []*Function
	for _, fn := range prog.Functions {
		if seen[fn] {
			kept = append(kept, fn)
		}
	}
	return kept
}
