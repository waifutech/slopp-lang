package slopp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClaimValidation(t *testing.T) {
	if err := ValidateClaim([]string{"fs", "http.serve", "host:import", "core"}); err != nil {
		t.Fatalf("valid claim rejected: %v", err)
	}
	err := ValidateClaim([]string{"fs", "htp"})
	if err == nil || !strings.Contains(err.Error(), `unknown claim token "htp"`) {
		t.Fatalf("typo accepted: %v", err)
	}
	var out, errb strings.Builder
	code := Main("safe", []string{"--conformance", "--claim=fs,htp"}, strings.NewReader(""), &out, &errb)
	if code != 2 || !strings.Contains(errb.String(), `slopp: --claim: unknown claim token "htp"`) {
		t.Fatalf("CLI unknown claim: code=%d err=%q", code, errb.String())
	}
}

func TestDefaultClaimDerivedFromProvidedTokens(t *testing.T) {
	claim := DefaultClaim()
	asSet := map[string]bool{}
	for _, tok := range claim {
		asSet[tok] = true
	}
	for _, want := range []string{
		"fs", "http", "http.serve", "proc", "proc.sh", "system",
		"host:cli", "host:repl", "host:fmt", "host:import",
	} {
		if !asSet[want] {
			t.Errorf("default claim lacks %s: %v", want, claim)
		}
	}

	withFamilies(t, "fs")
	claim = DefaultClaim()
	asSet = map[string]bool{}
	for _, tok := range claim {
		asSet[tok] = true
	}
	if !asSet["fs"] || !asSet["host:import"] {
		t.Errorf("fs-only build claim misses fs/host:import: %v", claim)
	}
	for _, gone := range []string{"http", "http.serve", "proc", "proc.sh"} {
		if asSet[gone] {
			t.Errorf("fs-only build claim overclaims %s: %v", gone, claim)
		}
	}

	withFamilies(t, "http.serve")
	claim = DefaultClaim()
	asSet = map[string]bool{}
	for _, tok := range claim {
		asSet[tok] = true
	}
	if !asSet["http.serve"] {
		t.Errorf("http.serve build claim misses subfeature: %v", claim)
	}
	if asSet["http"] {
		t.Errorf("http.serve-only build overclaims http family: %v", claim)
	}
}

func TestRequiresSidecars(t *testing.T) {
	read := func(name string) map[string]bool {
		t.Helper()
		b, err := os.ReadFile(filepath.Join("tests", name+".requires"))
		if err != nil {
			t.Fatal(err)
		}
		set := map[string]bool{}
		for _, tok := range splitTokens(string(b)) {
			set[tok] = true
		}
		return set
	}
	for _, name := range []string{
		"15u_bindall_ambiguous", "15v_bindall_builtin", "15w_bindall_nonliteral",
		"15zs_bare_import_no_root", "21_import", "23d_rest_and_bind_all",
		"23o_import_reload", "24k_import_caps", "25a_handles",
	} {
		if !read(name)["host:import"] {
			t.Errorf("%s lacks host:import", name)
		}
	}
	if !read("24l_test_matchers")["regex"] {
		t.Errorf("24l_test_matchers lacks regex")
	}
	for _, name := range []string{"23l_debug_prompt", "23m_breakpoint"} {
		req := read(name)
		if !req["host:cli"] || !req["host:repl"] {
			t.Errorf("%s needs host:cli and host:repl: %v", name, req)
		}
	}
	for _, name := range []string{"25e_serve", "25g_ws"} {
		if !read(name)["http.serve"] {
			t.Errorf("%s lacks http.serve", name)
		}
	}
	if !read("29_proc_shell")["proc.sh"] {
		t.Errorf("29_proc_shell lacks proc.sh")
	}
	for _, name := range []string{"30a_net_scope_wildcard", "30b_net_reserved_name", "30c_net_connect_explicit_port", "30f_max_steps", "30g_max_steps_usage"} {
		if !read(name)["host:cli"] {
			t.Errorf("%s lacks host:cli", name)
		}
	}
}
