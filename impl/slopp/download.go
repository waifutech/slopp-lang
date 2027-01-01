package slopp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// httpDownload is @http.download(url, path, {headers, resume, timeout,
// stall, sha256}) -> {status, bytes, resumed}. It streams to path.part,
// fsyncs, checks the optional sha256 and renames the part over the path.
// resume sends a Range request when a part exists and validates the
// server's Content-Range. Grants: http.request on every redirect hop
// (https -> http refused) plus fs.save on the path.

const downloadStallDefault = 60

func httpDownload(c *Ctx, a []Value) Value {
	httpScopes := capScopes(c, "http.request")
	saveScopes := capScopes(c, "fs.save")
	if len(httpScopes) == 0 || len(saveScopes) == 0 {
		return NewFailure("http.download: needs the http.request and fs.save grants")
	}
	rawURL, fl := wantStr("@http.download", a[0])
	if fl != nil {
		return fl
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return NewFailure("http.download: %q is not an http(s) URL", redactURLText(rawURL))
	}
	if !hostAllowed(u, httpScopes) {
		return NewFailure("http.download: %s is not an allowed host", u.Host)
	}
	path, fl := scopedPath("http.download", saveScopes, a[1], "")
	if fl != nil {
		return NewFailure("http.download: %s", fl.Msg)
	}
	header := http.Header{}
	resume := false
	var totalTimeout time.Duration
	stall := time.Duration(downloadStallDefault) * time.Second
	wantSHA := ""
	if len(a) == 3 {
		opts, fl := wantRec("@http.download", a[2])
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
				r, ok := v.(*VRecord)
				if !ok {
					bad = needs("@http.download", "headers as a record of text", v)
					return
				}
				r.each(func(hk string, hv Value) {
					s, ok := hv.(VString)
					if !ok && bad == nil {
						bad = needs("@http.download", "header "+hk+" as text", hv)
					}
					header.Set(hk, string(s))
				})
			case "resume":
				b, ok := v.(VBool)
				if !ok {
					bad = needs("@http.download", "resume as true or false", v)
					return
				}
				resume = bool(b)
			case "timeout":
				secs, ok := asFloat(v)
				if !ok || !(secs > 0) || math.IsInf(float64(secs), 0) {
					bad = NewFailure("http.download: timeout needs a positive number of seconds")
					return
				}
				totalTimeout = time.Duration(float64(secs) * float64(time.Second))
			case "stall":
				secs, ok := asFloat(v)
				if !ok || !(secs > 0) {
					bad = NewFailure("http.download: stall needs a positive number of seconds")
					return
				}
				stall = time.Duration(float64(secs) * float64(time.Second))
			case "sha256":
				s, ok := v.(VString)
				if !ok || len(string(s)) != 64 {
					bad = NewFailure("http.download: sha256 needs 64 hex characters")
					return
				}
				if _, err := hex.DecodeString(string(s)); err != nil {
					bad = NewFailure("http.download: sha256 needs 64 hex characters")
					return
				}
				wantSHA = strings.ToLower(string(s))
			default:
				bad = NewFailure("http.download: unknown option %s (use headers, resume, timeout, stall and sha256)", k)
			}
		})
		if bad != nil {
			return bad
		}
	}

	part := path + ".part"
	metaPath := part + ".meta"
	lockPath := part + ".lock"
	lock, lerr := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if lerr != nil {
		if os.IsExist(lerr) {
			return NewFailure("http.download: another download of %s is in progress (lock file %s exists)", ToString(a[1]), lockPath)
		}
		return NewFailure("http.download: cannot lock %s: %v", ToString(a[1]), unwrapPathErr(lerr))
	}
	fmt.Fprintf(lock, "%d\n", os.Getpid())
	lock.Close()
	defer os.Remove(lockPath)

	existing := int64(0)
	if st, err := os.Stat(part); err == nil && !st.IsDir() {
		existing = st.Size()
	}
	resumeAttempt := resume && existing > 0

	base := c.It.taskCtx()
	var ctx context.Context
	var cancel context.CancelFunc
	if totalTimeout > 0 {
		ctx, cancel = context.WithTimeout(base, totalTimeout)
	} else {
		ctx, cancel = context.WithCancel(base)
	}
	defer cancel()
	ctx = withHTTPScopes(ctx, httpScopes)
	stalled := false
	stallTimer := time.AfterFunc(stall, func() { stalled = true; cancel() })
	defer stallTimer.Stop()

	req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if err != nil {
		return NewFailure("http.download: %s", redactURLInMessage(err.Error(), rawURL))
	}
	req.Header = header.Clone()
	if resumeAttempt {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", existing))
		if v := readPartMeta(metaPath); v != "" {
			req.Header.Set("If-Range", v)
		}
	}
	client := c.It.httpClientOpts(httpScopes, true)
	client.CheckRedirect = downloadRedirectPolicy(client.CheckRedirect)
	resp, err := client.Do(req)
	if err != nil {
		if stalled {
			return NewFailure("http.download: stalled: no data for %s seconds", formatNumber(stall.Seconds()))
		}
		return NewFailure("http.download: %v", err)
	}
	defer resp.Body.Close()
	status := resp.StatusCode
	resumed := false
	appendMode := false

	fail := func(format string, args ...interface{}) Value {
		return NewFailure("http.download: "+format, args...)
	}

	switch {
	case resumeAttempt && status == http.StatusPartialContent:
		cr := resp.Header.Get("Content-Range") // bytes START-END/TOTAL
		rest := strings.TrimPrefix(cr, "bytes ")
		dash := strings.IndexByte(rest, '-')
		if !strings.HasPrefix(cr, "bytes ") || dash < 0 {
			return fail("206 response without a usable Content-Range (%q)", cr)
		}
		start, cerr := strconv.ParseInt(rest[:dash], 10, 64)
		if cerr != nil || start != existing {
			return fail("server resumed at byte %s, not at the partial file's %d bytes (Content-Range %q)", rest[:dash], existing, cr)
		}
		appendMode = true
		resumed = true
	case resumeAttempt && status == http.StatusOK:
		appendMode = false
		existing = 0
		resumed = false
	case resumeAttempt && status == http.StatusRequestedRangeNotSatisfiable:
		// bytes */N: complete when N equals the part size.
		cr := resp.Header.Get("Content-Range")
		rest := strings.TrimPrefix(cr, "bytes */")
		n, cerr := strconv.ParseInt(rest, 10, 64)
		if !strings.HasPrefix(cr, "bytes */") || cerr != nil {
			return fail("416 response without a usable Content-Range (%q)", cr)
		}
		if n != existing {
			return fail("server says the file is %d bytes, the partial file is %d bytes", n, existing)
		}
		if wantSHA != "" {
			if got, verr := hashFileHex(part, "sha256", 0, -1); verr != nil {
				return fail("cannot read %s: %v", ToString(a[1]), verr)
			} else if got != wantSHA {
				os.Remove(part)
				os.Remove(metaPath)
				return fail("sha256 mismatch: expected %s, got %s (partial file removed)", wantSHA, got)
			}
		}
		if err := os.Rename(part, path); err != nil {
			return fail("cannot write %s: %v", ToString(a[1]), unwrapPathErr(err))
		}
		os.Remove(metaPath)
		return NewRecord([]string{"status", "bytes", "resumed"}, []Value{VNumber(float64(status)), VNumber(float64(existing)), VBool(true)})
	case status < 200 || status >= 300:
		return fail("HTTP %d for %s", status, redactURLText(rawURL))
	}

	// Keep the remote validator for If-Range on a later resume. A fresh
	// 200 replaces (or drops) the old one; a 206 without a validator
	// keeps what the first response gave us.
	validator := resp.Header.Get("ETag")
	if validator == "" {
		validator = resp.Header.Get("Last-Modified")
	}
	if validator != "" {
		writePartMeta(metaPath, validator)
	} else if status == http.StatusOK {
		os.Remove(metaPath)
	}
	flags := os.O_CREATE | os.O_WRONLY
	if appendMode {
		flags |= os.O_APPEND
	} else {
		flags |= os.O_TRUNC
	}
	out, err := os.OpenFile(part, flags, 0o644)
	if err != nil {
		return fail("cannot write %s: %v", ToString(a[1]), unwrapPathErr(err))
	}
	buf := make([]byte, 256*1024)
	var copied int64
	for {
		stallTimer.Reset(stall)
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				out.Close()
				return fail("cannot write %s: %v", ToString(a[1]), unwrapPathErr(werr))
			}
			copied += int64(n)
			stallTimer.Reset(stall)
		}
		if rerr != nil {
			if rerr == io.EOF {
				break
			}
			out.Close()
			if stalled {
				return fail("stalled: no data for %s seconds (partial file kept; call again with resume: true)", formatNumber(stall.Seconds()))
			}
			return fail("reading the body: %v (partial file kept; call again with resume: true)", rerr)
		}
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return fail("cannot write %s: %v", ToString(a[1]), unwrapPathErr(err))
	}
	if err := out.Close(); err != nil {
		return fail("cannot write %s: %v", ToString(a[1]), unwrapPathErr(err))
	}
	if wantSHA != "" {
		// Hash the whole file (a resumed download hashes the older bytes too).
		got, verr := hashFileHex(part, "sha256", 0, -1)
		if verr != nil {
			return fail("cannot read %s: %v", ToString(a[1]), verr)
		}
		if got != wantSHA {
			os.Remove(part)
			os.Remove(metaPath)
			return fail("sha256 mismatch: expected %s, got %s (partial file removed)", wantSHA, got)
		}
	}
	if err := os.Rename(part, path); err != nil {
		return fail("cannot write %s: %v", ToString(a[1]), unwrapPathErr(err))
	}
	os.Remove(metaPath)
	return NewRecord([]string{"status", "bytes", "resumed"}, []Value{VNumber(float64(status)), VNumber(float64(existing + copied)), VBool(resumed)})
}

func hashFileHex(path, algorithm string, offset, length int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	var r io.Reader = f
	if offset > 0 || length >= 0 {
		if offset < 0 {
			offset = 0
		}
		if length < 0 {
			length = 1<<63 - 1
		}
		r = io.NewSectionReader(f, offset, length)
	}
	if _, err := io.Copy(h, r); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// downloadRedirectPolicy wraps the client's redirect check with the rule
// that a redirect must never downgrade https to http.
func downloadRedirectPolicy(orig func(req *http.Request, via []*http.Request) error) func(req *http.Request, via []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) > 0 && via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme == "http" {
			return errors.New("redirect from https to http is refused")
		}
		if orig != nil {
			return orig(req, via)
		}
		return nil
	}
}

// readPartMeta returns the saved remote validator (ETag or Last-Modified)
// for a .part file, or "" when there is none.
func readPartMeta(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	v := strings.TrimSpace(string(b))
	if strings.ContainsAny(v, "\r\n") {
		return ""
	}
	return v
}

// writePartMeta saves the validator for If-Range on a later resume.
func writePartMeta(path, v string) {
	_ = os.WriteFile(path, []byte(v+"\n"), 0o600)
}
