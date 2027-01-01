package policy

import (
	"strings"
	"testing"

	"github.com/tailscale/hujson"
	"tailscale.com/client/tailscale/v2"
)

func TestFromCatalogSkipsTagOwnersWhenHostTagEmpty(t *testing.T) {
	cat := sampleCatalog()
	cat.Access.AutoApproveHost = ""
	d := FromCatalog(cat)
	if d.HostTag != "" {
		t.Fatalf("host tag %q", d.HostTag)
	}
	raw := `{}`
	out, err := Edit(raw, d, false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "tagOwners") || strings.Contains(out, "autoApprovers") {
		t.Fatalf("empty host tag must not touch tagOwners/autoApprovers: %q", out)
	}
	if !strings.Contains(out, "svc:web") {
		t.Fatal("still adds catalog grant destinations")
	}
}

func TestFromCatalogDefaultTagOwnerWhenHostSet(t *testing.T) {
	cat := sampleCatalog()
	cat.Access.TagOwners = nil
	d := FromCatalog(cat)
	if len(d.TagOwners) != 1 || d.TagOwners[0] != defaultTagOwner {
		t.Fatalf("owners %v", d.TagOwners)
	}
}

func TestEditPruneRemovesCatalogGrantWhenNoPublishedServices(t *testing.T) {
	raw := `{"grants":[{"src":["autogroup:member"],"dst":["svc:web"],"ip":["443"]}]}`
	want := FromCatalog(sampleCatalog())
	want.GrantDst = nil
	out, err := Edit(raw, want, true)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "svc:web") {
		t.Fatalf("prune with empty dst drops grant: %s", out)
	}
}

func TestEditDoesNotRewriteNonSvcGrantOnPrune(t *testing.T) {
	raw := `{"grants":[{"src":["*"],"dst":["10.0.0.0/8"],"ip":["443"]}]}`
	want := FromCatalog(sampleCatalog())
	out, err := Edit(raw, want, true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "10.0.0.0/8") {
		t.Fatalf("non-svc grant preserved: %s", out)
	}
}

func TestEditSkipsAddingGrantWhenCatchAllPresent(t *testing.T) {
	raw := `{"grants":[{"src":["*"],"dst":["*"],"ip":["*"]}]}`
	want := FromCatalog(sampleCatalog())
	want.HostTag = ""
	out, err := Edit(raw, want, false)
	if err != nil || out != raw {
		t.Fatalf("catch-all grants unchanged out=%q err=%v", out, err)
	}
}

func TestComputePlanAutoApproversCreateVsUpdate(t *testing.T) {
	want := FromCatalog(sampleCatalog())
	have := &tailscale.ACL{
		AutoApprovers: &tailscale.ACLAutoApprovers{
			Services: map[string][]string{"tag:other": {"tag:other"}},
		},
	}
	p := ComputePlan(want, have)
	var action string
	for _, c := range p.Changes {
		if c.Name == "autoApprovers.services" {
			action = c.Action
		}
	}
	if action != "create" {
		t.Fatalf("missing host key is create, got %q", action)
	}

	have.AutoApprovers.Services["tag:server"] = []string{"tag:legacy"}
	p = ComputePlan(want, have)
	action = ""
	for _, c := range p.Changes {
		if c.Name == "autoApprovers.services" {
			action = c.Action
		}
	}
	if action != "update" {
		t.Fatalf("existing empty approvers list is update, got %q", action)
	}
}

func TestGrantCoversWildcardIP(t *testing.T) {
	grants := []tailscale.Grant{{
		Source:      []string{"autogroup:member"},
		Destination: []string{"svc:web", "svc:api"},
		IP:          []string{"*"},
	}}
	dst := []string{"svc:web", "svc:api"}
	if !grantCovers(grants, []string{"autogroup:member"}, dst, []string{"443"}) {
		t.Fatal("wildcard grant IP should cover 443")
	}
	if !hasCatchAll([]tailscale.Grant{{Source: []string{"*"}, Destination: []string{"*"}, IP: []string{"*"}}}) {
		t.Fatal("src/dst/ip all * is catch-all")
	}
	if hasCatchAll([]tailscale.Grant{{Source: []string{"autogroup:member"}, Destination: []string{"*"}, IP: []string{"*"}}}) {
		t.Fatal("non-wildcard src is not catch-all")
	}
}

func TestEditUnionKeyAddsNewTagOwner(t *testing.T) {
	raw := `{"tagOwners":{"tag:server":["tag:legacy"]}}`
	want := FromCatalog(sampleCatalog())
	out, err := Edit(raw, want, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "tag:legacy") || !strings.Contains(out, defaultTagOwner) {
		t.Fatalf("union owners: %s", out)
	}
}

func TestIPAllowsEmptyGrantIPMeansAnyPort(t *testing.T) {
	if !ipAllows(nil, "443") {
		t.Fatal("empty IP list allows any port check in catch-all detection")
	}
}

func TestFromCatalogKeepsExplicitTagOwners(t *testing.T) {
	cat := sampleCatalog()
	cat.Access.TagOwners = []string{"tag:custom"}
	d := FromCatalog(cat)
	if d.TagOwners[0] != "tag:custom" {
		t.Fatalf("owners %v", d.TagOwners)
	}
}

func TestComputePlanCreateTagOwnersWhenMapMissingKey(t *testing.T) {
	want := FromCatalog(sampleCatalog())
	have := &tailscale.ACL{TagOwners: map[string][]string{"tag:other": {"x"}}}
	p := ComputePlan(want, have)
	for _, c := range p.Changes {
		if c.Name == "tagOwners.tag:server" && c.Action != "create" {
			t.Fatalf("change %+v", c)
		}
	}
}

func TestRewriteCatalogGrantNoopWhenDstAlreadyMatches(t *testing.T) {
	raw := `{"grants":[{"src":["autogroup:member"],"dst":["svc:web","svc:api"],"ip":["443"]}]}`
	want := FromCatalog(sampleCatalog())
	want.HostTag = ""
	out, err := Edit(raw, want, true)
	if err != nil || out != raw {
		t.Fatalf("matching dst unchanged out=%q err=%v", out, err)
	}
}

func TestStringsOfRejectsNonStringElements(t *testing.T) {
	v := hujson.Value{Value: &hujson.Array{Elements: []hujson.Value{
		{Value: hujson.Bool(true)},
	}}}
	if _, ok := stringsOf(v); ok {
		t.Fatal("non-string grant dst must not parse as strings")
	}
}

func TestEditLeavesMalformedGrantDstUntouchedOnPrune(t *testing.T) {
	raw := `{"grants":[{"src":["autogroup:member"],"dst":"svc:web","ip":["443"]}]}`
	want := FromCatalog(sampleCatalog())
	out, err := Edit(raw, want, true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"dst":"svc:web"`) {
		t.Fatalf("non-array dst not rewritten: %s", out)
	}
}
