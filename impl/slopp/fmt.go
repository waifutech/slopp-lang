package slopp

import (
	"fmt"
	"reflect"
	"strings"
	"unicode/utf8"
)

// Format lays out Slopp source in the one standard style (slopp fmt).
//
// It works on tokens, not on the AST: the AST is desugared (pipes become
// calls, cond becomes nested ifs, string quoting is gone), so printing it
// would rewrite what people wrote. Tokens are copied exactly as written;
// only the space between them changes: indentation, spacing, blank lines,
// trailing commas, and line breaks in lines over fmtWidth. The author's
// line breaks are kept. The result is parsed again and must give the same
// AST as the input (ignoring positions), or Format returns an error and
// no output.
func Format(src string) (string, error) {
	orig, err := Parse(src)
	if err != nil {
		return "", err
	}
	toks, err := fmtTokens(src)
	if err != nil {
		return "", err
	}
	toks = fmtCanonicalArms(toks)
	toks = fmtArmBreaksAfter(toks)
	toks = fmtBreakCompoundIfDefaults(toks)
	toks = fmtNormalize(toks)
	toks = fmtBreakPipes(toks)
	toks = fmtBreakLong(src, toks)
	toks = fmtBreakLongArms(src, toks)
	toks = fmtBreakMultiIf(toks)
	toks = fmtNormalize(toks)
	toks = fmtBreakPipes(toks)
	toks = fmtDropBlockSemis(toks)
	toks = fmtCanonicalIfs(src, toks)
	toks = fmtPostfixGuards(src, toks)
	toks = fmtWrapPostfix(src, toks)
	toks = fmtCommas(toks)
	toks = fmtBlanks(src, toks)
	out := fmtRender(src, toks)
	again, err := Parse(out)
	if err != nil {
		return "", fmt.Errorf("slopp fmt: internal error, the formatted code doesn't parse (%v); nothing was changed, please report this", err)
	}
	if !sameAST(reflect.ValueOf(orig), reflect.ValueOf(again)) {
		return "", fmt.Errorf("slopp fmt: internal error, formatting would change what the code means; nothing was changed, please report this")
	}
	return out, nil
}

const (
	fmtWidth  = 100
	fmtIndent = "  "
)

type fmtComment struct {
	text  string
	blank bool // a blank line before it
}

type fmtTok struct {
	Token
	synthetic bool // inserted by fmt (a trailing comma); Off/End are meaningless
	nl        int  // line breaks before it: 0 (same line), 1, or 2 (a blank line)
	space     bool // the source had space between the previous token and this one
	comments  []fmtComment
	trailing  string // a comment after this token, on its line
	trailCol  int    // the comment's column in the source (in characters, from 1)
}

func (t fmtTok) text(src string) string {
	if t.synthetic {
		return t.Text
	}
	return src[t.Off:t.End]
}

// fmtTokens lexes src and attaches line breaks and comments to the tokens.
func fmtTokens(src string) ([]fmtTok, error) {
	raw, err := Lex(src)
	if err != nil {
		return nil, err
	}
	colAt := func(off int) int {
		start := strings.LastIndexByte(src[:off], '\n') + 1
		return utf8.RuneCountInString(src[start:off]) + 1
	}
	var toks []fmtTok
	prevEnd := 0
	for _, t := range raw {
		if t.Kind == TNewline {
			continue
		}
		ft := fmtTok{Token: t}
		gap := src[prevEnd:t.Off]
		lines := strings.Split(gap, "\n")
		blank := false
		full := lines[1:]
		if len(toks) > 0 {
			if i := strings.IndexByte(lines[0], '#'); i >= 0 {
				prev := &toks[len(toks)-1]
				prev.trailing = strings.TrimRight(lines[0][i:], " \t\r")
				prev.trailCol = colAt(prevEnd + i)
			}
		} else {
			full = lines
		}
		if len(lines) > 1 || len(toks) == 0 {
			full = full[:len(full)-1] // the last piece is the space before t
		}
		for _, l := range full {
			l = strings.TrimSpace(l)
			if l == "" {
				blank = true
				continue
			}
			ft.comments = append(ft.comments, fmtComment{text: l, blank: blank})
			blank = false
		}
		switch {
		case len(lines) == 1:
			ft.space = gap != ""
		case blank:
			ft.nl = 2
		default:
			ft.nl = 1
		}
		toks = append(toks, ft)
		prevEnd = t.End
	}
	return toks, nil
}

func isOpener(k TokKind) bool { return k == TLParen || k == TLBrack || k == TLBrace }
func isCloser(k TokKind) bool { return k == TRParen || k == TRBrack || k == TRBrace }

// isBinOp: an operator between two operands (not the unary minus).
func fmtBinOp(toks []fmtTok, i int) bool {
	t := toks[i]
	switch t.Kind {
	case TPlus, TStar, TSlash, TEqEq, TNeq, TLt, TGt, TLe, TGe, TPipe:
		return true
	case TMinus:
		return !fmtUnary(toks, i)
	case TIdent:
		return t.Text == "and" || t.Text == "or"
	}
	return false
}

// fmtUnary: a minus that negates what follows.
func fmtUnary(toks []fmtTok, i int) bool {
	if i == 0 || toks[i].nl > 0 {
		return true
	}
	p := toks[i-1]
	switch p.Kind {
	case TLParen, TLBrack, TLBrace, TComma, TColon, TEq, TArrow, TSemi, TDotDotDot:
		return true
	}
	return fmtBinOp(toks, i-1)
}

// fmtValueEnd: a token that can end an operand (so ( or [ after it is a
// call or an index).
func fmtValueEnd(t fmtTok) bool {
	switch t.Kind {
	case TIdent:
		return t.Text != "and" && t.Text != "or"
	case TCap, TRParen, TRBrack, TRBrace, TString, TNumber, TTrue, TFalse, TNil, TUnderscore:
		return true
	}
	return false
}

// fmtSpace is the space between toks[i-1] and toks[i] on one line.
func fmtSpace(toks []fmtTok, i int) string {
	a, b := toks[i-1], toks[i]
	keep := func() string {
		if b.space {
			return " "
		}
		return ""
	}
	switch {
	case b.Kind == TComma || b.Kind == TSemi || b.Kind == TColon:
		return ""
	case b.Kind == TRParen || b.Kind == TRBrack:
		return ""
	case a.Kind == TLBrace && b.Kind == TRBrace:
		return ""
	case a.Kind == TLBrace || b.Kind == TRBrace:
		return keep() // {a: 1} and { a, b } are both fine; keep the author's
	case a.Kind == TLParen || a.Kind == TLBrack || a.Kind == TDotDotDot || a.Kind == TAt:
		return ""
	case a.Kind == TDot || b.Kind == TDot:
		return ""
	case a.Kind == TMinus && fmtUnary(toks, i-1):
		return ""
	case b.Kind == TLParen:
		if a.synthetic && a.Kind == TIdent && a.Text == "if" {
			return " "
		}
		switch {
		case a.Kind == TIdent && (a.Text == "mod" || a.Text == "and" || a.Text == "or"), a.Kind == TRBrace, a.Kind == TString,
			fmtBinOp(toks, i-1), a.Kind == TMinus:
			return keep() // +(1, 2) is the operator as a function
		case fmtValueEnd(a):
			return ""
		}
		return " "
	case b.Kind == TLBrack:
		if fmtValueEnd(a) {
			return keep() // touching is an index; a space starts a new list
		}
		return " "
	}
	return " "
}

// fmtMatch pairs each bracket with its partner (-1 when unmatched).
func fmtMatch(toks []fmtTok) []int {
	m := make([]int, len(toks))
	var stack []int
	for i, t := range toks {
		m[i] = -1
		switch {
		case isOpener(t.Kind):
			stack = append(stack, i)
		case isCloser(t.Kind) && len(stack) > 0:
			o := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			m[o], m[i] = i, o
		}
	}
	return m
}

// fmtListy says whether the group opened at o holds comma-separated items
// that may go one per line with a trailing comma: call arguments, a list,
// a record. Not lambda parameters, patterns or blocks.
func fmtListy(toks []fmtTok, match []int, o int) bool {
	c := match[o]
	if c < 0 {
		return false
	}
	after := TEOF
	if c+1 < len(toks) {
		after = toks[c+1].Kind
	}
	if after == TArrow || after == TEq {
		return false // parameters or a destructuring pattern
	}
	switch toks[o].Kind {
	case TLParen:
		if toks[o].synthetic {
			return false // condition parentheses added by fmt, not a call/list
		}
		return o > 0 && fmtValueEnd(toks[o-1]) && toks[o].nl == 0 || o > 0 && toks[o-1].Kind == TMinus && !toks[o].space
	case TLBrack:
		return o == 0 || !(fmtValueEnd(toks[o-1]) && !toks[o].space && toks[o].nl == 0) // not an index
	case TLBrace:
		if o+1 >= c {
			return false
		}
		// The parser decides shorthand record vs block from the tokens
		// right after the first name; a newline there makes it a block.
		if toks[o+2].nl > 0 {
			return false
		}
		t, n := toks[o+1], toks[o+2].Kind
		return t.Kind == TDotDotDot ||
			(t.Kind == TIdent && (n == TRBrace || n == TComma || n == TColon)) ||
			(t.Kind == TString && n == TColon)
	}
	return false
}

// fmtBreakPipes puts every |> of a chain on its own line when any of them
// already is.
func fmtBreakPipes(toks []fmtTok) []fmtTok {
	type chain struct {
		pipes  []int
		broken bool
	}
	var stack []*chain // one open chain per bracket depth
	cur := &chain{}
	end := func() {
		if cur.broken {
			for _, p := range cur.pipes {
				if toks[p].nl == 0 {
					toks[p].nl = 1
				}
			}
		}
		cur = &chain{}
	}
	for i := range toks {
		t := toks[i]
		if t.nl > 0 && !fmtContinues(toks, i) {
			end() // a new statement on this depth
		}
		switch {
		case isOpener(t.Kind):
			stack = append(stack, cur)
			cur = &chain{}
		case isCloser(t.Kind):
			end()
			if len(stack) > 0 {
				cur, stack = stack[len(stack)-1], stack[:len(stack)-1]
			}
		case t.Kind == TComma || t.Kind == TSemi:
			end()
		case t.Kind == TPipe:
			cur.pipes = append(cur.pipes, i)
			if t.nl > 0 {
				cur.broken = true
			}
		}
	}
	end()
	return toks
}

// fmtContinues: the line starting at toks[i] continues the previous one.
func fmtContinues(toks []fmtTok, i int) bool {
	if i == 0 {
		return false
	}
	t := toks[i]
	if t.Kind == TPipe || t.Kind == TArm || (t.Kind != TMinus && fmtBinOp(toks, i)) {
		return true
	}
	p := toks[i-1].Kind
	return p == TEq || p == TArrow || p == TArm || fmtBinOp(toks, i-1)
}

type fmtLine struct {
	first, last int // token indices
	indent      int
	code        string
}

// fmtLayout lays the tokens out in lines. Inside a bracket opened on an
// earlier line, lines are indented one step from the opening line; a line
// that continues an expression (|>, ?> or an operator at the start of it, or
// an operator, =, -> or ?> ending the line before) one step from the line its
// item started on. Each line gets at most one step more than that.
func fmtLayout(src string, toks []fmtTok) []fmtLine {
	type frame struct {
		indent, item int // the opening line's indent; the current item's first line's
	}
	var lines []fmtLine
	stack := []frame{{indent: -1, item: 0}}
	var b strings.Builder
	cur := fmtLine{first: -1}
	for i, t := range toks {
		if t.Kind == TEOF {
			break
		}
		if i == 0 || t.nl > 0 {
			if cur.first >= 0 {
				cur.code = b.String()
				lines = append(lines, cur)
				b.Reset()
			}
			top := &stack[len(stack)-1]
			var indent int
			switch {
			case isCloser(t.Kind) && len(stack) > 1:
				indent = top.indent
			case fmtContinues(toks, i):
				indent = top.item + 1
			default:
				indent = top.indent + 1
				top.item = indent
			}
			cur = fmtLine{first: i, indent: indent}
		} else {
			b.WriteString(fmtSpace(toks, i))
		}
		b.WriteString(t.text(src))
		cur.last = i
		switch {
		case isOpener(t.Kind):
			stack = append(stack, frame{indent: cur.indent, item: cur.indent})
		case isCloser(t.Kind) && len(stack) > 1:
			stack = stack[:len(stack)-1]
		}
	}
	if cur.first >= 0 {
		cur.code = b.String()
		lines = append(lines, cur)
	}
	return lines
}

func fmtWidthOf(l fmtLine) int {
	return len(fmtIndent)*l.indent + utf8.RuneCountInString(l.code)
}

// fmtBreakLong breaks lines over fmtWidth: first at the line's own pipes,
// then the shallowest, widest list, call or record on the line with two or
// more items goes one item per line (cond: a condition and its value per
// line), if it holds at least half the line. A line that can't be broken
// that way is left long.
func fmtBreakLong(src string, toks []fmtTok) []fmtTok {
	skip := map[int]bool{}
	for round := 0; round < 10000; round++ {
		match := fmtMatch(toks)
		changed := false
		for _, l := range fmtLayout(src, toks) {
			if skip[l.first] || fmtWidthOf(l) <= fmtWidth {
				continue
			}
			depth, broke := 0, false
			for i := l.first; i <= l.last; i++ {
				if toks[i].Kind == TPipe && depth == 0 && i > l.first {
					toks[i].nl, broke = 1, true
				}
				if isOpener(toks[i].Kind) {
					depth++
				} else if isCloser(toks[i].Kind) {
					depth--
				}
			}
			if !broke {
				// the shallowest, then widest, group with two or more items
				best, bestDepth := -1, 0
				depth := 0
				for o := l.first; o <= l.last; o++ {
					if isCloser(toks[o].Kind) {
						depth--
					}
					if !isOpener(toks[o].Kind) {
						continue
					}
					depth++
					c := match[o]
					if c < 0 || c > l.last || !fmtListy(toks, match, o) || len(fmtItems(toks, o, c)) < 2 {
						continue
					}
					if 2*(toks[c].End-toks[o].Off) < toks[l.last].End-toks[l.first].Off {
						continue // too small a part of the line to be worth it
					}
					if best < 0 || depth < bestDepth || depth == bestDepth && c-o > match[best]-best {
						best, bestDepth = o, depth
					}
				}
				if best >= 0 {
					c := match[best]
					toks[best+1].nl, toks[c].nl = 1, 1
					items := fmtItems(toks, best, c)
					for k := 1; k < len(items); k++ {
						toks[items[k]].nl = 1
					}
					broke = true
				}
			}
			if !broke {
				skip[l.first] = true
				continue
			}
			changed = true
			break // lay out again before looking further
		}
		if !changed {
			break
		}
	}
	return toks
}

// fmtItems: the first token of each item in the group from o to c.
func fmtItems(toks []fmtTok, o, c int) []int {
	var items []int
	d := 0
	for i := o + 1; i < c; i++ {
		if d == 0 && (i == o+1 || toks[i-1].Kind == TComma) {
			items = append(items, i)
		}
		switch {
		case isOpener(toks[i].Kind):
			d++
		case isCloser(toks[i].Kind):
			d--
		}
	}
	return items
}

// fmtCommas: a trailing comma when the closing bracket is on its own
// line, none when the group is on one line.
func fmtCommas(toks []fmtTok) []fmtTok {
	match := fmtMatch(toks)
	add := map[int]bool{}  // insert a comma after this token
	drop := map[int]bool{} // remove this comma
	for o, t := range toks {
		if !isOpener(t.Kind) || match[o] <= o {
			continue
		}
		c := match[o]
		last := c - 1
		if last == o {
			continue
		}
		if !fmtListy(toks, match, o) {
			// Parameter/pattern lists never take a trailing comma; a stray one
			// is removed. (Blocks can't have one.)
			if toks[last].Kind == TComma {
				drop[last] = true
			}
			continue
		}
		multi := toks[c].nl > 0
		switch {
		case multi && toks[last].Kind != TComma:
			add[last] = true
		case !multi && toks[last].Kind == TComma && last-1 > o:
			drop[last] = true
		}
	}
	if len(add) == 0 && len(drop) == 0 {
		return toks
	}
	out := make([]fmtTok, 0, len(toks)+len(add))
	for i, t := range toks {
		if drop[i] {
			if t.trailing != "" && len(out) > 0 { // keep its comment
				out[len(out)-1].trailing, out[len(out)-1].trailCol = t.trailing, t.trailCol
			}
			continue
		}
		if add[i] {
			comma := fmtTok{Token: Token{Kind: TComma, Text: ","}, synthetic: true, trailing: t.trailing, trailCol: t.trailCol}
			t.trailing = ""
			out = append(out, t, comma)
			continue
		}
		out = append(out, t)
	}
	return out
}

// fmtRender writes the lines out, with comments and blank lines.
func fmtRender(src string, toks []fmtTok) string {
	var out strings.Builder
	lines := fmtLayout(src, toks)
	wrote := false
	writeComments := func(cs []fmtComment, indent int, afterOpener bool) {
		for j, c := range cs {
			if c.blank && wrote && !(j == 0 && afterOpener) {
				out.WriteString("\n")
			}
			out.WriteString(strings.Repeat(fmtIndent, indent) + c.text + "\n")
			wrote = true
		}
	}
	armComment := false
	for _, l := range lines {
		t := toks[l.first]
		afterOpener := l.first > 0 && isOpener(toks[l.first-1].Kind)
		indent := l.indent
		if armComment {
			indent++
			armComment = false
		}
		ci := indent
		if isCloser(t.Kind) {
			ci++ // comments before a closing bracket belong inside
		}
		writeComments(t.comments, ci, afterOpener)
		if t.nl == 2 && wrote && !isCloser(t.Kind) && !(afterOpener && len(t.comments) == 0) {
			out.WriteString("\n")
		}
		line := strings.Repeat(fmtIndent, indent) + l.code
		last := toks[l.last]
		if tr := last.trailing; tr != "" {
			w := utf8.RuneCountInString(line)
			col := last.trailCol
			gap := 1
			if last.Kind != TArm {
				gap = 2
			}
			if col < w+gap {
				col = w + gap
			}
			line += strings.Repeat(" ", col-1-w) + tr
			if last.Kind == TArm {
				armComment = true
			}
		}
		out.WriteString(line + "\n")
		wrote = true
	}
	if eof := toks[len(toks)-1]; eof.Kind == TEOF {
		writeComments(eof.comments, 0, false)
	}
	return out.String()
}

// sameAST compares two parse results, ignoring positions and the source
// text kept for messages.
func sameAST(a, b reflect.Value) bool {
	if a.Kind() != b.Kind() {
		return false
	}
	switch a.Kind() {
	case reflect.Interface, reflect.Ptr:
		if a.IsNil() || b.IsNil() {
			return a.IsNil() == b.IsNil()
		}
		if a.Kind() == reflect.Interface && a.Elem().Type() != b.Elem().Type() {
			return false
		}
		return sameAST(a.Elem(), b.Elem())
	case reflect.Struct:
		if a.Type() != b.Type() {
			return false
		}
		for i := 0; i < a.NumField(); i++ {
			f := a.Type().Field(i)
			if !f.IsExported() || fmtIgnored[f.Name] {
				continue
			}
			if !sameAST(a.Field(i), b.Field(i)) {
				return false
			}
		}
		return true
	case reflect.Slice:
		if a.Len() != b.Len() {
			return false
		}
		for i := 0; i < a.Len(); i++ {
			if !sameAST(a.Index(i), b.Index(i)) {
				return false
			}
		}
		return true
	case reflect.Map:
		if a.Len() != b.Len() {
			return false
		}
		for _, k := range a.MapKeys() {
			if !b.MapIndex(k).IsValid() || !sameAST(a.MapIndex(k), b.MapIndex(k)) {
				return false
			}
		}
		return true
	}
	return a.Interface() == b.Interface()
}

var fmtIgnored = map[string]bool{"At": true, "ArgSrc": true, "Src": true, "AllSrc": true, "AllNames": true, "AllPath": true}
