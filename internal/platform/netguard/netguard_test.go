package netguard

import (
	"context"
	"net/netip"
	"testing"
)

func TestRestrictedRejectsNonPublicAddresses(t *testing.T) {
	for _, value := range []string{
		"127.0.0.1", "10.0.0.1", "172.16.0.1", "192.168.1.1", "169.254.1.1",
		"100.64.0.1", "0.0.0.0", "::1", "fc00::1", "fe80::1", "::ffff:10.0.0.1",
		"64:ff9b::1", "2002::1",
	} {
		if address := netip.MustParseAddr(value); !Restricted(address) {
			t.Fatalf("%s must be restricted", value)
		}
	}
	for _, value := range []string{"8.8.8.8", "1.1.1.1", "2606:4700:4700::1111"} {
		if address := netip.MustParseAddr(value); Restricted(address) {
			t.Fatalf("%s must be public", value)
		}
	}
}

func TestResolveHonoursPrivateNetworkPermission(t *testing.T) {
	ctx := context.Background()
	if _, err := Resolve(ctx, "127.0.0.1", false); err == nil {
		t.Fatal("a loopback address was resolved without permission")
	}
	addresses, err := Resolve(ctx, "127.0.0.1", true)
	if err != nil || len(addresses) == 0 {
		t.Fatalf("allowed resolve error=%v addresses=%v", err, addresses)
	}
}
