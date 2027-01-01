package slopp

import (
	"bufio"
	"fmt"
	"io"
	"strings"
)

// RunREPL reads entries from in until EOF. An entry is complete when no
// bracket is open and the last line doesn't end in a continuation token
// (=, ->, an operator or |>). On a terminal it edits lines with arrow keys
// and history (see lineeditor.go) and shows prompts; piped input is read
// plainly and prints results only.
//
// Lines starting with ":" (when no entry is half typed) are commands; see
// replHelp. capLines is what :caps prints.
func RunREPL(it *Interp, caps map[string]Value, capLines []string, in io.Reader, stdout, stderr io.Writer) int {
	var src lineSource
	if ed, ok := newLineEditor(in, stdout); ok {
		defer ed.close()
		src = ed
	} else {
		rd := it.In
		if rd == nil {
			rd = bufio.NewReader(in)
		}
		src = plainLines{rd}
	}
	env := newProgramEnv(it.Globals, caps, "")
	var buf []string
	for {
		prompt := "> "
		if len(buf) > 0 {
			prompt = "... "
		}
		line, err := src.readLine(prompt)
		if err == errCancelled {
			buf = nil
			continue
		}
		if line != "" || err == nil {
			line = strings.TrimRight(line, "\r\n")
			if len(buf) == 0 && strings.HasPrefix(strings.TrimSpace(line), ":") {
				switch cmd := strings.TrimSpace(line); cmd {
				case ":quit", ":q", ":exit":
					return 0
				case ":help":
					fmt.Fprint(stdout, replHelp)
				case ":caps":
					for _, l := range capLines {
						fmt.Fprintln(stdout, l)
					}
				case ":reset":
					env = newProgramEnv(it.Globals, caps, "")
					fmt.Fprintln(stdout, "(everything you defined is gone)")
				default:
					fmt.Fprintf(stderr, "unknown command %s; :help lists them\n", cmd)
				}
				if err != nil {
					return 0
				}
				continue
			}
			if len(buf) == 0 {
				if hint, ok := replHints[strings.TrimSpace(line)]; ok {
					if _, defined := env.Lookup(strings.TrimSpace(line)); !defined {
						fmt.Fprintln(stdout, hint)
						if err != nil {
							return 0
						}
						continue
					}
				}
			}
			buf = append(buf, line)
			text := strings.Join(buf, "\n")
			if !entryComplete(text) && err == nil {
				continue
			}
			buf = nil
			if strings.TrimSpace(text) != "" {
				var exit *ExitError
				env, exit = replEntry(it, env, text, stdout, stderr)
				if exit != nil {
					return exit.Code
				}
			}
		}
		if err != nil {
			return 0
		}
	}
}

const replHelp = `Type Slopp and press Enter to run it. Names you define stay until you quit.
  :help    this text
  :caps    what this session may do (its capabilities)
  :reset   forget everything you defined
  :quit    leave (also :q, :exit, or Ctrl-D)
Keys: arrows edit and recall lines, Ctrl-C drops what you're typing.
`

// replHints answer the words people type to get help or leave, unless
// they name something defined in the session.
var replHints = map[string]string{
	"exit": "to leave, type :quit or press Ctrl-D",
	"quit": "to leave, type :quit or press Ctrl-D",
	"help": "type :help for the commands",
}

// lineSource gives the REPL one line at a time.
type lineSource interface {
	readLine(prompt string) (string, error)
}

// plainLines reads piped input: no prompts, no editing.
type plainLines struct{ rd *bufio.Reader }

func (p plainLines) readLine(string) (string, error) { return p.rd.ReadString('\n') }

// replEntry runs one entry in a child scope of env and returns the scope
// later entries see.
func replEntry(it *Interp, env *Env, src string, stdout, stderr io.Writer) (*Env, *ExitError) {
	it.ResetBudgets()
	stmts, err := Parse(src)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return env, nil
	}
	scope := NewEnv(env)
	if err := it.CheckREPL(stmts, scope); err != nil {
		fmt.Fprintln(stderr, err)
		return env, nil
	}
	for _, st := range stmts {
		v, failed, err := it.evalStmts([]Expr{st}, scope)
		if err != nil {
			if ex, ok := err.(*ExitError); ok {
				return scope, ex
			}
			fmt.Fprintln(stderr, err)
			return scope, nil
		}
		if failed != nil {
			fmt.Fprintln(stdout, "Error("+failed.Msg+")")
			continue
		}
		switch st.(type) {
		case *Binding:
			if b, ok := st.(*Binding); ok {
				if v, found := scope.Lookup(b.Name); found {
					if fl, ok := v.(*VFailure); ok {
						fmt.Fprintf(stdout, "%s holds a failure: %s\n", b.Name, fl.Msg)
					}
				}
			}
			continue
		case *Destructure:
			continue
		}
		if _, isNil := v.(VNil); !isNil {
			fmt.Fprintln(stdout, PreviewString(v))
		}
	}
	return scope, nil
}

// entryComplete applies the parser's continuation rule to raw input.
func entryComplete(src string) bool {
	toks, err := Lex(src)
	depth := 0
	if err != nil {
		// An unterminated string or similar: let the parser report it,
		// unless brackets are still open in what lexed so far.
		return true
	}
	var last Token
	for _, t := range toks {
		switch t.Kind {
		case TLParen, TLBrack, TLBrace:
			depth++
		case TRParen, TRBrack, TRBrace:
			depth--
		}
		if t.Kind != TNewline && t.Kind != TEOF {
			last = t
		}
	}
	if depth > 0 {
		return false
	}
	switch last.Kind {
	case TEq, TArrow, TPipe, TPlus, TMinus, TStar, TSlash, TLt, TGt, TLe, TGe, TEqEq, TNeq, TComma:
		return false
	case TIdent:
		return last.Text != "and" && last.Text != "or" && last.Text != "mod"
	}
	return true
}
