package main

// Holding on to every process of ddns-updater. It runs in a control group of its
// own, made by root in /sys/fs/cgroup, beside the ones Docker, LXC and the VMs
// have. A process cannot leave it: that takes the right to write root's files
// there, and a new user, mount or session of its own does not give it. Docker's
// containers may run under the same user number; they are not in this group.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var cgroupRoot = "/sys/fs/cgroup"

const (
	cgroup2Magic    = 0x63677270
	prSetNoNewPrivs = 38 // PR_SET_NO_NEW_PRIVS, not named by the syscall package
)

func ownGroup() string { return filepath.Join(cgroupRoot, "mos-ddns") }

func hasCgroup2() bool {
	var st syscall.Statfs_t
	return syscall.Statfs(cgroupRoot, &st) == nil && int64(st.Type) == cgroup2Magic
}

// startConfined starts the program inside the group, unable to gain any right it
// does not start with (no_new_privs).
func startConfined(cmd *exec.Cmd) error {
	if hasCgroup2() {
		if err := os.Mkdir(ownGroup(), 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		group, err := os.Open(ownGroup())
		if err != nil {
			return err
		}
		defer group.Close()
		cmd.SysProcAttr.UseCgroupFD, cmd.SysProcAttr.CgroupFD = true, int(group.Fd())
	}
	started := make(chan error, 1)
	go func() {
		// The flag belongs to the thread and goes to what it starts. The thread is
		// never unlocked, so it ends with this goroutine and nothing else gets it.
		runtime.LockOSThread()
		if _, _, e := syscall.RawSyscall6(syscall.SYS_PRCTL, prSetNoNewPrivs, 1, 0, 0, 0, 0); e != 0 {
			started <- fmt.Errorf("no_new_privs: %w", e)
			return
		}
		started <- cmd.Start()
	}()
	return <-started
}

var errStays = errors.New("an earlier ddns-updater does not end")

// endAll ends every process of the program and returns once none is left. The
// emptied group is removed: some kernels kill what is started into a group that
// was killed before, so every start gets a new one.
func endAll() error {
	if !hasCgroup2() {
		return endByUser()
	}
	err := os.WriteFile(filepath.Join(ownGroup(), "cgroup.kill"), []byte("1"), 0o600)
	if err != nil {
		if _, serr := os.Stat(ownGroup()); errors.Is(serr, fs.ErrNotExist) {
			return nil // no program since the last end
		}
		return fmt.Errorf("the earlier ddns-updater cannot be ended: %w", err)
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		b, err := os.ReadFile(filepath.Join(ownGroup(), "cgroup.events"))
		if errors.Is(err, fs.ErrNotExist) {
			return nil // removed by another in between, which it can only be when empty
		}
		if err != nil {
			return err
		}
		if strings.Contains("\n"+string(b), "\npopulated 0\n") {
			err = os.Remove(ownGroup())
			if err == nil || errors.Is(err, fs.ErrNotExist) {
				return nil
			}
		}
		if time.Now().After(end) {
			return errStays
		}
	}
}

var containerGroup = regexp.MustCompile(`(?m):[^:\n]*/(docker|lxc|lxc\.payload|lxc\.monitor|machine|machine\.slice|kubepods|libpod)[./_-]`)

// endByUser is for a kernel without cgroup v2, which MOS is not: everything of
// the program's user number is ended, except what is plainly a container's,
// being in another PID namespace and in a container's control group. A program
// taken over could not make the second true of itself.
func endByUser() error {
	ours, err := os.Readlink("/proc/self/ns/pid")
	if err != nil {
		return err
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		list, err := os.ReadDir("/proc")
		if err != nil {
			return err
		}
		alive := 0
		for _, e := range list {
			pid, err := strconv.Atoi(e.Name())
			if err != nil {
				continue
			}
			proc := filepath.Join("/proc", e.Name())
			b, err := os.ReadFile(filepath.Join(proc, "status"))
			if err != nil {
				continue // ended in the meantime
			}
			// A process that has ended and waits to be collected does nothing.
			if f := string(b); !strings.Contains(f, "\nUid:\t"+strconv.Itoa(uid)+"\t") || strings.Contains(f, "\nState:\tZ") {
				continue
			}
			ns, nsErr := os.Readlink(filepath.Join(proc, "ns", "pid"))
			groups, gErr := os.ReadFile(filepath.Join(proc, "cgroup"))
			if nsErr == nil && gErr == nil && ns != ours && containerGroup.Match(groups) {
				continue
			}
			alive++
			_ = syscall.Kill(pid, syscall.SIGKILL) // gone already is fine
		}
		if alive == 0 {
			return nil
		}
		if time.Now().After(end) {
			return errStays
		}
	}
}
