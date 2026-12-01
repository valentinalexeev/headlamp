package tailguard

import (
	"encoding/base64"
	"errors"
	"net/netip"
	"testing"
)

var testKey = []byte("0123456789abcdef0123456789abcdef")

func TestDeriveIsStableAndSeparate(t *testing.T) {
	a, err := DerivePrivateKey(testKey, "tg1", "p1", 1)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := DerivePrivateKey(testKey, "tg1", "p1", 1)
	if a != again {
		t.Fatal("derivation is not stable")
	}
	for _, other := range [][3]any{{"tg2", "p1", 1}, {"tg1", "p2", 1}, {"tg1", "p1", 2}} {
		b, _ := DerivePrivateKey(testKey, other[0].(string), other[1].(string), other[2].(int))
		if b == a {
			t.Fatalf("%v gives the same key", other)
		}
	}
	raw, _ := base64.StdEncoding.DecodeString(a)
	if raw[0]&7 != 0 || raw[31]&128 != 0 || raw[31]&64 == 0 {
		t.Fatal("private key is not clamped")
	}
	psk, _ := DerivePresharedKey(testKey, "tg1", "p1", 1)
	if psk == a || !ValidKey(psk) || !ValidKey(a) {
		t.Fatal("preshared key must be a separate valid key")
	}
	pub, err := PublicKey(a)
	if err != nil || !ValidKey(pub) || pub == a {
		t.Fatalf("public key %q, err %v", pub, err)
	}
	if _, err := DerivePrivateKey([]byte("short"), "tg1", "p1", 1); err == nil {
		t.Fatal("short key accepted")
	}
}

// The public key of a known private key, from RFC 7748 section 6.1 (Alice).
func TestPublicKeyVector(t *testing.T) {
	priv := "dwdtCnMYpX08FsFyUbJmRd9ML4frwJkqsXf7pR25LCo="
	want := "hSDwCYkwp1R0i33ctD73Wg2/Og0mOBr066SpjqqbTmo="
	if got, err := PublicKey(priv); err != nil || got != want {
		t.Fatalf("got %q, err %v", got, err)
	}
}

func TestValidKey(t *testing.T) {
	for s, want := range map[string]bool{
		"hSDwCYkwp1R0i33ctD73Wg2/Og0mOBr066SpjqqbTmo=": true,
		"hSDwCYkwp1R0i33ctD73Wg2/Og0mOBr066SpjqqbTm=":  false,
		"":    false,
		"abc": false,
	} {
		if ValidKey(s) != want {
			t.Errorf("ValidKey(%q) != %v", s, want)
		}
	}
}

func TestNextAddress(t *testing.T) {
	pfx := netip.MustParsePrefix("10.66.0.0/29") // .2 to .6 for clients
	used := []string{}
	for _, want := range []string{"10.66.0.2/32", "10.66.0.3/32", "10.66.0.4/32", "10.66.0.5/32", "10.66.0.6/32"} {
		got, err := nextAddress(pfx, used)
		if err != nil || got != want {
			t.Fatalf("got %q, err %v, want %q", got, err, want)
		}
		used = append(used, got)
	}
	if _, err := nextAddress(pfx, used); !errors.Is(err, errFull) {
		t.Fatalf("full network: err %v", err)
	}
	if got, _ := nextAddress(pfx, []string{"10.66.0.3/32"}); got != "10.66.0.2/32" {
		t.Fatalf("a free address is not reused: %q", got)
	}
	if got, _ := nextAddress(netip.MustParsePrefix("fd00:66::/120"), nil); got != "fd00:66::2/128" {
		t.Fatalf("IPv6: %q", got)
	}
	if hostCount(netip.MustParsePrefix("10.0.0.0/31")) != 0 ||
		hostCount(netip.MustParsePrefix("10.0.0.0/32")) != 0 {
		t.Fatal("a /31 or /32 has no room for clients")
	}
}
