package main

import (
	"crypto/hmac"
	"fmt"
	"html"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	shareMaxRender = 4 << 20
	shareMaxText   = 2 << 20
)

var previewText = []string{".txt", ".md", ".markdown", ".csv", ".tsv", ".json",
	".log", ".yaml", ".yml", ".ini", ".cfg", ".conf", ".py", ".sh", ".js",
	".css", ".xml", ".sql"}

var previewBin = []string{".pdf", ".png", ".jpg", ".jpeg", ".gif", ".webp",
	".mp3", ".mp4", ".webm"}

var inlineExt = []string{".txt", ".md", ".markdown", ".csv", ".json", ".log",
	".yaml", ".yml", ".html", ".htm", ".pdf", ".png", ".jpg", ".jpeg", ".gif",
	".webp", ".svg", ".mp3", ".mp4", ".webm"}

type shareServer struct {
	root string
	th   *throttle
}

const pageTpl = `<!doctype html>
<html><head><meta charset="utf-8"><title>{title}</title>
<meta name="viewport" content="width=device-width, initial-scale=1">
<style>
 body { font: 15px/1.5 -apple-system, system-ui, sans-serif; background:#101010;
         color:#ddd; margin:0; display:flex; min-height:100vh;
         align-items:center; justify-content:center; }
 .card { background:#181818; border:1px solid #2c2c2c; border-radius:10px;
          padding:22px 24px; width:min(360px, 90vw); }
 h1 { font-size:16px; margin:0 0 4px; font-weight:600; }
 p  { color:#888; font-size:13px; margin:0 0 16px; }
 input { width:100%; box-sizing:border-box; padding:10px; font:inherit;
          background:#0c0c0c; color:#eee; border:1px solid #333;
          border-radius:6px; letter-spacing:.08em; }
 button { margin-top:12px; width:100%; padding:10px; font:inherit; cursor:pointer;
           background:#2a2a2a; color:#eee; border:1px solid #3a3a3a;
           border-radius:6px; }
 button:hover { background:#333; }
 .note { color:#e88; font-size:13px; margin-top:12px; }
 .fine { color:#555; font-size:11px; margin-top:14px; }
</style></head><body><div class="card">
<h1>{title}</h1><p>{sub}</p>{body}
<div class="fine">{fine}</div></div></body></html>`

const listTpl = `<!doctype html>
<html><head><meta charset="utf-8"><title>{title}</title>
<meta name="viewport" content="width=device-width, initial-scale=1">
<style>
 body { font: 15px/1.55 -apple-system, system-ui, sans-serif; background:#101010;
         color:#ddd; margin:0; padding:34px 18px; }
 .wrap { width:min(720px, 100%); margin:0 auto; }
 h1 { font-size:17px; margin:0 0 2px; font-weight:600; }
 .sub { color:#777; font-size:12px; margin:0 0 18px; }
 ol { list-style:none; padding:0; margin:0; background:#161616;
       border:1px solid #262626; border-radius:10px; overflow:hidden; }
 li { border-top:1px solid #222; }
 li:first-child { border-top:0; }
 a { display:flex; justify-content:space-between; gap:14px; padding:11px 14px;
      color:#dfe7ff; text-decoration:none; }
 a:hover { background:#1e1e1e; }
 .sz { color:#666; font-size:12px; flex:none; }
 .d { color:#555; }
 .fine { color:#555; font-size:11px; margin-top:16px; }
</style></head><body><div class="wrap">
<h1>{title}</h1><p class="sub">{sub}</p><ol>{rows}</ol>
<div class="fine">{fine}</div></div></body></html>`

const viewTpl = `<!doctype html>
<html><head><meta charset="utf-8"><title>{title}</title>
<meta name="viewport" content="width=device-width, initial-scale=1">
<style>
 body { font: 14px/1.55 ui-monospace, SFMono-Regular, Menlo, monospace;
         background:#0f0f0f; color:#d8d8d8; margin:0; padding:0; }
 .bar { position:sticky; top:0; background:#161616; border-bottom:1px solid #262626;
         padding:10px 16px; font:13px/1.4 -apple-system, system-ui, sans-serif;
         display:flex; justify-content:space-between; gap:12px; }
 .bar a { color:#9fb4ff; text-decoration:none; }
 pre { margin:0; padding:16px; white-space:pre-wrap; word-break:break-word; }
 .fine { color:#555; font:11px/1.4 -apple-system, system-ui, sans-serif;
          padding:0 16px 20px; }
</style></head><body>
<div class="bar"><span>{title}</span><a href="{back}">&larr; all files</a></div>
<pre>{body}</pre><div class="fine">{fine}</div></body></html>`

func render(tpl string, kv ...string) string {
	pairs := make([]string, 0, len(kv))
	for i := 0; i+1 < len(kv); i += 2 {
		pairs = append(pairs, "{"+kv[i]+"}", kv[i+1])
	}
	return strings.NewReplacer(pairs...).Replace(tpl)
}

func (s *shareServer) safety(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store, max-age=0")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy",
		"default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; "+
			"base-uri 'none'; frame-ancestors 'none'")
}

func (s *shareServer) page(w http.ResponseWriter, code int, body string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	s.safety(w)
	w.WriteHeader(code)
	io.WriteString(w, body)
}

func (s *shareServer) form(w http.ResponseWriter, token, note string) {
	body := fmt.Sprintf(`<form method="post" action="/s/%s">`+
		`<input type="password" name="passcode" autofocus autocomplete="off" `+
		`placeholder="passcode" required>`+
		`<button type="submit">open</button></form>`, html.EscapeString(token))
	if note != "" {
		body += `<div class="note">` + html.EscapeString(note) + `</div>`
	}
	s.page(w, 200, render(pageTpl,
		"title", "shared document",
		"sub", "Enter the passcode you were given.",
		"body", body,
		"fine", "The link stops working when it expires or reaches its view limit."))
}

func (s *shareServer) gone(w http.ResponseWriter, reason string) {
	s.page(w, 410, render(pageTpl,
		"title", "this link is closed", "sub", html.EscapeString(reason),
		"body", "", "fine", "Nothing here is retrievable. Ask for a new link."))
}

func (s *shareServer) index(w http.ResponseWriter, m *shareMeta) {
	var rows strings.Builder
	for i, f := range m.Files {
		rows.WriteString(fmt.Sprintf(
			`<li><a href="/s/%s/f/%d?k=%s"><span>%s</span><span class="sz">%s</span></a></li>`,
			m.Token, i, m.ViewKey, html.EscapeString(f.Path), human(f.Size)))
	}
	if rows.Len() == 0 {
		rows.WriteString(`<li><span class="d" style="display:block;padding:11px 14px">empty folder</span></li>`)
	}
	left := m.MaxViews - m.Views
	if left < 0 {
		left = 0
	}
	s.page(w, 200, render(listTpl,
		"title", html.EscapeString(m.File),
		"sub", fmt.Sprintf("%d file(s) &middot; this link has %d more unlock(s) left",
			len(m.Files), left),
		"rows", rows.String(),
		"fine", "Files open in this page. The link stops working when it expires."))
}

// ------------------------------------------------------------------ routing
func (s *shareServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/health" {
		w.Header().Set("Content-Type", "text/plain")
		s.safety(w)
		io.WriteString(w, "ok\n")
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 2 || parts[0] != "s" || !tokenOK(parts[1]) {
		s.page(w, 404, render(pageTpl, "title", "not found",
			"sub", "There is nothing at this address.", "body", "", "fine", ""))
		return
	}
	token := parts[1]
	dir := filepath.Join(s.root, token)
	meta, err := readMeta(dir)
	if err != nil {
		s.gone(w, "This link is not valid.")
		return
	}
	if time.Now().Unix() >= meta.Expires {
		os.RemoveAll(dir)
		s.gone(w, "This link expired.")
		return
	}
	ip := clientIP(r)
	if s.th.tooMany(ip) {
		s.page(w, 200, render(pageTpl, "title", "slow down",
			"sub", "Too many attempts. Wait a few minutes.", "body", "", "fine", ""))
		return
	}
	if len(parts) == 2 && r.Method == http.MethodPost {
		s.unlock(w, r, token, dir, meta)
		return
	}
	if len(parts) == 4 && parts[2] == "f" {
		if meta.Kind != "folder" {
			s.gone(w, "This link is not valid.")
			return
		}
		if !hmac.Equal([]byte(r.URL.Query().Get("k")), []byte(meta.ViewKey)) {
			s.form(w, token, "Open the folder first.")
			return
		}
		n, err := strconv.Atoi(parts[3])
		if err != nil || n < 0 || n >= len(meta.Files) {
			s.gone(w, "The document is gone.")
			return
		}
		s.member(w, dir, meta, n)
		return
	}
	if len(parts) != 2 {
		s.page(w, 404, render(pageTpl, "title", "not found",
			"sub", "There is nothing at this address.", "body", "", "fine", ""))
		return
	}
	if meta.Kind == "folder" {
		if hmac.Equal([]byte(r.URL.Query().Get("k")), []byte(meta.ViewKey)) {
			s.index(w, meta)
			return
		}
		if meta.Views >= meta.MaxViews {
			s.gone(w, "This link reached its view limit.")
			return
		}
		s.form(w, token, "")
		return
	}
	if meta.Locked || meta.Views >= meta.MaxViews {
		s.gone(w, "This link reached its view limit.")
		return
	}
	s.form(w, token, "")
}

func (s *shareServer) unlock(w http.ResponseWriter, r *http.Request, token, dir string, m *shareMeta) {
	ip := clientIP(r)
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	pass := r.FormValue("passcode")
	salt := mustHex(m.Salt)
	want := mustHex(m.Hash)
	got := pbkdf2SHA256([]byte(pass), salt, m.Iter, len(want))

	if !hmac.Equal(got, want) {
		s.th.fail(ip)
		s.form(w, token, "That passcode is not right.")
		return
	}
	if m.Kind == "folder" {
		if m.Views >= m.MaxViews {
			s.gone(w, "This link reached its view limit.")
			return
		}
		m.Views++
		if m.Views >= m.MaxViews {
			m.Locked = true
		}
		writeMeta(dir, m)
		s.index(w, m)
		return
	}
	if m.Locked || m.Views >= m.MaxViews {
		s.gone(w, "This link reached its view limit.")
		return
	}
	m.Views++
	last := m.Views >= m.MaxViews
	if last {
		m.Locked = true
	}
	writeMeta(dir, m)
	s.serveFile(w, filepath.Join(dir, m.File), m.File, m.MaxViews-m.Views, last)
}

func (s *shareServer) member(w http.ResponseWriter, dir string, m *shareMeta, n int) {
	base := realRoot(dir)
	rel := filepath.FromSlash(m.Files[n].Path)
	full := filepath.Join(base, rel)
	if !strings.HasPrefix(full, base+string(os.PathSeparator)) {
		s.gone(w, "The document is gone.")
		return
	}
	lower := strings.ToLower(full)
	switch {
	case hasExt(lower, previewText):
		s.preview(w, dir, m, full, m.Files[n].Path)
	case hasExt(lower, previewBin):
		f, err := os.Open(full)
		if err != nil {
			s.gone(w, "The document is gone.")
			return
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			s.gone(w, "The document is gone.")
			return
		}
		ctype := mime.TypeByExtension(filepath.Ext(lower))
		if ctype == "" {
			ctype = "application/octet-stream"
		}
		w.Header().Set("Content-Type", ctype)
		w.Header().Set("Content-Length", strconv.FormatInt(st.Size(), 10))
		w.Header().Set("Content-Disposition", "inline")
		s.safety(w)
		w.WriteHeader(200)
		io.Copy(w, f)
	default:
		s.page(w, 200, render(pageTpl,
			"title", "can't show this file",
			"sub", html.EscapeString(filepath.Base(full)),
			"body", "<p>This type of file cannot be displayed in the browser.</p>",
			"fine", "It stays inside the share; there is no download link."))
	}
}

func (s *shareServer) preview(w http.ResponseWriter, dir string, m *shareMeta, full, rel string) {
	st, err := os.Stat(full)
	if err != nil {
		s.gone(w, "The document is gone.")
		return
	}
	if st.Size() > shareMaxText {
		s.page(w, 200, render(pageTpl, "title", "file too large",
			"sub", html.EscapeString(filepath.Base(rel)),
			"body", "<p>This file is too large to show here.</p>",
			"fine", human(st.Size())))
		return
	}
	raw, err := os.ReadFile(full)
	if err != nil {
		s.gone(w, "The document is gone.")
		return
	}
	body := render(viewTpl,
		"title", html.EscapeString(rel),
		"back", html.EscapeString("/s/"+m.Token+"?k="+m.ViewKey),
		"body", html.EscapeString(string(raw)),
		"fine", html.EscapeString(human(st.Size())+" · read-only"))
	s.page(w, 200, body)
}

func (s *shareServer) serveFile(w http.ResponseWriter, full, name string, left int, last bool) {
	f, err := os.Open(full)
	if err != nil {
		s.gone(w, "The document is gone.")
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		s.gone(w, "The document is gone.")
		return
	}
	ctype := mime.TypeByExtension(strings.ToLower(filepath.Ext(name)))
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	disp := "attachment"
	if hasExt(name, inlineExt) && st.Size() <= shareMaxRender {
		disp = "inline"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Length", strconv.FormatInt(st.Size(), 10))
	w.Header().Set("Content-Disposition",
		fmt.Sprintf(`%s; filename="%s"`, disp, strings.ReplaceAll(name, `"`, "")))
	w.Header().Set("X-Views-Left", strconv.Itoa(left))
	s.safety(w)
	w.WriteHeader(200)
	io.Copy(w, f)
	if last {
		os.RemoveAll(filepath.Dir(full))
	}
}

func mustHex(s string) []byte {
	out := make([]byte, len(s)/2)
	for i := 0; i < len(out); i++ {
		var v byte
		fmt.Sscanf(s[i*2:i*2+2], "%02x", &v)
		out[i] = v
	}
	return out
}

func (s *shareServer) sweep() {
	for {
		time.Sleep(60 * time.Second)
		items, err := os.ReadDir(s.root)
		if err != nil {
			continue
		}
		now := time.Now().Unix()
		for _, de := range items {
			if !de.IsDir() || !tokenOK(de.Name()) {
				continue
			}
			dir := filepath.Join(s.root, de.Name())
			m, err := readMeta(dir)
			if err != nil || m.Expires <= now {
				os.RemoveAll(dir)
			}
		}
	}
}
