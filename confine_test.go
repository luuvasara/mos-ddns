package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// without makes the code see no cgroup v2.
func without(t *testing.T) {
	old := cgroupRoot
	cgroupRoot = t.TempDir()
	t.Cleanup(func() { cgroupRoot = old })
}

func TestWithoutCgroupsTheUserNumberDecides(t *testing.T) {
	sandbox(t)
	without(t)
	cmd, ended := started(t, false, "unshare", "-Um", "--propagation", "unchanged", "sleep", "60")
	newNamespaces(t, cmd.Process.Pid)
	_, other := started(t, false, "unshare", "-Upf", "--kill-child", "sleep", "60") // a PID namespace is not enough
	time.Sleep(300 * time.Millisecond)
	prepared(t)
	mustEnd(t, ended)
	mustEnd(t, other)
}

func TestWhatCountsAsAContainersGroup(t *testing.T) {
	for text, want := range map[string]bool{
		"0::/docker/0123abc\n":                  true,
		"0::/lxc.payload.web/init.scope\n":      true,
		"12:pids:/docker/0123abc\n11:cpu:/\n":   true,
		"0::/machine/qemu-1-vm.libvirt-qemu/\n": true,
		"0::/kubepods.slice/pod1\n":             true,
		"0::/\n":                                false,
		"0::/mos-ddns\n":                        false,
		"0::/user.slice/dockerish\n":            false,
	} {
		if got := containerGroup.MatchString(text); got != want {
			t.Errorf("%q: %v", text, got)
		}
	}
}

// The program leaves a child of another session that holds its output open:
// stopping must still end both and give the supervisor its turn back.
func TestAStopEndsWhatHoldsTheOutputOpen(t *testing.T) {
	sandbox(t)
	dir, err := os.MkdirTemp("", "program")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "updater")
	body := "#!/bin/sh\ngrep -E '^NoNewPrivs' /proc/self/status\ncat /proc/self/cgroup\nsetsid sleep 60 &\nwait\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(script, 0o755); err != nil {
		t.Fatal(err)
	}
	old := program
	program = script
	t.Cleanup(func() { program = old })

	data, _ := prepared(t)
	d, err := os.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	log := &journal{}
	done := make(chan error, 1)
	_, o, mark, err := wanted()
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		_, err := once(ctx, entriesHere, o, mark, log, &dataDir{path: data, f: d})
		done <- err
	}()
	time.Sleep(time.Second)
	stop()
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the supervisor is stuck")
	}
	said := strings.Join(log.lines, "\n")
	for _, want := range []string{"NoNewPrivs:\t1", "0::/mos-ddns"} {
		if !strings.Contains(said, want) {
			t.Errorf("%q is not in %q", want, said)
		}
	}
}
