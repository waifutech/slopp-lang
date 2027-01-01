//go:build unix

package slopp

import (
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const procSupported = true

// Processes. @proc.start (a capability, granted by shell: starting a
// program is what the shell grant means) returns a process handle
// (<proc n>); @proc.wait, @proc.kill, @proc.stdout and @proc.stderr are
// handle operations and need no grant.
//
// Streams for a process:
//   - stdout/stderr: nil = captured 1 MiB tail, a path = file (fs.save),
//     {pipe: true} = a live pipe (@proc.stdout(p) / @proc.stderr(p) give
//     its read stream; no tail), a stream handle = written directly
//     (ownership transfer; a write-mode stream commits at exit 0).
//   - stdin: text or bytes (a host writer), or a read stream handle passed
//     as its real fd from the current position (ownership transfer).
// File-backed streams are passed as fds to the child; no host copiers.
// Passing a handle transfers ownership forever.

const (
	procTailBytes   = 1 << 20
	procMaxAttached = 256
	procKillGrace   = 2 * time.Second
)

type tailBuf struct {
	mu      sync.Mutex
	buf     []byte
	clipped bool
}

func (t *tailBuf) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(p) >= procTailBytes {
		t.buf = append(t.buf[:0], p[len(p)-procTailBytes:]...)
		t.clipped = true
	} else {
		t.buf = append(t.buf, p...)
		if len(t.buf) > procTailBytes {
			t.buf = t.buf[len(t.buf)-procTailBytes:]
			t.clipped = true
		}
	}
	return len(p), nil
}

func (t *tailBuf) bytesSnapshot() ([]byte, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]byte(nil), t.buf...), t.clipped
}

func (t *tailBuf) markClipped() {
	t.mu.Lock()
	t.clipped = true
	t.mu.Unlock()
}

type procState struct {
	h        *VHandle
	pid      int
	pgid     int
	detached bool
	rawOut   bool
	outBuf   *tailBuf
	errBuf   *tailBuf
	done     chan struct{}

	pipeOut, pipeErr               *VHandle
	stdinPipe                      *VHandle
	inStream, outStream, errStream *VHandle

	// Guarded by h.Mu.
	exited       bool
	hasCode      bool
	code         int
	sig          string
	drainClip    bool
	hostErr      string
	hostReported bool
}

const (
	kindTail = iota
	kindFile
	kindPipe
	kindStream
)

type outSpec struct {
	kind int
	path string
	sh   *VHandle
	pipe *VHandle
}

type inKind int

const (
	inNone inKind = iota
	inText
	inStream
	inPipe
)

var (
	procLiveMu sync.Mutex
	procLive   int
)

func procSignalName(s syscall.Signal) string {
	switch s {
	case syscall.SIGTERM:
		return "TERM"
	case syscall.SIGKILL:
		return "KILL"
	case syscall.SIGINT:
		return "INT"
	case syscall.SIGHUP:
		return "HUP"
	case syscall.SIGQUIT:
		return "QUIT"
	case syscall.SIGPIPE:
		return "PIPE"
	case syscall.SIGABRT:
		return "ABRT"
	case syscall.SIGSEGV:
		return "SEGV"
	}
	return "SIG" + strconv.Itoa(int(s))
}

func signalGroup(pgid int, s syscall.Signal) error {
	if pgid <= 0 {
		return nil
	}
	err := syscall.Kill(-pgid, s)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}

func (it *Interp) registerProc(h *VHandle) {
	sh := it.shared
	sh.mu.Lock()
	sh.procs = append(sh.procs, h)
	sh.mu.Unlock()
}

// killAttachedProcs ends every still-running attached process: TERM, a
// fixed grace, then KILL. Detached processes are left alone.
func (it *Interp) killAttachedProcs() {
	sh := it.shared
	sh.mu.Lock()
	handles := append([]*VHandle(nil), sh.procs...)
	sh.mu.Unlock()
	var live []*procState
	for _, h := range handles {
		st := h.State.(*procState)
		if st.detached {
			continue
		}
		h.Mu.Lock()
		exited := st.exited
		h.Mu.Unlock()
		if !exited {
			live = append(live, st)
			_ = signalGroup(st.pgid, syscall.SIGTERM)
		}
	}
	if len(live) == 0 {
		return
	}
	deadline := time.Now().Add(procKillGrace)
	for time.Now().Before(deadline) {
		any := false
		for _, st := range live {
			st.h.Mu.Lock()
			if !st.exited {
				any = true
			}
			st.h.Mu.Unlock()
		}
		if !any {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	for _, st := range live {
		st.h.Mu.Lock()
		exited := st.exited
		st.h.Mu.Unlock()
		if !exited {
			_ = signalGroup(st.pgid, syscall.SIGKILL)
		}
	}
	for _, st := range live {
		select {
		case <-st.done:
		case <-time.After(2 * time.Second):
		}
	}
}

func procArg(op string, v Value) (*VHandle, *procState, *VFailure) {
	h, fl := wantHandle(op, "proc", "@proc.start", v)
	if fl != nil {
		return nil, nil, fl
	}
	st, _ := h.State.(*procState)
	return h, st, nil
}

func parseProcOut(name string, raw Value) (outSpec, *VFailure) {
	switch v := raw.(type) {
	case VNil:
		return outSpec{kind: kindTail}, nil
	case VString:
		return outSpec{kind: kindFile, path: string(v)}, nil
	case *VHandle:
		if v.Kind != "stream" {
			return outSpec{}, NewFailure("proc.start: %s must be a path, {pipe: true}, a stream handle or nil, got %s", name, article(raw))
		}
		return outSpec{kind: kindStream, sh: v}, nil
	case *VRecord:
		okPipe := false
		bad := false
		var fl *VFailure
		v.each(func(k string, val Value) {
			if fl != nil {
				return
			}
			if k != "pipe" {
				bad = true
				return
			}
			b, ok := val.(VBool)
			if !ok || !bool(b) {
				fl = NewFailure("proc.start: %s: the only record option is {pipe: true}", name)
				return
			}
			okPipe = true
		})
		if fl != nil {
			return outSpec{}, fl
		}
		if bad || !okPipe || v.Len() != 1 {
			return outSpec{}, NewFailure("proc.start: %s: the only record option is {pipe: true}", name)
		}
		return outSpec{kind: kindPipe}, nil
	}
	return outSpec{}, NewFailure("proc.start: %s must be a path, {pipe: true}, a stream handle or nil, got %s", name, article(raw))
}

func checkProcStream(role string, h *VHandle) (*streamState, *VFailure) {
	if h.Kind != "stream" {
		return nil, NewFailure("proc.start: %s needs a stream, got %s", role, article(h))
	}
	st, _ := h.State.(*streamState)
	if st == nil {
		return nil, NewFailure("proc.start: %s needs a stream", role)
	}
	h.Mu.Lock()
	defer h.Mu.Unlock()
	if st.ownedBy != "" {
		return nil, NewFailure("%s was given to %s", handleString(h), st.ownedBy)
	}
	if st.closed {
		return nil, NewFailure("%s is closed", handleString(h))
	}
	if st.b.fd() == nil {
		if st.b.kind() == "socket" {
			return nil, NewFailure("proc.start: socket streams can't be given to a process yet; use @stream.copy")
		}
		return nil, NewFailure("proc.start: %s streams can't be given to a process yet; use @stream.copy", st.b.kind())
	}
	if role == "stdin" {
		if st.mode != "read" {
			return nil, NewFailure("proc.start: stdin needs a readable stream (%s is for writing)", handleString(h))
		}
	} else if st.mode == "read" {
		return nil, NewFailure("proc.start: %s needs a writable stream (%s is for reading)", role, handleString(h))
	}
	return st, nil
}

// procStart is @proc.start(argv, {cwd, env, stdin, stdout, stderr, detached, raw}).
func (it *Interp) procStart(c *Ctx, a []Value) (Value, error) {
	if c.Env.rootInfo().caps["proc.start"] == nil || (c.Env.rootInfo().caps["shell"] == nil && c.Env.rootInfo().caps["exec"] == nil) {
		return NewFailure("proc.start needs the shell grant or an exec:<program> grant"), nil
	}
	list, ok := a[0].(*VList)
	if !ok {
		return needs("@proc.start", "an argv list", a[0]), nil
	}
	parts := list.Elems()
	if len(parts) == 0 {
		return NewFailure("proc.start: the argv list is empty"), nil
	}
	argv := make([]string, len(parts))
	for i, part := range parts {
		s, fl := wantStr("@proc.start", part)
		if fl != nil {
			return fl, nil
		}
		argv[i] = s
	}

	dir := ""
	var envRec *VRecord
	rawOut := false
	detached := false
	allowBothPipes := false
	inK := inNone
	var stdinData []byte
	var stdinStreamH *VHandle
	stdoutRaw, stderrRaw := Value(VNil{}), Value(VNil{})
	if len(a) == 2 {
		opts, fl := wantRec("@proc.start", a[1])
		if fl != nil {
			return fl, nil
		}
		var bad *VFailure
		opts.each(func(k string, v Value) {
			if bad != nil {
				return
			}
			switch k {
			case "cwd":
				if _, isNil := v.(VNil); isNil {
					return
				}
				s, ok := v.(VString)
				if !ok {
					bad = needs("@proc.start", "cwd as a folder path", v)
					return
				}
				dir = string(s)
			case "env":
				r, ok := v.(*VRecord)
				if !ok {
					bad = needs("@proc.start", "env as a record of text", v)
					return
				}
				envRec = r
			case "stdin":
				switch sv := v.(type) {
				case VNil:
					return
				case VString:
					stdinData = []byte(sv)
					inK = inText
				case VBytes:
					stdinData = sv.b
					inK = inText
				case *VHandle:
					if sv.Kind != "stream" {
						bad = NewFailure("proc.start: stdin needs text, bytes or a readable stream, got %s", article(v))
						return
					}
					stdinStreamH = sv
					inK = inStream
				case *VRecord:
					okPipe := false
					badRec := false
					sv.each(func(k string, val Value) {
						if k != "pipe" {
							badRec = true
							return
						}
						b, ok := val.(VBool)
						if !ok || !bool(b) {
							badRec = true
							return
						}
						okPipe = true
					})
					if badRec || !okPipe || sv.Len() != 1 {
						bad = NewFailure("proc.start: stdin: the only record option is {pipe: true}")
						return
					}
					inK = inPipe
				default:
					bad = NewFailure("proc.start: stdin needs text, bytes or a readable stream, got %s", article(v))
				}
			case "raw":
				b, ok := v.(VBool)
				if !ok {
					bad = needs("@proc.start", "raw as true or false", v)
					return
				}
				rawOut = bool(b)
			case "stdout":
				stdoutRaw = v
			case "stderr":
				stderrRaw = v
			case "detached":
				if _, isNil := v.(VNil); isNil {
					return
				}
				b, ok := v.(VBool)
				if !ok {
					bad = needs("@proc.start", "detached as true or false", v)
					return
				}
				detached = bool(b)
			case "allow_both_pipes":
				b, ok := v.(VBool)
				if !ok {
					bad = needs("@proc.start", "allow_both_pipes as true or false", v)
					return
				}
				allowBothPipes = bool(b)
			default:
				bad = NewFailure("proc.start: unknown option %s (use cwd, env, stdin, stdout, stderr, detached, raw and allow_both_pipes)", k)
			}
		})
		if bad != nil {
			return bad, nil
		}
	}

	outSpecS, fl := parseProcOut("stdout", stdoutRaw)
	if fl != nil {
		return fl, nil
	}
	errSpecS, fl := parseProcOut("stderr", stderrRaw)
	if fl != nil {
		return fl, nil
	}

	// Validate every stream handle and the detached rule before any side
	// effect (all-or-nothing: nothing spawns, no ownership moves).
	seen := map[*VHandle]string{}
	claim := func(role string, h *VHandle) *VFailure {
		if h == nil {
			return nil
		}
		if prev, ok := seen[h]; ok {
			return NewFailure("proc.start: the same stream can't be used twice (%s and %s)", prev, role)
		}
		seen[h] = role
		_, fl := checkProcStream(role, h)
		return fl
	}
	if inK == inStream {
		if fl := claim("stdin", stdinStreamH); fl != nil {
			return fl, nil
		}
	}
	if outSpecS.kind == kindStream {
		if fl := claim("stdout", outSpecS.sh); fl != nil {
			return fl, nil
		}
	}
	sameOutput := outSpecS.kind == kindStream && errSpecS.kind == kindStream && outSpecS.sh == errSpecS.sh
	if errSpecS.kind == kindStream {
		if sameOutput {
			// One writable handle for both streams is >> log 2>&1: allowed.
			if _, fl := checkProcStream("stderr", errSpecS.sh); fl != nil {
				return fl, nil
			}
		} else if fl := claim("stderr", errSpecS.sh); fl != nil {
			return fl, nil
		}
	}
	if outSpecS.kind == kindPipe && errSpecS.kind == kindPipe && !allowBothPipes {
		return NewFailure("proc.start: stdout and stderr are both piped, which can deadlock (a child blocked on a full unread pipe never exits); drain both in @parallel tasks and pass {allow_both_pipes: true} to opt in, or send one to a file path / merge with sh -c '... 2>&1'"), nil
	}
	if detached {
		badDetached := outSpecS.kind == kindPipe || errSpecS.kind == kindPipe || inK == inPipe
		if outSpecS.kind == kindStream {
			st, _ := checkProcStream("stdout", outSpecS.sh)
			if st != nil && st.mode == "write" {
				badDetached = true
			}
		}
		if errSpecS.kind == kindStream {
			st, _ := checkProcStream("stderr", errSpecS.sh)
			if st != nil && st.mode == "write" {
				badDetached = true
			}
		}
		if badDetached {
			return NewFailure("proc.start: a detached process can't use pipes or write-mode streams (append and read streams are fine)"), nil
		}
	}

	saveScopes := capScopes(c, "fs.save")
	var outFilePath, errFilePath string
	resolveOut := func(s outSpec) (string, *VFailure) {
		if len(saveScopes) == 0 {
			return "", NewFailure("proc.start: writing to %s needs an fs.save grant covering it", s.path)
		}
		p, fl := scopedPath("proc.start", saveScopes, VString(s.path), "")
		if fl != nil {
			return "", NewFailure("proc.start: writing to %s needs an fs.save grant covering it", s.path)
		}
		return p, nil
	}
	if outSpecS.kind == kindFile {
		p, fl := resolveOut(outSpecS)
		if fl != nil {
			return fl, nil
		}
		outFilePath = p
	}
	if errSpecS.kind == kindFile {
		p, fl := resolveOut(errSpecS)
		if fl != nil {
			return fl, nil
		}
		errFilePath = p
	}

	env := os.Environ()
	if envRec != nil {
		merged, bad := mergeChildEnv("@proc.start", env, envRec)
		if bad != nil {
			return bad, nil
		}
		env = merged
	}

	if !detached {
		procLiveMu.Lock()
		if procLive >= procMaxAttached {
			procLiveMu.Unlock()
			return NewFailure("proc.start: too many running processes (%d); wait for some to finish", procMaxAttached), nil
		}
		procLive++
		procLiveMu.Unlock()
	}
	dropLive := func() {
		if !detached {
			procLiveMu.Lock()
			procLive--
			procLiveMu.Unlock()
		}
	}

	var closeOnFail []*os.File
	var dropHandles []*VHandle
	failStart := func(msg string, args ...interface{}) (Value, error) {
		for _, f := range closeOnFail {
			if f != nil {
				f.Close()
			}
		}
		for _, h := range dropHandles {
			it.unregisterPipeStream(h)
		}
		dropLive()
		return NewFailure("proc.start: "+msg, args...), nil
	}

	var outFile, errFile *os.File
	var err error
	if outSpecS.kind == kindFile {
		outFile, err = os.OpenFile(outFilePath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			return failStart("%v", unwrapPathErr(err))
		}
		closeOnFail = append(closeOnFail, outFile)
	}
	if errSpecS.kind == kindFile {
		if outSpecS.kind == kindFile && errFilePath == outFilePath {
			errFile = outFile
		} else {
			errFile, err = os.OpenFile(errFilePath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
			if err != nil {
				return failStart("%v", unwrapPathErr(err))
			}
			closeOnFail = append(closeOnFail, errFile)
		}
	}

	if !fullShellAllowed(c.Env) && !execProgramAllowed(c.Env, argv[0], dir) {
		return NewFailure("proc.start: %s is not granted; run with --caps=exec:%s (or shell)", argv[0], argv[0]), nil
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = env

	var stdinW *os.File
	var stdinR *os.File
	var stdinWriterDone chan string
	var stdinPipeH *VHandle
	if inK == inText {
		r, w, perr := os.Pipe()
		if perr != nil {
			return failStart("%v", perr)
		}
		stdinR, stdinW = r, w
		cmd.Stdin = r
		closeOnFail = append(closeOnFail, r, w)
	} else if inK == inPipe {
		r, w, perr := os.Pipe()
		if perr != nil {
			return failStart("%v", perr)
		}
		ph, fl := it.newPipeWriteStream(w)
		if fl != nil {
			r.Close()
			w.Close()
			return failStart("%s", fl.Msg)
		}
		stdinPipeH = ph
		dropHandles = append(dropHandles, ph)
		stdinR = r
		cmd.Stdin = r
		closeOnFail = append(closeOnFail, r)
	} else if inK == inStream {
		inState, _ := checkProcStream("stdin", stdinStreamH)
		inState.h.Mu.Lock()
		cmd.Stdin = inState.b.fd()
		inState.h.Mu.Unlock()
	}

	var tailOutW, tailErrW, tailOutR, tailErrR *os.File
	var pipeOutW, pipeErrW *os.File
	captureOut := outSpecS.kind == kindTail && !detached
	captureErr := errSpecS.kind == kindTail && !detached
	if captureOut {
		r, w, perr := os.Pipe()
		if perr != nil {
			return failStart("%v", perr)
		}
		tailOutR, tailOutW = r, w
		cmd.Stdout = w
		closeOnFail = append(closeOnFail, r, w)
	} else if outSpecS.kind == kindFile {
		cmd.Stdout = outFile
	} else if outSpecS.kind == kindPipe {
		r, w, perr := os.Pipe()
		if perr != nil {
			return failStart("%v", perr)
		}
		ph, fl := it.newPipeStream(r)
		if fl != nil {
			r.Close()
			w.Close()
			return failStart("%s", fl.Msg)
		}
		outSpecS.pipe = ph
		dropHandles = append(dropHandles, ph)
		pipeOutW = w
		cmd.Stdout = w
		closeOnFail = append(closeOnFail, w)
	} else if outSpecS.kind == kindStream {
		oState, _ := checkProcStream("stdout", outSpecS.sh)
		oState.h.Mu.Lock()
		cmd.Stdout = oState.b.fd()
		oState.h.Mu.Unlock()
	}

	if captureErr {
		r, w, perr := os.Pipe()
		if perr != nil {
			return failStart("%v", perr)
		}
		tailErrR, tailErrW = r, w
		cmd.Stderr = w
		closeOnFail = append(closeOnFail, r, w)
	} else if errSpecS.kind == kindFile {
		cmd.Stderr = errFile
	} else if errSpecS.kind == kindPipe {
		r, w, perr := os.Pipe()
		if perr != nil {
			return failStart("%v", perr)
		}
		ph, fl := it.newPipeStream(r)
		if fl != nil {
			r.Close()
			w.Close()
			return failStart("%s", fl.Msg)
		}
		errSpecS.pipe = ph
		dropHandles = append(dropHandles, ph)
		pipeErrW = w
		cmd.Stderr = w
		closeOnFail = append(closeOnFail, w)
	} else if errSpecS.kind == kindStream {
		eState, _ := checkProcStream("stderr", errSpecS.sh)
		eState.h.Mu.Lock()
		cmd.Stderr = eState.b.fd()
		eState.h.Mu.Unlock()
	}

	if detached {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	} else {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	}

	if startErr := cmd.Start(); startErr != nil {
		return failStart("%v", unwrapPathErr(startErr))
	}

	// The child has its own copies now; close the parent's ends.
	closeP := func(f *os.File) {
		if f != nil {
			f.Close()
		}
	}
	closeP(tailOutW)
	closeP(tailErrW)
	closeP(pipeOutW)
	closeP(pipeErrW)
	closeP(stdinR)
	if outFile != nil {
		outFile.Close()
	}
	if errFile != nil && errFile != outFile {
		errFile.Close()
	}
	if stdinW != nil {
		stdinWriterDone = make(chan string, 1)
		go func(data []byte, w *os.File) {
			errText := ""
			_, werr := w.Write(data)
			if werr != nil && !errors.Is(werr, syscall.EPIPE) {
				errText = fmt.Sprintf("%v", unwrapPathErr(werr))
			}
			w.Close()
			stdinWriterDone <- errText
		}(stdinData, stdinW)
	}

	st := &procState{
		pid: cmd.Process.Pid, pgid: cmd.Process.Pid, detached: detached,
		done:      make(chan struct{}),
		rawOut:    rawOut,
		pipeOut:   outSpecS.pipe,
		pipeErr:   errSpecS.pipe,
		stdinPipe: stdinPipeH,
		inStream:  stdinStreamH,
		outStream: outSpecS.sh,
		errStream: errSpecS.sh,
	}
	if captureOut {
		st.outBuf = &tailBuf{}
	}
	if captureErr {
		st.errBuf = &tailBuf{}
	}
	h := it.newHandle("proc", st)
	st.h = h

	// Ownership moves now that the child is running.
	owner := fmt.Sprintf("<proc %d>", h.N)
	for _, sh := range []*VHandle{stdinStreamH, outSpecS.sh, errSpecS.sh} {
		if sh == nil {
			continue
		}
		sst := sh.State.(*streamState)
		sh.Mu.Lock()
		sst.ownedBy = owner
		sh.Mu.Unlock()
	}
	if !detached {
		it.registerProc(h)
	}

	capture := func(r *os.File, buf *tailBuf, done chan struct{}) {
		b := make([]byte, 32*1024)
		for {
			n, rerr := r.Read(b)
			if n > 0 {
				_, _ = buf.Write(b[:n])
			}
			if rerr != nil {
				break
			}
		}
		close(done)
	}
	var outDone, errDone chan struct{}
	if captureOut {
		outDone = make(chan struct{})
		go capture(tailOutR, st.outBuf, outDone)
	}
	if captureErr {
		errDone = make(chan struct{})
		go capture(tailErrR, st.errBuf, errDone)
	}

	go func() {
		_ = cmd.Wait()
		waitDrain := func(ch chan struct{}) bool {
			if ch == nil {
				return true
			}
			select {
			case <-ch:
				return true
			case <-time.After(procKillGrace):
				return false
			}
		}
		okOut := waitDrain(outDone)
		okErr := waitDrain(errDone)
		if !okOut && tailOutR != nil {
			tailOutR.Close()
		}
		if !okErr && tailErrR != nil {
			tailErrR.Close()
		}
		if !okOut && st.outBuf != nil {
			st.outBuf.markClipped()
		}
		if !okErr && st.errBuf != nil {
			st.errBuf.markClipped()
		}
		hostErr := ""
		if stdinWriterDone != nil {
			select {
			case e := <-stdinWriterDone:
				if e != "" {
					hostErr = fmt.Sprintf("<proc %d>: writing stdin failed: %s", h.N, e)
				}
			case <-time.After(procKillGrace):
				hostErr = fmt.Sprintf("<proc %d>: writing stdin failed: did not finish", h.N)
			}
		}
		hasCode := false
		code := 0
		sig := ""
		if cmd.ProcessState != nil {
			if ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
				sig = procSignalName(ws.Signal())
			} else {
				code = cmd.ProcessState.ExitCode()
				hasCode = true
			}
		}
		exitZero := hasCode && code == 0 && sig == ""
		if stdinStreamH != nil {
			_ = it.streamHostRelease(stdinStreamH, false)
		}
		for _, sh := range []*VHandle{outSpecS.sh, errSpecS.sh} {
			if sh == nil {
				continue
			}
			if e := it.streamHostRelease(sh, exitZero && hostErr == ""); e != "" && hostErr == "" {
				hostErr = fmt.Sprintf("<proc %d>: committing %s failed: %s", h.N, handleString(sh), e)
			}
		}
		h.Mu.Lock()
		st.exited = true
		st.hasCode = hasCode
		st.code = code
		st.sig = sig
		st.hostErr = hostErr
		if !okOut || !okErr {
			st.drainClip = true
		}
		h.Mu.Unlock()
		if !detached {
			procLiveMu.Lock()
			procLive--
			procLiveMu.Unlock()
		}
		close(st.done)
	}()
	return h, nil
}

func procRecord(h *VHandle, st *procState) Value {
	h.Mu.Lock()
	running := !st.exited
	var code Value = VNil{}
	var sig Value = VNil{}
	if !running {
		if st.hasCode {
			code = VNumber(float64(st.code))
		}
		if st.sig != "" {
			sig = VString(st.sig)
		}
	}
	drainClip := st.drainClip
	hostErr := st.hostErr
	h.Mu.Unlock()
	var stdout Value = VNil{}
	var stderr Value = VNil{}
	clipped := drainClip
	if st.outBuf != nil {
		bb, c := st.outBuf.bytesSnapshot()
		if st.rawOut {
			stdout = NewBytes(bb)
		} else {
			stdout = VString(lossyUTF8(bb))
		}
		clipped = clipped || c
	}
	if st.errBuf != nil {
		bb, c := st.errBuf.bytesSnapshot()
		if st.rawOut {
			stderr = NewBytes(bb)
		} else {
			stderr = VString(lossyUTF8(bb))
		}
		clipped = clipped || c
	}
	_ = hostErr
	return NewRecord([]string{"running", "code", "signal", "pid", "stdout", "stderr", "clipped"},
		[]Value{VBool(running), code, sig, VNumber(float64(st.pid)), stdout, stderr, VBool(clipped)})
}

func pipeNotEOF(h *VHandle, label string) *VFailure {
	if h == nil {
		return nil
	}
	st, _ := h.State.(*streamState)
	if st == nil {
		return nil
	}
	h.Mu.Lock()
	blocking := st.ownedBy == "" && !st.closed && !st.eofSeen
	h.Mu.Unlock()
	if !blocking {
		return nil
	}
	return NewFailure("proc.wait: %s is still piped; read it to EOF first (or give wait a timeout, or read pipes in @parallel tasks) — a child blocked on a full unread pipe never exits", label)
}

// stdinPipeBlocking is the untimed-wait rule for a live stdin pipe: the
// child waits for EOF, so wait fails until the script closes the pipe.
func stdinPipeBlocking(h *VHandle) *VFailure {
	if h == nil {
		return nil
	}
	st, _ := h.State.(*streamState)
	if st == nil {
		return nil
	}
	h.Mu.Lock()
	blocking := st.ownedBy == "" && !st.closed
	h.Mu.Unlock()
	if !blocking {
		return nil
	}
	return NewFailure("proc.wait: stdin is still piped; close it first (or give wait a timeout, or write from @parallel tasks) — the child waits for EOF")
}

// procWait is @proc.wait(p, {timeout}).
func procWait(c *Ctx, a []Value) (Value, error) {
	h, st, fl := procArg("proc.wait", a[0])
	if fl != nil {
		return fl, nil
	}
	hasTimeout := false
	timeout := 0.0
	if len(a) == 2 {
		opts, fl := wantRec("@proc.wait", a[1])
		if fl != nil {
			return fl, nil
		}
		var bad *VFailure
		opts.each(func(k string, v Value) {
			if bad != nil {
				return
			}
			if k != "timeout" {
				bad = NewFailure("proc.wait: unknown option %s (use timeout)", k)
				return
			}
			n, ok := asFloat(v)
			if !ok || math.IsNaN(float64(n)) || math.IsInf(float64(n), 0) || float64(n) < 0 {
				bad = NewFailure("proc.wait: timeout needs a number of seconds (0 or more)")
				return
			}
			hasTimeout = true
			timeout = float64(n)
		})
		if bad != nil {
			return bad, nil
		}
	}
	// The rule is deterministic: an untimed wait fails whenever one of the
	// process pipes is still open and not at EOF, whether or not the
	// process has exited.
	if !hasTimeout {
		h.Mu.Lock()
		po, pe, pi := st.pipeOut, st.pipeErr, st.stdinPipe
		h.Mu.Unlock()
		if fl := pipeNotEOF(po, "stdout"); fl != nil {
			return fl, nil
		}
		if fl := pipeNotEOF(pe, "stderr"); fl != nil {
			return fl, nil
		}
		if fl := stdinPipeBlocking(pi); fl != nil {
			return fl, nil
		}
		select {
		case <-st.done:
		case <-c.It.taskCtx().Done():
			return nil, &cancelError{}
		}
		return procResult(h, st), nil
	}
	if timeout == 0 {
		return procResult(h, st), nil
	}
	timer := time.NewTimer(time.Duration(timeout * float64(time.Second)))
	defer timer.Stop()
	select {
	case <-st.done:
	case <-timer.C:
	case <-c.It.taskCtx().Done():
		return nil, &cancelError{}
	}
	return procResult(h, st), nil
}

// procResult returns the wait record, or the recorded host-side failure
// (a failed write-stream commit or stdin write) as a failure value.
func procResult(h *VHandle, st *procState) Value {
	h.Mu.Lock()
	errText := ""
	if st.exited && st.hostErr != "" {
		errText = st.hostErr
		st.hostReported = true
	}
	h.Mu.Unlock()
	if errText != "" {
		return NewFailure("%s", errText)
	}
	return procRecord(h, st)
}

// procErrors reports host-side failures of processes the script never
// waited on (a failed commit must not pass silently at a clean exit).
func (it *Interp) procErrors() error {
	sh := it.shared
	sh.mu.Lock()
	handles := append([]*VHandle(nil), sh.procs...)
	sh.mu.Unlock()
	var msgs []string
	for _, h := range handles {
		st, _ := h.State.(*procState)
		if st == nil {
			continue
		}
		h.Mu.Lock()
		if st.exited && st.hostErr != "" && !st.hostReported {
			msgs = append(msgs, st.hostErr)
		}
		h.Mu.Unlock()
	}
	if len(msgs) == 0 {
		return nil
	}
	return errors.New(strings.Join(msgs, "; "))
}

// procKill is @proc.kill(p, {signal}).
func procKill(c *Ctx, a []Value) (Value, error) {
	h, st, fl := procArg("proc.kill", a[0])
	if fl != nil {
		return fl, nil
	}
	sig := syscall.SIGTERM
	if len(a) == 2 {
		opts, fl := wantRec("@proc.kill", a[1])
		if fl != nil {
			return fl, nil
		}
		var bad *VFailure
		opts.each(func(k string, v Value) {
			if bad != nil {
				return
			}
			if k != "signal" {
				bad = NewFailure("proc.kill: unknown option %s (use signal)", k)
				return
			}
			s, ok := v.(VString)
			if !ok {
				bad = needs("@proc.kill", "signal as text", v)
				return
			}
			switch string(s) {
			case "TERM":
				sig = syscall.SIGTERM
			case "KILL":
				sig = syscall.SIGKILL
			case "INT":
				sig = syscall.SIGINT
			case "HUP":
				sig = syscall.SIGHUP
			default:
				bad = NewFailure("proc.kill: unknown signal %q (use TERM, KILL, INT or HUP)", string(s))
			}
		})
		if bad != nil {
			return bad, nil
		}
	}
	h.Mu.Lock()
	if st.exited {
		h.Mu.Unlock()
		return VNil{}, nil
	}
	err := signalGroup(st.pgid, sig)
	h.Mu.Unlock()
	if err != nil {
		return NewFailure("proc.kill: %v", err), nil
	}
	return VNil{}, nil
}

func procPipeGet(op, label string, a []Value) Value {
	h, st, fl := procArg(op, a[0])
	if fl != nil {
		return fl
	}
	h.Mu.Lock()
	defer h.Mu.Unlock()
	ph := st.pipeOut
	if label == "stderr" {
		ph = st.pipeErr
	} else if label == "stdin" {
		ph = st.stdinPipe
	}
	if ph == nil {
		return NewFailure("%s: %s was not piped at start", op, label)
	}
	return ph
}

var procOps = map[string]handleOpDef{
	"proc.wait":   {1, 2, procWait},
	"proc.kill":   {1, 2, procKill},
	"proc.stdout": {1, 1, func(c *Ctx, a []Value) (Value, error) { return procPipeGet("proc.stdout", "stdout", a), nil }},
	"proc.stderr": {1, 1, func(c *Ctx, a []Value) (Value, error) { return procPipeGet("proc.stderr", "stderr", a), nil }},
	"proc.stdin":  {1, 1, func(c *Ctx, a []Value) (Value, error) { return procPipeGet("proc.stdin", "stdin", a), nil }},
}
