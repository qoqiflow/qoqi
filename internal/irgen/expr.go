package irgen

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/qoqiflow/qoqi/internal/ast"
	"github.com/qoqiflow/qoqi/internal/ir"
	"github.com/qoqiflow/qoqi/internal/resolve"
	"github.com/qoqiflow/qoqi/internal/types"
)

// compileExpr compiles an expression and returns the register containing the result
func (fc *FunctionCompiler) compileExpr(expr ast.Expr) (reg *ir.Register) {
	if expr == nil {
		return nil
	}
	fc.setPos(expr)
	defer func() {
		if descriptor, copyArray := fc.gen.typeInfo.ArrayViews[expr]; copyArray {
			fc.setPos(expr)
			if descriptor != "" {
				cast := fc.builder.CreateMov(ir.Constant{Val: CastIntrinsic, Type: "FuncRef"})
				desc := fc.builder.CreateMov(ir.Constant{Val: descriptor, Type: "String"})
				reg = fc.builder.CreateCall(cast, reg, desc)
			}
			snapshot := fc.builder.CreateMov(ir.Constant{Val: "__array_copy", Type: "FuncRef"})
			reg = fc.builder.CreateCall(snapshot, reg)
		}
		fc.noteType(reg, fc.gen.typeInfo.Types[expr])
	}()

	switch e := expr.(type) {
	case *ast.Literal:
		return fc.compileLiteral(e)
	case *ast.Ident:
		return fc.compileIdent(e)
	case *ast.BinaryExpr:
		return fc.compileBinaryExpr(e)
	case *ast.UnaryExpr:
		return fc.compileUnaryExpr(e)
	case *ast.CallExpr:
		return fc.compileCallExpr(e)
	case *ast.IndexExpr:
		return fc.compileIndexExpr(e)
	case *ast.MemberExpr:
		return fc.compileMemberExpr(e)
	case *ast.ArrayLiteralExpr:
		return fc.compileArrayLiteral(e)
	case *ast.StructInitExpr:
		return fc.compileStructInit(e)
	case *ast.FnExpr:
		return fc.compileLambda(e)
	case *ast.CastExpr:
		return fc.compileCastExpr(e)
	case *ast.TypeTestExpr:
		return fc.compileTypeTest(e)
	case *ast.VariantExpr:
		return fc.compileVariant(e)
	case *ast.VariantTestExpr:
		return fc.compileVariantTest(e)
	case *ast.VariantFieldExpr:
		value := fc.compileExpr(e.Expr)
		fc.setPos(e)
		dest := fc.builder.NewRegister()
		fc.builder.Emit(ir.OpGetField, dest, value, ir.Constant{Val: variantField(e.Index), Type: "String"})
		return dest
	case *ast.BlockExpr:
		return fc.compileBlockExpr(e)
	case *ast.CondExpr:
		return fc.compileCondExpr(e)
	default:
		// Unsupported expression type
		fc.gen.errorAt(expr, ErrUnsupportedConstruct, "Unsupported expression type in IR generation", "")
		return fc.builder.NewRegister()
	}
}

// compileLiteral compiles a literal value
func (fc *FunctionCompiler) compileLiteral(lit *ast.Literal) *ir.Register {
	var val interface{}
	var typeRef string

	switch lit.Kind {
	case "int":
		intVal, _ := strconv.ParseInt(lit.Value, 10, 64)
		val = intVal
		typeRef = "Int"
	case "float":
		floatVal, _ := strconv.ParseFloat(lit.Value, 64)
		val = floatVal
		typeRef = "Float"
	case "string":
		val = lit.Value
		typeRef = "String"
	case "bool":
		val = lit.Value == "true"
		typeRef = "Bool"
	case "null":
		val = nil
		typeRef = "Null"
	default:
		val = lit.Value
		typeRef = "Unknown"
	}

	constant := ir.Constant{Val: val, Type: ir.TypeRef(typeRef)}
	return fc.builder.CreateMov(constant)
}

// compileIdent compiles an identifier
func (fc *FunctionCompiler) compileIdent(ident *ast.Ident) *ir.Register {
	// Check if it's a local variable
	if reg, ok := fc.lookup(ident.Name); ok {
		// A later operand can call a closure that replaces this cell.
		// Keep the value at the point the expression reads it.
		if fc.gen.captureInfo.IsEscaped(fc.gen.resolveTable.Defs[ident]) {
			return fc.builder.CreateMov(reg)
		}
		return reg
	}

	// Check if it's a captured variable (upvalue)
	if upvalIdx, ok := fc.upvalues[ident.Name]; ok {
		return fc.builder.CreateLoadUpvalue(upvalIdx)
	}

	// Must be a global function reference
	if _, ok := fc.gen.funcs[ident.Name]; !ok {
		fc.gen.errorAt(ident, ErrNotAValue,
			fmt.Sprintf("'%s' cannot be used as a value", ident.Name),
			"Only variables and functions can be used in expressions")
	}
	return fc.builder.CreateMov(ir.Constant{Val: ident.Name, Type: "FuncRef"})
}

// compileBinaryExpr compiles a binary expression
func (fc *FunctionCompiler) compileBinaryExpr(expr *ast.BinaryExpr) *ir.Register {
	switch expr.Op {
	case "=":
		return fc.compileAssignment(expr)
	case "&&", "||", "??":
		return fc.compileShortCircuit(expr)
	case ast.SafeAccessOp:
		return fc.compileSafeAccess(expr)
	}
	if base, ok := ast.CompoundOp(expr.Op); ok {
		return fc.compileCompoundAssignment(expr, base)
	}

	left := fc.compileExpr(expr.Left)
	right := fc.compileExpr(expr.Right)
	fc.setPos(expr)

	dest := fc.builder.NewRegister()

	switch expr.Op {
	case "+":
		fc.builder.Emit(ir.OpAdd, dest, left, right)
	case "-":
		fc.builder.Emit(ir.OpSub, dest, left, right)
	case "*":
		fc.builder.Emit(ir.OpMul, dest, left, right)
	case "/":
		fc.builder.Emit(ir.OpDiv, dest, left, right)
	case "%":
		fc.builder.Emit(ir.OpMod, dest, left, right)
	case "&", "|", "^", "<<", ">>":
		fc.builder.Emit(arithmeticOps[expr.Op], dest, left, right)
	case "==":
		fc.builder.Emit(ir.OpEq, dest, left, right)
	case "!=":
		fc.builder.Emit(ir.OpNeq, dest, left, right)
	case "<":
		fc.builder.Emit(ir.OpLt, dest, left, right)
	case "<=":
		fc.builder.Emit(ir.OpLte, dest, left, right)
	case ">":
		fc.builder.Emit(ir.OpGt, dest, left, right)
	case ">=":
		fc.builder.Emit(ir.OpGte, dest, left, right)
	default:
		fc.gen.errorAt(expr, ErrUnsupportedConstruct, "Unsupported binary operator: "+expr.Op, "")
	}

	return dest
}

// compileShortCircuit compiles &&, || and ??. The right operand is only
// evaluated when the left one does not already decide the result.
//
//	result = left
//	br <needs right>, rhs, end
//	rhs: result = right; jmp end
//	end:
func (fc *FunctionCompiler) compileShortCircuit(expr *ast.BinaryExpr) *ir.Register {
	left := fc.compileExpr(expr.Left)
	fc.setPos(expr)

	// The result register is written on both paths
	result := fc.builder.CreateMov(left)
	fc.varRegs[result.ID] = true

	rhsBlock := fc.builder.NewBlock()
	endBlock := fc.builder.NewBlock()

	switch expr.Op {
	case "&&":
		fc.builder.CreateBr(result, rhsBlock, endBlock)
	case "||":
		fc.builder.CreateBr(result, endBlock, rhsBlock)
	case "??":
		null := fc.builder.CreateMov(ir.Constant{Val: nil, Type: "Null"})
		isNull := fc.builder.NewRegister()
		fc.builder.Emit(ir.OpEq, isNull, result, null)
		fc.builder.CreateBr(isNull, rhsBlock, endBlock)
	}

	fc.builder.SetBlock(rhsBlock)
	right := fc.compileExpr(expr.Right)
	fc.builder.Emit(ir.OpMov, result, right)
	fc.builder.CreateJmp(endBlock)

	fc.builder.SetBlock(endBlock)
	return result
}

// compileSafeAccess compiles `value?.member`: null if the value is null,
// otherwise the access, in which the value goes by a name of its own.
func (fc *FunctionCompiler) compileSafeAccess(expr *ast.BinaryExpr) *ir.Register {
	value := fc.compileExpr(expr.Left)
	fc.setPos(expr)

	result := fc.builder.CreateMov(ir.Constant{Val: nil, Type: "Null"})
	isNull := fc.builder.NewRegister()
	fc.builder.Emit(ir.OpEq, isNull, value, result)

	accessBlock := fc.builder.NewBlock()
	endBlock := fc.builder.NewBlock()
	fc.builder.CreateBr(isNull, endBlock, accessBlock)

	fc.builder.SetBlock(accessBlock)
	// The value may be a variable that the access assigns: keep what it
	// was when it was tested
	held := fc.builder.NewRegister()
	fc.builder.Emit(ir.OpMov, held, value)
	if holder := ast.SafeHolder(expr); holder != nil {
		fc.declare(holder.Name, held)
	}
	access := fc.compileExpr(expr.Right)
	fc.builder.Emit(ir.OpMov, result, access)
	fc.builder.CreateJmp(endBlock)

	fc.builder.SetBlock(endBlock)
	return result
}

// compileTry compiles `value?`: the value of a Result or of an optional,
// or a return from the function with what stands for "none". A Result
// that is a failure is returned as it is: a value of Result<T, E> without
// a T in it is a Result<U, E> as well.
func (fc *FunctionCompiler) compileTry(expr *ast.UnaryExpr) *ir.Register {
	value := fc.compileExpr(expr.Expr)
	fc.setPos(expr)

	leaveBlock := fc.builder.NewBlock()
	goOnBlock := fc.builder.NewBlock()
	failed := fc.builder.NewRegister()
	how := fc.gen.typeInfo.Tries[expr]
	ends := how == types.TryEnd || how == types.TryEndDescribed
	isResult := how == types.TryResult || ends
	if isResult {
		fn := fc.builder.CreateMov(ir.Constant{Val: TypeTestIntrinsic, Type: "FuncRef"})
		desc := fc.builder.CreateMov(ir.Constant{Val: "{" + types.ResultEnum + ".Err}", Type: "String"})
		fc.builder.Emit(ir.OpMov, failed, fc.builder.CreateCall(fn, value, desc))
	} else {
		null := fc.builder.CreateMov(ir.Constant{Val: nil, Type: "Null"})
		fc.builder.Emit(ir.OpEq, failed, value, null)
	}
	fc.builder.CreateBr(failed, leaveBlock, goOnBlock)

	fc.builder.SetBlock(leaveBlock)
	if ends {
		// In main: the program stops here, as a panic stops it, the
		// reason being the message. Defers run as they do for a panic
		reason := fc.builder.NewRegister()
		fc.builder.Emit(ir.OpGetField, reason, value, ir.Constant{Val: variantField(0), Type: "String"})
		if how == types.TryEndDescribed {
			reason = fc.builder.CreateCall(fc.builder.CreateGetMethod(reason, "describe"), reason)
		}
		fc.setPos(expr)
		fc.builder.CreateCall(fc.builder.CreateMov(ir.Constant{Val: "panic", Type: "FuncRef"}), reason)
		fc.builder.CreateRet(value)
	} else {
		fc.emitReturn(value)
	}

	fc.builder.SetBlock(goOnBlock)
	if !isResult {
		return value
	}
	dest := fc.builder.NewRegister()
	fc.builder.Emit(ir.OpGetField, dest, value, ir.Constant{Val: variantField(0), Type: "String"})
	return dest
}

// compileUnwrap compiles `value!`: the value of an optional or of a
// Result that succeeded, or the program stops here as a panic stops it,
// defers run and all, saying what was missing.
func (fc *FunctionCompiler) compileUnwrap(expr *ast.UnaryExpr) *ir.Register {
	value := fc.compileExpr(expr.Expr)
	fc.setPos(expr)

	stopBlock := fc.builder.NewBlock()
	goOnBlock := fc.builder.NewBlock()
	missing := fc.builder.NewRegister()
	how := fc.gen.typeInfo.Tries[expr]
	isResult := how == types.TryEnd || how == types.TryEndDescribed
	if isResult {
		fn := fc.builder.CreateMov(ir.Constant{Val: TypeTestIntrinsic, Type: "FuncRef"})
		desc := fc.builder.CreateMov(ir.Constant{Val: "{" + types.ResultEnum + ".Err}", Type: "String"})
		fc.builder.Emit(ir.OpMov, missing, fc.builder.CreateCall(fn, value, desc))
	} else {
		null := fc.builder.CreateMov(ir.Constant{Val: nil, Type: "Null"})
		fc.builder.Emit(ir.OpEq, missing, value, null)
	}
	fc.builder.CreateBr(missing, stopBlock, goOnBlock)

	fc.builder.SetBlock(stopBlock)
	var args []ir.Value
	if isResult {
		reason := fc.builder.NewRegister()
		fc.builder.Emit(ir.OpGetField, reason, value, ir.Constant{Val: variantField(0), Type: "String"})
		if how == types.TryEndDescribed {
			reason = fc.builder.CreateCall(fc.builder.CreateGetMethod(reason, "describe"), reason)
		}
		args = []ir.Value{fc.builder.CreateMov(ir.Constant{Val: "'!' found a failure:", Type: "String"}), reason}
	} else {
		args = []ir.Value{fc.builder.CreateMov(ir.Constant{Val: "'!' found null where a value was expected", Type: "String"})}
	}
	fc.setPos(expr)
	fc.builder.CreateCall(fc.builder.CreateMov(ir.Constant{Val: "panic", Type: "FuncRef"}), args...)
	fc.builder.CreateRet(value)

	fc.builder.SetBlock(goOnBlock)
	if !isResult {
		return value
	}
	dest := fc.builder.NewRegister()
	fc.builder.Emit(ir.OpGetField, dest, value, ir.Constant{Val: variantField(0), Type: "String"})
	return dest
}

// compileAssignment compiles `target = value` for variables, array elements
// and struct fields.
func (fc *FunctionCompiler) compileAssignment(expr *ast.BinaryExpr) *ir.Register {
	switch target := expr.Left.(type) {
	case *ast.Ident:
		value := fc.compileExpr(expr.Right)
		fc.setPos(expr)
		if reg, ok := fc.lookup(target.Name); ok {
			fc.builder.Emit(ir.OpMov, reg, value)
		} else if upvalIdx, ok := fc.upvalues[target.Name]; ok {
			fc.builder.CreateStoreUpvalue(upvalIdx, value)
		} else {
			fc.gen.errorAt(target, ErrInvalidAssignment,
				fmt.Sprintf("cannot assign to '%s'", target.Name),
				"Only variables declared with 'let' can be assigned to")
		}
		return value

	case *ast.IndexExpr:
		arr := fc.compileExpr(target.Expr)
		index := fc.compileExpr(target.Index)
		value := fc.compileExpr(expr.Right)
		fc.setPos(expr)
		fc.builder.Emit(ir.OpSetIndex, nil, arr, index, value)
		return value

	case *ast.MemberExpr:
		obj := fc.compileExpr(target.Expr)
		value := fc.compileExpr(expr.Right)
		fc.setPos(expr)
		fc.builder.Emit(ir.OpSetField, nil, obj, ir.Constant{Val: target.Name, Type: "String"}, value)
		return value
	}

	fc.gen.errorAt(expr.Left, ErrInvalidAssignment, "invalid assignment target",
		"Only variables, fields and array elements can be assigned to")
	return fc.builder.NewRegister()
}

var arithmeticOps = map[string]ir.OpType{
	"+": ir.OpAdd,
	"-": ir.OpSub,
	"*": ir.OpMul,
	"/": ir.OpDiv,
	"%": ir.OpMod,
	"&": ir.OpBitAnd, "|": ir.OpBitOr, "^": ir.OpBitXor, "<<": ir.OpShl, ">>": ir.OpShr,
}

// compileCompoundAssignment compiles `target op= value`. The target is
// evaluated once: in `xs[next()] += 1`, next() is called a single time.
func (fc *FunctionCompiler) compileCompoundAssignment(expr *ast.BinaryExpr, op string) *ir.Register {
	irOp := arithmeticOps[op]

	switch target := expr.Left.(type) {
	case *ast.Ident:
		if reg, ok := fc.lookup(target.Name); ok {
			current := fc.compileIdent(target)
			value := fc.compileExpr(expr.Right)
			fc.setPos(expr)
			fc.builder.Emit(irOp, reg, current, value)
			return reg
		}
		if upvalIdx, ok := fc.upvalues[target.Name]; ok {
			current := fc.builder.CreateLoadUpvalue(upvalIdx)
			value := fc.compileExpr(expr.Right)
			fc.setPos(expr)
			result := fc.builder.NewRegister()
			fc.builder.Emit(irOp, result, current, value)
			fc.builder.CreateStoreUpvalue(upvalIdx, result)
			return result
		}
		fc.gen.errorAt(target, ErrInvalidAssignment,
			fmt.Sprintf("cannot assign to '%s'", target.Name),
			"Only variables declared with 'let' can be assigned to")

	case *ast.IndexExpr:
		arr := fc.compileExpr(target.Expr)
		index := fc.compileExpr(target.Index)
		fc.setPos(target)
		current := fc.builder.NewRegister()
		fc.builder.Emit(ir.OpGetIndex, current, arr, index)

		value := fc.compileExpr(expr.Right)
		fc.setPos(expr)
		result := fc.builder.NewRegister()
		fc.builder.Emit(irOp, result, current, value)
		fc.builder.Emit(ir.OpSetIndex, nil, arr, index, result)
		return result

	case *ast.MemberExpr:
		obj := fc.compileExpr(target.Expr)
		fc.setPos(target)
		current := fc.builder.CreateGetField(obj, target.Name)

		value := fc.compileExpr(expr.Right)
		fc.setPos(expr)
		result := fc.builder.NewRegister()
		fc.builder.Emit(irOp, result, current, value)
		fc.builder.Emit(ir.OpSetField, nil, obj, ir.Constant{Val: target.Name, Type: "String"}, result)
		return result

	default:
		fc.gen.errorAt(expr.Left, ErrInvalidAssignment, "invalid assignment target",
			"Only variables, fields and array elements can be assigned to")
	}
	return fc.builder.NewRegister()
}

// compileUnaryExpr compiles a unary expression
func (fc *FunctionCompiler) compileUnaryExpr(expr *ast.UnaryExpr) *ir.Register {
	// A negative number literal is one constant. This is also the only way
	// to write the smallest Int: its magnitude alone is not an Int.
	if lit, ok := expr.Expr.(*ast.Literal); ok && expr.Op == "-" && (lit.Kind == "int" || lit.Kind == "float") {
		negative := *lit
		negative.Value = "-" + lit.Value
		return fc.compileLiteral(&negative)
	}

	if expr.Op == ast.TryOp {
		return fc.compileTry(expr)
	}
	if expr.Op == ast.UnwrapOp {
		return fc.compileUnwrap(expr)
	}

	operand := fc.compileExpr(expr.Expr)
	fc.setPos(expr)
	dest := fc.builder.NewRegister()

	switch expr.Op {
	case "-":
		fc.builder.Emit(ir.OpNeg, dest, operand)
	case "!":
		fc.builder.Emit(ir.OpNot, dest, operand)
	case "~":
		// Every bit turned: what differs from a number that is all ones
		ones := fc.builder.CreateMov(ir.Constant{Val: int64(-1), Type: "Int"})
		fc.builder.Emit(ir.OpBitXor, dest, operand, ones)
	default:
		fc.gen.errorAt(expr, ErrUnsupportedConstruct, "Unsupported unary operator: "+expr.Op, "")
	}

	return dest
}

// compileCastExpr compiles `value as Type`. The type checker has decided
// whether the cast can fail; only then is a runtime check emitted.
func (fc *FunctionCompiler) compileCastExpr(expr *ast.CastExpr) *ir.Register {
	value := fc.compileExpr(expr.Expr)

	descriptor, checked := fc.gen.typeInfo.Casts[expr]
	if !checked {
		return value
	}

	fc.setPos(expr)
	fn := fc.builder.CreateMov(ir.Constant{Val: CastIntrinsic, Type: "FuncRef"})
	desc := fc.builder.CreateMov(ir.Constant{Val: descriptor, Type: "String"})
	if expr.Self != nil {
		// The type is read from the type arguments self carries
		return fc.builder.CreateCall(fn, value, desc, fc.compileIdent(expr.Self))
	}
	return fc.builder.CreateCall(fn, value, desc)
}

// compileTypeTest compiles `value is Type` to a call of the type test
// intrinsic with the description of the type computed by the type checker.
func (fc *FunctionCompiler) compileTypeTest(expr *ast.TypeTestExpr) *ir.Register {
	value := fc.compileExpr(expr.Expr)
	fc.setPos(expr)

	descriptor, ok := fc.gen.typeInfo.Tests[expr]
	if !ok {
		fc.gen.errorAt(expr, ErrUnsupportedConstruct, "this type test cannot be compiled", "")
		return fc.builder.NewRegister()
	}

	fn := fc.builder.CreateMov(ir.Constant{Val: TypeTestIntrinsic, Type: "FuncRef"})
	desc := fc.builder.CreateMov(ir.Constant{Val: descriptor, Type: "String"})
	if expr.Self != nil {
		return fc.builder.CreateCall(fn, value, desc, fc.compileIdent(expr.Self))
	}
	return fc.builder.CreateCall(fn, value, desc)
}

// compileCallExpr compiles a function or method call
func (fc *FunctionCompiler) compileCallExpr(expr *ast.CallExpr) *ir.Register {
	if member, ok := expr.Func.(*ast.MemberExpr); ok {
		if how, structName := fc.gen.resolveMethod(member.Expr, member.Name); how != dispatchField {
			return fc.compileMethodCall(expr, member, how, structName)
		}
	}

	// A constant that is made once: its function is only run the first time
	if ident, ok := expr.Func.(*ast.Ident); ok && len(expr.Args) == 0 && (strings.HasPrefix(ident.Name, resolve.ConstantPrefix) || strings.HasPrefix(ident.Name, resolve.VariablePrefix)) {
		fc.setPos(expr)
		dest := fc.builder.NewRegister()
		fc.builder.Emit(ir.OpOnce, dest, ir.Constant{Val: ident.Name, Type: "FuncRef"})
		return dest
	}

	// The length of an array or a text is one instruction, not a call
	if ident, ok := expr.Func.(*ast.Ident); ok && len(expr.Args) == 1 && isLengthFunction(ident.Name) {
		if _, hidden := fc.lookup(ident.Name); !hidden {
			value := fc.lengthReceiver(expr.Args[0])
			fc.setPos(expr)
			dest := fc.builder.NewRegister()
			fc.builder.Emit(ir.OpLen, dest, value)
			return dest
		}
	}

	fn := fc.compileExpr(expr.Func)
	args := fc.compileArgs(expr)
	fc.setPos(expr)
	return fc.builder.CreateCall(fn, args...)
}

// isLengthFunction reports whether a function gives the length of an
// array or of a text: the builtin, or one of the standard library's two
// functions written with it, strings.len and arrays.len, which is generic
// and so has one name per type it is used with.
func isLengthFunction(name string) bool {
	return name == resolve.LengthFunction ||
		name == "std.strings.len" || ast.IsCopyOf(name, "std.arrays.len")
}

// compileMethodCall compiles `receiver.method(args)`. The receiver is passed
// as `self`. When the receiver's struct is known the method's function is
// called directly; when only a trait is known, the value is asked: it
// carries the name of its type, and the method is that type's.
func (fc *FunctionCompiler) compileMethodCall(expr *ast.CallExpr, member *ast.MemberExpr, how dispatch, structName string) *ir.Register {
	if how == dispatchStatic && len(expr.Args) == 0 && fc.gen.isLengthMethod(structName, member.Name) {
		receiver := fc.lengthReceiver(member.Expr)
		fc.setPos(member)
		// items.len(): the length of an array or a text is one instruction
		dest := fc.builder.NewRegister()
		fc.builder.Emit(ir.OpLen, dest, receiver)
		return dest
	}

	receiver := fc.compileExpr(member.Expr)
	fc.setPos(member)
	if how == dispatchStatic && len(expr.Args) == 1 && fc.gen.forwarded(structName, member.Name) == resolve.PushFunction {
		// items.push(value): one instruction, like the length
		value := fc.compileExpr(expr.Args[0])
		fc.setPos(expr)
		fc.builder.Emit(ir.OpPush, nil, receiver, value)
		return fc.builder.CreateMov(ir.Constant{Val: nil, Type: "Null"})
	}

	var fn *ir.Register
	if target := fc.gen.forwarded(structName, member.Name); how == dispatchStatic && target != "" {
		// A method of the library that is a function under another name
		fn = fc.builder.CreateMov(ir.Constant{Val: target, Type: "FuncRef"})
	} else if how == dispatchStatic {
		fn = fc.builder.CreateMov(ir.Constant{Val: methodIRName(structName, member.Name), Type: "FuncRef"})
	} else {
		fn = fc.lookUpMethod(receiver, member.Name)
	}

	args := []ir.Value{receiver}
	for _, arg := range expr.Args {
		args = append(args, fc.compileExpr(arg))
	}
	fc.setPos(expr)
	return fc.builder.CreateCall(fn, args...)
}

// lookUpMethod finds a method on a value whose type is only known when
// the program runs. A struct or an enum value carries the name of its
// type, so it is asked (see ir.OpGetMethod). A number or a text carries
// nothing: when one of those types has a method of that name, the value is
// tested for being of that type first.
func (fc *FunctionCompiler) lookUpMethod(receiver *ir.Register, name string) *ir.Register {
	builtins := fc.gen.builtinOwners(name)
	if len(builtins) == 0 {
		return fc.builder.CreateGetMethod(receiver, name)
	}

	fn := fc.builder.NewRegister()
	endBlock := fc.builder.NewBlock()
	for _, builtin := range builtins {
		test := fc.builder.CreateMov(ir.Constant{Val: TypeTestIntrinsic, Type: "FuncRef"})
		described := strings.ToLower(builtin)
		if _, arrays := ast.IsArrayImpl(builtin); arrays {
			described = "[any]" // An array, whatever it holds
		}
		desc := fc.builder.CreateMov(ir.Constant{Val: described, Type: "String"})
		isIt := fc.builder.CreateCall(test, receiver, desc)

		foundBlock := fc.builder.NewBlock()
		nextBlock := fc.builder.NewBlock()
		fc.builder.CreateBr(isIt, foundBlock, nextBlock)

		fc.builder.SetBlock(foundBlock)
		fc.builder.Emit(ir.OpMov, fn, ir.Constant{Val: methodIRName(builtin, name), Type: "FuncRef"})
		fc.builder.CreateJmp(endBlock)

		fc.builder.SetBlock(nextBlock)
	}
	fc.builder.Emit(ir.OpMov, fn, fc.builder.CreateGetMethod(receiver, name))
	fc.builder.CreateJmp(endBlock)

	fc.builder.SetBlock(endBlock)
	return fn
}

// compileArgs compiles call arguments. When the callee is a known function
// with a variadic last parameter, the extra arguments are packed into an
// array, which is what the callee sees.
func (fc *FunctionCompiler) compileArgs(expr *ast.CallExpr) []ir.Value {
	decl := fc.calleeDecl(expr.Func)
	if decl == nil || !isVariadic(decl) {
		// An extern function with type parameters is given the codes of
		// the types the call is for before its arguments (see
		// types/reflect.go)
		codes := fc.gen.typeInfo.TypeCodes[expr]
		args := make([]ir.Value, 0, len(codes)+len(expr.Args))
		for _, code := range codes {
			args = append(args, fc.builder.CreateMov(ir.Constant{Val: code, Type: "String"}))
		}
		for _, arg := range expr.Args {
			args = append(args, fc.compileExpr(arg))
		}
		return args
	}

	fixed := len(decl.Params) - 1
	if fixed > len(expr.Args) {
		fixed = len(expr.Args)
	}

	args := make([]ir.Value, 0, fixed+1)
	for _, arg := range expr.Args[:fixed] {
		args = append(args, fc.compileExpr(arg))
	}
	return append(args, fc.compileArray(expr.Args[fixed:]))
}

// calleeDecl returns the declaration when the callee is a direct reference
// to a user-defined top-level function, and nil otherwise.
func (fc *FunctionCompiler) calleeDecl(callee ast.Expr) *ast.FnDecl {
	ident, ok := callee.(*ast.Ident)
	if !ok || resolve.IsBuiltin(ident.Name) {
		return nil // Builtins are variadic natively
	}
	if _, isLocal := fc.lookup(ident.Name); isLocal {
		return nil
	}
	if _, isUpvalue := fc.upvalues[ident.Name]; isUpvalue {
		return nil
	}
	return fc.gen.funcs[ident.Name]
}

func isVariadic(fn *ast.FnDecl) bool {
	if len(fn.Params) == 0 {
		return false
	}
	last := fn.Params[len(fn.Params)-1]
	return last.Type != nil && last.Type.Kind == ast.TypeVariadic
}

// A narrowed array need not escape for .len() or a scalar item read.
// Verify the receiver, and cast just the item read. Keep snapshot semantics
// whenever the index could run user code or an item could itself be mutable.
func (fc *FunctionCompiler) checkedArray(expr ast.Expr) *ir.Register {
	var value *ir.Register
	switch e := expr.(type) {
	case *ast.Ident:
		value = fc.compileIdent(e)
	case *ast.MemberExpr:
		value = fc.compileMemberExpr(e)
	default:
		return nil
	}
	fn := fc.builder.CreateMov(ir.Constant{Val: "__array_ref", Type: "FuncRef"})
	return fc.builder.CreateCall(fn, value)
}

func (fc *FunctionCompiler) lengthReceiver(expr ast.Expr) *ir.Register {
	if strings.HasPrefix(fc.gen.typeInfo.ArrayViews[expr], "[") {
		if value := fc.checkedArray(expr); value != nil {
			return value
		}
	}
	return fc.compileExpr(expr)
}

// compileIndexExpr compiles an index expression (array access)
func (fc *FunctionCompiler) compileIndexExpr(expr *ast.IndexExpr) *ir.Register {
	switch expr.Index.(type) {
	case *ast.Ident, *ast.Literal:
		descriptor := fc.gen.typeInfo.ArrayViews[expr.Expr]
		switch descriptor {
		case "[int]", "[float]", "[bool]", "[string]":
			if types.IsRange(fc.gen.typeInfo.Types[expr.Index]) {
				break
			}
			if arr := fc.checkedArray(expr.Expr); arr != nil {
				index := fc.compileExpr(expr.Index)
				fc.setPos(expr)
				item := fc.builder.NewRegister()
				fc.builder.Emit(ir.OpGetIndex, item, arr, index)
				cast := fc.builder.CreateMov(ir.Constant{Val: CastIntrinsic, Type: "FuncRef"})
				desc := fc.builder.CreateMov(ir.Constant{Val: descriptor[1 : len(descriptor)-1], Type: "String"})
				return fc.builder.CreateCall(cast, item, desc)
			}
		}
	}
	arr := fc.compileExpr(expr.Expr)
	index := fc.compileExpr(expr.Index)
	fc.setPos(expr)

	if types.IsRange(fc.gen.typeInfo.Types[expr.Index]) {
		// items[1..3]: a part of the array or the text, made by the
		// builtin from what the range is made of
		args := []ir.Value{arr}
		for _, field := range []string{"from", "to", "inclusive", "by"} {
			args = append(args, fc.builder.CreateGetField(index, field))
		}
		fn := fc.builder.CreateMov(ir.Constant{Val: resolve.SliceFunction, Type: "FuncRef"})
		return fc.builder.CreateCall(fn, args...)
	}

	dest := fc.builder.NewRegister()
	fc.builder.Emit(ir.OpGetIndex, dest, arr, index)
	return dest
}

// compileMemberExpr compiles a member access expression: a field of a
// struct, whatever its name.
func (fc *FunctionCompiler) compileMemberExpr(expr *ast.MemberExpr) *ir.Register {
	obj := fc.compileExpr(expr.Expr)
	fc.setPos(expr)
	return fc.builder.CreateGetField(obj, expr.Name)
}

// compileArrayLiteral compiles an array literal
func (fc *FunctionCompiler) compileArrayLiteral(expr *ast.ArrayLiteralExpr) *ir.Register {
	return fc.compileArray(expr.Elements)
}

// compileArray builds an array holding the given expressions in order
func (fc *FunctionCompiler) compileArray(elements []ast.Expr) *ir.Register {
	// Compile each element
	values := make([]ir.Value, len(elements))
	for i, elem := range elements {
		values[i] = fc.compileExpr(elem)
	}

	// Create array with capacity, then append each element
	dest := fc.builder.NewRegister()
	fc.builder.Emit(ir.OpNewArray, dest, ir.Constant{Val: len(elements), Type: "Int"})
	for _, value := range values {
		fc.builder.Emit(ir.OpPush, nil, dest, value)
	}

	return dest
}

// compileStructInit compiles a struct initialization. Fields are set by
// name, then the methods that need a runtime lookup are stored on the value.
func (fc *FunctionCompiler) compileStructInit(expr *ast.StructInitExpr) *ir.Register {
	// Map iteration order is random; sort for deterministic output
	names := make([]string, 0, len(expr.Fields))
	for name := range expr.Fields {
		names = append(names, name)
	}
	sort.Strings(names)

	values := make([]ir.Value, len(names))
	for i, name := range names {
		values[i] = fc.compileExpr(expr.Fields[name])
	}
	fc.setPos(expr)

	dest := fc.builder.CreateNewStruct(fc.gen.madeName(expr.Name, expr.Made))
	for i, name := range names {
		fc.builder.Emit(ir.OpSetField, nil, dest, ir.Constant{Val: name, Type: "String"}, values[i])
	}
	if expr.Self != nil {
		// Its type is read from the type arguments self carries
		fn := fc.builder.CreateMov(ir.Constant{Val: CarryIntrinsic, Type: "FuncRef"})
		desc := fc.builder.CreateMov(ir.Constant{Val: expr.SelfMade, Type: "String"})
		return fc.builder.CreateCall(fn, dest, desc, fc.compileIdent(expr.Self))
	}

	return dest
}

// madeName is the name an instruction that makes a value of a struct or
// an enum carries: the name of the type, or, when the value is of a
// generic type whose type arguments are all known here, the code of that
// type, which the value carries (see vm.MadeType): Box<Int>.
func (g *IRGenerator) madeName(name string, made *ast.Type) string {
	if made == nil || g.typeInfo.CodeOf == nil || made.Name != name {
		return name
	}
	if code := g.typeInfo.CodeOf(made); code != "" {
		return code
	}
	return name
}

// variantField is the name of the field holding the i-th value of an enum
// value.
func variantField(i int) string {
	return strconv.Itoa(i)
}

// compileVariant creates a value of an enum: an object carrying the name
// of the variant, with the values as fields "0", "1", ...
func (fc *FunctionCompiler) compileVariant(expr *ast.VariantExpr) *ir.Register {
	values := make([]ir.Value, len(expr.Args))
	for i, arg := range expr.Args {
		values[i] = fc.compileExpr(arg)
	}
	fc.setPos(expr)

	var made *ast.Type
	if len(expr.TypeArgs) > 0 {
		made = &ast.Type{BaseNode: expr.BaseNode, Kind: ast.TypeBasic, Name: expr.Enum, Generics: expr.TypeArgs}
	}
	dest := fc.builder.NewRegister()
	fc.builder.Emit(ir.OpNewVariant, dest, ir.Constant{Val: fc.gen.madeName(expr.Enum, made) + "." + expr.Variant, Type: "String"})
	for i, value := range values {
		fc.builder.Emit(ir.OpSetField, nil, dest, ir.Constant{Val: variantField(i), Type: "String"}, value)
	}

	return dest
}

// compileVariantTest asks whether a value is a given variant, with the
// same intrinsic as `value is Type`: the variant's name is what the value
// carries.
func (fc *FunctionCompiler) compileVariantTest(expr *ast.VariantTestExpr) *ir.Register {
	value := fc.compileExpr(expr.Expr)
	fc.setPos(expr)

	fn := fc.builder.CreateMov(ir.Constant{Val: TypeTestIntrinsic, Type: "FuncRef"})
	desc := fc.builder.CreateMov(ir.Constant{Val: "{" + expr.Enum + "." + expr.Variant + "}", Type: "String"})
	return fc.builder.CreateCall(fn, value, desc)
}

// noteType records what the type checker knows a register holds, when it
// is a number, a boolean or a text (see ir.Function.Types). A register
// seen with two types, or with any other, is left unknown: a variable
// that is an Int? holds an Int where it was narrowed, and null elsewhere.
func (fc *FunctionCompiler) noteType(reg *ir.Register, t types.Type) {
	if reg == nil || t == nil {
		return
	}
	if p, ok := t.(*types.PrimitiveType); ok && p.Name == types.PrimitiveVoid {
		// An assignment, which gives the register it assigned: what that
		// holds is said by its own expressions
		return
	}
	fn := fc.builder.Func
	if fn.Types == nil {
		fn.Types = map[int]string{}
	}
	name := ""
	if p, ok := t.(*types.PrimitiveType); ok {
		switch p.Name {
		case types.PrimitiveInt:
			name = "Int"
		case types.PrimitiveFloat:
			name = "Float"
		case types.PrimitiveBool:
			name = "Bool"
		case types.PrimitiveString:
			name = "String"
		}
	}
	if have, seen := fn.Types[reg.ID]; seen && have != name {
		name = ""
	}
	fn.Types[reg.ID] = name
}
