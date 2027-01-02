package main

// Messages for MOS that it has not taken yet. MOS's notifier can be away, ex.
// while the server starts, so a message stays on the stick until it is taken. It
// is tried at the event and then by the minute check, with growing gaps up to an
// hour. One message waits for each name of an entry: a newer one replaces it.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	longestGap = time.Hour
	cronSlack  = 10 * time.Second // the minute check does not come to the second
)

type note struct {
	Message  string `json:"message"`
	Priority string `json:"priority"`
}

type attempt struct {
	Tries int       `json:"tries"`
	Next  time.Time `json:"next"`
}

func outboxPath() string   { return filepath.Join(pluginDir, "outbox.json") }
func attemptsPath() string { return filepath.Join(runDir, "outbox-tries.json") }

// noteKey names the entry, by its hash, and the name in it.
func noteKey(entry, name string) string { return entry + " " + name }

func gap(tries int) time.Duration {
	return min(time.Minute<<min(tries-1, 6), longestGap)
}

// outbox runs change on what waits and saves it, one process at a time: the
// supervisor and the minute check both come here.
func outbox(change func(waiting map[string]note, tried map[string]attempt)) error {
	l, err := waitLock("outbox.lock")
	if err != nil {
		return err
	}
	defer l.Close()
	waiting, tried := map[string]note{}, map[string]attempt{}
	if err := readJSON(outboxPath(), &waiting); err != nil {
		// A file that cannot be read may still hold messages: leave it as it is.
		// One that was read and is no JSON holds nothing that could be sent.
		var unread *fs.PathError
		if errors.As(err, &unread) {
			return err
		}
		fmt.Fprintln(os.Stderr, err)
		waiting = map[string]note{}
	}
	if err := readJSON(attemptsPath(), &tried); err != nil {
		fmt.Fprintln(os.Stderr, err)
		tried = map[string]attempt{}
	}
	change(waiting, tried)
	return errors.Join(keep(outboxPath(), waiting, len(waiting)), keep(attemptsPath(), tried, len(tried)))
}

// keep writes v where it differs from the file, and removes the file when empty.
func keep(path string, v any, n int) error {
	if n == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if old, err := os.ReadFile(path); err == nil && string(old) == string(b) {
		return nil
	}
	return writeFile(path, b, 0o600)
}

// waitLock holds a lock of runDir until the file is closed, waiting for it.
func waitLock(name string) (*os.File, error) {
	if err := os.MkdirAll(runDir, 0o711); err != nil {
		return nil, err
	}
	l, err := os.OpenFile(filepath.Join(runDir, name), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(l.Fd()), syscall.LOCK_EX); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

// post puts a message in line, in place of an older one for the same name, and
// tries to hand it over at once. It is false if the message is neither in line nor told.
func post(key, message, priority string) bool {
	err := outbox(func(waiting map[string]note, tried map[string]attempt) {
		waiting[key] = note{message, priority}
		delete(tried, key)
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "the message could not be put in line:", err)
		if err := send(title, message, priority); err != nil { // one try, at least
			fmt.Fprintln(os.Stderr, "notification not delivered:", err)
			return false
		}
		return true
	}
	deliver()
	return true
}

// deliver hands over what is due. What is about an entry that was changed or
// removed is dropped.
func deliver() {
	err := outbox(func(waiting map[string]note, tried map[string]attempt) {
		// Read under the lock: a message put in line meanwhile has its entry saved.
		entries, loadErr := loadEntries()
		here := map[string]bool{}
		for _, e := range entries {
			here[hashOf(e)] = true
		}
		var down error // after one failure the others wait too, without a try each
		for key, n := range waiting {
			if entry, _, _ := strings.Cut(key, " "); entry != faultKey && loadErr == nil && !here[entry] {
				delete(waiting, key)
				continue
			}
			a := tried[key]
			if time.Now().Before(a.Next) {
				continue
			}
			if down == nil {
				if down = send(title, n.Message, n.Priority); down == nil {
					delete(waiting, key)
					continue
				}
				fmt.Fprintln(os.Stderr, "notification not delivered:", down)
			}
			a.Tries++
			a.Next = time.Now().Add(gap(a.Tries) - cronSlack)
			tried[key] = a
		}
		for key := range tried {
			if _, ok := waiting[key]; !ok {
				delete(tried, key)
			}
		}
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "the waiting messages could not be saved:", err)
	}
}

// undeliveredNotes are the keys of what waits.
func undeliveredNotes() map[string]bool {
	waiting := map[string]note{}
	if err := readJSON(outboxPath(), &waiting); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	out := map[string]bool{}
	for key := range waiting {
		out[key] = true
	}
	return out
}

// dropNotes takes back what waits for an entry.
func dropNotes(entry string) {
	err := outbox(func(waiting map[string]note, tried map[string]attempt) {
		for key := range waiting {
			if strings.HasPrefix(key, entry+" ") {
				delete(waiting, key)
				delete(tried, key)
			}
		}
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "the waiting messages could not be saved:", err)
	}
}
