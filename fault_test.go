package main

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// listen stands in for MOS's notifier.
func listen(t *testing.T) func() []string {
	t.Helper()
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	got := make(chan string, 50)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			line, _ := bufio.NewReader(c).ReadString('\n')
			got <- line
			c.Close()
		}
	}()
	return func() (all []string) {
		for {
			select {
			case s := <-got:
				all = append(all, s)
			case <-time.After(300 * time.Millisecond):
				return all
			}
		}
	}
}

func one(t *testing.T, got []string, part string) {
	t.Helper()
	if len(got) != 1 || !strings.Contains(got[0], part) {
		t.Fatalf("sent %q, want one with %q", got, part)
	}
}

// Damaged settings stop the updating: told once, also over many minute checks.
func TestDamagedSettingsAreToldOnce(t *testing.T) {
	sandbox(t)
	sent := listen(t)
	if err := writeFile(configPath(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if ensure() == nil {
			t.Fatal("control: damaged settings were taken")
		}
	}
	one(t, sent(), "Dynamic DNS is not updating: ")
	if err := os.Remove(configPath()); err != nil {
		t.Fatal(err)
	}
	// No name is left: nothing is meant to run, so nothing "works again".
	if err := ensure(); err != nil {
		t.Fatal(err)
	}
	if got := sent(); len(got) != 0 {
		t.Fatalf("sent %q", got)
	}
}

// The same reason is one fault, whatever numbers are in it.
func TestFaultOncePerReason(t *testing.T) {
	sandbox(t)
	sent := listen(t)
	fault(os.ErrPermission)
	fault(os.ErrPermission)
	one(t, sent(), "permission denied")
	fault(&os.PathError{Op: "mkdir", Path: "data-123", Err: os.ErrExist})
	one(t, sent(), "data-123")
	fault(&os.PathError{Op: "mkdir", Path: "data-456", Err: os.ErrExist})
	if got := sent(); len(got) != 0 {
		t.Fatalf("sent %q", got)
	}
	faultOver(true)
	faultOver(true)
	one(t, sent(), "Dynamic DNS is updating again.")
}

// A program that cannot be started, and one that keeps ending, are told; one
// that runs says that it works again.
func TestProgramFaultsAreTold(t *testing.T) {
	sandbox(t)
	sent := listen(t)
	oldP, oldW, oldF := program, wellAfter, firstWait
	t.Cleanup(func() { program, wellAfter, firstWait = oldP, oldW, oldF })
	b, _ := json.Marshal(config{Settings: []Entry{{"provider": "desec", "domain": "a.example.org", "token": "tok-123456789"}}})
	if err := writeFile(configPath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(path string, long time.Duration) {
		program = path
		ctx, cancel := context.WithTimeout(context.Background(), long)
		defer cancel()
		if err := supervise(ctx); err != nil {
			fault(err) // as main does
		}
	}
	script := func(name, text string) string {
		p := filepath.Join(filepath.Dir(runDir), name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+text+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	firstWait = time.Millisecond
	run("/nothing/there", 5*time.Second)
	run("/nothing/there", 5*time.Second)
	one(t, sent(), "could not be started")
	run(script("ends", "exit 1"), 20*time.Second)
	one(t, sent(), "keeps ending by itself")
	wellAfter = time.Second
	run(script("runs", "exec sleep 60"), 5*time.Second)
	one(t, sent(), "updating again")
}

// A message that is neither told nor in line is said at the next check.
func TestFaultThatGotNowhereIsSaidAgain(t *testing.T) {
	sandbox(t)
	if err := os.MkdirAll(outboxPath(), 0o700); err != nil { // no list of messages can be read there
		t.Fatal(err)
	}
	fault(os.ErrPermission) // no notifier listens and nothing can be put in line
	if b, err := os.ReadFile(faultPath()); err == nil {
		t.Fatalf("marked as told: %s", b)
	}
	if err := os.Remove(outboxPath()); err != nil {
		t.Fatal(err)
	}
	sent := listen(t)
	fault(os.ErrPermission)
	one(t, sent(), "permission denied")
	if b, err := os.ReadFile(faultPath()); err != nil || len(b) == 0 {
		t.Fatalf("control: not marked: %v", err)
	}
}
