package main

// ClouDNS gives every A and AAAA record an address of its own, and whoever calls it
// updates the record. ddns-updater has no such provider; its provider for any update
// address does the same, so an entry is handed to it in that form.
// https://www.cloudns.net/wiki/article/35/

import (
	"errors"
	"net/url"
	"slices"
	"strings"
)

// cloudnsSwitches are parameters of the address that are switches on the page.
var cloudnsSwitches = []string{"notify", "update_fo_main_ip"}

// takeCloudns checks an entry that comes from the page and brings its address into
// the one form that is stored: the record's key alone. Switches found in a pasted
// address are turned on.
func takeCloudns(e Entry) error {
	address, _, err := pastedAddress(str(e, "url"))
	if err != nil {
		return err
	}
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" ||
		strings.TrimSuffix(u.Path, "/") != "/api/dynamicURL" || (u.Host != "ipv4.cloudns.net" && u.Host != "ipv6.cloudns.net") {
		return errors.New("the Dynamic URL of ClouDNS begins with https://ipv4.cloudns.net/api/dynamicURL/?q= (ipv6 for an AAAA record): copy it from the record; the wget or curl command around it may stay")
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(query["q"]) != 1 || query.Get("q") == "" {
		return errors.New("the Dynamic URL of ClouDNS is not whole: the record's key after ?q= is missing")
	}
	if query.Has("ip") {
		return errors.New("take ip= out of the Dynamic URL: the address found is put there by itself")
	}
	if len(names(e)) != 1 {
		return errors.New("a Dynamic URL of ClouDNS belongs to one record: give one name, and add an entry for each further one")
	}
	if want, _, _ := strings.Cut(u.Host, "."); family(e) != want {
		return errors.New("this Dynamic URL of ClouDNS is the one of an " + map[string]string{"ipv4": "A record: choose IPv4", "ipv6": "AAAA record: choose IPv6"}[want] + " as the address family, or copy the address of the other record")
	}
	for _, key := range cloudnsSwitches {
		if query.Get(key) == "1" {
			e[key] = true
		}
	}
	u.Path, u.Fragment = "/api/dynamicURL/", ""
	u.RawQuery = url.Values{"q": query["q"]}.Encode()
	e["url"] = u.String()
	return nil
}

// programID is the provider an entry has for ddns-updater.
func programID(e Entry) string {
	id := str(e, "provider")
	if p, ok := providerByID(id); ok && p.As != "" {
		return p.As
	}
	return id
}

// forProgram gives the entries as ddns-updater knows them.
func forProgram(entries []Entry) []Entry {
	out := slices.Clone(entries)
	for i, e := range entries {
		if str(e, "provider") != "cloudns" {
			continue
		}
		address := str(e, "url")
		for _, key := range cloudnsSwitches {
			if e[key] == true {
				address += "&" + key + "=1"
			}
		}
		// ip= makes ClouDNS store the address found instead of the one the call comes from.
		out[i] = Entry{"provider": programID(e), "domain": e["domain"], "ip_version": e["ip_version"], "url": address,
			"ipv4key": "ip", "ipv6key": "ip", "success_regex": `^\s*OK\s*$`}
		if s := str(e, "ipv6_suffix"); s != "" {
			out[i]["ipv6_suffix"] = s
		}
	}
	return out
}
