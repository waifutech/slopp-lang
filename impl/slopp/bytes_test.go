package slopp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func safeCaps(t *testing.T, it *Interp) map[string]Value {
	t.Helper()
	tbl, err := ResolveCaps("safe", CapFlags{})
	if err != nil {
		t.Fatal(err)
	}
	caps, err := tbl.Build(it)
	if err != nil {
		t.Fatal(err)
	}
	return caps
}

func TestBytesBasics(t *testing.T) {
	it := NewInterp(500_000, 100)
	src := `
a = @bytes.from_text("hi")
@print(@meta.type(a) + " " + str(length(a)) + " " + str(string?(a)) + " " + str(bytes?(a)))
@print(str(a))
@print(@bytes.to_hex(a) + " " + @bytes.to_base64(a) + " " + @bytes.to_text(a))
@print(str(a == @bytes.from_text("hi")) + " " + str(a == @bytes.from_text("ho")))
b = @bytes.from_base64("AAEC/w==")
@print(@bytes.to_hex(b))
@print(join(map(@bytes.to_list(b), x -> str(x)), ","))
c = @bytes.from_hex("00ff10")
@print(@bytes.to_hex(@bytes.slice(c, 1, 3)) + " " + str(@bytes.find(c, @bytes.from_hex("ff"))) + " " + str(@bytes.find(c, @bytes.from_hex("ee"))))
@print(@bytes.to_hex(@bytes.concat([@bytes.from_hex("00"), @bytes.from_hex("ff")])))
@print(@bytes.to_hex(@bytes.of([1, 2, 3, 255])))
@print(@bytes.to_hex(@bytes.from_hex("")))
`
	out, err := runWith(t, it, safeCaps(t, it), src)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"bytes 2 false true",
		"<bytes 2>",
		"6869 aGk= hi",
		"true false",
		"000102ff",
		"0,1,2,255",
		"ff10 1 nil",
		"00ff",
		"010203ff",
		"",
	}, "\n") + "\n"
	if out != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}
}

func TestBytesNumbers(t *testing.T) {
	it := NewInterp(500_000, 100)
	src := `
w = @bytes.write_num(@bytes.from_hex("00000000"), 0, 305419896, {type: "u32", endian: "big"})
@print(@bytes.to_hex(w))
@print(str(@bytes.read_num(w, 0, {type: "u32", endian: "big"})))
@print(str(@bytes.read_num(@bytes.from_hex("3412"), 0, {type: "u16", endian: "little"})))
@print(str(@bytes.read_num(@bytes.from_hex("fb"), 0, {type: "i8"})))
f = @bytes.read_num(@bytes.from_hex("0100c07f"), 0, {type: "f32", endian: "little"})
@print(@bytes.to_hex(@bytes.write_num(@bytes.from_hex("00000000"), 0, f, {type: "f32", endian: "little"})))
@print(@bytes.to_hex(@bytes.write_num(@bytes.from_hex("0000000000000000"), 0, @bytes.read_num(@bytes.from_hex("000000000000f03f"), 0, {type: "f64", endian: "little"}), {type: "f64", endian: "little"})))
`
	out, err := runWith(t, it, safeCaps(t, it), src)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"12345678",
		"305419896",
		"4660",
		"-5",
		"0100c07f",
		"000000000000f03f",
	}, "\n") + "\n"
	if out != want {
		t.Fatalf("got %q\nwant %q", out, want)
	}
}

func TestBytesFailures(t *testing.T) {
	it := NewInterp(500_000, 100)
	src := `
x = @bytes.from_text("v={@bytes.from_text("b")}")
@print(message!(x))
@print(message!(@json.encode(@bytes.from_text("x"))))
@print(message!(@yaml.encode(@bytes.from_text("x"))))
@print(message!((@bytes.from_text("a") + @bytes.from_text("b"))))
@print(message!(@bytes.from_hex("zz")))
@print(message!(@bytes.from_base64("!!")))
@print(message!(@bytes.of([1, 2, 300])))
@print(message!(@bytes.slice(@bytes.from_text("abc"), 2, 9)))
@print(message!(@bytes.to_text(@bytes.from_hex("ff"))))
@print(@bytes.to_text(@bytes.from_hex(replace("ff68 69", " ", "")), {lossy: true}))
@print(message!(@bytes.read_num(@bytes.from_text("ab"), 1, {type: "u16", endian: "little"})))
@print(message!(@bytes.read_num(@bytes.from_text("ab"), 0, {type: "u128"})))
@print(message!(@bytes.write_num(@bytes.from_text("ab"), 0, 300, {type: "u8"})))
@print(message!(@bytes.find(@bytes.from_text("abc"), @bytes.from_text("b"), {from: 9})))
`
	out, err := runWith(t, it, safeCaps(t, it), src)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"bytes can't go into text; use bytes.to_text or bytes.to_base64",
		"json.encode: cannot encode bytes; use bytes.to_base64",
		"yaml.encode: cannot encode bytes; use bytes.to_base64",
		"+ needs two numbers or two strings, got bytes and bytes",
		"bytes.from_hex: not valid hex",
		"bytes.from_base64: not valid base64",
		"items must be whole numbers 0..255",
		"bytes.slice: needs 0 <= from <= to <= 3",
		"not valid UTF-8 text",
		"\uFFFDhi",
		"bytes.read_num: offset 1 + 2 bytes exceeds length 2",
		"unknown number type \"u128\"",
		"u8 needs a whole number in 0..255, got 300",
		"bytes.find: from must be 0..3, got 9",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
}

func TestBytesFilesAndHash(t *testing.T) {
	dir := t.TempDir()
	it := NewInterp(500_000, 100)
	p := filepath.Join(dir, "data.bin")
	ops := `
@fs.save("` + p + `", @bytes.from_hex("000102ff"))
a = @fs.load("` + p + `", {raw: true, offset: 1, length: 2})
@print(@bytes.to_hex(a))
b = @fs.load("` + p + `", {raw: true, offset: 2})
@print(@bytes.to_hex(b))
c = @fs.load("` + p + `", {raw: true, offset: 10})
@print(str(length(c)))
@print(@bytes.to_hex(@fs.load("` + p + `", {raw: true})))
@print(message!(@fs.load("` + p + `", {offset: 1})))
@print(str(@hash.sha256(@bytes.from_hex("00")) == @hash.sha256(@bytes.to_text(@bytes.from_hex("00")))))
s = @store()
@store.set(s, "k", @bytes.from_hex("beef"))
@print(@bytes.to_hex(@store.get(s, "k")))
@print(message!(@json.encode({k: @bytes.from_hex("beef")})))
`
	caps := safeCaps(t, it)
	for _, c := range []struct {
		n string
		s []string
	}{{"fs.load", []string{dir}}, {"fs.save", []string{dir}}} {
		v, err := it.NewCapability(c.n, c.s)
		if err != nil {
			t.Fatal(err)
		}
		caps[c.n] = v
	}
	out, err := runWith(t, it, caps, ops)
	if err != nil {
		t.Fatal(err)
	}
	want := "0102\n02ff\n0\n000102ff\nfs.load: offset and length need raw: true (bytes, so characters can't be cut in half)\ntrue\nbeef\njson.encode: cannot encode bytes; use bytes.to_base64\n"
	if out != want {
		t.Fatalf("got %q\nwant %q", out, want)
	}
	data, _ := os.ReadFile(p)
	if string(data) != "\x00\x01\x02\xff" {
		t.Fatalf("file %q", data)
	}
}

func TestBytesProfiles(t *testing.T) {
	it := NewInterp(500_000, 100)
	caps := safeCaps(t, it)
	if caps["bytes.from_text"] == nil || caps["bytes.read_num"] == nil {
		t.Fatal("safe profile must include @bytes.*")
	}
	code, out, _ := cli("caps")
	if code != 0 || !strings.Contains(out, "bytes.to_base64") {
		t.Fatalf("caps output: %d %q", code, out)
	}
	code, out, _ = cli("--profile=none", "--caps=bytes.from_base64", "caps")
	if code != 0 || !strings.Contains(out, "bytes.from_base64") {
		t.Fatalf("bytes caps are grantable by name: %d %q", code, out)
	}
	code, _, errs := cli("--profile=none", "--caps=bytes.nope", "caps")
	if code != 2 || !strings.Contains(errs, "unknown capability") {
		t.Fatalf("unknown bytes cap: %d %q", code, errs)
	}
}

func TestBytesNewMathAndAccess(t *testing.T) {
	it := NewInterp(500_000, 100)
	src := `
c = @bytes.from_hex("89504e47")
@print(str(@bytes.at(c, 0)) + " " + str(@bytes.at(c, 3)) + " " + str(@bytes.starts_with?(c, @bytes.from_hex("8950"))) + " " + str(@bytes.starts_with?(@bytes.from_hex("89"), @bytes.from_hex("8950"))))
@print(message!(@bytes.at(c, 9)))
@print(message!(@bytes.read_num(c, 0, {type: "u32"})))
@print(message!(@bytes.read_num(c, 0)))
@print(str(@bytes.read_num(@bytes.from_hex("05"), 0, {type: "u8", endian: "big"})))
f = @bytes.write_num(@bytes.from_hex("0000"), 0, 1.5, {type: "f16", endian: "little"})
@print(@bytes.to_hex(f) + " " + str(@bytes.read_num(f, 0, {type: "f16", endian: "little"})))
b = @bytes.write_num(@bytes.from_hex("0000"), 0, 1 + 1 / 256 + 1 / 1073741824, {type: "bf16", endian: "big"})
@print(@bytes.to_hex(b))
@print(message!(@bytes.write_num(@bytes.from_hex("0000"), 0, 65520, {type: "f16", endian: "little"})))
@print(@bytes.to_hex(@bytes.write_num(@bytes.from_hex("0000"), 0, 65504, {type: "f16", endian: "big"})))
@print(@bytes.to_hex(@bytes.write_num(@bytes.from_hex("0000"), 0, @bytes.read_num(@bytes.from_hex("0000"), 0, {type: "f16", endian: "big"}), {type: "f16", endian: "big"})))
`
	out, err := runWith(t, it, safeCaps(t, it), src)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"137 71 true false",
		"bytes.at: index 9 is out of range (0..3)",
		`bytes.read_num: u32 needs endian ("little", "big" or "native")`,
		"bytes.read_num: needs type (",
		"5",
		"003e 1.5",
		"3f81",
		"rounds to infinity",
		"7bff",
		"0000",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
}

func TestBytesBase64AndLossy(t *testing.T) {
	it := NewInterp(500_000, 100)
	src := `
@print(@bytes.to_hex(@bytes.from_base64("aGVs\nbG8=")))
@print(message!(@bytes.from_base64("aGVs bG8=")))
u = @bytes.to_base64(@bytes.from_hex("fbff"), {url: true})
@print(u + " " + @bytes.to_hex(@bytes.from_base64(u, {url: true})))
@print(@bytes.to_hex(@bytes.from_base64("-_8=", {url: true})))
t1 = @bytes.to_text(@bytes.from_hex("8080"), {lossy: true})
@print(@bytes.to_hex(@bytes.from_text(t1)))
t2 = @bytes.to_text(@bytes.from_hex("f0288c28"), {lossy: true})
@print(@bytes.to_hex(@bytes.from_text(t2)))
`
	out, err := runWith(t, it, safeCaps(t, it), src)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"68656c6c6f",
		"bytes.from_base64: not valid base64: illegal base64 data at input byte 4",
		"-_8 fbff",
		"fbff",
		"efbfbdefbfbd",
		"efbfbd28efbfbd28",
	}, "\n") + "\n"
	if out != want {
		t.Fatalf("got %q\nwant %q", out, want)
	}
}

func TestBytesPrintAndPreview(t *testing.T) {
	it := NewInterp(500_000, 100)
	src := `
@print(@bytes.from_hex("89504e47"))
@print(@bytes.from_hex("89504e47"), {bytes: "hex"})
@print({k: @bytes.from_hex("000102")}, {bytes: "hex"})
@print(@bytes.from_hex("00112233445566778899"), {bytes: "hex"})
@print(@bytes.from_hex("68656c6c6f"), {bytes: "base64"})
@print(@bytes.from_hex("00"), {bytes: "none"})
@print(message!(@print(1, {bytes: "raw"})))
`
	out, err := runWith(t, it, safeCaps(t, it), src)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"<bytes 4>",
		"<bytes 4 hex 89504e47>",
		"{k: <bytes 3 hex 000102>}",
		"<bytes 10 hex 0011223344556677…>",
		"<bytes 5 base64 aGVsbG8>",
		"<bytes 1>",
		`@print: bytes must be "hex", "base64" or "none"`,
	}, "\n") + "\n"
	if out != want {
		t.Fatalf("got %q\nwant %q", out, want)
	}
	if got := PreviewString(VBytes{b: []byte("hi")}); got != "<bytes 2 hex 6869>" {
		t.Fatalf("preview %q", got)
	}
	if got := ToString(VBytes{b: []byte("hi")}); got != "<bytes 2>" {
		t.Fatalf("hidden %q", got)
	}
}

func TestChargeSizeThresholds(t *testing.T) {
	it := NewInterp(500_000, 100)
	c := &Ctx{It: it}
	start := it.steps
	chargeSize(c, 0)
	chargeSize(c, 65536)
	if it.steps != start {
		t.Fatalf("small values must be free: %d -> %d", start, it.steps)
	}
	chargeSize(c, 65537)
	if it.steps != start+3 {
		t.Fatalf("65537 bytes should cost 3 steps, got %d", it.steps-start)
	}
	it.steps = 0
	chargeSize(c, 1<<20)
	if it.steps != 17 {
		t.Fatalf("1 MiB should cost 17 steps, got %d", it.steps)
	}
}

func TestBytesNativeEndian(t *testing.T) {
	it := NewInterp(500_000, 100)
	src := `
w = @bytes.write_num(@bytes.from_hex("0000"), 0, 258, {type: "u16", endian: "native"})
@print(str(@bytes.read_num(w, 0, {type: "u16", endian: "native"})))
@print(@bytes.to_hex(w))
@print(str(@bytes.read_num(@bytes.from_hex("05"), 0, {type: "u8", endian: "native"})))
`
	out, err := runWith(t, it, safeCaps(t, it), src)
	if err != nil {
		t.Fatal(err)
	}
	wantHex := "0201"
	if nativeBigEndian {
		wantHex = "0102"
	}
	want := "258\n" + wantHex + "\n5\n"
	if out != want {
		t.Fatalf("got %q want %q", out, want)
	}
}
