package main

// The program's folder. ddns-updater runs as a user of its own and is treated as
// if it could be taken over, so that nothing it does can turn root against the
// server: the folders and its config.json are root's, only one data folder, made
// anew at each start, is the program's, and root reads from that one file only,
// through a handle on the folder, and believes nothing it has not checked.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

const mostHistory = 1 << 20

func programDir() string { return filepath.Join(runDir, "program") }

// dataDir is the one folder the program may write. The handle is taken while the
// folder is still root's, so it stays the same folder whatever is done with names.
type dataDir struct {
	path string
	f    *os.File
}

func (d *dataDir) close() {
	_ = d.f.Close() // only ever read through
}

// parseHistory takes the known parts of an updates.json and checks each. What
// comes back as bytes is built anew from those parts.
func parseHistory(b []byte) (history, []byte, error) {
	var in history
	if err := json.Unmarshal(b, &in); err != nil {
		return history{}, nil, errors.New("it is not the JSON expected")
	}
	if len(in.Records) > 500 {
		return history{}, nil, errors.New("it has too many records")
	}
	part := regexp.MustCompile(`^[A-Za-z0-9_*.@-]{1,253}$`)
	for _, r := range in.Records {
		if !part.MatchString(r.Domain) || !part.MatchString(r.Owner) {
			return history{}, nil, errors.New("it holds a name that is none")
		}
		var last time.Time
		for i, ev := range r.IPs {
			if ip, err := netip.ParseAddr(ev.IP); err != nil || ip.Zone() != "" || ev.Time.IsZero() {
				return history{}, nil, errors.New("it holds an entry without an address or a time")
			}
			// ddns-updater refuses to start on times that go back, as after a clock
			// was corrected. The order is the order things happened in; it stays.
			if ev.Time.Before(last) {
				r.IPs[i].Time = last
			}
			last = r.IPs[i].Time
		}
	}
	out, err := json.Marshal(in)
	return in, out, err
}

// readChecked reads an open updates.json: a plain file, not too large.
func readChecked(f *os.File) (history, []byte, error) {
	info, err := f.Stat()
	if err != nil {
		return history{}, nil, err
	}
	if !info.Mode().IsRegular() {
		return history{}, nil, errors.New("it is not a plain file")
	}
	if info.Size() > mostHistory {
		return history{}, nil, errors.New("it is over 1 MB")
	}
	b, err := io.ReadAll(io.LimitReader(f, mostHistory+1))
	if err != nil {
		return history{}, nil, err
	}
	if len(b) > mostHistory {
		return history{}, nil, errors.New("it is over 1 MB")
	}
	return parseHistory(b)
}

// keptHistory is the copy on the stick, which only root writes.
func keptHistory() (history, []byte, error) {
	f, err := os.OpenFile(filepath.Join(pluginDir, "updates.json"), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return history{}, nil, err
	}
	defer f.Close()
	return readChecked(f)
}

// read is what the program recorded. A link is not followed, a pipe does not
// block, and the file must be the program's own and no second name of another.
func (d *dataDir) read() (history, []byte, error) {
	fd, err := syscall.Openat(int(d.f.Fd()), "updates.json", syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if errors.Is(err, syscall.ENOENT) {
		return history{}, nil, fs.ErrNotExist
	}
	if err != nil {
		return history{}, nil, errors.New("it cannot be opened as a plain file")
	}
	f := os.NewFile(uintptr(fd), "updates.json")
	defer f.Close()
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		return history{}, nil, err
	}
	if st.Uid != uid || st.Nlink != 1 {
		return history{}, nil, errors.New("it is not the program's own file")
	}
	return readChecked(f)
}

// rootFolder makes path a folder of root's that the program's group may pass
// through and nobody else may change. Anything else standing there goes; a link
// is removed, not followed.
func rootFolder(path string) error {
	info, err := os.Lstat(path)
	if err == nil {
		st, ok := info.Sys().(*syscall.Stat_t)
		if !info.IsDir() || !ok || st.Uid != 0 {
			if err := os.RemoveAll(path); err != nil {
				return err
			}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Mkdir(path, 0o750); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	if err := os.Lchown(path, 0, uid); err != nil {
		return err
	}
	return os.Chmod(path, 0o750)
}

// prepareProgram lays out the program's folder in memory. It is called only
// while the program does not run.
func prepareProgram(entries []Entry) (*dataDir, error) {
	// Nothing of an earlier start may run while root works in its folder.
	if err := endAll(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(runDir, 0o711); err != nil {
		return nil, err
	}
	// The folders above are only passed through, never listed.
	if err := os.Chmod(runDir, 0o711); err != nil {
		return nil, err
	}
	if err := rootFolder(programDir()); err != nil {
		return nil, err
	}
	old, err := os.ReadDir(programDir())
	if err != nil {
		return nil, err
	}
	for _, e := range old {
		if strings.HasPrefix(e.Name(), "data") {
			// RemoveAll walks by handles and removes links without following them.
			if err := os.RemoveAll(filepath.Join(programDir(), e.Name())); err != nil {
				return nil, err
			}
		}
	}

	b, err := json.Marshal(config{Settings: forProgram(entries)})
	if err != nil {
		return nil, err
	}
	cfg := filepath.Join(programDir(), "config.json")
	if err := writeFile(cfg, b, 0o640); err != nil {
		return nil, err
	}
	if err := os.Lchown(cfg, 0, uid); err != nil {
		return nil, err
	}
	if err := os.Chmod(cfg, 0o640); err != nil {
		return nil, err
	}

	// A new empty folder, filled while it is still root's and handed over last.
	path, err := os.MkdirTemp(programDir(), "data-")
	if err != nil {
		return nil, err
	}
	_, kept, err := keptHistory()
	switch {
	case err == nil:
		updates := filepath.Join(path, "updates.json")
		if err := writeFile(updates, kept, 0o600); err != nil {
			return nil, err
		}
		if err := os.Lchown(updates, uid, uid); err != nil {
			return nil, err
		}
	case !errors.Is(err, fs.ErrNotExist):
		fmt.Fprintln(os.Stderr, "the history on the stick is left aside:", err)
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	if err := f.Chown(uid, uid); err != nil {
		f.Close()
		return nil, err
	}
	return &dataDir{path: path, f: f}, nil
}

func problemPath() string { return filepath.Join(runDir, "history-problem") }

// keepHistory copies what the program recorded to the stick when it has changed,
// and only then.
func keepHistory(w *watcher, d *dataDir) {
	h, b, err := d.read()
	if errors.Is(err, fs.ErrNotExist) {
		return // nothing written yet
	}
	if err != nil {
		// Also seen for a moment while the program writes; the next look clears it.
		if werr := writeFile(problemPath(), []byte(err.Error()), 0o600); werr != nil {
			fmt.Fprintln(os.Stderr, werr)
		}
		return
	}
	if err := os.Remove(problemPath()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintln(os.Stderr, err)
	}
	if _, old, err := keptHistory(); err != nil || string(old) != string(b) {
		if err := writeFile(filepath.Join(pluginDir, "updates.json"), b, 0o600); err != nil {
			fmt.Fprintln(os.Stderr, "the history could not be kept:", err)
		}
	}
	w.successes(h)
}
