package slopp

// returnFlow is the control value that unwinds a function body to its
// nearest lambda boundary. It never escapes a function: return(v) is
// only legal in statement position, and apply catches it where the body
// ends. It is an error carrier only so block/if evaluation can stop at
// the return with no changes to every eval site.
type returnFlow struct{ v Value }

func (r *returnFlow) Error() string { return "return outside a function" }

func returnAt(at At, format string) error {
	return &SloppError{Kind: "syntax", Msg: format, Line: at.Line, Col: at.Col}
}

// validateReturns enforces return(v)'s position rule:
//   - return(v) is a statement in a function body (or a block in statement
//     position), and a branch of an if/cond that is itself in statement
//     position;
//   - it is not a value: no binding RHS, argument, list/record item, field,
//     default expression, and/or operand, or return argument;
//   - not at script/module top level (including `-e` and the REPL);
//   - lambdas start a new function boundary, including lambdas in expression
//     position, so their bodies may return, but their default expressions
//     may not.
func validateReturns(stmts []Expr) error {
	for _, s := range stmts {
		if err := checkReturnPos(s, false, false); err != nil {
			return err
		}
	}
	return nil
}

// checkReturnPos walks e. inFunc says whether a function encloses e;
// allow says whether a return directly in this position is a statement.
func checkReturnPos(e Expr, inFunc, allow bool) error {
	switch x := e.(type) {
	case nil:
		return nil
	case *NumberLit, *StringLit, *BoolLit, *NilLit, *Ident, *OpRef, *Cap, *Hole:
		return nil
	case *Return:
		if !inFunc {
			return returnAt(x.At, "return: not inside a function")
		}
		if !allow {
			return returnAt(x.At, "return(v) can only be a statement: put it on its own line, or as a branch of a statement if; it is not a value")
		}
		return checkReturnPos(x.Value, inFunc, false)
	case *InterpStr:
		for _, p := range x.Parts {
			if err := checkReturnPos(p, inFunc, false); err != nil {
				return err
			}
		}
	case *ListLit:
		for _, el := range x.Elems {
			if err := checkReturnPos(el, inFunc, false); err != nil {
				return err
			}
		}
	case *RecordLit:
		for _, v := range x.Vals {
			if err := checkReturnPos(v, inFunc, false); err != nil {
				return err
			}
		}
	case *Block:
		for _, st := range x.Stmts {
			switch s := st.(type) {
			case *Binding:
				if err := checkReturnPos(s.Value, inFunc, false); err != nil {
					return err
				}
			case *Destructure:
				if err := checkReturnPos(s.Value, inFunc, false); err != nil {
					return err
				}
				for _, f := range s.Fields {
					if f.Default != nil {
						if err := checkReturnPos(f.Default, inFunc, false); err != nil {
							return err
						}
					}
				}
			default:
				if err := checkReturnPos(st, inFunc, allow); err != nil {
					return err
				}
			}
		}
	case *Lambda:
		for _, d := range x.Defaults {
			if d != nil {
				// A direct return in a default is not a value and has no
				// body to return from; nested lambdas reset the boundary.
				if err := checkReturnPos(d, true, false); err != nil {
					return err
				}
			}
		}
		return checkReturnPos(x.Body, true, true)
	case *Call:
		if err := checkReturnPos(x.Fn, inFunc, false); err != nil {
			return err
		}
		for _, a := range x.Args {
			if err := checkReturnPos(a, inFunc, false); err != nil {
				return err
			}
		}
	case *Spread:
		return checkReturnPos(x.X, inFunc, false)
	case *Field:
		return checkReturnPos(x.Obj, inFunc, false)
	case *Index:
		if err := checkReturnPos(x.Obj, inFunc, false); err != nil {
			return err
		}
		return checkReturnPos(x.Key, inFunc, false)
	case *If:
		if err := checkReturnPos(x.C, inFunc, false); err != nil {
			return err
		}
		if err := checkReturnPos(x.A, inFunc, allow); err != nil {
			return err
		}
		return checkReturnPos(x.B, inFunc, allow)
	case *AndOr:
		if err := checkReturnPos(x.A, inFunc, false); err != nil {
			return err
		}
		return checkReturnPos(x.B, inFunc, false)
	case *Binding:
		return checkReturnPos(x.Value, inFunc, false)
	case *Destructure:
		if err := checkReturnPos(x.Value, inFunc, false); err != nil {
			return err
		}
		for _, f := range x.Fields {
			if f.Default != nil {
				if err := checkReturnPos(f.Default, inFunc, false); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
