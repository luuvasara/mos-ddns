package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"
)

// sandbox points every path at a throwaway folder.
func sandbox(t *testing.T) {
	t.Helper()
	d := t.TempDir()
	// The program's user has to pass through to its folder, as it does through /run.
	for _, up := range []string{filepath.Dir(d), d} {
		if err := os.Chmod(up, 0o711); err != nil {
			t.Fatal(err)
		}
	}
	oldP, oldR, oldS := pluginDir, runDir, socket
	pluginDir, runDir, socket = filepath.Join(d, "stick"), filepath.Join(d, "run"), filepath.Join(d, "notify.sock")
	t.Cleanup(func() { pluginDir, runDir, socket = oldP, oldR, oldS })
}

// made returns a made-up secret that cannot be mistaken for anything else.
func made(provider, field string) string { return "SECRET-" + provider + "-" + field + "-zq9w7x" }

func entryFor(p Provider) Entry {
	e := Entry{"provider": p.ID, "domain": "home.example.org"}
	for _, f := range p.Fields {
		switch f.Type {
		case "secret":
			e[f.Key] = made(p.ID, f.Key)
		case "json":
			e[f.Key] = map[string]any{"type": "service_account", "private_key": made(p.ID, f.Key)}
		case "bool":
			e[f.Key] = true
		case "number":
			e[f.Key] = float64(600)
		default:
			e[f.Key] = "plain-" + f.Key
		}
	}
	return e
}

func TestNoSecretLeavesForAnyProvider(t *testing.T) {
	list := providers()
	if len(list) < 50 {
		t.Fatalf("providers: %d", len(list))
	}
	for _, p := range list {
		e := entryFor(p)
		e["undocumented_field"] = made(p.ID, "undocumented")
		shown, err := json.Marshal(view([]Entry{e}))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(shown), "SECRET-") {
			t.Errorf("%s: the page would get a secret: %s", p.ID, shown)
		}
		// Control: the public fields do arrive.
		if !strings.Contains(string(shown), "home.example.org") {
			t.Errorf("%s: no name in the view", p.ID)
		}
		for _, s := range secretsOf([]Entry{e}) {
			line := "ERROR get https://u:p@api.example/update?k=" + s + ": " + s + " refused"
			if got := redact(line, []Entry{e}); strings.Contains(got, s) || !strings.Contains(got, "refused") {
				t.Errorf("%s: redact gave %q", p.ID, got)
			}
		}
		if len(secretsOf([]Entry{e})) == 0 {
			t.Errorf("%s: no secret known", p.ID)
		}
	}
}

func TestRedactEncodedForms(t *testing.T) {
	e := []Entry{{"provider": "noip", "domain": "a.example.org", "username": "me", "password": "p@ss w/rd+1"}}
	for _, line := range []string{"x p%40ss+w%2Frd%2B1 y", "x p@ss%20w%2Frd+1 y", "x bWU6cEBzcyB3L3JkKzE= y"} {
		if got := redact(line, e); got != "x *** y" {
			t.Errorf("%q became %q", line, got)
		}
	}
	if got := redact("Get \"https://h.example/u?token=unknown123\": EOF", e); strings.Contains(got, "unknown123") {
		t.Errorf("query kept: %q", got)
	}
}

func TestShownSecretKeepsOnlyFourOfALongOne(t *testing.T) {
	const long = "abcdefghijklmnopqrst" // 20 characters
	v := view([]Entry{{"provider": "desec", "domain": "a.example.org", "token": long}})[0]
	if v.Secrets["token"] != "qrst" {
		t.Errorf("long token: %q", v.Secrets["token"])
	}
	for _, c := range []struct{ provider, key, value string }{
		{"desec", "token", long[:19]},
		{"noip", "password", long + "uvwx"},
		{"custom", "url", "https://dyn.example.org/update?key=" + long},
		{"route53", "secret_key", long + long},
		{"desec", "not_in_the_table", long},
	} {
		v = view([]Entry{{"provider": c.provider, "domain": "a.example.org", c.key: c.value}})[0]
		if got, set := v.Secrets[c.key]; !set || got != "" {
			t.Errorf("%s %s: %q %v", c.provider, c.key, got, set)
		}
	}
}

func save(t *testing.T, in string) error {
	t.Helper()
	p, err := prepare()
	if err != nil {
		t.Fatal(err)
	}
	// As the page does: a save names the list it was made from.
	if !strings.Contains(in, `"rev"`) {
		in = `{"rev":"` + revNow(t) + `",` + in[1:]
	}
	if err := createFile(p, in); err != nil {
		t.Errorf("MOS would answer: %v", err)
	}
	err = apply(p)
	if _, statErr := os.Stat(filepath.Dir(p)); !os.IsNotExist(statErr) {
		t.Errorf("the hand-over folder is still there")
	}
	return err
}

// revNow is the revision as the page has it, from the status.
func revNow(t *testing.T) string {
	t.Helper()
	b, err := json.Marshal(status(context.Background()))
	if err != nil {
		t.Fatal(err)
	}
	var s struct{ Rev string }
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	return s.Rev
}

// createFile does what MOS's POST mos/createfile does (mos.service.js, createFile):
// it refuses a path that exists, writes with the default mode and narrows it after.
func createFile(path, content string) error {
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("File already exists: %s (%v)", path, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

func TestTheHandOverIsForRootAloneFromTheFirstMoment(t *testing.T) {
	sandbox(t)
	p, err := prepare()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("MOS refuses to write a file that exists: %v", err)
	}
	info, err := os.Stat(filepath.Dir(p))
	if err != nil || info.Mode().Perm() != 0o700 || filepath.Dir(p) == runDir {
		t.Fatalf("the folder of %s: %v %v", p, info.Mode(), err)
	}
	// MOS writes first and narrows the mode after: nobody else may reach the file in between.
	if err := os.WriteFile(p, []byte("token"), 0o644); err != nil {
		t.Fatal(err)
	}
	other := exec.Command("cat", p)
	other.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 1000, Gid: 1000, Groups: []uint32{}}}
	var refused *exec.ExitError
	if out, err := other.Output(); err == nil {
		t.Errorf("another user read %q", out)
	} else if !errors.As(err, &refused) || !strings.Contains(string(refused.Stderr), "Permission denied") {
		t.Errorf("not refused for want of the right: %v", err)
	}
	// Control: the same user does read what it may.
	open := filepath.Join(filepath.Dir(runDir), "open")
	if err := os.WriteFile(open, []byte("seen"), 0o644); err != nil {
		t.Fatal(err)
	}
	control := exec.Command("cat", open)
	control.SysProcAttr = other.SysProcAttr
	if out, err := control.Output(); err != nil || string(out) != "seen" {
		t.Errorf("the control: %q %v", out, err)
	}
}

func TestAnAbandonedHandOverIsCleared(t *testing.T) {
	sandbox(t)
	old, err := prepare()
	if err != nil {
		t.Fatal(err)
	}
	if err := createFile(old, "token"); err != nil {
		t.Fatal(err)
	}
	fresh, err := prepare()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatalf("a save under way was cleared: %v", err)
	}
	long := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Dir(old), long, long); err != nil {
		t.Fatal(err)
	}
	if _, err := prepare(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(old)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the old folder stays, with its token: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(fresh)); err != nil {
		t.Errorf("the fresh one went too: %v", err)
	}
}

const opts = `"options":{"enabled":true,"interval":5,"source":"web","v4":["ipify","icanhazip"],"v6":["ipify"],"dns":"cloudflare"}`

func TestSaveKeepsAnEmptySecretAndDropsItOnAnotherProvider(t *testing.T) {
	sandbox(t)
	if err := save(t, `{`+opts+`,"entries":[{"orig":null,"values":{"provider":"desec","domain":"a.example.org","token":"first-token-123456"}}]}`); err != nil {
		t.Fatal(err)
	}
	if err := save(t, `{`+opts+`,"entries":[{"orig":0,"values":{"provider":"desec","domain":"b.example.org","token":""}}]}`); err != nil {
		t.Fatal(err)
	}
	got, err := loadEntries()
	if err != nil || len(got) != 1 || got[0]["token"] != "first-token-123456" || got[0]["domain"] != "b.example.org" {
		t.Fatalf("kept: %v %v", got, err)
	}
	err = save(t, `{`+opts+`,"entries":[{"orig":0,"values":{"provider":"digitalocean","domain":"b.example.org","token":""}}]}`)
	if err == nil || !strings.Contains(err.Error(), "Token") {
		t.Fatalf("a token went to another provider: %v", err)
	}
}

func TestImportIsTakenAsItIs(t *testing.T) {
	sandbox(t)
	in := `{"settings":[{"provider":"cloudflare","domain":"a.example.org","zone_identifier":"z","ttl":1,"email":"a@b.example","key":"globalkey-abcdef","unknown":{"x":1}}]}`
	raw, _ := json.Marshal(in)
	if err := save(t, `{`+opts+`,"import":`+string(raw)+`}`); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(pluginDir, "config.json"))
	if err != nil || string(b) != in {
		t.Fatalf("changed: %s %v", b, err)
	}
	if err := save(t, `{`+opts+`,"import":"{\"nothing\":1}"}`); err == nil {
		t.Fatal("a file without settings was taken")
	}
	// A save from the page keeps what the page does not show.
	if err := save(t, `{`+opts+`,"entries":[{"orig":0,"values":{"provider":"cloudflare","domain":"a.example.org","zone_identifier":"z","ttl":1}}]}`); err != nil {
		t.Fatal(err)
	}
	got, _ := loadEntries()
	if got[0]["key"] != "globalkey-abcdef" || got[0]["unknown"] == nil {
		t.Fatalf("lost: %v", got)
	}
}

func TestBadOptionsAreRefused(t *testing.T) {
	sandbox(t)
	for _, o := range []string{
		`{"enabled":true,"interval":0,"source":"web","v4":["ipify"],"v6":["ipify"]}`,
		`{"enabled":true,"interval":5,"source":"web","v4":["url:http://plain.example"],"v6":["ipify"]}`,
		`{"enabled":true,"interval":5,"source":"web","v4":["ipify,evil"],"v6":["ipify"]}`,
		`{"enabled":true,"interval":5,"source":"web","v4":[],"v6":["ipify"]}`,
		`{"enabled":true,"interval":5,"source":"router","v4":["ipify"],"v6":["ipify"]}`,
	} {
		if err := save(t, `{"options":`+o+`,"entries":[]}`); err == nil {
			t.Errorf("taken: %s", o)
		}
	}
	if err := save(t, `{`+opts+`,"entries":[]}`); err != nil {
		t.Errorf("control: %v", err)
	}
}

func TestEnvironmentLeavesNoPageAndNoSurprise(t *testing.T) {
	sandbox(t)
	o := defaults()
	env := strings.Join(environment(o, "/data"), "\n")
	for _, want := range []string{"SERVER_ENABLED=no", "PERIOD=10m", "CONFIG_FILEPATH=", "DATADIR=", "PUBLICIP_FETCHERS=http", "PUBLICIPV4_HTTP_PROVIDERS=ipify,icanhazip", "BACKUP_PERIOD=0", "LOG_LEVEL=info"} {
		if !strings.Contains(env, want) {
			t.Errorf("missing %s in\n%s", want, env)
		}
	}
	if regexp.MustCompile(`(?m)^(CONFIG=|HEALTH_SERVER_ADDRESS|SHOUTRRR)`).MatchString(env) {
		t.Errorf("unwanted: %s", env)
	}
}

func TestPublicness(t *testing.T) {
	for ip, private := range map[string]bool{
		"10.1.2.3": true, "10.9.9.3": true, "172.20.0.1": true, "100.64.0.1": true, "100.127.255.254": true,
		"127.0.0.1": true, "169.254.1.1": true, "192.0.2.7": true, "198.51.100.1": true, "203.0.113.9": true,
		"fe80::1": true, "fd00::1": true, "::1": true, "2001:db8::1": true,
		"8.8.8.8": false, "100.128.0.1": false, "2606:4700::1111": false,
	} {
		if got := notPublic(netip.MustParseAddr(ip)) != ""; got != private {
			t.Errorf("%s: %v", ip, got)
		}
	}
}

func TestEachKindOfError(t *testing.T) {
	for msg, want := range map[string]kind{
		"bad authentication":              refused,
		"bad authentication: invalid key": refused,
		"banned due to abuse: for domain a, no more update will be attempted": refused,
		"unknown response received: badauth":                                  refused,
		"unknown response received: hello":                                    unclear,
		"user agent is banned":                                                refused,
		"hostname does not exist":                                             refused,
		"account is inactive":                                                 refused,
		"HTTP status is not valid: 401: nope":                                 refused,
		"HTTP status is not valid: 403: nope":                                 refused,
		"zone not found":                                                      refused,
		"HTTP status is not valid: 400: bad":                                  unclear,
		"unsuccessful result":                                                 unclear,
		"record not found":                                                    unclear,
		"HTTP status is not valid: 502: gateway":                              passing,
		"server side DNS error":                                               passing,
		"rate limit exceeded":                                                 passing,
		`Get "https://a.example": dial tcp: lookup a.example: no such host`:   passing,
		"context deadline exceeded":                                           passing,
		"unexpected EOF":                                                      passing,
	} {
		if got := classify(msg); got != want {
			t.Errorf("%q: %v, want %v", msg, got, want)
		}
		if plain(msg) == "" {
			t.Errorf("%q: no words", msg)
		}
	}
}

func line(domain, owner, provider string) string {
	return "2026-12-29T10:00:00Z INFO Updating record [domain: " + domain + " | owner: " + owner + " | provider: " + provider + " | ip: ipv4] to use 8.8.8.8"
}

const failure = "2026-12-29T10:00:01Z ERROR "

// watch feeds log lines to a supervisor and reports whether it took an entry out.
func watch(t *testing.T, w *watcher, lines ...string) bool {
	t.Helper()
	changed := false
	for _, l := range lines {
		if w.line(l) {
			changed = true
		}
	}
	return changed
}

func TestARefusalStopsThatEntryAloneUntilItChanges(t *testing.T) {
	sandbox(t)
	es := []Entry{
		{"provider": "noip", "domain": "a.example.org", "username": "u", "password": "wrong-one-123", "ip_version": "ipv4"},
		{"provider": "desec", "domain": "b.example.org,example.org", "token": "tok-123456789", "ip_version": "ipv4"},
	}
	sent := []string{}
	w := &watcher{entries: es, post: func(key, msg, prio string) { sent = append(sent, msg) }}
	if !watch(t, w, line("example.org", "a", "noip"), failure+"bad authentication") {
		t.Fatal("nothing stopped")
	}
	left := active(es)
	if len(left) != 1 || left[0]["provider"] != "desec" {
		t.Fatalf("active: %v", left)
	}
	watch(t, w, line("example.org", "a", "noip"), failure+"bad authentication")
	if len(sent) != 1 || !strings.Contains(sent[0], "a.example.org") || strings.Contains(sent[0], "wrong-one") {
		t.Fatalf("messages: %q", sent)
	}
	es[0]["password"] = "another-one-456"
	if len(active(es)) != 2 {
		t.Fatal("a changed entry stays stopped")
	}
}

func TestUnclearRefusalsStopAfterFiveAndPassingFaultsNever(t *testing.T) {
	sandbox(t)
	es := []Entry{{"provider": "desec", "domain": "example.org", "token": "tok-123456789", "ip_version": "ipv4"}}
	sent := 0
	w := &watcher{entries: es, post: func(string, string, string) { sent++ }}
	for i := 0; i < 20; i++ {
		watch(t, w, line("example.org", "@", "desec"), failure+"server side DNS error")
	}
	if len(active(es)) != 1 || sent != 1 {
		t.Fatalf("passing faults: %d active, %d messages", len(active(es)), sent)
	}
	for i := 1; i <= 5; i++ {
		watch(t, w, line("example.org", "@", "desec"), failure+"unsuccessful result")
		if want := map[bool]int{true: 1, false: 0}[i < 5]; len(active(es)) != want {
			t.Fatalf("after %d: %d active", i, len(active(es)))
		}
	}
	// An error that follows another line belongs to no record.
	forget(es[0])
	watch(t, w, line("example.org", "@", "desec"), "2026-12-29T10:05:00Z ERROR obtaining ipv4 address: bad authentication")
	if len(active(es)) != 1 {
		t.Fatal("a fault of the address service stopped an entry")
	}
}

func TestSuccessEndsTheFailureAndSaysSoOnce(t *testing.T) {
	sandbox(t)
	es := []Entry{{"provider": "desec", "domain": "example.org", "token": "tok-123456789", "ip_version": "ipv4"}}
	sent := []string{}
	w := &watcher{entries: es, post: func(key, msg, prio string) { sent = append(sent, msg) }}
	for i := 0; i < 3; i++ {
		watch(t, w, line("example.org", "@", "desec"), failure+"server side DNS error")
	}
	if len(sent) != 1 {
		t.Fatalf("broken: %q", sent)
	}
	hist := history{Records: []record{{Domain: "example.org", Owner: "@", IPs: []event{{IP: "8.8.8.8", Time: time.Now().Add(time.Minute)}}}}}
	w.successes(hist)
	w.successes(hist)
	if len(sent) != 2 || !strings.Contains(sent[1], "again") || loadState().Entries[hashOf(es[0])].Error != "" {
		t.Fatalf("works again: %q", sent)
	}
}

func TestLastChangeAndLastSuccess(t *testing.T) {
	a, b := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	h := history{Records: []record{{Domain: "example.org", Owner: "@", IPs: []event{{IP: "8.8.8.8", Time: a}, {IP: "8.8.8.8", Time: b}}}}}
	ip, changed, ok := h.latest("example.org", false)
	if ip != "8.8.8.8" || !changed.Equal(a) || !ok.Equal(b) {
		t.Fatal(ip, changed, ok)
	}
	if ip, _, _ := h.latest("example.org", true); ip != "" {
		t.Fatal("an IPv4 event counted for IPv6")
	}
}

func TestCheckSendsNothingAndWarns(t *testing.T) {
	sandbox(t)
	es := []Entry{{"provider": "desec", "domain": "a.example.org", "token": "tok-123456789", "ip_version": "ipv4"}}
	for public, want := range map[string]string{"8.8.8.8": "would send", "8.8.4.4": "already", "100.64.3.3": "carrier", "10.1.1.5": "private"} {
		got := check(context.Background(), es, defaults(),
			func(context.Context, []string, bool) (netip.Addr, string, error) {
				return netip.MustParseAddr(public), "stand-in", nil
			},
			func(context.Context, string, bool) ([]netip.Addr, error) {
				return []netip.Addr{netip.MustParseAddr("8.8.4.4")}, nil
			})
		if len(got) != 1 || !strings.Contains(got[0].Would, want) {
			t.Errorf("%s: %+v", public, got)
		}
	}
	if _, err := os.Stat(pluginDir); !os.IsNotExist(err) {
		t.Error("the check wrote to the stick")
	}
}

// TestTableAgreesWithTheProgram reads the source of the release that the package carries.
func TestTableAgreesWithTheProgram(t *testing.T) {
	src := os.Getenv("PROVIDER_SRC")
	if src == "" {
		t.Skip("PROVIDER_SRC is not set; test.sh sets it")
	}
	folder := map[string]string{"name.com": "namecom", "selfhost.de": "selfhostde"}
	tag := regexp.MustCompile("json:\"([a-z0-9_]+)(,omitempty)?\"")
	seen := map[string]bool{}
	for _, p := range providers() {
		if p.As != "" {
			if _, err := os.Stat(filepath.Join(src, "internal/provider/providers", p.ID)); err == nil {
				t.Errorf("%s: the program has it now, hand it over as it is", p.ID)
			}
			continue
		}
		dir := p.ID
		if f := folder[p.ID]; f != "" {
			dir = f
		}
		seen[dir] = true
		code, err := os.ReadFile(filepath.Join(src, "internal/provider/providers", dir, "provider.go"))
		if err != nil {
			t.Errorf("%s: %v", p.ID, err)
			continue
		}
		start := strings.Index(string(code), "\nfunc New(")
		body := string(code)[start+1:]
		body = body[:strings.Index(body, "\n}\n")]
		inCode := map[string]bool{}
		for _, m := range tag.FindAllStringSubmatch(body, -1) {
			inCode[m[1]] = true
		}
		for _, f := range p.Fields {
			if !inCode[f.Key] {
				t.Errorf("%s: the program has no field %s", p.ID, f.Key)
			}
			delete(inCode, f.Key)
		}
		// Not asked on the page on purpose: Cloudflare's account-wide keys. An imported file keeps them.
		if p.ID == "cloudflare" {
			delete(inCode, "key")
			delete(inCode, "email")
			delete(inCode, "user_service_key")
		}
		for k := range inCode {
			t.Errorf("%s: the table lacks %s", p.ID, k)
		}
		doc := filepath.Join(src, "docs", p.Doc+".md")
		if _, err := os.Stat(doc); err != nil {
			t.Errorf("%s: no guide %s", p.ID, p.Doc)
		}
	}
	dirs, err := os.ReadDir(filepath.Join(src, "internal/provider/providers"))
	if err != nil || len(dirs) < 50 {
		t.Fatal(len(dirs), err)
	}
	for _, d := range dirs {
		if !seen[d.Name()] && d.Name() != "example" {
			t.Errorf("the program offers %s and the table does not", d.Name())
		}
	}
}

func TestEachSaveHasItsOwnFileAndNoOtherIsTaken(t *testing.T) {
	sandbox(t)
	a, err := prepare()
	if err != nil {
		t.Fatal(err)
	}
	b, err := prepare()
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatalf("both saves got %s", a)
	}
	for _, path := range []string{"", "/etc/shadow", runDir + "/state.json", runDir + "/../handed-1.json"} {
		if err := apply(path); err == nil || !strings.Contains(err.Error(), "prepare named") {
			t.Errorf("apply(%q): %v", path, err)
		}
	}
}

func TestReachInShort(t *testing.T) {
	for address, want := range map[string]string{"8.8.8.8": "", "100.72.4.9": "shared address", "::ffff:10.1.1.2": "private address", "fd00::1": "private address", "192.0.2.1": "no public address", "127.0.0.1": "no public address"} {
		if got := reach(netip.MustParseAddr(address)); got != want {
			t.Errorf("%s: %q, want %q", address, got, want)
		}
	}
}
