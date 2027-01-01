package slopp

// validateIfs enforces the two-part statement form of if:
//   - if(c, x) means if(c, x, nil) and is allowed only where the value is
//     discarded: a non-last statement of a block or of the top level;
//   - anywhere the value is used (binding, argument, a block's last
//     statement, a lambda body, a return value, ...), both branches are needed.
func validateIfs(stmts []Expr) error {
	return checkIfStmtList(stmts, "")
}

func checkIfStmtList(stmts []Expr, where string) error {
	for i, st := range stmts {
		last := i == len(stmts)-1
		if err := checkIfPos(st, !last); err != nil {
			return err
		}
	}
	return nil
}

func checkIfPos(e Expr, discarded bool) error {
	switch x := e.(type) {
	case nil, *NumberLit, *StringLit, *BoolLit, *NilLit, *Ident, *OpRef, *Cap, *Hole:
		return nil
	case *If:
		if x.noDefault && !discarded {
			if x.postfix {
				return returnAt(x.At, "a guard can't be the last statement of a block; add the value after it")
			}
			return returnAt(x.At, "an `if` whose value is used needs a default as its last part: `if(c ?> a, b)`")
		}
		if err := checkIfPos(x.C, false); err != nil {
			return err
		}
		if err := checkIfPos(x.A, discarded); err != nil {
			return err
		}
		return checkIfPos(x.B, discarded)
	case *Block:
		return checkIfStmtList(x.Stmts, "")
	case *Lambda:
		for _, d := range x.Defaults {
			if d != nil {
				if err := checkIfPos(d, false); err != nil {
					return err
				}
			}
		}
		return checkIfPos(x.Body, false)
	case *Binding:
		return checkIfPos(x.Value, false)
	case *Destructure:
		if err := checkIfPos(x.Value, false); err != nil {
			return err
		}
		for _, f := range x.Fields {
			if f.Default != nil {
				if err := checkIfPos(f.Default, false); err != nil {
					return err
				}
			}
		}
	case *InterpStr:
		for _, p := range x.Parts {
			if err := checkIfPos(p, false); err != nil {
				return err
			}
		}
	case *ListLit:
		for _, el := range x.Elems {
			if err := checkIfPos(el, false); err != nil {
				return err
			}
		}
	case *RecordLit:
		for _, v := range x.Vals {
			if err := checkIfPos(v, false); err != nil {
				return err
			}
		}
	case *Call:
		if err := checkIfPos(x.Fn, false); err != nil {
			return err
		}
		for _, a := range x.Args {
			if err := checkIfPos(a, false); err != nil {
				return err
			}
		}
	case *Spread:
		return checkIfPos(x.X, false)
	case *Field:
		return checkIfPos(x.Obj, false)
	case *Index:
		if err := checkIfPos(x.Obj, false); err != nil {
			return err
		}
		return checkIfPos(x.Key, false)
	case *AndOr:
		if err := checkIfPos(x.A, false); err != nil {
			return err
		}
		return checkIfPos(x.B, false)
	case *Return:
		return checkIfPos(x.Value, false)
	}
	return nil
}
