// Package ast implements a pure-Go ECMAScript lexer, parser, and AST for the
// godeep V8-style tiered JavaScript execution pipeline.
package ast

// TokenKind identifies a lexical token.
type TokenKind uint8

const (
	TokEOF TokenKind = iota
	TokIllegal

	// Literals
	TokIdent
	TokNumber
	TokBigInt
	TokString
	TokTemplate     // `...` (no interpolation)
	TokTemplateHead // `...${
	TokTemplateMid  // }...${
	TokTemplateTail // }...`
	TokRegExp       // /pattern/flags

	// Punctuation
	TokLParen    // (
	TokRParen    // )
	TokLBrace    // {
	TokRBrace    // }
	TokLBracket  // [
	TokRBracket  // ]
	TokDot       // .
	TokSpread    // ...
	TokComma     // ,
	TokSemicolon // ;
	TokColon     // :
	TokQuestion  // ?
	TokOptChain  // ?.
	TokArrow     // =>

	// Operators
	TokAssign       // =
	TokPlusAssign   // +=
	TokMinusAssign  // -=
	TokStarAssign   // *=
	TokSlashAssign  // /=
	TokPctAssign    // %=
	TokAndAssign    // &=
	TokOrAssign     // |=
	TokXorAssign    // ^=
	TokShlAssign    // <<=
	TokShrAssign    // >>=
	TokUShrAssign   // >>>=
	TokLogAndAssign // &&=
	TokLogOrAssign  // ||=
	TokNullishAssign // ??=
	TokPlus         // +
	TokMinus        // -
	TokStar         // *
	TokStarStar     // **
	TokSlash        // /
	TokPct          // %
	TokInc          // ++
	TokDec          // --
	TokBitAnd       // &
	TokBitOr        // |
	TokBitXor       // ^
	TokBitNot       // ~
	TokShl          // <<
	TokShr          // >>
	TokUShr         // >>>
	TokNot          // !
	TokAnd          // &&
	TokOr           // ||
	TokNullish      // ??
	TokEq           // ==
	TokNeq          // !=
	TokStrictEq     // ===
	TokStrictNeq    // !==
	TokLT           // <
	TokLE           // <=
	TokGT           // >
	TokGE           // >=

	// Keywords
	TokVar
	TokLet
	TokConst
	TokFunction
	TokReturn
	TokIf
	TokElse
	TokWhile
	TokDo
	TokFor
	TokBreak
	TokContinue
	TokSwitch
	TokCase
	TokDefault
	TokTry
	TokCatch
	TokFinally
	TokThrow
	TokNew
	TokThis
	TokTrue
	TokFalse
	TokNull
	TokTypeof
	TokVoid
	TokDelete
	TokIn
	TokOf
	TokInstanceof
	TokClass
	TokExtends
	TokSuper
	TokWith
)

// Token is a single lexical token with source position.
type Token struct {
	Kind          TokenKind
	Lit           string
	Flags         string // for TokRegExp
	Pos           int
	End           int
	Line          int
	NewlineBefore bool
}

var keywords = map[string]TokenKind{
	"var":        TokVar,
	"let":        TokLet,
	"const":      TokConst,
	"function":   TokFunction,
	"return":     TokReturn,
	"if":         TokIf,
	"else":       TokElse,
	"while":      TokWhile,
	"do":         TokDo,
	"for":        TokFor,
	"break":      TokBreak,
	"continue":   TokContinue,
	"switch":     TokSwitch,
	"case":       TokCase,
	"default":    TokDefault,
	"try":        TokTry,
	"catch":      TokCatch,
	"finally":    TokFinally,
	"throw":      TokThrow,
	"new":        TokNew,
	"this":       TokThis,
	"true":       TokTrue,
	"false":      TokFalse,
	"null":       TokNull,
	"typeof":     TokTypeof,
	"void":       TokVoid,
	"delete":     TokDelete,
	"in":         TokIn,
	"instanceof": TokInstanceof,
	"class":      TokClass,
	"extends":    TokExtends,
	"super":      TokSuper,
	"with":       TokWith,
}
