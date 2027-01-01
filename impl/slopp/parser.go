package slopp

import (
	"fmt"
	"strconv"
	"strings"
)

type parser struct {
	toks []Token
	pos  int
	src  string
}

// Parse parses a program into its statements.
func Parse(src string) ([]Expr, error) {
	toks, err := Lex(src)
	if err != nil {
		return nil, err
	}
	p := &parser{toks: toks, src: src}
	stmts, err := p.parseStmts(TEOF)
	if err != nil {
		return nil, err
	}
	if err := validateReturns(stmts); err != nil {
		return nil, err
	}
	if err := validateIfs(stmts); err != nil {
		return nil, err
	}
	return stmts, nil
}

func (p *parser) cur() Token { return p.toks[p.pos] }
func (p *parser) peek(i int) Token {
	if p.pos+i < len(p.toks) {
		return p.toks[p.pos+i]
	}
	return p.toks[len(p.toks)-1]
}
func (p *parser) advance() Token {
	t := p.toks[p.pos]
	if p.pos < len(p.toks)-1 {
		p.pos++
	}
	return t
}
func (p *parser) skipNL() {
	for p.cur().Kind == TNewline {
		p.advance()
	}
}

func errAt(t Token, format string, args ...interface{}) error {
	return &SloppError{Kind: "syntax", Msg: fmt.Sprintf(format, args...), Line: t.Line, Col: t.Col}
}

func at(t Token) At { return At{t.Line, t.Col} }

func (p *parser) expect(k TokKind, what string) (Token, error) {
	t := p.cur()
	if t.Kind != k {
		return t, errAt(t, "expected %s %s, got %s", k, what, describeTok(t))
	}
	return p.advance(), nil
}

func describeTok(t Token) string {
	switch t.Kind {
	case TIdent, TNumber, TString, TCap:
		return t.Text
	}
	return t.Kind.String()
}

// parseStmts parses statements until the end token (not consumed).
func (p *parser) parseStmts(end TokKind) ([]Expr, error) {
	var stmts []Expr
	for {
		for p.cur().Kind == TNewline || p.cur().Kind == TSemi {
			p.advance()
		}
		if p.cur().Kind == end || p.cur().Kind == TEOF {
			return stmts, nil
		}
		st, err := p.parseStatement()
		if err != nil {
			return nil, err
		}
		stmts = append(stmts, st)
		switch p.cur().Kind {
		case TNewline, TSemi:
			continue
		case end, TEOF:
			return stmts, nil
		}
		t := p.cur()
		if t.Kind == TEq {
			switch x := st.(type) {
			case *Field:
				obj := describe(x.Obj)
				return nil, errAt(t, "records can't be changed; make a new one: %s2 = {...%s, %s: ...}", obj, obj, x.Name)
			case *Index:
				obj := describe(x.Obj)
				if obj == "" {
					obj = "xs"
				}
				return nil, errAt(t, "lists and records can't be changed; make a new one: %s2 = set(%s, key, value)", obj, obj)
			}
		}
		return nil, errAt(t, "unexpected %s; put each statement on its own line", describeTok(t))
	}
}

func (p *parser) parseStatement() (Expr, error) {
	t := p.cur()
	if t.Kind == TIdent && t.Text == "unless" && p.unlessContextual() {
		return nil, errAt(t, "Slopp has no `unless`; write `return(v) if not(c)` or `fail(m) if not(c)`")
	}
	if t.Kind == TLBrace && p.isDestructure() {
		return p.parseDestructure()
	}
	if t.Kind == TLBrack && p.isListDestructure() {
		return p.parseListDestructure()
	}
	if t.Kind == TIdent && p.peek(1).Kind == TEq {
		if reserved[t.Text] {
			if t.Text == "match" {
				return nil, errAt(t, "match is a reserved word and can't be bound (reserved for future pattern matching)")
			}
			return nil, errAt(t, "%s is a reserved word and can't be bound", t.Text)
		}
		p.advance()
		p.advance()
		p.skipNL()
		first := p.cur()
		v, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		src := ""
		if last := p.toks[p.pos-1]; last.End > first.Off && last.End <= len(p.src) {
			src = p.src[first.Off:last.End]
		}
		switch x := v.(type) {
		case *Lambda:
			x.Name = t.Text
			x.Bang = isBang(t.Text)
		case *Call:
			if x.Holes > 0 {
				x.BindName = t.Text
			}
		}
		if p.cur().Kind == TIdent && p.cur().Text == "if" {
			if _, isLambda := v.(*Lambda); isLambda {
				return nil, errAt(p.cur(), "postfix `if` only works on a statement line; inside an expression write `if(c ?> …)`")
			}
			action := strings.TrimSpace(src)
			return nil, errAt(p.cur(), "postfix `if` only follows return(…) or fail(…) at the start of a statement; write `if(condition ?> %s)`", action)
		}
		if p.cur().Kind == TIdent && p.cur().Text == "unless" {
			return nil, errAt(p.cur(), "Slopp has no `unless`; write `return(v) if not(c)` or `fail(m) if not(c)`")
		}
		return &Binding{At: at(t), Name: t.Text, Value: v, Src: src}, nil
	}
	firstTok := t
	st, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if p.cur().Kind == TIdent && p.cur().Text == "unless" && isPostfixExit(st) {
		return nil, errAt(p.cur(), "Slopp has no `unless`; write `return(v) if not(c)` or `fail(m) if not(c)`")
	}
	if p.cur().Kind == TIdent && p.cur().Text == "if" {
		if !isPostfixExit(st) || firstTok.Kind == TLParen {
			action := ""
			if firstTok.Off >= 0 && p.pos > 0 {
				if end := p.toks[p.pos-1].End; end > firstTok.Off && end <= len(p.src) {
					action = strings.TrimSpace(p.src[firstTok.Off:end])
				}
			}
			if action != "" {
				return nil, errAt(p.cur(), "postfix `if` only follows return(…) or fail(…) at the start of a statement; write `if(condition ?> %s)`", action)
			}
			return nil, errAt(p.cur(), "postfix `if` only follows return(…) or fail(…) at the start of a statement; write `if(condition ?> action)`")
		}
		ifTok := p.advance()
		cond, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		if p.cur().Kind == TArm {
			return nil, errAt(p.cur(), "`?>` only separates a condition from its outcome inside `if(…)`")
		}
		if p.cur().Kind == TIdent && p.cur().Text == "if" {
			return nil, errAt(p.cur(), "one postfix `if` per line; combine the conditions with `and`")
		}
		return &If{At: cond.Pos(), C: cond, A: st, B: &NilLit{At: at(ifTok)}, noDefault: true, postfix: true}, nil
	}
	return st, nil
}

func isPostfixExit(e Expr) bool {
	if _, ok := e.(*Return); ok {
		return true
	}
	c, ok := e.(*Call)
	if !ok || c.Holes > 0 {
		return false
	}
	id, ok := c.Fn.(*Ident)
	return ok && id.Name == "fail"
}

func (p *parser) unlessContextual() bool {
	n := p.peek(1)
	switch n.Kind {
	case TNewline, TSemi, TEq, TLParen, TDot, TLBrack, TEOF, TRParen, TRBrace, TRBrack, TComma, TColon,
		TPlus, TMinus, TStar, TSlash, TEqEq, TNeq, TLt, TGt, TLe, TGe, TPipe:
		return false
	case TIdent, TString, TNumber, TTrue, TFalse, TNil, TAt:
		return true
	}
	return false
}

func isBang(name string) bool { return len(name) > 0 && name[len(name)-1] == '!' }

// isDestructure: { name, name: name, ... } =
func (p *parser) isDestructure() bool {
	depth := 0 // brace depth of the pattern itself
	nest := 0  // bracket nesting inside a field default expression
	inDefault := false
	for i := p.pos; i < len(p.toks); i++ {
		k := p.toks[i].Kind
		if inDefault {
			switch k {
			case TLParen, TLBrack, TLBrace:
				nest++
			case TRParen, TRBrack, TRBrace:
				if nest == 0 {
					if k == TRBrace && depth == 1 {
						return i+1 < len(p.toks) && p.toks[i+1].Kind == TEq
					}
					return false
				}
				nest--
			case TComma:
				if nest == 0 {
					inDefault = false
				}
			}
			continue
		}
		switch k {
		case TLBrace:
			depth++
			if depth > 1 {
				return false
			}
		case TRBrace:
			depth--
			if depth == 0 {
				return i+1 < len(p.toks) && p.toks[i+1].Kind == TEq
			}
		case TEq:
			if depth == 1 {
				inDefault = true
			} else {
				return false
			}
		case TIdent, TComma, TColon, TNewline, TDotDotDot:
		default:
			return false
		}
	}
	return false
}

func (p *parser) parseDestructure() (Expr, error) {
	d, err := p.parseRecordPattern()
	if err != nil {
		return nil, err
	}
	return p.finishDestructure(d)
}

// finishDestructure reads the `= value` after a pattern.
func (p *parser) finishDestructure(d *Destructure) (Expr, error) {
	if _, err := p.expect(TEq, "after the pattern"); err != nil {
		return nil, err
	}
	p.skipNL()
	v, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	d.Value = v
	return d, nil
}

// parseRecordPattern: { name, key: name, ...rest } or { ... }.
func (p *parser) parseRecordPattern() (*Destructure, error) {
	start := p.advance()
	d := &Destructure{At: at(start)}
	for {
		p.skipNL()
		if p.cur().Kind == TRBrace {
			p.advance()
			break
		}
		if p.cur().Kind == TDotDotDot {
			dots := p.advance()
			if d.Rest != "" || d.All {
				return nil, errAt(dots, "only one ... is allowed in a pattern")
			}
			if p.cur().Kind == TIdent {
				n := p.advance()
				if reserved[n.Text] {
					return nil, errAt(n, "%s is a reserved word and can't be bound", n.Text)
				}
				d.Rest = n.Text
			} else {
				d.All = true
			}
			p.skipNL()
			if p.cur().Kind == TComma {
				p.advance()
				p.skipNL()
			}
			if p.cur().Kind != TRBrace {
				if d.All {
					return nil, errAt(dots, "{ ... } stands alone: it binds every field of a module; write other fields in a separate statement")
				}
				return nil, errAt(dots, "...%s must come last in the pattern", d.Rest)
			}
			continue
		}
		if d.All {
			return nil, errAt(p.cur(), "{ ... } stands alone: it binds every field of a module; write other fields in a separate statement")
		}
		k, err := p.expect(TIdent, "(a field name)")
		if err != nil {
			return nil, err
		}
		f := DField{At: at(k), Key: k.Text, Name: k.Text}
		if p.cur().Kind == TColon {
			p.advance()
			n, err := p.expect(TIdent, "(a name to bind)")
			if err != nil {
				return nil, err
			}
			f.Name = n.Text
		}
		if reserved[f.Name] {
			return nil, errAt(k, "%s is a reserved word and can't be bound", f.Name)
		}
		if p.cur().Kind == TEq {
			p.advance()
			p.skipNL()
			def, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			f.Default = def
		}
		d.Fields = append(d.Fields, f)
		p.skipNL()
		if p.cur().Kind == TComma {
			p.advance()
		}
	}
	return d, nil
}

// isListDestructure: [ ... ] = at statement start.
func (p *parser) isListDestructure() bool {
	depth := 0
	for i := p.pos; i < len(p.toks); i++ {
		switch p.toks[i].Kind {
		case TLParen, TLBrack, TLBrace:
			depth++
		case TRParen, TRBrack, TRBrace:
			depth--
			if depth == 0 {
				return p.toks[i].Kind == TRBrack && i+1 < len(p.toks) && p.toks[i+1].Kind == TEq
			}
		case TEOF:
			return false
		}
	}
	return false
}

// parseListDestructure: [a, _, ...rest] = expr. Flat only.
func (p *parser) parseListDestructure() (Expr, error) {
	d, err := p.parseListPattern()
	if err != nil {
		return nil, err
	}
	return p.finishDestructure(d)
}

// parseListPattern: [a, _, ...rest]. Flat only.
func (p *parser) parseListPattern() (*Destructure, error) {
	start := p.advance()
	d := &Destructure{At: at(start), List: true}
	for p.cur().Kind != TRBrack {
		t := p.cur()
		switch t.Kind {
		case TIdent:
			if reserved[t.Text] {
				return nil, errAt(t, "%s is a reserved word and can't be bound", t.Text)
			}
			d.Fields = append(d.Fields, DField{At: at(t), Name: t.Text})
		case TUnderscore:
			d.Fields = append(d.Fields, DField{At: at(t), Name: "_"})
		case TDotDotDot:
			if p.peek(1).Kind != TIdent {
				return nil, errAt(t, "...rest needs a name: [first, ...rest] = xs")
			}
			p.advance()
			n := p.cur()
			if reserved[n.Text] {
				return nil, errAt(n, "%s is a reserved word and can't be bound", n.Text)
			}
			d.Rest = n.Text
			if k := p.peek(1).Kind; k != TRBrack && !(k == TComma && p.peek(2).Kind == TRBrack) {
				return nil, errAt(t, "...%s must come last in the pattern", n.Text)
			}
		case TLBrack, TLBrace:
			return nil, errAt(t, "patterns can't be nested; destructure in two steps: [a, b] = xs, then { name } = a")
		default:
			return nil, errAt(t, "expected a name, _ or ...rest in the pattern, got %s", describeTok(t))
		}
		p.advance()
		switch p.cur().Kind {
		case TComma:
			p.advance()
		case TRBrack:
		default:
			return nil, errAt(p.cur(), "expected , or ] in the pattern, got %s", describeTok(p.cur()))
		}
	}
	p.advance()
	return d, nil
}

// lambdaAhead reports whether a lambda starts at the current token.
func (p *parser) lambdaAhead() bool {
	t := p.cur()
	if t.Kind == TIdent && p.peek(1).Kind == TArrow {
		return true
	}
	if t.Kind != TLParen {
		return false
	}
	// ( name, name = default ... ) -> : scan to the matching ) and look
	// for ->. A parameter list starts with ) or a name followed by , ) =.
	if n := p.peek(1); n.Kind != TRParen && n.Kind != TLBrack && n.Kind != TLBrace && !(n.Kind == TIdent && (p.peek(2).Kind == TComma || p.peek(2).Kind == TRParen || p.peek(2).Kind == TEq)) {
		return false
	}
	depth := 0
	for i := p.pos; i < len(p.toks); i++ {
		switch p.toks[i].Kind {
		case TLParen, TLBrack, TLBrace:
			depth++
		case TRParen, TRBrack, TRBrace:
			depth--
			if depth == 0 {
				return p.toks[i].Kind == TRParen && i+1 < len(p.toks) && p.toks[i+1].Kind == TArrow
			}
		case TEOF:
			return false
		}
	}
	return false
}

func (p *parser) parseLambda() (Expr, error) {
	start := p.cur()
	var params []string
	var defaults []Expr
	var patterns []*Destructure
	hasDefaults := false
	if start.Kind == TIdent {
		params = []string{p.advance().Text}
		defaults = []Expr{nil}
	} else {
		p.advance()
		for p.cur().Kind != TRParen {
			n := p.cur()
			switch n.Kind {
			case TLBrack, TLBrace:
				// A pattern parameter: bound under a hidden name, then
				// destructured at the start of the body.
				var d *Destructure
				var err error
				if n.Kind == TLBrack {
					d, err = p.parseListPattern()
				} else {
					d, err = p.parseRecordPattern()
				}
				if err != nil {
					return nil, err
				}
				if d.All {
					return nil, errAt(n, "{ ... } can't be a parameter; bind the module in the body")
				}
				for len(patterns) < len(params) {
					patterns = append(patterns, nil)
				}
				patterns = append(patterns, d)
				params = append(params, fmt.Sprintf("<arg %d>", len(params)+1))
			default:
				if _, err := p.expect(TIdent, "(a parameter name, or a [list] or {record} pattern)"); err != nil {
					return nil, err
				}
				params = append(params, n.Text)
			}
			var def Expr
			var err error
			if p.cur().Kind == TEq {
				p.advance()
				if def, err = p.parseExpr(); err != nil {
					return nil, err
				}
				hasDefaults = true
			} else if hasDefaults {
				return nil, errAt(n, "defaults must be trailing: %s comes after a parameter with a default, so it needs one too", n.Text)
			}
			defaults = append(defaults, def)
			switch p.cur().Kind {
			case TComma:
				p.advance()
			case TRParen:
			default:
				return nil, errAt(p.cur(), "expected , or ) in the parameters, got %s", describeTok(p.cur()))
			}
		}
		p.advance()
	}
	if !hasDefaults {
		defaults = nil
	}
	seen := map[string]bool{}
	use := func(n string) error {
		if reserved[n] {
			return errAt(start, "%s is a reserved word and can't be a parameter", n)
		}
		if seen[n] {
			return errAt(start, "parameter %s appears twice", n)
		}
		seen[n] = true
		return nil
	}
	for i, n := range params {
		if i < len(patterns) && patterns[i] != nil {
			d := patterns[i]
			for _, f := range d.Fields {
				if f.Name != "_" {
					if err := use(f.Name); err != nil {
						return nil, err
					}
				}
			}
			if d.Rest != "" {
				if err := use(d.Rest); err != nil {
					return nil, err
				}
			}
			continue
		}
		if err := use(n); err != nil {
			return nil, err
		}
	}
	if _, err := p.expect(TArrow, "after the parameters"); err != nil {
		return nil, err
	}
	p.skipNL()
	body, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if patterns != nil {
		// Destructure pattern parameters first, in order, then run the body.
		var stmts []Expr
		for i, d := range patterns {
			if d != nil {
				d.Value = &Ident{At: d.At, Name: params[i]}
				stmts = append(stmts, d)
			}
		}
		body = &Block{At: at(start), Stmts: append(stmts, body)}
	}
	return &Lambda{At: at(start), Params: params, Defaults: defaults, Body: body, Patterns: patterns}, nil
}

// parseExpr: lambda, or an infix expression followed by pipe stages.
func (p *parser) parseExpr() (Expr, error) {
	if p.lambdaAhead() {
		return p.parseLambda()
	}
	e, err := p.parseBinary(1)
	if err != nil {
		return nil, err
	}
	for {
		if p.cur().Kind == TNewline {
			j := p.pos
			for p.toks[j].Kind == TNewline {
				j++
			}
			if p.toks[j].Kind != TPipe {
				return e, nil
			}
			p.pos = j
		}
		if p.cur().Kind != TPipe {
			return e, nil
		}
		pipeTok := p.advance()
		p.skipNL()
		var stage Expr
		if p.lambdaAhead() {
			stage, err = p.parseLambda()
		} else {
			stage, err = p.parseBinary(1)
		}
		if err != nil {
			return nil, err
		}
		e, err = pipeInto(e, stage, pipeTok)
		if err != nil {
			return nil, err
		}
	}
}

// pipeInto rewrites `val |> stage` into a call.
func pipeInto(val, stage Expr, pipeTok Token) (Expr, error) {
	switch s := stage.(type) {
	case *Ident:
		return &Call{At: s.At, Fn: s, Args: []Expr{val}, ArgSrc: []string{""}}, nil
	case *If, *AndOr:
		return nil, errAt(pipeTok, "if/and/or can't be a pipe stage; write a lambda, e.g. x |> (v -> if(v > 0 ?> v, 0))")
	case *Call:
		if !s.Infix {
			target := s
			for {
				inner, ok := target.Fn.(*Call)
				if !ok || inner.Infix {
					break
				}
				target = inner
			}
			switch {
			case target.Holes > 1:
				return nil, errAt(Token{Line: target.Line, Col: target.Col}, "a pipe stage can have at most one _ (the piped value); write a lambda instead")
			case target.Holes == 1:
				for i, a := range target.Args {
					if _, ok := a.(*Hole); ok {
						target.Args[i] = val
					}
				}
				target.Holes = 0
				target.BindName = ""
			default:
				target.Args = append([]Expr{val}, target.Args...)
				target.ArgSrc = append([]string{""}, target.ArgSrc...)
			}
			return s, nil
		}
	}
	return &Call{At: stage.Pos(), Fn: stage, Args: []Expr{val}, ArgSrc: []string{""}}, nil
}

const (
	lvlOr  = 1
	lvlAnd = 2
	lvlCmp = 3
	lvlAdd = 4
	lvlMul = 5
)

func opInfo(t Token) (string, int, bool) {
	switch t.Kind {
	case TStar:
		return "*", lvlMul, true
	case TSlash:
		return "/", lvlMul, true
	case TPlus:
		return "+", lvlAdd, true
	case TMinus:
		return "-", lvlAdd, true
	case TEqEq, TNeq, TLt, TGt, TLe, TGe:
		return t.Text, lvlCmp, true
	case TIdent:
		switch t.Text {
		case "mod":
			return "mod", lvlMul, true
		case "and":
			return "and", lvlAnd, true
		case "or":
			return "or", lvlOr, true
		}
	}
	return "", 0, false
}

// peekOp returns the next binary operator, looking past newlines when the
// next line starts with a binary-only operator (not -).
func (p *parser) peekOp() (op string, level int, skipTo int, ok bool) {
	j := p.pos
	if p.toks[j].Kind == TNewline {
		for p.toks[j].Kind == TNewline {
			j++
		}
		if p.toks[j].Kind == TMinus {
			return "", 0, 0, false
		}
		// A line starting `mod = ...` rebinds mod; it doesn't continue.
		if p.toks[j].Kind == TIdent && p.toks[j+1].Kind == TEq {
			return "", 0, 0, false
		}
	}
	op, level, ok = opInfo(p.toks[j])
	return op, level, j, ok
}

func (p *parser) parseBinary(minLevel int) (Expr, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for {
		op, level, skipTo, ok := p.peekOp()
		if !ok || level < minLevel {
			return left, nil
		}
		p.pos = skipTo
		opTok := p.advance()
		p.skipNL()
		right, err := p.parseBinary(level + 1)
		if err != nil {
			return nil, err
		}
		pos := at(opTok)
		switch op {
		case "and", "or":
			left = &AndOr{At: pos, Op: op, A: left, B: right, Infix: true}
		default:
			left = &Call{At: pos, Fn: &OpRef{At: pos, Op: op}, Args: []Expr{left, right}, Infix: true}
		}
		if level == lvlCmp {
			if _, l2, _, ok := p.peekOp(); ok && l2 == lvlCmp {
				return nil, errAt(p.cur(), "comparisons can't be chained; write a < b and b < c")
			}
		}
	}
}

func startsOperand(t Token) bool {
	switch t.Kind {
	case TNumber, TString, TTrue, TFalse, TNil, TIdent, TCap, TLBrack, TLBrace, TMinus, TAt:
		return true
	}
	return false
}

func (p *parser) parseUnary() (Expr, error) {
	t := p.cur()
	if t.Kind == TMinus && p.peek(1).Kind != TLParen && startsOperand(p.peek(1)) {
		p.advance()
		x, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return &Call{At: at(t), Fn: &OpRef{At: at(t), Op: "-"}, Args: []Expr{x}, Infix: true}, nil
	}
	a, err := p.parseAtom()
	if err != nil {
		return nil, err
	}
	return p.parsePostfix(a)
}

func (p *parser) parsePostfix(e Expr) (Expr, error) {
	if p.cur().Kind == TArrow {
		switch e.(type) {
		case *ListLit, *RecordLit:
			return nil, errAt(p.cur(), "a pattern parameter needs parentheses: ([k, v]) -> ... or ({name}) -> ...")
		}
	}
	for {
		switch p.cur().Kind {
		case TLParen:
			c, err := p.parseCallArgs(e)
			if err != nil {
				return nil, err
			}
			e = c
		case TLBrack:
			prev := p.toks[p.pos-1]
			if prev.End != p.cur().Off {
				if prev.Line == p.cur().Line {
					what := describe(e)
					if what == "" {
						what = "xs"
					}
					return nil, errAt(p.cur(), "write %s[...] without a space: with a space, [ starts a new list", what)
				}
				return e, nil
			}
			ix, err := p.parseIndex(e)
			if err != nil {
				return nil, err
			}
			e = ix
		case TDot:
			dot := p.advance()
			n := p.cur()
			if n.Kind != TIdent {
				return nil, errAt(n, "expected a field name after '.', got %s", describeTok(n))
			}
			p.advance()
			e = &Field{At: at(dot), Obj: e, Name: n.Text}
		default:
			return e, nil
		}
	}
}

// parseIndex reads [key] after e. Slices ([a:b]) are not Slopp: the
// error says which take/drop/slice call to write instead.
func (p *parser) parseIndex(e Expr) (Expr, error) {
	open := p.advance()
	p.skipNL()
	what := describe(e)
	if what == "" {
		what = "xs"
	}
	if p.cur().Kind == TRBrack {
		return nil, errAt(open, "%s[] needs an index: %s[0] for a list, %s[\"name\"] for a record", what, what, what)
	}
	var key Expr
	if p.cur().Kind != TColon {
		k, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		key = k
		p.skipNL()
	}
	if p.cur().Kind == TColon {
		colon := p.advance()
		p.skipNL()
		var end Expr
		if p.cur().Kind != TRBrack {
			x, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			end = x
		}
		return nil, errAt(colon, "%s", sliceHint(what, key, end))
	}
	if _, err := p.expect(TRBrack, "to close the index"); err != nil {
		return nil, err
	}
	return &Index{At: at(open), Obj: e, Key: key}, nil
}

// sliceHint suggests the call that replaces xs[a:b].
func sliceHint(what string, a, b Expr) string {
	num := func(e Expr) (string, float64, bool) {
		if n, ok := e.(*NumberLit); ok {
			if n.IsInt {
				f, _ := strconv.ParseFloat(n.Int.String(), 64)
				return n.Int.String(), f, true
			}
			return formatNumber(n.Val), n.Val, true
		}
		if id, ok := e.(*Ident); ok {
			return id.Name, 0, false
		}
		return "", 0, false
	}
	as, av, aNum := num(a)
	bs, bv, bNum := num(b)
	var fix string
	switch {
	case a == nil && b == nil:
		fix = what + " itself"
	case a == nil && bs != "":
		fix = "take(" + what + ", " + bs + ")"
	case b == nil && as != "":
		fix = "drop(" + what + ", " + as + ")"
	case aNum && bNum:
		fix = "take(drop(" + what + ", " + as + "), " + formatNumber(bv-av) + ")"
	case as != "" && bs != "":
		fix = "take(drop(" + what + ", " + as + "), " + bs + " - " + as + ")"
	default:
		fix = "take(drop(" + what + ", start), end - start)"
	}
	return "Slopp has no slices: write " + fix + " (for text, slice(s, start, end))"
}

func (p *parser) parseCallArgs(fn Expr) (*Call, error) {
	open := p.advance()
	c := &Call{At: fn.Pos(), Fn: fn}
	if c.At.Line == 0 {
		c.At = at(open)
	}
	for p.cur().Kind != TRParen {
		first := p.cur()
		var arg Expr
		if first.Kind == TUnderscore && (p.peek(1).Kind == TComma || p.peek(1).Kind == TRParen) {
			p.advance()
			arg = &Hole{At: at(first)}
			c.Holes++
		} else if first.Kind == TDotDotDot {
			s, err := p.parseSpread("f(...xs) with a list xs")
			if err != nil {
				return nil, err
			}
			arg = s
		} else {
			a, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			arg = a
		}
		if p.cur().Kind == TArm {
			return nil, errAt(p.cur(), "`?>` only separates a condition from its outcome inside `if(…)`")
		}
		c.Args = append(c.Args, arg)
		c.ArgSrc = append(c.ArgSrc, p.src[first.Off:p.toks[p.pos-1].End])
		switch p.cur().Kind {
		case TComma:
			p.advance()
		case TRParen:
		default:
			return nil, errAt(p.cur(), "expected , or ) in the call, got %s", describeTok(p.cur()))
		}
	}
	p.advance()
	return c, nil
}

func (p *parser) parseAtom() (Expr, error) {
	t := p.cur()
	switch t.Kind {
	case TNumber:
		p.advance()
		if t.IsInt {
			v, ok := parseVInt(t.Text)
			if !ok {
				return nil, errAt(t, "integer %s is too long or malformed (at most %d digits)", t.Text, maxIntDigits)
			}
			return &NumberLit{At: at(t), IsInt: true, Int: v}, nil
		}
		return &NumberLit{At: at(t), Val: t.Num}, nil
	case TString:
		p.advance()
		return p.parseString(t)
	case TTrue, TFalse:
		p.advance()
		return &BoolLit{At: at(t), Val: t.Kind == TTrue}, nil
	case TNil:
		p.advance()
		return &NilLit{At: at(t)}, nil
	case TIdent:
		switch t.Text {
		case "match":
			return nil, errAt(t, "match is reserved for future pattern matching; write `if(x == a ?> r1, x == b ?> r2, default)`")
		case "if", "and", "or", "return":
			return p.parseSpecial(t)
		}
		p.advance()
		return &Ident{At: at(t), Name: t.Text}, nil
	case TArm:
		return nil, errAt(t, "`?>` only separates a condition from its outcome inside `if(…)`")
	case TCap:
		p.advance()
		return &Cap{At: at(t), Name: t.Text}, nil
	case TAt:
		return nil, errAt(t, "expected a capability name after @, like @fs.load")
	case TLBrack:
		return p.parseList()
	case TLBrace:
		return p.parseBrace()
	case TLParen:
		p.advance()
		e, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(TRParen, "to close the ("); err != nil {
			return nil, err
		}
		return e, nil
	case TUnderscore:
		return nil, errAt(t, "_ only works as a whole argument of a call (a hole, like round(_, 2)); otherwise write a lambda, e.g. x -> x * 2")
	case TPlus, TMinus, TStar, TSlash, TLt, TGt, TLe, TGe, TEqEq, TNeq:
		p.advance()
		return &OpRef{At: at(t), Op: t.Text}, nil
	case TNewline, TEOF:
		return nil, errAt(t, "expected a value, got %s", describeTok(t))
	}
	return nil, errAt(t, "unexpected %s", describeTok(t))
}

func (p *parser) parseSpecial(t Token) (Expr, error) {
	p.advance()
	if p.cur().Kind != TLParen {
		if t.Text == "return" {
			return nil, errAt(t, "return needs a value in parentheses: write return(v) on its own line (write return(nil) to return nothing)")
		}
		ex := "(a, b) -> a " + t.Text + " b"
		if t.Text == "if" {
			ex = "x -> if(x > 0 ?> \"yes\", \"no\")"
		}
		return nil, errAt(t, "%s can't be passed as a value; write a lambda, e.g. %s", t.Text, ex)
	}
	p.advance()
	if t.Text == "if" {
		return p.parseIfItems(t)
	}
	var args []Expr
	for p.cur().Kind != TRParen {
		if p.cur().Kind == TUnderscore {
			if t.Text == "return" {
				return nil, errAt(p.cur(), "return needs a value, not a hole (_)")
			}
			return nil, errAt(p.cur(), "%s can't take a hole (_); write a lambda instead", t.Text)
		}
		if p.cur().Kind == TDotDotDot {
			return nil, errAt(p.cur(), "%s can't take a splat (...); write its parts out", t.Text)
		}
		a, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		args = append(args, a)
		if p.cur().Kind == TArm {
			return nil, errAt(p.cur(), "`?>` only separates a condition from its outcome inside `if(…)`")
		}
		if p.cur().Kind == TComma {
			p.advance()
		} else if p.cur().Kind != TRParen {
			return nil, errAt(p.cur(), "expected , or ), got %s", describeTok(p.cur()))
		}
	}
	p.advance()
	switch t.Text {
	case "return":
		if len(args) != 1 {
			return nil, errAt(t, "return needs exactly one value: return(v) (write return(nil) to return nothing); got %s", plural(len(args), "part"))
		}
		return &Return{At: at(t), Value: args[0]}, nil
	default:
		if len(args) != 2 {
			return nil, errAt(t, "%s needs 2 values, got %d", t.Text, len(args))
		}
		return p.parsePostfix(&AndOr{At: at(t), Op: t.Text, A: args[0], B: args[1]})
	}
}

type ifItem struct {
	cond, val Expr
	bare      Expr
	armed     bool
	condAt    At
}

func (p *parser) parseIfItems(t Token) (Expr, error) {
	var items []ifItem
	for p.cur().Kind != TRParen {
		if p.cur().Kind == TArm {
			return nil, errAt(p.cur(), "missing condition before `?>`")
		}
		if p.cur().Kind == TUnderscore {
			return nil, errAt(p.cur(), "if can't take a hole (_); write a lambda instead")
		}
		if p.cur().Kind == TDotDotDot {
			return nil, errAt(p.cur(), "if can't take a splat (...); write its parts out")
		}
		first := p.cur()
		c, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		it := ifItem{condAt: at(first)}
		if p.cur().Kind == TArm {
			armTok := p.advance()
			_ = armTok
			if p.cur().Kind == TArm || p.cur().Kind == TComma || p.cur().Kind == TRParen || p.cur().Kind == TEOF {
				return nil, errAt(armTok, "missing value after `?>`")
			}
			v, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			if p.cur().Kind == TArm {
				return nil, errAt(p.cur(), "one `?>` per arm: write `if(a ?> b, c ?> d)`")
			}
			it.cond, it.val, it.armed = c, v, true
		} else {
			it.bare = c
		}
		items = append(items, it)
		if p.cur().Kind == TArm {
			return nil, errAt(p.cur(), "one `?>` per arm: write `if(a ?> b, c ?> d)`")
		}
		if p.cur().Kind == TComma {
			p.advance()
		} else if p.cur().Kind != TRParen {
			return nil, errAt(p.cur(), "expected , or ), got %s", describeTok(p.cur()))
		}
	}
	p.advance()
	if len(items) == 0 {
		return nil, errAt(t, "if needs a condition and a value: `if(condition ?> value)`")
	}
	hasArm := false
	for _, it := range items {
		if it.armed {
			hasArm = true
		}
	}
	type pair struct {
		cond, val Expr
		at        At
	}
	var pairs []pair
	var def Expr
	noDefault := false
	if hasArm {
		for i := 0; i < len(items)-1; i++ {
			if !items[i].armed {
				return nil, errAt(Token{Line: items[i].condAt.Line, Col: items[i].condAt.Col}, "this `if` uses `?>` arms, so every part except a last default needs one: write `condition ?> value`")
			}
		}
		if items[len(items)-1].armed {
			noDefault = true
			for _, it := range items {
				pairs = append(pairs, pair{it.cond, it.val, it.condAt})
			}
		} else {
			for _, it := range items[:len(items)-1] {
				pairs = append(pairs, pair{it.cond, it.val, it.condAt})
			}
			def = items[len(items)-1].bare
		}
	} else {
		if len(items) == 1 {
			return nil, errAt(t, "if needs a condition and a value: `if(condition ?> value)`")
		}
		if len(items)%2 == 0 {
			noDefault = true
		} else {
			def = items[len(items)-1].bare
		}
		npairs := len(items) / 2
		for i := 0; i < npairs; i++ {
			pairs = append(pairs, pair{items[2*i].bare, items[2*i+1].bare, atOfExpr(items[2*i].bare, t)})
		}
	}
	var e Expr
	if noDefault {
		e = &NilLit{At: at(t)}
	} else {
		e = def
	}
	for i := len(pairs) - 1; i >= 0; i-- {
		ix := &If{At: pairs[i].at, C: pairs[i].cond, A: pairs[i].val, B: e}
		if i == 0 && noDefault {
			ix.noDefault = true
		}
		e = ix
	}
	return p.parsePostfix(e)
}

func atOfExpr(e Expr, fallback Token) At {
	if e != nil {
		if a := e.Pos(); a.Line > 0 {
			return a
		}
	}
	return at(fallback)
}
func (p *parser) parseList() (Expr, error) {
	open := p.advance()
	l := &ListLit{At: at(open)}
	for p.cur().Kind != TRBrack {
		var e Expr
		var err error
		if p.cur().Kind == TDotDotDot {
			e, err = p.parseSpread("[...xs]")
		} else {
			e, err = p.parseExpr()
		}
		if err != nil {
			return nil, err
		}
		l.Elems = append(l.Elems, e)
		if p.cur().Kind == TArm {
			return nil, errAt(p.cur(), "`?>` only separates a condition from its outcome inside `if(…)`")
		}
		switch p.cur().Kind {
		case TComma:
			p.advance()
		case TRBrack:
		default:
			return nil, errAt(p.cur(), "expected , or ] in the list, got %s", describeTok(p.cur()))
		}
	}
	p.advance()
	return l, nil
}

func (p *parser) parseBrace() (Expr, error) {
	open := p.advance()
	p.skipNL()
	t := p.cur()
	if t.Kind == TRBrace {
		p.advance()
		return &RecordLit{At: at(open)}, nil
	}
	next := p.peek(1).Kind
	if t.Kind == TDotDotDot ||
		(t.Kind == TIdent && (next == TRBrace || next == TComma || next == TColon)) ||
		(t.Kind == TString && next == TColon) {
		return p.parseRecord(open)
	}
	stmts, err := p.parseStmts(TRBrace)
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(TRBrace, "to close the block"); err != nil {
		return nil, err
	}
	if len(stmts) == 0 {
		return &RecordLit{At: at(open)}, nil
	}
	switch stmts[len(stmts)-1].(type) {
	case *Binding, *Destructure:
		return nil, errAt(open, "a block must end with an expression (its value), not a binding")
	}
	return &Block{At: at(open), Stmts: stmts}, nil
}

func (p *parser) parseRecord(open Token) (Expr, error) {
	r := &RecordLit{At: at(open)}
	seen := map[string]bool{}
	for {
		p.skipNL()
		t := p.cur()
		if t.Kind == TRBrace {
			p.advance()
			return r, nil
		}
		if t.Kind == TDotDotDot {
			s, err := p.parseSpread("{...r}")
			if err != nil {
				return nil, err
			}
			r.Keys = append(r.Keys, "")
			r.Vals = append(r.Vals, s)
			r.Shorthand = append(r.Shorthand, false)
			if err := p.recordSep(); err != nil {
				return nil, err
			}
			continue
		}
		var key string
		switch t.Kind {
		case TIdent:
			if reserved[t.Text] {
				return nil, errAt(t, "%s is a reserved word; quote it to use it as a key: \"%s\": ...", t.Text, t.Text)
			}
			key = t.Text
			// Shorthand: { name } means { name: name }.
			j := p.pos + 1
			for p.toks[j].Kind == TNewline {
				j++
			}
			if k := p.toks[j].Kind; k == TComma || k == TRBrace {
				p.advance()
				if seen[key] {
					return nil, errAt(t, "key %s appears twice in the record", key)
				}
				seen[key] = true
				r.Keys = append(r.Keys, key)
				r.Vals = append(r.Vals, &Ident{At: at(t), Name: key})
				r.Shorthand = append(r.Shorthand, true)
				if err := p.recordSep(); err != nil {
					return nil, err
				}
				continue
			}
		case TString:
			if len(t.Parts) != 1 || t.Parts[0].IsExpr {
				return nil, errAt(t, "a record key can't contain {interpolation}")
			}
			key = t.Parts[0].Lit
		default:
			return nil, errAt(t, "expected a key (name: value), got %s", describeTok(t))
		}
		p.advance()
		if _, err := p.expect(TColon, "after the key"); err != nil {
			return nil, err
		}
		p.skipNL()
		v, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		if seen[key] {
			return nil, errAt(t, "key %s appears twice in the record", key)
		}
		seen[key] = true
		r.Keys = append(r.Keys, key)
		r.Vals = append(r.Vals, v)
		r.Shorthand = append(r.Shorthand, false)
		if err := p.recordSep(); err != nil {
			return nil, err
		}
	}
}

// recordSep consumes what follows a record field: a comma, or the }.
func (p *parser) recordSep() error {
	p.skipNL()
	switch p.cur().Kind {
	case TComma:
		p.advance()
	case TRBrace:
	default:
		return errAt(p.cur(), "expected , or } in the record, got %s", describeTok(p.cur()))
	}
	return nil
}

// parseSpread parses `...expr`; what names the place for the message.
func (p *parser) parseSpread(what string) (Expr, error) {
	dots := p.advance()
	switch p.cur().Kind {
	case TRBrace, TRBrack, TRParen, TComma, TNewline, TEOF:
		return nil, errAt(dots, "spread needs a value: write %s", what)
	}
	x, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	return &Spread{At: at(dots), X: x}, nil
}

func (p *parser) parseString(t Token) (Expr, error) {
	if len(t.Parts) == 1 && !t.Parts[0].IsExpr {
		return &StringLit{At: at(t), Val: t.Parts[0].Lit, Tag: t.Tag}, nil
	}
	s := &InterpStr{At: at(t), Tag: t.Tag}
	for _, part := range t.Parts {
		if !part.IsExpr {
			s.Parts = append(s.Parts, &StringLit{At: at(t), Val: part.Lit})
			continue
		}
		if len(part.Toks) == 0 {
			return nil, errAt(Token{Line: part.Line, Col: part.Col}, "{ in a string must hold an expression; write \\{ for a literal brace")
		}
		toks := append(append([]Token(nil), part.Toks...), Token{Kind: TEOF, Line: part.Line, Col: part.Col})
		sub := &parser{toks: toks, src: p.src}
		e, err := sub.parseExpr()
		if err != nil {
			return nil, err
		}
		if sub.cur().Kind != TEOF {
			return nil, errAt(sub.cur(), "unexpected %s in {…}; write \\{ for a literal brace", describeTok(sub.cur()))
		}
		s.Parts = append(s.Parts, e)
	}
	return s, nil
}
