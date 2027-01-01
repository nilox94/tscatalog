package syncer

import (
	"testing"

	"tailscale.com/client/tailscale/v2"

	"github.com/nilox94/tscatalog/internal/policy"
)

func TestGrantNeedsPrune(t *testing.T) {
	dst := policy.FromCatalog(sampleCatalog()).GrantDst
	if grantNeedsPrune(nil, dst) {
		t.Fatal("nil acl")
	}
	acl := &tailscale.ACL{Grants: []tailscale.Grant{{
		Source:      []string{"autogroup:member"},
		Destination: []string{"svc:web", "svc:gone"},
		IP:          []string{"tcp:443"},
	}}}
	if !grantNeedsPrune(acl, dst) {
		t.Fatal("stale svc in grant")
	}
	acl.Grants[0].Destination = dst
	if grantNeedsPrune(acl, dst) {
		t.Fatal("matching grant needs no prune")
	}
	acl.Grants = append(acl.Grants, tailscale.Grant{
		Destination: []string{"10.0.0.0/8"},
		IP:          []string{"443"},
	})
	if grantNeedsPrune(acl, dst) {
		t.Fatal("non-svc grant ignored when another matches")
	}
	acl.Grants = []tailscale.Grant{{
		Destination: []string{"svc:web"},
		IP:          []string{"8080"},
	}}
	if grantNeedsPrune(acl, dst) {
		t.Fatal("wrong port not a catalog grant")
	}
}
