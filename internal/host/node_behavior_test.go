package host

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

const (
	statusNoTags = `{"Self":{"Tags":[]}}`
	statusServer = `{"Self":{"Tags":["tag:server"]}}`
	needAllFlags = "Error: changing settings via 'tailscale up' requires mentioning all non-default flags"
)

// node fakes a tailscaled whose tags change once `up` succeeds.
type node struct {
	script
	tags      string                  // status JSON now
	tagsAfter string                  // status JSON after a successful up
	prefs     string                  // debug prefs JSON
	upErr     func(args string) error // nil: up succeeds
	ups       []string
}

func newNode(prefs string) *node {
	n := &node{tags: statusNoTags, tagsAfter: statusServer, prefs: prefs}
	n.reply = func(args []string) ([]byte, error) {
		key := strings.Join(args, " ")
		switch {
		case key == "status --json":
			return []byte(n.tags), nil
		case key == "debug prefs":
			return []byte(n.prefs), nil
		case args[0] == "up":
			n.ups = append(n.ups, key)
			if n.upErr != nil {
				if err := n.upErr(key); err != nil {
					return []byte(err.Error()), err
				}
			}
			n.tags = n.tagsAfter
			return nil, nil
		}
		return nil, errors.New("unexpected " + key)
	}
	return n
}

func TestEnsureHostTagsWithNothingWantedNeverTouchesTailscale(t *testing.T) {
	var s script
	if err := s.cli().EnsureHostTags(context.Background(), nil, true); err != nil {
		t.Fatal(err)
	}
	if len(s.calls) != 0 {
		t.Fatalf("calls %v", s.calls)
	}
}

func TestEnsureHostTagsAddsWantedTagsToThoseAlreadyAdvertised(t *testing.T) {
	n := newNode(`{"AdvertiseTags":["tag:macos"]}`)
	if err := n.cli().EnsureHostTags(context.Background(), []string{"tag:server"}, false); err != nil {
		t.Fatal(err)
	}
	want := []string{"up --advertise-tags=tag:macos,tag:server"}
	if !reflect.DeepEqual(n.ups, want) {
		t.Fatalf("ups %v want %v", n.ups, want)
	}
}

func TestEnsureHostTagsKeepsTheNodesNonDefaultSettingsOnUp(t *testing.T) {
	n := newNode(`{"RouteAll":true,"ShieldsUp":true,"RunSSH":true,"AdvertiseRoutes":["10.0.0.0/24"]}`)
	if err := n.cli().EnsureHostTags(context.Background(), []string{"tag:server"}, false); err != nil {
		t.Fatal(err)
	}
	want := "up --advertise-tags=tag:server --accept-routes --advertise-routes=10.0.0.0/24 --shields-up --ssh"
	if len(n.ups) != 1 || n.ups[0] != want {
		t.Fatalf("ups %v\nwant %q", n.ups, want)
	}
}

func TestEnsureHostTagsWantsAllTagsNotJustOne(t *testing.T) {
	n := newNode(`{}`)
	n.tags = `{"Self":{"Tags":["tag:a"]}}`
	n.tagsAfter = `{"Self":{"Tags":["tag:a","tag:b"]}}`
	if err := n.cli().EnsureHostTags(context.Background(), []string{"tag:a", "tag:b"}, false); err != nil {
		t.Fatal(err)
	}
	if len(n.ups) != 1 {
		t.Fatalf("one tag missing must still trigger up: %v", n.ups)
	}
}

func TestEnsureHostTagsReportsConsoleApprovalWhenTagsNeverApply(t *testing.T) {
	n := newNode(`{}`)
	n.tagsAfter = statusNoTags
	err := n.cli().EnsureHostTags(context.Background(), []string{"tag:server", "tag:web"}, false)
	if err == nil {
		t.Fatal("unapplied tags accepted")
	}
	for _, part := range []string{"tag:server,tag:web", "admin console", "tagOwners"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error %q lacks %q", err, part)
		}
	}
}

func TestEnsureHostTagsStopsBeforeUpWhenStatusOrPrefsFail(t *testing.T) {
	boom := errors.New("daemon down")
	n := newNode(`{}`)
	base := n.reply
	n.reply = func(args []string) ([]byte, error) {
		if strings.Join(args, " ") == "status --json" {
			return nil, boom
		}
		return base(args)
	}
	if err := n.cli().EnsureHostTags(context.Background(), []string{"tag:server"}, false); !errors.Is(err, boom) {
		t.Fatalf("status failure: %v", err)
	}
	if len(n.ups) != 0 {
		t.Fatalf("up ran: %v", n.ups)
	}

	n = newNode(`not json`)
	err := n.cli().EnsureHostTags(context.Background(), []string{"tag:server"}, false)
	if err == nil || !strings.Contains(err.Error(), "parse tailscale prefs") {
		t.Fatalf("bad prefs: %v", err)
	}
	if len(n.ups) != 0 {
		t.Fatalf("up ran with unknown prefs: %v", n.ups)
	}

	n = newNode(`{}`)
	base = n.reply
	n.reply = func(args []string) ([]byte, error) {
		if strings.Join(args, " ") == "debug prefs" {
			return nil, boom
		}
		return base(args)
	}
	if err := n.cli().EnsureHostTags(context.Background(), []string{"tag:server"}, false); !errors.Is(err, boom) {
		t.Fatalf("prefs failure: %v", err)
	}
}

func TestEnsureHostTagsRetriesWithTheCommandTailscaleSuggests(t *testing.T) {
	n := newNode(`{}`)
	suggested := "tailscale up --advertise-tags=tag:server --accept-routes"
	n.upErr = func(args string) error {
		if strings.Contains(args, "--accept-routes") {
			return nil
		}
		return fmt.Errorf("%s\n\n\t%s\n", needAllFlags, suggested)
	}
	if err := n.cli().EnsureHostTags(context.Background(), []string{"tag:server"}, false); err != nil {
		t.Fatal(err)
	}
	want := []string{"up --advertise-tags=tag:server", "up --advertise-tags=tag:server --accept-routes"}
	if !reflect.DeepEqual(n.ups, want) {
		t.Fatalf("ups %v want %v", n.ups, want)
	}
}

func TestEnsureHostTagsResetRetryRepeatsTheRequestedTags(t *testing.T) {
	n := newNode(`{}`)
	n.upErr = func(args string) error {
		if strings.HasPrefix(args, "up --reset") {
			return nil
		}
		return errors.New(needAllFlags)
	}
	if err := n.cli().EnsureHostTags(context.Background(), []string{"tag:server"}, true); err != nil {
		t.Fatal(err)
	}
	want := []string{"up --advertise-tags=tag:server", "up --reset --advertise-tags=tag:server"}
	if !reflect.DeepEqual(n.ups, want) {
		t.Fatalf("ups %v want %v", n.ups, want)
	}
}

func TestEnsureHostTagsDropsLANAccessFlagTailscaleRefuses(t *testing.T) {
	n := newNode(`{"ExitNodeIP":"100.1.2.3","ExitNodeAllowLANAccess":true}`)
	n.upErr = func(args string) error {
		if strings.Contains(args, "--exit-node-allow-lan-access") {
			return errors.New("invalid: exit-node-allow-lan-access requires an exit node")
		}
		return nil
	}
	if err := n.cli().EnsureHostTags(context.Background(), []string{"tag:server"}, false); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"up --advertise-tags=tag:server --exit-node-allow-lan-access",
		"up --advertise-tags=tag:server",
	}
	if !reflect.DeepEqual(n.ups, want) {
		t.Fatalf("ups %v want %v", n.ups, want)
	}
}

func TestEnsureHostTagsFailureNamesTheTagsAndKeepsTheCause(t *testing.T) {
	n := newNode(`{}`)
	boom := errors.New("up exploded")
	n.upErr = func(string) error { return boom }
	err := n.cli().EnsureHostTags(context.Background(), []string{"tag:server"}, true)
	if err == nil || !strings.Contains(err.Error(), "request node tags tag:server") || !strings.Contains(err.Error(), "up exploded") {
		t.Fatalf("err %v", err)
	}
	if len(n.ups) != 1 {
		t.Fatalf("a plain failure must not be retried with --reset: %v", n.ups)
	}
}

func TestUpArgsFromPrefs(t *testing.T) {
	exit := []string{"0.0.0.0/0", "::/0"}
	cases := []struct {
		name  string
		prefs debugPrefs
		want  string
	}{
		{"defaults", debugPrefs{}, "--advertise-tags=T"},
		{"exit node routes become the exit-node flag", debugPrefs{AdvertiseRoutes: exit}, "--advertise-tags=T --advertise-exit-node"},
		{"one default route is a plain route", debugPrefs{AdvertiseRoutes: []string{"0.0.0.0/0"}}, "--advertise-tags=T --advertise-routes=0.0.0.0/0"},
		{"subnet plus exit routes is an exit node only", debugPrefs{AdvertiseRoutes: append([]string{"10.0.0.0/8"}, exit...)}, "--advertise-tags=T --advertise-exit-node"},
		{"lan access needs an exit node id", debugPrefs{ExitNodeAllowLANAccess: true, ExitNodeID: "n123"}, "--advertise-tags=T --exit-node-allow-lan-access"},
		{"lan access without an exit node is dropped", debugPrefs{ExitNodeAllowLANAccess: true, ExitNodeIP: "  "}, "--advertise-tags=T"},
		{"everything", debugPrefs{RouteAll: true, ShieldsUp: true, RunSSH: true}, "--advertise-tags=T --accept-routes --shields-up --ssh"},
	}
	for _, tc := range cases {
		got := strings.Join(upArgsFromPrefs(tc.prefs, "T"), " ")
		if got != tc.want {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, tc.want)
		}
	}
}

func TestDropFlagRemovesBareAndValuedFormsOnly(t *testing.T) {
	in := []string{"--a", "--drop", "--drop=1", "--dropper", "--b=2"}
	got := dropFlag(in, "--drop")
	want := []string{"--a", "--dropper", "--b=2"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	if len(in) != 5 || in[1] != "--drop" {
		t.Fatalf("input mutated: %v", in)
	}
}

func TestUnionStringsKeepsOrderDedupesAndPrefixesTags(t *testing.T) {
	cases := []struct {
		have, add, want []string
	}{
		{[]string{"tag:a"}, []string{"b", "tag:a", " tag:c ", "", "  "}, []string{"tag:a", "tag:b", "tag:c"}},
		{nil, nil, nil},
		{[]string{"tag:a"}, []string{"a"}, []string{"tag:a"}},
	}
	for _, tc := range cases {
		got := unionStrings(tc.have, tc.add)
		if len(got) == 0 && len(tc.want) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("union(%v,%v) = %v want %v", tc.have, tc.add, got, tc.want)
		}
	}
	have := []string{"tag:a"}
	_ = unionStrings(have, []string{"b"})
	if len(have) != 1 {
		t.Fatalf("input mutated: %v", have)
	}
}

func TestExtractSuggestedUpIgnoresOutputWithoutASuggestion(t *testing.T) {
	if got := extractSuggestedUp("Error: something else\nnothing to see"); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestEnsureHostTagsChecksTagsAgainAfterUpAndReportsStatusFailure(t *testing.T) {
	n := newNode(`{}`)
	boom := errors.New("status gone")
	statuses := 0
	base := n.reply
	n.reply = func(args []string) ([]byte, error) {
		if strings.Join(args, " ") == "status --json" {
			statuses++
			if statuses == 2 {
				return nil, boom
			}
		}
		return base(args)
	}
	if err := n.cli().EnsureHostTags(context.Background(), []string{"tag:server"}, false); !errors.Is(err, boom) {
		t.Fatalf("err %v", err)
	}
	if len(n.ups) != 1 {
		t.Fatalf("ups %v", n.ups)
	}
}
