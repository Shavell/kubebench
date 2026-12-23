package tlsreload

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var start = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

// pair is a self-signed certificate and its key, PEM encoded.
type pair struct {
	cert, key []byte
	serial    int64
}

func newPair(t *testing.T, serial int64, notAfter time.Time) pair {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(serial),
		Subject:      pkix.Name{CommonName: "kubebench.test"},
		DNSNames:     []string{"kubebench.test"},
		NotBefore:    start.Add(-time.Hour),
		NotAfter:     notAfter,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return pair{
		cert:   pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		key:    pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}),
		serial: serial,
	}
}

func write(t *testing.T, path string, data []byte, mtime time.Time) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

// fixture is a Reloader on a fake clock that records its log lines.
type fixture struct {
	*Reloader
	clock atomic.Int64
	mu    sync.Mutex
	logs  []string
}

func (f *fixture) now() time.Time  { return time.Unix(0, f.clock.Load()).UTC() }
func (f *fixture) set(t time.Time) { f.clock.Store(t.UnixNano()) }

func open(t *testing.T, certPath, keyPath string) *fixture {
	t.Helper()
	f := &fixture{}
	f.set(start)
	r, err := newReloader(certPath, keyPath, f.now, func(format string, args ...any) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.logs = append(f.logs, fmt.Sprintf(format, args...))
	})
	if err != nil {
		t.Fatal(err)
	}
	f.Reloader = r
	return f
}

// serial is the serial number of the certificate a handshake gets now.
func (f *fixture) serial(t *testing.T) int64 {
	t.Helper()
	cert, err := f.GetCertificate(&tls.ClientHelloInfo{ServerName: "kubebench.test"})
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	return leaf.SerialNumber.Int64()
}

func (f *fixture) logged(substr string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, line := range f.logs {
		if strings.Contains(line, substr) {
			n++
		}
	}
	return n
}

func TestStartFailsOnAnUnreadablePair(t *testing.T) {
	dir := t.TempDir()
	if _, err := New(filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")); err == nil {
		t.Fatal("New loaded missing files")
	}
	a, b := newPair(t, 1, start.AddDate(1, 0, 0)), newPair(t, 2, start.AddDate(1, 0, 0))
	write(t, filepath.Join(dir, "tls.crt"), a.cert, start)
	write(t, filepath.Join(dir, "tls.key"), b.key, start)
	if _, err := New(filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")); err == nil {
		t.Fatal("New loaded a certificate with another certificate's key")
	}
}

// A rewritten pair is served after the next check, not before.
func TestReloadsAChangedPair(t *testing.T) {
	dir := t.TempDir()
	certPath, keyPath := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	a, b := newPair(t, 1, start.AddDate(1, 0, 0)), newPair(t, 2, start.AddDate(1, 0, 0))
	write(t, certPath, a.cert, start)
	write(t, keyPath, a.key, start)
	f := open(t, certPath, keyPath)
	if got := f.serial(t); got != 1 {
		t.Fatalf("serial = %d, want 1", got)
	}

	write(t, certPath, b.cert, start.Add(time.Minute))
	write(t, keyPath, b.key, start.Add(time.Minute))
	f.set(start.Add(10 * time.Second))
	if got := f.serial(t); got != 1 {
		t.Fatalf("checked before the interval: serial = %d", got)
	}
	f.set(start.Add(checkInterval + time.Second))
	if got := f.serial(t); got != 2 {
		t.Fatalf("after the interval: serial = %d, want 2", got)
	}
	if f.logged("reloaded") != 1 {
		t.Fatalf("logs = %q", f.logs)
	}
	// Unchanged files are not loaded again.
	f.set(f.now().Add(2 * checkInterval))
	f.serial(t)
	if f.logged("reloaded") != 1 {
		t.Fatalf("logs = %q", f.logs)
	}
}

// Kubernetes updates a mounted Secret by pointing the ..data symlink at a
// new directory; the files may keep their size and even their mtime.
func TestFollowsASecretVolumeSymlinkSwap(t *testing.T) {
	dir := t.TempDir()
	a, b := newPair(t, 1, start.AddDate(1, 0, 0)), newPair(t, 2, start.AddDate(1, 0, 0))
	for name, p := range map[string]pair{"..2026_12_01_a": a, "..2026_12_01_b": b} {
		if err := os.Mkdir(filepath.Join(dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(dir, name, "tls.crt"), p.cert, start)
		write(t, filepath.Join(dir, name, "tls.key"), p.key, start)
	}
	if err := os.Symlink("..2026_12_01_a", filepath.Join(dir, "..data")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"tls.crt", "tls.key"} {
		if err := os.Symlink(filepath.Join("..data", name), filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	f := open(t, filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key"))
	if got := f.serial(t); got != 1 {
		t.Fatalf("serial = %d, want 1", got)
	}

	// The kubelet's atomic swap: a new symlink renamed over ..data.
	if err := os.Symlink("..2026_12_01_b", filepath.Join(dir, "..data_tmp")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "..data_tmp"), filepath.Join(dir, "..data")); err != nil {
		t.Fatal(err)
	}
	f.set(start.Add(checkInterval + time.Second))
	if got := f.serial(t); got != 2 {
		t.Fatalf("after the swap: serial = %d, want 2", got)
	}
}

// A pair caught half-written (new certificate, old key) keeps the
// previous pair, logs once, and loads once the key follows.
func TestKeepsThePreviousPairWhileTheFilesDoNotMatch(t *testing.T) {
	dir := t.TempDir()
	certPath, keyPath := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	a, b := newPair(t, 1, start.AddDate(1, 0, 0)), newPair(t, 2, start.AddDate(1, 0, 0))
	write(t, certPath, a.cert, start)
	write(t, keyPath, a.key, start)
	f := open(t, certPath, keyPath)

	write(t, certPath, b.cert, start.Add(time.Minute))
	for i := 1; i <= 3; i++ {
		f.set(start.Add(time.Duration(i) * (checkInterval + time.Second)))
		if got := f.serial(t); got != 1 {
			t.Fatalf("mismatched pair: serial = %d, want 1", got)
		}
	}
	if n := f.logged("keeping the previous certificate"); n != 1 {
		t.Fatalf("logged %d times: %q", n, f.logs)
	}

	write(t, keyPath, b.key, start.Add(2*time.Minute))
	f.set(f.now().Add(checkInterval + time.Second))
	if got := f.serial(t); got != 2 {
		t.Fatalf("matching pair: serial = %d, want 2", got)
	}
}

// Removed files keep the previous pair too.
func TestKeepsThePreviousPairWhenTheFilesAreGone(t *testing.T) {
	dir := t.TempDir()
	certPath, keyPath := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	a := newPair(t, 1, start.AddDate(1, 0, 0))
	write(t, certPath, a.cert, start)
	write(t, keyPath, a.key, start)
	f := open(t, certPath, keyPath)
	if err := os.Remove(certPath); err != nil {
		t.Fatal(err)
	}
	f.set(start.Add(checkInterval + time.Second))
	if got := f.serial(t); got != 1 {
		t.Fatalf("serial = %d, want 1", got)
	}
	if f.logged("keeping the previous certificate") != 1 {
		t.Fatalf("logs = %q", f.logs)
	}
}

// An expired replacement is refused while the current certificate is
// still valid; a certificate close to its end is reported, at most daily.
func TestExpiry(t *testing.T) {
	dir := t.TempDir()
	certPath, keyPath := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	soon := newPair(t, 1, start.Add(5*24*time.Hour))
	write(t, certPath, soon.cert, start)
	write(t, keyPath, soon.key, start)
	f := open(t, certPath, keyPath)
	if f.logged("expires") != 1 {
		t.Fatalf("no warning at start: %q", f.logs)
	}
	f.set(start.Add(checkInterval + time.Second))
	f.serial(t)
	if f.logged("expires") != 1 {
		t.Fatalf("warned again within a day: %q", f.logs)
	}
	f.set(start.Add(25 * time.Hour))
	f.serial(t)
	if f.logged("expires") != 2 {
		t.Fatalf("no daily warning: %q", f.logs)
	}

	expired := newPair(t, 2, start.Add(-time.Minute))
	write(t, certPath, expired.cert, start.Add(time.Minute))
	write(t, keyPath, expired.key, start.Add(time.Minute))
	f.set(f.now().Add(checkInterval + time.Second))
	if got := f.serial(t); got != 1 {
		t.Fatalf("expired replacement served: serial = %d", got)
	}
	if f.logged("has expired") != 1 {
		t.Fatalf("logs = %q", f.logs)
	}

	// At startup an expired certificate still starts the server, with a warning.
	g := open(t, certPath, keyPath)
	if got := g.serial(t); got != 2 || g.logged("expired") != 1 {
		t.Fatalf("serial = %d, logs = %q", got, g.logs)
	}
}

// Handshakes on many goroutines see a pair at every moment.
func TestConcurrentHandshakes(t *testing.T) {
	dir := t.TempDir()
	certPath, keyPath := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	a := newPair(t, 1, start.AddDate(1, 0, 0))
	write(t, certPath, a.cert, start)
	write(t, keyPath, a.key, start)
	r, err := New(certPath, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for range 100 {
				if cert, err := r.GetCertificate(&tls.ClientHelloInfo{}); err != nil || cert == nil {
					t.Error("no certificate")
					return
				}
			}
		})
	}
	wg.Wait()
}

// Over a real listener: a renewed pair reaches new connections.
func TestServesTheRenewedCertificate(t *testing.T) {
	dir := t.TempDir()
	certPath, keyPath := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	a, b := newPair(t, 1, start.AddDate(1, 0, 0)), newPair(t, 2, start.AddDate(1, 0, 0))
	write(t, certPath, a.cert, start)
	write(t, keyPath, a.key, start)
	f := open(t, certPath, keyPath)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{GetCertificate: f.GetCertificate, MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.(*tls.Conn).Handshake()
			conn.Close()
		}
	}()
	served := func() int64 {
		conn, err := tls.Dial("tcp", ln.Addr().String(), &tls.Config{InsecureSkipVerify: true}) //nolint:gosec // reads the served certificate only
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		return conn.ConnectionState().PeerCertificates[0].SerialNumber.Int64()
	}
	if got := served(); got != 1 {
		t.Fatalf("served %d, want 1", got)
	}
	write(t, certPath, b.cert, start.Add(time.Minute))
	write(t, keyPath, b.key, start.Add(time.Minute))
	f.set(start.Add(checkInterval))
	if got := served(); got != 2 {
		t.Fatalf("served %d after the renewal, want 2", got)
	}
}
