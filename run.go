package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// How long the program has to run to count as well, and how many ends by itself
// before that are worth a message.
var (
	wellAfter = 10 * time.Minute
	firstWait = 10 * time.Second
)

const toldAfter = 5

var (
	program  = "/usr/lib/mos-ddns/ddns-updater" // the released binary, unchanged
	extraEnv []string                           // for the checks only
)

// uid is the user the program runs as. It is no account of the system and owns nothing but its own folder.
const uid = 64531

// environment is everything the program is told: nothing is inherited.
func environment(o Options, data string) []string {
	v4, v6 := strings.Join(o.V4, ","), strings.Join(o.V6, ",")
	fetch := "http"
	if o.Source == "dns" {
		fetch = "dns"
	}
	return []string{
		"SERVER_ENABLED=no", // its own page asks for no sign-in
		"DATADIR=" + data,
		"CONFIG_FILEPATH=" + filepath.Join(programDir(), "config.json"),
		"PERIOD=" + strconv.Itoa(o.Interval) + "m",
		"BACKUP_PERIOD=0",
		"LOG_LEVEL=info", // debug would log requests with their sign-in
		"UMASK=077",
		"PUBLICIP_FETCHERS=" + fetch,
		"PUBLICIP_HTTP_PROVIDERS=" + v4,
		"PUBLICIPV4_HTTP_PROVIDERS=" + v4,
		"PUBLICIPV6_HTTP_PROVIDERS=" + v6,
		"HOME=" + data,
	}
}

func send(title, message, priority string) error {
	c, err := net.DialTimeout("unix", socket, 2*time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		return err
	}
	return json.NewEncoder(c).Encode(map[string]string{"title": title, "message": message, "priority": priority})
}

type journal struct{ lines []string }

func (j *journal) add(l string) {
	if len(l) > 500 {
		l = l[:500] + "..."
	}
	j.lines = append(j.lines, l)
	if len(j.lines) > 100 {
		j.lines = j.lines[len(j.lines)-100:]
	}
	if err := writeFile(filepath.Join(runDir, "updater.log"), []byte(strings.Join(j.lines, "\n")+"\n"), 0o600); err != nil {
		fmt.Fprintln(os.Stderr, "the log could not be written:", err)
	}
}

func wanted() ([]Entry, Options, string, error) {
	entries, err := loadEntries()
	if err != nil {
		return nil, Options{}, "", err
	}
	o, err := loadOptions()
	if err != nil {
		return nil, o, "", err
	}
	act := active(entries)
	if !o.Enabled {
		act = nil
	}
	now, _ := os.ReadFile(filepath.Join(runDir, "now")) // absent until "Update now" is pressed
	b, err := json.Marshal([]any{act, o, string(now)})
	return act, o, string(b), err
}

// supervise runs the program as long as there is something for it to do.
func supervise(ctx context.Context) error {
	log := &journal{}
	wait, ended := firstWait, 0
	for ctx.Err() == nil {
		entries, o, mark, err := wanted()
		if err != nil || len(entries) == 0 {
			return err
		}
		if err := o.valid(); err != nil {
			return err
		}
		data, err := prepareProgram(entries)
		if err != nil {
			return err
		}
		started := time.Now()
		again, err := once(ctx, entries, o, mark, log, data)
		data.close()
		if err != nil {
			return err
		}
		if again || ctx.Err() != nil {
			ended = 0
			continue
		}
		// It ended by itself: wait, longer each time, unless it had run well.
		if time.Since(started) > wellAfter {
			wait, ended = firstWait, 0
		} else if ended++; ended >= toldAfter {
			fault(errors.New("ddns-updater keeps ending by itself shortly after it is started"))
		}
		log.add(fmt.Sprintf("mos-ddns: the program ended; starting it again in %s", wait))
		for end := time.Now().Add(wait); time.Now().Before(end) && ctx.Err() == nil; {
			time.Sleep(time.Second)
			if _, _, now, err := wanted(); err != nil || now != mark {
				break
			}
		}
		wait = min(wait*2, 30*time.Minute)
	}
	return nil
}

// once runs the program until it ends (false) or has to be started anew (true).
func once(ctx context.Context, entries []Entry, o Options, mark string, log *journal, data *dataDir) (bool, error) {
	read, write, err := os.Pipe()
	if err != nil {
		return false, err
	}
	defer read.Close()
	cmd := exec.Command(program)
	cmd.Env = append(environment(o, data.path), extraEnv...)
	cmd.Dir = data.path
	cmd.Stdout, cmd.Stderr = write, write
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uid, Gid: uid, Groups: []uint32{}}, Setpgid: true}
	err = startConfined(cmd)
	write.Close()
	if err != nil {
		return false, fmt.Errorf("ddns-updater could not be started: %w", err)
	}
	if err := writeFile(filepath.Join(runDir, "program.pid"), []byte(strconv.Itoa(cmd.Process.Pid)), 0o600); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	lines := make(chan string)
	go func() {
		defer close(lines)
		s := bufio.NewScanner(read)
		s.Buffer(make([]byte, 64<<10), 1<<20)
		for s.Scan() {
			lines <- s.Text()
		}
		_, _ = io.Copy(io.Discard, read) // a line too long for the scanner must not block the program
	}()
	w := newWatcher(entries)
	started := time.Now()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	again, stopping := false, false
	var kill <-chan time.Time
	stop := func() {
		if stopping {
			return
		}
		stopping = true
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) // gone already is fine
		kill = time.After(8 * time.Second)
	}
	done := ctx.Done()
	// Waited for beside the loop: a program may close its output and stay.
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		_ = cmd.Wait() // how it ended is in its log
	}()
	ended, silent := false, false
	var mute <-chan time.Time
	for {
		if ended && silent {
			if err := endAll(); err != nil {
				return false, err
			}
			keepHistory(w, data)
			_ = os.Remove(filepath.Join(runDir, "program.pid"))
			return again, nil
		}
		select {
		case <-exited:
			ended, exited, mute = true, nil, nil
		case <-mute:
			log.add("mos-ddns: the program closed its output and did not end; ending it")
			stop()
		case l, open := <-lines:
			if !open {
				silent, lines = true, nil
				if !ended {
					mute = time.After(8 * time.Second) // what it says can no longer be watched
				}
				continue
			}
			l = redact(l, entries)
			log.add(l)
			if w.line(l) && !stopping {
				again = true
				stop()
			}
		case <-tick.C:
			keepHistory(w, data)
			if !ended && !stopping && time.Since(started) >= wellAfter {
				faultOver(true)
			}
			if _, _, now, err := wanted(); (err != nil || now != mark) && !stopping {
				again = true
				stop()
			}
		case <-done:
			done = nil
			stop()
		case <-kill:
			// Also what left its process group or session, and may still hold its output open.
			if err := endAll(); err != nil {
				fmt.Fprintln(os.Stderr, err)
				kill = time.After(8 * time.Second)
			}
		}
	}
}

// updaterPid is the program's process number, "" when it does not run.
func updaterPid() string {
	b, err := os.ReadFile(filepath.Join(runDir, "program.pid"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// lock takes the supervisor's lock, held as long as the file stays open.
func lock() (*os.File, error) {
	if err := os.MkdirAll(runDir, 0o711); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(runDir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func running() bool {
	f, err := lock()
	if err != nil {
		return true
	}
	f.Close()
	return false
}

// ensure starts the supervisor if there is work for it and it is not running.
func ensure() error {
	deliver() // first: it has to happen also when nothing is to run
	clearHanded()
	entries, _, _, err := wanted()
	if err != nil {
		fault(err)
		return err
	}
	if len(entries) == 0 {
		faultOver(false) // switched off or no name: nothing is meant to run
	}
	if running() {
		return nil
	}
	if len(entries) == 0 {
		return endAll() // what a supervisor that was killed left behind
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(self, "run")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// supervisors are the running "mos-ddns run", also one of a version whose file is replaced.
func supervisors() []int {
	var out []int
	list, _ := filepath.Glob("/proc/[0-9]*/cmdline") // a fixed pattern cannot fail
	for _, name := range list {
		b, err := os.ReadFile(name)
		if err != nil {
			continue // it has ended since
		}
		a := strings.Split(string(b), "\x00")
		pid, err := strconv.Atoi(filepath.Base(filepath.Dir(name)))
		if err == nil && pid != os.Getpid() && len(a) == 3 && filepath.Base(a[0]) == "mos-ddns" && a[1] == "run" {
			out = append(out, pid)
		}
	}
	return out
}

// stopSupervisor ends the supervisor, which ends its program first.
func stopSupervisor() error {
	for _, pid := range supervisors() {
		if err := syscall.Kill(pid, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
			return err
		}
	}
	for end := time.Now().Add(20 * time.Second); len(supervisors()) > 0; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			return errors.New("the supervisor did not stop")
		}
	}
	return nil
}

// removeAll stops the supervisor and takes settings, tokens and history off the stick.
func removeAll() error {
	o := defaults()
	o.Enabled = false
	b, err := json.Marshal(o)
	if err != nil {
		return err
	}
	if err := writeFile(optionsPath(), b, 0o600); err != nil {
		return err
	}
	for end := time.Now().Add(15 * time.Second); running(); time.Sleep(200 * time.Millisecond) {
		if time.Now().After(end) {
			return errors.New("the supervisor did not stop")
		}
	}
	if err := endAll(); err != nil {
		return err
	}
	for _, name := range []string{"config.json", "fault.json", "options.json", "outbox.json", "state.json", "updates.json"} {
		if err := os.Remove(filepath.Join(pluginDir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return os.RemoveAll(runDir)
}

// updateNow starts the program anew, which makes it look at every name at once.
func updateNow() error {
	if err := writeFile(filepath.Join(runDir, "now"), []byte(time.Now().Format(time.RFC3339Nano)), 0o600); err != nil {
		return err
	}
	return ensure()
}
