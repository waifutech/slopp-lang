package slopp

import (
	"regexp"
	"runtime"
	"strings"
)

var winPathRe = regexp.MustCompile(`"[A-Za-z]:\\[^"]*"`)

// slashWindowsPaths rewrites Windows drive paths embedded in test source
// strings to forward slashes, so Slopp sees "C:/..." rather than invalid
// backslash escapes. It is a no-op on other platforms.
func slashWindowsPaths(s string) string {
	if runtime.GOOS != "windows" {
		return s
	}
	return winPathRe.ReplaceAllStringFunc(s, func(m string) string {
		return strings.ReplaceAll(m, `\`, `/`)
	})
}
