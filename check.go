package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"
)

var carrier = netip.MustParsePrefix("100.64.0.0/10")

var special = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("3fff::/20"),
	netip.MustParsePrefix("100::/64"), netip.MustParsePrefix("2001:2::/48"),
}

// reach is the label's short form of notPublic.
func reach(ip netip.Addr) string {
	ip = ip.Unmap()
	switch {
	case carrier.Contains(ip):
		return "shared address"
	case ip.IsPrivate():
		return "private address"
	case notPublic(ip) != "":
		return "no public address"
	}
	return ""
}

// notPublic says why an address cannot be reached from the internet, "" when it can.
func notPublic(ip netip.Addr) string {
	ip = ip.Unmap()
	switch {
	case carrier.Contains(ip):
		return "a carrier-grade NAT address: your provider shares one public address among customers, so DDNS cannot help"
	case ip.IsPrivate():
		return "a private address of a local network: nobody on the internet can reach it"
	case !ip.IsGlobalUnicast() || slices.ContainsFunc(special, func(p netip.Prefix) bool { return p.Contains(ip) }):
		return "not a public address"
	}
	return ""
}

var web = map[string][2]string{
	"ipify":     {"https://api.ipify.org", "https://api6.ipify.org"},
	"icanhazip": {"https://ipv4.icanhazip.com", "https://ipv6.icanhazip.com"},
	"ident":     {"https://v4.ident.me", "https://v6.ident.me"},
	"nnev":      {"https://ip4.nnev.de", "https://ip6.nnev.de"},
	"wtfismyip": {"https://ipv4.wtfismyip.com/text", "https://ipv6.wtfismyip.com/text"},
	"seeip":     {"https://ipv4.seeip.org", "https://ipv6.seeip.org"},
	"ipleak":    {"https://ipv4.ipleak.net/json", "https://ipv6.ipleak.net/json"},
}

var addressIn = regexp.MustCompile(`[0-9a-fA-F:.]{3,45}`)

// The server asked when DNS over TLS is chosen: OpenDNS, one of the two ddns-updater asks.
var (
	dnsServer4 = "208.67.222.222:853"
	dnsServer6 = "[2620:119:35::35]:853"
	dnsTLS     = &tls.Config{ServerName: "dns.opendns.com", MinVersion: tls.VersionTLS12}
)

// askDNS looks up the name that OpenDNS answers with the address of whoever asks.
func askDNS(ctx context.Context, v6 bool) (netip.Addr, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	tcp, family, server := "tcp4", "ip4", dnsServer4
	if v6 {
		tcp, family, server = "tcp6", "ip6", dnsServer6
	}
	resolver := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&tls.Dialer{Config: dnsTLS}).DialContext(ctx, tcp, server)
	}}
	ips, err := resolver.LookupNetIP(ctx, family, "myip.opendns.com.")
	if err != nil {
		return netip.Addr{}, "", err
	}
	for _, ip := range ips {
		if ip = ip.Unmap(); ip.Is6() == v6 {
			return ip, dnsTLS.ServerName, nil
		}
	}
	return netip.Addr{}, "", errors.New(dnsTLS.ServerName + " told no address")
}

// ask asks the chosen services in turn until one tells the public address.
func ask(ctx context.Context, chosen []string, v6 bool) (netip.Addr, string, error) {
	// An answer over plain http could be anybody's, so a redirect may not lead there.
	client := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || len(via) >= 10 {
			return errors.New("redirected away from https, or too often")
		}
		return nil
	}}
	err := errors.New("no address service is chosen")
	for _, name := range chosen {
		if name == "dns" {
			return askDNS(ctx, v6)
		}
		address, custom := strings.CutPrefix(name, "url:")
		if !custom {
			pair := web[name]
			address = pair[0]
			if v6 {
				address = pair[1]
			}
		}
		var req *http.Request
		var res *http.Response
		var body []byte
		if req, err = http.NewRequestWithContext(ctx, http.MethodGet, address, nil); err != nil || req.URL.Scheme != "https" {
			err = errors.New("not an https address")
			continue
		}
		if res, err = client.Do(req); err != nil {
			continue
		}
		body, err = io.ReadAll(io.LimitReader(res.Body, 1<<16))
		res.Body.Close()
		if err != nil {
			continue
		}
		// An error page may carry an address too, ex. the one it refused.
		if res.StatusCode != http.StatusOK {
			err = fmt.Errorf("%s answered %d", req.URL.Host, res.StatusCode)
			continue
		}
		for _, m := range addressIn.FindAllString(string(body), -1) {
			// ::ffff:192.0.2.1 is an IPv4 address in IPv6 spelling.
			if ip, parseErr := netip.ParseAddr(m); parseErr == nil && ip.Unmap().Is6() == v6 {
				return ip.Unmap(), req.URL.Host, nil
			}
		}
		err = fmt.Errorf("%s told no address", req.URL.Host)
	}
	return netip.Addr{}, "", err
}

func lookup(ctx context.Context, name string, v6 bool) ([]netip.Addr, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	network := "ip4"
	if v6 {
		network = "ip6"
	}
	// A wildcard is asked for by one name under it.
	ips, err := net.DefaultResolver.LookupNetIP(ctx, network, strings.Replace(name, "*", "mos-ddns-check", 1))
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
		return nil, nil
	}
	for i := range ips {
		ips[i] = ips[i].Unmap()
	}
	return ips, err
}

func list(ips []netip.Addr) string {
	s := []string{}
	for _, ip := range ips {
		s = append(s, ip.String())
	}
	return strings.Join(s, ", ")
}

// check looks at what there would be to send, and sends and writes nothing.
func check(ctx context.Context, entries []Entry, o Options, ask askFunc, lookup lookupFunc) []verdict {
	out := []verdict{}
	type answer struct {
		ip   netip.Addr
		from string
		err  error
	}
	asked := map[bool]answer{}
	stopped := loadState()
	for _, e := range entries {
		p, _ := providerByID(str(e, "provider"))
		for _, name := range names(e) {
			v6 := family(e) == "ipv6"
			a, ok := asked[v6]
			if !ok {
				chosen := o.V4
				if v6 {
					chosen = o.V6
				}
				if o.Source == "dns" {
					chosen = []string{"dns"} // the web services were not chosen: they are not told
				}
				a.ip, a.from, a.err = ask(ctx, chosen, v6)
				asked[v6] = a
			}
			v := verdict{Name: name, Family: family(e), Asked: a.from}
			holds, lookupErr := lookup(ctx, name, v6)
			v.Holds = list(holds)
			if a.err != nil {
				v.Would, v.Warning = "cannot tell: the public address was not found ("+a.err.Error()+")", true
			} else {
				v.Public = a.ip.String()
				switch why := notPublic(a.ip); {
				case why != "":
					v.Reach = reach(a.ip)
					v.Would, v.Warning = "the address found is "+why+"; change the address service or leave DDNS off", true
				case stopped.Entries[hashOf(e)].Stopped:
					v.Would, v.Warning = "nothing: updating is stopped after a refusal", true
				case lookupErr != nil:
					v.Would, v.Warning = "cannot tell: the name could not be looked up", true
				case e["proxied"] == true:
					v.Would = "the name leads to Cloudflare; the program compares with what it sent last"
				case slices.Contains(holds, a.ip):
					v.Would = "nothing: the name already holds this address"
				default:
					v.Would = "would send " + v.Public + " to " + p.Name
				}
			}
			out = append(out, v)
		}
	}
	return out
}

func parseAddr(s string) (netip.Addr, error) { return netip.ParseAddr(s) }
