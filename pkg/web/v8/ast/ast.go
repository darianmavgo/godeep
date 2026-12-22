package ast

// Program is the root AST node for a script.
type Program struct {
	Body []Stmt
}

// Stmt is a JavaScript statement.
type Stmt interface {
	stmtNode()
}

// Expr is a JavaScript expression.
type Expr interface {
	exprNode()
}

// --- Statements ---

type BlockStmt struct {
	Body []Stmt
}

type ExprStmt struct {
	Expr Expr
}

type VarDecl struct {
	Kind    TokenKind // TokVar, TokLet, TokConst
	Name    string    // non-empty for simple identifier
	Pattern Expr      // non-nil for destructuring (*ArrayPattern, *ObjectPattern)
	Init    Expr      // may be nil
}

type VarDeclList struct {
	Decls []*VarDecl
}

type FuncDecl struct {
	Name          string
	Params        []string
	ParamPatterns []Expr // parallel to Params; non-nil if param is destructuring pattern
	Defaults      []Expr // parallel to Params; nil if no default
	RestParam     bool   // true if last param is ...rest
	Async         bool
	Generator     bool
	Body          []Stmt
	Source        string
}

type ReturnStmt struct {
	Arg Expr // may be nil
}

type IfStmt struct {
	Cond Expr
	Then Stmt
	Else Stmt // may be nil
}

type WhileStmt struct {
	Cond Expr
	Body Stmt
}

type DoWhileStmt struct {
	Body Stmt
	Cond Expr
}

type ForStmt struct {
	Init Stmt // *VarDeclList, *ExprStmt, or nil
	Cond Expr // may be nil
	Post Expr // may be nil
	Body Stmt
}

type ForInOfStmt struct {
	IsOf    bool // true for for..of, false for for..in
	IsAwait bool // true for for await (.. of ..)
	IsDecl  bool
	Kind    TokenKind // TokVar, TokLet, TokConst
	Name    string
	Pattern Expr // non-nil for destructuring loop target
	Iter    Expr
	Body    Stmt
}

type LabeledStmt struct {
	Label string
	Body  Stmt
}

type BreakStmt struct {
	Label string
}
type ContinueStmt struct {
	Label string
}

type SwitchCase struct {
	Test Expr // nil for default
	Body []Stmt
}

type SwitchStmt struct {
	Discriminant Expr
	Cases        []SwitchCase
}

type TryStmt struct {
	Try        []Stmt
	CatchParam string // empty if no catch
	HasCatch   bool
	Catch      []Stmt
	Finally    []Stmt
}

type ThrowStmt struct {
	Arg Expr
}

type WithStmt struct {
	Object Expr
	Body   Stmt
}

type ClassDecl struct {
	Name        string
	SuperName   string
	SuperExpr   Expr
	Constructor *FuncExpr
	Methods     []ClassMethod
	Fields      []ClassField
}

type ClassExpr struct {
	Name        string
	SuperName   string
	SuperExpr   Expr
	Constructor *FuncExpr
	Methods     []ClassMethod
	Fields      []ClassField
}

type ClassMethod struct {
	Name     string
	Computed Expr   // non-nil for [expr]() {}
	Kind     string // "", "get", "set"
	Static   bool
	Fn       *FuncExpr
}

type ClassField struct {
	Name        string
	Computed    Expr
	Init        Expr // nil if uninitialized (`x;`)
	Static      bool
	StaticBlock []Stmt // non-nil for ES2022 `static { ... }`
}

// --- Expressions ---

type NumberLit struct {
	Raw   string
	Value float64
	IsInt bool
	Int64 int64
}

type BigIntLit struct {
	Raw string
}

type StringLit struct {
	Value string
}

type TemplateLit struct {
	Quasis []string
	Exprs  []Expr
}

type RegExpLit struct {
	Pattern string
	Flags   string
}

type SpreadExpr struct {
	Arg Expr
}

type ArrayPattern struct {
	Elements []Expr // nil for elision
	Rest     Expr   // may be nil
}

type ObjectPatternProp struct {
	Key      string
	Computed Expr // non-nil for [expr]: pattern
	Value    Expr // target pattern (*Ident, *AssignPattern, *ArrayPattern, *ObjectPattern)
}

type ObjectPattern struct {
	Props []ObjectPatternProp
	Rest  Expr // may be nil
}

type AssignPattern struct {
	Left  Expr
	Right Expr
}

type BoolLit struct {
	Value bool
}

type NullLit struct{}
type ThisExpr struct{}
type SuperExpr struct{}
type NewTargetExpr struct{}

type Ident struct {
	Name string
}

type ArrayLit struct {
	Elements []Expr
}

type ObjectProp struct {
	Key      string
	Kind     string // "", "get", "set"
	Computed Expr   // non-nil for [expr]: val
	Spread   bool   // true for ...expr
	Value    Expr
}

type ObjectLit struct {
	Props []ObjectProp
}

type FuncExpr struct {
	Name          string
	Params        []string
	ParamPatterns []Expr // parallel to Params; non-nil if param is destructuring pattern
	Defaults      []Expr // parallel to Params; nil if no default
	RestParam     bool   // true if last param is ...rest
	Async         bool
	Generator     bool
	Body          []Stmt
	Arrow         bool
	Source        string
}

type YieldExpr struct {
	Delegate bool // true for yield*
	Arg      Expr // may be nil
}

type AwaitExpr struct {
	Arg Expr
}

type UnaryExpr struct {
	Op  TokenKind
	Arg Expr
}

type UpdateExpr struct {
	Op     TokenKind // TokInc or TokDec
	Arg    Expr
	Prefix bool
}

type BinaryExpr struct {
	Op    TokenKind
	Left  Expr
	Right Expr
}

type LogicalExpr struct {
	Op    TokenKind // TokAnd, TokOr, TokNullish
	Left  Expr
	Right Expr
}

type CondExpr struct {
	Cond Expr
	Then Expr
	Else Expr
}

type AssignExpr struct {
	Op    TokenKind // TokAssign, TokPlusAssign, etc.
	Left  Expr
	Right Expr
}

type MemberExpr struct {
	Object   Expr
	Property string // static property if !Computed
	Index    Expr   // computed property if Computed
	Computed bool
	Optional bool
}

type CallExpr struct {
	Callee   Expr
	Args     []Expr
	Optional bool
}

type NewExpr struct {
	Callee Expr
	Args   []Expr
}

type SeqExpr struct {
	Exprs []Expr
}

func (*BlockStmt) stmtNode()    {}
func (*ExprStmt) stmtNode()     {}
func (*VarDecl) stmtNode()      {}
func (*VarDeclList) stmtNode()  {}
func (*FuncDecl) stmtNode()     {}
func (*ReturnStmt) stmtNode()   {}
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

func (*NumberLit) exprNode()  {}
func (*BigIntLit) exprNode()  {}
func (*StringLit) exprNode()     {}
func (*TemplateLit) exprNode()   {}
func (*RegExpLit) exprNode()     {}
func (*SpreadExpr) exprNode()    {}
func (*ArrayPattern) exprNode()  {}
func (*ObjectPattern) exprNode() {}
func (*AssignPattern) exprNode() {}
func (*BoolLit) exprNode()    {}
func (*NullLit) exprNode()    {}
func (*ThisExpr) exprNode()      {}
func (*SuperExpr) exprNode()     {}
func (*NewTargetExpr) exprNode() {}
func (*ClassExpr) exprNode()  {}
func (*Ident) exprNode()      {}
func (*ArrayLit) exprNode()   {}
func (*ObjectLit) exprNode()  {}
func (*FuncExpr) exprNode()   {}
func (*YieldExpr) exprNode()  {}
func (*AwaitExpr) exprNode()  {}
func (*UnaryExpr) exprNode()  {}
func (*UpdateExpr) exprNode() {}
func (*BinaryExpr) exprNode() {}
func (*LogicalExpr) exprNode() {}
func (*CondExpr) exprNode()   {}
func (*AssignExpr) exprNode() {}
func (*MemberExpr) exprNode() {}
func (*CallExpr) exprNode()   {}
func (*NewExpr) exprNode()    {}
func (*SeqExpr) exprNode()    {}
