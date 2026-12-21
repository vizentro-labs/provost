package events

import (
	"strings"
	"testing"
)

func TestBlockedIP(t *testing.T) {
	blocked := []string{
		// Covered by the netip helpers.
		"127.0.0.1", "10.0.0.1", "172.16.0.1", "192.168.1.1", "169.254.169.254",
		"0.0.0.0", "224.0.0.1", "255.255.255.255", "::", "::1", "fe80::1", "fc00::1", "ff02::1",
		"::ffff:127.0.0.1", "::ffff:169.254.169.254",
		// Special-purpose IPv4 ranges.
		"0.0.0.1", "100.64.0.1", "100.127.255.254", "192.0.0.1", "192.0.2.1", "192.88.99.1",
		"198.18.0.1", "198.19.255.254", "198.51.100.1", "203.0.113.1", "240.0.0.1",
		// NAT64 / SIIT / IPv4-compatible embeddings of internal IPv4.
		"64:ff9b::7f00:1", "64:ff9b::a9fe:a9fe", "64:ff9b::a00:1", "64:ff9b:1::a9fe:a9fe",
		"::ffff:0:7f00:1", "::7f00:1",
		// Special-purpose IPv6 ranges.
		"fec0::1", "100::1", "2001::1", "2001:db8::1", "2002:7f00:1::1", "3fff::1",
		// Zoned addresses and non-IPs.
		"fe80::1%eth0", "2606:4700::1%eth0", "localhost", "",
	}
	for _, h := range blocked {
		if !blockedIP(h) {
			t.Errorf("blockedIP(%q) = false, want true", h)
		}
	}
	public := []string{
		"1.1.1.1", "8.8.8.8", "93.184.216.34", "100.63.255.255", "100.128.0.0", "198.17.255.255",
		"198.20.0.0", "::ffff:8.8.8.8", "2606:4700:4700::1111", "2a00:1450:4001:80b::200e",
		"64:ff9b::808:808", // well-known NAT64 of 8.8.8.8 (DNS64 networks)
	}
	for _, h := range public {
		if blockedIP(h) {
			t.Errorf("blockedIP(%q) = true, want false", h)
		}
	}
}

func TestValidateWebhookURLSpecialRanges(t *testing.T) {
	for _, u := range []string{
		"https://0.0.0.1/", "https://100.64.0.1/", "https://198.18.0.1/",
		"https://[64:ff9b::a9fe:a9fe]/", "https://[64:ff9b:1::a9fe:a9fe]/",
		"https://[fec0::1]/", "https://[::ffff:0:7f00:1]/",
	} {
		if ValidateWebhookURL(u, false) == nil {
			t.Errorf("%s should be rejected", u)
		}
		if err := ValidateWebhookURL(u, true); err != nil {
			t.Errorf("%s should be allowed with allowPrivate: %v", u, err)
		}
	}
	if err := ValidateWebhookURL("https://[64:ff9b::808:808]/", false); err != nil {
		t.Errorf("NAT64 of a public address should be allowed: %v", err)
	}
}

// The dial-time Control hook must refuse the same ranges, so a hostname that
// resolves into them is caught after DNS resolution.
func TestSafeHTTPClientRefusesSpecialRanges(t *testing.T) {
	c := SafeHTTPClient(false)
	for _, u := range []string{"https://0.0.0.1:1/", "https://100.64.0.1:1/", "https://198.18.0.1:1/"} {
		resp, err := c.Get(u)
		if err == nil {
			resp.Body.Close()
			t.Errorf("%s: request should have been refused", u)
			continue
		}
		if !strings.Contains(err.Error(), "non-public address") {
			t.Errorf("%s: want dial-time refusal, got %v", u, err)
		}
	}
}
