package slopp

import (
	"fmt"
	"strings"
)

// SloppError is a Go-level error that aborts a run: syntax, static (pre-pass)
// or runtime (budgets, used-before-defined).
type SloppError struct {
	Kind      string // "syntax", "static", "runtime"
	Msg       string
	Line, Col int
	Detail    string
}

func (e *SloppError) Error() string {
	s := e.Kind + " error"
	if e.Line > 0 {
		s += fmt.Sprintf(" at line %d, col %d", e.Line, e.Col)
	}
	s += ": " + e.Msg
	if e.Detail != "" {
		s += "\n" + e.Detail
	}
	return s
}

// StopError reports a failure that reached the top level of a script (a
// bare failing expression, print(failure), a failed destructure).
type StopError struct {
	F    *VFailure
	Name string // the binding the failure came through, if known
}

func (e *StopError) Error() string {
	s := e.F.Render()
	if e.Name != "" {
		s = strings.Replace(s, "error: ", "error: "+e.Name+" failed: ", 1)
		return s + "\nTo handle it, pass it to a ! function, e.g. " + e.Name + " |> otherwise!(0)"
	}
	return s + "\nTo handle a failure, pass it to a ! function, e.g. x |> otherwise!(0)"
}

// ExitError is @exit's host-level stop. The CLI exits with Code.
type ExitError struct {
	Code int
}

func (e *ExitError) Error() string { return fmt.Sprintf("exit %d", e.Code) }

// Render formats a failure with its location and call stack.
func (f *VFailure) Render() string {
	var b strings.Builder
	b.WriteString("error: " + f.Msg)
	if f.Line > 0 {
		fmt.Fprintf(&b, "\n  at line %d, col %d", f.Line, f.Col)
	}
	for i := len(f.Stack) - 1; i >= 0; i-- {
		fr := f.Stack[i]
		name := fr.Func
		if name == "" {
			name = "a function"
		}
		fmt.Fprintf(&b, "\n  in %s, called at line %d, col %d", name, fr.Line, fr.Col)
	}
	return b.String()
}
