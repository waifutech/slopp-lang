package slopp

import (
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"hash"
	"io"
	"os"
	"path/filepath"
)

// Core file operations that build on the fs.load / fs.save grants:
// @fs.patch (tweak bytes in place), @fs.copy (host-side copy, split and
// reassemble) and @fs.hash (streaming hash). Their capability functions
// exist whenever the grant they need is granted (see CapTable.Build); the
// scopes are read from those grants at call time.

func capScopes(c *Ctx, name string) []string {
	var scopes []string
	v := c.Env.rootInfo().caps[name]
	if f, ok := v.(*VFunc); ok {
		scopes = append(scopes, f.Scopes...)
	}
	// Temp folders created by @fs.tempdir are granted inside their own real path.
	if c.It != nil && c.It.shared != nil {
		switch name {
		case "fs.load", "fs.save", "fs.delete", "fs.open", "fs.patch", "fs.hash", "fs.copy":
			scopes = append(scopes, c.It.shared.tempScopes()...)
		}
	}
	return scopes
}

// fsPatch is @fs.patch(path, offset, bytes): in-place, never extends.
func fsPatch(c *Ctx, a []Value) Value {
	scopes := capScopes(c, "fs.save")
	if len(scopes) == 0 {
		return NewFailure("fs.patch: needs the fs.save grant")
	}
	path, fl := scopedPath("fs.patch", scopes, a[0], "")
	if fl != nil {
		return fl
	}
	offset, fl := wantInt("fs.patch", a[1])
	if fl != nil {
		return fl
	}
	if offset < 0 {
		return NewFailure("fs.patch: offset must be 0 or more, got %d", offset)
	}
	data, fl := wantBytes("fs.patch", a[2])
	if fl != nil {
		return fl
	}
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return NewFailure("fs.patch: cannot open %s: %v", ToString(a[0]), unwrapPathErr(err))
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return NewFailure("fs.patch: cannot read %s: %v", ToString(a[0]), unwrapPathErr(err))
	}
	if int64(offset)+int64(len(data.b)) > st.Size() {
		return NewFailure("fs.patch: offset %d + %d bytes exceeds the file size %d (patching never extends; use @fs.save)", offset, len(data.b), st.Size())
	}
	if len(data.b) > 0 {
		if _, err := f.WriteAt(data.b, int64(offset)); err != nil {
			return NewFailure("fs.patch: cannot write %s: %v", ToString(a[0]), unwrapPathErr(err))
		}
	}
	return VNil{}
}

// fsCopy is @fs.copy(from, to, {offset, length, append}) -> {bytes}.
func fsCopy(c *Ctx, a []Value) Value {
	loadScopes := capScopes(c, "fs.load")
	saveScopes := capScopes(c, "fs.save")
	if len(loadScopes) == 0 || len(saveScopes) == 0 {
		return NewFailure("fs.copy: needs both the fs.load and fs.save grants")
	}
	src, fl := scopedPath("fs.copy", loadScopes, a[0], "")
	if fl != nil {
		return fl
	}
	dst, fl := scopedPath("fs.copy", saveScopes, a[1], "")
	if fl != nil {
		return fl
	}
	offset, length, hasLen, appendMode := 0, 0, false, false
	if len(a) == 3 {
		opts, fl := wantRec("@fs.copy", a[2])
		if fl != nil {
			return fl
		}
		var bad *VFailure
		opts.each(func(k string, v Value) {
			if bad != nil {
				return
			}
			switch k {
			case "offset":
				n, fl := wantInt("fs.copy", v)
				if fl != nil || n < 0 {
					bad = NewFailure("fs.copy: offset needs a whole number of 0 or more")
					return
				}
				offset = n
			case "length":
				n, fl := wantInt("fs.copy", v)
				if fl != nil || n < 0 {
					bad = NewFailure("fs.copy: length needs a whole number of 0 or more")
					return
				}
				length, hasLen = n, true
			case "append":
				b, ok := v.(VBool)
				if !ok {
					bad = needs("@fs.copy", "append as true or false", v)
					return
				}
				appendMode = bool(b)
			default:
				bad = NewFailure("fs.copy: unknown option %s (use offset, length and append)", k)
			}
		})
		if bad != nil {
			return bad
		}
	}
	in, err := os.Open(src)
	if err != nil {
		return NewFailure("fs.copy: cannot read %s: %v", ToString(a[0]), unwrapPathErr(err))
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return NewFailure("fs.copy: cannot read %s: %v", ToString(a[0]), unwrapPathErr(err))
	}
	if st.IsDir() {
		return NewFailure("fs.copy: %s is a folder", ToString(a[0]))
	}
	if int64(offset) > st.Size() {
		return NewFailure("fs.copy: offset %d is past the end of %s (%d bytes)", offset, ToString(a[0]), st.Size())
	}
	n := st.Size() - int64(offset)
	if hasLen && int64(length) < n {
		n = int64(length)
	}
	reader := io.NewSectionReader(in, int64(offset), n)

	var out *os.File
	tmpName := ""
	atomic := !appendMode
	if appendMode {
		out, err = os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return NewFailure("fs.copy: cannot write %s: %v", ToString(a[1]), unwrapPathErr(err))
		}
	} else {
		out, err = os.CreateTemp(filepath.Dir(dst), ".slopp-copy-*")
		if err != nil {
			return NewFailure("fs.copy: cannot write %s: %v", ToString(a[1]), unwrapPathErr(err))
		}
		tmpName = out.Name()
	}
	copied, err := io.Copy(out, reader)
	if err == nil && atomic {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && atomic {
		_ = os.Chmod(tmpName, 0o644)
		err = os.Rename(tmpName, dst)
	}
	if err != nil {
		if tmpName != "" {
			os.Remove(tmpName)
		}
		return NewFailure("fs.copy: cannot write %s: %v", ToString(a[1]), unwrapPathErr(err))
	}
	c.It.steps++ // host-side copy: one step, not sized
	return NewRecord([]string{"bytes"}, []Value{VNumber(float64(copied))})
}

// fsHash is @fs.hash(path, {algorithm, offset, length}) -> hex.
func fsHash(c *Ctx, a []Value) Value {
	scopes := capScopes(c, "fs.load")
	if len(scopes) == 0 {
		return NewFailure("fs.hash: needs the fs.load grant")
	}
	path, fl := scopedPath("fs.hash", scopes, a[0], "")
	if fl != nil {
		return fl
	}
	algo := "sha256"
	offset, length, hasLen := 0, 0, false
	if len(a) == 2 {
		opts, fl := wantRec("@fs.hash", a[1])
		if fl != nil {
			return fl
		}
		var bad *VFailure
		opts.each(func(k string, v Value) {
			if bad != nil {
				return
			}
			switch k {
			case "algorithm":
				s, ok := v.(VString)
				if !ok || (string(s) != "sha256" && string(s) != "md5") {
					bad = NewFailure("fs.hash: algorithm must be \"sha256\" or \"md5\"")
					return
				}
				algo = string(s)
			case "offset":
				n, fl := wantInt("fs.hash", v)
				if fl != nil || n < 0 {
					bad = NewFailure("fs.hash: offset needs a whole number of 0 or more")
					return
				}
				offset = n
			case "length":
				n, fl := wantInt("fs.hash", v)
				if fl != nil || n < 0 {
					bad = NewFailure("fs.hash: length needs a whole number of 0 or more")
					return
				}
				length, hasLen = n, true
			default:
				bad = NewFailure("fs.hash: unknown option %s (use algorithm, offset and length)", k)
			}
		})
		if bad != nil {
			return bad
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return NewFailure("fs.hash: cannot read %s: %v", ToString(a[0]), unwrapPathErr(err))
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return NewFailure("fs.hash: cannot read %s: %v", ToString(a[0]), unwrapPathErr(err))
	}
	if st.IsDir() {
		return NewFailure("fs.hash: %s is a folder", ToString(a[0]))
	}
	if int64(offset) > st.Size() {
		return NewFailure("fs.hash: offset %d is past the end of %s (%d bytes)", offset, ToString(a[0]), st.Size())
	}
	n := st.Size() - int64(offset)
	if hasLen && int64(length) < n {
		n = int64(length)
	}
	var h hash.Hash
	if algo == "md5" {
		h = md5.New()
	} else {
		h = sha256.New()
	}
	if _, err := io.Copy(h, io.NewSectionReader(f, int64(offset), n)); err != nil {
		return NewFailure("fs.hash: cannot read %s: %v", ToString(a[0]), unwrapPathErr(err))
	}
	return VString(hex.EncodeToString(h.Sum(nil)))
}
