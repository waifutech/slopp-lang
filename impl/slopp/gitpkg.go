package slopp

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// ---------------------------------------------------------------------------
// Remote imports: git repos as packages.
//
//   @import("gh:owner/repo@v1.2")            main.slopp at tag v1.2
//   @import("gh:owner/repo@v1.2#sub/x.slopp") a file in the repo
//   @import("git:https://host/u/r@ref#p")    any git URL
//
// A repo is fetched into the cache with the git command line, unpacked once
// per tree, and pinned in slopp.lock next to the entry script:
//
//   gh:owner/repo@v1.2 <commit> <tree>
//
// With an entry in the lock the locked commit is used (tags may move);
// without one the ref is resolved and the entry added. --locked forbids
// adding entries. The lock is also the allowlist a reviewer checks.

// languageName is the working language name used for generated file names.
// Package/module and CLI names are not renamed here.
const languageName = "slopp"

// lockFileName is the dependency lock file next to the entry script.
const lockFileName = languageName + ".lock"

// remoteSpec is a parsed remote import path.
type remoteSpec struct {
	source string // gh:owner/repo or git:<url>
	gh     bool
	repo   string // owner/repo (gh only)
	url    string // what git fetches
	ref    string // tag, branch or full commit
	path   string // file inside the repo ("main.slopp" by default)
}

// parseRemoteImport recognizes a gh:/git: import path. ok is false when p
// is an ordinary local or std: path.
func parseRemoteImport(p string) (spec remoteSpec, ok bool, err error) {
	if rest, cut := strings.CutPrefix(p, "gh:"); cut {
		mainPart, path := splitImportPath(rest)
		i := strings.LastIndex(mainPart, "@")
		if i <= 0 {
			return remoteSpec{}, true, fmt.Errorf("gh: import needs owner/repo@ref (a tag, branch or commit): %q", p)
		}
		repo, ref := mainPart[:i], mainPart[i+1:]
		parts := strings.Split(repo, "/")
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" || !validSpecName(parts[0]) || !validSpecName(parts[1]) {
			return remoteSpec{}, true, fmt.Errorf("gh: import needs owner/repo@ref: %q", p)
		}
		if err := validRef(ref); err != nil {
			return remoteSpec{}, true, fmt.Errorf("%s: %v", p, err)
		}
		if err := validRelPath(path); err != nil {
			return remoteSpec{}, true, fmt.Errorf("%s: %v", p, err)
		}
		return remoteSpec{source: "gh:" + repo, gh: true, repo: repo, url: "https://github.com/" + repo + ".git", ref: ref, path: path}, true, nil
	}
	if rest, cut := strings.CutPrefix(p, "git:"); cut {
		mainPart, path := splitImportPath(rest)
		i := strings.LastIndex(mainPart, "@")
		if i <= 0 {
			return remoteSpec{}, true, fmt.Errorf("git: import needs <url>@ref: %q", p)
		}
		url, ref := mainPart[:i], mainPart[i+1:]
		if url == "" || strings.ContainsAny(url, " \t\r\n") || strings.HasPrefix(url, "-") ||
			(!strings.Contains(url, "://") && !strings.Contains(url, ":") && !strings.Contains(url, "/")) {
			return remoteSpec{}, true, fmt.Errorf("git: import needs a git URL before @ref: %q", p)
		}
		if err := validRef(ref); err != nil {
			return remoteSpec{}, true, fmt.Errorf("%s: %v", p, err)
		}
		if err := validRelPath(path); err != nil {
			return remoteSpec{}, true, fmt.Errorf("%s: %v", p, err)
		}
		return remoteSpec{source: "git:" + url, url: url, ref: ref, path: path}, true, nil
	}
	return remoteSpec{}, false, nil
}

// splitImportPath splits "x#path" into its parts; no # means main.slopp.
func splitImportPath(s string) (mainPart, path string) {
	if i := strings.LastIndex(s, "#"); i >= 0 {
		return s[:i], s[i+1:]
	}
	return s, "main.slopp"
}

func validSpecName(s string) bool {
	if s == "" || strings.Contains(s, "..") || strings.HasPrefix(s, "-") || strings.HasPrefix(s, ".") {
		return false
	}
	for _, r := range s {
		if r <= ' ' || r == '@' || r == '#' || r == ':' || r == '\\' || r == '?' || r == '*' || r == '~' || r == '^' {
			return false
		}
	}
	return true
}

// validRef checks a git ref loosely (what the git CLI will accept safely
// as a refname, without option injection).
func validRef(ref string) error {
	if ref == "" {
		return errors.New("missing ref after @")
	}
	if strings.HasPrefix(ref, "-") || strings.HasSuffix(ref, "/") || strings.HasSuffix(ref, ".") || strings.HasSuffix(ref, ".lock") {
		return fmt.Errorf("bad ref %q", ref)
	}
	if strings.Contains(ref, "..") || strings.Contains(ref, "//") || strings.Contains(ref, "@{") {
		return fmt.Errorf("bad ref %q", ref)
	}
	for _, r := range ref {
		if r <= ' ' || strings.ContainsRune("~^:?*[\\@", r) {
			return fmt.Errorf("bad ref %q", ref)
		}
	}
	return nil
}

// validRelPath checks the file path inside a package.
func validRelPath(path string) error {
	if path == "" {
		return errors.New("empty file path")
	}
	if strings.HasPrefix(path, "/") || strings.Contains(path, "\\") {
		return fmt.Errorf("bad file path %q", path)
	}
	for _, seg := range strings.Split(path, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("bad file path %q", path)
		}
		for _, r := range seg {
			if r < ' ' {
				return fmt.Errorf("bad file path %q", path)
			}
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// slopp.lock.

type lockEntry struct{ Commit, Tree string }

type lockState struct {
	path    string
	entries map[string]lockEntry
}

func (ls *lockState) load() error {
	if ls.entries == nil {
		ls.entries = map[string]lockEntry{}
	}
	data, err := os.ReadFile(ls.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("%s: %v", lockFileName, err)
	}
	for n, line := range strings.Split(string(data), "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		f := strings.Fields(t)
		if len(f) != 3 || !isFullHex(f[1]) || !isFullHex(f[2]) || strings.LastIndex(f[0], "@") <= 0 {
			return fmt.Errorf("%s line %d: expected `<source>@<ref> <commit> <tree>`, got %q", lockFileName, n+1, t)
		}
		ls.entries[f[0]] = lockEntry{Commit: f[1], Tree: f[2]}
	}
	return nil
}

func (ls *lockState) write() error {
	var keys []string
	for k := range ls.entries {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		e := ls.entries[k]
		fmt.Fprintf(&b, "%s %s %s\n", k, e.Commit, e.Tree)
	}
	dir := filepath.Dir(ls.path)
	tmp, err := os.CreateTemp(dir, "."+lockFileName+".*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.WriteString(b.String()); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	os.Chmod(name, 0o644)
	if err := os.Rename(name, ls.path); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}

// loadLockAt reads slopp.lock from dir if it exists (for check/tree).
func loadLockAt(dir string) (*lockState, error) {
	ls := &lockState{path: filepath.Join(dir, lockFileName)}
	if err := ls.load(); err != nil {
		return nil, err
	}
	return ls, nil
}

// readLockEntries is loadLockAt that ignores errors (for best-effort check).
func readLockEntries(dir string) map[string]lockEntry {
	ls := &lockState{path: filepath.Join(dir, lockFileName)}
	if ls.load() != nil {
		return map[string]lockEntry{}
	}
	return ls.entries
}

func isFullHex(s string) bool {
	if len(s) != 40 {
		return false
	}
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F') {
			return false
		}
	}
	return true
}

func shortHex(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

// ---------------------------------------------------------------------------
// git and the cache.

// pkgCacheRoot is where remote packages live: $SLOPP_CACHE_DIR when set,
// otherwise <user cache dir>/slopp.
func pkgCacheRoot() (string, error) {
	if v := os.Getenv("SLOPP_CACHE_DIR"); v != "" {
		return v, nil
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("no cache folder: %v", err)
	}
	return filepath.Join(base, "slopp"), nil
}

func bareRepoDir(root string, spec remoteSpec) string {
	if spec.gh {
		parts := strings.SplitN(spec.repo, "/", 2)
		return filepath.Join(root, "git", "gh", parts[0], parts[1]+".git")
	}
	sum := sha256.Sum256([]byte(spec.url))
	return filepath.Join(root, "git", "url", hex.EncodeToString(sum[:16])+".git")
}

func gitEnv() []string {
	return append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
}

// runGit runs git and returns trimmed stdout.
func runGit(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = gitEnv()
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		if i := strings.IndexByte(msg, '\n'); i >= 0 {
			msg = msg[:i]
		}
		return "", fmt.Errorf("%s", msg)
	}
	return strings.TrimSpace(out.String()), nil
}

func ensureBare(dir string) error {
	if _, err := os.Stat(filepath.Join(dir, "HEAD")); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	_, err := runGit("", "init", "--bare", "--quiet", dir)
	return err
}

// refFetchSpec picks what to ask git to fetch for a ref: a tag or branch
// name, or a full commit hash as given.
func refFetchSpec(url, ref string) (string, error) {
	if isFullHex(ref) {
		return ref, nil
	}
	out, err := runGit("", "ls-remote", url, "refs/tags/"+ref, "refs/heads/"+ref)
	if err != nil {
		return "", err
	}
	hasTag, hasBranch := false, false
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		if f[1] == "refs/tags/"+ref {
			hasTag = true
		}
		if f[1] == "refs/heads/"+ref {
			hasBranch = true
		}
	}
	switch {
	case hasTag:
		return "refs/tags/" + ref, nil
	case hasBranch:
		return "refs/heads/" + ref, nil
	}
	return "", fmt.Errorf("no tag or branch %q", ref)
}

func commitPresent(bare, commit string) bool {
	_, err := runGit("", "-C", bare, "cat-file", "-e", commit+"^{commit}")
	return err == nil
}

func gitTreeOf(bare, commit string) (string, error) {
	return runGit("", "-C", bare, "rev-parse", commit+"^{tree}")
}

// unpackTree reads a commit out of the bare repo with git archive and
// writes it under <root>/trees/<tree>, once. Files come out read-only and
// symlinks are refused.
func unpackTree(bare, commit, tree, root string) error {
	dest := filepath.Join(root, "trees", tree)
	if st, err := os.Stat(dest); err == nil && st.IsDir() {
		return nil
	}
	treesDir := filepath.Join(root, "trees")
	if err := os.MkdirAll(treesDir, 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(treesDir, ".tmp-")
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			os.RemoveAll(tmp)
		}
	}()
	cmd := exec.Command("git", "-C", bare, "archive", "--format=tar", commit)
	cmd.Env = gitEnv()
	var errb bytes.Buffer
	cmd.Stderr = &errb
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("git archive: %v", err)
	}
	drainWait := func() error {
		_, _ = io.Copy(io.Discard, pipe)
		return cmd.Wait()
	}
	tr := tar.NewReader(pipe)
	for {
		hdr, nerr := tr.Next()
		if nerr == io.EOF {
			break
		}
		if nerr != nil {
			drainWait()
			return fmt.Errorf("git archive: %v", nerr)
		}
		name := hdr.Name
		if name == "" || name == "." {
			continue
		}
		if strings.HasPrefix(name, "/") || strings.Contains(name, "..") || strings.Contains(name, "\\") {
			drainWait()
			return fmt.Errorf("package has an unsafe path %q", name)
		}
		target := filepath.Join(tmp, filepath.FromSlash(name))
		if !pathWithin(target, tmp) && target != tmp {
			drainWait()
			return fmt.Errorf("package has an unsafe path %q", name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				drainWait()
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				drainWait()
				return err
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
			if err != nil {
				drainWait()
				return err
			}
			if _, err := io.Copy(f, tr); err != nil {
				f.Close()
				drainWait()
				return err
			}
			if err := f.Close(); err != nil {
				drainWait()
				return err
			}
			perm := os.FileMode(0o444)
			if hdr.Mode&0o111 != 0 {
				perm = 0o555
			}
			os.Chmod(target, perm)
		case tar.TypeXHeader, tar.TypeXGlobalHeader, tar.TypeGNULongName, tar.TypeGNULongLink:
			// metadata; the tar reader applies it
		default:
			drainWait()
			return fmt.Errorf("package has an unsupported entry %q (symlinks are not allowed)", name)
		}
	}
	if err := drainWait(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg != "" {
			return fmt.Errorf("git archive: %s", msg)
		}
		return fmt.Errorf("git archive: %v", err)
	}
	if err := os.Rename(tmp, dest); err != nil {
		if st, serr := os.Stat(dest); serr == nil && st.IsDir() {
			return nil // another process unpacked it first
		}
		return err
	}
	cleanup = false
	return nil
}

// ensureLockState lazily loads slopp.lock for this run.
func (it *Interp) ensureLockState() (*lockState, error) {
	sh := it.shared
	if sh.lockSt != nil {
		return sh.lockSt, nil
	}
	dir := sh.entryDir
	if dir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		dir = wd
	}
	ls := &lockState{path: filepath.Join(dir, lockFileName), entries: map[string]lockEntry{}}
	if err := ls.load(); err != nil {
		return nil, err
	}
	sh.lockSt = ls
	return ls, nil
}

// resolveRemoteImport fetches (or reuses) a remote package module and
// returns it ready to run.
func (it *Interp) resolveRemoteImport(spec remoteSpec) (resolvedImport, *VFailure) {
	fail := func(format string, args ...interface{}) (resolvedImport, *VFailure) {
		return resolvedImport{}, NewFailure("import: "+format, args...)
	}
	if _, err := exec.LookPath("git"); err != nil {
		return fail("git is needed for %s@%s and isn't on PATH", spec.source, spec.ref)
	}
	sh := it.shared
	sh.pkgMu.Lock()
	defer sh.pkgMu.Unlock()

	lock, err := it.ensureLockState()
	if err != nil {
		return fail("%v", err)
	}
	root, err := pkgCacheRoot()
	if err != nil {
		return fail("%v", err)
	}
	bare := bareRepoDir(root, spec)
	key := spec.source + "@" + spec.ref

	var commit, tree string
	if e, ok := lock.entries[key]; ok {
		commit, tree = e.Commit, e.Tree
		dest := filepath.Join(root, "trees", tree)
		if st, serr := os.Stat(dest); serr != nil || !st.IsDir() {
			if err := ensureBare(bare); err != nil {
				return fail("%s: %v", key, err)
			}
			if !commitPresent(bare, commit) {
				if _, err := runGit("", "-C", bare, "fetch", "--quiet", "--depth", "1", "--no-tags", spec.url, commit); err != nil {
					return fail("%s: cannot fetch locked commit %s: %v", key, shortHex(commit), err)
				}
			}
			got, err := gitTreeOf(bare, commit)
			if err != nil {
				return fail("%s: %v", key, err)
			}
			if got != tree {
				return fail("%s: %s is tree %s in the repo but the lock says %s (run slopp update)", lockFileName, key, got, tree)
			}
			if err := unpackTree(bare, commit, tree, root); err != nil {
				return fail("%s: %v", key, err)
			}
		}
	} else {
		if sh.locked {
			return fail("%s is not in %s (run without --locked to add it, or slopp update)", key, lockFileName)
		}
		if err := ensureBare(bare); err != nil {
			return fail("%v", err)
		}
		fetchSpec, err := refFetchSpec(spec.url, spec.ref)
		if err != nil {
			return fail("%s@%s: %v", spec.source, spec.ref, err)
		}
		if _, err := runGit("", "-C", bare, "fetch", "--quiet", "--depth", "1", "--no-tags", spec.url, fetchSpec); err != nil {
			return fail("%s@%s: %v", spec.source, spec.ref, err)
		}
		commit, err = runGit("", "-C", bare, "rev-parse", "FETCH_HEAD^{commit}")
		if err != nil {
			return fail("%s: %v", key, err)
		}
		tree, err = gitTreeOf(bare, commit)
		if err != nil {
			return fail("%s: %v", key, err)
		}
		if err := unpackTree(bare, commit, tree, root); err != nil {
			return fail("%s: %v", key, err)
		}
		lock.entries[key] = lockEntry{Commit: commit, Tree: tree}
		if err := lock.write(); err != nil {
			return fail("%s: %v", lockFileName, err)
		}
		if it.Log != nil {
			it.Log(fmt.Sprintf("wrote %s (%s -> %s)", lockFileName, key, shortHex(commit)))
		}
	}

	pkgRoot := filepath.Join(root, "trees", tree)
	target := filepath.Join(pkgRoot, filepath.FromSlash(spec.path))
	if !pathWithin(target, pkgRoot) {
		return fail("%s: bad file path %q", spec.source, spec.path)
	}
	if st, serr := os.Stat(target); serr == nil && st.IsDir() {
		return fail("%s@%s: %s is a folder, not a file", spec.source, spec.ref, spec.path)
	}
	src, rerr := os.ReadFile(target)
	if rerr != nil {
		return fail("%s@%s has no file %s (packages default to main.slopp)", spec.source, spec.ref, spec.path)
	}
	return resolvedImport{key: "pkg:" + tree + "/" + spec.path, file: target, src: string(src), stamp: "pkg:" + tree, treeRoot: pkgRoot, remote: true}, nil
}
