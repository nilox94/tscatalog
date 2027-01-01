package lifecycle

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/nilox94/tscatalog/internal/catalog"
)

func TestFormatHTTPExact(t *testing.T) {
	if formatHTTP(200, nil) != "200" {
		t.Fatalf("200: %q", formatHTTP(200, nil))
	}
	if formatHTTP(0, context.DeadlineExceeded) != "timeout" {
		t.Fatalf("deadline: %q", formatHTTP(0, context.DeadlineExceeded))
	}
}

func TestMatchHTTPExpectList(t *testing.T) {
	if !matchHTTP(401, nil, []int{401, 200}) {
		t.Fatal("401 in expect list")
	}
	if matchHTTP(502, nil, []int{200}) {
		t.Fatal("502 not in single-code expect")
	}
	if matchHTTP(0, context.Canceled, []int{200}) {
		t.Fatal("error with code 0 never matches")
	}
}

func TestValueOKRules(t *testing.T) {
	cases := []struct {
		value  string
		expect []int
		ok     bool
	}{
		{"down", nil, false},
		{"error", nil, false},
		{"timeout", nil, false},
		{"refused", nil, false},
		{"tcp", nil, true},
		{"skip", nil, true},
		{"200", nil, true},
		{"399", nil, true},
		{"400", nil, false},
		{"302", []int{200}, false},
		{"302", []int{302, 200}, true},
		{"nope", nil, false},
	}
	for _, tc := range cases {
		if got := ValueOK(tc.value, tc.expect); got != tc.ok {
			t.Fatalf("ValueOK(%q, %v) = %v want %v", tc.value, tc.expect, got, tc.ok)
		}
	}
}

func TestLocalHealthyIgnoresPublicAndApproval(t *testing.T) {
	s := catalog.Service{
		Name:  "web",
		Local: "http://127.0.0.1:8080",
		Check: catalog.Check{Path: "/health", Expect: []int{200}},
	}
	rep := Report{Bind: ":8080", Local: "200", Public: "unknown", Host: "not-approved / ready", OK: false}
	if !LocalHealthy(s, rep) {
		t.Fatalf("local HTTP 200 should be healthy despite public/approval: %+v", rep)
	}
	if LocalHealthy(s, Report{Bind: "down", Local: "down"}) {
		t.Fatal("bind down should not be healthy")
	}
	tcpOnly := catalog.Service{Name: "redis", Local: "http://127.0.0.1:6379"}
	if !LocalHealthy(tcpOnly, Report{Bind: ":6379", Local: "tcp"}) {
		t.Fatal("tcp-only service needs Local tcp")
	}
	if LocalHealthy(tcpOnly, Report{Bind: ":6379", Local: "200"}) {
		t.Fatal("tcp-only service rejects HTTP probe cell")
	}
}

func TestProbeLocalHTTPOKSkipsPublicWhenUnpublished(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	s := catalog.Service{
		Name:        "web",
		Local:       "http://" + u.Host,
		Unpublished: true,
		Check:       catalog.Check{Path: "/health", Expect: []int{200}, Public: []int{200}},
	}
	r := Probe(context.Background(), s, "", "")
	want := Report{
		Name:   "web",
		Bind:   ":" + u.Port(),
		Local:  "200",
		Public: "skip",
		Host:   "-",
		URL:    "",
		OK:     true,
	}
	if r != want {
		t.Fatalf("got %+v want %+v", r, want)
	}
}

func TestProbePublishedPublicUnknownWithoutBaseOrApproval(t *testing.T) {
	s := catalog.Service{Name: "web", Local: "http://127.0.0.1:9", Check: catalog.Check{Expect: []int{200}}}
	r := Probe(context.Background(), s, "", "(approval unavailable)")
	if r.OK || r.Public != "unknown" || r.Host != "(approval unavailable)" {
		t.Fatalf("approval unavailable: %+v", r)
	}
	r = Probe(context.Background(), s, "", "")
	if r.OK || r.Public != "unknown" || r.Host != "-" {
		t.Fatalf("empty base: %+v", r)
	}
}

func TestProbeNotApprovedFailsEvenWhenChecksPass(t *testing.T) {
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer local.Close()
	public := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer public.Close()
	lu, err := url.Parse(local.URL)
	if err != nil {
		t.Fatal(err)
	}
	s := catalog.Service{
		Name:  "web",
		Local: "http://" + lu.Host,
		Check: catalog.Check{Expect: []int{200}, Public: []int{200}},
	}
	r := Probe(context.Background(), s, public.URL, "not-approved / draining")
	if r.OK || r.Local != "200" || r.Public != "200" {
		t.Fatalf("checks run but host not approved: %+v", r)
	}
}

func TestProbeLocalBindDown(t *testing.T) {
	s := catalog.Service{
		Name:  "web",
		Local: "http://127.0.0.1:1",
	}
	r := Probe(context.Background(), s, "", "")
	if r.OK || r.Bind != "down" || r.Local != "down" || r.Host != "-" {
		t.Fatalf("%+v", r)
	}
}

func TestProbeDoesNotFollowRedirects(t *testing.T) {
	inner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "fail", http.StatusInternalServerError)
	}))
	defer inner.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, inner.URL, http.StatusFound)
	}))
	defer redirector.Close()
	u, err := url.Parse(redirector.URL)
	if err != nil {
		t.Fatal(err)
	}
	s := catalog.Service{
		Name:  "web",
		Local: "http://" + u.Host,
		Check: catalog.Check{Path: "/", Expect: []int{200}},
	}
	r := Probe(context.Background(), s, "", "")
	if r.Local != "302" || r.OK {
		t.Fatalf("redirect should surface 302 and fail 200 expect: %+v", r)
	}
}

func TestProbePublishedPublicChecksHTTPS(t *testing.T) {
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer local.Close()
	public := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer public.Close()
	lu, err := url.Parse(local.URL)
	if err != nil {
		t.Fatal(err)
	}
	s := catalog.Service{
		Name:  "web",
		Local: "http://" + lu.Host,
		Check: catalog.Check{Expect: []int{200}, Public: []int{401}},
	}
	r := Probe(context.Background(), s, public.URL, "approved / ready")
	if !r.OK || r.Public != "401" || r.Bind != ":"+lu.Port() {
		t.Fatalf("%+v", r)
	}
}

func TestLocalReadyTCPWhenNoHTTPExpect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	s := catalog.Service{Name: "web", Local: "http://" + u.Host}
	if !LocalReady(context.Background(), s) {
		t.Fatal("open port should be ready with empty expect")
	}
}

func TestProbePublicUnknownWhenHostSummaryIsDash(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	s := catalog.Service{Name: "web", Local: "http://" + u.Host}
	r := Probe(context.Background(), s, "https://pub.example", "-")
	if r.Public != "unknown" || r.OK {
		t.Fatalf("%+v", r)
	}
}

func TestMatchHTTPRejectsErrorsEvenWithStatusCode(t *testing.T) {
	if matchHTTP(200, context.Canceled, []int{200}) {
		t.Fatal("err must fail match")
	}
	if matchHTTP(0, nil, []int{200}) {
		t.Fatal("zero code must fail")
	}
}

func TestFormatHTTPLowercaseTimeoutSubstring(t *testing.T) {
	if formatHTTP(0, errors.New("request timeout while waiting")) != "timeout" {
		t.Fatal(formatHTTP(0, errors.New("request timeout while waiting")))
	}
}

func TestFormatHTTPRefusedAndUnknownError(t *testing.T) {
	if formatHTTP(0, errors.New("connection refused")) != "refused" {
		t.Fatal(formatHTTP(0, errors.New("connection refused")))
	}
	if formatHTTP(0, errors.New("boom")) != "error" {
		t.Fatal(formatHTTP(0, errors.New("boom")))
	}
}

func TestLocalReadyHTTPExpect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ready" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	s := catalog.Service{
		Name:  "web",
		Local: "http://" + u.Host,
		Check: catalog.Check{Path: "/ready", Expect: []int{204}},
	}
	if !LocalReady(context.Background(), s) {
		t.Fatal("204 should satisfy expect")
	}
}
