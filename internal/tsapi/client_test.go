package tsapi

import (
	"strings"
	"testing"
)

func TestNewClientRequiresCredential(t *testing.T) {
	t.Setenv("TS_API_KEY", "")
	t.Setenv("TS_OAUTH_CLIENT_ID", "")
	t.Setenv("TS_OAUTH_CLIENT_SECRET", "")
	if _, err := NewClient(); err == nil || err.Error() != "set TS_API_KEY (or OAuth client id/secret)" {
		t.Fatalf("err %v", err)
	}
}

func TestNewClientPrefersCompleteOAuthOverAPIKey(t *testing.T) {
	t.Setenv("TS_API_KEY", "tskey-ignored")
	t.Setenv("TS_OAUTH_CLIENT_ID", "cid")
	t.Setenv("TS_OAUTH_CLIENT_SECRET", "sec")
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if c.APIKey != "" {
		t.Fatalf("api key should be empty when OAuth configured, got %q", c.APIKey)
	}
	if c.Auth == nil {
		t.Fatal("expected OAuth auth")
	}
}

func TestNewClientRejectsPartialOAuth(t *testing.T) {
	t.Setenv("TS_API_KEY", "")
	t.Setenv("TS_OAUTH_CLIENT_ID", "only-id")
	t.Setenv("TS_OAUTH_CLIENT_SECRET", "")
	if _, err := NewClient(); err == nil || !strings.Contains(err.Error(), "set both TS_OAUTH_CLIENT_ID") {
		t.Fatalf("err %v", err)
	}
}
