package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// authDB is one account, read from the same file format the Python version
// writes:  user$pbkdf2-sha256$<iter>$<salt_hex>$<hash_hex>
type authDB struct {
	user string
	iter int
	salt []byte
	hash []byte
}

func loadAuth(path string) (*authDB, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	line := strings.TrimSpace(strings.SplitN(string(raw), "\n", 2)[0])
	parts := strings.Split(line, "$")
	if len(parts) != 5 || parts[1] != "pbkdf2-sha256" {
		return nil, errors.New("unsupported auth file")
	}
	var iter int
	if _, err := fmt.Sscanf(parts[2], "%d", &iter); err != nil || iter < 1 {
		return nil, errors.New("bad iteration count")
	}
	salt, err := hex.DecodeString(parts[3])
	if err != nil {
		return nil, errors.New("bad salt")
	}
	hash, err := hex.DecodeString(parts[4])
	if err != nil {
		return nil, errors.New("bad hash")
	}
	return &authDB{user: parts[0], iter: iter, salt: salt, hash: hash}, nil
}

// pbkdf2SHA256 is RFC 8018 PBKDF2 with HMAC-SHA256. Twenty-odd lines, no
// dependency, and byte-identical to hashlib.pbkdf2_hmac on the other side.
func pbkdf2SHA256(password, salt []byte, iter, keyLen int) []byte {
	prf := hmac.New(sha256.New, password)
	hLen := prf.Size()
	blocks := (keyLen + hLen - 1) / hLen
	out := make([]byte, 0, blocks*hLen)
	ctr := make([]byte, 4)
	for b := 1; b <= blocks; b++ {
		prf.Reset()
		prf.Write(salt)
		binary.BigEndian.PutUint32(ctr, uint32(b))
		prf.Write(ctr)
		u := prf.Sum(nil)
		t := make([]byte, len(u))
		copy(t, u)
		for n := 1; n < iter; n++ {
			prf.Reset()
			prf.Write(u)
			u = prf.Sum(u[:0])
			for i := range t {
				t[i] ^= u[i]
			}
		}
		out = append(out, t...)
	}
	return out[:keyLen]
}

func (a *authDB) check(user, pass string) bool {
	if subtle.ConstantTimeCompare([]byte(user), []byte(a.user)) != 1 {
		return false
	}
	got := pbkdf2SHA256([]byte(pass), a.salt, a.iter, len(a.hash))
	return hmac.Equal(got, a.hash)
}

// ---------------------------------------------------------------- throttling
type throttle struct {
	mu    sync.Mutex
	fails map[string][]time.Time
}

const (
	failWindow = 300 * time.Second
	failMax    = 10
)

func newThrottle() *throttle { return &throttle{fails: map[string][]time.Time{}} }

func (t *throttle) tooMany(ip string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	keep := t.fails[ip][:0]
	for _, at := range t.fails[ip] {
		if now.Sub(at) < failWindow {
			keep = append(keep, at)
		}
	}
	t.fails[ip] = keep
	return len(keep) >= failMax
}

func (t *throttle) fail(ip string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.fails[ip] = append(t.fails[ip], time.Now())
}

// -------------------------------------------------------------------- paths
func realRoot(root string) string {
	if r, err := filepath.EvalSymlinks(root); err == nil {
		return r
	}
	return filepath.Clean(root)
}

// resolvePath turns a client-supplied relative path into an absolute path that
// is guaranteed to sit inside root. Symlinks are resolved so a link cannot
// point out of the vault.
func resolvePath(root, rel string) (string, error) {
	rootReal := realRoot(root)
	rel = strings.TrimSpace(rel)
	rel = strings.TrimLeft(rel, string(os.PathSeparator)+"/")
	target := filepath.Join(rootReal, filepath.FromSlash(rel))

	if r, err := filepath.EvalSymlinks(target); err == nil {
		target = r
	} else {
		dir := filepath.Dir(target)
		if r, err := filepath.EvalSymlinks(dir); err == nil {
			target = filepath.Join(r, filepath.Base(target))
		} else {
			target = filepath.Clean(target)
		}
	}
	if target != rootReal && !strings.HasPrefix(target, rootReal+string(os.PathSeparator)) {
		return "", errors.New("path escapes the vault")
	}
	return target, nil
}

func relOf(root, abs string) string {
	r, err := filepath.Rel(realRoot(root), abs)
	if err != nil {
		return ""
	}
	if r == "." {
		return ""
	}
	return filepath.ToSlash(r)
}

func tokenOK(s string) bool {
	if len(s) < 16 || len(s) > 64 {
		return false
	}
	for _, c := range s {
		switch {
		case c >= 'a' && c <= 'z':
		case c >= 'A' && c <= 'Z':
		case c >= '0' && c <= '9':
		case c == '-' || c == '_':
		default:
			return false
		}
	}
	return true
}

func randomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return strings.TrimRight(base64.URLEncoding.EncodeToString(b), "=")
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

func human(n int64) string {
	units := []string{"B", "KB", "MB", "GB"}
	f := float64(n)
	for _, u := range units {
		if f < 1024 || u == "GB" {
			if u == "B" {
				return fmt.Sprintf("%d %s", n, u)
			}
			return fmt.Sprintf("%.1f %s", f, u)
		}
		f /= 1024
	}
	return fmt.Sprintf("%d B", n)
}
