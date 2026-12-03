package localapi

import (
	"net"
	"testing"
)

// Audit run 2 (h-localapi): cloud metadata services are link-local or
// private but must need approval like a remote endpoint.
func TestMetadataAddressesAreNotLocal(t *testing.T) {
	for _, h := range []string{"169.254.169.254", "fd00:ec2::254"} {
		if private(h) || privateIP(net.ParseIP(h)) {
			t.Errorf("%s treated as local", h)
		}
	}
	for _, h := range []string{"169.254.1.1", "fd00::1", "127.0.0.1", "10.0.0.2"} {
		if !private(h) || !privateIP(net.ParseIP(h)) {
			t.Errorf("%s no longer local", h)
		}
	}
}
