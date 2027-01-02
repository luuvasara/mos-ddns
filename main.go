// mos-ddns is the helper behind the Dynamic DNS page of MOS. It does not update any
// record itself: that is ddns-updater (https://github.com/qdm12/ddns-updater), which
// this program configures, runs without its own web page, and watches.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// NameStatus is what the page shows of one name.
type NameStatus struct {
	Name    string    `json:"name"`
	Sent    string    `json:"sent"`
	Changed time.Time `json:"changed"`
	Success time.Time `json:"success"`
	Holds   string    `json:"holds"`
	Stopped bool      `json:"stopped"`
	Words   string    `json:"words"`
	Error   string    `json:"error"`
	Warning string    `json:"warning"`
	Reach   string    `json:"reach"`
	// MOS has not yet taken the message about this name.
	Undelivered bool `json:"undelivered"`
}

type entryStatus struct {
	shown
	Names []NameStatus `json:"names"`
}

// Status is the answer to the page. It holds no secret.
type Status struct {
	Rev     string        `json:"rev"`
	Options Options       `json:"options"`
	Entries []entryStatus `json:"entries"`
	Running bool          `json:"running"`
	Log     []string      `json:"log"`
	Problem string        `json:"problem"`
}

func status(ctx context.Context) Status {
	// Before the reading: a change in between makes the next save ask again.
	out := Status{Rev: revision(), Entries: []entryStatus{}, Log: []string{}}
	entries, err := loadEntries()
	if err != nil {
		out.Log = append(out.Log, err.Error())
	}
	if out.Options, err = loadOptions(); err != nil {
		out.Log = append(out.Log, err.Error())
	}
	h, _, err := keptHistory()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		out.Problem = "The history of updates on the stick could not be read: " + err.Error() + ". Addresses and times are missing until the next update."
	}
	if why, err := os.ReadFile(problemPath()); err == nil {
		out.Problem = "The history that ddns-updater wrote could not be read: " + string(why) + ". Addresses and times are not current."
	}
	s := loadState()
	waiting := undeliveredNotes()
	if waiting[noteKey(faultKey, "")] {
		out.Problem = strings.TrimSpace(out.Problem + " Notification not delivered: MOS did not take the message about the updating as a whole. It is tried again.")
	}
	var wg sync.WaitGroup
	six := map[[2]int]bool{}
	for i, v := range view(entries) {
		e := entries[i]
		es := entryStatus{shown: v, Names: []NameStatus{}}
		for _, name := range names(e) {
			v6, _ := h.newest(e, name)
			six[[2]int{i, len(es.Names)}] = v6
			n := NameStatus{Name: name}
			n.Undelivered = waiting[noteKey(hashOf(e), name)]
			n.Sent, n.Changed, n.Success = h.latest(name, v6)
			if st := s.Entries[hashOf(e)]; st.Name == name && st.Error != "" {
				n.Stopped, n.Words, n.Error = st.Stopped, plain(st.Error), redact(st.Error, entries)
			} else {
				n.Stopped = st.Stopped
			}
			if ip, err := parseAddr(n.Sent); err == nil {
				if why := notPublic(ip); why != "" {
					n.Warning, n.Reach = "The address sent is "+why+".", reach(ip)
				}
			}
			es.Names = append(es.Names, n)
		}
		out.Entries = append(out.Entries, es)
	}
	for i := range out.Entries {
		for j := range out.Entries[i].Names {
			n, v6 := &out.Entries[i].Names[j], six[[2]int{i, j}]
			wg.Add(1)
			go func() {
				defer wg.Done()
				ips, err := lookup(ctx, n.Name, v6)
				n.Holds = list(ips)
				if err != nil {
					n.Holds = "could not be looked up"
				}
			}()
		}
	}
	wg.Wait()
	out.Running = running()
	if b, err := os.ReadFile(filepath.Join(runDir, "updater.log")); err == nil {
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		out.Log = append(out.Log, lines[max(0, len(lines)-30):]...)
	}
	return out
}

func command(args []string) (any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	ok := map[string]bool{"ok": true}
	switch args[0] {
	case "status":
		return status(ctx), nil
	case "prepare":
		path, err := prepare()
		return map[string]string{"path": path}, err
	case "apply":
		if len(args) != 2 {
			return nil, errors.New("apply takes the file prepare named")
		}
		if err := apply(args[1]); err != nil {
			return nil, err
		}
		return ok, ensure()
	case "check":
		entries, err := loadEntries()
		if err != nil {
			return nil, err
		}
		o, err := loadOptions()
		if err != nil {
			return nil, err
		}
		return map[string]any{"names": check(ctx, entries, o, ask, lookup)}, nil
	case "retry":
		entries, err := loadEntries()
		if err != nil {
			return nil, err
		}
		if len(args) != 3 {
			return nil, errors.New("retry takes the number of the entry and the revision of the list")
		}
		if args[2] != revision() {
			return nil, errors.New(changedMeanwhile)
		}
		i, err := strconv.Atoi(args[1])
		if err != nil || i < 0 || i >= len(entries) {
			return nil, errors.New("no such entry")
		}
		forget(entries[i])
		return ok, ensure()
	case "restart": // after an install or update: the supervisor still runs the version before
		if err := stopSupervisor(); err != nil {
			return nil, err
		}
		return ok, ensure()
	case "ensure":
		return ok, ensure()
	case "now":
		return ok, updateNow()
	case "remove":
		return ok, removeAll()
	}
	return nil, errors.New("commands: status, check, prepare, apply FILE, retry N REV, now, ensure, restart, run, remove")
}

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		args = []string{"help"}
	}
	if args[0] == "run" {
		f, err := lock()
		if err != nil {
			return // one is running
		}
		defer f.Close()
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		defer stop()
		if err := supervise(ctx); err != nil {
			fmt.Fprintln(os.Stderr, err)
			(&journal{}).add("mos-ddns: " + err.Error())
			fault(err)
		}
		return
	}
	v, err := command(args)
	if err != nil {
		v = map[string]string{"error": err.Error()}
	}
	if encodeErr := json.NewEncoder(os.Stdout).Encode(v); encodeErr != nil {
		fmt.Fprintln(os.Stderr, encodeErr)
		os.Exit(1)
	}
	// The page reads the answer; the boot and uninstall functions read the exit code.
	if err != nil && (args[0] == "ensure" || args[0] == "remove" || args[0] == "help") {
		os.Exit(1)
	}
}
