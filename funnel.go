package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// funnelStatus is what the share screen needs to know before it offers a link.
//
// State is one of:
//
//	"on"      the funnel is serving our share port; links will work
//	"off"     Tailscale is here and reachable, but nothing is funnelled
//	"missing" no tailscale command found at all
//	"unknown" the command exists but would not answer
type funnelStatus struct {
	State   string `json:"state"`
	Port    int    `json:"port"`
	Command string `json:"command"`
	// Headline and Hint are the words the share screen shows. Keeping them
	// here means the browser does not have to guess why a link is unavailable.
	Headline string `json:"headline"`
	Hint     string `json:"hint"`
	Detail   string `json:"detail,omitempty"`
	// Required is false when no public base URL is configured: links are then
	// relative paths, so a dead public link is not a risk and we do not block.
	Required bool `json:"required"`
}

// funnelCommand is the exact line we tell people to paste.
func funnelCommand(port int) string {
	return "tailscale funnel --bg " + strconv.Itoa(port)
}

func sharePort() int {
	if p, err := strconv.Atoi(env("NODEBOX_SHARE_PORT", "8443")); err == nil && p > 0 && p < 65536 {
		return p
	}
	return 8443
}

// servableState asks tailscale what it is actually doing.
func funnelState(port int) funnelStatus {
	st := funnelStatus{Port: port, Command: funnelCommand(port)}

	bin := tailscalePath()
	if bin == "" {
		st.State = "missing"
		st.Headline = "Tailscale is not installed, so a link made here would only open on this Mac."
		st.Hint = "Install it from tailscale.com/download, then run this in Terminal:"
		return st
	}

	out, err := runTailscale(bin, "serve", "status", "--json")
	if err != nil {
		// Older builds may not take --json; fall back to the plain text.
		text, terr := runTailscale(bin, "funnel", "status")
		if terr != nil {
			st.State = "unknown"
			st.Headline = "Could not ask Tailscale whether the tunnel is on."
			st.Hint = "If links have worked before, check again. Otherwise, run this in Terminal:"
			st.Detail = firstLine(err.Error())
			return st
		}
		if funnelInText(text, port) {
			st.State, st.Headline = "on", "The tunnel is on, so the link will work anywhere."
			return st
		}
		st = offState(st)
		return st
	}

	if ports := funnelPorts(out); len(ports) > 0 {
		for _, p := range ports {
			if p == port {
				st.State, st.Headline = "on", "The tunnel is on, so the link will work anywhere."
				return st
			}
		}
		// The funnel is up, just not where our links point.
		st.State = "off"
		st.Headline = "The tunnel is on, but not for the port links use (" +
			strconv.Itoa(port) + ")."
		st.Hint = "Point it at the share port by pasting this into Terminal:"
		st.Detail = "Currently funnelled: port " + strconv.Itoa(ports[0]) + "."
		return st
	}
	return offState(st)
}

func offState(st funnelStatus) funnelStatus {
	st.State = "off"
	st.Headline = "The tunnel is off, so a link made now would only open on this Mac."
	st.Hint = "Turn it on by pasting this into Terminal:"
	return st
}

// funnelPorts digs every "host:port" key marked as allowed through the funnel.
// It walks the JSON rather than using a typed struct, because the shape of this
// document has changed between Tailscale versions and a fixed struct would
// silently start returning "off" after an upgrade.
func funnelPorts(raw string) []int {
	var doc any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		return nil
	}
	var ports []int
	var walk func(v any)
	walk = func(v any) {
		switch t := v.(type) {
		case map[string]any:
			for k, val := range t {
				if k == "AllowFunnel" {
					if m, ok := val.(map[string]any); ok {
						for hostport, allowed := range m {
							if b, ok := allowed.(bool); ok && b {
								if p := portOf(hostport); p > 0 {
									ports = append(ports, p)
								}
							}
						}
						continue
					}
				}
				walk(val)
			}
		case []any:
			for _, e := range t {
				walk(e)
			}
		}
	}
	walk(doc)
	return ports
}

func portOf(hostport string) int {
	i := strings.LastIndex(hostport, ":")
	if i < 0 || i == len(hostport)-1 {
		return 0
	}
	p, err := strconv.Atoi(hostport[i+1:])
	if err != nil || p <= 0 || p >= 65536 {
		return 0
	}
	return p
}

// funnelInText is the fallback for plain `tailscale funnel status` output, which
// looks like:  https://host.ts.net:8443 (Funnel on)
func funnelInText(text string, port int) bool {
	low := strings.ToLower(text)
	if !strings.Contains(low, "funnel on") && !strings.Contains(low, "funnel is on") {
		return false
	}
	return strings.Contains(text, ":"+strconv.Itoa(port))
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

// tailscalePath finds the command even when we were started by launchd, which
// hands us a PATH of /usr/bin:/bin:/usr/sbin:/sbin and nothing else. The Mac App
// Store build in particular does not put `tailscale` on the default PATH.
func tailscalePath() string {
	if p, err := exec.LookPath("tailscale"); err == nil {
		return p
	}
	home, _ := os.UserHomeDir()
	candidates := []string{
		"/usr/local/bin/tailscale",
		"/opt/homebrew/bin/tailscale",
		"/Applications/Tailscale.app/Contents/MacOS/Tailscale",
		"/Applications/Tailscale.app/Contents/MacOS/tailscale",
		filepath.Join(home, ".local/bin/tailscale"),
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return c
		}
	}
	return ""
}

func runTailscale(bin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", errPlain(msg)
	}
	return out.String(), nil
}

type errPlain string

func (e errPlain) Error() string { return string(e) }
