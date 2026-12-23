// Package tlsreload serves a TLS certificate and key from files that are
// replaced while the server runs (cert-manager, the OpenShift service CA,
// a renewal timer). The files are checked at most every checkInterval,
// during a handshake; a changed pair is loaded, and a pair that cannot be
// loaded leaves the previous one in place.
package tlsreload

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// checkInterval is how often the files are looked at.
	checkInterval = 30 * time.Second
	// expiryWarning is how long before its end a certificate is reported,
	// at most once per warnEvery.
	expiryWarning = 7 * 24 * time.Hour
	warnEvery     = 24 * time.Hour
)

// Reloader holds the current certificate; use GetCertificate as
// tls.Config.GetCertificate.
type Reloader struct {
	certPath, keyPath string
	now               func() time.Time
	logf              func(format string, args ...any)

	cert    atomic.Pointer[tls.Certificate]
	checked atomic.Int64 // unix nanoseconds of the last check

	mu       sync.Mutex // one check at a time; guards the fields below
	stamp    stamp
	problem  string    // the last load problem logged, so each is logged once
	notAfter time.Time // of the current certificate
	warned   time.Time
}

// stamp identifies the files' current versions: the file each path
// resolves to (a Secret volume swaps its ..data symlink), its size and
// modification time.
type stamp [2]struct {
	path  string
	size  int64
	mtime time.Time
}

// New loads the pair: an error here is a configuration error, reported
// before the server starts.
func New(certPath, keyPath string) (*Reloader, error) {
	return newReloader(certPath, keyPath, time.Now, log.Printf)
}

func newReloader(certPath, keyPath string, now func() time.Time, logf func(string, ...any)) (*Reloader, error) {
	r := &Reloader{certPath: certPath, keyPath: keyPath, now: now, logf: logf}
	st, err := r.stat()
	if err != nil {
		return nil, err
	}
	cert, leaf, err := load(certPath, keyPath)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stamp = st
	r.use(cert, leaf)
	r.checked.Store(now().UnixNano())
	return r, nil
}

// GetCertificate returns the current certificate, after checking the files
// when the last check is checkInterval old. Handshakes never wait for a
// check in progress.
func (r *Reloader) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	if now := r.now(); now.UnixNano()-r.checked.Load() >= int64(checkInterval) && r.mu.TryLock() {
		if now.UnixNano()-r.checked.Load() >= int64(checkInterval) {
			r.checked.Store(now.UnixNano())
			r.check(now)
		}
		r.mu.Unlock()
	}
	return r.cert.Load(), nil
}

// check loads the files when they changed. Called with r.mu held.
func (r *Reloader) check(now time.Time) {
	st, err := r.stat()
	if err == nil && st == r.stamp {
		r.warnExpiry(now)
		return
	}
	if err == nil {
		r.stamp = st // a pair that fails to load is retried when it changes again
		var cert *tls.Certificate
		var leaf *x509.Certificate
		if cert, leaf, err = load(r.certPath, r.keyPath); err == nil {
			if now.After(leaf.NotAfter) && now.Before(r.notAfter) {
				err = fmt.Errorf("the new certificate has expired (%s)", leaf.NotAfter.UTC().Format(time.RFC3339))
			} else {
				r.problem = ""
				r.use(cert, leaf)
				return
			}
		}
	}
	if msg := err.Error(); msg != r.problem {
		r.problem = msg
		r.logf("[tls] %v; keeping the previous certificate", err)
	}
	r.warnExpiry(now)
}

// use makes cert the current certificate. Called with r.mu held.
func (r *Reloader) use(cert *tls.Certificate, leaf *x509.Certificate) {
	first := r.cert.Load() == nil
	r.cert.Store(cert)
	r.notAfter, r.warned = leaf.NotAfter, time.Time{}
	if !first {
		r.logf("[tls] reloaded the certificate from %s (valid until %s)", r.certPath, leaf.NotAfter.UTC().Format(time.RFC3339))
	}
	r.warnExpiry(r.now())
}

// warnExpiry reports a certificate that ends within expiryWarning, at
// most once per warnEvery. Called with r.mu held.
func (r *Reloader) warnExpiry(now time.Time) {
	left := r.notAfter.Sub(now)
	if left >= expiryWarning || (!r.warned.IsZero() && now.Sub(r.warned) < warnEvery) {
		return
	}
	r.warned = now
	when := r.notAfter.UTC().Format(time.RFC3339)
	if left <= 0 {
		r.logf("[tls] WARNING: the certificate %s expired at %s; replace it", r.certPath, when)
		return
	}
	r.logf("[tls] WARNING: the certificate %s expires at %s; renew it", r.certPath, when)
}

func (r *Reloader) stat() (stamp, error) {
	var st stamp
	for i, path := range []string{r.certPath, r.keyPath} {
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			return st, err
		}
		info, err := os.Stat(resolved)
		if err != nil {
			return st, err
		}
		st[i].path, st[i].size, st[i].mtime = resolved, info.Size(), info.ModTime()
	}
	return st, nil
}

func load(certPath, keyPath string) (*tls.Certificate, *x509.Certificate, error) {
	cert, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return nil, nil, err
	}
	leaf := cert.Leaf
	if leaf == nil {
		if leaf, err = x509.ParseCertificate(cert.Certificate[0]); err != nil {
			return nil, nil, err
		}
	}
	return &cert, leaf, nil
}
