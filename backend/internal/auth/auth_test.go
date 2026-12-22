package auth

import (
	"net/netip"
	"testing"
)

func TestNarrower(t *testing.T) {
	pfx := func(in ...string) (out []netip.Prefix) {
		for _, s := range in {
			out = append(out, netip.MustParsePrefix(s))
		}
		return out
	}
	own := pfx("10.1.0.0/16", "2001:db8::/32")
	for _, c := range []struct {
		own, nets []netip.Prefix
		want      bool
	}{
		{nil, nil, true},
		{nil, pfx("0.0.0.0/0"), true},
		{own, nil, false}, // no ranges means any address
		{own, pfx("10.1.2.0/24", "2001:db8:1::/48"), true},
		{own, pfx("10.1.0.0/16"), true},
		{own, pfx("10.0.0.0/8"), false},
		{own, pfx("10.1.2.0/24", "192.0.2.1/32"), false},
	} {
		if got := (&Principal{AllowedNets: c.own}).Narrower(c.nets); got != c.want {
			t.Errorf("own %v, nets %v: got %v", c.own, c.nets, got)
		}
	}
}
