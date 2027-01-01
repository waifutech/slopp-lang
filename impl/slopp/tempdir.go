package slopp

import (
	"os"
	"path/filepath"
	"strings"
)

type tempDirRec struct {
	path string
	keep bool
}

func (it *Interp) fsTempdir(c *Ctx, a []Value) Value {
	prefix := "slopp-"
	keep := false
	if len(a) == 1 {
		opts, fl := wantRec("@fs.tempdir", a[0])
		if fl != nil {
			return fl
		}
		var bad *VFailure
		opts.each(func(k string, v Value) {
			if bad != nil {
				return
			}
			switch k {
			case "prefix":
				s, ok := v.(VString)
				if !ok {
					bad = NewFailure("fs.tempdir: prefix must be text, got %s", article(v))
					return
				}
				prefix = string(s)
			case "keep":
				b, ok := v.(VBool)
				if !ok {
					bad = NewFailure("fs.tempdir: keep must be true or false, got %s", article(v))
					return
				}
				keep = bool(b)
			default:
				bad = NewFailure("fs.tempdir: unknown option %s (use prefix and keep)", k)
			}
		})
		if bad != nil {
			return bad
		}
	}
	if prefix == "" {
		prefix = "slopp-"
	}
	if strings.ContainsAny(prefix, "/\\") || strings.IndexByte(prefix, 0) >= 0 || prefix == "." || prefix == ".." {
		return NewFailure("fs.tempdir: prefix must be a plain file name prefix, not a path")
	}
	dir, err := os.MkdirTemp("", prefix)
	if err != nil {
		return NewFailure("fs.tempdir: %v", unwrapPathErr(err))
	}
	abs, aerr := filepath.Abs(dir)
	if aerr == nil {
		dir = abs
	}
	real, rerr := filepath.EvalSymlinks(dir)
	if rerr != nil {
		real = dir
	}
	sh := c.It.shared
	sh.tempMu.Lock()
	sh.tempDirs = append(sh.tempDirs, tempDirRec{path: real, keep: keep})
	sh.tempMu.Unlock()
	return VString(dir)
}
