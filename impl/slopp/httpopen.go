package slopp

import (
	"context"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// Streaming HTTP: @http.open returns {status, headers, body} with the body
// as a readable stream handle (kind stream, pipe-like: no temp, no tail,
// EOF permanent), and request bodies may be readable stream handles (from
// @fs.open or a process pipe). The response body stream owns the client
// connection: close or discard before EOF closes the connection.

type httpBodyState struct {
	body      io.ReadCloser
	cancel    context.CancelFunc
	stall     time.Duration
	n         int64
	total     int64 // Content-Length, or -1 when unknown (chunked)
	done      bool
	stalled   atomic.Bool
	pending   error
	closeOnce bool
}

func (b *httpBodyState) closeNow() {
	if b.closeOnce {
		return
	}
	b.closeOnce = true
	if b.body != nil {
		b.body.Close()
		b.body = nil
	}
	if b.cancel != nil {
		b.cancel()
		b.cancel = nil
	}
}

// parseReqHeaders parses a headers record: text values, case-insensitive
// names; two keys differing only in case are a failure.
func parseReqHeaders(cname string, v Value) (http.Header, *VFailure) {
	if _, isNil := v.(VNil); isNil {
		return http.Header{}, nil
	}
	r, ok := v.(*VRecord)
	if !ok {
		return nil, needs(cname, "headers as a record of text", v)
	}
	h := http.Header{}
	var bad *VFailure
	seen := map[string]string{}
	r.each(func(k string, hv Value) {
		if bad != nil {
			return
		}
		s, ok := hv.(VString)
		if !ok {
			bad = needs(cname, "header "+k+" as text", hv)
			return
		}
		lk := strings.ToLower(k)
		if prev, dup := seen[lk]; dup {
			bad = NewFailure("%s: duplicate header %s (%s and %s)", cname, lk, prev, k)
			return
		}
		seen[lk] = k
		h.Set(k, string(s))
	})
	if bad != nil {
		return nil, bad
	}
	return h, nil
}

// responseHeadersRecord turns response headers into a record: lowercase
// keys, repeated values joined with ", " except set-cookie, joined with
// "\n" (cookie dates contain commas).
func responseHeadersRecord(h http.Header) *VRecord {
	var keys []string
	for k := range h {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	rec := &VRecord{}
	for _, k := range keys {
		lk := strings.ToLower(k)
		sep := ", "
		if lk == "set-cookie" {
			sep = "\n"
		}
		rec = rec.Set(lk, VString(strings.Join(h[k], sep)))
	}
	return rec
}

// checkBodyStream validates a readable stream handle passed as an HTTP
// request body. A write stream is refused before any network activity.
func checkBodyStream(cname string, v Value) (*VHandle, *VFailure) {
	h, ok := v.(*VHandle)
	if !ok {
		return nil, nil
	}
	if h.Kind != "stream" {
		return nil, NewFailure("%s: body must be text, bytes or a readable stream, got %s", cname, article(v))
	}
	st, _ := h.State.(*streamState)
	if st == nil {
		return nil, NewFailure("%s: body must be a readable stream", cname)
	}
	h.Mu.Lock()
	defer h.Mu.Unlock()
	if st.ownedBy != "" {
		return nil, NewFailure("%s was given to %s", handleString(h), st.ownedBy)
	}
	if st.closed {
		return nil, NewFailure("%s is closed", handleString(h))
	}
	if st.mode != "read" {
		return nil, NewFailure("%s: body must be a readable stream; %s is a write stream", cname, handleString(h))
	}
	return h, nil
}

// streamSource returns the reading fd, whether its length is unknown (a
// pipe), and the known remaining length of a stream used as a request body.
func streamSource(h *VHandle) (io.Reader, int64, bool, *VFailure) {
	st, _ := h.State.(*streamState)
	if st == nil {
		return nil, 0, true, NewFailure("body stream is gone")
	}
	h.Mu.Lock()
	defer h.Mu.Unlock()
	if st.ownedBy != "" {
		return nil, 0, true, NewFailure("%s was given to %s", handleString(h), st.ownedBy)
	}
	if st.closed {
		return nil, 0, true, NewFailure("%s is closed", handleString(h))
	}
	r, length, unk, ferr := st.b.source(h)
	if ferr != nil {
		return nil, 0, true, ferr
	}
	if !unk || r == nil {
		if r == nil {
			return nil, 0, true, NewFailure("%s cannot be read as a request body", handleString(h))
		}
	}
	if length < 0 {
		return r, 0, true, nil
	}
	return r, length, unk, nil
}

// nopReadCloser keeps the transport from closing the file behind the
// stream state; the host releases the stream when the request ends.
type nopReadCloser struct{ r io.Reader }

func (n *nopReadCloser) Read(p []byte) (int, error) { return n.r.Read(p) }
func (n *nopReadCloser) Close() error               { return nil }

type progressBody struct {
	r     io.Reader
	reset func()
}

func (p *progressBody) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if n > 0 {
		p.reset()
	}
	return n, err
}
func (p *progressBody) Close() error { return nil }

// multipartBody builds a streaming multipart/form-data body with a known
// Content-Length (files are streamed from disk, not loaded into memory).
func buildMultipartStreaming(cname string, form, files *VRecord, loadScopes []string) (io.Reader, int64, string, func(), *VFailure) {
	type filePart struct {
		field string
		name  string
		path  string
		size  int64
		f     *os.File
	}
	var keys, vals []string
	if form != nil {
		form.each(func(k string, v Value) { keys = append(keys, k); vals = append(vals, string(v.(VString))) })
	}
	var fkeys, fpaths []string
	if files != nil {
		files.each(func(k string, v Value) { fkeys = append(fkeys, k); fpaths = append(fpaths, string(v.(VString))) })
		order := make([]int, len(fkeys))
		for i := range order {
			order[i] = i
		}
		sort.SliceStable(order, func(i, j int) bool { return fkeys[order[i]] < fkeys[order[j]] })
		var nk, np []string
		for _, idx := range order {
			nk = append(nk, fkeys[idx])
			np = append(np, fpaths[idx])
		}
		fkeys, fpaths = nk, np
	}
	var parts []filePart
	cleanupFiles := func() {
		for _, p := range parts {
			if p.f != nil {
				p.f.Close()
				p.f = nil
			}
		}
	}
	for i, fk := range fkeys {
		src, fl := scopedPath("fs.load", loadScopes, VString(fpaths[i]), "")
		if fl != nil {
			cleanupFiles()
			return nil, 0, "", func() {}, NewFailure("%s: files[%s]: %s (uploading a file needs fs.load on it)", cname, fk, fl.Msg)
		}
		f, err := os.Open(src)
		if err != nil {
			cleanupFiles()
			return nil, 0, "", func() {}, NewFailure("%s: files[%s]: cannot read %s: %v", cname, fk, fpaths[i], unwrapPathErr(err))
		}
		fi, err := f.Stat()
		if err != nil {
			f.Close()
			cleanupFiles()
			return nil, 0, "", func() {}, NewFailure("%s: files[%s]: cannot read %s: %v", cname, fk, fpaths[i], unwrapPathErr(err))
		}
		parts = append(parts, filePart{field: fk, name: filepath.Base(src), path: fpaths[i], size: fi.Size(), f: f})
	}
	// Measure framing with a counting writer, then stream with the same boundary.
	type countWriter struct{ n int64 }
	cw := &struct{ n int64 }{}
	mw := multipart.NewWriter(countSink{cw})
	boundary := mw.Boundary()
	for i := range keys {
		if err := mw.WriteField(keys[i], vals[i]); err != nil {
			cleanupFiles()
			return nil, 0, "", func() {}, NewFailure("%s: %v", cname, err)
		}
	}
	for _, p := range parts {
		if _, err := mw.CreateFormFile(p.field, p.name); err != nil {
			cleanupFiles()
			return nil, 0, "", func() {}, NewFailure("%s: %v", cname, err)
		}
		cw.n += p.size
	}
	mw.Close() // adds the closing boundary to cw.n
	total := cw.n
	ct := mw.FormDataContentType()

	pr, pw := io.Pipe()
	go func() {
		mw2 := multipart.NewWriter(pw)
		_ = mw2.SetBoundary(boundary)
		var werr error
		for i := range keys {
			if werr = mw2.WriteField(keys[i], vals[i]); werr != nil {
				break
			}
		}
		for i := range parts {
			if werr != nil {
				break
			}
			var part io.Writer
			if part, werr = mw2.CreateFormFile(parts[i].field, parts[i].name); werr != nil {
				break
			}
			if parts[i].f != nil {
				if _, werr = io.Copy(part, parts[i].f); werr != nil {
					break
				}
				parts[i].f.Close()
				parts[i].f = nil
			}
		}
		if werr == nil {
			werr = mw2.Close()
		}
		for _, p := range parts {
			if p.f != nil {
				p.f.Close()
				p.f = nil
			}
		}
		pw.CloseWithError(werr)
	}()
	cleanup := func() {
		pr.Close()
		cleanupFiles()
	}
	return pr, total, ct, cleanup, nil
}

type countSink struct{ cw *struct{ n int64 } }

func (s countSink) Write(p []byte) (int, error) {
	s.cw.n += int64(len(p))
	return len(p), nil
}

// httpOpen is @http.open(method, url, {headers, body, stall}) ->
// {status, headers, body: <stream>}.
func (it *Interp) httpOpen(c *Ctx, scopes []string, a []Value, cname string) Value {
	name := strings.TrimPrefix(cname, "@")
	method, fl := wantStr(cname, a[0])
	if fl != nil {
		return fl
	}
	method = strings.ToUpper(strings.TrimSpace(method))
	if method == "" || strings.ContainsAny(method, " \t/:") {
		return NewFailure("%s: %q is not an HTTP method", name, method)
	}
	raw, fl := wantStr(cname, a[1])
	if fl != nil {
		return fl
	}
	header := http.Header{}
	var bodyReader io.Reader
	var bodyStreamH *VHandle
	bodyIsBytes := false
	hasBody := false
	multipartLen := int64(-1)
	multipartCT := ""
	bodyCleanup := func() {}
	defer func() { bodyCleanup() }()
	stall := 60 * time.Second
	if len(a) == 3 {
		opts, fl := wantRec(cname, a[2])
		if fl != nil {
			return fl
		}
		var bad *VFailure
		opts.each(func(k string, v Value) {
			if bad != nil {
				return
			}
			switch k {
			case "headers":
				h, fl := parseReqHeaders(cname, v)
				if fl != nil {
					bad = fl
					return
				}
				header = h
			case "body":
				if _, isNil := v.(VNil); isNil {
					return
				}
				if hv, ok := v.(*VHandle); ok {
					sh, fl := checkBodyStream(cname, hv)
					if fl != nil {
						bad = fl
						return
					}
					bodyStreamH = sh
					hasBody = true
					return
				}
				data, fl := textOrBytes(cname, v)
				if fl != nil {
					bad = needs(cname, "a text, bytes or read-stream body (use @json.encode for records)", v)
					return
				}
				bodyReader = strings.NewReader(string(data))
				_, bodyIsBytes = v.(VBytes)
				hasBody = true
			case "stall":
				secs, ok := asFloat(v)
				if !ok || !(secs > 0) || math.IsInf(float64(secs), 0) || math.IsNaN(float64(secs)) {
					bad = NewFailure("%s: stall needs a positive number of seconds", name)
					return
				}
				stall = time.Duration(float64(secs) * float64(time.Second))
			default:
				bad = NewFailure("%s: unknown option %s (use headers, body and stall)", name, k)
			}
		})
		if bad != nil {
			return bad
		}
	}
	_ = multipartLen
	_ = multipartCT
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return NewFailure("%s: %q is not an http(s) URL", name, redactURLText(raw))
	}
	if !hostAllowed(u, scopes) {
		return NewFailure("%s: %s is not an allowed host", name, u.Host)
	}
	// Explicit content-length from the script (honoured; the transport
	// checks the body delivers exactly that many bytes).
	explicitCL := int64(-1)
	if cl := header.Get("Content-Length"); cl != "" {
		n, perr := strconv.ParseInt(strings.TrimSpace(cl), 10, 64)
		if perr != nil || n < 0 {
			return NewFailure("%s: content-length must be a whole number of bytes", name)
		}
		explicitCL = n
		header.Del("Content-Length")
	}
	ctx0, cancel := context.WithCancel(c.It.taskCtx())
	ctx := withHTTPScopes(ctx0, scopes)
	var stalled atomic.Bool
	var stallTimer *time.Timer
	timerStop := func() {
		if stallTimer != nil {
			stallTimer.Stop()
		}
	}
	// Build the request body manually so an explicit content-length and a
	// stream source (file size or chunked pipe) are both honoured.
	req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
	if err != nil {
		cancel()
		return NewFailure("%s: %v", name, err)
	}
	req.Header = header
	setDefaultCT := func(def string) {
		if req.Header.Get("Content-Type") == "" {
			req.Header.Set("Content-Type", def)
		}
	}
	contentLength := int64(0)
	switch {
	case bodyStreamH != nil:
		src, rem, unknown, fl := streamSource(bodyStreamH)
		if fl != nil {
			cancel()
			return fl
		}
		if explicitCL >= 0 && !unknown && explicitCL != rem {
			cancel()
			return NewFailure("%s: content-length %d does not match the body stream's %d bytes", name, explicitCL, rem)
		}
		req.Body = &nopReadCloser{r: src}
		if unknown {
			contentLength = 0 // unknown: Go sends chunked
		} else {
			contentLength = rem
		}
		setDefaultCT("application/octet-stream")
		hasBody = true
	case hasBody && bodyReader != nil:
		req.Body = &nopReadCloser{r: bodyReader}
		if b, ok := bodyReader.(*strings.Reader); ok {
			contentLength = int64(b.Len())
		} else {
			contentLength = 0
		}
		if bodyIsBytes {
			setDefaultCT("application/octet-stream")
		} else {
			setDefaultCT("text/plain; charset=utf-8")
		}
	case hasBody:
		contentLength = 0
	}
	if explicitCL >= 0 {
		contentLength = explicitCL
	}
	if hasBody {
		req.ContentLength = contentLength
		req.GetBody = nil
		// Progress in the request body counts as progress against a
		// header stall.
		if req.Body != nil {
			req.Body = &progressBody{r: req.Body, reset: func() {
				if stallTimer != nil {
					stallTimer.Reset(stall)
				}
			}}
		}
	}
	streamBody := bodyStreamH != nil
	if streamBody {
		bodyStreamH.Mu.Lock()
		if sst, ok := bodyStreamH.State.(*streamState); ok {
			sst.ownedBy = "@" + name
		}
		bodyStreamH.Mu.Unlock()
		defer func() { c.It.streamHostRelease(bodyStreamH, false) }()
	}
	client := c.It.httpClientOpts(scopes, true)
	if streamBody {
		base := client.CheckRedirect
		client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			if err := base(req, via); err != nil {
				return err
			}
			if req.Response != nil && (req.Response.StatusCode == http.StatusTemporaryRedirect || req.Response.StatusCode == http.StatusPermanentRedirect) {
				return http.ErrUseLastResponse
			}
			return nil
		}
	}
	stallTimer = time.AfterFunc(stall, func() {
		stalled.Store(true)
		cancel()
	})
	resp, err := client.Do(req)
	timerStop()
	if err != nil {
		cancel()
		if stalled.Load() {
			return NewFailure("%s: stalled: no progress for %ss waiting for response headers", name, formatNumber(stall.Seconds()))
		}
		return NewFailure("%s: %s", name, redactURLInMessage(err.Error(), raw))
	}
	headers := responseHeadersRecord(resp.Header)
	bs := &httpBodyState{body: resp.Body, cancel: cancel, stall: stall, total: resp.ContentLength}
	sh, fl := it.newHTTPStream(bs)
	if fl != nil {
		resp.Body.Close()
		cancel()
		return NewFailure("%s: %s", name, fl.Msg)
	}
	return NewRecord([]string{"status", "headers", "body"}, []Value{VNumber(float64(resp.StatusCode)), headers, sh})
}

// newHTTPStream wraps an HTTP response body as a readable stream handle.
func (it *Interp) newHTTPStream(bs *httpBodyState) (*VHandle, *VFailure) {
	st := &streamState{sh: it.shared, mode: "read", path: "<http>", b: &httpBodyBackend{it: it, bs: bs}}
	h := it.newHandle("stream", st)
	st.h = h
	sh := it.shared
	sh.mu.Lock()
	if sh.streams == nil {
		sh.streams = map[*VHandle]*streamMeta{}
	}
	if len(sh.streams) >= streamMaxOpen {
		sh.mu.Unlock()
		return nil, NewFailure("too many open streams (%d); close some first", streamMaxOpen)
	}
	sh.streams[h] = &streamMeta{mode: "read", path: "<http>"}
	sh.mu.Unlock()
	return h, nil
}
