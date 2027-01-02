package main

// What keeps the updating from running at all: settings that cannot be read, a
// program that cannot be started or keeps ending. It is told once for each
// reason, and once when it works again. The mark is on the stick, so that
// neither a new supervisor nor a restart of the server says it again.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
)

// faultKey stands for an entry in the key of a message that is about none.
const faultKey = "fault"

// Numbers in a reason, ex. in the name of a temporary folder, do not make it a new one.
var numbers = regexp.MustCompile(`[0-9]+`)

func faultPath() string { return filepath.Join(pluginDir, "fault.json") }

// fault tells why nothing is updated.
func fault(reason error) {
	entries, _ := loadEntries() // unreadable ones hold nothing to take out of the text
	text := redact(reason.Error(), entries)
	mark := numbers.ReplaceAllString(text, "#")
	changeMark(func(said string) {
		if said == mark {
			return
		}
		if err := writeFile(faultPath(), []byte(mark), 0o600); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		if !post(noteKey(faultKey, ""), "Dynamic DNS is not updating: "+text+". The names may keep an old address. See the Dynamic DNS page; it is tried again every minute.", "warning") {
			putMark(said) // neither told nor in line: the next check says it
		}
	})
}

// faultOver forgets the fault; say is false where updating was switched off.
func faultOver(say bool) {
	if _, err := os.Stat(faultPath()); err != nil {
		return
	}
	changeMark(func(said string) {
		if said == "" {
			return
		}
		if err := os.Remove(faultPath()); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return
		}
		if say {
			if !post(noteKey(faultKey, ""), "Dynamic DNS is updating again.", "normal") {
				putMark(said)
			}
		} else {
			dropNotes(faultKey)
		}
	})
}

// putMark brings back what was there before a message that got nowhere.
func putMark(said string) {
	err := os.Remove(faultPath())
	if said != "" {
		err = writeFile(faultPath(), []byte(said), 0o600)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintln(os.Stderr, err)
	}
}

// changeMark gives f what was said last, one process at a time.
func changeMark(f func(said string)) {
	l, err := waitLock("fault.lock")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return
	}
	defer l.Close()
	said, err := os.ReadFile(faultPath())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintln(os.Stderr, err)
		return
	}
	f(string(said))
}
