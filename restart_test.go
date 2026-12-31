package main

import (
	"os"
	"os/exec"
	"slices"
	"testing"
	"time"
)

// The test binary stands in for a supervisor of the version before.
func init() {
	if os.Getenv("DDNS_TEST_SUPERVISOR") == "1" {
		time.Sleep(time.Minute)
		os.Exit(0)
	}
}

// It is found by its command line, so also one that wrote no number, and it is ended.
func TestStopSupervisor(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self)
	cmd.Args = []string{"/usr/bin/plugins/mos-ddns", "run"}
	cmd.Env = append(os.Environ(), "DDNS_TEST_SUPERVISOR=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	ended := make(chan struct{})
	go func() { _ = cmd.Wait(); close(ended) }()
	if found := supervisors(); !slices.Contains(found, cmd.Process.Pid) {
		t.Fatalf("control: the running supervisor is not found: %v", found)
	}
	if err := stopSupervisor(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("it still runs")
	}
}
