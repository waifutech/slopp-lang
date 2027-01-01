package slopp

import (
	"sort"
	"strings"
)

// fmtNormalize applies the structural layout rules that token spacing alone
// does not express: multi-statement blocks are multiline, multiline
// brackets are symmetrical (with a hug rule for one multiline block/list/
// record/lambda argument), and cond groups put a pair per line.
func fmtNormalize(toks []fmtTok) []fmtTok {
	for iter := 0; iter < 30; iter++ {
		match := fmtMatch(toks)
		type grp struct{ o, c int }
		var groups []grp
		for o, t := range toks {
			if isOpener(t.Kind) && match[o] > o {
				groups = append(groups, grp{o, match[o]})
			}
		}
		// Inner groups first so an outer group sees their final line breaks.
		sort.SliceStable(groups, func(i, j int) bool {
			return groups[i].c-groups[i].o < groups[j].c-groups[j].o
		})
		changed := false
		for _, g := range groups {
			if fmtNormalizeGroup(toks, match, g.o, g.c) {
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	return toks
}

func fmtIsBlock(toks []fmtTok, match []int, o int) bool {
	if toks[o].Kind != TLBrace || fmtListy(toks, match, o) {
		return false
	}
	c := match[o]
	if c < 0 {
		return false
	}
	if c+1 < len(toks) && (toks[c+1].Kind == TEq || toks[c+1].Kind == TArrow) {
		return false // destructuring pattern
	}
	return true
}

// fmtGroupSpans reports whether a line break appears between the opener and
// closer (including a newline before the closer, and nested newlines).
func fmtGroupSpans(toks []fmtTok, o, c int) bool {
	for j := o + 1; j <= c; j++ {
		if toks[j].nl > 0 {
			return true
		}
	}
	return false
}

func fmtSetNL(toks []fmtTok, i, nl int) bool {
	if toks[i].nl == nl {
		return false
	}
	toks[i].nl = nl
	return true
}

func fmtTopSemi(toks []fmtTok, o, c int) []int {
	var semis []int
	d := 0
	for j := o + 1; j < c; j++ {
		switch {
		case isOpener(toks[j].Kind):
			d++
		case isCloser(toks[j].Kind):
			d--
		case d == 0 && toks[j].Kind == TSemi:
			semis = append(semis, j)
		}
	}
	return semis
}

func fmtItemHasNewline(toks []fmtTok, start, end int) bool {
	for j := start + 1; j <= end; j++ {
		if toks[j].nl > 0 {
			return true
		}
	}
	return false
}

// fmtHugEligible: the item itself is a block, record, list or a lambda with
// a block body (the shapes that read well with the opener on the call line
// and `}, nil)` / `})` closing).
func fmtHugEligible(toks []fmtTok, match []int, start, end int) bool {
	if start > end {
		return false
	}
	switch toks[start].Kind {
	case TLBrace, TLBrack:
		return true
	}
	d := 0
	for j := start; j < end; j++ {
		switch {
		case isOpener(toks[j].Kind):
			d++
		case isCloser(toks[j].Kind):
			d--
		}
		if d == 0 && toks[j].Kind == TArrow && j+1 <= end && toks[j+1].Kind == TLBrace {
			return true
		}
	}
	return false
}

func fmtIsIfParen(toks []fmtTok, o int) bool {
	return toks[o].Kind == TLParen && o > 0 && toks[o-1].Kind == TIdent && toks[o-1].Text == "if"
}

// fmtArmCount counts top-level ?> arms inside the parens opened at o.
func fmtArmCount(toks []fmtTok, o, c int) int {
	n, d := 0, 0
	for i := o + 1; i < c; i++ {
		switch {
		case isOpener(toks[i].Kind):
			d++
		case isCloser(toks[i].Kind):
			d--
		case d == 0 && toks[i].Kind == TArm:
			n++
		}
	}
	return n
}

// fmtCanonicalArms rewrites comma-style if(c1, v1, c2, v2, d) to the canonical
// arrow arm form if(c1 ?> v1, c2 ?> v2, d), using the actual comma positions.
func fmtCanonicalArms(toks []fmtTok) []fmtTok {
	match := fmtMatch(toks)
	for o := 0; o < len(toks); o++ {
		if !fmtIsIfParen(toks, o) || match[o] < 0 {
			continue
		}
		c := match[o]
		if fmtArmCount(toks, o, c) > 0 {
			continue // already arrow style
		}
		items := fmtItems(toks, o, c)
		if len(items) < 2 {
			continue
		}
		// Every comma between item k (condition) and item k+1 (value) becomes ?>.
		for k := 0; k+1 < len(items); k += 2 {
			// Find the comma immediately before items[k+1].
			comma := items[k+1] - 1
			if comma > o && toks[comma].Kind == TComma {
				toks[comma].Kind = TArm
				toks[comma].Text = "?>"
				toks[comma].synthetic = true
				if comma+1 < c {
					toks[comma+1].nl = 0
				}
			}
		}
	}
	return toks
}

func fmtNormalizeGroup(toks []fmtTok, match []int, o, c int) bool {
	if c == o+1 {
		return false // empty {} [] ()
	}
	listy := fmtListy(toks, match, o)
	block := fmtIsBlock(toks, match, o)
	// A multline lambda parameter/destructuring pattern on a brace is not a block.
	if toks[o].Kind == TLBrace && !listy && !block {
		if c+1 < len(toks) && (toks[c+1].Kind == TEq || toks[c+1].Kind == TArrow) {
			return false
		}
	}
	isIfMulti := fmtIsIfParen(toks, o) && fmtArmCount(toks, o, c) >= 2
	semis := fmtTopSemi(toks, o, c)
	forceBlock := block && len(semis) > 0
	changed := false
	if forceBlock {
		changed = fmtSetNL(toks, o+1, 1) || changed
		for _, s := range semis {
			if s+1 < c {
				changed = fmtSetNL(toks, s+1, 1) || changed
			}
		}
		changed = fmtSetNL(toks, c, 1) || changed
	}
	if !forceBlock && !isIfMulti && !fmtGroupSpans(toks, o, c) {
		return false
	}
	if listy {
		items := fmtItems(toks, o, c)
		if len(items) == 0 {
			return changed
		}
		// Item ranges.
		starts := items
		ends := make([]int, len(items))
		for k := range items {
			if k+1 < len(items) {
				ends[k] = items[k+1] - 1
			} else {
				ends[k] = c - 1
			}
		}
		// Drop trailing synthetic? items computed on current tokens.
		// Find multiline items.
		var multi []int
		for k := range items {
			if fmtItemHasNewline(toks, starts[k], ends[k]) {
				multi = append(multi, k)
			}
		}
		if len(multi) == 1 && toks[o].Kind == TLParen && !isIfMulti {
			k := multi[0]
			ok := fmtHugEligibleArm(toks, match, starts[k], ends[k]) && fmtHugFits(toks, o, c, starts[k], ends[k])
			if ok {
				for q := range items {
					if q == k {
						continue
					}
					for j := starts[q]; j <= ends[q]; j++ {
						changed = fmtSetNL(toks, j, 0) || changed
					}
				}
				// Commas and other direct tokens on the outer line.
				for j := o + 1; j <= c; j++ {
					if j >= starts[k] && j <= ends[k] {
						continue
					}
					if toks[j].Kind == TComma {
						changed = fmtSetNL(toks, j, 0) || changed
					}
				}
				changed = fmtSetNL(toks, starts[k], 0) || changed
				changed = fmtSetNL(toks, c, 0) || changed
				if changed {
					return true
				}
				return false
			}
		}
		_ = isIfMulti
		for _, it := range items {
			changed = fmtSetNL(toks, it, 1) || changed
		}
		changed = fmtSetNL(toks, c, 1) || changed
		return changed
	}
	if block || toks[o].Kind == TLBrace || toks[o].Kind == TLParen || toks[o].Kind == TLBrack {
		changed = fmtSetNL(toks, o+1, 1) || changed
		for _, s := range semis {
			if s+1 < c {
				changed = fmtSetNL(toks, s+1, 1) || changed
			}
		}
		changed = fmtSetNL(toks, c, 1) || changed
	}
	return changed
}

// fmtBreakCond puts a broken cond group's condition and value pairs on
// single lines. fmtNormalize does this too; this pass also runs after width
// breaking.
func fmtBreakMultiIf(toks []fmtTok) []fmtTok {
	match := fmtMatch(toks)
	for o := range toks {
		if !fmtIsIfParen(toks, o) || match[o] < 0 {
			continue
		}
		c := match[o]
		if fmtArmCount(toks, o, c) < 2 || !fmtGroupSpans(toks, o, c) {
			continue
		}
		for _, it := range fmtItems(toks, o, c) {
			toks[it].nl = 1
		}
		if c > o+1 {
			toks[c].nl = 1
		}
	}
	return toks
}

func fmtHugEligibleArm(toks []fmtTok, match []int, s, e int) bool {
	if fmtHugEligible(toks, match, s, e) {
		return true
	}
	// condition ?> value: inspect the value side after the top-level arrow.
	d := 0
	for i := s; i <= e; i++ {
		switch {
		case isOpener(toks[i].Kind):
			d++
		case isCloser(toks[i].Kind):
			d--
		case d == 0 && toks[i].Kind == TArm:
			if i+1 <= e {
				return fmtHugEligible(toks, match, i+1, e)
			}
			return false
		}
	}
	return false
}

// ---- blank line rules (guards, top-level bindings, section comments) ----

func fmtIsSectionComment(s string) bool {
	t := strings.TrimSpace(s)
	if !strings.HasPrefix(t, "#") {
		return false
	}
	t = strings.TrimSpace(t[1:])
	return strings.HasPrefix(t, "---")
}

// fmtLineStatements finds statement-start lines and their enclosing block.
type fmtStmt struct {
	start, end int // line indices (end exclusive in terms of next stmt)
	block      int // enclosing block opener token index, -1 for top level
	firstTok   int
	lastTok    int
	guard      bool
	top        bool
}

func fmtStatements(src string, toks []fmtTok) ([]fmtLine, []fmtStmt, map[int]int) {
	match := fmtMatch(toks)
	lines := fmtLayout(src, toks)
	lineOf := make(map[int]int, len(toks))
	for li, l := range lines {
		for j := l.first; j <= l.last; j++ {
			lineOf[j] = li
		}
	}
	blockOpen := func(o int) bool { return fmtIsBlock(toks, match, o) }
	// For each token: whether a statement can start there, and its block.
	type ctx struct {
		stmt bool
		blk  int
	}
	ctxs := make([]ctx, len(toks))
	var stack []int
	for i, t := range toks {
		// Look back to the nearest block opener (or the bottom of the stack).
		blk := -1
		for k := len(stack) - 1; k >= 0; k-- {
			if blockOpen(stack[k]) {
				blk = stack[k]
				break
			}
		}
		start := 0
		if blk >= 0 {
			for k := len(stack) - 1; k >= 0; k-- {
				if stack[k] == blk {
					start = k + 1
					break
				}
			}
		}
		clean := true
		for k := start; k < len(stack); k++ {
			if !blockOpen(stack[k]) {
				clean = false
				break
			}
		}
		ctxs[i] = ctx{stmt: clean && !isCloser(t.Kind), blk: blk}
		if isOpener(t.Kind) {
			stack = append(stack, i)
		} else if isCloser(t.Kind) && len(stack) > 0 {
			stack = stack[:len(stack)-1]
		}
	}
	var stmts []fmtStmt
	// Statement start line per block.
	startsByBlock := map[int][]int{}
	for li, l := range lines {
		if l.first < 0 || !ctxs[l.first].stmt || fmtContinues(toks, l.first) {
			continue
		}
		// a line starting with a closing token is handled above; a line starting
		// with a semicolon or comma is not a statement.
		if toks[l.first].Kind == TSemi || toks[l.first].Kind == TComma {
			continue
		}
		blk := ctxs[l.first].blk
		startsByBlock[blk] = append(startsByBlock[blk], li)
	}
	// Sort blocks to keep output deterministic.
	var blocks []int
	for b := range startsByBlock {
		blocks = append(blocks, b)
	}
	sort.Ints(blocks)
	for _, b := range blocks {
		ls := startsByBlock[b]
		for idx, li := range ls {
			// Clamp the statement's last code line to this block's end.
			e := len(lines) - 1
			if idx+1 < len(ls) {
				e = ls[idx+1] - 1
			} else if b >= 0 {
				if cl, ok := lineOf[match[b]]; ok {
					e = cl - 1
				}
			}
			if e < li {
				continue
			}
			st := fmtStmt{start: li, end: e, block: b, firstTok: lines[li].first, lastTok: lines[e].last, top: b == -1}
			st.guard = fmtIsGuardStmt(toks, match, st.firstTok, st.lastTok)
			stmts = append(stmts, st)
		}
	}
	return lines, stmts, lineOf
}

func fmtIsGuardStmt(toks []fmtTok, match []int, first, last int) bool {
	if first < 0 || first+1 >= len(toks) || toks[first].Kind != TIdent {
		return false
	}
	if (toks[first].Text == "return" || toks[first].Text == "fail") && toks[first+1].Kind == TLParen {
		cl := match[first+1]
		if cl <= first || cl >= last {
			return false
		}
		d := 0
		for j := cl + 1; j <= last; j++ {
			switch {
			case isOpener(toks[j].Kind):
				d++
			case isCloser(toks[j].Kind):
				d--
			case d == 0 && toks[j].Kind == TIdent && toks[j].Text == "if":
				return j < last
			}
		}
		return false
	}
	if toks[first].Text != "if" || toks[first+1].Kind != TLParen {
		return false
	}
	o := first + 1
	c := match[o]
	if c < 0 || c != last {
		return false
	}
	items := fmtItems(toks, o, c)
	if len(items) == 0 {
		return false
	}
	isExit := func(ix int) bool {
		if ix < 0 || ix >= len(toks) || toks[ix].Kind != TIdent {
			return false
		}
		return (toks[ix].Text == "fail" || toks[ix].Text == "return") && ix+1 < len(toks) && toks[ix+1].Kind == TLParen
	}
	isNil := func(ix int) bool {
		if ix < 0 || ix >= len(toks) {
			return false
		}
		return toks[ix].Kind == TNil || (toks[ix].Kind == TIdent && toks[ix].Text == "nil")
	}
	for k, it := range items {
		end := c - 1
		if k+1 < len(items) {
			end = items[k+1] - 1
		}
		for end > it && toks[end].Kind == TComma {
			end--
		}
		d, arm := 0, -1
		for j := it; j <= end; j++ {
			switch {
			case isOpener(toks[j].Kind):
				d++
			case isCloser(toks[j].Kind):
				d--
			case d == 0 && toks[j].Kind == TArm:
				arm = j
			}
		}
		if arm >= 0 {
			if !isExit(arm + 1) {
				return false
			}
			continue
		}
		if k == len(items)-1 && isNil(it) {
			continue
		}
		return false
	}
	return true
}

func fmtBlankBeforeLine(toks []fmtTok, lines []fmtLine, li int) {
	if li < 0 || li >= len(lines) {
		return
	}
	t := &toks[lines[li].first]
	if len(t.comments) > 0 {
		t.comments[0].blank = true
		return
	}
	t.nl = 2
}

func fmtRemoveBlankBeforeLine(toks []fmtTok, lines []fmtLine, li int) {
	if li < 0 || li >= len(lines) {
		return
	}
	t := &toks[lines[li].first]
	// Don't remove a blank that separates a section comment from what came before.
	hasSection := false
	for _, c := range t.comments {
		if fmtIsSectionComment(c.text) {
			hasSection = true
		}
	}
	if !hasSection && len(t.comments) > 0 {
		t.comments[0].blank = false
	}
	if t.nl > 1 {
		t.nl = 1
	}
}

func fmtBlanks(src string, toks []fmtTok) []fmtTok {
	// Section comments: a blank line before, none after.
	for i := range toks {
		cs := toks[i].comments
		sectionAt := -1
		for j, c := range cs {
			if fmtIsSectionComment(c.text) {
				cs[j].blank = true
				sectionAt = j
			}
		}
		if sectionAt >= 0 {
			for j := sectionAt + 1; j < len(cs); j++ {
				cs[j].blank = false
			}
			if toks[i].nl > 1 {
				toks[i].nl = 1
			}
		}
	}
	for i := range toks {
		if toks[i].Kind == TEOF {
			break
		}
	}
	lines, stmts, _ := fmtStatements(src, toks)
	// Guard groups, per block (including top level = -1).
	byBlock := map[int][]fmtStmt{}
	var blocks []int
	for _, st := range stmts {
		if _, ok := byBlock[st.block]; !ok {
			blocks = append(blocks, st.block)
		}
		byBlock[st.block] = append(byBlock[st.block], st)
	}
	sort.Ints(blocks)
	for _, b := range blocks {
		ss := byBlock[b]
		for i := 0; i < len(ss); {
			if !ss[i].guard {
				i++
				continue
			}
			j := i
			for j+1 < len(ss) && ss[j+1].guard {
				j++
			}
			// Fence from non-guard statements on both sides.
			if i > 0 {
				fmtBlankBeforeLine(toks, lines, ss[i].start)
			}
			if j+1 < len(ss) {
				fmtBlankBeforeLine(toks, lines, ss[j+1].start)
			}
			// No blank lines between stacked guards.
			for k := i + 1; k <= j; k++ {
				fmtRemoveBlankBeforeLine(toks, lines, ss[k].start)
			}
			i = j + 1
		}
	}
	// Top-level: blank line around multiline statements/bindings.
	top := byBlock[-1]
	for i := 1; i < len(top); i++ {
		prev, cur := top[i-1], top[i]
		if cur.end > cur.start || prev.end > prev.start {
			fmtBlankBeforeLine(toks, lines, cur.start)
		}
	}
	return toks
}

// fmtDropBlockSemis removes top-level semicolons inside multiline blocks:
// the line break is the separator, and the `;` is noise there.
func fmtDropBlockSemis(toks []fmtTok) []fmtTok {
	match := fmtMatch(toks)
	drop := map[int]bool{}
	for o, t := range toks {
		if isOpener(t.Kind) && match[o] > o && fmtIsBlock(toks, match, o) && toks[match[o]].nl > 0 {
			for _, s := range fmtTopSemi(toks, o, match[o]) {
				if s+1 < match[o] { // a trailing `;` can mark a block (see { name; })
					drop[s] = true
				}
			}
		}
	}
	if len(drop) == 0 {
		return toks
	}
	out := make([]fmtTok, 0, len(toks))
	for i, t := range toks {
		if drop[i] {
			if t.trailing != "" && len(out) > 0 {
				out[len(out)-1].trailing, out[len(out)-1].trailCol = t.trailing, t.trailCol
			}
			continue
		}
		out = append(out, t)
	}
	return out
}

// fmtHugFits keeps the hug only when the collapsed outer line is short
// enough (rough character count, indentation ignored).
func fmtHugFits(toks []fmtTok, o, c, sk, ek int) bool {
	n := 0
	for j := o; j <= c && j < len(toks); j++ {
		if j >= sk && j <= ek {
			continue
		}
		t := toks[j]
		if t.Kind == TEOF || t.synthetic {
			continue
		}
		x := len(t.Text)
		if x == 0 {
			x = 1
		}
		n += x + 1
	}
	return n <= fmtWidth
}

// fmtCanonicalIfs rewrites statement-position if(c, x, nil) to if(c, x)
// where the if's value is discarded (a non-last block or top-level
// statement). Comments between the branch and nil block the rewrite.
// fmtBreakLongArms puts a long arm's ?> on its own line instead of leaving
// the arm over fmtWidth.
func fmtBreakLongArms(src string, toks []fmtTok) []fmtTok {
	for round := 0; round < 1000; round++ {
		changed := false
		for _, l := range fmtLayout(src, toks) {
			if fmtWidthOf(l) <= fmtWidth {
				continue
			}
			d := 0
			for i := l.first; i <= l.last; i++ {
				if isOpener(toks[i].Kind) {
					d++
				} else if isCloser(toks[i].Kind) {
					d--
				} else if toks[i].Kind == TArm {
					if i+1 <= l.last && toks[i+1].nl == 0 {
						toks[i+1].nl = 1
						changed = true
					}
					break
				}
			}
			if changed {
				break
			}
		}
		if !changed {
			break
		}
	}
	return toks
}

// fmtPostfixGuards rewrites direct single-arm exit statement ifs to
// return(v) if c / fail(m) if c. Comments inside block the rewrite.
func fmtPostfixGuards(src string, toks []fmtTok) []fmtTok {
	match := fmtMatch(toks)
	_, stmts, _ := fmtStatements(src, toks)
	lastInBlock := map[int]int{}
	for _, st := range stmts {
		lastInBlock[st.block] = st.start
	}
	type rw struct{ first, c, arm int }
	var rws []rw
	for _, st := range stmts {
		if lastInBlock[st.block] == st.start {
			continue
		}
		first := st.firstTok
		if first < 0 || first+2 >= len(toks) || toks[first].Kind != TIdent || toks[first].Text != "if" || toks[first+1].Kind != TLParen {
			continue
		}
		o := first + 1
		c := match[o]
		if c < 0 || c != st.lastTok {
			continue
		}
		items := fmtItems(toks, o, c)
		if len(items) != 1 {
			continue
		}
		d, arm := 0, -1
		for i := o + 1; i < c; i++ {
			switch {
			case isOpener(toks[i].Kind):
				d++
			case isCloser(toks[i].Kind):
				d--
			case d == 0 && toks[i].Kind == TArm:
				if arm >= 0 {
					arm = -2
				} else {
					arm = i
				}
			}
		}
		if arm <= 0 {
			continue
		}
		// action must be exactly return(...) or fail(...) ending at c-1
		a := arm + 1
		if a+1 >= c || toks[a].Kind != TIdent || (toks[a].Text != "return" && toks[a].Text != "fail") || toks[a+1].Kind != TLParen {
			continue
		}
		if match[a+1] != c-1 {
			continue
		}
		// comment anywhere inside blocks rewrite; trailing on closing ) is after statement
		blocked := false
		for i := first; i < c; i++ {
			if toks[i].trailing != "" || len(toks[i].comments) > 0 {
				blocked = true
				break
			}
		}
		if blocked {
			continue
		}
		rws = append(rws, rw{first, c, arm})
	}
	if len(rws) == 0 {
		return fmtUnwrapPostfixCond(src, markPostfixIfs(src, toks))
	}
	byFirst := map[int]rw{}
	for _, r := range rws {
		byFirst[r.first] = r
	}
	out := make([]fmtTok, 0, len(toks))
	for i := 0; i < len(toks); {
		r, ok := byFirst[i]
		if !ok {
			out = append(out, toks[i])
			i++
			continue
		}
		lead := toks[r.first]
		action := append([]fmtTok(nil), toks[r.arm+1:r.c]...)
		action[0].nl = lead.nl
		action[0].space = lead.space
		action[0].comments = lead.comments
		action[0].trailing = ""
		ifTok := fmtTok{Token: Token{Kind: TIdent, Text: "if"}, synthetic: true, space: true}
		cond := append([]fmtTok(nil), toks[r.first+2:r.arm]...)
		if len(cond) > 0 {
			cond[0].nl = 0
			cond[0].space = true
		}
		// move closing token's trailing comment to the last printed token
		endTok := toks[r.c]
		if len(cond) > 0 {
			cond[len(cond)-1].trailing, cond[len(cond)-1].trailCol = endTok.trailing, endTok.trailCol
		} else if len(action) > 0 {
			action[len(action)-1].trailing, action[len(action)-1].trailCol = endTok.trailing, endTok.trailCol
		}
		out = append(out, action...)
		out = append(out, ifTok)
		out = append(out, cond...)
		i = r.c + 1
	}
	out = markPostfixIfs(src, out)
	return fmtUnwrapPostfixCond(src, out)
}

// fmtUnwrapPostfixCond turns `return(1) if (ready)` into `return(1) if ready`
// when the parentheses wrap the whole condition.
func fmtUnwrapPostfixCond(src string, toks []fmtTok) []fmtTok {
	match := fmtMatch(toks)
	_, stmts, _ := fmtStatements(src, toks)
	drop := map[int]bool{}
	for _, st := range stmts {
		first := st.firstTok
		if first < 0 || first+1 >= len(toks) || toks[first].Kind != TIdent || (toks[first].Text != "return" && toks[first].Text != "fail") || toks[first+1].Kind != TLParen {
			continue
		}
		cl := match[first+1]
		if cl <= first || cl >= len(toks) {
			continue
		}
		d := 0
		ifAt := -1
		for j := cl + 1; j <= st.lastTok && j < len(toks); j++ {
			switch {
			case isOpener(toks[j].Kind):
				d++
			case isCloser(toks[j].Kind):
				d--
			case d == 0 && toks[j].Kind == TIdent && toks[j].Text == "if":
				ifAt = j
			}
			if ifAt >= 0 {
				break
			}
		}
		if ifAt < 0 || ifAt+1 >= len(toks) {
			continue
		}
		firstC := ifAt + 1
		lastC := st.lastTok
		for lastC > firstC && toks[lastC].Kind == TSemi {
			lastC--
		}
		if firstC >= lastC || toks[firstC].Kind != TLParen || match[firstC] != lastC {
			continue
		}
		blocked := toks[firstC].trailing != "" || len(toks[firstC].comments) > 0 || toks[lastC].trailing != "" || len(toks[lastC].comments) > 0
		if blocked {
			continue
		}
		drop[firstC] = true
		drop[lastC] = true
	}
	if len(drop) == 0 {
		return toks
	}
	out := make([]fmtTok, 0, len(toks))
	for i, t := range toks {
		if drop[i] {
			if t.Kind == TLParen && i+1 < len(toks) && !drop[i+1] {
				toks[i+1].nl = 0
				toks[i+1].space = true
			}
			continue
		}
		out = append(out, t)
	}
	return out
}

// markPostfixIfs marks the if token of postfix guards so spacing treats
// `if (condition)` like a keyword, not a call.
func markPostfixIfs(src string, toks []fmtTok) []fmtTok {
	match := fmtMatch(toks)
	_, stmts, _ := fmtStatements(src, toks)
	for _, st := range stmts {
		first := st.firstTok
		if first < 0 || first+1 >= len(toks) || toks[first].Kind != TIdent {
			continue
		}
		if toks[first].Text != "return" && toks[first].Text != "fail" {
			continue
		}
		if toks[first+1].Kind != TLParen {
			continue
		}
		cl := match[first+1]
		if cl <= first || cl >= len(toks) {
			continue
		}
		d := 0
		for j := cl + 1; j < len(toks); j++ {
			if j > st.lastTok {
				break
			}
			switch {
			case isOpener(toks[j].Kind):
				d++
			case isCloser(toks[j].Kind):
				d--
			case d == 0 && toks[j].Kind == TIdent && toks[j].Text == "if":
				toks[j].synthetic = true
				toks[j].Text = "if"
			}
		}
	}
	return toks
}

// fmtWrapPostfix breaks a long postfix guard: first the action's arguments,
// then the condition (wrapped in parentheses with leading and/or breaks).
func fmtWrapPostfix(src string, toks []fmtTok) []fmtTok {
	for round := 0; round < 500; round++ {
		match := fmtMatch(toks)
		changed := false
		lines := fmtLayout(src, toks)
		for _, l := range lines {
			if fmtWidthOf(l) <= fmtWidth {
				continue
			}
			// find the postfix if on this line (first if after the line start;
			// prefix ifs start a line, postfix ifs follow an exit action)
			ifAt := -1
			for i := l.first; i <= l.last; i++ {
				if i > l.first && toks[i].Kind == TIdent && toks[i].Text == "if" {
					ifAt = i
					break
				}
			}
			if ifAt < 0 || ifAt >= l.last {
				continue
			}
			// action's call parens on this line before if
			actOpen := -1
			if l.first+1 <= ifAt && (toks[l.first].Text == "return" || toks[l.first].Text == "fail") && toks[l.first+1].Kind == TLParen {
				actOpen = l.first + 1
			}
			if actOpen > 0 && match[actOpen] > actOpen && match[actOpen] < ifAt {
				cl := match[actOpen]
				if toks[actOpen].Kind == TLParen && toks[cl].nl == 0 && cl > actOpen+1 {
					toks[actOpen+1].nl = 1
					toks[cl].nl = 1
					changed = true
					break
				}
			}
			// condition too long: wrap in parentheses if not already wrapped
			first := ifAt + 1
			if first <= l.last && toks[first].Kind == TLParen && match[first] == l.last {
				break
			}
			// wrap the whole condition in synthetic parens and break all top-level and/or
			openT := fmtTok{Token: Token{Kind: TLParen, Text: "("}, synthetic: true, space: true}
			closeT := fmtTok{Token: Token{Kind: TRParen, Text: ")"}, synthetic: true, nl: 1}
			cond := append([]fmtTok(nil), toks[first:l.last+1]...)
			cd := 0
			for i := range cond {
				switch {
				case isOpener(cond[i].Kind):
					cd++
				case isCloser(cond[i].Kind):
					cd--
				case cd == 0 && cond[i].Kind == TIdent && (cond[i].Text == "and" || cond[i].Text == "or") && i > 0:
					cond[i].nl = 1
				}
			}
			if len(cond) > 0 {
				cond[0].nl = 1
				cond[0].space = false
			}
			out := make([]fmtTok, 0, len(toks)+2)
			out = append(out, toks[:first]...)
			out = append(out, openT)
			out = append(out, cond...)
			out = append(out, closeT)
			out = append(out, toks[l.last+1:]...)
			return out
		}
		if !changed {
			break
		}
	}
	return toks
}

func fmtCanonicalIfs(src string, toks []fmtTok) []fmtTok {
	match := fmtMatch(toks)
	lines, stmts, _ := fmtStatements(src, toks)
	_ = lines
	lastInBlock := map[int]int{}
	for _, st := range stmts {
		lastInBlock[st.block] = st.start
	}
	drop := map[int]bool{}
	for _, st := range stmts {
		if lastInBlock[st.block] == st.start {
			continue
		}
		if st.firstTok < 0 || st.firstTok+1 >= len(toks) || st.firstTok >= len(toks) {
			continue
		}
		if toks[st.firstTok].Kind != TIdent || toks[st.firstTok].Text != "if" || toks[st.firstTok+1].Kind != TLParen {
			continue
		}
		o := st.firstTok + 1
		c := match[o]
		if c < 0 || c != st.lastTok {
			continue
		}
		items := fmtItems(toks, o, c)
		if len(items) < 2 {
			continue
		}
		nilAt := items[len(items)-1]
		if nilAt <= o || nilAt >= c || toks[nilAt-1].Kind != TComma {
			continue
		}
		nt := toks[nilAt]
		if !(nt.Kind == TNil || (nt.Kind == TIdent && nt.Text == "nil")) {
			continue
		}
		end := nilAt + 1
		if end < c && toks[end].Kind == TComma {
			end++
		}
		if end != c {
			continue
		}
		blocked := toks[nilAt-1].trailing != "" || len(toks[nilAt-1].comments) > 0
		for j := nilAt; j < c && !blocked; j++ {
			if toks[j].trailing != "" || len(toks[j].comments) > 0 {
				blocked = true
			}
		}
		if blocked {
			continue
		}
		drop[nilAt-1] = true
		for j := nilAt; j < c; j++ {
			drop[j] = true
		}
	}
	if len(drop) == 0 {
		return toks
	}
	out := toks[:0:0]
	for i, t := range toks {
		if drop[i] {
			if t.trailing != "" && len(out) > 0 {
				out[len(out)-1].trailing, out[len(out)-1].trailCol = t.trailing, t.trailCol
			}
			continue
		}
		out = append(out, t)
	}
	return out
}

// fmtArmBreaksAfter canonicalizes a break before ?> to a break after it,
// so the condition and its arrow stay on one line and the value continues
// indented. A comment on the condition line blocks the move.
func fmtArmBreaksAfter(toks []fmtTok) []fmtTok {
	for i := 1; i+1 < len(toks); i++ {
		if toks[i].Kind != TArm || toks[i].nl == 0 {
			continue
		}
		if len(toks[i].comments) > 0 || toks[i-1].trailing != "" {
			continue
		}
		toks[i].nl = 0
		if toks[i+1].nl == 0 {
			toks[i+1].nl = 1
		}
	}
	return toks
}

// fmtBreakCompoundIfDefaults forces a one-line single-arm if with a default
// onto multiple lines when either branch contains a comma, a nested if, or a
// lambda. Those tokens make the comma before the default hard to distinguish
// from commas inside a branch, regardless of line width.
func fmtBreakCompoundIfDefaults(toks []fmtTok) []fmtTok {
	match := fmtMatch(toks)
	for o := 0; o < len(toks); o++ {
		if !fmtIsIfParen(toks, o) || match[o] < 0 {
			continue
		}
		c := match[o]
		if fmtArmCount(toks, o, c) != 1 {
			continue
		}
		items := fmtItems(toks, o, c)
		if len(items) != 2 {
			continue
		}
		arm := -1
		d := 0
		for j := items[0]; j < items[1]-1; j++ {
			switch {
			case isOpener(toks[j].Kind):
				d++
			case isCloser(toks[j].Kind):
				d--
			case d == 0 && toks[j].Kind == TArm:
				arm = j
			}
		}
		defEnd := c - 1
		if defEnd >= items[1] && toks[defEnd].Kind == TComma {
			defEnd--
		}
		if arm < 0 || fmtBranchSimple(toks, arm+1, items[1]-2) && fmtBranchSimple(toks, items[1], defEnd) {
			continue
		}
		toks[items[1]].nl = 1
	}
	return toks
}

func fmtBranchSimple(toks []fmtTok, start, end int) bool {
	for j := start; j <= end; j++ {
		if toks[j].Kind == TComma || toks[j].Kind == TArrow {
			return false
		}
		if toks[j].Kind == TIdent && toks[j].Text == "if" && j+1 <= end && toks[j+1].Kind == TLParen {
			return false
		}
	}
	return true
}
