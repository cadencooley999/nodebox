package main

import "testing"

func TestFunnelCommand(t *testing.T) {
	cases := []struct {
		public, local int
		want          string
	}{
		{443, 8443, "tailscale funnel --bg 8443"},
		{0, 8443, "tailscale funnel --bg 8443"},
		{8443, 8443, "tailscale funnel --bg --https=8443 8443"},
		{10000, 8443, "tailscale funnel --bg --https=10000 8443"},
	}
	for _, c := range cases {
		if got := funnelCommand(c.public, c.local); got != c.want {
			t.Errorf("public %d: got %q want %q", c.public, got, c.want)
		}
	}
}

func TestParseFunnelConfig(t *testing.T) {
	// Shape produced by `tailscale serve status --json` with a funnel on 443
	// pointing at our share port.
	on := `{
		"TCP":{"443":{"HTTPS":true}},
		"Web":{"pi.ts.net:443":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:8443"}}}},
		"AllowFunnel":{"pi.ts.net:443":true}
	}`
	cfg := parseFunnelConfig(on)
	if !cfg.funnelled(443) {
		t.Fatal("443 should be funnelled")
	}
	if got := cfg.targets[443]; got != "http://127.0.0.1:8443" {
		t.Fatalf("target = %q", got)
	}

	off := `{"TCP":{"443":{"HTTPS":true}},"AllowFunnel":{"pi.ts.net:443":false}}`
	if parseFunnelConfig(off).funnelled(443) {
		t.Fatal("AllowFunnel false must not count")
	}

	empty := parseFunnelConfig(`{}`)
	if len(empty.ports()) != 0 {
		t.Fatalf("empty config reported %v", empty.ports())
	}

	// Extra fields must not confuse the walker.
	odd := `{"Version":"1.104.7","SessionID":"x","Background":{},
	         "AllowFunnel":{"a.ts.net:8443":true,"b.ts.net:443":false}}`
	if got := parseFunnelConfig(odd).ports(); len(got) != 1 || got[0] != 8443 {
		t.Fatalf("odd shape gave %v", got)
	}
}

func TestParseFunnelText(t *testing.T) {
	text := "# Funnel on:\n#     - https://host.ts.net:8443\nhttps://host.ts.net:8443 (Funnel on)\n|-- / proxy http://127.0.0.1:8443"
	cfg := parseFunnelText(text)
	if !cfg.funnelled(8443) {
		t.Fatalf("text form not understood: %+v", cfg)
	}

	none := parseFunnelText("No serve config")
	if len(none.ports()) != 0 {
		t.Fatalf("empty text gave %v", none.ports())
	}

	// Serve without funnel is not a funnel.
	tailnet := parseFunnelText("https://host.ts.net:443 (tailnet only)")
	if len(tailnet.ports()) != 0 {
		t.Fatalf("tailnet-only counted as funnel: %v", tailnet.ports())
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
