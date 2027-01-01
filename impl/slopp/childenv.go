package slopp

import (
	"os"
	"regexp"
	"sort"
	"strings"
)

var childEnvKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// mergeChildEnv applies an env options record to the inherited environment.
// Values must be text; nil unsets the variable; keys are shell identifiers
// and values may not contain NUL. op is "@shell" or "@proc.start".
func mergeChildEnv(op string, base []string, rec *VRecord) ([]string, *VFailure) {
	merged := map[string]string{}
	for _, kv := range base {
		if i := strings.IndexByte(kv, '='); i > 0 {
			merged[kv[:i]] = kv[i+1:]
		}
	}
	var bad *VFailure
	rec.each(func(k string, v Value) {
		if bad != nil {
			return
		}
		if !childEnvKeyRe.MatchString(k) {
			bad = NewFailure("%s: env key %s must match [A-Za-z_][A-Za-z0-9_]*", op, k)
			return
		}
		if _, isNil := v.(VNil); isNil {
			delete(merged, k)
			return
		}
		s, ok := v.(VString)
		if !ok {
			bad = NewFailure("%s: env %s must be text, got %s", op, k, article(v))
			return
		}
		if strings.IndexByte(string(s), 0) >= 0 {
			bad = NewFailure("%s: env %s must not contain a NUL byte", op, k)
			return
		}
		merged[k] = string(s)
	})
	if bad != nil {
		return nil, bad
	}
	keys := make([]string, 0, len(merged))
	for k := range merged {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+merged[k])
	}
	return out, nil
}

// inheritedEnv returns the current process environment (helper for tests).
func inheritedEnv() []string { return os.Environ() }
