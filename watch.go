package main

// What the program says in its log, and what the plugin does about it. ddns-updater
// tries again every interval whatever the answer was; here a refusal takes the
// entry out until its settings change.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

var refusals = []struct{ sign, words string }{
	{"bad authentication", "The service did not accept the user name, password or token."},
	// Some providers hand the service's own dyndns word on as an answer they do not know.
	{"unknown response received: badauth", "The service did not accept the user name or password."},
	{"unknown response received: !donator", "The account may not use this at the service."},
	{"unknown response received: !yours", "The name belongs to another account."},
	{"unknown response received: nohost", "The service knows no such name in this account."},
	{"unknown response received: notfqdn", "The service says this is not a full host name."},
	{"unknown response received: abuse", "The service has blocked this name for abuse. Sort that out with the service before trying again."},
	{"unknown response received: badagent", "The service refuses this program."},
	{"unknown response received: Invalid request", "The service does not know this update address. Copy it again from the record there."},
	{"banned due to abuse", "The service has blocked this name for abuse. Sort that out with the service before trying again."},
	{"user agent is banned", "The service refuses this program."},
	{"hostname does not exist", "The service knows no such name in this account."},
	{"account is inactive", "The account at the service is inactive."},
	{"record disabled", "The record is switched off at the service."},
	{"feature is not available", "The account may not use this at the service."},
	{"domain not found", "The service knows no such domain in this account."},
	{"zone not found", "The service shows no such zone to this token."},
	{"HTTP status is not valid: 401", "The service did not accept the sign-in (401)."},
	{"HTTP status is not valid: 403", "The service says this token or account may not do it (403)."},
}

var passingSigns = []struct{ sign, words string }{
	{"HTTP status is not valid: 5", "The service has a fault of its own."},
	{"server side DNS error", "The service has a fault of its own."},
	{"rate limit", "The service says there were too many requests."},
	{"HTTP status is not valid: 429", "The service says there were too many requests."},
	{"no such host", "A name could not be looked up. Is the server online?"},
	{"dial ", "The service could not be reached."},
	{"deadline exceeded", "The service did not answer in time."},
	{"Client.Timeout", "The service did not answer in time."},
	{"EOF", "The connection broke off."},
	{"connection reset", "The connection broke off."},
	{"tls:", "No safe connection could be made. Is the clock of the server right?"},
}

func classify(msg string) kind {
	for _, r := range refusals {
		if strings.Contains(msg, r.sign) {
			return refused
		}
	}
	for _, p := range passingSigns {
		if strings.Contains(msg, p.sign) {
			return passing
		}
	}
	return unclear
}

// plain says an error in everyday words.
func plain(msg string) string {
	for _, list := range [][]struct{ sign, words string }{refusals, passingSigns} {
		for _, r := range list {
			if strings.Contains(msg, r.sign) {
				return r.words
			}
		}
	}
	return "The service did not accept the update. Its answer is below; check the name and the fields."
}

type entryState struct {
	Name     string    `json:"name"`
	Family   string    `json:"family,omitempty"`
	Stopped  bool      `json:"stopped,omitempty"`
	Error    string    `json:"error,omitempty"`
	At       time.Time `json:"at"`
	Fails    int       `json:"fails,omitempty"`
	Unclear  int       `json:"unclear,omitempty"`
	Notified bool      `json:"notified,omitempty"`
}

type state struct {
	Entries map[string]entryState `json:"entries"`
}

// The state lives in memory; the stick gets only what must outlast a restart,
// and is written only when that changes.
func lasting(s state) state {
	out := state{Entries: map[string]entryState{}}
	for k, e := range s.Entries {
		if e.Stopped || e.Notified {
			e.Fails, e.Unclear = 0, 0
			out.Entries[k] = e
		}
	}
	return out
}

func loadState() state {
	s := state{}
	runFile := filepath.Join(runDir, "state.json")
	if err := readJSON(runFile, &s); err != nil {
		fmt.Fprintln(os.Stderr, err)
		s = state{}
	}
	if s.Entries == nil {
		if err := readJSON(filepath.Join(pluginDir, "state.json"), &s); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}
	if s.Entries == nil {
		s.Entries = map[string]entryState{}
	}
	return s
}

func saveState(s state) {
	save := func(path string, v state) {
		b, err := json.Marshal(v)
		if err == nil {
			old, unread := os.ReadFile(path)
			switch {
			case unread != nil && !errors.Is(unread, fs.ErrNotExist):
				err = unread // what cannot be read is not replaced by what is left without it
			case unread == nil && string(old) == string(b):
				return
			default:
				err = writeFile(path, b, 0o600)
			}
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "the state could not be saved:", err)
		}
	}
	save(filepath.Join(runDir, "state.json"), s)
	save(filepath.Join(pluginDir, "state.json"), lasting(s))
}

// changeState loads the state, lets change work on it and saves it, one process
// at a time: the supervisor and "try again" both write it.
func changeState(change func(s state)) {
	l, err := waitLock("state.lock")
	if err != nil {
		fmt.Fprintln(os.Stderr, "the state could not be locked:", err)
	} else {
		defer l.Close()
	}
	s := loadState()
	change(s)
	saveState(s)
}

// active are the entries that are not stopped.
func active(entries []Entry) []Entry {
	s := loadState()
	out := []Entry{}
	for _, e := range entries {
		if !s.Entries[hashOf(e)].Stopped {
			out = append(out, e)
		}
	}
	return out
}

// forget drops what is held against an entry: the "try again" button.
func forget(e Entry) {
	changeState(func(s state) { delete(s.Entries, hashOf(e)) })
	dropNotes(hashOf(e))
}

type watcher struct {
	entries []Entry
	post    func(key, message, priority string) // key: see noteKey
	current int                                 // the entry the last line was about, plus one
	name    string
}

func newWatcher(entries []Entry) *watcher {
	return &watcher{entries: entries, post: func(key, message, priority string) { post(key, message, priority) }}
}

var updating = regexp.MustCompile(`Updating record \[domain: (\S+) \| owner: (\S+) \| provider: (\S+) \| ip: ([^\]]+)\]`)
var errorLine = regexp.MustCompile(`\sERROR\s+(.*)`)

func (w *watcher) line(l string) (stopped bool) {
	current, name := w.current, w.name
	w.current = 0
	if m := updating.FindStringSubmatch(l); m != nil {
		full := m[1]
		if m[2] != "@" {
			full = m[2] + "." + m[1]
		}
		for i, e := range w.entries {
			if programID(e) == m[3] && family(e) == m[4] && slices.Contains(names(e), full) {
				w.current, w.name = i+1, full
			}
		}
		return false
	}
	m := errorLine.FindStringSubmatch(l)
	if m == nil || current == 0 {
		return false
	}
	// A successful update logs nothing, so the next cycle's own faults may follow its line.
	for _, other := range []string{"obtaining ", "IPv6 is not supported", "setting initial", "pinging "} {
		if strings.HasPrefix(m[1], other) {
			return false
		}
	}
	return w.failure(w.entries[current-1], name, m[1])
}

func (w *watcher) failure(e Entry, name, msg string) bool {
	h := hashOf(e)
	var message string
	stopped := false
	changeState(func(s state) { message, stopped = held(s, h, family(e), name, msg) })
	if message != "" {
		w.post(noteKey(h, name), message, "warning") // saved before, so that a restart does not tell it again
	}
	return stopped
}

// held notes a failure against an entry and says what to tell, and whether the
// entry is now taken out.
func held(s state, h, family, name, msg string) (message string, stopped bool) {
	st := s.Entries[h]
	if st.Stopped {
		return "", false
	}
	st.Name, st.Family, st.Error, st.At = name, family, msg, time.Now()
	st.Fails++
	k := classify(msg)
	if k == unclear {
		st.Unclear++
	}
	st.Stopped = k == refused || st.Unclear >= 5
	switch {
	case st.Stopped:
		message = name + ": updating is stopped until you change its settings or press Try again. " + plain(msg)
	case st.Fails >= 3 && !st.Notified:
		message = name + ": the address could not be updated three times. " + plain(msg)
	}
	st.Notified = st.Notified || message != ""
	s.Entries[h] = st
	return message, st.Stopped
}

// successes ends what was held against a name once the program records a success
// for it in the same address family.
func (w *watcher) successes(h history) {
	recovered := map[string]string{} // key of the message to the name
	changeState(func(s state) {
		for key, st := range s.Entries {
			for _, e := range w.entries {
				// The IPv4 and the IPv6 entry of one name fail and recover apart.
				if !slices.Contains(names(e), st.Name) || (st.Family != "" && st.Family != family(e)) {
					continue
				}
				_, ok := h.newest(e, st.Name)
				if ok.After(st.At) {
					delete(s.Entries, key)
					if st.Notified {
						recovered[noteKey(hashOf(e), st.Name)] = st.Name // the settings may have changed since
					}
				}
				break
			}
		}
	})
	for key, name := range recovered {
		w.post(key, name+": updating works again.", "normal")
	}
}

// newest says which family of an entry had the latest success for a name, and when.
func (h history) newest(e Entry, name string) (v6 bool, success time.Time) {
	_, _, four := h.latest(name, false)
	_, _, six := h.latest(name, true)
	switch family(e) {
	case "ipv4":
		return false, four
	case "ipv6":
		return true, six
	}
	if six.After(four) {
		return true, six
	}
	return false, four
}

// latest is the last address the program recorded for a name in one family, when it
// first recorded it, and when it last did.
func (h history) latest(name string, v6 bool) (ip string, changed, success time.Time) {
	for _, r := range h.Records {
		full := r.Domain
		if r.Owner != "@" && r.Owner != "" {
			full = r.Owner + "." + r.Domain
		}
		if full != name {
			continue
		}
		for _, ev := range r.IPs {
			if strings.Contains(ev.IP, ":") != v6 {
				continue
			}
			if ev.IP != ip {
				ip, changed = ev.IP, ev.Time
			}
			success = ev.Time
		}
	}
	return ip, changed, success
}
