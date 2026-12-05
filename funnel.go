package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// funnelStatus is everything the share screen needs before offering a link.
//
// The honest question is not "is a funnel configured" but "does the URL we hand
// out actually answer", because a funnel can be configured for the wrong port,
// pointed at the wrong local service, or owned by another user's Tailscale
// profile (root's, in the sudo case) where we cannot even see it. So the state
// is decided by asking the public URL, and the Tailscale config is used only to
// explain the answer and to build the fix.
//
// State is one of:
//
//	"on"        the public URL answered; links will work
//	"off"       nothing is funnelled to it
//	"mismatch"  a funnel exists, but not on the port our links use
//	"down"      a funnel exists for our port, but nothing answered behind it
//	"missing"   no tailscale command found
//	"unknown"   tailscale exists but would not say anything useful
//	"nobase"    no public URL configured at all; links are relative paths
type funnelStatus struct {
	State       string `json:"state"`
	PublicPort  int    `json:"public_port"`
	LocalPort   int    `json:"local_port"`
	Command     string `json:"command"`
	SudoCommand string `json:"sudo_command,omitempty"`
	Headline    string `json:"headline"`
	Hint        string `json:"hint"`
	Detail      string `json:"detail,omitempty"`
	Required    bool   `json:"required"`
}

// funnelCommand builds the line that makes our public URL work. The number
// after the flags is the LOCAL port; the public port comes from --https, and it
// defaults to 443. `tailscale funnel --bg 8443` therefore means "publish on 443,
// forward to localhost:8443" - which is why the port has to be explicit when
// our link base uses something else.
func funnelCommand(publicPort, localPort int) string {
	if publicPort == 443 || publicPort == 0 {
		return "tailscale funnel --bg " + strconv.Itoa(localPort)
	}
	return "tailscale funnel --bg --https=" + strconv.Itoa(publicPort) + " " + strconv.Itoa(localPort)
}

func sharePort() int {
	if p, err := strconv.Atoi(env("NODEBOX_SHARE_PORT", "8443")); err == nil && p > 0 && p < 65536 {
		return p
	}
	return 8443
}

// diagnose answers "would a link made right now work?" for this install.
func diagnose(base string, localPort int) funnelStatus {
	st := funnelStatus{LocalPort: localPort, PublicPort: 443}
	if base == "" {
		st.State = "nobase"
		return st
	}
	st.Required = true
	if u, err := url.Parse(base); err == nil {
		if p := portOf(u.Host); p > 0 {
			st.PublicPort = p
		} else if u.Scheme == "http" {
			st.PublicPort = 80
		}
	}
	st.Command = funnelCommand(st.PublicPort, localPort)

	// Ask the URL itself first. This is the only evidence that counts.
	reached, why := probeShare(base)
	if reached {
		st.State = "on"
		st.Headline = "The tunnel works — a request to your public address came back."
		return st
	}

	bin := tailscalePath()
	if bin == "" {
		st.State = "missing"
		st.Headline = "Tailscale is not installed, so nothing is publishing this Mac."
		st.Hint = "Install it from tailscale.com/download, then run this in Terminal:"
		return st
	}

	cfg, denied := tailscaleServeStatus(bin)

	if cfg.funnelled(st.PublicPort) {
		// A funnel exists where our links point, so the tunnel is fine and the
		// thing behind it is not. That is a different problem with a different fix.
		if target := cfg.targets[st.PublicPort]; target != "" && !strings.Contains(target, ":"+strconv.Itoa(localPort)) {
			st.State = "mismatch"
			st.Headline = "The tunnel for port " + strconv.Itoa(st.PublicPort) +
				" points at something else (" + target + ")."
			st.Hint = "Point it back at nodebox by pasting this into Terminal:"
			st.Detail = why
			return st
		}
		st.State = "down"
		st.Headline = "The tunnel is set up, but nothing answered behind it."
		st.Hint = "The share service only runs while the vault is open. Unlock the vault, then check again."
		st.Command = ""
		st.Detail = why
		return st
	}

	if ports := cfg.ports(); len(ports) > 0 {
		st.State = "mismatch"
		st.Headline = "A tunnel is on, but for port " + strconv.Itoa(ports[0]) +
			", not the port your links use (" + strconv.Itoa(st.PublicPort) + ")."
		st.Hint = "Publish the right port by pasting this into Terminal:"
		st.Detail = why
		return st
	}

	st.State = "off"
	st.Headline = "The tunnel is off, so a link made now would only open on this Mac."
	st.Hint = "Turn it on by pasting this into Terminal:"
	if denied {
		st.Hint = "Turn it on by pasting this into Terminal:"
		st.SudoCommand = "sudo " + st.Command
	}
	return st
}

// probeShare fetches the public address. Anything that answers with our own
// share service counts as success, whatever the status code.
func probeShare(base string) (bool, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
	defer cancel()
	u := strings.TrimRight(base, "/") + "/health"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return false, firstLine(err.Error())
	}
	req.Header.Set("User-Agent", "nodebox-selftest")
	client := &http.Client{
		Timeout: 2500 * time.Millisecond,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, friendlyNetErr(err, u)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
	if resp.StatusCode == http.StatusOK && strings.HasPrefix(strings.TrimSpace(string(body)), "ok") {
		return true, ""
	}
	switch {
	case resp.StatusCode == 502 || resp.StatusCode == 503:
		return false, fmt.Sprintf("Tailscale answered %d at %s, so the tunnel is up but the share service is not.",
			resp.StatusCode, base)
	default:
		return false, fmt.Sprintf("%s answered %d.", base, resp.StatusCode)
	}
}

func friendlyNetErr(err error, u string) string {
	msg := firstLine(err.Error())
	switch {
	case strings.Contains(msg, "no such host"):
		return "the name in " + u + " does not resolve — Tailscale DNS may not be running."
	case strings.Contains(msg, "connection refused"):
		return "nothing is listening at " + u + "."
	case strings.Contains(msg, "timeout") || strings.Contains(msg, "deadline"):
		return "no answer from " + u + " (timed out)."
	}
	return msg
}

// ---------------------------------------------------------------- tailscale

type funnelConfig struct {
	allow   map[int]bool
	targets map[int]string
}

func (c funnelConfig) funnelled(port int) bool { return c.allow[port] }

func (c funnelConfig) ports() []int {
	out := make([]int, 0, len(c.allow))
	for p := range c.allow {
		out = append(out, p)
	}
	// stable order for messages
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// parseFunnelConfig reads `tailscale serve status --json`. The AllowFunnel map
// is walked generically because its shape has moved between releases; the Web
// handlers are decoded with a struct, and a failure there only costs us the
// "pointed at something else" detail.
func parseFunnelConfig(raw string) funnelConfig {
	cfg := funnelConfig{allow: map[int]bool{}, targets: map[int]string{}}
	if strings.TrimSpace(raw) == "" {
		return cfg
	}
	var doc any
	if err := json.Unmarshal([]byte(raw), &doc); err == nil {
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
										cfg.allow[p] = true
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
	}
	var typed struct {
		Web map[string]struct {
			Handlers map[string]struct {
				Proxy string `json:"Proxy"`
			} `json:"Handlers"`
		} `json:"Web"`
	}
	if err := json.Unmarshal([]byte(raw), &typed); err == nil {
		for hostport, v := range typed.Web {
			p := portOf(hostport)
			if p == 0 {
				continue
			}
			if h, ok := v.Handlers["/"]; ok && h.Proxy != "" {
				cfg.targets[p] = h.Proxy
			}
		}
	}
	return cfg
}

// tailscaleServeStatus returns the parsed config and whether Tailscale refused
// us. A refusal matters: it means the real config may belong to another user
// (root, after `sudo tailscale funnel`), so an empty answer is not "off".
func tailscaleServeStatus(bin string) (funnelConfig, bool) {
	out, errOut, err := runTailscale(bin, "serve", "status", "--json")
	low := strings.ToLower(out + errOut)
	denied := strings.Contains(low, "access denied") || strings.Contains(low, "serve config denied") ||
		strings.Contains(low, "not root") || strings.Contains(low, "permission denied")
	cfg := parseFunnelConfig(out)
	if err != nil && strings.TrimSpace(out) == "" {
		// Older builds may not take --json; use the human output.
		text, _, terr := runTailscale(bin, "funnel", "status")
		if terr == nil {
			cfg = parseFunnelText(text)
		}
	}
	return cfg, denied
}

// parseFunnelText reads the human output:
//
//	# Funnel on:
//	#     - https://host.ts.net:8443
//	https://host.ts.net:8443 (Funnel on)
func parseFunnelText(text string) funnelConfig {
	cfg := funnelConfig{allow: map[int]bool{}, targets: map[int]string{}}
	for _, line := range strings.Split(text, "\n") {
		if !strings.Contains(strings.ToLower(line), "funnel on") {
			continue
		}
		i := strings.Index(line, "://")
		if i < 0 {
			continue
		}
		rest := line[i+3:]
		if j := strings.IndexAny(rest, "/ \t"); j >= 0 {
			rest = rest[:j]
		}
		if p := portOf(rest); p > 0 {
			cfg.allow[p] = true
		} else if !strings.Contains(rest, ":") {
			cfg.allow[443] = true
		}
	}
	return cfg
}

func portOf(hostport string) int {
	if i := strings.LastIndex(hostport, ":"); i >= 0 {
		if p, err := strconv.Atoi(hostport[i+1:]); err == nil && p > 0 && p < 65536 {
			return p
		}
	}
	return 0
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

func runTailscale(bin string, args ...string) (string, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	return out.String(), errb.String(), err
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 200 {
		s = s[:200] + "..."
	}
	return s
}
