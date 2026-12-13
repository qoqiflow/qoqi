package flows

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/qoqiflow/qoqi/internal/ast"
	"github.com/qoqiflow/qoqi/internal/resolve"
	"github.com/qoqiflow/qoqi/internal/token"
)

// QueueUse is the call of an open step that a queue of the project
// carries out, `reserve(order) by flow.queue("warehouse")`, or through a
// constant that is one.
type QueueUse struct {
	Step  string // the open step, as declared: shop.reserve
	Queue string
	Undo  string // the step that undoes it, `by warehouse undo release`, if one does
	At    token.Token
}

// OpenQueues are the calls of open steps whose carrier is a queue known
// where the program is written: flow.queue("name"), a Queue literal, the
// same with .within(...), or a constant that is one of those. Read from
// the program as it is parsed or as it is lowered. A carrier known only
// when the program runs, a field of the flow, is not among them.
func OpenQueues(prog *ast.Program) []QueueUse {
	consts := map[string]*ast.ConstDecl{}
	steps := map[string]*ast.FnDecl{}
	var fns []*ast.FnDecl
	for _, decl := range prog.Decls {
		switch d := decl.(type) {
		case *ast.ConstDecl:
			consts[d.Name] = d
			consts[lastPart(d.Name)] = d
		case *ast.FnDecl:
			fns = append(fns, d)
			if d.Open {
				steps[d.Name] = d
				if d.CopyOf != "" {
					steps[d.CopyOf] = d
				}
			}
		case *ast.ImplDecl:
			fns = append(fns, d.Methods...)
		}
	}
	var uses []QueueUse
	for _, fn := range fns {
		if fn.Body == nil || ast.InLibrary(fn.Module) {
			continue
		}
		ast.Walk(fn.Body, func(e ast.Expr) {
			call, ok := e.(*ast.CallExpr)
			if !ok || call.By == nil {
				return
			}
			queue, ok := queueOf(call.By, consts, 0)
			if !ok {
				return
			}
			step := calleeName(call)
			if i := strings.Index(step, "$"); i > 0 {
				// The copy made for its carrier: reserve$std.flow.Queue
				step = step[:i]
			}
			if decl := steps[step]; decl != nil {
				step = decl.Name
				if decl.CopyOf != "" {
					step = decl.CopyOf
				}
			}
			uses = append(uses, QueueUse{Step: step, Queue: queue, Undo: undoOf(call.By), At: call.By.Token()})
		}, func(ast.Stmt) {})
	}
	return uses
}

// queueOf is the name of the queue a carrier is, when it is written so.
func queueOf(e ast.Expr, consts map[string]*ast.ConstDecl, depth int) (string, bool) {
	if depth > 50 {
		return "", false
	}
	switch v := e.(type) {
	case *ast.Ident:
		if decl := consts[v.Name]; decl != nil {
			return queueOf(decl.Value, consts, depth+1)
		}
	case *ast.StructInitExpr:
		if lastPart(v.Name) == "Queue" {
			return textOf(v.Fields["name"])
		}
	case *ast.CallExpr:
		switch callee := v.Func.(type) {
		case *ast.Ident:
			// What a constant is made by once lowered: __const.warehouse()
			if strings.HasPrefix(callee.Name, resolve.ConstantPrefix) {
				if decl := consts[strings.TrimPrefix(callee.Name, resolve.ConstantPrefix)]; decl != nil {
					return queueOf(decl.Value, consts, depth+1)
				}
			}
			if lastPart(callee.Name) == "queue" && len(v.Args) == 1 {
				return textOf(v.Args[0])
			}
			if lastPart(callee.Name) == "undone" && len(v.Args) == 2 {
				return queueOf(v.Args[0], consts, depth+1)
			}
		case *ast.MemberExpr:
			if callee.Name == "queue" && len(v.Args) == 1 {
				return textOf(v.Args[0])
			}
			if callee.Name == "within" {
				return queueOf(callee.Expr, consts, depth+1)
			}
			if callee.Name == "undone" && len(v.Args) == 2 {
				return queueOf(v.Args[0], consts, depth+1)
			}
		}
	}
	return "", false
}

// undoOf is the step that undoes a call by a queue, `undo release` after
// its carrier, as its name is written there.
func undoOf(e ast.Expr) string {
	call, ok := e.(*ast.CallExpr)
	if !ok || len(call.Args) != 2 || lastPart(calleeName(call)) != "undone" {
		return ""
	}
	if step, ok := call.Args[1].(*ast.Ident); ok {
		return step.Name
	}
	return ""
}

func textOf(e ast.Expr) (string, bool) {
	if lit, ok := e.(*ast.Literal); ok && lit.Kind == "string" {
		return lit.Value, true
	}
	return "", false
}

func calleeName(call *ast.CallExpr) string {
	switch callee := call.Func.(type) {
	case *ast.Ident:
		return callee.Name
	case *ast.MemberExpr:
		return callee.Name
	}
	return ""
}

// checkOpenQueues says the calls of open steps by a queue the project
// does not declare (F0012).
func (c *checker) checkOpenQueues(prog *ast.Program, declared map[string]bool, queues []string) {
	for _, use := range OpenQueues(prog) {
		if declared[use.Queue] {
			continue
		}
		name := lastPart(use.Step)
		suggestion := `Declare it in the project's qoqi.json: "queues": {"` + use.Queue + `": {"url": "env:` + strings.ToUpper(use.Queue) + `_URL", "secret": "env:` + strings.ToUpper(use.Queue) + `_SECRET"}}`
		if len(queues) > 0 {
			suggestion = "The project declares " + strings.Join(queues, ", ") + "; or declare " + strconv.Quote(use.Queue) + " in its qoqi.json"
		}
		c.stageError(use.At, ErrUnknownQueue, fmt.Sprintf("%s is carried out by the queue %s, which the project does not declare", name, use.Queue), suggestion)
	}
}
