package main

// The program's folder, as its unprivileged user could turn it against root once
// the program were taken over. root's own files must stay unread and unchanged.

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// theirs is a file of root's elsewhere. It reads as a history, so that a copy of it
// anywhere shows that it was read.
const theirs = `{"records":[{"domain":"example.org","owner":"@","ips":[{"ip":"9.9.9.9","time":"2026-01-01T00:00:00Z"}]}]}`

var entriesHere = []Entry{{"provider": "desec", "domain": "example.org", "token": "tok-123456789", "ip_version": "ipv4"}}

func victim(t *testing.T, body string) (dir, file string) {
	t.Helper()
	dir = t.TempDir()
	file = filepath.Join(dir, "updates.json")
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, file
}

// untouched: same content, same owner, same mode, and nothing new beside it.
func untouched(t *testing.T, dir, file, body string) {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil || string(b) != body {
		t.Errorf("root's file was changed or is gone: %q %v", b, err)
	}
	var st syscall.Stat_t
	if err := syscall.Stat(file, &st); err == nil && (st.Uid != 0 || st.Mode&0o777 != 0o600) {
		t.Errorf("root's file is now %d %o", st.Uid, st.Mode&0o777)
	}
	if err := syscall.Stat(dir, &st); err == nil && st.Uid != 0 {
		t.Errorf("root's folder is now of %d", st.Uid)
	}
	if list, err := os.ReadDir(dir); err != nil || len(list) != 1 {
		t.Errorf("root's folder holds %v %v", list, err)
	}
}

// unread: nothing of it reached the stick or the page, and the page says so.
func unread(t *testing.T, mustSay bool) {
	t.Helper()
	stick, err := os.ReadFile(filepath.Join(pluginDir, "updates.json"))
	if err == nil && strings.Contains(string(stick), "9.9.9.9") {
		t.Errorf("root's file was copied to the stick")
	}
	page, err := json.Marshal(status(context.Background()))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(page), "9.9.9.9") {
		t.Errorf("root's file reached the page")
	}
	if mustSay && !strings.Contains(string(page), "could not be read") {
		t.Errorf("the page does not say that the history could not be read: %s", page)
	}
}

// asTheProgram writes a file the way the program's user would.
func asTheProgram(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Lchown(path, 64531, 64531); err != nil {
		t.Fatal(err)
	}
}

func TestASecondNameOfAnothersFileIsNotRead(t *testing.T) {
	sandbox(t)
	data, keep := prepared(t)
	_, file := victim(t, theirs)
	if err := os.Link(file, filepath.Join(data, "updates.json")); err != nil {
		t.Fatal(err)
	}
	keep(silent())
	unread(t, true)
}

func TestAProgramLeftBehindIsEndedBeforeTheNextStart(t *testing.T) {
	sandbox(t)
	_, ended := started(t, true, "sleep", "60")
	prepared(t)
	mustEnd(t, ended)
}

// The tests below name the group themselves and fill it without the program's help.
const group = "/sys/fs/cgroup/mos-ddns"

// started runs a command as the program's user, in the plugin's group or outside it.
func started(t *testing.T, inGroup bool, name string, args ...string) (*exec.Cmd, chan error) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 64531, Gid: 64531, Groups: []uint32{}}}
	if inGroup {
		if err := os.Mkdir(group, 0o755); err != nil && !os.IsExist(err) {
			t.Fatal(err)
		}
		f, err := os.Open(group)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		cmd.SysProcAttr.UseCgroupFD, cmd.SysProcAttr.CgroupFD = true, int(f.Fd())
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	return cmd, ended
}

func mustEnd(t *testing.T, ended chan error) {
	t.Helper()
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Error("it still runs")
	}
}

// newNamespaces waits until the process has made a mount namespace of its own.
func newNamespaces(t *testing.T, pid int) {
	t.Helper()
	ours, err := os.Readlink("/proc/self/ns/mnt")
	if err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(3 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		theirs, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/ns/mnt")
		if err == nil && theirs != ours {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("control: no namespace of its own here: %q %v", theirs, err)
		}
	}
}

func TestAProgramInNamespacesOfItsOwnIsEnded(t *testing.T) {
	sandbox(t)
	cmd, ended := started(t, true, "unshare", "-Um", "--propagation", "unchanged", "sleep", "60")
	newNamespaces(t, cmd.Process.Pid)
	prepared(t)
	mustEnd(t, ended)
}

func TestTheSameUserNumberOutsideTheGroupIsLeftAlone(t *testing.T) {
	sandbox(t)
	_, ended := started(t, false, "sleep", "60") // as a container's process would be
	prepared(t)
	select {
	case <-ended:
		t.Error("another's process was ended")
	case <-time.After(500 * time.Millisecond):
	}
}

// alive is false for a process that is gone or only waits to be collected.
func alive(pid int) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	return err == nil && !strings.Contains(string(b), "\nState:\tZ")
}

func TestADetachedGrandchildIsEnded(t *testing.T) {
	sandbox(t)
	if err := os.Mkdir(group, 0o755); err != nil && !os.IsExist(err) {
		t.Fatal(err)
	}
	f, err := os.Open(group)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cmd := exec.Command("sh", "-c", `(setsid sh -c 'echo $$ >&3; exec sleep 60 3>&-' >/dev/null 2>&1 &) 3>&1`)
	cmd.SysProcAttr = &syscall.SysProcAttr{UseCgroupFD: true, CgroupFD: int(f.Fd()), Credential: &syscall.Credential{Uid: 64531, Gid: 64531, Groups: []uint32{}}}
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || !alive(pid) {
		t.Fatalf("control: the grandchild does not run: %q %v", out, err)
	}
	prepared(t)
	if alive(pid) {
		t.Error("it still runs")
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}

func silent() *watcher {
	return &watcher{entries: entriesHere, post: func(string, string, string) {}}
}

func TestALinkInPlaceOfTheDataFolder(t *testing.T) {
	sandbox(t)
	data, keep := prepared(t)
	dir, file := victim(t, theirs)
	if err := os.RemoveAll(data); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, data); err != nil {
		t.Fatal(err)
	}
	keep(silent())
	unread(t, false)
	untouched(t, dir, file, theirs)
	// The next start, with a file that is no history: nothing may delete or replace it.
	if err := os.WriteFile(file, []byte("root:x:0:0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	prepared(t)
	untouched(t, dir, file, "root:x:0:0\n")
}

func TestALinkInPlaceOfTheHistory(t *testing.T) {
	sandbox(t)
	data, keep := prepared(t)
	dir, file := victim(t, theirs)
	if err := os.Symlink(file, filepath.Join(data, "updates.json")); err != nil {
		t.Fatal(err)
	}
	keep(silent())
	unread(t, true)
	untouched(t, dir, file, theirs)
}

func TestALinkInPlaceOfAParentFolder(t *testing.T) {
	sandbox(t)
	dir, file := victim(t, theirs)
	if err := os.MkdirAll(runDir, 0o711); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, programDir()); err != nil {
		t.Fatal(err)
	}
	_, keep := prepared(t)
	keep(silent())
	unread(t, false)
	untouched(t, dir, file, theirs)
}

func TestAPipeInPlaceOfTheHistory(t *testing.T) {
	sandbox(t)
	data, keep := prepared(t)
	if err := syscall.Mkfifo(filepath.Join(data, "updates.json"), 0o600); err != nil {
		t.Fatal(err)
	}
	keep(silent())
	unread(t, true)
}

func TestAnOverLargeHistory(t *testing.T) {
	sandbox(t)
	data, keep := prepared(t)
	big := theirs + strings.Repeat(" ", 5<<20)
	asTheProgram(t, filepath.Join(data, "updates.json"), big)
	keep(silent())
	unread(t, true)
}

func TestOnlyWhatWasCheckedGoesToTheStick(t *testing.T) {
	sandbox(t)
	data, keep := prepared(t)
	in := `{"records":[{"domain":"example.org","owner":"@","ips":[{"ip":"8.8.8.8","time":"2026-01-01T00:00:00Z"}],"more":"smuggled"}],"extra":"smuggled"}`
	asTheProgram(t, filepath.Join(data, "updates.json"), in)
	keep(silent())
	got, err := os.ReadFile(filepath.Join(pluginDir, "updates.json"))
	if err != nil || !strings.Contains(string(got), "8.8.8.8") || strings.Contains(string(got), "smuggled") {
		t.Errorf("stick: %s %v", got, err)
	}
}
