package tsapi

import "testing"

func TestApprovalSummary(t *testing.T) {
	if got := ApprovalSummary(nil); got != "(no host advertised)" {
		t.Fatalf("empty %q", got)
	}
	hosts := []ServiceHost{
		{ApprovalLevel: "approved", Configured: "ready"},
		{ApprovalLevel: "", Configured: "draining"},
	}
	got := ApprovalSummary(hosts)
	want := "approved / ready; unknown / draining"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}
