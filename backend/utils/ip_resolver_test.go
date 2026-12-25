package utils

import (
	"net/netip"
	"testing"
)

func TestIDHashWithPepper(t *testing.T) {
	resolver, err := NewIPResolver("")
	if err != nil {
		t.Fatal(err)
	}

	ip := netip.MustParseAddr("192.168.1.100")
	pepper := []byte("test-secret-pepper")

	hash1 := resolver.Hash(ip, pepper)
	hash2 := resolver.Hash(ip, pepper)

	if hash1 != hash2 {
		t.Fatal("same ip and pepper should generate same hash")
	}

	otherHash := resolver.Hash(ip, []byte("different-pepper"))

	if hash1 == otherHash {
		t.Fatal("different pepper should generates different hashes")
	}

	t.Log("IP hash: ", hash1)
}
