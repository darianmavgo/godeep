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
	TokPrivate      // #name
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
	TokAssign         // =
	TokPlusAssign     // +=
	TokMinusAssign    // -=
	TokStarAssign     // *=
	TokStarStarAssign // **=
	TokSlashAssign    // /=
	TokPctAssign      // %=
	TokAndAssign      // &=
	TokOrAssign       // |=
	TokXorAssign      // ^=
	TokShlAssign      // <<=
	TokShrAssign      // >>=
	TokUShrAssign     // >>>=
	TokLogAndAssign   // &&=
	TokLogOrAssign    // ||=
	TokNullishAssign  // ??=
	TokPlus           // +
	TokMinus          // -
	TokStar           // *
	TokStarStar       // **
	TokSlash          // /
	TokPct            // %
	TokInc            // ++
	TokDec            // --
	TokBitAnd         // &
	TokBitOr          // |
	TokBitXor         // ^
	TokBitNot         // ~
	TokShl            // <<
	TokShr            // >>
	TokUShr           // >>>
	TokNot            // !
	TokAnd            // &&
	TokOr             // ||
	TokNullish        // ??
	TokEq             // ==
	TokNeq            // !=
	TokStrictEq       // ===
	TokStrictNeq      // !==
	TokLT             // <
	TokLE             // <=
	TokGT             // >
	TokGE             // >=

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
	TokImport
	TokExport
	TokEnum
	TokDebugger
)

// Token is a single lexical token with source position.
type Token struct {
	Kind          TokenKind
	Lit           string // cooked value
	Raw           string // for templates
	Num           float64
	Flags         string // for TokRegExp
	Pos           int
	End           int
	Escaped       bool   // contains an escape
	Octal         bool   // legacy octal, an error in strict mode
	OctalPos      int    // of the first octal escape in a string, or the bad one in a template
	Octal89       bool   // \8 or \9, which strict mode names separately
	BadEscape     string // template with an invalid escape: the error
	NewlineBefore bool
}

var keywords = map[string]TokenKind{
	"var":        TokVar,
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
	"import":     TokImport,
	"export":     TokExport,
	"enum":       TokEnum,
	"debugger":   TokDebugger,
	"super":      TokSuper,
	"with":       TokWith,
}

// Reserved reports whether word is a keyword that no function has as its name, unlike
// super, let and await (the opposite of V8's Token::IsCallable).
func Reserved(word string) bool {
	k, ok := keywords[word]
	return ok && k != TokSuper
}
