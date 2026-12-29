package main

// Cases found in review; each failed before it was mended.

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// served makes ask trust a stand-in's certificate.
func served(t *testing.T, h http.HandlerFunc) string {
	t.Helper()
	s := httptest.NewTLSServer(h)
	old := http.DefaultTransport
	http.DefaultTransport = s.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = old; s.Close() })
	return "url:" + s.URL
}

func TestAnAddressIsNotTakenOverPlainHTTP(t *testing.T) {
	plainText := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("9.9.9.9")) }))
	defer plainText.Close()
	to := served(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, plainText.URL, http.StatusFound) })
	if ip, _, err := ask(context.Background(), []string{to}, false); err == nil {
		t.Errorf("an address told over http was taken: %s", ip)
	}
}

func TestAnErrorPageTellsNoAddress(t *testing.T) {
	to := served(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bad" {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("no service for 9.9.9.9"))
			return
		}
		_, _ = w.Write([]byte("8.8.8.8\n"))
	})
	ip, _, err := ask(context.Background(), []string{to + "/bad", to + "/good"}, false)
	if err != nil || ip.String() != "8.8.8.8" {
		t.Errorf("got %s %v, want the next service's", ip, err)
	}
}

func TestAMappedAddressIsAnIPv4Address(t *testing.T) {
	to := served(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("::ffff:8.8.8.8")) })
	if ip, _, err := ask(context.Background(), []string{to}, true); err == nil {
		t.Errorf("taken for IPv6: %s", ip)
	}
	if ip, _, err := ask(context.Background(), []string{to}, false); err != nil || ip.String() != "8.8.8.8" {
		t.Errorf("as IPv4: %s %v", ip, err)
	}
}

func TestSpecialIPv6RangesAreNotPublic(t *testing.T) {
	for _, ip := range []string{"100::1", "2001:2::1"} {
		if notPublic(netip.MustParseAddr(ip)) == "" {
			t.Errorf("%s counts as public", ip)
		}
	}
}

func TestCheckWithDNSChosenTellsNoWebService(t *testing.T) {
	sandbox(t)
	o := defaults()
	o.Source = "dns"
	var told []string
	check(context.Background(), []Entry{{"provider": "desec", "domain": "a.example.org", "token": "tok-123456789", "ip_version": "ipv4"}}, o,
		func(_ context.Context, chosen []string, _ bool) (netip.Addr, string, error) {
			told = chosen
			return netip.MustParseAddr("8.8.8.8"), "stand-in", nil
		},
		func(context.Context, string, bool) ([]netip.Addr, error) { return nil, nil })
	if slices.ContainsFunc(told, func(s string) bool { return slices.Contains(services, s) }) {
		t.Errorf("web services asked with DNS chosen: %q", told)
	}
}

func TestAPasswordWithAnAtInAnAddressIsHidden(t *testing.T) {
	got := redact(`Get "https://me:pa@ss@host.example/u": EOF`, nil)
	if got != `Get "https://***@host.example/u": EOF` {
		t.Errorf("%q", got)
	}
}

func TestAQueueThatCannotBeReadIsKept(t *testing.T) {
	sandbox(t)
	// A folder in its place: reading fails, and it is there.
	if err := os.MkdirAll(outboxPath(), 0o755); err != nil {
		t.Fatal(err)
	}
	dropNotes("0000000000000000")
	if _, err := os.Lstat(outboxPath()); err != nil {
		t.Errorf("what could not be read was removed: %v", err)
	}
	got := notifier(t)
	post(noteKey("0000000000000000", "a.example.org"), "a message", "warning")
	if all := arrived(got); len(all) != 1 {
		t.Errorf("a message that cannot wait is still tried once: %q", all)
	}
}

func TestAStateThatCannotBeReadIsKept(t *testing.T) {
	sandbox(t)
	path := filepath.Join(pluginDir, "state.json")
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("state.json", path); err != nil { // reads fail, it is there
		t.Fatal(err)
	}
	forget(Entry{"provider": "desec", "domain": "a.example.org"})
	if info, err := os.Lstat(path); err != nil || info.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("replaced by what was left without it: %v", err)
	}
}

func TestAMessagePutInLineMeanwhileIsNotDropped(t *testing.T) {
	sandbox(t)
	if err := os.MkdirAll(runDir, 0o711); err != nil {
		t.Fatal(err)
	}
	held, err := os.OpenFile(filepath.Join(runDir, "outbox.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	got := notifier(t)
	done := make(chan struct{})
	go func() { defer close(done); deliver() }()
	time.Sleep(300 * time.Millisecond) // it now waits for the lock
	e := Entry{"provider": "desec", "domain": "a.example.org"}
	b, _ := json.Marshal(config{Settings: []Entry{e}})
	if err := writeFile(configPath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	b, _ = json.Marshal(map[string]note{noteKey(hashOf(e), "a.example.org"): {"the new one", "warning"}})
	if err := writeFile(outboxPath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(held.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	<-done
	if all := arrived(got); len(all) != 1 {
		t.Errorf("sent: %q", all)
	}
}

// A message about settings since changed goes before the one that says it works again.
// (This one passed before too: the finding it answers was no fault.)
func TestAnOldWarningDoesNotOutliveItsSettings(t *testing.T) {
	w := refuse(t)
	changed := Entry{"provider": "desec", "domain": "example.org", "token": "another-token-42", "ip_version": "ipv4"}
	b, _ := json.Marshal(config{Settings: []Entry{changed}})
	if err := writeFile(configPath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	w.entries = []Entry{changed}
	got := notifier(t)
	later(t)
	w.successes(history{Records: []record{{Domain: "example.org", Owner: "@", IPs: []event{{IP: "8.8.8.8", Time: time.Now().Add(time.Minute)}}}}})
	later(t)
	minute(t)
	if all := arrived(got); len(all) != 1 || !strings.Contains(all[0], "works again") {
		t.Errorf("sent: %q", all)
	}
}

func TestTryAgainIsNotUndoneByAFailureAtTheSameTime(t *testing.T) {
	sandbox(t)
	a := Entry{"provider": "desec", "domain": "a.example.org", "token": "tok-123456789", "ip_version": "ipv4"}
	b := Entry{"provider": "desec", "domain": "b.example.org", "token": "tok-987654321", "ip_version": "ipv4"}
	w := &watcher{entries: []Entry{a, b}, post: func(string, string, string) {}}
	for i := 0; i < 60; i++ {
		w.failure(b, "b.example.org", "bad authentication")
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); w.failure(a, "a.example.org", "server side DNS error") }()
		go func() { defer wg.Done(); forget(b) }()
		wg.Wait()
		if loadState().Entries[hashOf(b)].Stopped {
			t.Fatalf("round %d: stopped again by what did not concern it", i)
		}
		if loadState().Entries[hashOf(a)].Fails == 0 {
			t.Fatalf("round %d: the failure was lost", i)
		}
		forget(a)
	}
}

func TestASuccessOfOneFamilyLeavesTheOtherFailing(t *testing.T) {
	sandbox(t)
	four := Entry{"provider": "desec", "domain": "example.org", "token": "tok-123456789", "ip_version": "ipv4"}
	six := Entry{"provider": "desec", "domain": "example.org", "token": "tok-123456789", "ip_version": "ipv6"}
	sent := []string{}
	w := &watcher{entries: []Entry{four, six}, post: func(_, msg, _ string) { sent = append(sent, msg) }}
	for i := 0; i < 3; i++ {
		w.failure(four, "example.org", "server side DNS error")
	}
	w.successes(history{Records: []record{{Domain: "example.org", Owner: "@", IPs: []event{{IP: "2606:4700::1", Time: time.Now().Add(time.Minute)}}}}})
	if loadState().Entries[hashOf(four)].Error == "" || len(sent) != 1 {
		t.Errorf("the IPv6 success ended the IPv4 failure: %q", sent)
	}
}

func TestAnEitherEntryShowsTheIPv6AddressItSent(t *testing.T) {
	sandbox(t)
	b, _ := json.Marshal(config{Settings: []Entry{{"provider": "desec", "domain": "example.org", "token": "tok-123456789", "ip_version": "ipv4 or ipv6"}}})
	if err := writeFile(configPath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	b, _ = json.Marshal(history{Records: []record{{Domain: "example.org", Owner: "@", IPs: []event{{IP: "2606:4700::1", Time: time.Now()}}}}})
	if err := writeFile(filepath.Join(pluginDir, "updates.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := status(context.Background()).Entries[0].Names[0].Sent; got != "2606:4700::1" {
		t.Errorf("sent: %q", got)
	}
}

func TestHistoryTimesThatGoBackAreLevelled(t *testing.T) {
	_, out, err := parseHistory([]byte(`{"records":[{"domain":"example.org","owner":"@","ips":[{"ip":"8.8.8.8","time":"2026-05-02T00:00:00Z"},{"ip":"8.8.4.4","time":"2026-05-01T00:00:00Z"}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	var h history
	if err := json.Unmarshal(out, &h); err != nil {
		t.Fatal(err)
	}
	ips := h.Records[0].IPs
	// ddns-updater refuses a time before the one above it, and takes the last as current.
	if ips[1].Time.Before(ips[0].Time) || ips[1].IP != "8.8.4.4" {
		t.Errorf("%+v", ips)
	}
}

const stale = `"options":{"enabled":false,"interval":5,"source":"web","v4":["ipify"],"v6":["ipify"]}`

func TestASaveFromAnOlderListIsRefused(t *testing.T) {
	sandbox(t)
	entry := func(orig, name, token string) string {
		return `{"orig":` + orig + `,"values":{"provider":"desec","domain":"` + name + `.example.org","token":"` + token + `"}}`
	}
	if err := save(t, `{`+stale+`,"entries":[`+entry("null", "a", "token-of-a-123")+`,`+entry("null", "b", "token-of-b-123")+`,`+entry("null", "c", "token-of-c-123")+`]}`); err != nil {
		t.Fatal(err)
	}
	read := revNow(t) // one admin reads the list
	// Another removes the first.
	if err := save(t, `{`+stale+`,"entries":[`+entry("1", "b", "")+`,`+entry("2", "c", "")+`]}`); err != nil {
		t.Fatal(err)
	}
	// The first admin saves "b", which was the second when it was read.
	err := save(t, `{"rev":"`+read+`",`+stale+`,"entries":[`+entry("1", "b", "")+`]}`)
	got, _ := loadEntries()
	for _, e := range got {
		if str(e, "domain") == "b.example.org" && str(e, "token") != "token-of-b-123" {
			t.Errorf("b has the token %q", str(e, "token"))
		}
	}
	if err == nil {
		t.Error("the older list was taken")
	}
	if _, err := command([]string{"retry", "0", read}); err == nil {
		t.Error("a number from the older list was taken")
	}
}

func TestASaveThatFailsHalfwayChangesNothing(t *testing.T) {
	sandbox(t)
	if err := writeFile(configPath(), []byte(`{"settings":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// The second file cannot take its place: a folder with something in it stands there.
	if err := writeFile(filepath.Join(optionsPath(), "in-the-way"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := prepare()
	if err != nil {
		t.Fatal(err)
	}
	in, _ := json.Marshal(map[string]any{"options": defaults(), "import": `{"settings":[{"provider":"desec","domain":"new.example.org","token":"t-123456789"}]}`})
	if err := createFile(p, string(in)); err != nil {
		t.Fatal(err)
	}
	if err := apply(p); err == nil {
		t.Fatal("the save did not fail")
	}
	if b, err := os.ReadFile(configPath()); err != nil || string(b) != `{"settings":[]}` {
		t.Errorf("new entries beside old options: %s %v", b, err)
	}
	left, _ := filepath.Glob(filepath.Join(pluginDir, "*.new-*"))
	if len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestASpaceInAPasswordIsKept(t *testing.T) {
	e, err := merge(nil, Entry{"provider": "noip", "domain": " a.example.org ", "username": " me ", "password": " p4ss word "})
	if err != nil {
		t.Fatal(err)
	}
	if e["password"] != " p4ss word " || e["username"] != "me" || e["domain"] != "a.example.org" {
		t.Errorf("%q %q %q", e["password"], e["username"], e["domain"])
	}
}

func TestAProgramThatClosesItsOutputCanStillBeStopped(t *testing.T) {
	sandbox(t)
	script := filepath.Join(filepath.Dir(runDir), "mute")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexec >/dev/null 2>&1\nexec sleep 300\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := program
	program = script
	t.Cleanup(func() { program = old })
	b, _ := json.Marshal(config{Settings: []Entry{{"provider": "desec", "domain": "a.example.org", "token": "tok-123456789"}}})
	if err := writeFile(configPath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	done := make(chan error, 1)
	go func() { done <- supervise(ctx) }()
	time.Sleep(2 * time.Second)
	stop()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	case <-time.After(20 * time.Second):
		t.Error("the supervisor does not stop")
		if err := endAll(); err != nil {
			t.Error(err)
		}
		<-done
	}
}
