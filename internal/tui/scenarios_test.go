package tui

import (
	tea "charm.land/bubbletea/v2"
	"context"
	"strings"
	"testing"

	"github.com/nilox94/tscatalog/internal/catalog"
	"github.com/nilox94/tscatalog/internal/composeclient"
	"github.com/nilox94/tscatalog/internal/lifecycle"
)

func TestNewModelNilContextAndCatalog(t *testing.T) {
	got := newModel(nil, nil, nil, nil)
	if got.ctx == nil {
		t.Fatal("nil ctx should become non-nil background")
	}
	if got.rows != nil {
		t.Fatalf("nil catalog rows %v", got.rows)
	}
	if got.selected != "" {
		t.Fatalf("selected %q", got.selected)
	}
}

func TestStalePreparedMsgDoesNotStartProbes(t *testing.T) {
	loader := &countingLoader{}
	m := newModel(context.Background(), &catalog.File{
		Endpoint: catalog.DefaultEndpoint,
		Services: []catalog.Service{{Name: "web", Local: "http://127.0.0.1:1", Launch: catalog.Launch{{Start: []string{"x"}}}}},
	}, loader, &fakeRun{})
	m.loading = true
	m.probeGen = 3
	got, _ := applyMsg(m, preparedMsg{gen: 2, prep: probePrep{}})
	if got.pending != 0 || loader.probes != 0 {
		t.Fatalf("stale prepare pending=%d probes=%d", got.pending, loader.probes)
	}
}

func TestPreparedMsgMatchingGenDispatchesProbes(t *testing.T) {
	loader := &countingLoader{}
	m := newModel(context.Background(), &catalog.File{
		Endpoint: catalog.DefaultEndpoint,
		Services: []catalog.Service{
			{Name: "a", Local: "http://127.0.0.1:1", Launch: catalog.Launch{{Start: []string{"x"}}}},
			{Name: "b", Local: "http://127.0.0.1:2", Launch: catalog.Launch{{Start: []string{"x"}}}},
		},
	}, loader, &fakeRun{})
	m.loading = true
	m.probeGen = 1
	got := runMsgs(m, preparedMsg{gen: 1, prep: probePrep{}})
	if got.pending != 0 {
		t.Fatalf("pending %d after probes finish", got.pending)
	}
	if loader.probes != 2 {
		t.Fatalf("probes %d", loader.probes)
	}
}

func TestPreparedMsgEmptyCatalogEndsLoading(t *testing.T) {
	m := newModel(context.Background(), &catalog.File{Endpoint: catalog.DefaultEndpoint}, &countingLoader{}, &fakeRun{})
	m.loading = true
	m.probeGen = 1
	got, _ := applyMsg(m, preparedMsg{gen: 1, prep: probePrep{}})
	if got.loading || got.pending != 0 {
		t.Fatalf("loading=%v pending=%d", got.loading, got.pending)
	}
}

func TestLoadedMsgEmptyRowsKeepsTable(t *testing.T) {
	m := testModel([]Row{svc("web", true, true)})
	before := len(m.rows)
	got, _ := applyMsg(m, loadedMsg{rows: nil})
	if len(got.rows) != before {
		t.Fatalf("rows len %d want %d", len(got.rows), before)
	}
}

func TestProbedMsgDoesNotDecrementPendingWhenAlreadyZero(t *testing.T) {
	m := testModel([]Row{svc("web", true, true)})
	m.pending = 0
	m.probeGen = 1
	got, _ := applyMsg(m, probedMsg{gen: 1, row: svc("web", true, false)})
	if got.pending != 0 {
		t.Fatalf("pending %d", got.pending)
	}
}

func TestActionDoneBumpsProbeGeneration(t *testing.T) {
	loader := &countingLoader{}
	m := testModel([]Row{svc("web", true, false)})
	m.loader = loader
	m.probeGen = 4
	got := runMsgs(m, actionDone{out: "ok", err: nil})
	if got.probeGen != 5 {
		t.Fatalf("gen %d", got.probeGen)
	}
}

func TestEscClearsErrorPanelWithoutQuitting(t *testing.T) {
	m := testModel([]Row{svc("web", true, true)})
	m.errText = "boom"
	next, cmd := m.onKey("esc")
	if cmd != nil {
		t.Fatalf("cmd %v", cmd)
	}
	if next.errText != "" {
		t.Fatalf("panel %q", next.errText)
	}
	if strings.Contains(viewPlain(next), "esc close") {
		t.Fatal("panel still visible")
	}
}

func TestLogsBlockedWhenNoLaunchEntries(t *testing.T) {
	s := catalog.Service{Name: "bare", Local: "http://127.0.0.1:1"}
	m := testModel([]Row{{Service: s, Report: lifecycle.Report{OK: true}, Fresh: true}})
	next, cmd := m.onKey("l")
	if cmd != nil {
		t.Fatal("expected no cmd")
	}
	if next.status != "bare: no logs command" {
		t.Fatalf("status %q", next.status)
	}
}

func TestLogsOpenWhenExternalHasLogsArgv(t *testing.T) {
	s := catalog.Service{
		Name: "tail", Local: "http://127.0.0.1:1",
		Launch: catalog.Launch{{Kind: "external", Start: []string{"run"}, Logs: []string{"tail", "-f"}}},
	}
	m := testModel([]Row{{Service: s, Report: lifecycle.Report{OK: true}, Fresh: true, Launches: []lifecycle.LaunchStatus{{ID: "tail"}}}})
	next, cmd := m.onKey("l")
	if cmd == nil {
		t.Fatal("expected loadLogs cmd")
	}
	if !next.logView {
		t.Fatal("log view not open")
	}
}

func TestRestartAllSkipsNotOwnedPortHolder(t *testing.T) {
	run := &fakeRun{}
	held := svc("api", true, false)
	held.Owned = false
	held.Report = lifecycle.Report{Bind: ":8080", Local: "in use", OK: false}
	down := svc("web", true, false)
	m := testModel([]Row{held, down})
	m.runner = run
	next, cmd := m.onKey("R")
	_ = drain(next, cmd)
	if len(run.bulk) != 1 || run.bulk[0][0] != "web" {
		t.Fatalf("bulk %v", run.bulk)
	}
}

func TestFilterNarrowsVisibleServiceRows(t *testing.T) {
	m := testModel([]Row{svc("web", true, true), svc("api", true, true)})
	m.width = 72
	m.height = 14
	m, _ = m.onKey("/")
	m, _ = m.onKey("w")
	m, _ = m.onKey("e")
	m, _ = m.onKey("enter")
	body := viewPlain(m)
	if strings.Contains(body, "> api") {
		t.Fatalf("filtered view still shows api:\n%s", body)
	}
	if !strings.Contains(body, "> web") {
		t.Fatalf("filter should keep web:\n%s", body)
	}
	if !strings.Contains(body, keyBarPlain) {
		t.Fatal("filter committed should restore key bar")
	}
}

func TestLogScrollUpUnpinsFromBottom(t *testing.T) {
	m := testModel([]Row{svc("web", true, true)})
	m.logView = true
	m.height = 6
	m.logLines = []string{"l0", "l1", "l2", "l3", "l4", "l5", "l6", "l7"}
	m.logStick = true
	m.pinLogs()
	before := m.logOffset
	next := m
	for i := 0; i < 8; i++ {
		next, _ = next.onLogKey("k")
	}
	if next.logStick {
		t.Fatal("scroll up should unstick")
	}
	if next.logOffset >= before {
		t.Fatalf("offset %d before %d", next.logOffset, before)
	}
	if next.logOffset != 0 {
		t.Fatalf("offset %d want pinned to top after repeated scroll up", next.logOffset)
	}
}

func TestLogAppendWhileUnpinnedAdjustsOffset(t *testing.T) {
	m := testModel(nil)
	m.height = 10
	m.logStick = false
	m.logLines = make([]string, 2000)
	m.logOffset = 50
	m.appendLogs([]string{"drop-me"})
	if len(m.logLines) != 2000 {
		t.Fatalf("len %d", len(m.logLines))
	}
	if m.logOffset != 49 {
		t.Fatalf("offset %d", m.logOffset)
	}
}

func TestLogSearchShowsOnlyMatchingLines(t *testing.T) {
	m := testModel([]Row{svc("web", true, true)})
	m.logView = true
	m.height = 8
	m.logLines = []string{"ok line", "ERR fail", "ok again"}
	m, _ = m.onLogKey("/")
	m, _ = m.onLogKey("e")
	m, _ = m.onLogKey("r")
	m, _ = m.onLogKey("r")
	body := viewPlain(m)
	if strings.Contains(body, "ok line") || strings.Contains(body, "ok again") {
		t.Fatalf("search should hide non-matching:\n%s", body)
	}
	if !strings.Contains(body, "ERR fail") {
		t.Fatalf("search should show ERR:\n%s", body)
	}
}

func TestTabCyclesServiceLogStream(t *testing.T) {
	row := svc("web", true, true)
	row.Launches = []lifecycle.LaunchStatus{{ID: "ui"}, {ID: "api"}}
	if got := logNames(row); len(got) != 2 || got[0] != "ui" || got[1] != "api" {
		t.Fatalf("names %v", got)
	}
	m := testModel([]Row{row})
	m.logView = true
	m.logWhich = ""
	next, cmd := m.cycleLog()
	if cmd == nil || next.logWhich != "ui" {
		t.Fatalf("first which %q cmd %v", next.logWhich, cmd)
	}
	next.logWhich = "ui"
	next, cmd = next.cycleLog()
	if cmd == nil || next.logWhich != "api" {
		t.Fatalf("second which %q cmd %v", next.logWhich, cmd)
	}
	next.logWhich = "api"
	next, cmd = next.cycleLog()
	if cmd == nil || next.logWhich != "" {
		t.Fatalf("wrap which %q", next.logWhich)
	}
}

func TestFollowPinsOffsetZeroWhenAllRowsFit(t *testing.T) {
	rows := []Row{svc("a", true, true), svc("b", true, true)}
	m := testModel(rows)
	m.height = 20
	m.selected = "b"
	m.offset = 5
	m.anchor = 1
	m.placed = true
	got := runMsgs(m, loadedMsg{rows: []Row{svc("a", true, false), svc("b", true, true)}})
	if got.offset != 0 {
		t.Fatalf("offset %d want 0 when list fits body", got.offset)
	}
}

func TestEnsureVisibleScrollsWhenSelectionBelowViewport(t *testing.T) {
	rows := make([]Row, 0, 8)
	for _, name := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		rows = append(rows, svc(name, true, true))
	}
	m := testModel(rows)
	m.height = 10
	m.selected = "h"
	m.offset = 0
	m.ensureVisible()
	if m.offset == 0 {
		t.Fatal("expected scroll for bottom selection")
	}
	if !strings.Contains(cursorLine(viewPlain(m)), "h") {
		t.Fatalf("cursor off h:\n%s", viewPlain(m))
	}
}

func TestWindowSizeIgnoresZeroDimensions(t *testing.T) {
	m := testModel([]Row{svc("web", true, true)})
	m.width = 80
	m.height = 24
	got, _ := applyMsg(m, tea.WindowSizeMsg{Width: 0, Height: 18})
	if got.width != 80 || got.height != 18 {
		t.Fatalf("size %dx%d", got.width, got.height)
	}
}

func TestProcessProbeRowHasNoComposeDeadline(t *testing.T) {
	cat := &catalog.File{Endpoint: catalog.DefaultEndpoint}
	s := catalog.Service{Name: "proc", Local: "http://127.0.0.1:1", Launch: catalog.Launch{{Start: []string{"run"}}}}
	l := newLive(cat, lifecycle.NewManager(), nil)
	l.hostSummary = func(context.Context, string) string { return "x" }
	l.probe = func(context.Context, catalog.Service, string, string) lifecycle.Report { return lifecycle.Report{} }
	l.catalogOwns = func(catalog.Service) bool { return true }
	var hasDeadline bool
	l.launchStatus = func(ctx context.Context, _ catalog.Service, _ *composeclient.Client, _ error) []lifecycle.LaunchStatus {
		_, hasDeadline = ctx.Deadline()
		return nil
	}
	_ = l.probeRow(context.Background(), s, nil, "", nil, nil)
	if hasDeadline {
		t.Fatal("process launch should not apply compose timeout")
	}
}

func TestStatusFromUsesLastLineOnly(t *testing.T) {
	if got := statusFrom("first\nsecond"); got != "second" {
		t.Fatalf("got %q", got)
	}
	if got := statusFrom("one\ntwo\nthree"); got != "three" {
		t.Fatalf("multiline got %q", got)
	}
}

func TestFilterPromptAppendsEachPrintableKey(t *testing.T) {
	m := testModel([]Row{svc("web", true, true)})
	m, _ = m.onKey("/")
	m, _ = m.onKey("w")
	if m.filter != "w" {
		t.Fatalf("filter %q", m.filter)
	}
	m, _ = m.onKey("e")
	if m.filter != "we" {
		t.Fatalf("filter %q", m.filter)
	}
}

func TestLogFilterPromptAppendsEachKey(t *testing.T) {
	m := testModel([]Row{svc("web", true, true)})
	m.logView = true
	m, _ = m.onLogKey("/")
	m, _ = m.onLogKey("e")
	if m.logFilter != "e" {
		t.Fatalf("logFilter %q", m.logFilter)
	}
}

func TestCycleLogIgnoredWithSingleLaunchID(t *testing.T) {
	row := svc("web", true, true)
	row.Launches = []lifecycle.LaunchStatus{{ID: "only"}}
	m := testModel([]Row{row})
	m.logView = true
	before := m.logWhich
	next, cmd := m.cycleLog()
	if cmd != nil || next.logWhich != before {
		t.Fatalf("cmd %v which %q", cmd, next.logWhich)
	}
}

func TestScrollLogClampsOffsetAndTogglesStick(t *testing.T) {
	m := testModel(nil)
	m.height = 10 // logBody 8
	m.logLines = make([]string, 20)
	m.logOffset = 0
	m.logStick = false
	m.scrollLog(100)
	if m.logOffset != 12 {
		t.Fatalf("bottom offset %d", m.logOffset)
	}
	if !m.logStick {
		t.Fatal("at bottom should stick")
	}
	m.scrollLog(-5)
	if m.logOffset != 7 || m.logStick {
		t.Fatalf("scroll up offset %d stick %v", m.logOffset, m.logStick)
	}
	m.scrollLog(-100)
	if m.logOffset != 0 {
		t.Fatalf("top offset %d", m.logOffset)
	}
}

func TestPinLogsClampsOffsetWhenFilterShortensList(t *testing.T) {
	m := testModel(nil)
	m.height = 10
	m.logLines = []string{"aaa", "bbb", "ccc", "ddd", "ddd", "ddd", "ddd", "ddd", "ddd", "ddd"}
	m.logOffset = 9
	m.logStick = false
	m.logFilter = "aaa"
	m.pinLogs()
	if m.logOffset != 0 {
		t.Fatalf("offset %d want 0 for one-line filter", m.logOffset)
	}
}

func TestAppendLogsNoOpOnEmptyBatch(t *testing.T) {
	m := testModel(nil)
	m.logLines = []string{"keep"}
	m.logOffset = 3
	m.appendLogs(nil)
	if len(m.logLines) != 1 || m.logLines[0] != "keep" {
		t.Fatalf("lines %v", m.logLines)
	}
}

func TestLogBodyIsAtLeastOneLine(t *testing.T) {
	m := testModel(nil)
	m.height = 0
	if got := m.logBody(); got != 1 {
		t.Fatalf("logBody %d", got)
	}
}

func TestFollowZerosOffsetWhenRowCountEqualsBodyHeight(t *testing.T) {
	rows := make([]Row, 5)
	for i := range rows {
		rows[i] = svc(string(rune('a'+i)), true, true)
	}
	m := testModel(rows)
	m.height = 10 // bodyHeight 5 without panel
	if bh := m.bodyHeight(); bh != 5 {
		t.Fatalf("body %d", bh)
	}
	m.offset = 3
	m.anchor = 2
	m.placed = true
	m.follow()
	if m.offset != 0 {
		t.Fatalf("offset %d want 0 when all rows visible", m.offset)
	}
}

func TestFollowClampsOffsetWhenListLongerThanViewport(t *testing.T) {
	rows := make([]Row, 0, 12)
	for i := range 12 {
		rows = append(rows, svc(string(rune('a'+i)), true, true))
	}
	m := testModel(rows)
	m.height = 10
	m.selected = "a"
	m.anchor = 0
	m.offset = 99
	m.placed = true
	got := runMsgs(m, loadedMsg{rows: rows})
	if got.offset > len(rows)-got.bodyHeight() {
		t.Fatalf("offset %d max %d", got.offset, len(rows)-got.bodyHeight())
	}
}

func TestEnsureVisibleScrollsWhenCursorBelowBody(t *testing.T) {
	names := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"}
	rows := make([]Row, len(names))
	for i, name := range names {
		rows[i] = svc(name, true, true)
	}
	m := testModel(rows)
	m.height = 10
	m.selected = "j"
	m.offset = 0
	m.ensureVisible()
	body := m.bodyHeight()
	_, cur := m.viewRows()
	want := cur - body + 1
	if m.offset != want {
		t.Fatalf("offset %d want %d (cursor %d body %d)", m.offset, want, cur, body)
	}
}

func TestWindowSizeZeroHeightLeavesPrevious(t *testing.T) {
	m := testModel([]Row{svc("web", true, true)})
	m.height = 22
	got, _ := applyMsg(m, tea.WindowSizeMsg{Width: 40, Height: 0})
	if got.height != 22 {
		t.Fatalf("height %d", got.height)
	}
}

func TestBodyHeightShrinksWhenErrorPanelOpen(t *testing.T) {
	m := testModel([]Row{svc("web", true, true)})
	m.height = 20
	m.width = 80
	before := m.bodyHeight()
	m.errText = strings.Repeat("x", 200)
	after := m.bodyHeight()
	if after >= before {
		t.Fatalf("body before %d after %d with panel", before, after)
	}
}

type countingLoader struct {
	prepares int
	probes   int
}

func (c *countingLoader) Prepare(context.Context) (probePrep, error) {
	c.prepares++
	return probePrep{}, nil
}

func (c *countingLoader) Probe(_ context.Context, _ probePrep, s catalog.Service) Row {
	c.probes++
	return Row{Service: s, Fresh: true, Report: lifecycle.Report{Name: s.Name, OK: true}}
}
