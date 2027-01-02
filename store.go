package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

// writeFile replaces a file in one step.
func writeFile(path string, data []byte, mode os.FileMode) error {
	tmp, err := stage(path, data, mode)
	if err != nil {
		return err
	}
	defer os.Remove(tmp) // gone already after the rename
	return os.Rename(tmp, path)
}

// stage writes data in full to a new file beside path and returns its name.
func stage(path string, data []byte, mode os.FileMode) (string, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	r := make([]byte, 6)
	if _, err := rand.Read(r); err != nil {
		return "", err
	}
	tmp := path + ".new-" + hex.EncodeToString(r)
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, mode)
	if err != nil {
		return "", err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(tmp) // the error to tell is the first
		return "", err
	}
	return tmp, nil
}

// readJSON reads a file into v. A missing file leaves v as it is.
func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s cannot be read: it is not the JSON expected", path)
	}
	return nil
}

func configPath() string  { return filepath.Join(pluginDir, "config.json") }
func optionsPath() string { return filepath.Join(pluginDir, "options.json") }

type config struct {
	Settings []Entry `json:"settings"`
}

func loadEntries() ([]Entry, error) {
	var c config
	err := readJSON(configPath(), &c)
	return c.Settings, err
}

func defaults() Options {
	return Options{Enabled: true, Interval: 10, Source: "web", V4: []string{"ipify", "icanhazip"}, V6: []string{"ipify", "icanhazip"}}
}

func loadOptions() (Options, error) {
	o := defaults()
	err := readJSON(optionsPath(), &o)
	return o, err
}

var services = []string{"ipify", "icanhazip", "ident", "nnev", "wtfismyip", "seeip", "ipleak"}

func (o Options) valid() error {
	if o.Interval < 1 || o.Interval > 1440 {
		return errors.New("the interval is between 1 and 1440 minutes")
	}
	if o.Source != "web" && o.Source != "dns" {
		return errors.New("the address is found through web services or through DNS")
	}
	for _, list := range [][]string{o.V4, o.V6} {
		if len(list) == 0 {
			return errors.New("choose at least one address service for IPv4 and one for IPv6")
		}
		for _, s := range list {
			if slices.Contains(services, s) {
				continue
			}
			custom, ok := strings.CutPrefix(s, "url:")
			u, err := url.Parse(custom)
			if !ok || err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || strings.ContainsAny(custom, ", \t\n") {
				return errors.New("an address service of your own is written url:https://...")
			}
		}
	}
	return nil
}

func providerByID(id string) (Provider, bool) {
	for _, p := range providers() {
		if p.ID == id {
			return p, true
		}
	}
	return Provider{}, false
}

func str(e Entry, k string) string {
	s, _ := e[k].(string)
	return s
}

// names are the full names of an entry. Older files give the part before the zone apart.
func names(e Entry) []string {
	domain := str(e, "domain")
	owners := str(e, "owner")
	if owners == "" {
		owners = str(e, "host")
	}
	out := []string{}
	if owners == "" {
		for _, d := range strings.Split(domain, ",") {
			if d = strings.TrimSpace(d); d != "" {
				out = append(out, d)
			}
		}
		return out
	}
	for _, o := range strings.Split(owners, ",") {
		if o = strings.TrimSpace(o); o == "@" {
			out = append(out, domain)
		} else {
			out = append(out, o+"."+domain)
		}
	}
	return out
}

func family(e Entry) string {
	if v := str(e, "ip_version"); v != "" {
		return v
	}
	return "ipv4 or ipv6"
}

func hashOf(e Entry) string {
	b, err := json.Marshal(e) // keys are sorted
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// public says whether a key of an entry may be shown. Anything the table does not
// name as otherwise is treated as a secret.
func public(e Entry, key string) bool {
	switch key {
	case "provider", "domain", "host", "owner", "ip_version", "ipv6_suffix":
		return true
	}
	p, _ := providerByID(str(e, "provider"))
	for _, f := range p.Fields {
		if f.Key == key {
			return f.Type != "secret" && f.Type != "json"
		}
	}
	return false
}

// endingShown names the fields that hold an API token or API key: of those alone the
// page may show the end, to tell one from another. A password, a secret or an update
// address is only ever "set".
var endingShown = map[string]bool{"token": true, "personal_access_token": true, "api_key": true, "apikey": true, "key": true, "access_key": true}

// view is what the page gets: of a secret only that it is set, and the last four
// characters of an API token of 20 characters or more.
func view(entries []Entry) []shown {
	out := []shown{}
	for _, e := range entries {
		s := shown{Values: map[string]any{}, Secrets: map[string]string{}}
		for k, v := range e {
			switch {
			case k == "host" || k == "owner":
			case public(e, k):
				s.Values[k] = v
			case v != nil && v != "":
				tail := ""
				if t, ok := v.(string); ok && endingShown[k] && len(t) >= 20 {
					tail = t[len(t)-4:]
				}
				s.Secrets[k] = tail
			}
		}
		s.Values["domain"] = strings.Join(names(e), ",")
		out = append(out, s)
	}
	return out
}

var hostName = regexp.MustCompile(`^(\*\.)?([A-Za-z0-9_]([A-Za-z0-9_-]{0,61}[A-Za-z0-9_])?\.)+[A-Za-z0-9-]{2,63}$`)

// revision names what is stored. The page sends back the one it read, so that a
// save made from an older list cannot give one entry's secrets to another.
func revision() string {
	sum := sha256.New()
	for _, path := range []string{configPath(), optionsPath()} {
		b, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "unreadable"
		}
		fmt.Fprintf(sum, "%d:", len(b))
		sum.Write(b)
	}
	return hex.EncodeToString(sum.Sum(nil)[:8])
}

const changedMeanwhile = "what is stored has changed since this page read it: press Discard changes to read it anew, then make your change again"

type handed struct {
	Rev     string  `json:"rev"`
	Options Options `json:"options"`
	Entries []struct {
		Orig   *int  `json:"orig"`
		Values Entry `json:"values"`
	} `json:"entries"`
	Import string `json:"import"`
}

var handedDir = regexp.MustCompile(`^handed-[0-9]+$`)

const (
	handedFile = "settings.json"
	abandoned  = 10 * time.Minute // no save takes as long
)

// clearHanded removes hand-over folders a save left behind, with what is in them.
func clearHanded() {
	list, err := os.ReadDir(runDir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			fmt.Fprintln(os.Stderr, err)
		}
		return
	}
	for _, e := range list {
		info, err := e.Info()
		if err != nil || !handedDir.MatchString(e.Name()) || time.Since(info.ModTime()) < abandoned {
			continue
		}
		if err := os.RemoveAll(filepath.Join(runDir, e.Name())); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}
}

// prepare names the file the page hands its settings over in, so that no secret
// ever stands on a command line. The file is not made: MOS's createfile, which the
// page writes it with, refuses one that exists. It writes with the default mode and
// narrows that after, so the file's folder is new, random and for root alone. Each
// save has its own, so that two admins saving at once do not take each other's.
func prepare() (string, error) {
	if err := os.MkdirAll(runDir, 0o711); err != nil {
		return "", err
	}
	if err := os.Chmod(runDir, 0o711); err != nil {
		return "", err
	}
	clearHanded()
	dir, err := os.MkdirTemp(runDir, "handed-") // mode 0700
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, handedFile), nil
}

func apply(path string) error {
	dir := filepath.Dir(path)
	if filepath.Dir(dir) != filepath.Clean(runDir) || !handedDir.MatchString(filepath.Base(dir)) || filepath.Base(path) != handedFile {
		return errors.New("not a file prepare named")
	}
	b, err := os.ReadFile(path)
	// Whatever follows, nothing of it stays.
	if rerr := os.RemoveAll(dir); rerr != nil {
		return rerr
	}
	if err != nil {
		return errors.New("the settings did not arrive")
	}
	var h handed
	if err := json.Unmarshal(b, &h); err != nil {
		return errors.New("the settings did not arrive whole")
	}
	if err := h.Options.valid(); err != nil {
		return err
	}
	l, err := waitLock("apply.lock")
	if err != nil {
		return err
	}
	defer l.Close()
	var data []byte
	if h.Import != "" {
		var c config
		if err := json.Unmarshal([]byte(h.Import), &c); err != nil || len(c.Settings) == 0 {
			return errors.New(`this is not a config.json of ddns-updater: it has no list "settings"`)
		}
		for i, e := range c.Settings {
			if str(e, "provider") == "" || str(e, "domain") == "" {
				return fmt.Errorf("entry %d of the file lacks its provider or domain", i+1)
			}
		}
		data = []byte(h.Import)
	} else {
		if h.Rev != revision() {
			return errors.New(changedMeanwhile)
		}
		old, err := loadEntries()
		if err != nil {
			return err
		}
		c := config{Settings: []Entry{}}
		for _, in := range h.Entries {
			var before Entry
			if in.Orig != nil && *in.Orig >= 0 && *in.Orig < len(old) {
				before = old[*in.Orig]
			}
			e, err := merge(before, in.Values)
			if err != nil {
				return err
			}
			c.Settings = append(c.Settings, e)
		}
		if data, err = json.MarshalIndent(c, "", "  "); err != nil {
			return err
		}
	}
	options, err := json.MarshalIndent(h.Options, "", "  ")
	if err != nil {
		return err
	}
	if err := keepBoth(data, options); err != nil {
		return fmt.Errorf("saving: %w", err)
	}
	return nil
}

// keepBoth replaces the entries and the options together or not at all. Both are
// written in full before either takes its place.
func keepBoth(data, options []byte) error {
	a, err := stage(configPath(), data, 0o600)
	if err != nil {
		return err
	}
	defer os.Remove(a) // gone already after the rename
	b, err := stage(optionsPath(), options, 0o600)
	if err != nil {
		return err
	}
	defer os.Remove(b)
	before, unread := os.ReadFile(configPath())
	if unread != nil && !errors.Is(unread, fs.ErrNotExist) {
		return unread
	}
	if err := os.Rename(a, configPath()); err != nil {
		return err
	}
	if err := os.Rename(b, optionsPath()); err != nil {
		if unread != nil {
			return errors.Join(err, os.Remove(configPath()))
		}
		return errors.Join(err, writeFile(configPath(), before, 0o600))
	}
	return nil
}

// merge puts what the page sent over the entry it came from. An empty secret keeps
// the stored one, unless the provider changed; keys the page does not know stay.
func merge(before, in Entry) (Entry, error) {
	p, ok := providerByID(str(in, "provider"))
	if !ok {
		// An imported entry of a provider the table does not know is kept as it was.
		if before != nil && str(before, "provider") == str(in, "provider") {
			return before, nil
		}
		return nil, errors.New("choose a provider")
	}
	e := Entry{}
	if before != nil && str(before, "provider") == p.ID {
		for k, v := range before {
			if k != "host" && k != "owner" {
				e[k] = v
			}
		}
		e["domain"] = strings.Join(names(before), ",")
	}
	e["provider"] = p.ID
	fields := append([]Field{{Key: "domain", Type: "text", Label: "Name", Required: true}, {Key: "ip_version", Type: "text"}, {Key: "ipv6_suffix", Type: "text"}}, p.Fields...)
	for _, f := range fields {
		v, sent := in[f.Key]
		// A space at an end is a slip in a name or a token; in a password it may be meant.
		if t, ok := v.(string); ok && f.Key != "password" {
			v = strings.TrimSpace(t)
		}
		empty := !sent || v == nil || v == ""
		switch {
		case empty && (f.Type == "secret" || f.Type == "json"):
		case empty:
			delete(e, f.Key)
		case f.Type == "json":
			t, _ := v.(string)
			var obj map[string]any
			if err := json.Unmarshal([]byte(t), &obj); err != nil {
				return nil, fmt.Errorf("%s: this is not a JSON object", f.Label)
			}
			e[f.Key] = obj
		default:
			e[f.Key] = v
		}
	}
	for _, f := range p.Fields {
		// Cloudflare also knows two older ways to sign in, which an imported file keeps.
		if f.Required && e[f.Key] == nil && !(p.ID == "cloudflare" && f.Key == "token" && (e["key"] != nil || e["user_service_key"] != nil)) {
			return nil, fmt.Errorf("%s: %s is needed", p.Name, f.Label)
		}
	}
	list := names(e)
	if len(list) == 0 {
		return nil, errors.New("give the full name to keep, ex. home.example.org")
	}
	for _, n := range list {
		if !hostName.MatchString(n) {
			return nil, fmt.Errorf("%q is not a full name such as home.example.org", n)
		}
	}
	var err error
	switch p.ID {
	case "cloudns":
		err = takeCloudns(e)
	case "custom":
		err = takePasted(e)
	}
	if err != nil {
		return nil, err
	}
	return e, nil
}
