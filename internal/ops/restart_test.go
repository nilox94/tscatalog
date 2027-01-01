package ops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/nilox94/tscatalog/internal/catalog"
)

type fakeLocal struct {
	fail  map[string]error
	calls []string
}

func (f *fakeLocal) Restart(_ context.Context, _ *catalog.File, name string, _ io.Writer) error {
	f.calls = append(f.calls, name)
	if err := f.fail[name]; err != nil {
		return err
	}
	return nil
}

type fakePublisher struct {
	calls int
	names []string
	err   error
}

func (f *fakePublisher) Republish(_ context.Context, _ *catalog.File, names []string, _ io.Writer) error {
	f.calls++
	f.names = append(f.names, names...)
	return f.err
}

func sampleCatalog() *catalog.File {
	return &catalog.File{
		Endpoint: "tcp:443",
		Services: []catalog.Service{
			{Name: "web", Local: "http://127.0.0.1:8080"},
			{Name: "api", Local: "http://127.0.0.1:8081"},
			{Name: "local", Local: "http://127.0.0.1:8082", Unpublished: true},
		},
	}
}

func TestRestartAndPublishOrderRepublishesOnlySuccessfulPublished(t *testing.T) {
	cat := sampleCatalog()
	loc := &fakeLocal{fail: map[string]error{"api": errors.New("restart api failed")}}
	pub := &fakePublisher{}
	var out, errw bytes.Buffer
	restarted, err := RestartAndPublish(context.Background(), cat, []string{"web", "api"}, loc, pub, &out, &errw)
	if err == nil || err.Error() != "restart api failed" {
		t.Fatalf("first err %v", err)
	}
	if strings.Join(restarted, ",") != "web" {
		t.Fatalf("restarted %v", restarted)
	}
	if strings.Join(loc.calls, ",") != "web,api" {
		t.Fatalf("restart order %v", loc.calls)
	}
	if pub.calls != 1 || strings.Join(pub.names, ",") != "web" {
		t.Fatalf("republish calls=%d names=%v", pub.calls, pub.names)
	}
	if errw.String() != "restart api failed\n" {
		t.Fatalf("errw %q", errw.String())
	}
}

func TestRestartAndPublishSkipsUnpublishedNeverCallsPublisher(t *testing.T) {
	cat := sampleCatalog()
	loc := &fakeLocal{}
	pub := &fakePublisher{}
	restarted, err := RestartAndPublish(context.Background(), cat, []string{"local"}, loc, pub, io.Discard, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(restarted, ",") != "local" {
		t.Fatalf("restarted %v", restarted)
	}
	if pub.calls != 0 {
		t.Fatalf("publisher called %d times", pub.calls)
	}
}

func TestRestartAndPublishNoRestartsSkipsPublisherReturnsFirstError(t *testing.T) {
	cat := sampleCatalog()
	loc := &fakeLocal{fail: map[string]error{
		"web": errors.New("fail web"),
		"api": errors.New("fail api"),
	}}
	pub := &fakePublisher{}
	restarted, err := RestartAndPublish(context.Background(), cat, []string{"web", "api"}, loc, pub, io.Discard, io.Discard)
	if err == nil || err.Error() != "fail web" {
		t.Fatalf("first err %v", err)
	}
	if restarted != nil {
		t.Fatalf("restarted %v", restarted)
	}
	if pub.calls != 0 {
		t.Fatalf("publisher should not run")
	}
}

func TestRestartAndPublishRepublishErrorWrittenWhenNoEarlierError(t *testing.T) {
	cat := sampleCatalog()
	loc := &fakeLocal{}
	pub := &fakePublisher{err: errors.New("republish blew up")}
	var errw bytes.Buffer
	restarted, err := RestartAndPublish(context.Background(), cat, []string{"web"}, loc, pub, io.Discard, &errw)
	if err == nil || err.Error() != "republish blew up" {
		t.Fatalf("err %v", err)
	}
	if strings.Join(restarted, ",") != "web" {
		t.Fatalf("restarted %v", restarted)
	}
	if errw.String() != "republish blew up\n" {
		t.Fatalf("errw %q", errw.String())
	}
}

func TestRestartAndPublishRestartErrorPrecedesRepublishError(t *testing.T) {
	cat := sampleCatalog()
	loc := &fakeLocal{fail: map[string]error{"web": fmt.Errorf("restart first")}}
	pub := &fakePublisher{err: errors.New("republish second")}
	var errw bytes.Buffer
	_, err := RestartAndPublish(context.Background(), cat, []string{"web"}, loc, pub, io.Discard, &errw)
	if err == nil || err.Error() != "restart first" {
		t.Fatalf("first restart err wins: %v", err)
	}
	if !strings.Contains(errw.String(), "restart first") {
		t.Fatalf("errw %q", errw.String())
	}
}
