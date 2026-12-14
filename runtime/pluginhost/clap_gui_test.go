package pluginhost

import (
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"testing"
	"time"
)

type clapGUIFixture struct {
	host  *clapHosted
	trace string
	sizes [][2]int
}

// openCLAPGUIFixture builds the native CLAP fixture and opens it directly on
// the test OS thread. The clapHosted state machine is what these tests cover;
// mainThreadHosted dispatch is covered by TestCLAPHostedKeepsMainThread.
func openCLAPGUIFixture(t *testing.T, flags ...string) *clapGUIFixture {
	t.Helper()
	path := buildTracedCLAPFixture(t, flags...)
	tracePath := filepath.Join(t.TempDir(), "clap-gui-trace")
	t.Setenv("PWCLAP_THREAD_TRACE", tracePath)

	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)

	fixture := &clapGUIFixture{trace: tracePath}
	host, err := newCLAPHosted(path, "", OpenOptions{
		SampleRate: 48000,
		BlockSize:  64,
		Callbacks: Callbacks{
			SizeWindow: func(width, height int) {
				fixture.sizes = append(fixture.sizes, [2]int{width, height})
			},
		},
	})
	if err != nil {
		t.Fatalf("newCLAPHosted: %v", err)
	}
	fixture.host = host
	t.Cleanup(func() {
		if err := host.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return fixture
}

func countTraceEvent(events []pluginThreadEvent, name string) int {
	count := 0
	for _, event := range events {
		if event.Event == name {
			count++
		}
	}
	return count
}

func traceEventIndex(events []pluginThreadEvent, name string) int {
	for index, event := range events {
		if event.Event == name {
			return index
		}
	}
	return -1
}

func assertNoTraceEvent(t *testing.T, events []pluginThreadEvent, names ...string) {
	t.Helper()
	for _, name := range names {
		if count := countTraceEvent(events, name); count != 0 {
			t.Errorf("trace contains %s %d time(s), want none: %v", name, count, events)
		}
	}
}

func TestCLAPHostedEditorIdleFiresTimersWithoutEditor(t *testing.T) {
	fixture := openCLAPGUIFixture(t)
	host := fixture.host

	// The fixture registers a 10 ms timer and publishes its tick count in the
	// "Ticks" parameter. The service calls EditorIdle without opening an
	// editor, so FireTimers must run outside the editorOpen branch (X-20).
	if name := host.ParamName(4); name != "Ticks" {
		t.Fatalf("ParamName(4) = %q, want the timer parameter", name)
	}
	if value := host.ParamValue(4); value != 0 {
		t.Fatalf("timer value before EditorIdle = %v, want 0", value)
	}
	time.Sleep(30 * time.Millisecond)
	host.EditorIdle()
	if value := host.ParamValue(4); value <= 0 {
		t.Fatalf("timer did not fire without an editor: Ticks = %v", value)
	}
}

func TestCLAPHostedEditorQueriesBeforeCreateUseCache(t *testing.T) {
	fixture := openCLAPGUIFixture(t)
	host := fixture.host

	if width, height, ok := host.CheckEditorSize(200, 100); !ok || width != 320 || height != 240 {
		t.Fatalf("CheckEditorSize before create = %d/%d/%v, want cached 320/240/true", width, height, ok)
	}
	if _, _, ok := host.CheckEditorSize(0, 100); ok {
		t.Fatal("CheckEditorSize accepted a zero width")
	}
	if _, _, ok := host.CheckEditorSize(200, -1); ok {
		t.Fatal("CheckEditorSize accepted a negative height")
	}
	if width, height, ok := host.EditorRect(); !ok || width != 320 || height != 240 {
		t.Fatalf("EditorRect before create = %d/%d/%v, want cached 320/240/true", width, height, ok)
	}
	if host.EditorCanResize() {
		t.Fatal("EditorCanResize before create = true")
	}
	if err := host.SetEditorSize(0, 100); err == nil {
		t.Fatal("SetEditorSize accepted a zero width")
	}
	if err := host.SetEditorSize(400, 300); err != nil {
		t.Fatalf("SetEditorSize before create: %v", err)
	}
	if width, height, _ := host.EditorRect(); width != 320 || height != 240 {
		t.Fatalf("EditorRect after a pre-create SetEditorSize = %d/%d, want the unchanged cache 320/240", width, height)
	}

	// The pre-create queries must not have reached any GUI size callback.
	events := readPluginThreadTrace(t, fixture.trace, true)
	assertNoTraceEvent(t, events, "gui_get_size", "gui_adjust_size", "gui_can_resize", "gui_set_size")

	// Generate a full lifecycle after the pre-create queries so the
	// assertions below also cover create/destroy.
	if err := host.OpenEditor(0x1234); err != nil {
		t.Fatalf("OpenEditor: %v", err)
	}
	host.CloseEditor()
	events = readPluginThreadTrace(t, fixture.trace, true)
	if count := countTraceEvent(events, "gui_create"); count != 1 {
		t.Errorf("gui_create count = %d, want 1: %v", count, events)
	}
	if count := countTraceEvent(events, "gui_destroy"); count != 1 {
		t.Errorf("gui_destroy count = %d, want 1: %v", count, events)
	}
	assertNoTraceEvent(t, events, "gui_adjust_size", "gui_can_resize", "gui_set_size")
}

func TestCLAPHostedEditorSizeAndHideShowRequests(t *testing.T) {
	fixture := openCLAPGUIFixture(t)
	host := fixture.host

	if err := host.OpenEditor(0x1234); err != nil {
		t.Fatalf("OpenEditor: %v", err)
	}
	if !host.EditorCanResize() {
		t.Fatal("EditorCanResize after create = false")
	}
	host.EditorIdle()
	// The fixture requests 640x480 from show(); the host must apply it and
	// report the new size to the outer wrapper.
	if width, height, ok := host.EditorRect(); !ok || width != 640 || height != 480 {
		t.Fatalf("EditorRect after idle = %d/%d/%v, want 640/480/true", width, height, ok)
	}
	if len(fixture.sizes) == 0 || fixture.sizes[len(fixture.sizes)-1] != [2]int{640, 480} {
		t.Fatalf("SizeWindow callbacks = %v, want the last one to be 640x480", fixture.sizes)
	}
	// Consume the request_show() that show() itself emitted. It must not
	// make the host show an already visible editor again.
	host.EditorIdle()

	// Simulate the plugin hiding its window without destroying it. The host
	// receives request_hide and must run hide() once more from EditorIdle.
	if err := host.inst.HideGUI(); err != nil {
		t.Fatalf("fixture HideGUI: %v", err)
	}
	host.EditorIdle()
	if host.editorShown {
		t.Fatal("editorShown = true after a hide request")
	}

	// Simulate the plugin asking the host to show the window again.
	if err := host.inst.ShowGUI(); err != nil {
		t.Fatalf("fixture ShowGUI: %v", err)
	}
	host.EditorIdle()
	if !host.editorShown {
		t.Fatal("editorShown = false after a show request")
	}

	if width, height, ok := host.CheckEditorSize(50, 50); !ok || width != 100 || height != 80 {
		t.Fatalf("CheckEditorSize after create = %d/%d/%v, want 100/80/true", width, height, ok)
	}
	if err := host.SetEditorSize(400, 300); err != nil {
		t.Fatalf("SetEditorSize after create: %v", err)
	}
	if width, height, ok := host.EditorRect(); !ok || width != 400 || height != 300 {
		t.Fatalf("EditorRect after SetEditorSize = %d/%d/%v, want 400/300/true", width, height, ok)
	}

	host.CloseEditor()
	if host.editorOpen || host.editorShown || host.inst.GUIIsCreated() {
		t.Fatalf("CloseEditor left state open=%v shown=%v created=%v",
			host.editorOpen, host.editorShown, host.inst.GUIIsCreated())
	}
	before := len(readPluginThreadTrace(t, fixture.trace, true))
	host.EditorIdle()
	events := readPluginThreadTrace(t, fixture.trace, true)
	// EditorIdle still runs OnMainThread and plugin timers without a GUI
	// (X-20), but it must not touch the released GUI.
	assertNoTraceEvent(t, events[before:], "gui_create", "gui_destroy", "gui_get_size",
		"gui_can_resize", "gui_adjust_size", "gui_set_size", "gui_set_parent", "gui_show", "gui_hide")
	if count := countTraceEvent(events, "gui_hide"); count != 3 {
		t.Errorf("gui_hide count = %d, want 3 (manual, request, close): %v", count, events)
	}
	if count := countTraceEvent(events, "gui_destroy"); count != 1 {
		t.Errorf("gui_destroy count = %d, want 1: %v", count, events)
	}
	if hide, destroy := traceEventIndex(events, "gui_hide"), traceEventIndex(events, "gui_destroy"); hide < 0 || destroy < 0 || hide > destroy {
		t.Errorf("gui_hide at %d must precede gui_destroy at %d: %v", hide, destroy, events)
	}
	if count := countTraceEvent(events, "gui_adjust_size"); count != 1 {
		t.Errorf("gui_adjust_size count = %d, want 1: %v", count, events)
	}
}

func TestCLAPHostedEditorClosedByPlugin(t *testing.T) {
	tests := []struct {
		name           string
		destroyed      int
		wantHidePerRun int
	}{
		{name: "window closed but not destroyed", destroyed: 0, wantHidePerRun: 1},
		{name: "plugin destroyed the window", destroyed: 1, wantHidePerRun: 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := openCLAPGUIFixture(t,
				"-DPWCLAP_GUI_CLOSED_ON_SHOW=1",
				"-DPWCLAP_GUI_CLOSED_DESTROYED="+strconv.Itoa(test.destroyed),
			)
			host := fixture.host

			if err := host.OpenEditor(0x1234); err != nil {
				t.Fatalf("OpenEditor: %v", err)
			}
			host.EditorIdle()
			if host.editorOpen || host.editorShown {
				t.Fatalf("closed request left state open=%v shown=%v", host.editorOpen, host.editorShown)
			}
			if host.inst.GUIIsCreated() {
				t.Fatal("closed request left the host-side GUI created")
			}

			events := readPluginThreadTrace(t, fixture.trace, true)
			if count := countTraceEvent(events, "gui_create"); count != 1 {
				t.Errorf("gui_create count = %d, want 1: %v", count, events)
			}
			if count := countTraceEvent(events, "gui_destroy"); count != 1 {
				t.Errorf("gui_destroy count = %d, want 1: %v", count, events)
			}
			if count := countTraceEvent(events, "gui_hide"); count != test.wantHidePerRun {
				t.Errorf("gui_hide count = %d, want %d: %v", count, test.wantHidePerRun, events)
			}
			if test.wantHidePerRun > 0 {
				if hide, destroy := traceEventIndex(events, "gui_hide"), traceEventIndex(events, "gui_destroy"); hide > destroy {
					t.Errorf("gui_hide at %d after gui_destroy at %d: %v", hide, destroy, events)
				}
			}

			// Every size query after a closed GUI must stay on the cache;
			// adjust_size/can_resize/get_size/set_size are invalid now.
			before := len(events)
			if width, height, ok := host.CheckEditorSize(50, 50); !ok || width != 320 || height != 240 {
				t.Fatalf("CheckEditorSize after close = %d/%d/%v, want cached 320/240/true", width, height, ok)
			}
			if host.EditorCanResize() {
				t.Fatal("EditorCanResize after close = true")
			}
			if width, height, ok := host.EditorRect(); !ok || width != 320 || height != 240 {
				t.Fatalf("EditorRect after close = %d/%d/%v, want cached 320/240/true", width, height, ok)
			}
			if err := host.SetEditorSize(400, 300); err != nil {
				t.Fatalf("SetEditorSize after close: %v", err)
			}
			beforeIdle := len(events)
			for i := 0; i < 3; i++ {
				host.EditorIdle()
			}
			events = readPluginThreadTrace(t, fixture.trace, true)
			// The periodic idle may run OnMainThread and timers (X-20), but a
			// closed GUI must never see another GUI callback.
			assertNoTraceEvent(t, events[beforeIdle:], "gui_create", "gui_destroy", "gui_get_size",
				"gui_can_resize", "gui_adjust_size", "gui_set_size", "gui_set_parent", "gui_show", "gui_hide")
			host.CloseEditor()
			events = readPluginThreadTrace(t, fixture.trace, true)
			assertNoTraceEvent(t, events[before:], "gui_create", "gui_destroy", "gui_get_size",
				"gui_can_resize", "gui_adjust_size", "gui_set_size", "gui_set_parent", "gui_show", "gui_hide")
			assertNoTraceEvent(t, events, "gui_adjust_size", "gui_can_resize", "gui_set_size")
			if count := countTraceEvent(events, "gui_get_size"); count != 1 {
				t.Errorf("gui_get_size count = %d, want only the OpenEditor query: %v", count, events)
			}
			if count := countTraceEvent(events, "gui_hide"); count != test.wantHidePerRun {
				t.Errorf("CloseEditor added gui_hide: count = %d, want %d: %v", count, test.wantHidePerRun, events)
			}
			if count := countTraceEvent(events, "gui_destroy"); count != 1 {
				t.Errorf("CloseEditor added gui_destroy: count = %d, want 1: %v", count, events)
			}

			// A closed GUI must be recreated from scratch, not reported as
			// already existing to the outer host.
			if err := host.OpenEditor(0x1234); err != nil {
				t.Fatalf("OpenEditor after close: %v", err)
			}
			host.EditorIdle()
			if host.editorOpen || host.inst.GUIIsCreated() {
				t.Fatalf("second closed request left state open=%v created=%v", host.editorOpen, host.inst.GUIIsCreated())
			}
			events = readPluginThreadTrace(t, fixture.trace, true)
			if count := countTraceEvent(events, "gui_create"); count != 2 {
				t.Errorf("gui_create count after reopen = %d, want 2: %v", count, events)
			}
			if count := countTraceEvent(events, "gui_destroy"); count != 2 {
				t.Errorf("gui_destroy count after reopen = %d, want 2: %v", count, events)
			}
			if count := countTraceEvent(events, "gui_hide"); count != test.wantHidePerRun*2 {
				t.Errorf("gui_hide count after reopen = %d, want %d: %v", count, test.wantHidePerRun*2, events)
			}
		})
	}
}

func TestCLAPHostedEditorShowRetry(t *testing.T) {
	tests := []struct {
		name      string
		flags     []string
		wantShown bool
		wantHide  int
	}{
		{
			name:      "always fails",
			flags:     []string{"-DPWCLAP_GUI_SHOW_FAIL=1"},
			wantShown: false,
			wantHide:  0,
		},
		{
			name:      "succeeds on retry",
			flags:     []string{"-DPWCLAP_GUI_SHOW_FAIL_TIMES=1"},
			wantShown: true,
			wantHide:  1,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := openCLAPGUIFixture(t, test.flags...)
			host := fixture.host

			if err := host.OpenEditor(0x1234); err != nil {
				t.Fatalf("OpenEditor: %v", err)
			}
			if host.editorShown {
				t.Fatal("editorShown = true after a failed show")
			}
			// No EditorIdle before the retry interval, so the first show
			// cannot be confused with the retry.
			time.Sleep(100 * time.Millisecond)
			host.EditorIdle()
			events := readPluginThreadTrace(t, fixture.trace, true)
			if count := countTraceEvent(events, "gui_show"); count != 2 {
				t.Fatalf("gui_show count = %d, want the initial show and one retry: %v", count, events)
			}
			if host.editorShown != test.wantShown {
				t.Fatalf("editorShown after retry = %v, want %v", host.editorShown, test.wantShown)
			}

			host.CloseEditor()
			events = readPluginThreadTrace(t, fixture.trace, true)
			if count := countTraceEvent(events, "gui_hide"); count != test.wantHide {
				t.Errorf("gui_hide count = %d, want %d: %v", count, test.wantHide, events)
			}
			if count := countTraceEvent(events, "gui_destroy"); count != 1 {
				t.Errorf("gui_destroy count = %d, want 1: %v", count, events)
			}
			if test.wantHide > 0 {
				if hide, destroy := traceEventIndex(events, "gui_hide"), traceEventIndex(events, "gui_destroy"); hide > destroy {
					t.Errorf("gui_hide at %d after gui_destroy at %d: %v", hide, destroy, events)
				}
			}
		})
	}
}

func TestCLAPHostedEditorReopenDiscardsClosedRequests(t *testing.T) {
	// hide() closes the GUI and queues host_gui.closed(was_destroyed=true).
	// CloseEditor must discard that notification; otherwise the next
	// OpenEditor would be torn down by the old window's request.
	fixture := openCLAPGUIFixture(t,
		"-DPWCLAP_GUI_CLOSED_ON_HIDE=1",
		"-DPWCLAP_GUI_CLOSED_DESTROYED=1",
	)
	host := fixture.host

	if err := host.OpenEditor(0x1234); err != nil {
		t.Fatalf("OpenEditor: %v", err)
	}
	host.EditorIdle()
	host.CloseEditor()
	if err := host.OpenEditor(0x1234); err != nil {
		t.Fatalf("reopen after CloseEditor: %v", err)
	}
	host.EditorIdle()
	if !host.editorOpen || !host.editorShown || !host.inst.GUIIsCreated() {
		t.Fatalf("stale closed request tore down the reopened GUI: open=%v shown=%v created=%v",
			host.editorOpen, host.editorShown, host.inst.GUIIsCreated())
	}

	events := readPluginThreadTrace(t, fixture.trace, true)
	if count := countTraceEvent(events, "gui_create"); count != 2 {
		t.Errorf("gui_create count = %d, want 2: %v", count, events)
	}
	if count := countTraceEvent(events, "gui_destroy"); count != 1 {
		t.Errorf("gui_destroy count = %d, want only the first CloseEditor: %v", count, events)
	}
	if count := countTraceEvent(events, "gui_hide"); count != 1 {
		t.Errorf("gui_hide count = %d, want only the first CloseEditor: %v", count, events)
	}

	host.CloseEditor()
	events = readPluginThreadTrace(t, fixture.trace, true)
	if count := countTraceEvent(events, "gui_create"); count != 2 {
		t.Errorf("gui_create count after final close = %d, want 2: %v", count, events)
	}
	if count := countTraceEvent(events, "gui_destroy"); count != 2 {
		t.Errorf("gui_destroy count after final close = %d, want 2: %v", count, events)
	}
}

func TestCLAPHostedEditorReopenWhileOpenReshows(t *testing.T) {
	fixture := openCLAPGUIFixture(t)
	host := fixture.host

	if err := host.OpenEditor(0x1234); err != nil {
		t.Fatalf("OpenEditor: %v", err)
	}
	host.EditorIdle()
	host.EditorIdle()

	// Hide through a plugin request, then ask the host to open the editor
	// again while the GUI is still created. OpenEditor must show the
	// existing GUI instead of creating a second one.
	if err := host.inst.HideGUI(); err != nil {
		t.Fatalf("fixture HideGUI: %v", err)
	}
	host.EditorIdle()
	if host.editorShown {
		t.Fatal("editorShown = true after a hide request")
	}
	if err := host.OpenEditor(0x1234); err != nil {
		t.Fatalf("OpenEditor while open: %v", err)
	}
	if !host.editorShown {
		t.Fatal("OpenEditor while open did not show the existing GUI")
	}
	events := readPluginThreadTrace(t, fixture.trace, true)
	if count := countTraceEvent(events, "gui_create"); count != 1 {
		t.Errorf("gui_create count = %d, want 1: %v", count, events)
	}
	if count := countTraceEvent(events, "gui_hide"); count != 2 {
		t.Errorf("gui_hide count = %d, want the manual hide and the request: %v", count, events)
	}
}

func TestCLAPHostedEditorHideAndShowInOneIdle(t *testing.T) {
	fixture := openCLAPGUIFixture(t)
	host := fixture.host

	if err := host.OpenEditor(0x1234); err != nil {
		t.Fatalf("OpenEditor: %v", err)
	}
	host.EditorIdle()
	host.EditorIdle()

	// Queue both requests before the next idle. Hide must run first, then
	// show, leaving the editor visible.
	if err := host.inst.HideGUI(); err != nil {
		t.Fatalf("fixture HideGUI: %v", err)
	}
	if err := host.inst.ShowGUI(); err != nil {
		t.Fatalf("fixture ShowGUI: %v", err)
	}
	host.EditorIdle()
	if !host.editorShown {
		t.Fatal("editorShown = false after hide+show in one EditorIdle")
	}
	events := readPluginThreadTrace(t, fixture.trace, true)
	if count := countTraceEvent(events, "gui_hide"); count != 2 {
		t.Errorf("gui_hide count = %d, want the manual hide and the request: %v", count, events)
	}
	if count := countTraceEvent(events, "gui_show"); count != 3 {
		t.Errorf("gui_show count = %d, want initial, request and manual show: %v", count, events)
	}
}

func TestCLAPHostedEditorWithoutGUI(t *testing.T) {
	fixture := openCLAPGUIFixture(t, "-DPWCLAP_NO_GUI=1")
	host := fixture.host

	if host.HasEditor() {
		t.Fatal("HasEditor = true for a plugin without clap.gui")
	}
	if err := host.OpenEditor(0x1234); err == nil {
		t.Fatal("OpenEditor succeeded without clap.gui")
	}
	if host.editorOpen || host.editorShown || host.inst.GUIIsCreated() {
		t.Fatalf("failed create left state open=%v shown=%v created=%v",
			host.editorOpen, host.editorShown, host.inst.GUIIsCreated())
	}
}

func TestCLAPHostedEditorAttachFailureRecovers(t *testing.T) {
	fixture := openCLAPGUIFixture(t)
	host := fixture.host

	// The fixture rejects an X11 parent of 0, so create() succeeds and
	// set_parent() fails. The partial GUI must be destroyed and the next
	// OpenEditor must be able to create a fresh one.
	if err := host.OpenEditor(0); err == nil {
		t.Fatal("OpenEditor accepted a zero X11 parent")
	}
	if host.editorOpen || host.editorShown || host.inst.GUIIsCreated() {
		t.Fatalf("failed attach left state open=%v shown=%v created=%v",
			host.editorOpen, host.editorShown, host.inst.GUIIsCreated())
	}
	events := readPluginThreadTrace(t, fixture.trace, true)
	if count := countTraceEvent(events, "gui_create"); count != 1 {
		t.Errorf("gui_create count = %d, want 1: %v", count, events)
	}
	if count := countTraceEvent(events, "gui_destroy"); count != 1 {
		t.Errorf("gui_destroy count = %d, want 1: %v", count, events)
	}
	assertNoTraceEvent(t, events, "gui_show", "gui_hide")

	if err := host.OpenEditor(0x1234); err != nil {
		t.Fatalf("OpenEditor after a failed attach: %v", err)
	}
	if !host.editorOpen || !host.editorShown {
		t.Fatalf("OpenEditor after a failed attach = open=%v shown=%v", host.editorOpen, host.editorShown)
	}
	host.CloseEditor()
	events = readPluginThreadTrace(t, fixture.trace, true)
	if count := countTraceEvent(events, "gui_create"); count != 2 {
		t.Errorf("gui_create count after recovery = %d, want 2: %v", count, events)
	}
	if count := countTraceEvent(events, "gui_destroy"); count != 2 {
		t.Errorf("gui_destroy count after recovery = %d, want 2: %v", count, events)
	}
}

func TestCLAPHostedEditorCloseWhileHiddenSkipsHide(t *testing.T) {
	fixture := openCLAPGUIFixture(t)
	host := fixture.host

	if err := host.OpenEditor(0x1234); err != nil {
		t.Fatalf("OpenEditor: %v", err)
	}
	host.EditorIdle()
	host.EditorIdle()
	if err := host.inst.HideGUI(); err != nil {
		t.Fatalf("fixture HideGUI: %v", err)
	}
	host.EditorIdle()
	if host.editorShown {
		t.Fatal("editorShown = true after a hide request")
	}
	before := len(readPluginThreadTrace(t, fixture.trace, true))
	if err := host.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	events := readPluginThreadTrace(t, fixture.trace, true)
	if count := countTraceEvent(events, "gui_hide"); count != 2 {
		t.Errorf("gui_hide count = %d, want only the manual hide and its request: %v", count, events)
	}
	if count := countTraceEvent(events, "gui_destroy"); count != 1 {
		t.Errorf("gui_destroy count = %d, want 1: %v", count, events)
	}
	if len(events)-before != 2 {
		t.Errorf("Close added %d plugin callbacks, want only destroy: %v", len(events)-before, events[before:])
	}
}

func TestCLAPHostedEditorCloseWhileOpenHidesThenDestroys(t *testing.T) {
	fixture := openCLAPGUIFixture(t)
	host := fixture.host

	if err := host.OpenEditor(0x1234); err != nil {
		t.Fatalf("OpenEditor: %v", err)
	}
	if err := host.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if host.editorOpen || host.editorShown || host.inst.GUIIsCreated() {
		t.Fatalf("Close left state open=%v shown=%v created=%v",
			host.editorOpen, host.editorShown, host.inst.GUIIsCreated())
	}
	host.CloseEditor()
	host.EditorIdle()

	events := readPluginThreadTrace(t, fixture.trace, true)
	if count := countTraceEvent(events, "gui_hide"); count != 1 {
		t.Errorf("gui_hide count = %d, want 1: %v", count, events)
	}
	if count := countTraceEvent(events, "gui_destroy"); count != 1 {
		t.Errorf("gui_destroy count = %d, want 1: %v", count, events)
	}
	if hide, destroy := traceEventIndex(events, "gui_hide"), traceEventIndex(events, "gui_destroy"); hide < 0 || destroy < 0 || hide > destroy {
		t.Errorf("gui_hide at %d must precede gui_destroy at %d: %v", hide, destroy, events)
	}
	last := events[len(events)-1]
	if last.Event != "destroy" {
		t.Errorf("last trace event = %+v, want plugin destroy", last)
	}
}

// clapGUIReentry installs a SizeWindow callback that checks clapHosted.mu is
// already released and then re-enters the wrapper. Re-entering while the lock
// is held would deadlock, so TryLock is used to fail the test instead of
// hanging it. The callback only re-enters once.
type clapGUIReentry struct {
	mu      sync.Mutex
	calls   int
	entered bool
	locked  bool
}

func (r *clapGUIReentry) callback(t *testing.T, host *clapHosted) func(width, height int) {
	t.Helper()
	return func(width, height int) {
		r.mu.Lock()
		r.calls++
		reenter := !r.entered
		r.entered = true
		r.mu.Unlock()
		if !reenter {
			return
		}
		// SizeWindow must run with clapHosted.mu released (X-30).
		if !host.mu.TryLock() {
			r.mu.Lock()
			r.locked = true
			r.mu.Unlock()
			return
		}
		host.mu.Unlock()
		// EditorRect and EditorIdle both take clapHosted.mu. A real outer
		// host can re-enter the wrapper from sizeWindow; this must not
		// deadlock now that the callback runs outside the lock.
		if w, h, ok := host.EditorRect(); !ok || w <= 0 || h <= 0 {
			t.Errorf("EditorRect in SizeWindow = %d/%d/%v, want a valid size", w, h, ok)
		}
		host.EditorIdle()
	}
}

func (r *clapGUIReentry) result(t *testing.T) (calls int, entered, locked bool) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls, r.entered, r.locked
}

func TestCLAPHostedOpenEditorSizeWindowReentry(t *testing.T) {
	fixture := openCLAPGUIFixture(t)
	host := fixture.host

	reentry := &clapGUIReentry{}
	host.SetCallbacks(Callbacks{SizeWindow: reentry.callback(t, host)})

	if err := host.OpenEditor(0x1234); err != nil {
		t.Fatalf("OpenEditor: %v", err)
	}
	calls, entered, locked := reentry.result(t)
	if locked {
		t.Fatal("OpenEditor called SizeWindow while clapHosted.mu was held")
	}
	if calls == 0 {
		t.Fatal("OpenEditor did not call SizeWindow")
	}
	if !entered {
		t.Fatal("the SizeWindow callback did not re-enter the host")
	}
	if !host.editorOpen || !host.editorShown {
		t.Fatalf("OpenEditor left state open=%v shown=%v", host.editorOpen, host.editorShown)
	}
}

func TestCLAPHostedEditorIdleResizeReentry(t *testing.T) {
	fixture := openCLAPGUIFixture(t)
	host := fixture.host

	if err := host.OpenEditor(0x1234); err != nil {
		t.Fatalf("OpenEditor: %v", err)
	}
	// Consume the resize and show requests emitted by the initial show().
	host.EditorIdle()
	host.EditorIdle()

	reentry := &clapGUIReentry{}
	host.SetCallbacks(Callbacks{SizeWindow: reentry.callback(t, host)})

	// show() queues request_resize again. EditorIdle applies it through
	// SetGUISize and must notify the outer host after releasing a.mu.
	if err := host.inst.ShowGUI(); err != nil {
		t.Fatalf("fixture ShowGUI: %v", err)
	}
	host.EditorIdle()

	calls, entered, locked := reentry.result(t)
	if locked {
		t.Fatal("EditorIdle called SizeWindow while clapHosted.mu was held")
	}
	if calls == 0 {
		t.Fatal("EditorIdle did not call SizeWindow for the resize request")
	}
	if !entered {
		t.Fatal("the SizeWindow callback did not re-enter the host")
	}
}

// TestCLAPQueueParamValueDoesNotEnterParams verifies the audio-thread write
// path: it must not call clap.params.count/get_info/get_value (X-31, B4).
func TestCLAPQueueParamValueDoesNotEnterParams(t *testing.T) {
	fixture := buildTracedCLAPFixture(t)
	tracePath := filepath.Join(t.TempDir(), "clap-param-trace")
	t.Setenv("PWCLAP_THREAD_TRACE", tracePath)

	host, err := openCLAPHosted(fixture, "", OpenOptions{
		SampleRate: 48000,
		BlockSize:  64,
		Logger:     discardLogger(),
	})
	if err != nil {
		t.Fatalf("openCLAPHosted: %v", err)
	}
	defer host.Close()
	callOffMain(t, host.Resume)
	callOffMain(t, func() error {
		host.SetParamValue(0, 0.25)
		return nil
	})
	callOffMain(t, func() error {
		inputs := [][]float32{make([]float32, 64), make([]float32, 64)}
		outputs := [][]float32{make([]float32, 64), make([]float32, 64)}
		_, err := host.ProcessFloat(64, inputs, outputs, nil)
		return err
	})

	before := len(readPluginThreadTrace(t, tracePath, true))
	callOffMain(t, func() error {
		host.SetParamValue(0, 0.5)
		return nil
	})
	after := readPluginThreadTrace(t, tracePath, true)
	for _, event := range after[before:] {
		switch event.Event {
		case "params_count", "params_get_info", "params_get_value":
			t.Errorf("SetParamValue on the non-main path entered clap.params: %+v", event)
		}
	}
}
