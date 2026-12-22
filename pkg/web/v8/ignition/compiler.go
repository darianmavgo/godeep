package ignition

import (
	"fmt"
	"math"
	"strings"
	"sync/atomic"

	"godeep/pkg/web/v8/ast"
	"godeep/pkg/web/v8/value"
)

var nextPrivateClassID uint64

// CompileProgram compiles a top-level AST Program into an Ignition BytecodeArray.
func CompileProgram(prog *ast.Program) (*BytecodeArray, error) {
	c := newCompiler(funcSpec{name: "<script>", isScript: true, body: prog.Body})
	if err := c.compileStmts(prog.Body, true); err != nil {
		return nil, err
	}
	c.emit(OpReturn, 0, 0, 0, -1)
	return c.finish(), nil
}

// CompileFunction compiles a function's parameters and body into an Ignition BytecodeArray.
func CompileFunction(name string, params []string, body []ast.Stmt) (*BytecodeArray, error) {
	return CompileFunctionFull(name, params, nil, false, false, body)
}

// CompileFunctionFull compiles a function with optional defaults, rest param, and arrow flag.
func CompileFunctionFull(name string, params []string, defaults []ast.Expr, rest, isArrow bool, body []ast.Stmt) (*BytecodeArray, error) {
	return compileFuncSpec(funcSpec{
		name:     name,
		params:   params,
		defaults: defaults,
		rest:     rest,
		isArrow:  isArrow,
		body:     body,
	})
}

type funcSpec struct {
	name          string
	params        []string
	source        string
	paramPatterns []ast.Expr
	defaults      []ast.Expr
	rest          bool
	isArrow       bool
	isAsync       bool
	isGenerator   bool
	isScript      bool
	privMap       map[string]string
	body          []ast.Stmt
}

func compileFuncSpec(spec funcSpec) (*BytecodeArray, error) {
	c := newCompiler(spec)
	if err := c.emitPrologue(); err != nil {
		return nil, err
	}
	if err := c.compileStmts(spec.body, false); err != nil {
		return nil, err
	}
	if c.ba.NeedsEnv {
		c.emit(OpPopEnv, 0, 0, 0, -1)
	}
	// Implicit `return undefined`
	c.emit(OpLdaUndefined, 0, 0, 0, -1)
	c.emit(OpReturn, 0, 0, 0, -1)
	return c.finish(), nil
}

type loopCtx struct {
	label            string
	isSwitch         bool
	isBlock          bool // labeled non-loop block (break only)
	breakPatches     []int
	continuePatches  []int
	continueTarget   int // -1 if patched later (for loop post)
	envDepth         int // env depth at loop exit (for break cleanup)
	continueEnvDepth int // env depth at continue target (for continue cleanup)
}

type localSlot struct {
	reg      int32 // >= 0 for register slot, -1 if stored in lexical Env
	captured bool
	isConst  bool
}

type scopeFrame struct {
	vars   map[string]localSlot
	hasEnv bool
}

type compiler struct {
	ba            *BytecodeArray
	isScript      bool
	paramPatterns []ast.Expr
	defaults      []ast.Expr
	privMap       map[string]string
	captured      map[string]bool
	scopes        []*scopeFrame
	envDepth      int
	nextReg       int32
	maxReg        int32
	nameIdx       map[string]int32
	loops         []*loopCtx
	pendingLabel  string
}

func newCompiler(spec funcSpec) *compiler {
	c := &compiler{
		ba: &BytecodeArray{
			Name:         spec.name,
			Params:       spec.params,
			Source:       spec.source,
			RestParam:    spec.rest,
			IsArrow:      spec.isArrow,
			IsAsync:      spec.isAsync,
			IsGenerator:  spec.isGenerator,
			IgnitionOnly: spec.isAsync || spec.isGenerator,
		},
		isScript:      spec.isScript,
		paramPatterns: spec.paramPatterns,
		defaults:      spec.defaults,
		privMap:       spec.privMap,
		nameIdx:       make(map[string]int32),
	}
	c.captured = findCapturedNames(spec.body)
	if !spec.isScript {
		decls := findDeclaredLocals(spec.body)
		for _, p := range spec.params {
			decls[p] = true
		}
		for _, pp := range spec.paramPatterns {
			if pp != nil {
				collectPatternNames(pp, decls)
			}
		}
		for n := range c.captured {
			if decls[n] {
				c.ba.NeedsEnv = true
				break
			}
		}
	}
	root := &scopeFrame{vars: make(map[string]localSlot)}
	c.scopes = []*scopeFrame{root}

	// Reserve registers 0..len(params)-1 for parameters.
	for _, p := range spec.params {
		r := c.allocReg()
		if c.captured[p] {
			root.vars[p] = localSlot{reg: r, captured: true}
		} else {
			root.vars[p] = localSlot{reg: r, captured: false}
		}
	}
	return c
}

func (c *compiler) emitPrologue() error {
	if c.ba.NeedsEnv {
		c.emit(OpPushEnv, 0, 0, 0, -1)
		c.scopes[0].hasEnv = true
		c.envDepth++
	}
	// Evaluate default parameter expressions if parameter is undefined,
	// destructure parameter patterns, and copy captured parameters into lexical Env.
	for i, p := range c.ba.Params {
		slot := c.scopes[0].vars[p]
		if i < len(c.defaults) && c.defaults[i] != nil {
			c.emit(OpLdar, slot.reg, 0, 0, -1)
			saved := c.nextReg
			undefReg := c.allocReg()
			c.emit(OpLdaUndefined, 0, 0, 0, -1)
			c.emit(OpStar, undefReg, 0, 0, -1)
			c.emit(OpLdar, slot.reg, 0, 0, -1)
			c.emit(OpTestEqualStrict, undefReg, 0, 0, c.allocCompareFB())
			jSkip := c.emit(OpJumpIfFalse, 0, 0, 0, -1)
			if err := c.compileExpr(c.defaults[i]); err != nil {
				return err
			}
			c.emit(OpStar, slot.reg, 0, 0, -1)
			c.patchJump(jSkip, len(c.ba.Code))
			c.freeTemp(saved)
		}
		if i < len(c.paramPatterns) && c.paramPatterns[i] != nil {
			if err := c.compilePatternStore(c.paramPatterns[i], slot.reg, true, ast.TokLet); err != nil {
				return err
			}
		} else if slot.captured {
			c.emit(OpLdar, slot.reg, 0, 0, -1)
			c.emit(OpDefClosureVar, c.internName(p), 0, 0, -1)
		}
	}
	return nil
}

func (c *compiler) pushScope(needEnv bool) {
	sf := &scopeFrame{vars: make(map[string]localSlot), hasEnv: needEnv}
	if needEnv {
		c.emit(OpPushEnv, 0, 0, 0, -1)
		c.envDepth++
	}
	c.scopes = append(c.scopes, sf)
}

func (c *compiler) popScope() {
	sf := c.scopes[len(c.scopes)-1]
	c.scopes = c.scopes[:len(c.scopes)-1]
	if sf.hasEnv {
		c.emit(OpPopEnv, 0, 0, 0, -1)
		c.envDepth--
	}
}

func (c *compiler) lookupLocal(name string) (localSlot, bool) {
	for i := len(c.scopes) - 1; i >= 0; i-- {
		if s, ok := c.scopes[i].vars[name]; ok {
			return s, true
		}
	}
	return localSlot{}, false
}

func (c *compiler) declareVar(name string, kind ast.TokenKind) localSlot {
	if c.isScript && len(c.scopes) == 1 {
		return localSlot{reg: -1}
	}
	targetScope := c.scopes[len(c.scopes)-1]
	if kind == ast.TokVar {
		targetScope = c.scopes[0]
	}
	if existing, ok := targetScope.vars[name]; ok {
		return existing
	}
	isCaptured := c.captured[name] && c.envDepth > 0
	var slot localSlot
	if isCaptured {
		slot = localSlot{reg: -1, captured: true, isConst: kind == ast.TokConst}
	} else {
		slot = localSlot{reg: c.allocReg(), captured: false, isConst: kind == ast.TokConst}
	}
	targetScope.vars[name] = slot
	return slot
}

func (c *compiler) storeDeclared(name string, slot localSlot) {
	if c.isScript && len(c.scopes) == 1 {
		c.emit(OpStaGlobal, c.internName(name), 0, 0, -1)
		return
	}
	if slot.captured {
		c.emit(OpDefClosureVar, c.internName(name), 0, 0, -1)
		return
	}
	c.emit(OpStar, slot.reg, 0, 0, -1)
}

func (c *compiler) blockHasCapturedDecls(stmts []ast.Stmt) bool {
	if len(c.captured) == 0 {
		return false
	}
	for _, s := range stmts {
		switch st := s.(type) {
		case *ast.VarDeclList:
			for _, d := range st.Decls {
				if d.Kind != ast.TokVar {
					if d.Pattern != nil {
						names := make(map[string]bool)
						collectPatternNames(d.Pattern, names)
						for n := range names {
							if c.captured[n] {
								return true
							}
						}
					} else if c.captured[d.Name] {
						return true
					}
				}
			}
		case *ast.FuncDecl:
			if c.captured[st.Name] {
				return true
			}
		case *ast.ClassDecl:
			if c.captured[st.Name] {
				return true
			}
		}
	}
	return false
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
	sub, err := compileFuncSpec(funcSpec{
		name:          fd.Name,
		params:        fd.Params,
		source:        fd.Source,
		paramPatterns: fd.ParamPatterns,
		defaults:      fd.Defaults,
		rest:          fd.RestParam,
		isAsync:       fd.Async,
		isGenerator:   fd.Generator,
		privMap:       c.privMap,
		body:          fd.Body,
	})
	if err != nil {
		return err
	}
	subIdx := int32(len(c.ba.SubFuncs))
	c.ba.SubFuncs = append(c.ba.SubFuncs, sub)
	c.ba.HasClosures = true
	c.emit(OpCreateClosure, subIdx, 0, 0, -1)
	slot := c.declareVar(fd.Name, ast.TokVar)
	c.storeDeclared(fd.Name, slot)
	return nil
}

func (c *compiler) compileStmt(s ast.Stmt, keepVal bool) error {
	if s == nil {
		return nil
	}
	switch st := s.(type) {
	case *ast.BlockStmt:
		needEnv := c.blockHasCapturedDecls(st.Body)
		c.pushScope(needEnv)
		err := c.compileStmts(st.Body, keepVal)
		c.popScope()
		return err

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
			if d.Pattern != nil {
				valReg := c.allocReg()
				c.emit(OpStar, valReg, 0, 0, -1)
				if err := c.compilePatternStore(d.Pattern, valReg, true, d.Kind); err != nil {
					return err
				}
			} else {
				slot := c.declareVar(d.Name, d.Kind)
				c.storeDeclared(d.Name, slot)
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
		lbl := c.pendingLabel
		c.pendingLabel = ""
		loopStart := len(c.ba.Code)
		lc := &loopCtx{label: lbl, continueTarget: loopStart, envDepth: c.envDepth, continueEnvDepth: c.envDepth}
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
		lbl := c.pendingLabel
		c.pendingLabel = ""
		loopStart := len(c.ba.Code)
		lc := &loopCtx{label: lbl, continueTarget: -1, envDepth: c.envDepth, continueEnvDepth: c.envDepth}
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
		lbl := c.pendingLabel
		c.pendingLabel = ""
		// Check if Init declares a `let` variable that is captured by a closure in the loop body.
		var capturedLetVars []string
		hasBlockScope := false
		if vdl, ok := st.Init.(*ast.VarDeclList); ok && len(vdl.Decls) > 0 && vdl.Decls[0].Kind != ast.TokVar {
			hasBlockScope = true
			for _, d := range vdl.Decls {
				if d.Name != "" && c.captured[d.Name] {
					capturedLetVars = append(capturedLetVars, d.Name)
				}
			}
		}
		if hasBlockScope {
			c.pushScope(len(capturedLetVars) > 0)
		}
		if st.Init != nil {
			if err := c.compileStmt(st.Init, false); err != nil {
				return err
			}
		}
		loopStart := len(c.ba.Code)
		lc := &loopCtx{label: lbl, continueTarget: -1, envDepth: c.envDepth, continueEnvDepth: c.envDepth}
		c.loops = append(c.loops, lc)
		jExit := -1
		if st.Cond != nil {
			if err := c.compileExpr(st.Cond); err != nil {
				return err
			}
			jExit = c.emit(OpJumpIfFalse, 0, 0, 0, -1)
		}
		// Per-iteration env snapshot for captured `for (let i = ...)` variables
		if len(capturedLetVars) > 0 {
			saved := c.nextReg
			snapRegs := make([]int32, len(capturedLetVars))
			for idx, vn := range capturedLetVars {
				snapRegs[idx] = c.allocReg()
				c.emit(OpLdaClosureVar, c.internName(vn), 0, 0, -1)
				c.emit(OpStar, snapRegs[idx], 0, 0, -1)
			}
			c.emit(OpPushEnv, 0, 0, 0, -1)
			c.envDepth++
			lc.continueEnvDepth = c.envDepth
			for idx, vn := range capturedLetVars {
				c.emit(OpLdar, snapRegs[idx], 0, 0, -1)
				c.emit(OpDefClosureVar, c.internName(vn), 0, 0, -1)
			}
			c.freeTemp(saved)
		}
		if err := c.compileStmt(st.Body, false); err != nil {
			return err
		}
		postPC := len(c.ba.Code)
		for _, cp := range lc.continuePatches {
			c.patchJump(cp, postPC)
		}
		if len(capturedLetVars) > 0 {
			// Copy back any mutated values to outer loop env before popping per-iteration env
			saved := c.nextReg
			snapRegs := make([]int32, len(capturedLetVars))
			for idx, vn := range capturedLetVars {
				snapRegs[idx] = c.allocReg()
				c.emit(OpLdaClosureVar, c.internName(vn), 0, 0, -1)
				c.emit(OpStar, snapRegs[idx], 0, 0, -1)
			}
			c.emit(OpPopEnv, 0, 0, 0, -1)
			c.envDepth--
			for idx, vn := range capturedLetVars {
				c.emit(OpLdar, snapRegs[idx], 0, 0, -1)
				c.emit(OpStaClosureVar, c.internName(vn), 0, 0, -1)
			}
			c.freeTemp(saved)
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
		if hasBlockScope {
			c.popScope()
		}
		return nil

	case *ast.ForInOfStmt:
		if st.IsAwait {
			c.ba.IgnitionOnly = true
			lbl := c.pendingLabel
			c.pendingLabel = ""
			saved := c.nextReg
			itReg := c.allocReg()
			nextFnReg := c.allocReg()
			resReg := c.allocReg()

			if err := c.compileExpr(st.Iter); err != nil {
				return err
			}
			c.emit(OpGetAsyncIterator, 0, 0, 0, -1)
			c.emit(OpStar, itReg, 0, 0, -1)

			declKind := st.Kind
			if declKind == 0 {
				declKind = ast.TokLet
			}
			hasBlockScope := st.IsDecl && !c.isScript && declKind != ast.TokVar
			needVarEnv := false
			if hasBlockScope {
				if st.Pattern != nil {
					names := make(map[string]bool)
					collectPatternNames(st.Pattern, names)
					for n := range names {
						if c.captured[n] {
							needVarEnv = true
							break
						}
					}
				} else if c.captured[st.Name] {
					needVarEnv = true
				}
				c.pushScope(needVarEnv)
			}
			var slot localSlot
			if st.IsDecl && st.Pattern == nil {
				slot = c.declareVar(st.Name, declKind)
			}

			loopStart := len(c.ba.Code)
			lc := &loopCtx{label: lbl, continueTarget: loopStart, envDepth: c.envDepth, continueEnvDepth: c.envDepth}
			c.loops = append(c.loops, lc)

			c.emit(OpGetNamedProperty, itReg, c.internName("next"), 0, c.allocPropFB())
			c.emit(OpStar, nextFnReg, 0, 0, -1)
			c.emit(OpCallProperty, itReg, nextFnReg, 0, c.allocCallFB())
			c.emit(OpAwait, 0, 0, 0, -1)
			c.emit(OpStar, resReg, 0, 0, -1)
			c.emit(OpGetNamedProperty, resReg, c.internName("done"), 0, c.allocPropFB())
			jExit := c.emit(OpJumpIfTrue, 0, 0, 0, -1)

			if needVarEnv {
				c.emit(OpPushEnv, 0, 0, 0, -1)
				c.envDepth++
				lc.continueTarget = -1
				lc.continueEnvDepth = c.envDepth
			}
			c.emit(OpGetNamedProperty, resReg, c.internName("value"), 0, c.allocPropFB())
			c.emit(OpAwait, 0, 0, 0, -1)
			if st.Pattern != nil {
				elemReg := c.allocReg()
				c.emit(OpStar, elemReg, 0, 0, -1)
				if err := c.compilePatternStore(st.Pattern, elemReg, st.IsDecl, declKind); err != nil {
					return err
				}
			} else if st.IsDecl {
				c.storeDeclared(st.Name, slot)
			} else {
				c.compileIdentStore(st.Name)
			}
			if err := c.compileStmt(st.Body, false); err != nil {
				return err
			}
			postPC := len(c.ba.Code)
			for _, cp := range lc.continuePatches {
				c.patchJump(cp, postPC)
			}
			if needVarEnv {
				c.emit(OpPopEnv, 0, 0, 0, -1)
				c.envDepth--
			}
			c.emit(OpJumpLoop, int32(loopStart), 0, 0, -1)
			exitPC := len(c.ba.Code)
			c.patchJump(jExit, exitPC)
			for _, bp := range lc.breakPatches {
				c.patchJump(bp, exitPC)
			}
			c.loops = c.loops[:len(c.loops)-1]
			if hasBlockScope {
				c.popScope()
			}
			c.freeTemp(saved)
			return nil
		}
		lbl := c.pendingLabel
		c.pendingLabel = ""
		saved := c.nextReg
		arrReg := c.allocReg()
		idxReg := c.allocReg()
		lenReg := c.allocReg()

		if err := c.compileExpr(st.Iter); err != nil {
			return err
		}
		if st.IsOf {
			c.emit(OpGetIterValues, 0, 0, 0, -1)
		} else {
			c.emit(OpGetIterKeys, 0, 0, 0, -1)
		}
		c.emit(OpStar, arrReg, 0, 0, -1)
		c.emit(OpGetNamedProperty, arrReg, c.internName("length"), 0, c.allocPropFB())
		c.emit(OpStar, lenReg, 0, 0, -1)
		c.emit(OpLdaZero, 0, 0, 0, -1)
		c.emit(OpStar, idxReg, 0, 0, -1)

		declKind := st.Kind
		if declKind == 0 {
			declKind = ast.TokLet
		}
		hasBlockScope := st.IsDecl && !c.isScript && declKind != ast.TokVar
		needVarEnv := false
		if hasBlockScope {
			if st.Pattern != nil {
				names := make(map[string]bool)
				collectPatternNames(st.Pattern, names)
				for n := range names {
					if c.captured[n] {
						needVarEnv = true
						break
					}
				}
			} else if c.captured[st.Name] {
				needVarEnv = true
			}
			c.pushScope(needVarEnv)
		}
		var slot localSlot
		if st.IsDecl && st.Pattern == nil {
			slot = c.declareVar(st.Name, declKind)
		}

		loopStart := len(c.ba.Code)
		lc := &loopCtx{label: lbl, continueTarget: -1, envDepth: c.envDepth, continueEnvDepth: c.envDepth}
		c.loops = append(c.loops, lc)

		c.emit(OpLdar, lenReg, 0, 0, -1)
		c.emit(OpTestLessThan, idxReg, 0, 0, c.allocCompareFB())
		jExit := c.emit(OpJumpIfFalse, 0, 0, 0, -1)

		if needVarEnv {
			c.emit(OpPushEnv, 0, 0, 0, -1)
			c.envDepth++
			lc.continueEnvDepth = c.envDepth
		}
		c.emit(OpLdar, idxReg, 0, 0, -1)
		c.emit(OpGetKeyedProperty, arrReg, 0, 0, -1)
		if st.Pattern != nil {
			elemReg := c.allocReg()
			c.emit(OpStar, elemReg, 0, 0, -1)
			if err := c.compilePatternStore(st.Pattern, elemReg, st.IsDecl, declKind); err != nil {
				return err
			}
		} else if st.IsDecl {
			c.storeDeclared(st.Name, slot)
		} else {
			c.compileIdentStore(st.Name)
		}
		if err := c.compileStmt(st.Body, false); err != nil {
			return err
		}
		postPC := len(c.ba.Code)
		for _, cp := range lc.continuePatches {
			c.patchJump(cp, postPC)
		}
		if needVarEnv {
			c.emit(OpPopEnv, 0, 0, 0, -1)
			c.envDepth--
		}
		c.emit(OpLdar, idxReg, 0, 0, -1)
		c.emit(OpInc, 0, 0, 0, c.allocBinaryFB())
		c.emit(OpStar, idxReg, 0, 0, -1)
		c.emit(OpJumpLoop, int32(loopStart), 0, 0, -1)
		exitPC := len(c.ba.Code)
		c.patchJump(jExit, exitPC)
		for _, bp := range lc.breakPatches {
			c.patchJump(bp, exitPC)
		}
		c.loops = c.loops[:len(c.loops)-1]
		if hasBlockScope {
			c.popScope()
		}
		c.freeTemp(saved)
		return nil

	case *ast.LabeledStmt:
		switch st.Body.(type) {
		case *ast.WhileStmt, *ast.DoWhileStmt, *ast.ForStmt, *ast.ForInOfStmt, *ast.SwitchStmt:
			c.pendingLabel = st.Label
			return c.compileStmt(st.Body, keepVal)
		default:
			lc := &loopCtx{label: st.Label, isBlock: true, continueTarget: -1, envDepth: c.envDepth}
			c.loops = append(c.loops, lc)
			if err := c.compileStmt(st.Body, keepVal); err != nil {
				return err
			}
			exitPC := len(c.ba.Code)
			for _, bp := range lc.breakPatches {
				c.patchJump(bp, exitPC)
			}
			c.loops = c.loops[:len(c.loops)-1]
			return nil
		}

	case *ast.BreakStmt:
		if len(c.loops) == 0 {
			return fmt.Errorf("break outside loop")
		}
		var lc *loopCtx
		if st.Label != "" {
			for i := len(c.loops) - 1; i >= 0; i-- {
				if c.loops[i].label == st.Label {
					lc = c.loops[i]
					break
				}
			}
			if lc == nil {
				return fmt.Errorf("break label %q not found", st.Label)
			}
		} else {
			for i := len(c.loops) - 1; i >= 0; i-- {
				if !c.loops[i].isBlock {
					lc = c.loops[i]
					break
				}
			}
			if lc == nil {
				return fmt.Errorf("break outside loop or switch")
			}
		}
		for d := c.envDepth; d > lc.envDepth; d-- {
			c.emit(OpPopEnv, 0, 0, 0, -1)
		}
		pc := c.emit(OpJump, 0, 0, 0, -1)
		lc.breakPatches = append(lc.breakPatches, pc)
		return nil

	case *ast.ContinueStmt:
		if len(c.loops) == 0 {
			return fmt.Errorf("continue outside loop")
		}
		var lc *loopCtx
		if st.Label != "" {
			for i := len(c.loops) - 1; i >= 0; i-- {
				if c.loops[i].label == st.Label && !c.loops[i].isSwitch && !c.loops[i].isBlock {
					lc = c.loops[i]
					break
				}
			}
			if lc == nil {
				return fmt.Errorf("continue label %q not found", st.Label)
			}
		} else {
			for i := len(c.loops) - 1; i >= 0; i-- {
				if !c.loops[i].isSwitch && !c.loops[i].isBlock {
					lc = c.loops[i]
					break
				}
			}
			if lc == nil {
				return fmt.Errorf("continue outside loop")
			}
		}
		if lc.continueTarget >= 0 {
			for d := c.envDepth; d > lc.continueEnvDepth; d-- {
				c.emit(OpPopEnv, 0, 0, 0, -1)
			}
			c.emit(OpJumpLoop, int32(lc.continueTarget), 0, 0, -1)
		} else {
			for d := c.envDepth; d > lc.continueEnvDepth; d-- {
				c.emit(OpPopEnv, 0, 0, 0, -1)
			}
			pc := c.emit(OpJump, 0, 0, 0, -1)
			lc.continuePatches = append(lc.continuePatches, pc)
		}
		return nil

	case *ast.SwitchStmt:
		lbl := c.pendingLabel
		c.pendingLabel = ""
		saved := c.nextReg
		discReg := c.allocReg()
		if err := c.compileExpr(st.Discriminant); err != nil {
			return err
		}
		c.emit(OpStar, discReg, 0, 0, -1)
		lc := &loopCtx{label: lbl, isSwitch: true, continueTarget: -1, envDepth: c.envDepth}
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
		hasFinally := len(st.Finally) > 0
		enterPC := c.emit(OpEnterTry, -1, -1, -1, -1)
		if err := c.compileStmts(st.Try, false); err != nil {
			return err
		}
		c.emit(OpLeaveTry, 0, 0, 0, -1)
		jAfterCatch := c.emit(OpJump, 0, 0, 0, -1)

		if st.HasCatch {
			catchPC := len(c.ba.Code)
			c.ba.Code[enterPC].A = int32(catchPC)
			needCatchEnv := !c.isScript && (c.captured[st.CatchParam] || c.blockHasCapturedDecls(st.Catch))
			if !c.isScript {
				c.pushScope(needCatchEnv)
			}
			if st.CatchParam != "" {
				slot := c.declareVar(st.CatchParam, ast.TokLet)
				c.storeDeclared(st.CatchParam, slot)
			}
			if err := c.compileStmts(st.Catch, false); err != nil {
				return err
			}
			if !c.isScript {
				c.popScope()
			}
			if hasFinally {
				c.emit(OpLeaveTry, 0, 0, 0, -1)
			}
		}

		c.patchJump(jAfterCatch, len(c.ba.Code))
		if hasFinally {
			finallyPC := len(c.ba.Code)
			c.ba.Code[enterPC].C = int32(finallyPC)
			if err := c.compileStmts(st.Finally, false); err != nil {
				return err
			}
			c.emit(OpEndFinally, 0, 0, 0, -1)
		}
		return nil

	case *ast.ThrowStmt:
		c.ba.HasExceptions = true
		if err := c.compileExpr(st.Arg); err != nil {
			return err
		}
		c.emit(OpThrow, 0, 0, 0, -1)
		return nil

	case *ast.WithStmt:
		c.ba.IgnitionOnly = true
		c.ba.NeedsEnv = true
		if err := c.compileExpr(st.Object); err != nil {
			return err
		}
		c.emit(OpPushWith, 0, 0, 0, -1)
		c.envDepth++
		err := c.compileStmt(st.Body, keepVal)
		c.emit(OpPopEnv, 0, 0, 0, -1)
		c.envDepth--
		return err

	case *ast.ClassDecl:
		ce := &ast.ClassExpr{
			Name:        st.Name,
			SuperName:   st.SuperName,
			SuperExpr:   st.SuperExpr,
			Constructor: st.Constructor,
			Methods:     st.Methods,
			Fields:      st.Fields,
		}
		if err := c.compileClassExpr(ce); err != nil {
			return err
		}
		slot := c.declareVar(st.Name, ast.TokLet)
		c.storeDeclared(st.Name, slot)
		return nil

	default:
		return fmt.Errorf("unsupported statement %T", s)
	}
}

func (c *compiler) resolvePropName(name string) string {
	if strings.HasPrefix(name, "#") && c.privMap != nil {
		if k, ok := c.privMap[name]; ok {
			return k
		}
	}
	return name
}

func stmtContainsSuperCall(s ast.Stmt) bool {
	es, ok := s.(*ast.ExprStmt)
	if !ok || es.Expr == nil {
		return false
	}
	ce, ok := es.Expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	_, isSuper := ce.Callee.(*ast.SuperExpr)
	return isSuper
}

func (c *compiler) compileClassExpr(ce *ast.ClassExpr) error {
	clsID := atomic.AddUint64(&nextPrivateClassID, 1)
	clsPriv := make(map[string]string, len(c.privMap))
	for k, v := range c.privMap {
		clsPriv[k] = v
	}
	for _, f := range ce.Fields {
		if strings.HasPrefix(f.Name, "#") {
			clsPriv[f.Name] = fmt.Sprintf("%spriv%d_%s", value.SymbolKeyPrefix, clsID, f.Name)
		}
	}
	for _, m := range ce.Methods {
		if strings.HasPrefix(m.Name, "#") {
			clsPriv[m.Name] = fmt.Sprintf("%spriv%d_%s", value.SymbolKeyPrefix, clsID, m.Name)
		}
	}
	savedPriv := c.privMap
	c.privMap = clsPriv
	defer func() { c.privMap = savedPriv }()

	// Synthesize instance field initialization statements (`this.field = init`).
	var instFieldStmts []ast.Stmt
	for _, f := range ce.Fields {
		if f.Static {
			continue
		}
		rhs := f.Init
		if rhs == nil {
			rhs = &ast.Ident{Name: "undefined"}
		}
		var lhs ast.Expr
		if f.Computed != nil {
			lhs = &ast.MemberExpr{Object: &ast.ThisExpr{}, Computed: true, Index: f.Computed}
		} else {
			lhs = &ast.MemberExpr{Object: &ast.ThisExpr{}, Property: f.Name}
		}
		instFieldStmts = append(instFieldStmts, &ast.ExprStmt{
			Expr: &ast.AssignExpr{Op: ast.TokAssign, Left: lhs, Right: rhs},
		})
	}

	var ctorParams []string
	var ctorPatterns []ast.Expr
	var ctorDefaults []ast.Expr
	var ctorRest bool
	var ctorBody []ast.Stmt
	if ce.Constructor != nil {
		ctorParams = ce.Constructor.Params
		ctorPatterns = ce.Constructor.ParamPatterns
		ctorDefaults = ce.Constructor.Defaults
		ctorRest = ce.Constructor.RestParam
		if len(instFieldStmts) == 0 {
			ctorBody = ce.Constructor.Body
		} else if ce.SuperExpr == nil {
			ctorBody = append(append([]ast.Stmt(nil), instFieldStmts...), ce.Constructor.Body...)
		} else {
			inserted := false
			for _, st := range ce.Constructor.Body {
				ctorBody = append(ctorBody, st)
				if !inserted && stmtContainsSuperCall(st) {
					ctorBody = append(ctorBody, instFieldStmts...)
					inserted = true
				}
			}
			if !inserted {
				ctorBody = append(append([]ast.Stmt(nil), instFieldStmts...), ctorBody...)
			}
		}
	} else if ce.SuperExpr != nil {
		// Default derived constructor forwards all arguments to super(...__args)
		ctorParams = []string{"__args"}
		ctorRest = true
		ctorBody = []ast.Stmt{
			&ast.ExprStmt{
				Expr: &ast.CallExpr{
					Callee: &ast.SuperExpr{},
					Args:   []ast.Expr{&ast.SpreadExpr{Arg: &ast.Ident{Name: "__args"}}},
				},
			},
		}
		ctorBody = append(ctorBody, instFieldStmts...)
	} else {
		ctorBody = instFieldStmts
	}
	ctorSub, err := compileFuncSpec(funcSpec{
		name:          ce.Name,
		params:        ctorParams,
		paramPatterns: ctorPatterns,
		defaults:      ctorDefaults,
		rest:          ctorRest,
		privMap:       clsPriv,
		body:          ctorBody,
	})
	if err != nil {
		return err
	}
	subIdx := int32(len(c.ba.SubFuncs))
	c.ba.SubFuncs = append(c.ba.SubFuncs, ctorSub)
	c.ba.HasClosures = true

	saved := c.nextReg
	clsReg := c.allocReg()
	protoReg := c.allocReg()
	superReg := int32(-1)
	if ce.SuperExpr != nil {
		superReg = c.allocReg()
		if err := c.compileExpr(ce.SuperExpr); err != nil {
			return err
		}
		c.emit(OpStar, superReg, 0, 0, -1)
	}
	c.emit(OpCreateClosure, subIdx, 0, 0, -1)
	c.emit(OpStar, clsReg, 0, 0, -1)
	c.emit(OpSetupClassExtends, clsReg, superReg, 0, -1)
	c.emit(OpGetNamedProperty, clsReg, c.internName("prototype"), 0, c.allocPropFB())
	c.emit(OpStar, protoReg, 0, 0, -1)

	for _, m := range ce.Methods {
		mSub, err := compileFuncSpec(funcSpec{
			name:          m.Name,
			params:        m.Fn.Params,
			paramPatterns: m.Fn.ParamPatterns,
			defaults:      m.Fn.Defaults,
			rest:          m.Fn.RestParam,
			isAsync:       m.Fn.Async,
			isGenerator:   m.Fn.Generator,
			privMap:       clsPriv,
			body:          m.Fn.Body,
		})
		if err != nil {
			return err
		}
		mIdx := int32(len(c.ba.SubFuncs))
		c.ba.SubFuncs = append(c.ba.SubFuncs, mSub)
		targetReg := protoReg
		if m.Static {
			targetReg = clsReg
		}
		if m.Computed != nil {
			c.ba.IgnitionOnly = true
			keyReg := c.allocReg()
			if err := c.compileExpr(m.Computed); err != nil {
				return err
			}
			c.emit(OpStar, keyReg, 0, 0, -1)
			c.emit(OpCreateClosure, mIdx, 0, 0, -1)
			c.emit(OpSetHomeProto, targetReg, 0, 0, -1)
			switch m.Kind {
			case "get":
				c.emit(OpDefineKeyedAccessor, targetReg, keyReg, 0, -1)
			case "set":
				c.emit(OpDefineKeyedAccessor, targetReg, keyReg, 1, -1)
			default:
				c.emit(OpSetKeyedProperty, targetReg, keyReg, 0, -1)
			}
		} else {
			propKey := c.resolvePropName(m.Name)
			c.emit(OpCreateClosure, mIdx, 0, 0, -1)
			c.emit(OpSetHomeProto, targetReg, 0, 0, -1)
			switch m.Kind {
			case "get":
				c.emit(OpDefineAccessor, targetReg, c.internName(propKey), 0, -1)
			case "set":
				c.emit(OpDefineAccessor, targetReg, c.internName(propKey), 1, -1)
			default:
				c.emit(OpSetNamedProperty, targetReg, c.internName(propKey), 0, c.allocPropFB())
			}
		}
	}

	// Execute static fields and ES2022 `static { ... }` blocks in declaration order with `this = clsReg`.
	for _, f := range ce.Fields {
		if !f.Static {
			continue
		}
		if f.StaticBlock != nil {
			sbSub, err := compileFuncSpec(funcSpec{
				name:    "<static>",
				privMap: clsPriv,
				body:    f.StaticBlock,
			})
			if err != nil {
				return err
			}
			sbIdx := int32(len(c.ba.SubFuncs))
			c.ba.SubFuncs = append(c.ba.SubFuncs, sbSub)
			fnReg := c.allocReg()
			c.emit(OpCreateClosure, sbIdx, 0, 0, -1)
			c.emit(OpSetHomeProto, clsReg, 0, 0, -1)
			c.emit(OpStar, fnReg, 0, 0, -1)
			c.emit(OpCallProperty, clsReg, fnReg, 0, c.allocCallFB())
			continue
		}
		var keyReg int32
		if f.Computed != nil {
			keyReg = c.allocReg()
			if err := c.compileExpr(f.Computed); err != nil {
				return err
			}
			c.emit(OpStar, keyReg, 0, 0, -1)
		}
		if f.Init != nil {
			// Evaluate static field initializer with `this` bound to the class constructor.
			initSub, err := compileFuncSpec(funcSpec{
				name:    "<static_init>",
				privMap: clsPriv,
				body:    []ast.Stmt{&ast.ReturnStmt{Arg: f.Init}},
			})
			if err != nil {
				return err
			}
			initIdx := int32(len(c.ba.SubFuncs))
			c.ba.SubFuncs = append(c.ba.SubFuncs, initSub)
			fnReg := c.allocReg()
			c.emit(OpCreateClosure, initIdx, 0, 0, -1)
			c.emit(OpSetHomeProto, clsReg, 0, 0, -1)
			c.emit(OpStar, fnReg, 0, 0, -1)
			c.emit(OpCallProperty, clsReg, fnReg, 0, c.allocCallFB())
		} else {
			c.emit(OpLdaUndefined, 0, 0, 0, -1)
		}
		if f.Computed != nil {
			c.emit(OpSetKeyedProperty, clsReg, keyReg, 0, -1)
		} else {
			c.emit(OpSetNamedProperty, clsReg, c.internName(c.resolvePropName(f.Name)), 0, c.allocPropFB())
		}
	}

	c.emit(OpLdar, clsReg, 0, 0, -1)
	c.freeTemp(saved)
	return nil
}

func (c *compiler) compileIdentLoad(name string) error {
	if name == "undefined" {
		c.emit(OpLdaUndefined, 0, 0, 0, -1)
		return nil
	}
	if slot, ok := c.lookupLocal(name); ok {
		if slot.captured {
			c.emit(OpLdaClosureVar, c.internName(name), 0, 0, -1)
		} else {
			c.emit(OpLdar, slot.reg, 0, 0, -1)
		}
		return nil
	}
	if name == "arguments" && !c.isScript && !c.ba.IsArrow {
		c.ba.IgnitionOnly = true
		c.emit(OpLdaArguments, 0, 0, 0, -1)
		return nil
	}
	c.emit(OpLdaGlobal, c.internName(name), 0, 0, -1)
	return nil
}

func (c *compiler) compileIdentStore(name string) {
	if slot, ok := c.lookupLocal(name); ok {
		if slot.captured {
			c.emit(OpStaClosureVar, c.internName(name), 0, 0, -1)
		} else {
			c.emit(OpStar, slot.reg, 0, 0, -1)
		}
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

	case *ast.BigIntLit:
		bi, ok := value.ParseBigIntString(ex.Raw)
		if !ok {
			return fmt.Errorf("invalid BigInt literal %q", ex.Raw)
		}
		idx := c.addConst(value.FromBigInt(bi))
		c.emit(OpLdaConstant, idx, 0, 0, -1)
		return nil

	case *ast.StringLit:
		idx := c.addConst(value.FromString(ex.Value))
		c.emit(OpLdaConstant, idx, 0, 0, -1)
		return nil

	case *ast.TemplateLit:
		saved := c.nextReg
		accReg := c.allocReg()
		first := ""
		if len(ex.Quasis) > 0 {
			first = ex.Quasis[0]
		}
		idx := c.addConst(value.FromString(first))
		c.emit(OpLdaConstant, idx, 0, 0, -1)
		c.emit(OpStar, accReg, 0, 0, -1)
		for i, sub := range ex.Exprs {
			if err := c.compileExpr(sub); err != nil {
				return err
			}
			c.emit(OpAdd, accReg, 0, 0, c.allocBinaryFB())
			c.emit(OpStar, accReg, 0, 0, -1)
			if i+1 < len(ex.Quasis) && ex.Quasis[i+1] != "" {
				qIdx := c.addConst(value.FromString(ex.Quasis[i+1]))
				c.emit(OpLdaConstant, qIdx, 0, 0, -1)
				c.emit(OpAdd, accReg, 0, 0, c.allocBinaryFB())
				c.emit(OpStar, accReg, 0, 0, -1)
			}
		}
		c.emit(OpLdar, accReg, 0, 0, -1)
		c.freeTemp(saved)
		return nil

	case *ast.RegExpLit:
		c.ba.IgnitionOnly = true
		c.emit(OpCreateRegExp, c.internName(ex.Pattern), c.internName(ex.Flags), 0, -1)
		return nil

	case *ast.NewTargetExpr:
		c.ba.IgnitionOnly = true
		c.emit(OpLdaNewTarget, 0, 0, 0, -1)
		return nil

	case *ast.YieldExpr:
		c.ba.IgnitionOnly = true
		if ex.Arg != nil {
			if err := c.compileExpr(ex.Arg); err != nil {
				return err
			}
		} else {
			c.emit(OpLdaUndefined, 0, 0, 0, -1)
		}
		del := int32(0)
		if ex.Delegate {
			del = 1
		}
		c.emit(OpYield, del, 0, 0, -1)
		return nil

	case *ast.AwaitExpr:
		c.ba.IgnitionOnly = true
		if err := c.compileExpr(ex.Arg); err != nil {
			return err
		}
		c.emit(OpAwait, 0, 0, 0, -1)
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

	case *ast.SuperExpr:
		c.emit(OpLdaThis, 0, 0, 0, -1)
		return nil

	case *ast.Ident:
		return c.compileIdentLoad(ex.Name)

	case *ast.ArrayLit:
		hasSpread := false
		for _, el := range ex.Elements {
			if _, ok := el.(*ast.SpreadExpr); ok {
				hasSpread = true
				break
			}
		}
		if hasSpread {
			c.ba.IgnitionOnly = true
			saved := c.nextReg
			arrReg := c.allocReg()
			c.emit(OpCreateArray, arrReg, 0, 0, -1)
			c.emit(OpStar, arrReg, 0, 0, -1)
			for _, el := range ex.Elements {
				if sp, ok := el.(*ast.SpreadExpr); ok {
					if err := c.compileExpr(sp.Arg); err != nil {
						return err
					}
					c.emit(OpArrayAppendIter, arrReg, 0, 0, -1)
				} else {
					if err := c.compileExpr(el); err != nil {
						return err
					}
					c.emit(OpArrayPush, arrReg, 0, 0, -1)
				}
			}
			c.emit(OpLdar, arrReg, 0, 0, -1)
			c.freeTemp(saved)
			return nil
		}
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
			if prop.Spread {
				c.ba.IgnitionOnly = true
				if err := c.compileExpr(prop.Value); err != nil {
					return err
				}
				c.emit(OpCopyDataProperties, objReg, 0, 0, -1)
			} else if prop.Computed != nil {
				keyReg := c.allocReg()
				if err := c.compileExpr(prop.Computed); err != nil {
					return err
				}
				c.emit(OpStar, keyReg, 0, 0, -1)
				if err := c.compileExpr(prop.Value); err != nil {
					return err
				}
				if prop.Kind == "get" || prop.Kind == "set" {
					c.ba.IgnitionOnly = true
					kindFlag := int32(0)
					if prop.Kind == "set" {
						kindFlag = 1
					}
					c.emit(OpDefineKeyedAccessor, objReg, keyReg, kindFlag, -1)
				} else {
					c.emit(OpSetKeyedProperty, objReg, keyReg, 0, -1)
				}
			} else if prop.Kind == "get" || prop.Kind == "set" {
				if err := c.compileExpr(prop.Value); err != nil {
					return err
				}
				kindFlag := int32(0)
				if prop.Kind == "set" {
					kindFlag = 1
				}
				c.emit(OpDefineAccessor, objReg, c.internName(prop.Key), kindFlag, -1)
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
		sub, err := compileFuncSpec(funcSpec{
			name:          ex.Name,
			params:        ex.Params,
			source:        ex.Source,
			paramPatterns: ex.ParamPatterns,
			defaults:      ex.Defaults,
			rest:          ex.RestParam,
			isArrow:       ex.Arrow,
			isAsync:       ex.Async,
			isGenerator:   ex.Generator,
			privMap:       c.privMap,
			body:          ex.Body,
		})
		if err != nil {
			return err
		}
		subIdx := int32(len(c.ba.SubFuncs))
		c.ba.SubFuncs = append(c.ba.SubFuncs, sub)
		c.ba.HasClosures = true
		c.emit(OpCreateClosure, subIdx, 0, 0, -1)
		return nil

	case *ast.ClassExpr:
		return c.compileClassExpr(ex)

	case *ast.UnaryExpr:
		if ex.Op == ast.TokDelete {
			if mem, ok := ex.Arg.(*ast.MemberExpr); ok {
				saved := c.nextReg
				objReg := c.allocReg()
				if err := c.compileExpr(mem.Object); err != nil {
					return err
				}
				c.emit(OpStar, objReg, 0, 0, -1)
				if mem.Computed {
					if err := c.compileExpr(mem.Index); err != nil {
						return err
					}
					c.emit(OpDeleteKeyedProperty, objReg, 0, 0, -1)
				} else {
					c.emit(OpDeleteNamedProperty, objReg, c.internName(mem.Property), 0, -1)
				}
				c.freeTemp(saved)
				return nil
			}
			c.emit(OpLdaTrue, 0, 0, 0, -1)
			return nil
		}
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
		switch target := ex.Arg.(type) {
		case *ast.Ident:
			if err := c.compileIdentLoad(target.Name); err != nil {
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
			c.compileIdentStore(target.Name)
			if !ex.Prefix {
				c.emit(OpLdar, oldReg, 0, 0, -1)
			}
			c.freeTemp(saved)
			return nil
		case *ast.MemberExpr:
			saved := c.nextReg
			objReg := c.allocReg()
			if err := c.compileExpr(target.Object); err != nil {
				return err
			}
			c.emit(OpStar, objReg, 0, 0, -1)
			var keyReg int32
			if target.Computed {
				keyReg = c.allocReg()
				if err := c.compileExpr(target.Index); err != nil {
					return err
				}
				c.emit(OpStar, keyReg, 0, 0, -1)
				c.emit(OpGetKeyedProperty, objReg, 0, 0, -1)
			} else {
				c.emit(OpGetNamedProperty, objReg, c.internName(c.resolvePropName(target.Property)), 0, c.allocPropFB())
			}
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
			if target.Computed {
				c.emit(OpSetKeyedProperty, objReg, keyReg, 0, -1)
			} else {
				c.emit(OpSetNamedProperty, objReg, c.internName(c.resolvePropName(target.Property)), 0, c.allocPropFB())
			}
			if !ex.Prefix {
				c.emit(OpLdar, oldReg, 0, 0, -1)
			}
			c.freeTemp(saved)
			return nil
		default:
			return fmt.Errorf("update target must be identifier or member expression")
		}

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
		if ex.Op == ast.TokIn {
			if id, ok := ex.Left.(*ast.Ident); ok && strings.HasPrefix(id.Name, "#") {
				kIdx := c.addConst(value.FromString(c.resolvePropName(id.Name)))
				c.emit(OpLdaConstant, kIdx, 0, 0, -1)
				c.emit(OpStar, lhsReg, 0, 0, -1)
				if err := c.compileExpr(ex.Right); err != nil {
					return err
				}
				c.emit(OpTestIn, lhsReg, 0, 0, -1)
				c.freeTemp(saved)
				return nil
			}
		}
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
		switch ex.Op {
		case ast.TokAnd:
			jShort = c.emit(OpJumpIfFalse, 0, 0, 0, -1)
		case ast.TokNullish:
			jShort = c.emit(OpJumpIfNotNullish, 0, 0, 0, -1)
		default:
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
		if _, isSuper := ex.Object.(*ast.SuperExpr); isSuper && !ex.Computed {
			c.emit(OpGetSuperProperty, c.internName(ex.Property), 0, 0, -1)
			return nil
		}
		saved := c.nextReg
		objReg := c.allocReg()
		if err := c.compileExpr(ex.Object); err != nil {
			return err
		}
		jNull := -1
		if ex.Optional {
			jNull = c.emit(OpJumpIfNullish, 0, 0, 0, -1)
		}
		c.emit(OpStar, objReg, 0, 0, -1)
		if ex.Computed {
			if err := c.compileExpr(ex.Index); err != nil {
				return err
			}
			c.emit(OpGetKeyedProperty, objReg, 0, 0, -1)
		} else {
			c.emit(OpGetNamedProperty, objReg, c.internName(c.resolvePropName(ex.Property)), 0, c.allocPropFB())
		}
		if jNull >= 0 {
			jDone := c.emit(OpJump, 0, 0, 0, -1)
			c.patchJump(jNull, len(c.ba.Code))
			c.emit(OpLdaUndefined, 0, 0, 0, -1)
			c.patchJump(jDone, len(c.ba.Code))
		}
		c.freeTemp(saved)
		return nil

	case *ast.CallExpr:
		hasSpread := argsHaveSpread(ex.Args)
		// super(...) constructor call
		if _, isSuper := ex.Callee.(*ast.SuperExpr); isSuper {
			saved := c.nextReg
			if hasSpread {
				c.ba.IgnitionOnly = true
				argsReg, err := c.compileSpreadArgsArray(ex.Args)
				if err != nil {
					return err
				}
				c.emit(OpCallSuperCtorSpread, argsReg, 0, 0, -1)
			} else {
				argBase := c.nextReg
				for _, arg := range ex.Args {
					ar := c.allocReg()
					if err := c.compileExpr(arg); err != nil {
						return err
					}
					c.emit(OpStar, ar, 0, 0, -1)
				}
				c.emit(OpCallSuperCtor, argBase, int32(len(ex.Args)), 0, -1)
			}
			c.freeTemp(saved)
			return nil
		}
		saved := c.nextReg
		if mem, ok := ex.Callee.(*ast.MemberExpr); ok {
			// super.method(...) call with `this` as receiver
			if _, isSuper := mem.Object.(*ast.SuperExpr); isSuper && !mem.Computed {
				recvReg := c.allocReg()
				fnReg := c.allocReg()
				c.emit(OpLdaThis, 0, 0, 0, -1)
				c.emit(OpStar, recvReg, 0, 0, -1)
				c.emit(OpGetSuperProperty, c.internName(mem.Property), 0, 0, -1)
				c.emit(OpStar, fnReg, 0, 0, -1)
				if hasSpread {
					c.ba.IgnitionOnly = true
					argsReg, err := c.compileSpreadArgsArray(ex.Args)
					if err != nil {
						return err
					}
					c.emit(OpCallPropertySpread, recvReg, fnReg, argsReg, c.allocCallFB())
				} else {
					for _, arg := range ex.Args {
						ar := c.allocReg()
						if err := c.compileExpr(arg); err != nil {
							return err
						}
						c.emit(OpStar, ar, 0, 0, -1)
					}
					c.emit(OpCallProperty, recvReg, fnReg, int32(len(ex.Args)), c.allocCallFB())
				}
				c.freeTemp(saved)
				return nil
			}
			recvReg := c.allocReg()
			fnReg := c.allocReg()
			if err := c.compileExpr(mem.Object); err != nil {
				return err
			}
			jNullRecv := -1
			if mem.Optional {
				jNullRecv = c.emit(OpJumpIfNullish, 0, 0, 0, -1)
			}
			c.emit(OpStar, recvReg, 0, 0, -1)
			if mem.Computed {
				if err := c.compileExpr(mem.Index); err != nil {
					return err
				}
				c.emit(OpGetKeyedProperty, recvReg, 0, 0, -1)
			} else {
				c.emit(OpGetNamedProperty, recvReg, c.internName(c.resolvePropName(mem.Property)), 0, c.allocPropFB())
			}
			jNullFn := -1
			if ex.Optional {
				jNullFn = c.emit(OpJumpIfNullish, 0, 0, 0, -1)
			}
			c.emit(OpStar, fnReg, 0, 0, -1)
			if hasSpread {
				c.ba.IgnitionOnly = true
				argsReg, err := c.compileSpreadArgsArray(ex.Args)
				if err != nil {
					return err
				}
				c.emit(OpCallPropertySpread, recvReg, fnReg, argsReg, c.allocCallFB())
			} else {
				for _, arg := range ex.Args {
					ar := c.allocReg()
					if err := c.compileExpr(arg); err != nil {
						return err
					}
					c.emit(OpStar, ar, 0, 0, -1)
				}
				c.emit(OpCallProperty, recvReg, fnReg, int32(len(ex.Args)), c.allocCallFB())
			}
			if jNullRecv >= 0 || jNullFn >= 0 {
				jDone := c.emit(OpJump, 0, 0, 0, -1)
				undefPC := len(c.ba.Code)
				if jNullRecv >= 0 {
					c.patchJump(jNullRecv, undefPC)
				}
				if jNullFn >= 0 {
					c.patchJump(jNullFn, undefPC)
				}
				c.emit(OpLdaUndefined, 0, 0, 0, -1)
				c.patchJump(jDone, len(c.ba.Code))
			}
			c.freeTemp(saved)
			return nil
		}
		fnReg := c.allocReg()
		if err := c.compileExpr(ex.Callee); err != nil {
			return err
		}
		jNullFn := -1
		if ex.Optional {
			jNullFn = c.emit(OpJumpIfNullish, 0, 0, 0, -1)
		}
		c.emit(OpStar, fnReg, 0, 0, -1)
		if hasSpread {
			c.ba.IgnitionOnly = true
			argsReg, err := c.compileSpreadArgsArray(ex.Args)
			if err != nil {
				return err
			}
			c.emit(OpCallAnyReceiverSpread, fnReg, argsReg, 0, c.allocCallFB())
		} else {
			argBase := c.nextReg
			for _, arg := range ex.Args {
				ar := c.allocReg()
				if err := c.compileExpr(arg); err != nil {
					return err
				}
				c.emit(OpStar, ar, 0, 0, -1)
			}
			c.emit(OpCallAnyReceiver, fnReg, argBase, int32(len(ex.Args)), c.allocCallFB())
		}
		if jNullFn >= 0 {
			jDone := c.emit(OpJump, 0, 0, 0, -1)
			c.patchJump(jNullFn, len(c.ba.Code))
			c.emit(OpLdaUndefined, 0, 0, 0, -1)
			c.patchJump(jDone, len(c.ba.Code))
		}
		c.freeTemp(saved)
		return nil

	case *ast.NewExpr:
		saved := c.nextReg
		fnReg := c.allocReg()
		if err := c.compileExpr(ex.Callee); err != nil {
			return err
		}
		c.emit(OpStar, fnReg, 0, 0, -1)
		if argsHaveSpread(ex.Args) {
			c.ba.IgnitionOnly = true
			argsReg, err := c.compileSpreadArgsArray(ex.Args)
			if err != nil {
				return err
			}
			c.emit(OpConstructSpread, fnReg, argsReg, 0, c.allocCallFB())
		} else {
			argBase := c.nextReg
			for _, arg := range ex.Args {
				ar := c.allocReg()
				if err := c.compileExpr(arg); err != nil {
					return err
				}
				c.emit(OpStar, ar, 0, 0, -1)
			}
			c.emit(OpConstruct, fnReg, argBase, int32(len(ex.Args)), c.allocCallFB())
		}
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

func argsHaveSpread(args []ast.Expr) bool {
	for _, a := range args {
		if _, ok := a.(*ast.SpreadExpr); ok {
			return true
		}
	}
	return false
}

func (c *compiler) compileSpreadArgsArray(args []ast.Expr) (int32, error) {
	arrReg := c.allocReg()
	c.emit(OpCreateArray, arrReg, 0, 0, -1)
	c.emit(OpStar, arrReg, 0, 0, -1)
	for _, arg := range args {
		if sp, ok := arg.(*ast.SpreadExpr); ok {
			if err := c.compileExpr(sp.Arg); err != nil {
				return 0, err
			}
			c.emit(OpArrayAppendIter, arrReg, 0, 0, -1)
		} else {
			if err := c.compileExpr(arg); err != nil {
				return 0, err
			}
			c.emit(OpArrayPush, arrReg, 0, 0, -1)
		}
	}
	return arrReg, nil
}

func (c *compiler) compilePatternStore(pat ast.Expr, valReg int32, isDecl bool, declKind ast.TokenKind) error {
	switch p := pat.(type) {
	case *ast.Ident:
		c.emit(OpLdar, valReg, 0, 0, -1)
		if isDecl {
			slot := c.declareVar(p.Name, declKind)
			c.storeDeclared(p.Name, slot)
		} else {
			c.compileIdentStore(p.Name)
		}
		return nil

	case *ast.MemberExpr:
		saved := c.nextReg
		objReg := c.allocReg()
		if err := c.compileExpr(p.Object); err != nil {
			return err
		}
		c.emit(OpStar, objReg, 0, 0, -1)
		if p.Computed {
			keyReg := c.allocReg()
			if err := c.compileExpr(p.Index); err != nil {
				return err
			}
			c.emit(OpStar, keyReg, 0, 0, -1)
			c.emit(OpLdar, valReg, 0, 0, -1)
			c.emit(OpSetKeyedProperty, objReg, keyReg, 0, -1)
		} else {
			c.emit(OpLdar, valReg, 0, 0, -1)
			c.emit(OpSetNamedProperty, objReg, c.internName(c.resolvePropName(p.Property)), 0, c.allocPropFB())
		}
		c.freeTemp(saved)
		return nil

	case *ast.AssignPattern:
		saved := c.nextReg
		effReg := c.allocReg()
		undefReg := c.allocReg()
		c.emit(OpLdar, valReg, 0, 0, -1)
		c.emit(OpStar, effReg, 0, 0, -1)
		c.emit(OpLdaUndefined, 0, 0, 0, -1)
		c.emit(OpStar, undefReg, 0, 0, -1)
		c.emit(OpLdar, effReg, 0, 0, -1)
		c.emit(OpTestEqualStrict, undefReg, 0, 0, c.allocCompareFB())
		jSkip := c.emit(OpJumpIfFalse, 0, 0, 0, -1)
		if err := c.compileExpr(p.Right); err != nil {
			return err
		}
		c.emit(OpStar, effReg, 0, 0, -1)
		c.patchJump(jSkip, len(c.ba.Code))
		if err := c.compilePatternStore(p.Left, effReg, isDecl, declKind); err != nil {
			return err
		}
		if !isDecl {
			c.freeTemp(saved)
		}
		return nil

	case *ast.ArrayPattern:
		c.ba.IgnitionOnly = true
		saved := c.nextReg
		arrReg := c.allocReg()
		c.emit(OpLdar, valReg, 0, 0, -1)
		c.emit(OpGetIterValues, 0, 0, 0, -1)
		c.emit(OpStar, arrReg, 0, 0, -1)
		for i, el := range p.Elements {
			if el == nil {
				continue
			}
			elReg := c.allocReg()
			c.emit(OpLdaSmi, int32(i), 0, 0, -1)
			c.emit(OpGetKeyedProperty, arrReg, 0, 0, -1)
			c.emit(OpStar, elReg, 0, 0, -1)
			if err := c.compilePatternStore(el, elReg, isDecl, declKind); err != nil {
				return err
			}
		}
		if p.Rest != nil {
			restReg := c.allocReg()
			c.emit(OpArraySliceFrom, arrReg, int32(len(p.Elements)), 0, -1)
			c.emit(OpStar, restReg, 0, 0, -1)
			if err := c.compilePatternStore(p.Rest, restReg, isDecl, declKind); err != nil {
				return err
			}
		}
		if !isDecl {
			c.freeTemp(saved)
		}
		return nil

	case *ast.ObjectPattern:
		c.ba.IgnitionOnly = true
		saved := c.nextReg
		var exclRegs []int32
		for _, prop := range p.Props {
			propReg := c.allocReg()
			if prop.Computed != nil {
				keyReg := c.allocReg()
				if err := c.compileExpr(prop.Computed); err != nil {
					return err
				}
				c.emit(OpStar, keyReg, 0, 0, -1)
				if p.Rest != nil {
					exclRegs = append(exclRegs, keyReg)
				}
				c.emit(OpLdar, keyReg, 0, 0, -1)
				c.emit(OpGetKeyedProperty, valReg, 0, 0, -1)
			} else {
				if p.Rest != nil {
					kr := c.allocReg()
					kIdx := c.addConst(value.FromString(prop.Key))
					c.emit(OpLdaConstant, kIdx, 0, 0, -1)
					c.emit(OpStar, kr, 0, 0, -1)
					exclRegs = append(exclRegs, kr)
				}
				c.emit(OpGetNamedProperty, valReg, c.internName(prop.Key), 0, c.allocPropFB())
			}
			c.emit(OpStar, propReg, 0, 0, -1)
			if err := c.compilePatternStore(prop.Value, propReg, isDecl, declKind); err != nil {
				return err
			}
		}
		if p.Rest != nil {
			exclArrReg := c.allocReg()
			c.emit(OpCreateArray, exclArrReg, 0, 0, -1)
			c.emit(OpStar, exclArrReg, 0, 0, -1)
			for _, kr := range exclRegs {
				c.emit(OpLdar, kr, 0, 0, -1)
				c.emit(OpArrayPush, exclArrReg, 0, 0, -1)
			}
			restReg := c.allocReg()
			c.emit(OpCopyDataPropertiesExcept, valReg, exclArrReg, 0, -1)
			c.emit(OpStar, restReg, 0, 0, -1)
			if err := c.compilePatternStore(p.Rest, restReg, isDecl, declKind); err != nil {
				return err
			}
		}
		if !isDecl {
			c.freeTemp(saved)
		}
		return nil

	default:
		return fmt.Errorf("unsupported destructuring pattern %T", pat)
	}
}

func (c *compiler) compileAssign(ex *ast.AssignExpr) error {
	// Logical assignment operators: &&=, ||=, ??=
	if ex.Op == ast.TokLogAndAssign || ex.Op == ast.TokLogOrAssign || ex.Op == ast.TokNullishAssign {
		if id, ok := ex.Left.(*ast.Ident); ok {
			if err := c.compileIdentLoad(id.Name); err != nil {
				return err
			}
			var jSkip int
			switch ex.Op {
			case ast.TokLogAndAssign:
				jSkip = c.emit(OpJumpIfFalse, 0, 0, 0, -1)
			case ast.TokLogOrAssign:
				jSkip = c.emit(OpJumpIfTrue, 0, 0, 0, -1)
			case ast.TokNullishAssign:
				jSkip = c.emit(OpJumpIfNotNullish, 0, 0, 0, -1)
			}
			if err := c.compileExpr(ex.Right); err != nil {
				return err
			}
			c.compileIdentStore(id.Name)
			c.patchJump(jSkip, len(c.ba.Code))
			return nil
		}
		if mem, ok := ex.Left.(*ast.MemberExpr); ok {
			saved := c.nextReg
			objReg := c.allocReg()
			if err := c.compileExpr(mem.Object); err != nil {
				return err
			}
			c.emit(OpStar, objReg, 0, 0, -1)
			var keyReg int32
			if mem.Computed {
				keyReg = c.allocReg()
				if err := c.compileExpr(mem.Index); err != nil {
					return err
				}
				c.emit(OpStar, keyReg, 0, 0, -1)
				c.emit(OpGetKeyedProperty, objReg, 0, 0, -1)
			} else {
				c.emit(OpGetNamedProperty, objReg, c.internName(c.resolvePropName(mem.Property)), 0, c.allocPropFB())
			}
			var jSkip int
			switch ex.Op {
			case ast.TokLogAndAssign:
				jSkip = c.emit(OpJumpIfFalse, 0, 0, 0, -1)
			case ast.TokLogOrAssign:
				jSkip = c.emit(OpJumpIfTrue, 0, 0, 0, -1)
			case ast.TokNullishAssign:
				jSkip = c.emit(OpJumpIfNotNullish, 0, 0, 0, -1)
			}
			if err := c.compileExpr(ex.Right); err != nil {
				return err
			}
			if mem.Computed {
				c.emit(OpSetKeyedProperty, objReg, keyReg, 0, -1)
			} else {
				c.emit(OpSetNamedProperty, objReg, c.internName(c.resolvePropName(mem.Property)), 0, c.allocPropFB())
			}
			c.patchJump(jSkip, len(c.ba.Code))
			c.freeTemp(saved)
			return nil
		}
	}
	switch lhs := ex.Left.(type) {
	case *ast.ArrayPattern, *ast.ObjectPattern:
		saved := c.nextReg
		valReg := c.allocReg()
		if err := c.compileExpr(ex.Right); err != nil {
			return err
		}
		c.emit(OpStar, valReg, 0, 0, -1)
		if err := c.compilePatternStore(lhs, valReg, false, 0); err != nil {
			return err
		}
		c.emit(OpLdar, valReg, 0, 0, -1)
		c.freeTemp(saved)
		return nil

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
			nameIdx := c.internName(c.resolvePropName(lhs.Property))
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
