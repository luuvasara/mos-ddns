package main

import (
	"strings"
	"testing"
)

func TestPastedUpdateAddress(t *testing.T) {
	entry := func(text string) Entry {
		return Entry{"provider": "custom", "domain": "home.example.org", "ip_version": "ipv4", "url": text, "success_regex": "OK"}
	}
	const plain = "https://dyn.example.org/u?host=home&key=a%2Bb"
	for text, want := range map[string][2]string{
		plain:                                             {plain, ""},
		"wget -q -O - '" + plain + "'":                    {plain, ""},
		`curl -s "` + plain + `"`:                         {plain, ""},
		plain + "&myip=__MYIP__":                          {plain, "myip"},
		"https://dyn.example.org/u?ip=%IP%&key=a":         {"https://dyn.example.org/u?key=a", "ip"},
		"https://dyn.example.org/u?ip=[IP]":               {"https://dyn.example.org/u", "ip"},
		"https://dyn.example.org/u?key=a&ip=<ipaddr>&x=1": {"https://dyn.example.org/u?key=a&x=1", "ip"},
		"https://me:pw@dyn.example.org/u?a=<ip6addr>":     {"https://me:pw@dyn.example.org/u", "a"},
	} {
		e, err := merge(nil, entry(text))
		if err != nil || str(e, "url") != want[0] || str(e, "ipv4key") != want[1] || str(e, "ipv6key") != want[1] {
			t.Errorf("%s: %v %v", text, e, err)
		}
	}
	for text, want := range map[string]string{
		"curl -u me:pw " + plain:                  "more than its address",
		"curl -sH 'X-Key: a' " + plain:            "more than its address",
		"curl -ualice:secret " + plain:            "more than its address",
		`curl https://dyn.example.org/u?a=1\&b=2`: "backslash",
		"https://dyn.example.org/u&ip=__MYIP__":   "cannot be put in place",
		"https://dyn.example.org/u?a=1#&ip=%IP%":  "cannot be put in place",
		"wget --post-data=a=1 " + plain:           "more than its address",
		plain + " " + plain:                       "more than one",
		"https://dyn.example.org/u/__MYIP__/a":    "cannot be put in place of __MYIP__",
		"http://dyn.example.org/u?a=1":            "begin with https",
		"dyn.example.org/u":                       "begin with https",
	} {
		if _, err := merge(nil, entry(text)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", text, err)
		}
	}
	// A parameter name that was given stays, and so does a stored address.
	e := entry(plain + "&myip=__MYIP__")
	e["ipv4key"] = "other"
	e, err := merge(nil, e)
	if err != nil || e["ipv4key"] != "other" || e["ipv6key"] != "myip" {
		t.Errorf("given name: %v %v", e, err)
	}
	if e, err = merge(e, entry("")); err != nil || str(e, "url") != plain {
		t.Errorf("kept: %v %v", e, err)
	}
}
