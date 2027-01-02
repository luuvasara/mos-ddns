package main

import (
	"strings"
	"testing"
)

func cloudns(address string) Entry {
	return Entry{"provider": "cloudns", "domain": "home.example.org", "ip_version": "ipv4", "url": address}
}

const goodCloudns = "https://ipv4.cloudns.net/api/dynamicURL/?q=abcDEF123"

func TestClouDNSAddressIsChecked(t *testing.T) {
	with := func(key string, value any) Entry { e := cloudns(goodCloudns); e[key] = value; return e }
	for name, c := range map[string]struct {
		in   Entry
		want string
	}{
		"two commands":     {cloudns("wget -q " + goodCloudns + "; wget -q " + goodCloudns), "more than one"},
		"no address":       {cloudns("abcDEF123"), "begins with"},
		"http":             {cloudns(strings.Replace(goodCloudns, "https", "http", 1)), "begins with"},
		"another host":     {cloudns("https://ipv4.cloudns.net.example.org/api/dynamicURL/?q=a"), "begins with"},
		"no key":           {cloudns("https://ipv4.cloudns.net/api/dynamicURL/?q="), "key after"},
		"an address in it": {cloudns(goodCloudns + "&ip=8.8.8.8"), "take ip= out"},
		"two names":        {with("domain", "a.example.org,b.example.org"), "one record"},
		"the other family": {with("ip_version", "ipv6"), "choose IPv4"},
		"either family":    {with("ip_version", "ipv4 or ipv6"), "choose IPv4"},
	} {
		if _, err := merge(nil, c.in); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	e, err := merge(nil, cloudns("'"+goodCloudns+"&proxy=1&notify=1'"))
	if err != nil || e["url"] != goodCloudns || e["notify"] != true || e["update_fo_main_ip"] == true {
		t.Errorf("control: %v %v", e, err)
	}
	// The commands ClouDNS shows, and the way they are quoted in its users' posts.
	for _, command := range []string{
		"wget -q --read-timeout=0.0 --waitretry=5 --tries=400 --background " + goodCloudns,
		"curl '" + goodCloudns + "&proxy=1'",
		goodCloudns + "&ip=<custom-ip>",
		`wget -q "` + goodCloudns + `"`,
		`https://ipv4.cloudns.net/api/dynamicURL/?q="abcDEF123"`,
	} {
		if got, err := merge(nil, cloudns(command)); err != nil || got["url"] != goodCloudns {
			t.Errorf("%s: %v %v", command, got, err)
		}
	}
	// A save that leaves the secret empty keeps the stored address.
	if e, err = merge(e, Entry{"provider": "cloudns", "domain": "home.example.org", "ip_version": "ipv4", "url": "", "notify": false}); err != nil || e["url"] != goodCloudns || e["notify"] != false {
		t.Errorf("kept: %v %v", e, err)
	}
}

func TestClouDNSIsHandedOverAsAnUpdateAddress(t *testing.T) {
	e := cloudns(goodCloudns)
	e["notify"], e["update_fo_main_ip"], e["ipv6_suffix"] = true, true, "::1/64"
	other := Entry{"provider": "desec", "domain": "a.example.org", "token": "tok-123456789"}
	out := forProgram([]Entry{other, e})
	if out[1]["provider"] != "custom" || out[1]["url"] != goodCloudns+"&notify=1&update_fo_main_ip=1" || out[1]["ipv4key"] != "ip" || out[1]["ipv6_suffix"] != "::1/64" {
		t.Errorf("handed over: %v", out[1])
	}
	if out[0]["provider"] != "desec" || e["provider"] != "cloudns" || e["url"] != goodCloudns {
		t.Errorf("changed: %v %v", out[0], e)
	}
}
