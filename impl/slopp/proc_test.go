//go:build unix

package slopp

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestProcWaitRecord(t *testing.T) {
	it := NewInterp(500_000, 100)
	src := `
p = @proc.start(["sh", "-c", "echo hi; echo err >&2; exit 3"])
r = @proc.wait(p)
@print(@json.encode({running: r.running, code: r.code, signal: r.signal, stdout: r.stdout, stderr: r.stderr, clipped: r.clipped}))
`
	out, err := runWith(t, it, procCaps(t, it, ""), src)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"running":false,"code":3,"signal":null,"stdout":"hi\n","stderr":"err\n","clipped":false}` + "\n"
	if out != want {
		t.Fatalf("got %q want %q", out, want)
	}
}

func TestProcPollTimeoutKill(t *testing.T) {
	it := NewInterp(500_000, 100)
	src := `
p = @proc.start(["sleep", "30"])
r0 = @proc.wait(p, {timeout: 0})
r1 = @proc.wait(p, {timeout: 0.15})
@print(str(r0.running) + " " + str(r1.running))
@print(str(@proc.kill(p, {signal: "TERM"})))
r2 = @proc.wait(p, {timeout: 5})
@print(str(r2.running) + " " + str(r2.signal) + " " + str(r2.code))
@print(str(@proc.kill(p)))
@print(message!(@proc.kill(p, {signal: "USR1"})))
`
	out, err := runWith(t, it, procCaps(t, it, ""), src)
	if err != nil {
		t.Fatal(err)
	}
	want := "true true\nnil\nfalse TERM nil\nnil\nproc.kill: unknown signal \"USR1\" (use TERM, KILL, INT or HUP)\n"
	if out != want {
		t.Fatalf("got %q want %q", out, want)
	}
}

func TestProcKillsGrandchildren(t *testing.T) {
	it := NewInterp(500_000, 100)
	src := `
p = @proc.start(["sh", "-c", "sleep 30 & echo $!; wait"])
@sleep(0.2)
@proc.kill(p)
r = @proc.wait(p, {timeout: 5})
@print(str(r.signal))
`
	out, err := runWith(t, it, procCaps(t, it, ""), src)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out) != "TERM" {
		t.Fatalf("got %q", out)
	}
}

func TestProcEnvStdinFiles(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, "out.txt")
	merged := filepath.Join(dir, "both.txt")
	it := NewInterp(500_000, 100)
	src := `
p = @proc.start(["sh", "-c", "printf \"%s:\" \"$FOO\"; cat"], {env: {FOO: "bar"}, stdin: "xyz", stdout: "` + outPath + `"})
r = @proc.wait(p)
@print(str(r.code) + " " + str(r.stdout) + " " + str(r.clipped))
q = @proc.start(["sh", "-c", "echo o; echo e >&2"], {stdout: "` + merged + `", stderr: "` + merged + `"})
@proc.wait(q)
@print("done")
`
	out, err := runWith(t, it, procCaps(t, it, dir), src)
	if err != nil {
		t.Fatal(err)
	}
	if out != "0 nil false\ndone\n" {
		t.Fatalf("out %q", out)
	}
	data, err := os.ReadFile(outPath)
	if err != nil || string(data) != "bar:xyz" {
		t.Fatalf("file %q %v", data, err)
	}
	data, err = os.ReadFile(merged)
	if err != nil || string(data) != "o\ne\n" {
		t.Fatalf("merged %q %v", data, err)
	}
}

func TestProcStdoutNeedsFsSave(t *testing.T) {
	dir := t.TempDir()
	it := NewInterp(500_000, 100)
	src := `p = @proc.start(["echo", "x"], {stdout: "` + filepath.Join(dir, "a.txt") + `"})
@print(p.pid)`
	_, err := runWith(t, it, procCaps(t, it, ""), src)
	if err == nil || !strings.Contains(err.Error(), "fs.save") {
		t.Fatalf("err %v", err)
	}
	it2 := NewInterp(500_000, 100)
	other := t.TempDir()
	_, err = runWith(t, it2, procCaps(t, it2, other), src)
	if err == nil || !strings.Contains(err.Error(), "fs.save") {
		t.Fatalf("outside scope err %v", err)
	}
}

func TestProcStartNeedsShell(t *testing.T) {
	it := NewInterp(500_000, 100)
	_, err := runWith(t, it, capsOf(t, it, map[string][]string{"proc.start": nil}), `p = @proc.start(["true"])
@print(p.pid)`)
	if err == nil || !strings.Contains(err.Error(), "unknown capability: proc.start") && !strings.Contains(err.Error(), "needs the shell grant") {
		t.Fatalf("err %v", err)
	}
	code, _, errs := cli("--profile=none", "--caps=proc.start", "caps")
	if code != 2 || !strings.Contains(errs, "comes with the shell grant") {
		t.Fatalf("--caps=proc.start: %d %q", code, errs)
	}
	code, _, errs = cli("--caps=proc.wait", "caps")
	if code != 2 || !strings.Contains(errs, "needs no grant") {
		t.Fatalf("--caps=proc.wait: %d %q", code, errs)
	}
	if code, out, _ := cli("caps"); code != 0 || strings.Contains(out, "proc.start") {
		t.Fatalf("safe profile must not list proc.start: %d %q", code, out)
	}
	if code, out, _ := cli("--profile=shell", "caps"); code != 0 || !strings.Contains(out, "proc.start") {
		t.Fatalf("shell profile should list proc.start: %d %q", code, out)
	}
}

func TestProcAttachedDiesAtScriptEnd(t *testing.T) {
	it := NewInterp(500_000, 100)
	out, err := runWith(t, it, procCaps(t, it, ""), `
p = @proc.start(["sleep", "30"])
@print(str(@proc.wait(p, {timeout: 0}).pid))
`)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(out))
	if pid <= 0 {
		t.Fatalf("pid %q", out)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("attached pid %d still alive after script end", pid)
}

func TestProcDetachedSurvives(t *testing.T) {
	it := NewInterp(500_000, 100)
	out, err := runWith(t, it, procCaps(t, it, ""), `
p = @proc.start(["sleep", "5"], {detached: true})
@print(str(@proc.wait(p, {timeout: 0}).pid))
@print(@json.encode(@proc.wait(p, {timeout: 0}).stdout))
`)
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`^(\d+)\n`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("out %q", out)
	}
	pid, _ := strconv.Atoi(m[1])
	defer syscall.Kill(-pid, syscall.SIGKILL)
	time.Sleep(100 * time.Millisecond)
	if syscall.Kill(pid, 0) != nil {
		t.Fatalf("detached pid %d died with the script (out %q)", pid, out)
	}
	if !strings.HasSuffix(out, "null\n") {
		t.Fatalf("detached capture should be nil: %q", out)
	}
}

func TestProcTailClipped(t *testing.T) {
	it := NewInterp(2_000_000, 100)
	src := `
p = @proc.start(["sh", "-c", "yes x | head -c 1500000"])
r = @proc.wait(p, {timeout: 10})
@print(str(r.running) + " " + str(length(r.stdout)) + " " + str(r.clipped))
`
	out, err := runWith(t, it, procCaps(t, it, ""), src)
	if err != nil {
		t.Fatal(err)
	}
	if out != "false 1048576 true\n" {
		t.Fatalf("got %q", out)
	}
}

func TestProcBadArgs(t *testing.T) {
	it := NewInterp(500_000, 100)
	out, err := runWith(t, it, procCaps(t, it, ""), `
@print(message!(@proc.start([])))
@print(message!(@proc.start(["definitely-not-a-real-program-xyz"])))
@print(message!(@proc.wait(42)))
@print(message!(@proc.start(["true"], {bogus: 1})))
`)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"argv list is empty", "definitely-not-a-real-program-xyz", "needs a process from @proc.start", "unknown option bogus"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
}
