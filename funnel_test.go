package main

import "testing"

func TestFunnelPorts(t *testing.T) {
	cases := []struct {
		name string
		json string
		want []int
	}{
		{"nothing configured", `{}`, nil},
		{"funnel on our port", `{
			"TCP":{"8443":{"HTTPS":true}},
			"Web":{"host.ts.net:8443":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:8443"}}}},
			"AllowFunnel":{"host.ts.net:8443":true}
		}`, []int{8443}},
		{"funnel off, serve on", `{
			"TCP":{"8443":{"HTTPS":true}},
			"AllowFunnel":{"host.ts.net:8443":false}
		}`, nil},
		{"funnel on other port", `{"AllowFunnel":{"host.ts.net:443":true}}`, []int{443}},
		{"extra fields tolerated", `{
			"Version":"1.104.7","SessionID":"abc",
			"Background":{"ThumbnailURL":""},
			"AllowFunnel":{"a.ts.net:8443":true,"b.ts.net:443":false}
		}`, []int{8443}},
	}
	for _, c := range cases {
		got := funnelPorts(c.json)
		if len(got) != len(c.want) {
			t.Fatalf("%s: got %v want %v", c.name, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("%s: got %v want %v", c.name, got, c.want)
			}
		}
	}
}

func TestPortOf(t *testing.T) {
	for in, want := range map[string]int{
		"host.ts.net:8443": 8443,
		"host.ts.net:443":  443,
		"host.ts.net":      0,
		"host.ts.net:":     0,
		"host.ts.net:abc":  0,
	} {
		if got := portOf(in); got != want {
			t.Errorf("portOf(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestFunnelInText(t *testing.T) {
	on := "# Funnel on:\n#     - https://host.ts.net:8443\nhttps://host.ts.net:8443 (Funnel on)\n|-- / proxy http://127.0.0.1:8443"
	if !funnelInText(on, 8443) {
		t.Error("should have found the funnel on 8443")
	}
	if funnelInText(on, 9000) {
		t.Error("port 9000 is not funnelled")
	}
	if funnelInText("No serve config", 8443) {
		t.Error("empty config is not a funnel")
	}
	if funnelInText("https://host.ts.net:8443 (tailnet only)", 8443) {
		t.Error("serve without funnel is not a funnel")
	}
}

func TestFunnelCommandUsesPort(t *testing.T) {
	if got := funnelCommand(9000); got != "tailscale funnel --bg 9000" {
		t.Errorf("got %q", got)
	}
}
