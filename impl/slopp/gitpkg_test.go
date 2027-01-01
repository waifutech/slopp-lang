package slopp

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runCLIEnv(t *testing.T, profile string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := Main(profile, args, strings.NewReader(""), &out, &errb)
	return code, strings.ReplaceAll(out.String(), "\r\n", "\n"), errb.String()
}

func writeTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(slashWindowsPaths(content)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// gitTestRepo makes a git repository in dir, commits files, and tags it
// tag (if not "").
func gitTestRepo(t *testing.T, dir, tag string, files map[string]string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	writeTree(t, dir, files)
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
			"GIT_CONFIG_NOSYSTEM=1", "HOME="+dir)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "--quiet")
	run("add", ".")
	run("commit", "--quiet", "-m", "v1")
	if tag != "" {
		run("tag", tag)
	}
	return run("rev-parse", "HEAD")
}

func gitCommitIn(t *testing.T, dir, msg string, files map[string]string) string {
	t.Helper()
	writeTree(t, dir, files)
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
			"GIT_CONFIG_NOSYSTEM=1", "HOME="+dir)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("add", ".")
	run("commit", "--quiet", "-m", msg)
	return run("rev-parse", "HEAD")
}

// ---------------------------------------------------------------------------
// #: needs header.

func TestRequiresHeaderEntry(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"ok.slopp":         "# comment\n#: needs print, json.parse\n@print(@json.parse(\"[1, 2]\"))\n",
		"nogrant.slopp":    "#: needs shell, print\n@print(@shell(\"echo hi\").stdout)\n",
		"narrow.slopp":     "#: needs print\n@print(@json.parse(\"[1]\"))\n",
		"badname.slopp":    "#: needs nope\n@print(1)\n",
		"empty.slopp":      "#: needs\n@print(1)\n",
		"envok.slopp":      "#: needs env:HOME, print\n@print(@env(\"HOME\") == \"\")\n",
		"envmiss.slopp":    "#: needs env:USER, print\n@print(@env(\"HOME\"))\n",
		"blankline.slopp":  "#: needs print\n\n@print(7)\n",
		"secondline.slopp": "#: needs print\n#: needs json.parse\n@print(@json.parse(\"3\"))\n",
		"nothing.slopp":    "#: needs nothing\n@print(7)\n",
	})
	for _, c := range []struct {
		name, wantOut, wantErr string
		wantCode               int
	}{
		{"ok.slopp", "[1, 2]\n", "", 0},
		{"blankline.slopp", "7\n", "", 0},
		{"nothing.slopp", "7\n", "", 0},
		{"secondline.slopp", "3\n", "", 0},
		{"narrow.slopp", "[1]\n", "", 0},
		{"nogrant.slopp", "", "requires shell, which isn't granted here", 1},
	} {
		code, out, errs := runCLIEnv(t, "safe", filepath.Join(dir, c.name))
		if code != c.wantCode || out != c.wantOut || !strings.Contains(errs, c.wantErr) {
			t.Errorf("%s: code %d out %q err %q (want %d %q %q)", c.name, code, out, errs, c.wantCode, c.wantOut, c.wantErr)
		}
	}
	// core capabilities are never removed by a needs header
	if code, out, errs := runCLIEnv(t, "safe", filepath.Join(dir, "narrow.slopp")); code != 0 || out != "[1]\n" {
		t.Errorf("narrow (core exempt): %d %q %q", code, out, errs)
	}
	// unknown name in header
	if code, _, errs := runCLIEnv(t, "safe", filepath.Join(dir, "badname.slopp")); code == 0 || !strings.Contains(errs, "unknown capability") {
		t.Errorf("badname: %d %q", code, errs)
	}
	if code, _, errs := runCLIEnv(t, "safe", filepath.Join(dir, "empty.slopp")); code == 0 {
		t.Errorf("empty requires should fail, got %d %q", code, errs)
	}
	// satisfying the header with flags
	if code, out, errs := runCLIEnv(t, "safe", "--caps=shell", filepath.Join(dir, "nogrant.slopp")); code != 0 || out != "hi\n\n" {
		t.Errorf("nogrant with --caps=shell: %d %q %q", code, out, errs)
	}
	// scoped: env:HOME asked; granted env:HOME
	if code, out, errs := runCLIEnv(t, "sandbox", "--caps=env:HOME", filepath.Join(dir, "envok.slopp")); code != 0 || out != "false\n" {
		t.Errorf("env no HOME: %d %q %q", code, out, errs)
	}
	if code, _, errs := runCLIEnv(t, "sandbox", "--caps=env:HOME", filepath.Join(dir, "envmiss.slopp")); code == 0 || !strings.Contains(errs, "requires env:USER") {
		t.Errorf("env miss: %d %q", code, errs)
	}
}

func TestNeedsHeaderNothingMustStandAlone(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "bad.slopp")
	if err := os.WriteFile(p, []byte("#: needs nothing\n#: needs print\n@print(1)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, errs := runCLIEnv(t, "safe", p)
	if code == 0 || !strings.Contains(errs, "nothing") {
		t.Fatalf("nothing combined: code=%d err=%q", code, errs)
	}
}

func TestNeedsHeaderTripleStringNotDirective(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "s.slopp")
	if err := os.WriteFile(p, []byte("@print('''\n#: inside string\n''')\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errs := runCLIEnv(t, "safe", p)
	if code != 0 || !strings.Contains(out, "#: inside string") {
		t.Fatalf("triple string directive: code=%d out=%q err=%q", code, out, errs)
	}
}

func TestNeedsHeaderRejectsTestHeaders(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "bad.slopp")
	if err := os.WriteFile(p, []byte("#: caps exit\n@print(1)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errs := runCLIEnv(t, "safe", p)
	if code == 0 || out != "" || !strings.Contains(errs, "test-runner header") {
		t.Fatalf("test header in script: code=%d out=%q err=%q", code, out, errs)
	}
}

func TestNeedsHeaderExecGrant(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "x.slopp")
	if err := os.WriteFile(file, []byte("#: needs exec:ls\n@print(1)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out, errs := runCLIEnv(t, "safe", "--caps=exec:ls", file); code != 0 || out != "1\n" {
		t.Errorf("explicit exec grant: code=%d out=%q err=%q", code, out, errs)
	}
	if code, out, errs := runCLIEnv(t, "shell", file); code != 0 || out != "1\n" {
		t.Errorf("shell implies exec: code=%d out=%q err=%q", code, out, errs)
	}
}

func TestRequiresHeaderImports(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"lib_ok.slopp":      "#: needs print\n@print(\"lib ran\")\n\n1\n",
		"lib_shell.slopp":   "#: needs shell, print\n@print(@shell(\"echo x\").stdout)\n\n7\n",
		"lib_narrow.slopp":  "#: needs print\n@print(@json.parse(\"[2]\"))\n\n3\n",
		"main_ok.slopp":     "@print(@import(\"lib_ok.slopp\"))\n",
		"main_shell.slopp":  "@print(@import(\"lib_shell.slopp\"))\n",
		"main_fail.slopp":   "@print(failed?(@import(\"lib_shell.slopp\")))\n@print(message!(@import(\"lib_shell.slopp\")))\n",
		"main_narrow.slopp": "@print(@import(\"lib_narrow.slopp\"))\n",
	})
	flags := []string{"--caps=import:" + dir}
	// local module with #: needs print
	if code, out, errs := runCLIEnv(t, "safe", append(flags, filepath.Join(dir, "main_ok.slopp"))...); code != 0 || out != "lib ran\n1\n" {
		t.Errorf("main_ok: %d %q %q", code, out, errs)
	}
	// requires shell without shell grant: import reports a failure naming it
	code, out, errs := runCLIEnv(t, "safe", append(flags, filepath.Join(dir, "main_fail.slopp"))...)
	if code != 0 || !strings.Contains(out, "true\n") || !strings.Contains(out, "requires shell") {
		t.Errorf("main_fail: %d %q %q", code, out, errs)
	}
	// with shell granted the module runs
	if code, out, errs := runCLIEnv(t, "shell", append(flags, filepath.Join(dir, "main_shell.slopp"))...); code != 0 || out != "x\n\n7\n" {
		t.Errorf("main_shell: %d %q %q", code, out, errs)
	}
	// core capabilities are not removed by a needs header
	code, out, errs = runCLIEnv(t, "shell", append(flags, filepath.Join(dir, "main_narrow.slopp"))...)
	if code != 0 || out != "[2]\n3\n" {
		t.Errorf("main_narrow: %d %q %q", code, out, errs)
	}
}

// ---------------------------------------------------------------------------
// Remote (git) imports, lock, grants.

func fileURL(dir string) string {
	return "file://" + filepath.ToSlash(dir)
}

func TestRemoteSpecParsing(t *testing.T) {
	good := []string{
		"gh:ana/csvx@v1.2",
		"gh:ana/csvx@v1.2#lib/x.slopp",
		"gh:ana/csvx@feature/x#lib/x.slopp",
		"git:https://codeberg.org/u/r@v3#lib/x.slopp",
		"git:git@github.com:u/r.git@main",
		"git:file:///tmp/repo@abc123",
	}
	for _, p := range good {
		s, ok, err := parseRemoteImport(p)
		if !ok || err != nil {
			t.Errorf("%q: ok=%v err=%v", p, ok, err)
			continue
		}
		if s.path == "" {
			t.Errorf("%q: empty path", p)
		}
	}
	for _, p := range []string{
		"gh:ana/csvx",
		"gh:ana@v1",
		"gh:ana/csvx@-eval",
		"gh:ana/csvx@a..b",
		"gh:ana/csvx@",
		"gh:ana/csvx@v1#../x.slopp",
		"gh:ana/csvx@v1#/abs.slopp",
		"git:not a url@v1",
		"git:https://h/u/r",
	} {
		if _, ok, err := parseRemoteImport(p); ok && err == nil {
			t.Errorf("%q should be rejected", p)
		}
	}
	if _, ok, _ := parseRemoteImport("./lib.slopp"); ok {
		t.Error("./lib.slopp is not remote")
	}
	if _, ok, _ := parseRemoteImport("std:collections"); ok {
		t.Error("std: is not remote")
	}
}

func TestImportScopeMatching(t *testing.T) {
	cases := []struct {
		scope, source string
		want          bool
	}{
		{"git:", "gh:ana/csvx", true},
		{"git:", "git:https://h/u/r", true},
		{"git:", "std:", false},
		{"gh:ana/csvx", "gh:ana/csvx", true},
		{"gh:ana/csvx", "gh:ana/other", false},
		{"gh:ana/", "gh:ana/csvx", true},
		{"gh:ana/", "gh:bob/x", false},
		{"gh:", "gh:ana/csvx", false},
		{"git:https://h/u/", "git:https://h/u/r", true},
		{"git:https://h/u/r", "git:https://h/u/r", true},
		{"git:https://x/", "git:https://h/u/r", false},
	}
	for _, c := range cases {
		if got := importScopeCovers(c.scope, c.source); got != c.want {
			t.Errorf("importScopeCovers(%q,%q)=%v want %v", c.scope, c.source, got, c.want)
		}
	}
}

func TestRemoteImportLifecycle(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "csvx")
	commit := gitTestRepo(t, repo, "v1", map[string]string{
		"main.slopp":      "#: needs print\n{value: 42, greet: who -> \"hi \" + who}\n",
		"lib/extra.slopp": "#: needs print\n99\n",
	})
	project := t.TempDir()
	url := fileURL(repo)
	spec := "git:" + url + "@v1"
	writeTree(t, project, map[string]string{
		"main.slopp":  "lib = @import(\"" + spec + "\")\n@print(lib.value)\n",
		"greet.slopp": "lib = @import(\"" + spec + "\")\n@print(lib.greet(\"ana\"))\n",
		"extra.slopp": "@print(@import(\"" + spec + "#lib/extra.slopp\"))\n",
	})
	cache := filepath.Join(t.TempDir(), "cache")
	t.Setenv("SLOPP_CACHE_DIR", cache)

	// first run resolves, writes slopp.lock
	code, out, errs := runCLIEnv(t, "shell", filepath.Join(project, "main.slopp"))
	if code != 0 || out != "42\n" {
		t.Fatalf("first run: %d %q %q", code, out, errs)
	}
	if code, out, errs := runCLIEnv(t, "shell", filepath.Join(project, "greet.slopp")); code != 0 || out != "hi ana\n" {
		t.Fatalf("greet: %d %q %q", code, out, errs)
	}
	lockData, err := os.ReadFile(filepath.Join(project, "slopp.lock"))
	if err != nil {
		t.Fatalf("no slopp.lock: %v", err)
	}
	line := strings.TrimSpace(string(lockData))
	f := strings.Fields(line)
	if len(f) != 3 || f[1] != commit {
		t.Fatalf("slopp.lock line = %q (commit %s)", line, commit)
	}
	if !strings.Contains(errs, "wrote slopp.lock") {
		t.Errorf("expected a stderr note about writing slopp.lock: %q", errs)
	}
	// extra file in the repo
	if code, out, errs := runCLIEnv(t, "shell", filepath.Join(project, "extra.slopp")); code != 0 || out != "99\n" {
		t.Errorf("extra: %d %q %q", code, out, errs)
	}
	// move the tag: locked run must keep the old commit
	gitCommitIn(t, repo, "v2", map[string]string{"main.slopp": "#: needs print\n{value: 43}\n"})
	cmd := exec.Command("git", "tag", "-f", "v1")
	cmd.Dir = repo
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("retag: %v %s", err, b)
	}
	code, out, _ = runCLIEnv(t, "shell", filepath.Join(project, "main.slopp"))
	if code != 0 || out != "42\n" {
		t.Errorf("locked run after moved tag: %d %q", code, out)
	}
	// offline: without the bare git cache the locked tree still runs
	if err := os.Rename(filepath.Join(cache, "git"), filepath.Join(cache, "git.off")); err != nil {
		t.Fatal(err)
	}
	code, out, errs = runCLIEnv(t, "shell", filepath.Join(project, "main.slopp"))
	if code != 0 || out != "42\n" {
		t.Errorf("offline run: %d %q %q", code, out, errs)
	}

	// slopp update moves the lock to the new commit
	code, out, errs = runCLIEnv(t, "safe", "update", filepath.Join(project, "main.slopp"))
	if code != 0 || !strings.Contains(out, "->") {
		t.Fatalf("update: %d %q %q", code, out, errs)
	}
	code, out, _ = runCLIEnv(t, "shell", filepath.Join(project, "main.slopp"))
	if code != 0 || out != "43\n" {
		t.Errorf("after update: %d %q", code, out)
	}

	// --locked refuses an entry that isn't pinned
	p2 := t.TempDir()
	writeTree(t, p2, map[string]string{
		"main.slopp": "#: needs print\n@print(failed?(@import(\"" + spec + "\")))\n",
	})
	code, out, _ = runCLIEnv(t, "shell", "--locked", filepath.Join(p2, "main.slopp"))
	if code != 0 || out != "true\n" {
		t.Errorf("locked missing: %d %q", code, out)
	}
	// error text says it isn't in slopp.lock
	writeTree(t, p2, map[string]string{
		"m.slopp": "#: needs print, import:git:\n@print(message!(@import(\"" + spec + "\")))\n",
	})
	_, out, _ = runCLIEnv(t, "shell", "--locked", filepath.Join(p2, "m.slopp"))
	if !strings.Contains(out, "is not in slopp.lock") {
		t.Errorf("locked message: %q", out)
	}
}

func TestRemoteGrantAndHeaderRules(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	base := t.TempDir()
	repoPkg := filepath.Join(base, "pkg")
	gitTestRepo(t, repoPkg, "v1", map[string]string{
		"main.slopp": "#: needs print\n{val: \"pkg-ok\"}\n",
	})
	repoShell := filepath.Join(base, "shellpkg")
	gitTestRepo(t, repoShell, "v1", map[string]string{
		"main.slopp": "#: needs shell\n{out: @shell(\"echo pkg\").stdout}\n",
	})
	repoNoHdr := filepath.Join(base, "nohdr")
	gitTestRepo(t, repoNoHdr, "v1", map[string]string{
		"main.slopp": "{out: @shell(\"echo no\").stdout}\n",
	})
	t.Setenv("SLOPP_CACHE_DIR", filepath.Join(t.TempDir(), "cache"))
	project := t.TempDir()
	spec := func(d string) string { return "git:" + fileURL(d) + "@v1" }
	writeTree(t, project, map[string]string{
		"ok.slopp":          "@print(@import(\"" + spec(repoPkg) + "\").val)\n",
		"shell.slopp":       "@print(@import(\"" + spec(repoShell) + "\").out)\n",
		"shell_table.slopp": "@print(@import(\"" + spec(repoShell) + "\", {shell: @shell}).out)\n",
		"shell_list.slopp":  "@print(@import(\"" + spec(repoShell) + "\", [\"shell\"]).out)\n",
		"nohdr.slopp":       "@print(message!(@import(\"" + spec(repoNoHdr) + "\").out))\n",
		"nogrant.slopp":     "@print(message!(@import(\"" + spec(repoPkg) + "\")))\n",
		"ok_hdr.slopp":      "#: needs print, import:git:\n@print(@import(\"" + spec(repoPkg) + "\").val)\n",
	})

	// grant scope: shell profile has import:git:
	if code, out, errs := runCLIEnv(t, "shell", filepath.Join(project, "ok.slopp")); code != 0 || out != "pkg-ok\n" {
		t.Errorf("ok: %d %q %q", code, out, errs)
	}
	// A remote module is capped at safe without an explicit table, even when
	// the importer has shell; its #: needs shell fails.
	if code, _, errs := runCLIEnv(t, "shell", filepath.Join(project, "shell.slopp")); code != 1 || !strings.Contains(errs, "requires shell") {
		t.Errorf("shell without explicit table: %d %q", code, errs)
	}
	// An explicit record or list bypasses the safe cap; its header still narrows.
	if code, out, errs := runCLIEnv(t, "shell", filepath.Join(project, "shell_table.slopp")); code != 0 || out != "pkg\n\n" {
		t.Errorf("shell table: %d %q %q", code, out, errs)
	}
	if code, out, errs := runCLIEnv(t, "shell", filepath.Join(project, "shell_list.slopp")); code != 0 || out != "pkg\n\n" {
		t.Errorf("shell list: %d %q %q", code, out, errs)
	}
	// no header → safe only, even when the importer has shell
	code, out, errs := runCLIEnv(t, "shell", filepath.Join(project, "nohdr.slopp"))
	if code != 0 || !strings.Contains(out, "unknown capability: shell") {
		t.Errorf("nohdr: %d %q %q", code, out, errs)
	}
	// sandbox has no import:git: → not granted
	code, out, errs = runCLIEnv(t, "sandbox", filepath.Join(project, "nogrant.slopp"))
	if code != 0 || !strings.Contains(out, "not granted") {
		t.Errorf("nogrant: %d %q %q", code, out, errs)
	}
	// explicit narrow grant works
	code, out, errs = runCLIEnv(t, "safe", "--caps=print,import:git:"+fileURL(repoPkg), filepath.Join(project, "ok.slopp"))
	if code != 0 || out != "pkg-ok\n" {
		t.Errorf("narrow grant: %d %q %q", code, out, errs)
	}
}

func TestRemoteTransitiveAndHeaderless(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	base := t.TempDir()
	dep := filepath.Join(base, "dep")
	gitTestRepo(t, dep, "v1", map[string]string{"main.slopp": "{val: 5}\n"})
	mid := filepath.Join(base, "mid")
	gitTestRepo(t, mid, "v1", map[string]string{
		"main.slopp": "#: needs import:git:\nb = @import(\"git:" + fileURL(dep) + "@v1\")\n{val: b.val + 1}\n",
	})
	midNoHdr := filepath.Join(base, "midnohdr")
	gitTestRepo(t, midNoHdr, "v1", map[string]string{
		"main.slopp": "b = @import(\"git:" + fileURL(dep) + "@v1\")\n{val: b.val + 1}\n",
	})
	t.Setenv("SLOPP_CACHE_DIR", filepath.Join(t.TempDir(), "cache"))
	project := t.TempDir()
	midSpec := "git:" + fileURL(mid) + "@v1"
	depSpec := "git:" + fileURL(dep) + "@v1"
	writeTree(t, project, map[string]string{
		"main.slopp":     "#: needs print, import:git:\n@print(@import(\"" + midSpec + "\", {import: @import}).val)\n",
		"midnohdr.slopp": "@print(message!(@import(\"git:" + fileURL(midNoHdr) + "@v1\").val))\n",
	})
	code, out, errs := runCLIEnv(t, "shell", filepath.Join(project, "main.slopp"))
	if code != 0 || out != "6\n" {
		t.Fatalf("transitive: %d %q %q", code, out, errs)
	}
	data, err := os.ReadFile(filepath.Join(project, "slopp.lock"))
	if err != nil {
		t.Fatalf("lock: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Errorf("lock should record both repos, got %q", string(data))
	}
	for _, key := range []string{midSpec, depSpec} {
		if !strings.Contains(string(data), key+" ") {
			t.Errorf("lock missing %s: %q", key, string(data))
		}
	}
	// a headerless package can't import another repo
	code, out, errs = runCLIEnv(t, "shell", filepath.Join(project, "midnohdr.slopp"))
	if code != 0 || !strings.Contains(out, "not granted") {
		t.Errorf("headerless transitive: %d %q %q", code, out, errs)
	}
}

func TestRemoteCheckTreeAndTamper(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	base := t.TempDir()
	repo := filepath.Join(base, "pkg")
	commit := gitTestRepo(t, repo, "v1", map[string]string{"main.slopp": "#: needs print\n{val: 1}\n"})
	t.Setenv("SLOPP_CACHE_DIR", filepath.Join(t.TempDir(), "cache"))
	project := t.TempDir()
	spec := "git:" + fileURL(repo) + "@v1"
	writeTree(t, project, map[string]string{"main.slopp": "#: needs print, import:git:\n@print(@import(\"" + spec + "\").val)\n"})

	// check: no fetch, warns that the remote import is not locked
	code, out, errs := runCLIEnv(t, "shell", "check", filepath.Join(project, "main.slopp"))
	if code != 0 || !strings.Contains(errs, "warning: import") || !strings.Contains(errs, "not in slopp.lock") || !strings.Contains(errs, "--locked") {
		t.Errorf("check before lock: %d %q %q", code, out, errs)
	}
	if _, err := os.Stat(filepath.Join(project, "slopp.lock")); err == nil {
		t.Error("check wrote slopp.lock")
	}
	// run to lock it
	if code, _, errs := runCLIEnv(t, "shell", filepath.Join(project, "main.slopp")); code != 0 {
		t.Fatalf("run: %d %q", code, errs)
	}
	code, out, errs = runCLIEnv(t, "shell", "check", filepath.Join(project, "main.slopp"))
	if code != 0 || !strings.Contains(out, "(locked)") {
		t.Errorf("check after lock: %d %q %q", code, out, errs)
	}
	// tree shows the table each import received as well as lock state
	code, out, errs = runCLIEnv(t, "shell", "tree", filepath.Join(project, "main.slopp"))
	if code != 0 || !strings.Contains(out, "needs: print") || !strings.Contains(out, "(locked)") || !strings.Contains(out, "table: default") {
		t.Errorf("tree: %d %q %q", code, out, errs)
	}
	// tampered lock tree → failure on run
	lockPath := filepath.Join(project, "slopp.lock")
	bad := strings.Replace(strings.TrimSpace(readFileStr(t, lockPath)), " "+commit, " "+commit, 1)
	f := strings.Fields(bad)
	badLine := f[0] + " " + f[1] + " " + strings.Repeat("a", 40) + "\n"
	os.WriteFile(lockPath, []byte(badLine), 0o644)
	writeTree(t, project, map[string]string{"m.slopp": "#: needs print, import:git:\n@print(message!(@import(\"" + spec + "\")))\n"})
	_, out, _ = runCLIEnv(t, "shell", filepath.Join(project, "m.slopp"))
	if !strings.Contains(out, "slopp.lock") || !strings.Contains(out, "tree") {
		t.Errorf("tamper message: %q", out)
	}
}

func readFileStr(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
