package main

import (
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

//go:embed web/app.html
var webFS embed.FS

const (
	maxText    = 8 << 20
	shareMax   = 64 << 20
	folderMaxB = 512 << 20
	folderMaxN = 2000
	shareIters = 260000
)

var binExt = []string{
	".doc", ".docx", ".odt", ".rtf", ".xls", ".xlsx", ".ods", ".ppt", ".pptx",
	".odp", ".pdf", ".zip", ".7z", ".rar", ".tar", ".gz", ".tgz", ".bz2", ".xz",
	".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".ico", ".heic", ".tif",
	".tiff", ".bmp", ".mp3", ".m4a", ".flac", ".wav", ".ogg", ".mp4", ".mov",
	".mkv", ".webm", ".avi", ".iso", ".dmg", ".exe", ".msi", ".pkg", ".deb",
	".rpm", ".epub", ".mobi", ".db", ".sqlite", ".sqlite3",
}

type arkApp struct {
	root      string
	shares    string
	shareBase string
	auth      *authDB
	th        *throttle
	version   string
}

type entry struct {
	Name     string `json:"name"`
	Dir      bool   `json:"dir"`
	Size     int64  `json:"size"`
	Mtime    int64  `json:"mtime"`
	SQL      bool   `json:"sql"`
	Editable bool   `json:"editable"`
}

type shareFile struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

type shareMeta struct {
	Token    string      `json:"token"`
	File     string      `json:"file"`
	Kind     string      `json:"kind"`
	Entries  int         `json:"entries"`
	Files    []shareFile `json:"files"`
	ViewKey  string      `json:"viewkey"`
	Iter     int         `json:"iter"`
	Salt     string      `json:"salt"`
	Hash     string      `json:"hash"`
	Created  int64       `json:"created"`
	Expires  int64       `json:"expires"`
	MaxViews int         `json:"max_views"`
	Views    int         `json:"views"`
	Locked   bool        `json:"locked"`
}

func hasExt(name string, list []string) bool {
	l := strings.ToLower(name)
	for _, e := range list {
		if strings.HasSuffix(l, e) {
			return true
		}
	}
	return false
}

// ------------------------------------------------------------------- helpers
func writeJSON(w http.ResponseWriter, code int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		http.Error(w, "encoding error", 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	w.Write(b)
}

func writeText(w http.ResponseWriter, code int, s string, extra map[string]string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	for k, v := range extra {
		w.Header().Set(k, v)
	}
	w.WriteHeader(code)
	io.WriteString(w, s)
}

func clientIP(r *http.Request) string {
	if v := r.Header.Get("X-Forwarded-For"); v != "" {
		return strings.TrimSpace(strings.Split(v, ",")[0])
	}
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

func (a *arkApp) authed(w http.ResponseWriter, r *http.Request) bool {
	ip := clientIP(r)
	if a.th.tooMany(ip) {
		writeText(w, 429, "too many attempts", map[string]string{"Retry-After": "300"})
		return false
	}
	user, pass, ok := r.BasicAuth()
	if !ok {
		writeText(w, 401, "authentication required",
			map[string]string{"WWW-Authenticate": `Basic realm="nodebox"`})
		return false
	}
	if a.auth.check(user, pass) {
		return true
	}
	a.th.fail(ip)
	writeText(w, 401, "authentication required",
		map[string]string{"WWW-Authenticate": `Basic realm="nodebox"`})
	return false
}

// ------------------------------------------------------------------ dispatch
func (a *arkApp) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/health" {
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	}
	if !a.authed(w, r) {
		return
	}
	var err error
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/":
		page, _ := webFS.ReadFile("web/app.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(page)
		return
	case r.Method == http.MethodGet && r.URL.Path == "/api/list":
		err = a.list(w, r.URL.Query().Get("path"))
	case r.Method == http.MethodGet && r.URL.Path == "/api/text":
		err = a.text(w, r.URL.Query().Get("path"))
	case r.Method == http.MethodGet && r.URL.Path == "/api/file":
		err = a.download(w, r.URL.Query().Get("path"))
	case r.Method == http.MethodGet && r.URL.Path == "/api/shares":
		err = a.listShares(w)
	case r.Method == http.MethodGet && r.URL.Path == "/api/share/funnel":
		st := funnelState(sharePort())
		st.Required = a.shareBase != ""
		writeJSON(w, 200, st)
		return
	case r.Method == http.MethodPost && r.URL.Path == "/api/save":
		err = a.save(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/api/upload":
		err = a.upload(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/api/mkdir":
		err = a.mkdir(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/api/new":
		err = a.newFile(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/api/delete":
		err = a.delete(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/api/share":
		err = a.share(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/api/unshare":
		err = a.unshare(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/api/sql":
		err = a.sql(w, r)
	default:
		writeText(w, 404, "not found", nil)
		return
	}
	if err != nil {
		var code int
		switch {
		case errors.Is(err, os.ErrNotExist):
			code = 404
		case errors.Is(err, os.ErrPermission):
			code = 403
		default:
			code = 400
		}
		if code == 400 && strings.HasPrefix(err.Error(), "internal:") {
			log.Print(err)
			writeText(w, 500, err.Error(), nil)
			return
		}
		writeText(w, code, err.Error(), nil)
	}
}

// ----------------------------------------------------------------- operations
func (a *arkApp) list(w http.ResponseWriter, rel string) error {
	target, err := resolvePath(a.root, rel)
	if err != nil {
		return err
	}
	st, err := os.Stat(target)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return errors.New("not a directory")
	}
	atRoot := target == realRoot(a.root)
	items := []entry{}
	dirents, err := os.ReadDir(target)
	if err != nil {
		return err
	}
	for _, de := range dirents {
		name := de.Name()
		if atRoot && name == "lost+found" {
			continue
		}
		if strings.HasPrefix(name, ".") {
			continue
		}
		info, err := de.Info()
		if err != nil {
			continue
		}
		items = append(items, entry{
			Name:     name,
			Dir:      info.IsDir(),
			Size:     info.Size(),
			Mtime:    info.ModTime().Unix(),
			SQL:      !info.IsDir() && hasExt(name, []string{".db", ".sqlite", ".sqlite3"}),
			Editable: !hasExt(name, binExt),
		})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Dir != items[j].Dir {
			return items[i].Dir
		}
		return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name)
	})
	writeJSON(w, 200, map[string]any{"path": relOf(a.root, target), "entries": items})
	return nil
}

func (a *arkApp) text(w http.ResponseWriter, rel string) error {
	target, err := resolvePath(a.root, rel)
	if err != nil {
		return err
	}
	st, err := os.Stat(target)
	if err != nil {
		return err
	}
	if st.IsDir() {
		return errors.New("not a file")
	}
	if st.Size() > maxText {
		return errors.New("file too large to edit inline")
	}
	raw, err := os.ReadFile(target)
	if err != nil {
		return err
	}
	if !json.Valid(raw) && !isText(raw) {
		writeJSON(w, 200, map[string]any{"path": relOf(a.root, target), "binary": true})
		return nil
	}
	writeJSON(w, 200, map[string]any{"path": relOf(a.root, target), "content": string(raw)})
	return nil
}

func isText(b []byte) bool {
	for _, c := range b {
		if c == 0 {
			return false
		}
	}
	return true
}

func (a *arkApp) download(w http.ResponseWriter, rel string) error {
	target, err := resolvePath(a.root, rel)
	if err != nil {
		return err
	}
	st, err := os.Stat(target)
	if err != nil {
		return err
	}
	if st.IsDir() {
		return errors.New("not a file")
	}
	f, err := os.Open(target)
	if err != nil {
		return err
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(st.Size(), 10))
	w.Header().Set("Content-Disposition",
		fmt.Sprintf(`attachment; filename="%s"`, strings.ReplaceAll(filepath.Base(target), `"`, "")))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(200)
	io.Copy(w, f)
	return nil
}

func decodeBody(r *http.Request, v any) error {
	body := io.LimitReader(r.Body, maxText+1024)
	raw, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	if len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, v)
}

func (a *arkApp) save(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := decodeBody(r, &in); err != nil {
		return err
	}
	target, err := resolvePath(a.root, in.Path)
	if err != nil {
		return err
	}
	if st, err := os.Stat(target); err == nil && st.IsDir() {
		return errors.New("is a directory")
	}
	if len(in.Content) > maxText {
		return errors.New("too large")
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	tmp := target + ".tmp-ark"
	if err := os.WriteFile(tmp, []byte(in.Content), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"ok": true, "path": relOf(a.root, target)})
	return nil
}

func (a *arkApp) upload(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	dir, err := resolvePath(a.root, q.Get("path"))
	if err != nil {
		return err
	}
	st, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return errors.New("not a directory")
	}
	name := filepath.Base(strings.TrimSpace(q.Get("name")))
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\") {
		return errors.New("bad filename")
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxText+1))
	if err != nil {
		return err
	}
	if len(raw) > maxText {
		return errors.New("file too large to upload")
	}
	target := filepath.Join(dir, name)
	tmp := target + ".tmp-ark"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"ok": true, "name": name, "bytes": len(raw)})
	return nil
}

func (a *arkApp) mkdir(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Path string `json:"path"`
		Name string `json:"name"`
	}
	if err := decodeBody(r, &in); err != nil {
		return err
	}
	dir, err := resolvePath(a.root, in.Path)
	if err != nil {
		return err
	}
	name := filepath.Base(strings.TrimSpace(in.Name))
	if name == "" || name == "." || name == ".." || strings.ContainsAny(in.Name, "/\\") {
		return errors.New("bad folder name")
	}
	if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"ok": true})
	return nil
}

func (a *arkApp) newFile(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Path string `json:"path"`
		Name string `json:"name"`
	}
	if err := decodeBody(r, &in); err != nil {
		return err
	}
	dir, err := resolvePath(a.root, in.Path)
	if err != nil {
		return err
	}
	st, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return errors.New("not a directory")
	}
	name := filepath.Base(strings.TrimSpace(in.Name))
	if name == "" || name == "." || name == ".." || strings.ContainsAny(in.Name, "/\\") {
		return errors.New("bad file name")
	}
	if hasExt(name, binExt) && !hasExt(name, []string{".db", ".sqlite", ".sqlite3"}) {
		return errors.New("cannot create binary files - upload one instead")
	}
	target := filepath.Join(dir, name)
	f, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		if os.IsExist(err) {
			return fmt.Errorf("%s already exists", name)
		}
		return err
	}
	f.Close()
	writeJSON(w, 200, map[string]any{"ok": true, "path": relOf(a.root, target)})
	return nil
}

func (a *arkApp) delete(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Path      string `json:"path"`
		Recursive bool   `json:"recursive"`
	}
	if err := decodeBody(r, &in); err != nil {
		return err
	}
	target, err := resolvePath(a.root, in.Path)
	if err != nil {
		return err
	}
	if target == realRoot(a.root) {
		return errors.New("refusing to delete the vault root")
	}
	li, err := os.Lstat(target)
	if err != nil {
		return errors.New("no such item")
	}
	if li.Mode()&os.ModeSymlink != 0 {
		if err := os.Remove(target); err != nil {
			return err
		}
		writeJSON(w, 200, map[string]any{"ok": true, "kind": "link"})
		return nil
	}
	if li.IsDir() {
		if !in.Recursive {
			return errors.New("refusing to delete a folder without recursive")
		}
		count := 0
		filepath.WalkDir(target, func(p string, d os.DirEntry, err error) error {
			if err == nil && p != target {
				count++
			}
			return nil
		})
		if err := os.RemoveAll(target); err != nil {
			return err
		}
		writeJSON(w, 200, map[string]any{"ok": true, "kind": "directory", "removed": count})
		return nil
	}
	if err := os.Remove(target); err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"ok": true, "kind": "file"})
	return nil
}

// ------------------------------------------------------------------- sharing
func (a *arkApp) shareURL(token string) string {
	return strings.TrimRight(a.shareBase, "/") + "/s/" + token
}

func copyTree(src, dest string) ([]shareFile, error) {
	root := realRoot(src)
	base := filepath.Base(root)
	out := filepath.Join(dest, base)
	if err := os.MkdirAll(out, 0o700); err != nil {
		return nil, err
	}
	files := []shareFile{}
	var total int64
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if p == root {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		total += info.Size()
		if total > folderMaxB {
			return fmt.Errorf("folder too large to share (%d MB max)", folderMaxB>>20)
		}
		if len(files) >= folderMaxN {
			return fmt.Errorf("folder has too many files to share (%d max)", folderMaxN)
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		dst := filepath.Join(out, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return err
		}
		if err := copyFile(p, dst); err != nil {
			return nil
		}
		files = append(files, shareFile{
			Path: filepath.ToSlash(filepath.Join(base, rel)),
			Size: info.Size(),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, errors.New("folder has no files to share")
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func (a *arkApp) share(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Path     string `json:"path"`
		Minutes  int    `json:"minutes"`
		MaxViews int    `json:"max_views"`
		Passcode string `json:"passcode"`
	}
	if err := decodeBody(r, &in); err != nil {
		return err
	}
	src, err := resolvePath(a.root, in.Path)
	if err != nil {
		return err
	}
	st, err := os.Stat(src)
	if err != nil {
		return err
	}
	isDir := st.IsDir()
	if isDir {
		real := realRoot(src)
		root := realRoot(a.root)
		shares := realRoot(a.shares)
		if real == root || real == shares || strings.HasPrefix(real, shares+string(os.PathSeparator)) {
			return errors.New("that folder cannot be shared")
		}
	}
	if !isDir && st.Size() > shareMax {
		return errors.New("file too large to share (64 MB max)")
	}
	if in.Minutes == 0 {
		in.Minutes = 60
	}
	if in.MaxViews == 0 {
		in.MaxViews = 3
	}
	if in.Minutes < 1 || in.Minutes > 1440 {
		return errors.New("minutes must be between 1 and 1440")
	}
	if in.MaxViews < 1 || in.MaxViews > 100 {
		return errors.New("max_views must be between 1 and 100")
	}
	code := strings.TrimSpace(in.Passcode)
	if len(code) < 4 {
		return errors.New("passcode must be at least 4 characters")
	}
	if err := os.MkdirAll(a.shares, 0o700); err != nil {
		return err
	}
	token := randomToken(18)
	dir := filepath.Join(a.shares, token)
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	cleanup := func() { os.RemoveAll(dir) }
	files := []shareFile{}
	name := filepath.Base(src)
	kind := "file"
	entries := 1
	if isDir {
		kind = "folder"
		name = filepath.Base(realRoot(src))
		files, err = copyTree(src, dir)
		if err != nil {
			cleanup()
			return err
		}
		entries = len(files)
	} else {
		if err := copyFile(src, filepath.Join(dir, name)); err != nil {
			cleanup()
			return err
		}
	}
	salt := randomBytes(16)
	digest := pbkdf2SHA256([]byte(code), salt, shareIters, 32)
	meta := shareMeta{
		Token:    token,
		File:     name,
		Kind:     kind,
		Entries:  entries,
		Files:    files,
		Iter:     shareIters,
		Salt:     hexOf(salt),
		Hash:     hexOf(digest),
		Created:  time.Now().Unix(),
		Expires:  time.Now().Unix() + int64(in.Minutes)*60,
		MaxViews: in.MaxViews,
	}
	if kind == "folder" {
		meta.ViewKey = randomToken(18)
	}
	if err := writeMeta(dir, &meta); err != nil {
		cleanup()
		return err
	}
	writeJSON(w, 200, map[string]any{
		"ok": true, "url": a.shareURL(token), "token": token, "kind": kind,
		"entries": entries, "name": name, "expires": meta.Expires,
		"max_views": meta.MaxViews,
	})
	return nil
}

func (a *arkApp) listShares(w http.ResponseWriter) error {
	out := []map[string]any{}
	now := time.Now().Unix()
	items, _ := os.ReadDir(a.shares)
	for _, de := range items {
		if !de.IsDir() || !tokenOK(de.Name()) {
			continue
		}
		dir := filepath.Join(a.shares, de.Name())
		meta, err := readMeta(dir)
		if err != nil {
			continue
		}
		if meta.Expires <= now {
			os.RemoveAll(dir)
			continue
		}
		out = append(out, map[string]any{
			"token": meta.Token, "file": meta.File, "kind": meta.Kind,
			"entries": meta.Entries, "url": a.shareURL(meta.Token),
			"expires": meta.Expires, "views": meta.Views,
			"max_views": meta.MaxViews, "locked": meta.Locked,
		})
	}
	writeJSON(w, 200, map[string]any{
		"shares": out, "base": a.shareBase, "configured": a.shareBase != "",
	})
	return nil
}

func (a *arkApp) unshare(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Token string `json:"token"`
	}
	if err := decodeBody(r, &in); err != nil {
		return err
	}
	t := strings.TrimSpace(in.Token)
	if !tokenOK(t) {
		return errors.New("bad token")
	}
	dir := filepath.Join(a.shares, t)
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return errors.New("no such share")
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"ok": true})
	return nil
}

func hexOf(b []byte) string {
	const hexdigits = "0123456789abcdef"
	out := make([]byte, len(b)*2)
	for i, c := range b {
		out[i*2] = hexdigits[c>>4]
		out[i*2+1] = hexdigits[c&15]
	}
	return string(out)
}

func writeMeta(dir string, m *shareMeta) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, "meta.json.tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "meta.json"))
}

func readMeta(dir string) (*shareMeta, error) {
	b, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		return nil, err
	}
	var m shareMeta
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// keep base64 imported for the auth header parsing fallback
var _ = base64.StdEncoding
