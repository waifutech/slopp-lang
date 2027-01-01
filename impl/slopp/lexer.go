package slopp

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// TokKind is a token kind.
type TokKind int

const (
	TEOF TokKind = iota
	TIdent
	TNumber
	TString
	TTrue
	TFalse
	TNil
	TLParen
	TRParen
	TLBrace
	TRBrace
	TLBrack
	TRBrack
	TComma
	TSemi
	TColon
	TEq
	TEqEq
	TNeq
	TArrow
	TPipe
	TAt
	TCap
	TDot
	TPlus
	TMinus
	TStar
	TSlash
	TLt
	TGt
	TLe
	TGe
	TUnderscore
	TNewline
	TDotDotDot
	TArm
)

var tokNames = map[TokKind]string{
	TEOF: "end of input", TIdent: "name", TNumber: "number", TString: "string",
	TTrue: "true", TFalse: "false", TNil: "nil", TLParen: "(", TRParen: ")",
	TLBrace: "{", TRBrace: "}", TLBrack: "[", TRBrack: "]", TComma: ",",
	TSemi: ";", TColon: ":", TEq: "=", TEqEq: "==", TNeq: "!=", TArrow: "->",
	TPipe: "|>", TAt: "@", TCap: "capability", TDot: ".", TPlus: "+", TMinus: "-",
	TStar: "*", TSlash: "/", TLt: "<", TGt: ">", TLe: "<=", TGe: ">=",
	TUnderscore: "_", TNewline: "end of line", TDotDotDot: "...", TArm: "?>",
}

func (k TokKind) String() string {
	if s, ok := tokNames[k]; ok {
		return s
	}
	return fmt.Sprintf("token(%d)", int(k))
}

// StrPart is one piece of a string literal: literal text or an
// interpolated expression's tokens.
type StrPart struct {
	Lit    string
	IsExpr bool
	Toks   []Token
	Line   int
	Col    int
}

// Token is a lexed token. Off/End are byte offsets into the source.
type Token struct {
	Kind      TokKind
	Text      string
	Num       float64
	IsInt     bool
	Parts     []StrPart // TString
	Line, Col int
	Off, End  int
	Tag       string // triple-string info tag (multi-line only)
}

var reserved = map[string]bool{"if": true, "and": true, "or": true, "return": true, "fail": true, "true": true, "false": true, "nil": true, "match": true}

type lexer struct {
	src       []rune
	pos       int
	line, col int
	stack     []rune // open brackets
	offs      []int  // byte offset per rune index
}

// Lex tokenizes a whole program. Consecutive newlines collapse into one.
func Lex(src string) ([]Token, error) {
	l := newLexer(src)
	var toks []Token
	for {
		t, err := l.next()
		if err != nil {
			return nil, err
		}
		if t.Kind == TNewline && (len(toks) == 0 || toks[len(toks)-1].Kind == TNewline) {
			continue
		}
		toks = append(toks, t)
		if t.Kind == TEOF {
			return toks, nil
		}
	}
}

func newLexer(src string) *lexer {
	l := &lexer{src: []rune(src), line: 1, col: 1}
	off := 0
	for _, r := range l.src {
		l.offs = append(l.offs, off)
		off += len(string(r))
	}
	l.offs = append(l.offs, off)
	return l
}

func (l *lexer) peekAt(i int) rune {
	if l.pos+i < len(l.src) {
		return l.src[l.pos+i]
	}
	return 0
}

func (l *lexer) advance() rune {
	r := l.src[l.pos]
	l.pos++
	if r == '\n' {
		l.line++
		l.col = 1
	} else {
		l.col++
	}
	return r
}

func (l *lexer) errf(line, col int, format string, args ...interface{}) error {
	return &SloppError{Kind: "syntax", Msg: fmt.Sprintf(format, args...), Line: line, Col: col}
}

// newlineSignificant: a newline is a token unless the innermost open
// bracket is ( or [.
func (l *lexer) newlineSignificant() bool {
	return len(l.stack) == 0 || l.stack[len(l.stack)-1] == '{'
}

func isIdentStart(r rune) bool { return r < 128 && unicode.IsLetter(r) }
func isIdentChar(r rune) bool {
	return r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_')
}

func (l *lexer) next() (Token, error) {
	for l.pos < len(l.src) {
		r := l.src[l.pos]
		if r == '#' {
			for l.pos < len(l.src) && l.src[l.pos] != '\n' {
				l.advance()
			}
			continue
		}
		if r == '\n' {
			line, col, off := l.line, l.col, l.offs[l.pos]
			l.advance()
			if l.newlineSignificant() {
				return Token{Kind: TNewline, Line: line, Col: col, Off: off, End: off}, nil
			}
			continue
		}
		if r == ' ' || r == '\t' || r == '\r' {
			l.advance()
			continue
		}
		break
	}
	line, col, start := l.line, l.col, l.pos
	tok := func(k TokKind, text string) (Token, error) {
		return Token{Kind: k, Text: text, Line: line, Col: col, Off: l.offs[start], End: l.offs[l.pos]}, nil
	}
	if l.pos >= len(l.src) {
		return tok(TEOF, "")
	}
	r := l.advance()
	switch {
	case r < 128 && unicode.IsDigit(r):
		isFloat := false
		for unicode.IsDigit(l.peekAt(0)) {
			l.advance()
		}
		if l.peekAt(0) == '.' && unicode.IsDigit(l.peekAt(1)) {
			isFloat = true
			l.advance()
			for unicode.IsDigit(l.peekAt(0)) {
				l.advance()
			}
		}
		if e := l.peekAt(0); e == 'e' || e == 'E' {
			isFloat = true
			l.advance()
			if s := l.peekAt(0); s == '+' || s == '-' {
				l.advance()
			}
			if !unicode.IsDigit(l.peekAt(0)) {
				return Token{}, l.errf(line, col, "bad number %s", string(l.src[start:l.pos]))
			}
			for unicode.IsDigit(l.peekAt(0)) {
				l.advance()
			}
		}
		if isIdentChar(l.peekAt(0)) {
			return Token{}, l.errf(line, col, "a number can't be followed directly by %q", string(l.peekAt(0)))
		}
		text := string(l.src[start:l.pos])
		t, _ := tok(TNumber, text)
		if !isFloat {
			t.IsInt = true
			return t, nil
		}
		f, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return Token{}, l.errf(line, col, "bad number %s", text)
		}
		t.Num = f
		return t, nil
	case isIdentStart(r):
		for isIdentChar(l.peekAt(0)) {
			l.advance()
		}
		if s := l.peekAt(0); s == '?' || (s == '!' && l.peekAt(1) != '=') {
			l.advance()
			if s == '?' && l.peekAt(0) == '>' {
				full := string(l.src[start:l.pos])
				base := string(l.src[start : l.pos-1])
				return Token{}, l.errf(l.line, l.col-1, "`?>` needs spaces around it: write %s ?> … (or %s ?> … if it isn't a predicate)", full, base)
			}
			if n := l.peekAt(0); n == '?' || (n == '!' && l.peekAt(1) != '=') || isIdentChar(n) {
				return Token{}, l.errf(line, col, "a name can end in one ? or !, with nothing after it: %s", string(l.src[start:l.pos+1]))
			}
		}
		text := string(l.src[start:l.pos])
		switch text {
		case "true":
			return tok(TTrue, text)
		case "false":
			return tok(TFalse, text)
		case "nil":
			return tok(TNil, text)
		}
		return tok(TIdent, text)
	case r == '_':
		if isIdentChar(l.peekAt(0)) {
			return Token{}, l.errf(line, col, "names start with a letter")
		}
		return tok(TUnderscore, "_")
	case r == '"' || r == '\'':
		if l.peekAt(0) == r && l.peekAt(1) == r {
			l.advance()
			l.advance()
			return l.lexTripleString(r, line, col, start)
		}
		return l.lexString(r, line, col, start)
	case r == '@':
		if isIdentStart(l.peekAt(0)) {
			for isIdentChar(l.peekAt(0)) || (l.peekAt(0) == '.' && isIdentStart(l.peekAt(1))) {
				l.advance()
			}
			if s := l.peekAt(0); s == '?' || (s == '!' && l.peekAt(1) != '=') {
				l.advance() // @meta.defined?
			}
			return tok(TCap, string(l.src[start+1:l.pos]))
		}
		return tok(TAt, "@")
	}
	if r == '.' && l.peekAt(0) == '.' {
		n := 1
		for l.peekAt(n-1) == '.' {
			n++
		}
		if n != 3 {
			return Token{}, l.errf(line, col, "%s isn't an operator; spread is written ... (three dots)", strings.Repeat(".", n))
		}
		l.advance()
		l.advance()
		return tok(TDotDotDot, "...")
	}
	if r == '?' && l.peekAt(0) == '>' {
		if start == 0 || !(l.src[start-1] == ' ' || l.src[start-1] == '\t' || l.src[start-1] == '\r' || l.src[start-1] == '\n') {
			return Token{}, l.errf(line, col, "`?>` needs a space before it")
		}
		l.advance()
		if n := l.peekAt(0); n != 0 && n != ' ' && n != '\t' && n != '\r' && n != '\n' {
			return Token{}, l.errf(line, col, "`?>` needs a space after it")
		}
		return tok(TArm, "?>")
	}
	if r == '?' {
		return Token{}, l.errf(line, col, "`?` only ends a name (like failed?) or starts ?> (with spaces)")
	}
	two := string(r) + string(l.peekAt(0))
	twoKinds := map[string]TokKind{"->": TArrow, "|>": TPipe, "==": TEqEq, "!=": TNeq, "<=": TLe, ">=": TGe}
	if k, ok := twoKinds[two]; ok {
		l.advance()
		return tok(k, two)
	}
	switch r {
	case '(', '[', '{':
		l.stack = append(l.stack, r)
		return tok(map[rune]TokKind{'(': TLParen, '[': TLBrack, '{': TLBrace}[r], string(r))
	case ')', ']', '}':
		if len(l.stack) > 0 {
			l.stack = l.stack[:len(l.stack)-1]
		}
		return tok(map[rune]TokKind{')': TRParen, ']': TRBrack, '}': TRBrace}[r], string(r))
	case '|':
		return Token{}, l.errf(line, col, "lone '|': the pipe is |>")
	case '!':
		return Token{}, l.errf(line, col, "'!' only ends a name (like otherwise!) or forms !=")
	}
	single := map[rune]TokKind{',': TComma, ';': TSemi, ':': TColon, '=': TEq, '.': TDot,
		'+': TPlus, '-': TMinus, '*': TStar, '/': TSlash, '<': TLt, '>': TGt}
	if k, ok := single[r]; ok {
		return tok(k, string(r))
	}
	return Token{}, l.errf(line, col, "unexpected character %q", string(r))
}

// lexTripleString scans a triple-quoted string (""" interpolating or '\'\'\' raw).
// Newlines are allowed. The line holding the closing delimiter is dropped when it
// is only whitespace, and that whitespace is removed from the start of every line
// (dedent). The first line is dropped when the opening delimiter is followed by
// a newline.
func (l *lexer) lexTripleString(q rune, line, col, start int) (Token, error) {
	interp := q == '"'
	end := -1
	for i := l.pos; i < len(l.src); i++ {
		if l.src[i] == '\\' && i+1 < len(l.src) {
			i++
			continue
		}
		if l.src[i] == q && i+2 < len(l.src) && l.src[i+1] == q && l.src[i+2] == q {
			end = i
			break
		}
	}
	if end < 0 {
		return Token{}, l.errf(line, col, "unterminated string")
	}
	content := l.src[l.pos:end]
	tag := ""
	nl := -1
	for i, r := range content {
		if r == '\n' {
			nl = i
			break
		}
	}
	if nl >= 0 {
		endLine := nl
		for endLine > 0 && (content[endLine-1] == ' ' || content[endLine-1] == '\t' || content[endLine-1] == '\r') {
			endLine--
		}
		openLine := content[:endLine]
		if len(openLine) > 0 {
			ok := openLine[0] >= 'a' && openLine[0] <= 'z'
			for _, r := range openLine {
				if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '+' || r == '.' || r == '-') {
					ok = false
				}
			}
			if !ok {
				return Token{}, l.errf(line, col, "a multi-line %c%c%c string starts on the next line; text after the opening %c%c%c must be a tag like %c%c%csql", q, q, q, q, q, q, q, q, q)
			}
			tag = string(openLine)
			for i := 0; i < nl+1; i++ {
				l.advance()
			}
		}
	}
	// split the content into lines to find the closing line's indentation
	allSpace := func(rs []rune) bool {
		for _, r := range rs {
			if r != ' ' && r != '\t' && r != '\r' {
				return false
			}
		}
		return true
	}
	var lastLine []rune
	if len(content) > 0 {
		i := len(content) - 1
		for i >= 0 && content[i] != '\n' {
			i--
		}
		lastLine = content[i+1:]
	}
	skipFirst := tag == "" && len(content) > 0 && content[0] == '\n'
	dropLast := len(content) > 0 && len(lastLine) < len(content) && allSpace(lastLine)
	var prefix []rune
	scanEnd := end
	if dropLast {
		prefix = lastLine
		scanEnd = end - len(prefix) - 1 // the newline before the closing line
	}
	if skipFirst {
		l.advance()
	}
	var parts []StrPart
	var b strings.Builder
	atLineStart := true
	for l.pos < scanEnd {
		if atLineStart && len(prefix) > 0 && l.pos+len(prefix) <= scanEnd {
			ok := true
			for k := range prefix {
				if l.src[l.pos+k] != prefix[k] {
					ok = false
					break
				}
			}
			if ok {
				for range prefix {
					l.advance()
				}
				atLineStart = false
				continue
			}
		}
		r := l.advance()
		if r == '\n' {
			b.WriteRune(r)
			atLineStart = true
			continue
		}
		atLineStart = false
		if r == '\\' {
			if l.pos >= len(l.src) {
				return Token{}, l.errf(line, col, "unterminated string")
			}
			el, ec := l.line, l.col-1
			switch e := l.advance(); e {
			case 'n':
				b.WriteRune('\n')
			case 't':
				b.WriteRune('\t')
			case 'r':
				b.WriteRune('\r')
			case '\\', '"', '\'', '{':
				b.WriteRune(e)
			default:
				if !interp {
					b.WriteRune('\\')
					b.WriteRune(e)
					continue
				}
				return Token{}, l.errf(el, ec, `unknown escape \%c (escapes: \n \t \\ \" \' \{; in '...' other escapes are kept as written)`, e)
			}
			continue
		}
		if r == '{' && interp {
			if b.Len() > 0 {
				parts = append(parts, StrPart{Lit: b.String()})
				b.Reset()
			}
			pl, pc := l.line, l.col
			saved := l.stack
			l.stack = []rune{'('}
			var toks []Token
			depth := 0
			for {
				t, err := l.next()
				if err != nil {
					return Token{}, err
				}
				if t.Kind == TEOF {
					return Token{}, l.errf(line, col, "unterminated string")
				}
				if t.Kind == TLBrace {
					depth++
				} else if t.Kind == TRBrace {
					if depth == 0 {
						break
					}
					depth--
				}
				toks = append(toks, t)
			}
			l.stack = saved
			parts = append(parts, StrPart{IsExpr: true, Toks: toks, Line: pl, Col: pc})
			continue
		}
		b.WriteRune(r)
	}
	for l.pos < end+3 {
		l.advance()
	}
	if b.Len() > 0 || len(parts) == 0 {
		parts = append(parts, StrPart{Lit: b.String()})
	}
	return Token{Kind: TString, Text: string(l.src[start:l.pos]), Parts: parts, Tag: tag, Line: line, Col: col,
		Off: l.offs[start], End: l.offs[l.pos]}, nil
}

func (l *lexer) lexString(q rune, line, col, start int) (Token, error) {
	interp := q == '"'
	var parts []StrPart
	var b strings.Builder
	for {
		if l.pos >= len(l.src) || l.src[l.pos] == '\n' {
			return Token{}, l.errf(line, col, "unterminated string")
		}
		r := l.advance()
		if r == q {
			break
		}
		if r == '\\' {
			if l.pos >= len(l.src) {
				return Token{}, l.errf(line, col, "unterminated string")
			}
			el, ec := l.line, l.col-1
			switch e := l.advance(); e {
			case 'n':
				b.WriteRune('\n')
			case 't':
				b.WriteRune('\t')
			case 'r':
				b.WriteRune('\r')
			case '\\', '"', '\'', '{':
				b.WriteRune(e)
			default:
				if !interp {
					// Single-quoted: an unknown escape stays as written ('\d+').
					b.WriteRune('\\')
					b.WriteRune(e)
					continue
				}
				return Token{}, l.errf(el, ec, `unknown escape \%c (escapes: \n \t \\ \" \' \{; in '...' other escapes are kept as written)`, e)
			}
			continue
		}
		if r == '{' && interp {
			if b.Len() > 0 {
				parts = append(parts, StrPart{Lit: b.String()})
				b.Reset()
			}
			pl, pc := l.line, l.col
			saved := l.stack
			l.stack = []rune{'('}
			var toks []Token
			depth := 0
			for {
				t, err := l.next()
				if err != nil {
					return Token{}, err
				}
				if t.Kind == TEOF {
					return Token{}, l.errf(line, col, "unterminated string")
				}
				if t.Kind == TLBrace {
					depth++
				} else if t.Kind == TRBrace {
					if depth == 0 {
						break
					}
					depth--
				}
				toks = append(toks, t)
			}
			l.stack = saved
			parts = append(parts, StrPart{IsExpr: true, Toks: toks, Line: pl, Col: pc})
			continue
		}
		b.WriteRune(r)
	}
	if b.Len() > 0 || len(parts) == 0 {
		parts = append(parts, StrPart{Lit: b.String()})
	}
	return Token{Kind: TString, Text: string(l.src[start:l.pos]), Parts: parts, Line: line, Col: col,
		Off: l.offs[start], End: l.offs[l.pos]}, nil
}
