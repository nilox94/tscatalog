package syncer

import (
	"context"
	"io"
	"testing"
)

func TestPublishedNames(t *testing.T) {
	cat := sampleCatalog()
	cat.Services[0].Unpublished = true
	out := PublishedNames(cat, []string{"web", "api", "nope"})
	if len(out) != 1 || out[0] != "api" {
		t.Fatalf("published %v", out)
	}
}

func TestRepublishNamesEmptyListReturnsWithoutConfiguredClient(t *testing.T) {
	t.Setenv("TS_API_KEY", "")
	t.Setenv("TS_OAUTH_CLIENT_ID", "")
	if err := RepublishNames(context.Background(), sampleCatalog(), nil, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := RepublishNames(context.Background(), sampleCatalog(), []string{}, io.Discard); err != nil {
		t.Fatal(err)
	}
}
