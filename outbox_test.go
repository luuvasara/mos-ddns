package main

// A message MOS did not take waits and is tried again.

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var waitingEntry = []Entry{{"provider": "desec", "domain": "example.org", "token": "tok-123456789", "ip_version": "ipv4"}}

// notifier stands for MOS's: what arrives on the socket comes out of the channel.
func notifier(t *testing.T) chan string {
	t.Helper()
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	got := make(chan string, 10)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			b, _ := io.ReadAll(c)
			_ = c.Close()
			got <- string(b)
		}
	}()
	return got
}

// arrived is everything the notifier got within half a second of the last message.
func arrived(got chan string) (all []string) {
	for {
		select {
		case m := <-got:
			all = append(all, m)
		case <-time.After(500 * time.Millisecond):
			return all
		}
	}
}

// later forgets the waiting times, as if the gap had passed.
func later(t *testing.T) {
	t.Helper()
	if err := os.Remove(filepath.Join(runDir, "outbox-tries.json")); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func refuse(t *testing.T) *watcher {
	t.Helper()
	sandbox(t)
	b, err := json.Marshal(config{Settings: waitingEntry})
	if err != nil {
		t.Fatal(err)
	}
	if err := writeFile(filepath.Join(pluginDir, "config.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	// Updating is off, so that the minute check starts nothing: in a check, what it
	// would start is this test program, which runs every check a second time beside these.
	o := defaults()
	o.Enabled = false
	b, err = json.Marshal(o)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeFile(optionsPath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	w := newWatcher(waitingEntry)
	w.failure(waitingEntry[0], "example.org", "bad authentication")
	return w
}

func undelivered(t *testing.T) bool {
	t.Helper()
	b, err := json.Marshal(status(context.Background()))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Contains(string(b), `"undelivered":true`)
}

func minute(t *testing.T) {
	t.Helper()
	if err := ensure(); err != nil {
		t.Fatal(err)
	}
}

func TestAMessageWaitsUntilMOSTakesIt(t *testing.T) {
	refuse(t) // nothing listens
	if !undelivered(t) {
		t.Error("the page does not say that the message is waiting")
	}
	later(t)
	minute(t)
	got := notifier(t)
	later(t) // also stands for a restart: the message itself is on the stick
	if err := os.Remove(filepath.Join(runDir, "state.json")); err != nil {
		t.Fatal(err)
	}
	minute(t)
	if all := arrived(got); len(all) != 1 || !strings.Contains(all[0], "updating is stopped") {
		t.Fatalf("after the notifier is back: %q", all)
	}
	later(t)
	minute(t)
	if all := arrived(got); len(all) != 0 {
		t.Errorf("told twice: %q", all)
	}
	if undelivered(t) {
		t.Error("the page still says that it waits")
	}
}

func TestANewerStateReplacesTheWaitingMessage(t *testing.T) {
	w := refuse(t)
	w.successes(history{Records: []record{{Domain: "example.org", Owner: "@", IPs: []event{{IP: "8.8.8.8", Time: time.Now().Add(time.Minute)}}}}})
	got := notifier(t)
	later(t)
	minute(t)
	if all := arrived(got); len(all) != 1 || !strings.Contains(all[0], "works again") {
		t.Fatalf("want only the newer state: %q", all)
	}
}

func TestAMessageAboutSettingsThatAreGoneIsDropped(t *testing.T) {
	refuse(t)
	forget(waitingEntry[0])
	got := notifier(t)
	later(t)
	minute(t)
	if all := arrived(got); len(all) != 0 {
		t.Errorf("after Try again: %q", all)
	}
}

func TestTheGapsGrowToAnHour(t *testing.T) {
	for tries, want := range map[int]time.Duration{1: time.Minute, 2: 2 * time.Minute, 6: 32 * time.Minute, 7: time.Hour, 500: time.Hour} {
		if got := gap(tries); got != want {
			t.Errorf("after %d tries: %s, want %s", tries, got, want)
		}
	}
	refuse(t)
	got := notifier(t)
	minute(t) // too early: a gap of a minute has not passed
	if all := arrived(got); len(all) != 0 {
		t.Errorf("tried before its time: %q", all)
	}
}
