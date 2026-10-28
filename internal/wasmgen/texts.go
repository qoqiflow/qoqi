package wasmgen

import "github.com/qoqiflow/qoqi/internal/ir"

// joinTexts makes one join of a chain of them: "The " + subject + " " +
// verb is one text made, not three, each copying the one before. A link
// of the chain is an ADD of two texts whose result only the next uses,
// in the same block, its parts not written in between.
func (g *gen) joinTexts(f *lfn) {
	uses := map[int]int{}
	defs := map[int]int{}
	for _, b := range f.blocks {
		for _, in := range b.insts {
			for _, a := range in.args {
				if !a.isConst() {
					uses[a.reg]++
				}
			}
			if in.dest != 0 {
				defs[in.dest]++
			}
		}
	}
	isJoin := func(in *inst) bool {
		return in.k == kBin && in.op == ir.OpAdd && len(in.args) == 2 &&
			g.typeOf(f, in.args[0]) == "String" && g.typeOf(f, in.args[1]) == "String"
	}
	const most = 6 // what rt_cat takes
	for _, b := range f.blocks {
		parts := map[int][]arg{} // a join's dest: what it joins
		at := map[int]int{}      // where it is
		var out []*inst
		for _, in := range b.insts {
			if isJoin(in) {
				left := in.args[0]
				var joined []arg
				if p, ok := parts[left.reg]; ok && !left.isConst() && uses[left.reg] == 1 && defs[left.reg] == 1 &&
					len(p) < most && !f.captured[left.reg] && !writtenSince(out, at[left.reg], p) {
					joined = append(append([]arg(nil), p...), in.args[1])
					out[at[left.reg]] = nil // what it joined is joined here
				} else {
					joined = []arg{in.args[0], in.args[1]}
				}
				captured := false
				for _, a := range joined {
					captured = captured || (!a.isConst() && f.captured[a.reg])
				}
				if in.dest != 0 && !f.captured[in.dest] && !captured {
					parts[in.dest] = joined
					at[in.dest] = len(out)
				}
				if len(joined) > 2 {
					args := []arg{raw(len(joined))}
					args = append(args, joined...)
					for len(args) < most+1 {
						args = append(args, v(valueNull))
					}
					in = &inst{k: kRT, dest: in.dest, name: "rt_cat", args: args, pos: in.pos}
				}
			}
			out = append(out, in)
		}
		b.insts = b.insts[:0]
		for _, in := range out {
			if in != nil {
				b.insts = append(b.insts, in)
			}
		}
	}
}

// writtenSince says whether an instruction after from writes a register
// of the parts.
func writtenSince(out []*inst, from int, parts []arg) bool {
	for _, in := range out[from+1:] {
		if in == nil || in.dest == 0 {
			continue
		}
		for _, p := range parts {
			if !p.isConst() && p.reg == in.dest {
				return true
			}
		}
	}
	return false
}
