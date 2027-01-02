//go:build e2e

// The released ddns-updater, unchanged, against a stand-in for a dyndns service and
// for the service that tells the public address. No network: the names lead to 127.0.0.1.

package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type standIn struct {
	mu    sync.Mutex
	asked []string // every update request: hostname myip password
}

func (s *standIn) updates() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string{}, s.asked...)
}

func (s *standIn) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/ip" {
		_, _ = w.Write([]byte("8.8.8.8\n"))
		return
	}
	if r.Host == "ipv4.cloudns.net" {
		// As ClouDNS answers: OK, or "Invalid request." to a key it does not know.
		s.mu.Lock()
		s.asked = append(s.asked, r.URL.Path+" "+r.URL.Query().Encode())
		s.mu.Unlock()
		if r.URL.Query().Get("q") != "right+key/42=" {
			_, _ = w.Write([]byte("Invalid request."))
			return
		}
		_, _ = w.Write([]byte("OK"))
		return
	}
	user, password, _ := r.BasicAuth()
	s.mu.Lock()
	s.asked = append(s.asked, r.URL.Query().Get("hostname")+" "+r.URL.Query().Get("myip")+" "+user+":"+password)
	s.mu.Unlock()
	if password != "right-password-42" {
		_, _ = w.Write([]byte("badauth"))
		return
	}
	_, _ = w.Write([]byte("good " + r.URL.Query().Get("myip")))
}

// serve starts the stand-in on port 443 and returns the file with its authority.
func serve(t *testing.T, s *standIn, dir string) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "stand-in"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames: []string{"members.dyndns.org", "ipv4.cloudns.net", "stand.test"}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ca := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		t.Fatal(err)
	}
	l, err := tls.Listen("tcp", "127.0.0.1:443", &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}})
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: s, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	return ca
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if ok() {
			return
		}
	}
	b, _ := os.ReadFile(filepath.Join(runDir, "updater.log"))
	t.Fatalf("waited in vain for %s; log:\n%s", what, b)
}

func TestE2E(t *testing.T) {
	dir, err := os.MkdirTemp("", "ddns")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	pluginDir, runDir, socket, program = dir+"/stick", dir+"/run", dir+"/notify.sock", os.Getenv("DDNS_BIN")

	var mu sync.Mutex
	messages := []string{}
	n, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := n.Accept()
			if err != nil {
				return
			}
			var m map[string]string
			if json.NewDecoder(c).Decode(&m) == nil {
				mu.Lock()
				messages = append(messages, m["message"])
				mu.Unlock()
			}
			_ = c.Close()
		}
	}()
	told := func() []string { mu.Lock(); defer mu.Unlock(); return append([]string{}, messages...) }

	s := &standIn{}
	extraEnv = []string{"SSL_CERT_FILE=" + serve(t, s, dir)}

	options := `"options":{"enabled":true,"interval":1,"source":"web","v4":["url:https://stand.test/ip"],"v6":["ipify"]}`
	entry := func(orig, password string) string {
		return `{` + options + `,"entries":[{"orig":` + orig + `,"values":{"provider":"dyn","domain":"home.stand.test","ip_version":"ipv4","username":"me","password":"` + password + `"}}]}`
	}
	if err := save(t, entry("null", "wrong-password-13")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// A wrong password: one request, then the entry is out and the program gone.
	done := make(chan error, 1)
	go func() { done <- supervise(ctx) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(30 * time.Second):
		b, _ := os.ReadFile(filepath.Join(runDir, "updater.log"))
		t.Fatalf("still running after a refusal; asked %q; log:\n%s", s.updates(), b)
	}
	if got := s.updates(); len(got) != 1 || got[0] != "home.stand.test 8.8.8.8 me:wrong-password-13" {
		t.Fatalf("asked: %q", got)
	}
	if got := told(); len(got) != 1 || !strings.Contains(got[0], "home.stand.test") {
		t.Fatalf("told: %q", got)
	}
	st := status(ctx)
	if len(st.Entries) != 1 || !st.Entries[0].Names[0].Stopped || !strings.Contains(st.Entries[0].Names[0].Words, "password") {
		t.Fatalf("status: %+v", st.Entries)
	}
	noSecret(t, st, "wrong-password-13")

	// The password is mended: it runs, sends once, and says that it works again.
	if err := save(t, entry("0", "right-password-42")); err != nil {
		t.Fatal(err)
	}
	ctx2, stop := context.WithCancel(ctx)
	go func() { done <- supervise(ctx2) }()
	stick := filepath.Join(pluginDir, "updates.json")
	until(t, "the address on the stick", func() bool {
		b, err := os.ReadFile(stick)
		return err == nil && strings.Contains(string(b), "8.8.8.8")
	})
	until(t, "the message that it works again", func() bool { return len(told()) == 2 })
	if !strings.Contains(told()[1], "again") {
		t.Fatalf("told: %q", told())
	}
	pid := updaterPid()
	var info syscall.Stat_t
	if err := syscall.Stat("/proc/"+pid, &info); err != nil || info.Uid != 64531 || info.Gid != 64531 {
		t.Fatalf("the program %q runs as %d:%d %v", pid, info.Uid, info.Gid, err)
	}
	// The program's user can write its data folder and nothing above it.
	prog := programDir()
	for command, may := range map[string]bool{
		"test -r " + prog + "/config.json":               true,
		"cd " + prog + "/data-* && touch mine":           true,
		"echo x > " + prog + "/config.json":              false,
		"mv " + prog + "/config.json " + prog + "/gone":  false,
		"touch " + prog + "/mine":                        false,
		"mv " + prog + "/data-* " + prog + "/moved":      false,
		"mv " + prog + " " + runDir + "/moved":           false,
		"ls " + runDir:                                   false,
		"cat " + filepath.Join(pluginDir, "config.json"): false,
		"cat " + filepath.Join(runDir, "updater.log"):    false,
	} {
		cmd := exec.Command("sh", "-c", command)
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 64531, Gid: 64531, Groups: []uint32{}}}
		if out, err := cmd.CombinedOutput(); (err == nil) != may {
			t.Errorf("as the program's user, %q: %v %s", command, err, out)
		}
	}
	for _, port := range []string{"8000", "9999"} {
		if c, err := net.DialTimeout("tcp", "127.0.0.1:"+port, time.Second); err == nil {
			_ = c.Close()
			t.Fatalf("something listens on %s", port)
		}
	}
	st = status(ctx)
	name := st.Entries[0].Names[0]
	if name.Sent != "8.8.8.8" || name.Success.IsZero() || name.Stopped || name.Words != "" {
		t.Fatalf("status: %+v", name)
	}
	noSecret(t, st, "right-password-42")
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("/proc/" + pid); err == nil {
		t.Fatal("the program outlived its supervisor")
	}
	if err := removeAll(); err != nil {
		t.Fatal(err)
	}
	left, _ := os.ReadDir(pluginDir)
	if len(left) != 0 {
		t.Fatalf("left on the stick: %v", left)
	}
}

// noSecret looks through what the page gets and what is logged.
func noSecret(t *testing.T, st Status, secret string) {
	t.Helper()
	b, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	log, err := os.ReadFile(filepath.Join(runDir, "updater.log"))
	if err != nil || len(log) == 0 {
		t.Fatal("no log", err)
	}
	for _, where := range [][]byte{b, log} {
		if strings.Contains(string(where), secret) {
			t.Fatalf("the secret is in %s", where)
		}
	}
}

// ClouDNS through the program's provider for any update address.
func TestE2ECloudns(t *testing.T) {
	dir, err := os.MkdirTemp("", "ddns")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	pluginDir, runDir, socket, program = dir+"/stick", dir+"/run", dir+"/notify.sock", os.Getenv("DDNS_BIN")
	s := &standIn{}
	extraEnv = []string{"SSL_CERT_FILE=" + serve(t, s, dir)}
	entry := func(orig, key string) string {
		return `{"options":{"enabled":true,"interval":1,"source":"web","v4":["url:https://stand.test/ip"],"v6":["ipify"]},"entries":[{"orig":` + orig +
			`,"values":{"provider":"cloudns","domain":"home.stand.test","ip_version":"ipv4","notify":true,"url":"https://ipv4.cloudns.net/api/dynamicURL/?q=` + key + `"}}]}`
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	done := make(chan error, 1)

	// A key that ClouDNS does not know: asked once, then the entry is out.
	if err := save(t, entry("null", "wrong-key-13")); err != nil {
		t.Fatal(err)
	}
	go func() { done <- supervise(ctx) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(30 * time.Second):
		t.Fatalf("still running after a refusal; asked %q", s.updates())
	}
	st := status(ctx)
	if len(s.updates()) != 1 || !st.Entries[0].Names[0].Stopped || !strings.Contains(st.Entries[0].Names[0].Words, "update address") {
		t.Fatalf("asked %q, status %+v", s.updates(), st.Entries)
	}
	noSecret(t, st, "wrong-key-13")

	if err := save(t, entry("0", "right%2Bkey%2F42%3D")); err != nil {
		t.Fatal(err)
	}
	ctx2, stop := context.WithCancel(ctx)
	defer stop()
	go func() { done <- supervise(ctx2) }()
	until(t, "the address in the status", func() bool { return status(ctx).Entries[0].Names[0].Sent == "8.8.8.8" })
	if got := s.updates(); len(got) != 2 || got[1] != "/api/dynamicURL/ ip=8.8.8.8&notify=1&q=right%2Bkey%2F42%3D" {
		t.Fatalf("asked: %q", got)
	}
	noSecret(t, status(ctx), "right")
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
