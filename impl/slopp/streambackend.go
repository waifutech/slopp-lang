package slopp

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// streamBackend is the data plane of a stream. Lifecycle (registry,
// ownership, closed/excused, value cap, max chunk, 256 cap, direction
// checks, kind-based refusals) stays in streamState and streams.go.
// Adapters never take VHandle or shared registry locks.
type streamBackend interface {
	kind() string
	// read returns io.EOF for a clean end; failures are *streamErr with
	// the exact user-facing message (already including any handle prefix).
	read(p []byte, h *VHandle) (int, error)
	// write writes all of p or returns *streamErr.
	write(p []byte, h *VHandle) error
	// finish closes the stream; commit commits a file write temp (the
	// returned error text is without the "stream.close: " prefix).
	finish(commit bool) error
	// forceClose is quiet, idempotent, and never commits.
	forceClose()
	stickyEOF() bool
	// fd is for process handoff; nil means the stream can't be handed over.
	fd() *os.File
	// source is for an HTTP request body: reader, known remaining size
	// (-1 unknown), ok. ok=false means this stream can't be a body.
	source(h *VHandle) (io.Reader, int64, bool, *VFailure)
}

type streamErr struct{ msg string }

func (e *streamErr) Error() string { return e.msg }

func serr(format string, a ...any) error { return &streamErr{msg: fmt.Sprintf(format, a...)} }

// fileBackend covers file read, write (temp file + atomic commit) and append.
type fileBackend struct {
	mode string
	f    *os.File
	tmp  string
	path string
}

func (b *fileBackend) kind() string    { return "file" }
func (b *fileBackend) stickyEOF() bool { return false }
func (b *fileBackend) fd() *os.File    { return b.f }
func (b *fileBackend) pendingPath() string {
	if b.mode == "write" && b.tmp != "" {
		return b.path
	}
	return ""
}

func (b *fileBackend) read(p []byte, h *VHandle) (int, error) {
	return b.f.Read(p)
}

func (b *fileBackend) write(p []byte, h *VHandle) error {
	for len(p) > 0 {
		n, err := b.f.Write(p)
		if err != nil {
			return serr("stream.write: %v", err)
		}
		p = p[n:]
	}
	return nil
}

func (b *fileBackend) finish(commit bool) error {
	if b.f == nil {
		return nil
	}
	f := b.f
	b.f = nil
	if b.mode == "write" && commit {
		if err := f.Sync(); err != nil {
			f.Close()
			if b.tmp != "" {
				os.Remove(b.tmp)
			}
			return fmt.Errorf("cannot write %s: %v", b.path, unwrapPathErr(err))
		}
		if err := f.Close(); err != nil {
			if b.tmp != "" {
				os.Remove(b.tmp)
			}
			return fmt.Errorf("cannot write %s: %v", b.path, unwrapPathErr(err))
		}
		_ = os.Chmod(b.tmp, 0o644)
		if err := os.Rename(b.tmp, b.path); err != nil {
			if b.tmp != "" {
				os.Remove(b.tmp)
			}
			return fmt.Errorf("cannot write %s: %v", b.path, unwrapPathErr(err))
		}
		return nil
	}
	f.Close()
	if b.mode == "write" && b.tmp != "" {
		os.Remove(b.tmp)
	}
	return nil
}

func (b *fileBackend) forceClose() {
	if b.f == nil {
		return
	}
	f := b.f
	b.f = nil
	f.Close()
	if b.mode == "write" && b.tmp != "" {
		os.Remove(b.tmp)
	}
}

func (b *fileBackend) source(h *VHandle) (io.Reader, int64, bool, *VFailure) {
	if b.mode != "read" || b.f == nil {
		return nil, 0, false, nil
	}
	fi, err := b.f.Stat()
	if err != nil {
		return nil, 0, false, NewFailure("cannot size %s: %v", handleString(h), unwrapPathErr(err))
	}
	cur, err := b.f.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, 0, false, NewFailure("cannot read %s: %v", handleString(h), err)
	}
	rem := fi.Size() - cur
	if rem < 0 {
		rem = 0
	}
	return b.f, rem, false, nil
}

// pipeBackend is a live process pipe end (read or write).
type pipeBackend struct {
	f        *os.File
	writable bool
	readOK   bool // source() allowed for readable pipes
}

func newPipeReadBackend(f *os.File) *pipeBackend {
	return &pipeBackend{f: f, readOK: true}
}
func newPipeWriteBackend(f *os.File) *pipeBackend {
	return &pipeBackend{f: f, writable: true}
}
func (b *pipeBackend) kind() string    { return "pipe" }
func (b *pipeBackend) stickyEOF() bool { return !b.writable }
func (b *pipeBackend) fd() *os.File    { return b.f }
func (b *pipeBackend) read(p []byte, h *VHandle) (int, error) {
	return b.f.Read(p)
}
func (b *pipeBackend) write(p []byte, h *VHandle) error {
	for len(p) > 0 {
		n, err := b.f.Write(p)
		if err != nil {
			if errors.Is(err, syscall.EPIPE) {
				return serr("stream.write: the process has ended (broken pipe)")
			}
			return serr("stream.write: %v", err)
		}
		p = p[n:]
	}
	return nil
}
func (b *pipeBackend) finish(commit bool) error {
	if b.f == nil {
		return nil
	}
	f := b.f
	b.f = nil
	if err := f.Close(); err != nil && commit && b.writable {
		return err
	}
	return nil
}
func (b *pipeBackend) forceClose() {
	if b.f != nil {
		b.f.Close()
		b.f = nil
	}
}
func (b *pipeBackend) source(h *VHandle) (io.Reader, int64, bool, *VFailure) {
	if !b.readOK || b.f == nil {
		return nil, 0, false, nil
	}
	return b.f, -1, true, nil
}

// httpBodyBackend reads a streaming @http.open response body.
type httpBodyBackend struct {
	it *Interp
	bs *httpBodyState
}

func (b *httpBodyBackend) kind() string    { return "http body" }
func (b *httpBodyBackend) stickyEOF() bool { return true }
func (b *httpBodyBackend) fd() *os.File    { return nil }
func (b *httpBodyBackend) source(h *VHandle) (io.Reader, int64, bool, *VFailure) {
	return nil, 0, false, nil
}
func (b *httpBodyBackend) read(p []byte, h *VHandle) (int, error) {
	bs := b.bs
	st, _ := h.State.(*streamState)
	eof := func() (int, error) {
		bs.done = true
		if st != nil {
			st.eofSeen = true
		}
		bs.closeNow()
		if b.it != nil {
			streamUnregister(b.it, h)
		}
		return 0, io.EOF
	}
	finish := func(msg string) (int, error) {
		bs.done = true
		if st != nil {
			st.closed = true
			st.excused = true
			st.eofSeen = true
		}
		bs.closeNow()
		if b.it != nil {
			streamUnregister(b.it, h)
		}
		return 0, serr("%s", msg)
	}
	handleErr := func(err error) (int, error) {
		if bs.stalled.Load() {
			return finish(fmt.Sprintf("%s: stalled: no bytes for %ss after %d bytes", handleString(h), formatNumber(bs.stall.Seconds()), bs.n))
		}
		if errors.Is(err, io.EOF) {
			return eof()
		}
		if errors.Is(err, io.ErrUnexpectedEOF) {
			if bs.total >= 0 {
				return finish(fmt.Sprintf("%s: body truncated: got %d of %d bytes", handleString(h), bs.n, bs.total))
			}
			return finish(fmt.Sprintf("%s: body truncated: got %d bytes", handleString(h), bs.n))
		}
		return finish(fmt.Sprintf("%s: reading body: %v", handleString(h), err))
	}
	if bs.done {
		return 0, io.EOF
	}
	if bs.pending != nil {
		err := bs.pending
		bs.pending = nil
		return handleErr(err)
	}
	timer := time.AfterFunc(bs.stall, func() {
		bs.stalled.Store(true)
		if bs.cancel != nil {
			bs.cancel()
		}
	})
	n, err := bs.body.Read(p)
	timer.Stop()
	if n > 0 {
		bs.n += int64(n)
		if err != nil {
			bs.pending = err
		}
		return n, nil
	}
	return handleErr(err)
}
func (b *httpBodyBackend) write(p []byte, h *VHandle) error {
	return serr("stream.write needs a writable stream (this one is for reading)")
}
func (b *httpBodyBackend) finish(commit bool) error {
	b.bs.done = true
	b.bs.closeNow()
	return nil
}
func (b *httpBodyBackend) forceClose() {
	b.bs.done = true
	b.bs.closeNow()
}

// sockIn / sockOut are the two one-direction halves of a socketStream.
type sockIn struct{ s *socketStream }
type sockOut struct{ s *socketStream }

func (b *sockIn) kind() string    { return "socket" }
func (b *sockIn) stickyEOF() bool { return true }
func (b *sockIn) fd() *os.File    { return nil }
func (b *sockIn) source(h *VHandle) (io.Reader, int64, bool, *VFailure) {
	st, _ := h.State.(*streamState)
	return &socketBodyReader{st: st}, -1, true, nil
}
func (b *sockIn) read(p []byte, h *VHandle) (int, error) {
	n, err := b.s.read(p, h)
	if err != nil && !errors.Is(err, io.EOF) {
		return n, serr("%s: %v", handleString(h), err)
	}
	return n, err
}
func (b *sockIn) write(p []byte, h *VHandle) error {
	return serr("stream.write needs a writable stream (this one is for reading)")
}
func (b *sockIn) finish(commit bool) error { b.s.closeInput(); return nil }
func (b *sockIn) forceClose()              { b.s.forceClose() }

func (b *sockOut) kind() string                                          { return "socket" }
func (b *sockOut) stickyEOF() bool                                       { return false }
func (b *sockOut) fd() *os.File                                          { return nil }
func (b *sockOut) source(h *VHandle) (io.Reader, int64, bool, *VFailure) { return nil, 0, false, nil }
func (b *sockOut) read(p []byte, h *VHandle) (int, error) {
	return 0, serr("stream.read needs a readable stream (this one is for writing)")
}
func (b *sockOut) write(p []byte, h *VHandle) error {
	if _, err := b.s.write(p, h); err != nil {
		return serr("%s: %v", handleString(h), err)
	}
	return nil
}
func (b *sockOut) finish(commit bool) error { b.s.closeOutput(); return nil }
func (b *sockOut) forceClose()              { b.s.forceClose() }

var _ = net.ErrClosed
var _ = filepath.Separator
