package slopp

import "testing"

func procCaps(t *testing.T, it *Interp, dir string) map[string]Value {
	t.Helper()
	names := map[string][]string{"shell": nil, "print": nil, "proc.start": nil, "sleep": nil, "json.encode": nil, "bytes.to_hex": nil, "bytes.from_hex": nil, "bytes.from_text": nil}
	if dir != "" {
		names["fs.save"] = []string{dir}
	}
	return capsOf(t, it, names)
}
