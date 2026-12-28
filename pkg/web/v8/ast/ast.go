package ast

// Program is the root AST node of a script or of eval code, with every
// identifier resolved to its variable.
type Program struct {
	Blocks *Blocks // if Options.Blocks
	Body   []Stmt
	Strict bool
	Async  bool // see Options.Repl
	Src    string
	Scope  *Scope
	// Fn describes the top level as if it were a function (what it uses).
	Fn *Func
	// VarNames and FuncDecls are the var-scoped declarations of the top level,
	// LexVars the let, const and class ones, for the caller to instantiate.
	VarNames []string
	Funcs    []*FuncDecl
	LexVars  []*Var
	// AnnexB are functions in blocks that become vars too if nothing is in the way.
	AnnexB []string
	// Module is set for a module; its variables are all captured, in the
	// scopes Fn.Scope (var and function) and Scope (the others and imports).
	Module *Module
}

// Stmt is a JavaScript statement.
type Stmt interface{ stmtNode() }

// Expr is a JavaScript expression or a binding pattern.
type Expr interface{ exprNode() }

type (
	BlockStmt struct {
		Body     []Stmt
		Scope    *Scope
		Pos, End int
	}
	DebuggerStmt struct{ Pos int }
	ExprStmt     struct {
		Expr Expr
		Pos  int
	}

	VarDecl struct {
		Target Expr // *Ident, *ArrayPattern or *ObjectPattern
		Init   Expr // may be nil
		// Where Init is, and the last token of Target.
		Pos, End, last int
	}
	VarDeclList struct {
		Kind  TokenKind // TokVar, TokLet, TokConst
		Using int       // 1 for using, 2 for await using; Kind is TokConst
		Decls []*VarDecl
	}
	FuncDecl struct {
		Name string
		Fn   *Func
		Id   *Ident // binding in the scope that contains the declaration
		// VarId is set for a sloppy-mode function in a block: evaluating the
		// declaration also assigns the function to this outer var (Annex B.3.3).
		VarId *Ident
	}
	ReturnStmt struct {
		Arg Expr
		Pos int
		End int // after its semicolon
		// The statement is an arrow function's expression, which begins at Pos.
		Implied bool
	}
	IfStmt struct {
		Cond       Expr
		Then, Else Stmt
		Pos        int
	}
	WhileStmt struct {
		Cond Expr
		Body Stmt
		Pos  int // of Cond
	}
	DoWhileStmt struct {
		Body Stmt
		Cond Expr
		Pos  int // of Cond
	}
	ForStmt struct {
		Init  Stmt // *VarDeclList, *ExprStmt or nil
		Cond  Expr
		Post  Expr
		Body  Stmt
		Scope *Scope // non-nil for let/const loops
		From  int    // the parenthesis
		To    int

		CondPos, PostPos int
		Semi             int // after the declarations, if functions in the loop may keep those of each turn, or 0
	}
	ForInOfStmt struct {
		IsOf, IsAwait bool
		Kind          TokenKind // TokVar, TokLet, TokConst; 0 without a declaration
		Target        Expr      // binding or assignment target
		Using         int       // as in VarDeclList
		VarInit       Expr      // for (var x = init in o), Annex B
		Iter          Expr
		Body          Stmt
		Scope         *Scope // let/const bindings, one per iteration
		HeadScope     *Scope // the same names in TDZ while Iter is evaluated
		Pos, End      int    // of Iter
		From, To      int    // the parenthesis, and the end
		Last          int    // the last token of a declared Target
	}
	LabeledStmt struct {
		Label string
		Body  Stmt
	}
	BreakStmt struct {
		Label string
		Pos   int
	}
	ContinueStmt struct {
		Label string
		Pos   int
	}
	SwitchCase struct {
		Test Expr // nil for default
		Body []Stmt
	}
	SwitchStmt struct {
		Discriminant Expr
		Cases        []SwitchCase
		Scope        *Scope
		Pos          int
		From, To     int // the braces
	}
	TryStmt struct {
		Try        *BlockStmt
		HasCatch   bool
		Param      Expr   // nil without a binding
		CatchScope *Scope // the parameter's scope
		CatchPos   int    // its parenthesis
		Catch      *BlockStmt
		Finally    *BlockStmt // nil if none
	}
	ThrowStmt struct {
		Arg Expr
		Pos int
	}
	WithStmt struct {
		Object Expr
		Body   Stmt
		Scope  *Scope
		Pos    int
		From   int // where Body begins
		To     int
	}
	ClassDecl struct {
		Id    *Ident
		Class *ClassExpr
	}
	// FieldDef defines one class field on this. It appears only in the body of
	// ClassExpr.Fields and ClassExpr.Statics.
	FieldDef struct {
		Key    PropKey
		KeyRef *Ident // computed key, evaluated with the class definition
		Init   Expr
		InitAt int    // where Init begins
		Method *Ident // private method or accessor, made with the class
		Kind   string
	}
	StaticBlock struct{ Fn *Func }
)

// PropKey is the name of a property in an object literal, pattern or class.
type PropKey struct {
	Name     string
	Computed Expr   // non-nil for [expr]
	Private  *Ident // non-nil for #name
	Pos      int
	ExprAt   int // where Computed begins
}

// FuncKind says how a function was written.
type FuncKind uint8

const (
	FuncNormal FuncKind = iota
	FuncMethod
	FuncGetter
	FuncSetter
	FuncCtor
	FuncDerivedCtor
	FuncFieldInit
)

// Func is any function: declaration, expression, arrow, method.
type Func struct {
	Name      string
	Kind      FuncKind
	Params    []Expr // *Ident, pattern, *AssignPattern; the last may be *RestElement
	Body      []Stmt
	Arrow     bool
	Async     bool
	Generator bool
	Strict    bool
	Simple    bool // parameters are plain identifiers
	Length    int
	Source    string
	Pos, End  int
	Scope     *Scope // parameters, and the body's vars unless BodyScope is set
	BodyScope *Scope // separate var scope when parameters have expressions
	SelfName  *Var   // binding of a named function expression, in SelfScope
	SelfScope *Scope
	Funcs     []*FuncDecl // declarations to instantiate on entry
	HasEval   bool        // contains a direct eval
	OuterThis bool        // an arrow function that uses this, or has one in it that does

	// Implicit bindings, nil when the function does not need them.
	This, NewTarget, HomeObj, Self, Arguments *Var

	// For Forget and Recall.
	at    int // 1 + where the parameters start
	from  origin
	cold  bool   // Forget has been called
	outer *Scope // of a function without its tree
}

type (
	NumberLit struct{ Value float64 }
	BigIntLit struct{ Raw string }
	StringLit struct {
		Value string
		Pos   int
	}
	TemplateLit struct {
		Quasis []string
		Exprs  []Expr
	}
	TaggedTemplate struct {
		Tag      Expr
		Cooked   []*string // nil for an invalid escape
		Raw      []string
		Exprs    []Expr
		Pos, End int
	}
	RegExpLit  struct{ Pattern, Flags string }
	SpreadExpr struct {
		Arg      Expr
		Pos, End int  // of Arg
		comma    bool // a trailing comma follows
	}
	RestElement struct{ Arg Expr }

	ArrayPattern struct {
		Elements []Expr // nil for elision
		Rest     Expr
		Pos      int
	}
	ObjectPatternProp struct {
		Key   PropKey
		Value Expr
	}
	ObjectPattern struct {
		Props []ObjectPatternProp
		Rest  Expr
		Pos   int
	}
	AssignPattern struct {
		Left, Right Expr
		Pos, End    int // of Right
	}

	BoolLit struct{ Value bool }
	NullLit struct{}
	// ThisExpr has Var set when this lives in a variable: in arrow functions,
	// derived constructors and functions with eval.
	ThisExpr struct {
		Ref *Ident
		Pos int
	}
	SuperExpr struct {
		Home, This, Self, NewTarget *Ident
		Pos                         int
	}
	NewTargetExpr struct{ Ref *Ident }
	ImportCall    struct {
		Arg, Options Expr
		Phase        string // "defer" for import.defer()
	}
	ImportMeta struct{}

	// Ident is a reference to or a declaration of a variable.
	Ident struct {
		Name    string
		Pos     int
		Var     *Var // nil: global, or dynamic
		Dynamic bool // must be looked up by name in the scope chain
		Check   bool // may be read before its initialization
		Paren   bool // parenthesized
	}
	ArrayLit struct {
		Elements []Expr // nil for a hole
		Paren    bool
		Pos      int
		comma    bool    // trailing comma after the last element
		at       []int32 // where the elements begin, for errors
	}
	ObjectProp struct {
		Key       PropKey
		Kind      string // "", "get", "set", "method", "spread", "proto"
		Value     Expr
		shorthand bool
		coverInit bool // {a = 1}, only valid as a pattern
		Pos       int  // of the value; of a method, where it begins
	}
	ObjectLit struct {
		Props []ObjectProp
		Paren bool
		Pos   int
		comma bool // trailing comma after the last property
	}
	FuncExpr  struct{ Fn *Func }
	ClassExpr struct {
		Name       string
		Super      Expr
		Ctor       *Func // nil for the default constructor
		Members    []ClassMember
		Fields     *Func // defines the instance fields and private methods
		Statics    *Func // defines the static ones and runs static blocks
		Scope      *Scope
		PrivScope  *Scope // of the private names, if the heritage must not see them
		NameVar    *Var
		Private    []*Var
		StaticSelf bool
		Source     string
		Pos, End   int
	}
	ClassMember struct {
		Kind   string // "method", "get", "set", "field", "static-block", "accessor"
		Static bool
		Key    PropKey
		KeyVar *Ident // where a computed field key is kept
		Fn     *Func
		Init   Expr
		InitAt int // where Init begins
		Pos    int // of the first word, and the end without the semicolon
		End    int
	}
	YieldExpr struct {
		Delegate bool
		Arg      Expr
		Pos, End int // of Arg, or of the yield without one
		Tok      int // of the yield
	}
	AwaitExpr struct {
		Arg Expr
		Pos int
	}
	UnaryExpr struct {
		Op  TokenKind
		Arg Expr
		Pos int
	}
	UpdateExpr struct {
		Op     TokenKind // TokInc or TokDec
		OpPos  int
		Arg    Expr
		Prefix bool
	}
	BinaryExpr struct {
		Op          TokenKind
		Left, Right Expr
		Pos, End    int // of Right; for in and instanceof, Pos is the operator
	}
	LogicalExpr struct {
		Op          TokenKind // TokAnd, TokOr, TokNullish
		Left, Right Expr
		paren       bool
		Pos         int // of the operator; for ??, of Right
	}
	CondExpr   struct{ Cond, Then, Else Expr }
	AssignExpr struct {
		Op          TokenKind // TokAssign, TokPlusAssign, etc.
		Left, Right Expr
		Pos, End    int // of Right
		OpPos       int
		paren       bool
	}
	MemberExpr struct {
		Object   Expr
		Property string // static property if Index and Private are nil
		Index    Expr
		Private  *Ident
		Optional bool
		Pos, End int
		ObjEnd   int
		NamePos  int
	}
	CallExpr struct {
		Callee    Expr
		Args      []Expr
		Optional  bool
		Eval      bool   // direct eval
		EvalScope *Scope // where the eval is
		Pos, End  int    // of the callee
	}
	NewExpr struct {
		Callee   Expr
		Args     []Expr
		Pos, End int // of the callee
	}
	SeqExpr struct{ Exprs []Expr }
	// OptChain bounds a chain containing ?. so a short circuit skips all of it.
	OptChain struct{ Expr Expr }
)

func (*BlockStmt) stmtNode()    {}
func (*ExprStmt) stmtNode()     {}
func (*VarDeclList) stmtNode()  {}
func (*FuncDecl) stmtNode()     {}
func (*ReturnStmt) stmtNode()   {}
func (*DebuggerStmt) stmtNode() {}
func (*IfStmt) stmtNode()       {}
func (*WhileStmt) stmtNode()    {}
func (*DoWhileStmt) stmtNode()  {}
func (*ForStmt) stmtNode()      {}
func (*ForInOfStmt) stmtNode()  {}
func (*LabeledStmt) stmtNode()  {}
func (*BreakStmt) stmtNode()    {}
func (*ContinueStmt) stmtNode() {}
func (*SwitchStmt) stmtNode()   {}
func (*TryStmt) stmtNode()      {}
func (*ThrowStmt) stmtNode()    {}
func (*WithStmt) stmtNode()     {}
func (*ClassDecl) stmtNode()    {}
func (*FieldDef) stmtNode()     {}
func (*StaticBlock) stmtNode()  {}

func (*NumberLit) exprNode()      {}
func (*BigIntLit) exprNode()      {}
func (*StringLit) exprNode()      {}
func (*TemplateLit) exprNode()    {}
func (*TaggedTemplate) exprNode() {}
func (*RegExpLit) exprNode()      {}
func (*SpreadExpr) exprNode()     {}
func (*RestElement) exprNode()    {}
func (*ArrayPattern) exprNode()   {}
func (*ObjectPattern) exprNode()  {}
func (*AssignPattern) exprNode()  {}
func (*BoolLit) exprNode()        {}
func (*NullLit) exprNode()        {}
func (*ThisExpr) exprNode()       {}
func (*SuperExpr) exprNode()      {}
func (*NewTargetExpr) exprNode()  {}
func (*ImportCall) exprNode()     {}
func (*ImportMeta) exprNode()     {}
func (*ClassExpr) exprNode()      {}
func (*Ident) exprNode()          {}
func (*ArrayLit) exprNode()       {}
func (*ObjectLit) exprNode()      {}
func (*FuncExpr) exprNode()       {}
func (*YieldExpr) exprNode()      {}
func (*AwaitExpr) exprNode()      {}
func (*UnaryExpr) exprNode()      {}
func (*UpdateExpr) exprNode()     {}
func (*BinaryExpr) exprNode()     {}
func (*LogicalExpr) exprNode()    {}
func (*CondExpr) exprNode()       {}
func (*AssignExpr) exprNode()     {}
func (*MemberExpr) exprNode()     {}
func (*CallExpr) exprNode()       {}
func (*NewExpr) exprNode()        {}
func (*SeqExpr) exprNode()        {}
func (*OptChain) exprNode()       {}
