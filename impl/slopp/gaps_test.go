package slopp

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRegexFindCaps(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"find.slopp": `m = @regex.find("abc 123 x", "([a-z]+) (\\d+)")
@print(m.text)
@print([m.start, m.end, m.groups])
@print(@regex.find("no digits", "\\d+"))
@print(map(@regex.find_all("a1 b22 c333", "[a-z](\\d+)"), m -> [m.text, m.groups]))
u = @regex.find("héllo 42", "\\d+")
@print([u.start, u.end])
`,
	})
	code, out, errs := runCLIEnv(t, "safe", filepath.Join(dir, "find.slopp"))
	want := "abc 123\n[0, 7, [\"abc\", \"123\"]]\nnil\n[[\"a1\", [\"1\"]], [\"b22\", [\"22\"]], [\"c333\", [\"333\"]]]\n[6, 8]\n"
	if code != 0 || out != want {
		t.Errorf("regex.find: %d %q %q (want %q)", code, out, errs, want)
	}
}

func TestTimeFormatOptions(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"tf.slopp": `@print(@time.format(1700000000, "YYYY-MM-DD HH:mm"))
@print(@time.format(1700000000, "YYYY-MM-DD HH:mm", {utc_offset: 120}))
@print(@time.format(1700000000, "YYYY-MM-DD HH:mm", {utc_offset: -300}))
@print(@time.format(1700000000, "YYYY-MM-DD HH:mm", {utc_offset: 0}))
`,
		"tfl.slopp":   `@print(@time.format(1700000000, "YYYY", {local: true}) != "")`,
		"tfbad.slopp": `@print(@time.format(1700000000, "YYYY", {nope: 1}))`,
	})
	code, out, errs := runCLIEnv(t, "safe", filepath.Join(dir, "tf.slopp"))
	want := "2023-11-14 22:13\n2023-11-15 00:13\n2023-11-14 17:13\n2023-11-14 22:13\n"
	if code != 0 || out != want {
		t.Errorf("time.format offsets: %d %q %q", code, out, errs)
	}
	if code, out, _ := runCLIEnv(t, "safe", filepath.Join(dir, "tfl.slopp")); code != 0 || out != "true\n" {
		t.Errorf("time.format local: %d %q", code, out)
	}
	if code, out, errs := runCLIEnv(t, "safe", filepath.Join(dir, "tfbad.slopp")); code == 0 || !strings.Contains(errs, "unknown option") {
		t.Errorf("time.format bad option: %d %q %q", code, out, errs)
	}
}

func TestFsUtimes(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"u.slopp": `@fs.save("` + dir + `/f.txt", "x")
@fs.utimes("` + dir + `/f.txt", 1000000000)
@print(@fs.stat("` + dir + `/f.txt").mtime)
`,
	})
	args := []string{"--caps=fs.save:" + dir + ",fs.utimes:" + dir + ",fs.stat:" + dir, filepath.Join(dir, "u.slopp")}
	code, out, errs := runCLIEnv(t, "safe", args...)
	if code != 0 || strings.TrimSpace(out) != "1000000000" {
		t.Errorf("fs.utimes: %d %q %q", code, out, errs)
	}
}

func TestHTTPMultipart(t *testing.T) {
	var got struct {
		sub, fileField, fileName, content string
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			http.Error(w, "bad form: "+err.Error(), 400)
			return
		}
		got.sub = r.FormValue("subfolder")
		f, hdr, err := r.FormFile("image")
		if err != nil {
			http.Error(w, "no file: "+err.Error(), 400)
			return
		}
		b, _ := io.ReadAll(f)
		got.fileField, got.fileName, got.content = "image", hdr.Filename, string(b)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"name":"up.png","subfolder":"comfy-gen"}`)
	}))
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "http://")
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"img.png": "PNGDATA\x00ok",
		"up.slopp": `r = @http.request("POST", "` + srv.URL + `/upload/image",
  {form: {subfolder: "comfy-gen", type: "input"}, files: {image: "` + dir + `/img.png"}})
@print(r.status)
@print(@json.parse(r.body).name)
`,
		"nofs.slopp": `@print(message!(@http.request("POST", "` + srv.URL + `/upload/image", {files: {image: "` + dir + `/img.png"}})))
`,
	})
	caps := "--caps=http.request:" + addr + ",fs.load:" + dir
	if code, out, errs := runCLIEnv(t, "safe", caps, filepath.Join(dir, "up.slopp")); code != 0 || out != "200\nup.png\n" {
		t.Fatalf("multipart upload: %d %q %q", code, out, errs)
	}
	if got.sub != "comfy-gen" || got.fileField != "image" || got.fileName != "img.png" || got.content != "PNGDATA\x00ok" {
		t.Errorf("server got %+v", got)
	}
	// without fs.load on the file the upload is refused
	code, out, errs := runCLIEnv(t, "safe", "--caps=http.request:"+addr, filepath.Join(dir, "nofs.slopp"))
	if code != 0 || !strings.Contains(out, "needs fs.load") {
		t.Errorf("upload without fs.load: %d %q %q", code, out, errs)
	}
	_ = os.Remove
}
