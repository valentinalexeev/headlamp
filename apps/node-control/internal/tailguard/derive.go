package tailguard

import (
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strconv"
)

const minKey = 16

// deriveBytes is HMAC-SHA256(key, label 0x00 node 0x00 peer 0x00 epoch). Each value has its own
// label, so the
// private key and the preshared key of a peer are independent.
func deriveBytes(key []byte, label, node, peer string, epoch int) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(label))
	for _, part := range []string{node, peer, strconv.Itoa(epoch)} {
		m.Write([]byte{0})
		m.Write([]byte(part))
	}
	return m.Sum(nil)
}

// X25519 clamping masks (RFC 7748).
const (
	clampLow  = 0xf8
	clampHigh = 0x7f
	clampSet  = 0x40
)

// DerivePrivateKey computes the WireGuard private key of one peer on one node at one epoch, clamped
// as X25519 wants, in the base64 form of wg(8). Without ENROLL_SECRET_KEY nobody can compute it,
// and node-control never stores it: it is computed again when the device gets its configuration. A
// key shorter than 16 bytes is an error.
func DerivePrivateKey(key []byte, node, peer string, epoch int) (string, error) {
	if len(key) < minKey {
		return "", errors.New("derived keys need ENROLL_SECRET_KEY of at least 16 bytes")
	}
	b := deriveBytes(key, "tailguard-wg-private", node, peer, epoch)
	// X25519 clamping (RFC 7748): clear the 3 low bits, clear the top bit, set the second top bit.
	b[0] &= clampLow
	b[31] = b[31]&clampHigh | clampSet
	return base64.StdEncoding.EncodeToString(b), nil
}

// DerivePresharedKey computes the WireGuard preshared key of one peer on one node at one epoch.
// Both key kinds
// (derived and the client's own) use it.
func DerivePresharedKey(key []byte, node, peer string, epoch int) (string, error) {
	if len(key) < minKey {
		return "", errors.New("preshared keys need ENROLL_SECRET_KEY of at least 16 bytes")
	}
	return base64.StdEncoding.EncodeToString(
		deriveBytes(key, "tailguard-wg-psk", node, peer, epoch),
	), nil
}

// PublicKey gives the public key of a base64 WireGuard private key.
func PublicKey(private string) (string, error) {
	b, err := base64.StdEncoding.DecodeString(private)
	if err != nil || len(b) != 32 {
		return "", errors.New("not a WireGuard private key")
	}
	k, err := ecdh.X25519().NewPrivateKey(b)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(k.PublicKey().Bytes()), nil
}

// ValidKey reports whether s is a WireGuard key: 32 bytes in standard base64.
func ValidKey(s string) bool {
	b, err := base64.StdEncoding.DecodeString(s)
	return err == nil && len(b) == 32 && base64.StdEncoding.EncodeToString(b) == s
}

// Fingerprint is the short form of a public key that the operator compares with `wg show wg0
// public-key` on the
// node: the first 16 characters of the key.
func Fingerprint(pub string) string {
	if len(pub) < fingerprintLen {
		return pub
	}
	return pub[:fingerprintLen]
}

// fingerprintLen is the length of a key fingerprint in characters.
const fingerprintLen = 16
