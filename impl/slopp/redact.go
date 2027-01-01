package slopp

import (
	"net/url"
	"regexp"
	"strings"
)

var secretQueryKey = regexp.MustCompile(`(?i)^(token|key|secret|sig|signature|password|auth)$`)

// redactURLText removes URL user info and replaces values of query
// parameters whose names look secret-bearing with "***".
func redactURLText(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || (u.User == nil && u.RawQuery == "") {
		return raw
	}
	u.User = nil
	q := u.Query()
	changed := false
	for k := range q {
		if secretQueryKey.MatchString(k) {
			q.Set(k, "***")
			changed = true
		}
	}
	if changed {
		u.RawQuery = q.Encode()
	}
	return u.String()
}

func redactURLInMessage(msg, raw string) string {
	r := redactURLText(raw)
	if r == raw {
		return msg
	}
	return strings.ReplaceAll(msg, raw, r)
}

func redactedRawURL(raw string) string { return redactURLText(raw) }
