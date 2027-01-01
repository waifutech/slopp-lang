package slopp

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

// Streams. One handle kind `stream` over an open file (later: HTTP bodies,
// process pipes). Direction is fixed at open: readable (mode read) or
// writable (modes write and append). No seek: file ranges are @fs.load's
// job; a stream is sequential. Write mode writes to a temp file and only
// @stream.close renames it over the target (atomic, like @fs.save); GC,
// script exit or a failure discards the temp. An unclosed write stream at
// a successful end of the script fails it loudly; @stream.discard is the
// explicit way to drop one.

const (
	streamMaxOpen      = 256
	streamChunkDefault = 1 << 20
	streamChunkMax     = 16 << 20
)

type streamState struct {
	sh      *interpShared
	h       *VHandle
	mode    string // "read", "write" or "append"
	path    string // the target path as the script named it
	closed  bool
	excused bool   // close/discard: not a leak
	ownedBy string // "<proc n>" once transferred to a process
	eofSeen bool   // a read returned 0 bytes (EOF)
	b       streamBackend
}

// socketStream is the shared state behind the input/output stream pair
// returned by @net.connect. Each handle is one direction.
type socketStream struct {
	conn      net.Conn
	stall     time.Duration
	inClosed  bool
	outClosed bool
	inBytes   int64
	outBytes  int64
	peer      string
}

func (ss *socketStream) closeInput() {
	if ss.inClosed {
		return
	}
	ss.inClosed = true
	if ss.outClosed {
		ss.conn.Close()
		return
	}
	if cr, ok := ss.conn.(interface{ CloseRead() error }); ok {
		_ = cr.CloseRead()
	}
}

func (ss *socketStream) closeOutput() {
	if ss.outClosed {
		return
	}
	ss.outClosed = true
	if ss.inClosed {
		ss.conn.Close()
		return
	}
	if cw, ok := ss.conn.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	}
}

func (ss *socketStream) forceClose() {
	ss.inClosed, ss.outClosed = true, true
	if ss.conn != nil {
		ss.conn.Close()
	}
}

func (ss *socketStream) read(p []byte, h *VHandle) (int, error) {
	if ss.inClosed {
		return 0, io.EOF
	}
	if ss.stall > 0 {
		_ = ss.conn.SetReadDeadline(time.Now().Add(ss.stall))
		defer ss.conn.SetReadDeadline(time.Time{})
	}
	n, err := ss.conn.Read(p)
	if n > 0 {
		ss.inBytes += int64(n)
	}
	if err != nil {
		if ne, ok := err.(net.Error); ok && ne.Timeout() {
			return n, fmt.Errorf("stalled: no bytes for %ss after %d bytes", formatNumber(ss.stall.Seconds()), ss.inBytes)
		}
		if errors.Is(err, syscall.ECONNRESET) {
			return n, errors.New("connection reset by peer")
		}
		if errors.Is(err, io.EOF) {
			return n, io.EOF
		}
		if errors.Is(err, net.ErrClosed) || ss.inClosed {
			return n, io.EOF
		}
	}
	return n, err
}

func (ss *socketStream) write(p []byte, h *VHandle) (int, error) {
	if ss.outClosed {
		return 0, errors.New("the stream is closed")
	}
	total := 0
	for len(p) > 0 {
		if ss.stall > 0 {
			_ = ss.conn.SetWriteDeadline(time.Now().Add(ss.stall))
		}
		n, err := ss.conn.Write(p)
		if n > 0 {
			ss.outBytes += int64(n)
			total += n
			p = p[n:]
		}
		if err != nil {
			_ = ss.conn.SetWriteDeadline(time.Time{})
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				return total, fmt.Errorf("stalled: no bytes for %ss after %d bytes", formatNumber(ss.stall.Seconds()), ss.outBytes)
			}
			if errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, net.ErrClosed) {
				return total, errors.New("peer closed the connection")
			}
			return total, err
		}
	}
	_ = ss.conn.SetWriteDeadline(time.Time{})
	return total, nil
}

func (it *Interp) reserveStreams(sts ...*streamState) ([]*VHandle, *VFailure) {
	sh := it.shared
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if sh.streams == nil {
		sh.streams = map[*VHandle]*streamMeta{}
	}
	if len(sh.streams)+len(sts) > streamMaxOpen {
		return nil, NewFailure("too many open streams (%d); close some first", streamMaxOpen)
	}
	hs := make([]*VHandle, len(sts))
	for i, st := range sts {
		sh.handleSeq["stream"]++
		h := &VHandle{Kind: "stream", N: sh.handleSeq["stream"], State: st}
		st.sh = sh
		st.h = h
		hs[i] = h
		sh.streams[h] = &streamMeta{mode: st.mode, path: st.path}
	}
	return hs, nil
}

func (it *Interp) newSocketStreams(conn net.Conn, stall time.Duration) (*VHandle, *VHandle, *VFailure) {
	ss := &socketStream{conn: conn, stall: stall}
	inSt := &streamState{mode: "read", path: "<socket>", b: &sockIn{s: ss}}
	outSt := &streamState{mode: "write", path: "<socket>", b: &sockOut{s: ss}}
	hs, fl := it.reserveStreams(inSt, outSt)
	if fl != nil {
		return nil, nil, NewFailure("net.connect: %s", fl.Msg)
	}
	return hs[0], hs[1], nil
}

type streamMeta struct {
	mode string
	path string
}

func streamArg(op string, v Value) (*VHandle, *streamState, *VFailure) {
	h, fl := wantHandle(op, "stream", "@fs.open", v)
	if fl != nil {
		return nil, nil, fl
	}
	st, _ := h.State.(*streamState)
	if st == nil {
		return nil, nil, NewFailure("%s needs a stream", op)
	}
	h.Mu.Lock()
	owned := st.ownedBy
	h.Mu.Unlock()
	if owned != "" {
		return nil, nil, NewFailure("%s was given to %s", handleString(h), owned)
	}
	return h, st, nil
}

// fsOpen is @fs.open(path, {mode}) -> <stream n>.
func fsOpen(c *Ctx, a []Value) Value {
	mode := "read"
	if len(a) == 2 {
		opts, fl := wantRec("@fs.open", a[1])
		if fl != nil {
			return fl
		}
		var bad *VFailure
		opts.each(func(k string, v Value) {
			if bad != nil {
				return
			}
			if k != "mode" {
				bad = NewFailure("fs.open: unknown option %s (use mode)", k)
				return
			}
			s, ok := v.(VString)
			if !ok || (string(s) != "read" && string(s) != "write" && string(s) != "append") {
				bad = NewFailure("fs.open: mode must be \"read\", \"write\" or \"append\"")
				return
			}
			mode = string(s)
		})
		if bad != nil {
			return bad
		}
	}
	capName := "fs.load"
	if mode != "read" {
		capName = "fs.save"
	}
	scopes := capScopes(c, capName)
	if len(scopes) == 0 {
		return NewFailure("fs.open: opening for %s needs the %s grant", mode, capName)
	}
	path, fl := scopedPath("fs.open", scopes, a[0], "")
	if fl != nil {
		return fl
	}
	var f *os.File
	var err error
	tmp := ""
	switch mode {
	case "read":
		f, err = os.Open(path)
		if err != nil {
			return NewFailure("fs.open: cannot read %s: %v", ToString(a[0]), unwrapPathErr(err))
		}
		if fi, serr := f.Stat(); serr == nil && fi.IsDir() {
			f.Close()
			return NewFailure("fs.open: %s is a folder", ToString(a[0]))
		}
	case "write":
		f, err = os.CreateTemp(filepath.Dir(path), ".slopp-stream-*")
		if err != nil {
			return NewFailure("fs.open: cannot write %s: %v", ToString(a[0]), unwrapPathErr(err))
		}
		tmp = f.Name()
	case "append":
		f, err = os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return NewFailure("fs.open: cannot write %s: %v", ToString(a[0]), unwrapPathErr(err))
		}
	}
	st := &streamState{mode: mode, path: path, b: &fileBackend{mode: mode, f: f, tmp: tmp, path: path}}
	hs, fl := c.It.reserveStreams(st)
	if fl != nil {
		f.Close()
		if tmp != "" {
			os.Remove(tmp)
		}
		return NewFailure("fs.open: %s", fl.Msg)
	}
	return hs[0]
}

func streamUnregister(it *Interp, h *VHandle) {
	sh := it.shared
	sh.mu.Lock()
	delete(sh.streams, h)
	sh.mu.Unlock()
}

func streamRead(c *Ctx, a []Value) (Value, error) {
	h, st, fl := streamArg("stream.read", a[0])
	if fl != nil {
		return fl, nil
	}
	max := streamChunkDefault
	if len(a) == 2 {
		opts, fl := wantRec("@stream.read", a[1])
		if fl != nil {
			return fl, nil
		}
		var bad *VFailure
		opts.each(func(k string, v Value) {
			if bad != nil {
				return
			}
			if k != "max" {
				bad = NewFailure("stream.read: unknown option %s (use max)", k)
				return
			}
			n, fl := wantInt("@stream.read", v)
			if fl != nil || n <= 0 {
				bad = NewFailure("stream.read: max needs a whole number of 1 or more")
				return
			}
			if n > streamChunkMax {
				bad = NewFailure("stream.read: max is capped at %d MiB", streamChunkMax>>20)
				return
			}
			max = n
		})
		if bad != nil {
			return bad, nil
		}
	}
	h.Mu.Lock()
	defer h.Mu.Unlock()
	if st.mode != "read" {
		return NewFailure("stream.read needs a readable stream (this one is for %s)", map[string]string{"write": "writing", "append": "appending"}[st.mode]), nil
	}
	if st.closed {
		return NewFailure("stream.read: the stream is closed"), nil
	}
	if st.b.stickyEOF() && st.eofSeen {
		return NewBytes(nil), nil
	}
	buf := make([]byte, max)
	n, err := st.b.read(buf, h)
	if n > 0 {
		st.eofSeen = false
		chargeSize(c, n)
		return NewBytes(buf[:n]), nil
	}
	if err == nil || errors.Is(err, io.EOF) {
		st.eofSeen = true
		return NewBytes(nil), nil
	}
	switch st.b.(type) {
	case *fileBackend, *pipeBackend:
		return NewFailure("stream.read: %v", err), nil
	}
	return NewFailure("%s", err.Error()), nil
}
func streamWrite(c *Ctx, a []Value) (Value, error) {
	h, st, fl := streamArg("stream.write", a[0])
	if fl != nil {
		return fl, nil
	}
	data, fl := wantBytes("@stream.write", a[1])
	if fl != nil {
		return fl, nil
	}
	h.Mu.Lock()
	defer h.Mu.Unlock()
	if st.mode == "read" {
		return NewFailure("stream.write needs a writable stream (this one is for reading)"), nil
	}
	if st.closed {
		return NewFailure("stream.write: the stream is closed"), nil
	}
	if err := st.b.write(data.b, h); err != nil {
		return NewFailure("%s", err.Error()), nil
	}
	return VNil{}, nil
}
func streamClose(c *Ctx, a []Value) (Value, error) {
	h, st, fl := streamArg("stream.close", a[0])
	if fl != nil {
		return fl, nil
	}
	if fl := streamFinish(c, h, st, true); fl != nil {
		return fl, nil
	}
	return VNil{}, nil
}

func streamDiscard(c *Ctx, a []Value) (Value, error) {
	h, st, fl := streamArg("stream.discard", a[0])
	if fl != nil {
		return fl, nil
	}
	h.Mu.Lock()
	kind := st.b.kind()
	writePipe := kind == "pipe" && st.mode != "read" && !st.closed
	h.Mu.Unlock()
	if writePipe {
		return NewFailure("stream.discard: a pipe can't be discarded; @stream.close(s) sends EOF"), nil
	}
	if kind == "socket" {
		return NewFailure("stream.discard: discard is only for file write streams; use @stream.close"), nil
	}
	if fl := streamFinish(c, h, st, false); fl != nil {
		return fl, nil
	}
	return VNil{}, nil
}
func streamFinish(c *Ctx, h *VHandle, st *streamState, commit bool) *VFailure {
	h.Mu.Lock()
	if st.closed {
		h.Mu.Unlock()
		return nil
	}
	st.closed = true
	st.excused = true
	b := st.b
	h.Mu.Unlock()
	err := b.finish(commit)
	streamUnregister(c.It, h)
	if err != nil {
		return NewFailure("stream.close: %v", err)
	}
	return nil
}
func streamCopy(c *Ctx, a []Value) (Value, error) {
	sh, ss, fl := streamArg("stream.copy", a[0])
	if fl != nil {
		return fl, nil
	}
	dh, ds, fl := streamArg("stream.copy", a[1])
	if fl != nil {
		return fl, nil
	}
	if sh == dh {
		return NewFailure("stream.copy: source and destination are the same stream"), nil
	}
	length, hasLen := 0, false
	if len(a) == 3 {
		opts, fl := wantRec("@stream.copy", a[2])
		if fl != nil {
			return fl, nil
		}
		var bad *VFailure
		opts.each(func(k string, v Value) {
			if bad != nil {
				return
			}
			if k != "length" {
				bad = NewFailure("stream.copy: unknown option %s (use length)", k)
				return
			}
			n, fl := wantInt("@stream.copy", v)
			if fl != nil || n < 0 {
				bad = NewFailure("stream.copy: length needs a whole number of 0 or more")
				return
			}
			length, hasLen = n, true
		})
		if bad != nil {
			return bad, nil
		}
	}
	first, second := sh, dh
	if dh.N < sh.N {
		first, second = dh, sh
	}
	first.Mu.Lock()
	second.Mu.Lock()
	defer second.Mu.Unlock()
	defer first.Mu.Unlock()
	if ss.mode != "read" || ss.closed {
		return NewFailure("stream.copy needs an open readable stream as the source"), nil
	}
	if ds.mode == "read" || ds.closed {
		return NewFailure("stream.copy needs an open writable stream as the destination"), nil
	}
	buf := make([]byte, 32*1024)
	var n int64
	for {
		if hasLen && n >= int64(length) {
			break
		}
		want := len(buf)
		if hasLen && int64(length)-n < int64(want) {
			want = int(int64(length) - n)
		}
		if want == 0 {
			break
		}
		m, rerr := ss.b.read(buf[:want], sh)
		if m > 0 {
			if werr := ds.b.write(buf[:m], dh); werr != nil {
				return NewFailure("stream.copy: %s", werr.Error()), nil
			}
			n += int64(m)
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			return NewFailure("stream.copy: %s", rerr.Error()), nil
		}
		if m == 0 {
			break
		}
	}
	c.It.steps++
	return NewRecord([]string{"bytes"}, []Value{VNumber(float64(n))}), nil
}

var streamOps = map[string]handleOpDef{
	"stream.read":    {1, 2, streamRead},
	"stream.write":   {2, 2, streamWrite},
	"stream.close":   {1, 1, streamClose},
	"stream.discard": {1, 1, streamDiscard},
	"stream.copy":    {2, 3, streamCopy},
}

// finishStreams handles the end of a program run. The stream registry
// holds strong references to every open stream, so nothing can be
// collected unclosed behind the script's back: every stream still open at
// the end is closed here, a write stream's temp is discarded, and when
// success is true every unclosed write stream fails loudly.
func (it *Interp) finishStreams(success bool) error {
	sh := it.shared
	sh.mu.Lock()
	handles := make([]*VHandle, 0, len(sh.streams))
	for h := range sh.streams {
		handles = append(handles, h)
	}
	sh.mu.Unlock()
	var leaks []string
	for _, h := range handles {
		st, _ := h.State.(*streamState)
		if st == nil {
			continue
		}
		h.Mu.Lock()
		if st.ownedBy != "" {
			h.Mu.Unlock()
			continue
		}
		if st.closed {
			h.Mu.Unlock()
			sh.mu.Lock()
			delete(sh.streams, h)
			sh.mu.Unlock()
			continue
		}
		st.closed = true
		st.excused = true
		b := st.b
		path := ""
		if pw, ok := b.(interface{ pendingPath() string }); ok {
			path = pw.pendingPath()
		}
		h.Mu.Unlock()
		b.forceClose()
		if path != "" && success {
			leaks = append(leaks, path)
		}
		sh.mu.Lock()
		delete(sh.streams, h)
		sh.mu.Unlock()
	}
	if !success || len(leaks) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var uniq []string
	for _, p := range leaks {
		if !seen[p] {
			seen[p] = true
			uniq = append(uniq, p)
		}
	}
	sort.Strings(uniq)
	if len(uniq) == 1 {
		return fmt.Errorf("stream to %s was not closed; the file was not written (call @stream.close(s) to save it, or @stream.discard(s) to drop it)", uniq[0])
	}
	return fmt.Errorf("unclosed write streams (files not written): %s; call @stream.close(s) or @stream.discard(s)", strings.Join(uniq, ", "))
}
func (it *Interp) streamHostRelease(h *VHandle, commit bool) string {
	st, _ := h.State.(*streamState)
	if st == nil {
		return ""
	}
	h.Mu.Lock()
	if st.closed {
		h.Mu.Unlock()
		return ""
	}
	st.closed = true
	st.excused = true
	b := st.b
	h.Mu.Unlock()
	errText := ""
	if err := b.finish(commit); err != nil {
		errText = err.Error()
	}
	sh := it.shared
	sh.mu.Lock()
	delete(sh.streams, h)
	sh.mu.Unlock()
	return errText
}
func (it *Interp) newPipeStream(f *os.File) (*VHandle, *VFailure) {
	st := &streamState{mode: "read", path: "<pipe>", b: newPipeReadBackend(f)}
	hs, fl := it.reserveStreams(st)
	if fl != nil {
		return nil, NewFailure("proc.start: %s", fl.Msg)
	}
	return hs[0], nil
}
func (it *Interp) unregisterPipeStream(h *VHandle) {
	st, _ := h.State.(*streamState)
	if st != nil {
		h.Mu.Lock()
		if !st.closed {
			st.closed = true
			st.b.forceClose()
		}
		h.Mu.Unlock()
	}
	sh := it.shared
	sh.mu.Lock()
	delete(sh.streams, h)
	sh.mu.Unlock()
}
func (it *Interp) newPipeWriteStream(f *os.File) (*VHandle, *VFailure) {
	st := &streamState{mode: "write", path: "<pipe>", b: newPipeWriteBackend(f)}
	hs, fl := it.reserveStreams(st)
	if fl != nil {
		return nil, NewFailure("proc.start: %s", fl.Msg)
	}
	return hs[0], nil
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }
