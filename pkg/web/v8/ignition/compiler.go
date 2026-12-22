package ignition

import (
	"fmt"
	"math"

	"godeep/pkg/web/v8/ast"
	"godeep/pkg/web/v8/value"
)

// CompileProgram compiles a top-level AST Program into an Ignition BytecodeArray.
func CompileProgram(prog *ast.Program) (*BytecodeArray, error) {
	c := newCompiler("<script>", nil, true)
	if err := c.compileStmts(prog.Body, true); err != nil {
		return nil, err
	}
	c.emit(OpReturn, 0, 0, 0, -1)
	return c.finish(), nil
}

// CompileFunction compiles a function's parameters and body into an Ignition BytecodeArray.
func CompileFunction(name string, params []string, body []ast.Stmt) (*BytecodeArray, error) {
	c := newCompiler(name, params, false)
	if err := c.compileStmts(body, false); err != nil {
		return nil, err
	}
	// Implicit `return undefined`
	c.emit(OpLdaUndefined, 0, 0, 0, -1)
	c.emit(OpReturn, 0, 0, 0, -1)
	return c.finish(), nil
}

type loopCtx struct {
	breakPatches    []int
	continuePatches []int
	continueTarget  int // -1 if patched later (for loop post)
}

type compiler struct {
	ba       *BytecodeArray
	isScript bool
	locals   map[string]int32
	nextReg  int32
	maxReg   int32
	nameIdx  map[string]int32
	loops    []*loopCtx
}

func newCompiler(name string, params []string, isScript bool) *compiler {
	c := &compiler{
		ba: &BytecodeArray{
			Name:   name,
			Params: params,
		},
		isScript: isScript,
		locals:   make(map[string]int32),
		nameIdx:  make(map[string]int32),
	}
	// Reserve registers 0..len(params)-1 for parameters.
	for _, p := range params {
		r := c.allocReg()
		c.locals[p] = r
	}
	return c
}

func (c *compiler) finish() *BytecodeArray {
	c.ba.NumRegs = int(c.maxReg)
	return c.ba
}

func (c *compiler) allocReg() int32 {
	r := c.nextReg
	c.nextReg++
	if c.nextReg > c.maxReg {
		c.maxReg = c.nextReg
	}
	return r
}

func (c *compiler) freeTemp(saved int32) {
	c.nextReg = saved
}

func (c *compiler) internName(s string) int32 {
	if idx, ok := c.nameIdx[s]; ok {
		return idx
	}
	idx := int32(len(c.ba.Names))
	c.ba.Names = append(c.ba.Names, s)
	c.nameIdx[s] = idx
	return idx
}

func (c *compiler) addConst(v value.Value) int32 {
	idx := int32(len(c.ba.Constants))
	c.ba.Constants = append(c.ba.Constants, v)
	return idx
}

func (c *compiler) allocBinaryFB() int32 {
	id := int32(c.ba.NumBinaryFB)
	c.ba.NumBinaryFB++
	return id
}

func (c *compiler) allocCompareFB() int32 {
	id := int32(c.ba.NumCompareFB)
	c.ba.NumCompareFB++
	return id
}

func (c *compiler) allocPropFB() int32 {
	id := int32(c.ba.NumPropFB)
	c.ba.NumPropFB++
	return id
}

func (c *compiler) allocCallFB() int32 {
	id := int32(c.ba.NumCallFB)
	c.ba.NumCallFB++
	return id
}

func (c *compiler) emit(op Opcode, a, b, cOp, fb int32) int {
	pc := len(c.ba.Code)
	c.ba.Code = append(c.ba.Code, Instruction{Op: op, A: a, B: b, C: cOp, FBSlot: fb})
	return pc
}

func (c *compiler) patchJump(pc, target int) {
	c.ba.Code[pc].A = int32(target)
}

func (c *compiler) compileStmts(stmts []ast.Stmt, keepLastValue bool) error {
	// Hoist function declarations first (standard JS hoisting).
	for _, s := range stmts {
		if fd, ok := s.(*ast.FuncDecl); ok {
			if err := c.compileFuncDecl(fd); err != nil {
				return err
			}
		}
	}
	if keepLastValue && len(stmts) == 0 {
		c.emit(OpLdaUndefined, 0, 0, 0, -1)
		return nil
	}
	for i, s := range stmts {
		if _, ok := s.(*ast.FuncDecl); ok {
			continue
		}
		isLast := keepLastValue && i == len(stmts)-1
		if err := c.compileStmt(s, isLast); err != nil {
			return err
		}
	}
	return nil
}

func (c *compiler) compileFuncDecl(fd *ast.FuncDecl) error {
	sub, err := CompileFunction(fd.Name, fd.Params, fd.Body)
	if err != nil {
		return err
	}
	subIdx := int32(len(c.ba.SubFuncs))
	c.ba.SubFuncs = append(c.ba.SubFuncs, sub)
	c.ba.HasClosures = true
	c.emit(OpCreateClosure, subIdx, 0, 0, -1)
	if c.isScript {
		c.emit(OpStaGlobal, c.internName(fd.Name), 0, 0, -1)
	} else {
		r, ok := c.locals[fd.Name]
		if !ok {
			r = c.allocReg()
			c.locals[fd.Name] = r
		}
		c.emit(OpStar, r, 0, 0, -1)
	}
	return nil
}

func (c *compiler) compileStmt(s ast.Stmt, keepVal bool) error {
	switch st := s.(type) {
	case *ast.BlockStmt:
		return c.compileStmts(st.Body, keepVal)

	case *ast.ExprStmt:
		return c.compileExpr(st.Expr)

	case *ast.VarDeclList:
		for _, d := range st.Decls {
			if d.Init != nil {
				if err := c.compileExpr(d.Init); err != nil {
					return err
				}
			} else {
				c.emit(OpLdaUndefined, 0, 0, 0, -1)
			}
			if c.isScript {
				c.emit(OpStaGlobal, c.internName(d.Name), 0, 0, -1)
			} else {
				r, ok := c.locals[d.Name]
				if !ok {
					r = c.allocReg()
					c.locals[d.Name] = r
				}
				c.emit(OpStar, r, 0, 0, -1)
			}
		}
		return nil

	case *ast.ReturnStmt:
		if st.Arg != nil {
			if err := c.compileExpr(st.Arg); err != nil {
				return err
			}
		} else {
			c.emit(OpLdaUndefined, 0, 0, 0, -1)
		}
		c.emit(OpReturn, 0, 0, 0, -1)
		return nil

	case *ast.IfStmt:
		if err := c.compileExpr(st.Cond); err != nil {
			return err
		}
		jFalse := c.emit(OpJumpIfFalse, 0, 0, 0, -1)
		if err := c.compileStmt(st.Then, keepVal); err != nil {
			return err
		}
		if st.Else != nil {
			jEnd := c.emit(OpJump, 0, 0, 0, -1)
			c.patchJump(jFalse, len(c.ba.Code))
			if err := c.compileStmt(st.Else, keepVal); err != nil {
				return err
			}
			c.patchJump(jEnd, len(c.ba.Code))
		} else {
			c.patchJump(jFalse, len(c.ba.Code))
		}
		return nil

	case *ast.WhileStmt:
		loopStart := len(c.ba.Code)
		lc := &loopCtx{continueTarget: loopStart}
		c.loops = append(c.loops, lc)
		if err := c.compileExpr(st.Cond); err != nil {
			return err
		}
		jExit := c.emit(OpJumpIfFalse, 0, 0, 0, -1)
		if err := c.compileStmt(st.Body, false); err != nil {
			return err
		}
		c.emit(OpJumpLoop, int32(loopStart), 0, 0, -1)
		exitPC := len(c.ba.Code)
		c.patchJump(jExit, exitPC)
		for _, bp := range lc.breakPatches {
			c.patchJump(bp, exitPC)
		}
		c.loops = c.loops[:len(c.loops)-1]
		return nil

	case *ast.DoWhileStmt:
		loopStart := len(c.ba.Code)
		lc := &loopCtx{continueTarget: -1}
		c.loops = append(c.loops, lc)
		if err := c.compileStmt(st.Body, false); err != nil {
			return err
		}
		condPC := len(c.ba.Code)
		for _, cp := range lc.continuePatches {
			c.patchJump(cp, condPC)
		}
		if err := c.compileExpr(st.Cond); err != nil {
			return err
		}
		jExit := c.emit(OpJumpIfFalse, 0, 0, 0, -1)
		c.emit(OpJumpLoop, int32(loopStart), 0, 0, -1)
		exitPC := len(c.ba.Code)
		c.patchJump(jExit, exitPC)
		for _, bp := range lc.breakPatches {
			c.patchJump(bp, exitPC)
		}
		c.loops = c.loops[:len(c.loops)-1]
		return nil

	case *ast.ForStmt:
		if st.Init != nil {
			if err := c.compileStmt(st.Init, false); err != nil {
				return err
			}
		}
		loopStart := len(c.ba.Code)
		lc := &loopCtx{continueTarget: -1}
		c.loops = append(c.loops, lc)
		jExit := -1
		if st.Cond != nil {
			if err := c.compileExpr(st.Cond); err != nil {
				return err
			}
			jExit = c.emit(OpJumpIfFalse, 0, 0, 0, -1)
		}
		if err := c.compileStmt(st.Body, false); err != nil {
			return err
		}
		postPC := len(c.ba.Code)
		for _, cp := range lc.continuePatches {
			c.patchJump(cp, postPC)
		}
		if st.Post != nil {
			if err := c.compileExpr(st.Post); err != nil {
				return err
			}
		}
		c.emit(OpJumpLoop, int32(loopStart), 0, 0, -1)
		exitPC := len(c.ba.Code)
		if jExit >= 0 {
			c.patchJump(jExit, exitPC)
		}
		for _, bp := range lc.breakPatches {
			c.patchJump(bp, exitPC)
		}
		c.loops = c.loops[:len(c.loops)-1]
		return nil

	case *ast.BreakStmt:
		if len(c.loops) == 0 {
			return fmt.Errorf("break outside loop")
		}
		lc := c.loops[len(c.loops)-1]
		pc := c.emit(OpJump, 0, 0, 0, -1)
		lc.breakPatches = append(lc.breakPatches, pc)
		return nil

	case *ast.ContinueStmt:
		if len(c.loops) == 0 {
			return fmt.Errorf("continue outside loop")
		}
		lc := c.loops[len(c.loops)-1]
		if lc.continueTarget >= 0 {
			c.emit(OpJumpLoop, int32(lc.continueTarget), 0, 0, -1)
		} else {
			pc := c.emit(OpJump, 0, 0, 0, -1)
			lc.continuePatches = append(lc.continuePatches, pc)
		}
		return nil

	case *ast.SwitchStmt:
		saved := c.nextReg
		discReg := c.allocReg()
		if err := c.compileExpr(st.Discriminant); err != nil {
			return err
		}
		c.emit(OpStar, discReg, 0, 0, -1)
		lc := &loopCtx{continueTarget: -1}
		c.loops = append(c.loops, lc)
		var bodyJumps []int
		defaultIdx := -1
		for i, cs := range st.Cases {
			if cs.Test == nil {
				defaultIdx = i
				continue
			}
			if err := c.compileExpr(cs.Test); err != nil {
				return err
			}
			c.emit(OpTestEqualStrict, discReg, 0, 0, c.allocCompareFB())
			bodyJumps = append(bodyJumps, c.emit(OpJumpIfTrue, 0, 0, 0, -1))
		}
		defJump := c.emit(OpJump, 0, 0, 0, -1)
		jumpIdx := 0
		for i, cs := range st.Cases {
			if i == defaultIdx {
				c.patchJump(defJump, len(c.ba.Code))
			} else {
				c.patchJump(bodyJumps[jumpIdx], len(c.ba.Code))
				jumpIdx++
			}
			if err := c.compileStmts(cs.Body, false); err != nil {
				return err
			}
		}
		exitPC := len(c.ba.Code)
		if defaultIdx < 0 {
			c.patchJump(defJump, exitPC)
		}
		for _, bp := range lc.breakPatches {
			c.patchJump(bp, exitPC)
		}
		c.loops = c.loops[:len(c.loops)-1]
		c.freeTemp(saved)
		return nil

	case *ast.TryStmt:
		c.ba.HasExceptions = true
		catchReg := int32(-1)
		if st.HasCatch && st.CatchParam != "" {
			if !c.isScript {
				r, ok := c.locals[st.CatchParam]
				if !ok {
					r = c.allocReg()
					c.locals[st.CatchParam] = r
				}
				catchReg = r
			}
		}
		enterPC := c.emit(OpEnterTry, 0, catchReg, 0, -1)
		if err := c.compileStmts(st.Try, false); err != nil {
			return err
		}
		c.emit(OpLeaveTry, 0, 0, 0, -1)
		jAfterCatch := c.emit(OpJump, 0, 0, 0, -1)
		c.patchJump(enterPC, len(c.ba.Code))
		if st.HasCatch {
			if c.isScript && st.CatchParam != "" {
				c.emit(OpStaGlobal, c.internName(st.CatchParam), 0, 0, -1)
			}
			if err := c.compileStmts(st.Catch, false); err != nil {
				return err
			}
		}
		c.patchJump(jAfterCatch, len(c.ba.Code))
		if len(st.Finally) > 0 {
			if err := c.compileStmts(st.Finally, false); err != nil {
				return err
			}
		}
		return nil

	case *ast.ThrowStmt:
		c.ba.HasExceptions = true
		if err := c.compileExpr(st.Arg); err != nil {
			return err
		}
		c.emit(OpThrow, 0, 0, 0, -1)
		return nil

	case *ast.ClassDecl:
		// Lower class to constructor function + prototype methods.
		var ctorParams []string
		var ctorBody []ast.Stmt
		if st.Constructor != nil {
			ctorParams = st.Constructor.Params
			ctorBody = st.Constructor.Body
		}
		fd := &ast.FuncDecl{Name: st.Name, Params: ctorParams, Body: ctorBody}
		if err := c.compileFuncDecl(fd); err != nil {
			return err
		}
		if len(st.Methods) > 0 {
			saved := c.nextReg
			clsReg := c.allocReg()
			protoReg := c.allocReg()
			if err := c.compileIdentLoad(st.Name); err != nil {
				return err
			}
			c.emit(OpStar, clsReg, 0, 0, -1)
			c.emit(OpGetNamedProperty, clsReg, c.internName("prototype"), 0, c.allocPropFB())
			c.emit(OpStar, protoReg, 0, 0, -1)
			for _, m := range st.Methods {
				sub, err := CompileFunction(m.Name, m.Fn.Params, m.Fn.Body)
				if err != nil {
					return err
				}
				subIdx := int32(len(c.ba.SubFuncs))
				c.ba.SubFuncs = append(c.ba.SubFuncs, sub)
				c.emit(OpCreateClosure, subIdx, 0, 0, -1)
				c.emit(OpSetNamedProperty, protoReg, c.internName(m.Name), 0, c.allocPropFB())
			}
			c.freeTemp(saved)
		}
		return nil

	default:
		return fmt.Errorf("unsupported statement %T", s)
	}
}

func (c *compiler) compileIdentLoad(name string) error {
	if name == "undefined" {
		c.emit(OpLdaUndefined, 0, 0, 0, -1)
		return nil
	}
	if r, ok := c.locals[name]; ok {
		c.emit(OpLdar, r, 0, 0, -1)
		return nil
	}
	c.emit(OpLdaGlobal, c.internName(name), 0, 0, -1)
	return nil
}

func (c *compiler) compileIdentStore(name string) {
	if r, ok := c.locals[name]; ok {
		c.emit(OpStar, r, 0, 0, -1)
		return
	}
	c.emit(OpStaGlobal, c.internName(name), 0, 0, -1)
}

func (c *compiler) compileExpr(e ast.Expr) error {
	switch ex := e.(type) {
	case *ast.NumberLit:
		if ex.IsInt && ex.Int64 == 0 {
			c.emit(OpLdaZero, 0, 0, 0, -1)
		} else if ex.IsInt && ex.Int64 >= math.MinInt32 && ex.Int64 <= math.MaxInt32 {
			c.emit(OpLdaSmi, int32(ex.Int64), 0, 0, -1)
		} else {
			idx := c.addConst(value.FromNumber(ex.Value))
			c.emit(OpLdaConstant, idx, 0, 0, -1)
		}
		return nil

	case *ast.StringLit:
		idx := c.addConst(value.FromString(ex.Value))
		c.emit(OpLdaConstant, idx, 0, 0, -1)
		return nil

	case *ast.BoolLit:
		if ex.Value {
			c.emit(OpLdaTrue, 0, 0, 0, -1)
		} else {
			c.emit(OpLdaFalse, 0, 0, 0, -1)
		}
		return nil

	case *ast.NullLit:
		c.emit(OpLdaNull, 0, 0, 0, -1)
		return nil

	case *ast.ThisExpr:
		c.emit(OpLdaThis, 0, 0, 0, -1)
		return nil

	case *ast.Ident:
		return c.compileIdentLoad(ex.Name)

	case *ast.ArrayLit:
		saved := c.nextReg
		base := c.nextReg
		for _, el := range ex.Elements {
			r := c.allocReg()
			if err := c.compileExpr(el); err != nil {
				return err
			}
			c.emit(OpStar, r, 0, 0, -1)
		}
		c.emit(OpCreateArray, base, int32(len(ex.Elements)), 0, -1)
		c.freeTemp(saved)
		return nil

	case *ast.ObjectLit:
		saved := c.nextReg
		objReg := c.allocReg()
		c.emit(OpCreateObject, 0, 0, 0, -1)
		c.emit(OpStar, objReg, 0, 0, -1)
		for _, prop := range ex.Props {
			if prop.Computed != nil {
				keyReg := c.allocReg()
				if err := c.compileExpr(prop.Computed); err != nil {
					return err
				}
				c.emit(OpStar, keyReg, 0, 0, -1)
				if err := c.compileExpr(prop.Value); err != nil {
					return err
				}
				c.emit(OpSetKeyedProperty, objReg, keyReg, 0, -1)
			} else {
				if err := c.compileExpr(prop.Value); err != nil {
					return err
				}
				c.emit(OpSetNamedProperty, objReg, c.internName(prop.Key), 0, c.allocPropFB())
			}
		}
		c.emit(OpLdar, objReg, 0, 0, -1)
		c.freeTemp(saved)
		return nil

	case *ast.FuncExpr:
		sub, err := CompileFunction(ex.Name, ex.Params, ex.Body)
		if err != nil {
			return err
		}
		subIdx := int32(len(c.ba.SubFuncs))
		c.ba.SubFuncs = append(c.ba.SubFuncs, sub)
		c.ba.HasClosures = true
		c.emit(OpCreateClosure, subIdx, 0, 0, -1)
		return nil

	case *ast.UnaryExpr:
		if err := c.compileExpr(ex.Arg); err != nil {
			return err
		}
		switch ex.Op {
		case ast.TokNot:
			c.emit(OpLogicalNot, 0, 0, 0, -1)
		case ast.TokMinus:
			c.emit(OpNegate, 0, 0, 0, -1)
		case ast.TokPlus:
			c.emit(OpToNumber, 0, 0, 0, -1)
		case ast.TokBitNot:
			c.emit(OpBitwiseNot, 0, 0, 0, -1)
		case ast.TokTypeof:
			c.emit(OpTypeOf, 0, 0, 0, -1)
		case ast.TokVoid:
			c.emit(OpLdaUndefined, 0, 0, 0, -1)
		}
		return nil

	case *ast.UpdateExpr:
		id, ok := ex.Arg.(*ast.Ident)
		if !ok {
			return fmt.Errorf("update target must be identifier")
		}
		if err := c.compileIdentLoad(id.Name); err != nil {
			return err
		}
		saved := c.nextReg
		var oldReg int32
		if !ex.Prefix {
			oldReg = c.allocReg()
			c.emit(OpStar, oldReg, 0, 0, -1)
		}
		if ex.Op == ast.TokInc {
			c.emit(OpInc, 0, 0, 0, c.allocBinaryFB())
		} else {
			c.emit(OpDec, 0, 0, 0, c.allocBinaryFB())
		}
		c.compileIdentStore(id.Name)
		if !ex.Prefix {
			c.emit(OpLdar, oldReg, 0, 0, -1)
		}
		c.freeTemp(saved)
		return nil

	case *ast.BinaryExpr:
		// Fast Smi immediate specialization for `x + smi`, `x - smi`, `x * smi`.
		if nl, ok := ex.Right.(*ast.NumberLit); ok && nl.IsInt && nl.Int64 >= math.MinInt32 && nl.Int64 <= math.MaxInt32 {
			switch ex.Op {
			case ast.TokPlus:
				if err := c.compileExpr(ex.Left); err != nil {
					return err
				}
				c.emit(OpAddSmi, int32(nl.Int64), 0, 0, c.allocBinaryFB())
				return nil
			case ast.TokMinus:
				if err := c.compileExpr(ex.Left); err != nil {
					return err
				}
				c.emit(OpSubSmi, int32(nl.Int64), 0, 0, c.allocBinaryFB())
				return nil
			case ast.TokStar:
				if err := c.compileExpr(ex.Left); err != nil {
					return err
				}
				c.emit(OpMulSmi, int32(nl.Int64), 0, 0, c.allocBinaryFB())
				return nil
			}
		}
		saved := c.nextReg
		lhsReg := c.allocReg()
		if err := c.compileExpr(ex.Left); err != nil {
			return err
		}
		c.emit(OpStar, lhsReg, 0, 0, -1)
		if err := c.compileExpr(ex.Right); err != nil {
			return err
		}
		switch ex.Op {
		case ast.TokPlus:
			c.emit(OpAdd, lhsReg, 0, 0, c.allocBinaryFB())
		case ast.TokMinus:
			c.emit(OpSub, lhsReg, 0, 0, c.allocBinaryFB())
		case ast.TokStar:
			c.emit(OpMul, lhsReg, 0, 0, c.allocBinaryFB())
		case ast.TokSlash:
			c.emit(OpDiv, lhsReg, 0, 0, c.allocBinaryFB())
		case ast.TokPct:
			c.emit(OpMod, lhsReg, 0, 0, c.allocBinaryFB())
		case ast.TokStarStar:
			c.emit(OpPow, lhsReg, 0, 0, c.allocBinaryFB())
		case ast.TokBitAnd:
			c.emit(OpBitwiseAnd, lhsReg, 0, 0, c.allocBinaryFB())
		case ast.TokBitOr:
			c.emit(OpBitwiseOr, lhsReg, 0, 0, c.allocBinaryFB())
		case ast.TokBitXor:
			c.emit(OpBitwiseXor, lhsReg, 0, 0, c.allocBinaryFB())
		case ast.TokShl:
			c.emit(OpShiftLeft, lhsReg, 0, 0, c.allocBinaryFB())
		case ast.TokShr:
			c.emit(OpShiftRight, lhsReg, 0, 0, c.allocBinaryFB())
		case ast.TokUShr:
			c.emit(OpShiftRightLogical, lhsReg, 0, 0, c.allocBinaryFB())
		case ast.TokEq:
			c.emit(OpTestEqual, lhsReg, 0, 0, c.allocCompareFB())
		case ast.TokNeq:
			c.emit(OpTestEqual, lhsReg, 0, 0, c.allocCompareFB())
			c.emit(OpLogicalNot, 0, 0, 0, -1)
		case ast.TokStrictEq:
			c.emit(OpTestEqualStrict, lhsReg, 0, 0, c.allocCompareFB())
		case ast.TokStrictNeq:
			c.emit(OpTestEqualStrict, lhsReg, 0, 0, c.allocCompareFB())
			c.emit(OpLogicalNot, 0, 0, 0, -1)
		case ast.TokLT:
			c.emit(OpTestLessThan, lhsReg, 0, 0, c.allocCompareFB())
		case ast.TokLE:
			c.emit(OpTestLessThanOrEqual, lhsReg, 0, 0, c.allocCompareFB())
		case ast.TokGT:
			c.emit(OpTestGreaterThan, lhsReg, 0, 0, c.allocCompareFB())
		case ast.TokGE:
			c.emit(OpTestGreaterThanOrEqual, lhsReg, 0, 0, c.allocCompareFB())
		case ast.TokIn:
			c.emit(OpTestIn, lhsReg, 0, 0, -1)
		case ast.TokInstanceof:
			c.emit(OpTestInstanceOf, lhsReg, 0, 0, -1)
		default:
			return fmt.Errorf("unsupported binary op %d", ex.Op)
		}
		c.freeTemp(saved)
		return nil

	case *ast.LogicalExpr:
		if err := c.compileExpr(ex.Left); err != nil {
			return err
		}
		var jShort int
		if ex.Op == ast.TokAnd {
			jShort = c.emit(OpJumpIfFalse, 0, 0, 0, -1)
		} else {
			jShort = c.emit(OpJumpIfTrue, 0, 0, 0, -1)
		}
		if err := c.compileExpr(ex.Right); err != nil {
			return err
		}
		c.patchJump(jShort, len(c.ba.Code))
		return nil

	case *ast.CondExpr:
		if err := c.compileExpr(ex.Cond); err != nil {
			return err
		}
		jFalse := c.emit(OpJumpIfFalse, 0, 0, 0, -1)
		if err := c.compileExpr(ex.Then); err != nil {
			return err
		}
		jEnd := c.emit(OpJump, 0, 0, 0, -1)
		c.patchJump(jFalse, len(c.ba.Code))
		if err := c.compileExpr(ex.Else); err != nil {
			return err
		}
		c.patchJump(jEnd, len(c.ba.Code))
		return nil

	case *ast.AssignExpr:
		return c.compileAssign(ex)

	case *ast.MemberExpr:
		saved := c.nextReg
		objReg := c.allocReg()
		if err := c.compileExpr(ex.Object); err != nil {
			return err
		}
		c.emit(OpStar, objReg, 0, 0, -1)
		if ex.Computed {
			if err := c.compileExpr(ex.Index); err != nil {
				return err
			}
			c.emit(OpGetKeyedProperty, objReg, 0, 0, -1)
		} else {
			c.emit(OpGetNamedProperty, objReg, c.internName(ex.Property), 0, c.allocPropFB())
		}
		c.freeTemp(saved)
		return nil

	case *ast.CallExpr:
		saved := c.nextReg
		if mem, ok := ex.Callee.(*ast.MemberExpr); ok {
			recvReg := c.allocReg()
			fnReg := c.allocReg()
			if err := c.compileExpr(mem.Object); err != nil {
				return err
			}
			c.emit(OpStar, recvReg, 0, 0, -1)
			if mem.Computed {
				if err := c.compileExpr(mem.Index); err != nil {
					return err
				}
				c.emit(OpGetKeyedProperty, recvReg, 0, 0, -1)
			} else {
				c.emit(OpGetNamedProperty, recvReg, c.internName(mem.Property), 0, c.allocPropFB())
			}
			c.emit(OpStar, fnReg, 0, 0, -1)
			for _, arg := range ex.Args {
				ar := c.allocReg()
				if err := c.compileExpr(arg); err != nil {
					return err
				}
				c.emit(OpStar, ar, 0, 0, -1)
			}
			c.emit(OpCallProperty, recvReg, fnReg, int32(len(ex.Args)), c.allocCallFB())
			c.freeTemp(saved)
			return nil
		}
		fnReg := c.allocReg()
		if err := c.compileExpr(ex.Callee); err != nil {
			return err
		}
		c.emit(OpStar, fnReg, 0, 0, -1)
		argBase := c.nextReg
		for _, arg := range ex.Args {
			ar := c.allocReg()
			if err := c.compileExpr(arg); err != nil {
				return err
			}
			c.emit(OpStar, ar, 0, 0, -1)
		}
		c.emit(OpCallAnyReceiver, fnReg, argBase, int32(len(ex.Args)), c.allocCallFB())
		c.freeTemp(saved)
		return nil

	case *ast.NewExpr:
		saved := c.nextReg
		fnReg := c.allocReg()
		if err := c.compileExpr(ex.Callee); err != nil {
			return err
		}
		c.emit(OpStar, fnReg, 0, 0, -1)
		argBase := c.nextReg
		for _, arg := range ex.Args {
			ar := c.allocReg()
			if err := c.compileExpr(arg); err != nil {
				return err
			}
			c.emit(OpStar, ar, 0, 0, -1)
		}
		c.emit(OpConstruct, fnReg, argBase, int32(len(ex.Args)), c.allocCallFB())
		c.freeTemp(saved)
		return nil

	case *ast.SeqExpr:
		for _, sub := range ex.Exprs {
			if err := c.compileExpr(sub); err != nil {
				return err
			}
		}
		return nil

	default:
		return fmt.Errorf("unsupported expression %T", e)
	}
}

func (c *compiler) compileAssign(ex *ast.AssignExpr) error {
	switch lhs := ex.Left.(type) {
	case *ast.Ident:
		if ex.Op == ast.TokAssign {
			if err := c.compileExpr(ex.Right); err != nil {
				return err
			}
			c.compileIdentStore(lhs.Name)
			return nil
		}
		saved := c.nextReg
		lhsReg := c.allocReg()
		if err := c.compileIdentLoad(lhs.Name); err != nil {
			return err
		}
		c.emit(OpStar, lhsReg, 0, 0, -1)
		if err := c.compileExpr(ex.Right); err != nil {
			return err
		}
		c.emitCompoundOp(ex.Op, lhsReg)
		c.compileIdentStore(lhs.Name)
		c.freeTemp(saved)
		return nil

	case *ast.MemberExpr:
		saved := c.nextReg
		objReg := c.allocReg()
		if err := c.compileExpr(lhs.Object); err != nil {
			return err
		}
		c.emit(OpStar, objReg, 0, 0, -1)
		if lhs.Computed {
			keyReg := c.allocReg()
			if err := c.compileExpr(lhs.Index); err != nil {
				return err
			}
			c.emit(OpStar, keyReg, 0, 0, -1)
			if ex.Op == ast.TokAssign {
				if err := c.compileExpr(ex.Right); err != nil {
					return err
				}
			} else {
				curReg := c.allocReg()
				c.emit(OpLdar, keyReg, 0, 0, -1)
				c.emit(OpGetKeyedProperty, objReg, 0, 0, -1)
				c.emit(OpStar, curReg, 0, 0, -1)
				if err := c.compileExpr(ex.Right); err != nil {
					return err
				}
				c.emitCompoundOp(ex.Op, curReg)
			}
			c.emit(OpSetKeyedProperty, objReg, keyReg, 0, -1)
		} else {
			nameIdx := c.internName(lhs.Property)
			if ex.Op == ast.TokAssign {
				if err := c.compileExpr(ex.Right); err != nil {
					return err
				}
			} else {
				curReg := c.allocReg()
				c.emit(OpGetNamedProperty, objReg, nameIdx, 0, c.allocPropFB())
				c.emit(OpStar, curReg, 0, 0, -1)
				if err := c.compileExpr(ex.Right); err != nil {
					return err
				}
				c.emitCompoundOp(ex.Op, curReg)
			}
			c.emit(OpSetNamedProperty, objReg, nameIdx, 0, c.allocPropFB())
		}
		c.freeTemp(saved)
		return nil

	default:
		return fmt.Errorf("invalid assignment target %T", ex.Left)
	}
}

func (c *compiler) emitCompoundOp(op ast.TokenKind, lhsReg int32) {
	switch op {
	case ast.TokPlusAssign:
		c.emit(OpAdd, lhsReg, 0, 0, c.allocBinaryFB())
	case ast.TokMinusAssign:
		c.emit(OpSub, lhsReg, 0, 0, c.allocBinaryFB())
	case ast.TokStarAssign:
		c.emit(OpMul, lhsReg, 0, 0, c.allocBinaryFB())
	case ast.TokSlashAssign:
		c.emit(OpDiv, lhsReg, 0, 0, c.allocBinaryFB())
	case ast.TokPctAssign:
		c.emit(OpMod, lhsReg, 0, 0, c.allocBinaryFB())
	case ast.TokAndAssign:
		c.emit(OpBitwiseAnd, lhsReg, 0, 0, c.allocBinaryFB())
	case ast.TokOrAssign:
		c.emit(OpBitwiseOr, lhsReg, 0, 0, c.allocBinaryFB())
	case ast.TokXorAssign:
		c.emit(OpBitwiseXor, lhsReg, 0, 0, c.allocBinaryFB())
	case ast.TokShlAssign:
		c.emit(OpShiftLeft, lhsReg, 0, 0, c.allocBinaryFB())
	case ast.TokShrAssign:
		c.emit(OpShiftRight, lhsReg, 0, 0, c.allocBinaryFB())
	case ast.TokUShrAssign:
		c.emit(OpShiftRightLogical, lhsReg, 0, 0, c.allocBinaryFB())
	}
}
