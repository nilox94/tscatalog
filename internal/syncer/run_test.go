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

func TestRepublishNamesEmpty(t *testing.T) {
	if err := RepublishNames(context.Background(), sampleCatalog(), nil, io.Discard); err != nil {
		t.Fatal(err)
	}
}