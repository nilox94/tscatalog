package host

import (
	"context"
	"errors"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// script is a fake tailscale CLI. Each call is recorded; reply decides the
// answer from the argv.
type script struct {
	calls [][]string
	reply func(args []string) ([]byte, error)
}

func (s *script) cli() CLI {
	return CLI{Run: func(_ context.Context, bin string, args ...string) ([]byte, error) {
		s.calls = append(s.calls, append([]string{bin}, args...))
		if s.reply == nil {
			return nil, nil
		}
		return s.reply(args)
	}}
}

func (s *script) argv(i int) string { return strings.Join(s.calls[i][1:], " ") }

func ok(out string) func([]string) ([]byte, error) {
	return func([]string) ([]byte, error) { return []byte(out), nil }
}

func TestCLIRunsConfiguredBinaryElseTailscale(t *testing.T) {
	var s script
	_ = s.cli().Advertise(context.Background(), "svc:web")
	c := s.cli()
	c.Bin = "/opt/ts/tailscale"
	_ = c.Drain(context.Background(), "svc:web")
	if s.calls[0][0] != "tailscale" || s.calls[1][0] != "/opt/ts/tailscale" {
		t.Fatalf("bins %q %q", s.calls[0][0], s.calls[1][0])
	}
}

func TestServeRejectsEndpointsThatAreNotTCPPortsWithoutCallingTailscale(t *testing.T) {
	for _, ep := range []string{"", "443", "tcp:", "udp:443", "https:443"} {
		var s script
		err := s.cli().Serve(context.Background(), "svc:web", ep, "http://127.0.0.1:8080")
		if err == nil || !strings.Contains(err.Error(), "want tcp:<port>") {
			t.Errorf("Serve(%q) err %v", ep, err)
		}
		if err := s.cli().Clear(context.Background(), "svc:web", ep); err == nil {
			t.Errorf("Clear(%q) accepted", ep)
		}
		if len(s.calls) != 0 {
			t.Errorf("endpoint %q reached tailscale: %v", ep, s.calls)
		}
	}
}

func TestServePropagatesTailscaleFailure(t *testing.T) {
	boom := errors.New("serve denied")
	s := script{reply: func([]string) ([]byte, error) { return nil, boom }}
	if err := s.cli().Serve(context.Background(), "svc:web", "tcp:443", "http://127.0.0.1:8080"); !errors.Is(err, boom) {
		t.Fatalf("err %v", err)
	}
}

func TestAdvertiseDrainAndClearArgv(t *testing.T) {
	var s script
	c := s.cli()
	ctx := context.Background()
	if err := c.Advertise(ctx, "svc:web"); err != nil {
		t.Fatal(err)
	}
	if err := c.Drain(ctx, "svc:web"); err != nil {
		t.Fatal(err)
	}
	if err := c.Clear(ctx, "svc:web", "tcp:8443"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"serve advertise svc:web",
		"serve drain svc:web",
		"serve --service=svc:web --https=8443 off",
	}
	for i, w := range want {
		if got := s.argv(i); got != w {
			t.Errorf("call %d: %q want %q", i, got, w)
		}
	}
}

func TestAdvertiseAndDrainReturnTailscaleError(t *testing.T) {
	boom := errors.New("not a host")
	s := script{reply: func([]string) ([]byte, error) { return nil, boom }}
	c := s.cli()
	if err := c.Advertise(context.Background(), "svc:web"); !errors.Is(err, boom) {
		t.Errorf("advertise %v", err)
	}
	if err := c.Drain(context.Background(), "svc:web"); !errors.Is(err, boom) {
		t.Errorf("drain %v", err)
	}
	if err := c.Clear(context.Background(), "svc:web", "tcp:443"); !errors.Is(err, boom) {
		t.Errorf("clear %v", err)
	}
}

func TestGetConfigWithoutServicesIsAnEmptyMapNotNil(t *testing.T) {
	s := script{reply: ok("{}")}
	cfg, err := s.cli().GetConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Services == nil || len(cfg.Services) != 0 {
		t.Fatalf("services %#v", cfg.Services)
	}
}

func TestGetConfigErrors(t *testing.T) {
	boom := errors.New("daemon down")
	s := script{reply: func([]string) ([]byte, error) { return nil, boom }}
	if _, err := s.cli().GetConfig(context.Background()); !errors.Is(err, boom) {
		t.Errorf("runner error lost: %v", err)
	}
	s = script{reply: ok("not json")}
	if _, err := s.cli().GetConfig(context.Background()); err == nil || !strings.Contains(err.Error(), "parse serve config") {
		t.Errorf("bad json: %v", err)
	}
}

func TestMagicDNSSuffix(t *testing.T) {
	cases := []struct {
		name, out, want string
	}{
		{"top level", `{"MagicDNSSuffix":"a.ts.net"}`, "a.ts.net"},
		{"current tailnet", `{"CurrentTailnet":{"MagicDNSSuffix":"b.ts.net"}}`, "b.ts.net"},
		{"top level wins", `{"MagicDNSSuffix":"a.ts.net","CurrentTailnet":{"MagicDNSSuffix":"b.ts.net"}}`, "a.ts.net"},
		{"client skew warning first", "Warning: client version != tailscaled\n" + `{"MagicDNSSuffix":"c.ts.net"}`, "c.ts.net"},
		{"none", `{}`, ""},
	}
	for _, tc := range cases {
		s := script{reply: ok(tc.out)}
		got, err := s.cli().MagicDNS(context.Background())
		if err != nil || got.Suffix != tc.want {
			t.Errorf("%s: %q, %v want %q", tc.name, got.Suffix, err, tc.want)
		}
		if s.argv(0) != "status --json" {
			t.Errorf("%s: argv %q", tc.name, s.argv(0))
		}
	}
}

func TestMagicDNSErrors(t *testing.T) {
	boom := errors.New("daemon down")
	s := script{reply: func([]string) ([]byte, error) { return nil, boom }}
	if _, err := s.cli().MagicDNS(context.Background()); !errors.Is(err, boom) {
		t.Errorf("runner error lost: %v", err)
	}
	s = script{reply: ok("garbage")}
	if _, err := s.cli().MagicDNS(context.Background()); err == nil {
		t.Error("garbage status accepted")
	}
}

func TestJSONPayloadDropsCLIWarningsBeforeTheJSON(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"object after warning", "Warning: skew\n{\"a\":1}", `{"a":1}`},
		{"array after warning", "Warning: skew\n[1,2]", `[1,2]`},
		{"object preferred over a bracket in the warning", "warn [x]\n{\"a\":1}", `{"a":1}`},
		{"no json is trimmed and passed on", "  no json here  \n", "no json here"},
	}
	for _, tc := range cases {
		if got := string(jsonPayload([]byte(tc.in))); got != tc.want {
			t.Errorf("%s: %q want %q", tc.name, got, tc.want)
		}
	}
}

func TestDefaultRunnerErrorCarriesArgsAndOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs sh")
	}
	out, err := defaultRunner(context.Background(), "sh", "-c", "echo out-line; exit 3")
	if err == nil {
		t.Fatal("non-zero exit accepted")
	}
	if !strings.Contains(err.Error(), "out-line") || !strings.Contains(err.Error(), "-c echo out-line; exit 3") {
		t.Errorf("error lacks argv or output: %v", err)
	}
	if !strings.Contains(string(out), "out-line") {
		t.Errorf("output dropped: %q", out)
	}
	if out, err := defaultRunner(context.Background(), "sh", "-c", "echo fine"); err != nil || strings.TrimSpace(string(out)) != "fine" {
		t.Errorf("success: %q %v", out, err)
	}
}

func TestSelfTagsReadsAppliedTagsFromStatus(t *testing.T) {
	s := script{reply: ok(`{"Self":{"Tags":["tag:a","tag:b"]}}`)}
	got, err := s.cli().SelfTags(context.Background())
	if err != nil || !reflect.DeepEqual(got, []string{"tag:a", "tag:b"}) {
		t.Fatalf("%v %v", got, err)
	}
	if s.argv(0) != "status --json" {
		t.Fatalf("argv %q", s.argv(0))
	}
	s = script{reply: ok(`nope`)}
	if _, err := s.cli().SelfTags(context.Background()); err == nil || !strings.Contains(err.Error(), "parse tailscale status") {
		t.Fatalf("bad status: %v", err)
	}
	boom := errors.New("down")
	s = script{reply: func([]string) ([]byte, error) { return nil, boom }}
	if _, err := s.cli().SelfTags(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("runner error lost: %v", err)
	}
}
