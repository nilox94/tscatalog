package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestServeBuildsHTTPSBackgroundArgv(t *testing.T) {
	var calls [][]string
	c := CLI{Run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
		calls = append(calls, append([]string(nil), args...))
		return nil, nil
	}}
	if err := c.Serve(context.Background(), "svc:web", "tcp:443", "http://127.0.0.1:8080"); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 {
		t.Fatalf("calls %v", calls)
	}
	got := strings.Join(calls[0], " ")
	want := "serve --service=svc:web --https=443 --bg --yes http://127.0.0.1:8080"
	if got != want {
		t.Fatalf("argv %q want %q", got, want)
	}
}

func TestGetConfigUsesServeGetConfigAll(t *testing.T) {
	var argv []string
	cfg := `{"Services":{"svc:web":{"Endpoints":{"tcp:443":"http://127.0.0.1:8080"}}}}`
	out := []byte("Warning: skew\n" + cfg)
	c := CLI{Run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
		argv = append([]string(nil), args...)
		return out, nil
	}}
	got, err := c.GetConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(argv, " ") != "serve get-config --all" {
		t.Fatalf("argv %v", argv)
	}
	if got.Services["svc:web"].Endpoints["tcp:443"] != "http://127.0.0.1:8080" {
		t.Fatalf("mapping %+v", got.Services)
	}
}

func TestEnsureHostTagsSkipsTailscaleUpWhenAlreadyTagged(t *testing.T) {
	status, _ := json.Marshal(map[string]any{
		"Self": map[string]any{"Tags": []string{"tag:server"}},
	})
	var calls [][]string
	c := CLI{Run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
		calls = append(calls, append([]string(nil), args...))
		if args[0] == "status" {
			return status, nil
		}
		return nil, errors.New("unexpected " + strings.Join(args, " "))
	}}
	if err := c.EnsureHostTags(context.Background(), []string{"tag:server"}, false); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0][0] != "status" {
		t.Fatalf("want only status, got %v", calls)
	}
}

func TestEnsureHostTagsResetOnlyWithResetNodeFlag(t *testing.T) {
	statusEmpty, _ := json.Marshal(map[string]any{"Self": map[string]any{"Tags": []string{}}})
	prefs, _ := json.Marshal(debugPrefs{})
	requireAll := "Error: changing settings via 'tailscale up' requires mentioning all non-default flags"
	statusCalls := 0
	var calls [][]string
	run := func(_ context.Context, _ string, args ...string) ([]byte, error) {
		calls = append(calls, append([]string(nil), args...))
		key := strings.Join(args, " ")
		switch {
		case key == "status --json":
			statusCalls++
			return statusEmpty, nil
		case key == "debug prefs":
			return prefs, nil
		case strings.HasPrefix(key, "up "):
			return []byte(requireAll), fmt.Errorf("%s", requireAll)
		default:
			return nil, errors.New("unexpected")
		}
	}
	c := CLI{Run: run}
	if err := c.EnsureHostTags(context.Background(), []string{"tag:server"}, false); err == nil {
		t.Fatal("expected missing-tag error without console approval")
	}
	for _, args := range calls {
		if len(args) >= 2 && args[0] == "up" && args[1] == "--reset" {
			t.Fatalf("must not pass --reset without ResetNode: %v", calls)
		}
	}

	calls = nil
	statusCalls = 0
	statusTagged, _ := json.Marshal(map[string]any{"Self": map[string]any{"Tags": []string{"tag:server"}}})
	run2 := func(_ context.Context, _ string, args ...string) ([]byte, error) {
		calls = append(calls, append([]string(nil), args...))
		key := strings.Join(args, " ")
		switch {
		case key == "status --json":
			statusCalls++
			if statusCalls >= 2 {
				return statusTagged, nil
			}
			return statusEmpty, nil
		case key == "debug prefs":
			return prefs, nil
		case strings.HasPrefix(key, "up --reset"):
			return nil, nil
		case strings.HasPrefix(key, "up "):
			return []byte(requireAll), fmt.Errorf("%s", requireAll)
		default:
			return nil, errors.New("unexpected " + key)
		}
	}
	c2 := CLI{Run: run2}
	if err := c2.EnsureHostTags(context.Background(), []string{"tag:server"}, true); err != nil {
		t.Fatal(err)
	}
	var sawReset bool
	for _, args := range calls {
		if len(args) >= 2 && args[0] == "up" && args[1] == "--reset" {
			sawReset = true
		}
	}
	if !sawReset {
		t.Fatalf("ResetNode should retry with --reset: %v", calls)
	}
}
