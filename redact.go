package main

import (
	"encoding/base64"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

func leaves(v any, out []string) []string {
	switch t := v.(type) {
	case string:
		if len(t) >= 3 {
			out = append(out, t)
		}
	case map[string]any:
		for _, x := range t {
			out = leaves(x, out)
		}
	case []any:
		for _, x := range t {
			out = leaves(x, out)
		}
	}
	return out
}

// secretsOf lists every secret value of the entries.
func secretsOf(entries []Entry) []string {
	out := []string{}
	for _, e := range entries {
		for k, v := range e {
			if !public(e, k) {
				out = leaves(v, out)
			}
		}
	}
	return out
}

var (
	userInURL  = regexp.MustCompile(`(https?://)[^/\s"?#]*@`)
	queryInURL = regexp.MustCompile(`(https?://[^\s"?]*)\?[^\s"]*`)
	colour     = regexp.MustCompile("\x1b\\[[0-9;]*m")
)

// redact takes every secret out of a line, in the forms a request carries it, and
// after that whatever stands as user or query in an address.
func redact(line string, entries []Entry) string {
	forms := []string{}
	secrets := secretsOf(entries)
	for _, s := range secrets {
		forms = append(forms, s, url.QueryEscape(s), url.PathEscape(s), base64.StdEncoding.EncodeToString([]byte(s)))
		for _, e := range entries {
			for _, u := range []string{str(e, "username"), str(e, "user"), str(e, "email"), ""} {
				forms = append(forms, base64.StdEncoding.EncodeToString([]byte(u+":"+s)))
			}
		}
	}
	slices.SortFunc(forms, func(a, b string) int { return len(b) - len(a) })
	line = colour.ReplaceAllString(line, "")
	for _, f := range forms {
		line = strings.ReplaceAll(line, f, "***")
	}
	line = userInURL.ReplaceAllString(line, "$1***@")
	return queryInURL.ReplaceAllString(line, "$1?***")
}
