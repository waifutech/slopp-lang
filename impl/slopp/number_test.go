package slopp

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestExactIntegerBoundaries(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"lit.slopp":   "@print(9007199254740993)\n@print(9007199254740993 + 1)\n@print(-9007199254740993 * 2)\n",
		"json.slopp":  "@print(@json.parse(\"9007199254740993\"))\n@print(@json.encode(9007199254740993))\n@print([@meta.number_kind(@json.parse(\"1000\")), @meta.number_kind(@json.parse(\"1e3\"))])\n",
		"num.slopp":   "@print(num(\"9007199254740993\") + 1)\n@print([@meta.number_kind(num(\"1000\")), @meta.number_kind(num(\"1e3\")), @meta.number_kind(num(\"1.5\"))])\n",
		"yaml.slopp":  "@print(@yaml.parse(\"id: 9007199254740993\").id)\n",
		"exp.slopp":   "@print([@meta.number_kind(1), @meta.number_kind(1.0), @meta.number_kind(1e3), @meta.number_kind(1e-3)])\n",
		"div.slopp":   "@print([div(7, 2), div(-7, 2), mod(-7, 2), mod(7, -2)])\n@print([floor(2.9), round(2.5), ceil(2.1), int(3.0)])\n",
		"bytes.slopp": "b = @bytes.from_hex(\"ffffffffffffffff\")\n@print(@bytes.read_num(b, 0, {type: \"u64\", endian: \"little\"}))\nc = @bytes.from_hex(\"0000000000000080\")\n@print(@bytes.read_num(c, 0, {type: \"i64\", endian: \"little\"}))\n@print(@bytes.to_hex(@bytes.write_num(@bytes.from_hex(\"0000000000000000\"), 0, 18446744073709551615, {type: \"u64\", endian: \"little\"})))\n",
		"fmt.slopp":   "@print(format(123, 2))\n",
		"lossy.slopp": "@print(message!(9007199254740993 + 0.0))\n",
	})
	for _, c := range []struct{ file, want string }{
		{"lit.slopp", "9007199254740993\n9007199254740994\n-18014398509481986\n"},
		{"json.slopp", "9007199254740993\n9007199254740993\n[\"int\", \"float\"]\n"},
		{"num.slopp", "9007199254740994\n[\"int\", \"float\", \"float\"]\n"},
		{"yaml.slopp", "9007199254740993\n"},
		{"exp.slopp", "[\"int\", \"float\", \"float\", \"float\"]\n"},
		{"div.slopp", "[3, -4, 1, -1]\n[2, 3, 3, 3]\n"},
		{"bytes.slopp", "18446744073709551615\n-9223372036854775808\nffffffffffffffff\n"},
		{"fmt.slopp", "123.00\n"},
		{"lossy.slopp", "+: integer 9007199254740993 can't be represented exactly as a float\n"},
	} {
		if code, out, errs := runCLIEnv(t, "safe", filepath.Join(dir, c.file)); code != 0 || out != c.want {
			t.Errorf("%s: code=%d out=%q err=%q (want %q)", c.file, code, out, errs, c.want)
		}
	}
}

func TestDBValueExactInteger(t *testing.T) {
	v, fl := dbValue("db.query", "id", int64(9007199254740993))
	if fl != nil {
		t.Fatalf("db value: %v", fl)
	}
	iv, ok := v.(VInt)
	if !ok || iv.String() != "9007199254740993" {
		t.Errorf("db value = %#v", v)
	}
	if !strings.Contains(ToString(v), "9007199254740993") {
		t.Errorf("db value text = %q", ToString(v))
	}
}
