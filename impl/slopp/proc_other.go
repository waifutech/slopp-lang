//go:build !unix

package slopp

const procSupported = false

// Processes need Unix process groups; on other platforms @proc.start fails
// honestly rather than faking it.

type procStateStub struct{}

func (it *Interp) procStart(c *Ctx, a []Value) (Value, error) {
	return NewFailure("proc.start is not supported on this platform yet"), nil
}

func (it *Interp) killAttachedProcs() {}

func (it *Interp) procErrors() error { return nil }

var procOps = map[string]handleOpDef{
	"proc.wait": {1, 2, func(c *Ctx, a []Value) (Value, error) {
		return NewFailure("proc.wait is not supported on this platform yet"), nil
	}},
	"proc.kill": {1, 2, func(c *Ctx, a []Value) (Value, error) {
		return NewFailure("proc.kill is not supported on this platform yet"), nil
	}},
	"proc.stdout": {1, 1, func(c *Ctx, a []Value) (Value, error) {
		return NewFailure("proc.stdout is not supported on this platform yet"), nil
	}},
	"proc.stderr": {1, 1, func(c *Ctx, a []Value) (Value, error) {
		return NewFailure("proc.stderr is not supported on this platform yet"), nil
	}},
	"proc.stdin": {1, 1, func(c *Ctx, a []Value) (Value, error) {
		return NewFailure("proc.stdin is not supported on this platform yet"), nil
	}},
}
