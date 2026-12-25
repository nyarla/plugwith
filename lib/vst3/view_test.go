package vst3

import "testing"

func TestEditorView(t *testing.T) {
	t.Parallel()
	instance := openFixtureInstance(t)
	if !instance.HasEditor() {
		t.Fatal("HasEditor = false")
	}
	if _, _, ok := instance.ViewSize(); ok {
		t.Error("ViewSize succeeded before CreateView")
	}
	if err := instance.AttachView(0x1234); err == nil {
		t.Error("AttachView succeeded before CreateView")
	}
	if err := instance.AttachView(0); err == nil {
		t.Error("AttachView accepted window ID 0")
	}
	if err := instance.CreateView(); err != nil {
		t.Fatalf("CreateView: %v", err)
	}
	// CreateView is idempotent.
	if err := instance.CreateView(); err != nil {
		t.Fatalf("second CreateView: %v", err)
	}

	width, height, ok := instance.ViewSize()
	if !ok || width != 320 || height != 240 {
		t.Errorf("ViewSize = %d x %d, %v", width, height, ok)
	}
	if !instance.ViewCanResize() {
		t.Error("ViewCanResize = false")
	}
	if width, height, ok := instance.CheckViewSize(50, 50); !ok || width != 100 || height != 80 {
		t.Errorf("CheckViewSize(50, 50) = %d x %d, %v", width, height, ok)
	}
	if width, height, ok := instance.CheckViewSize(5000, 5000); !ok || width != 2000 || height != 2000 {
		t.Errorf("CheckViewSize(5000, 5000) = %d x %d, %v", width, height, ok)
	}
	if _, _, ok := instance.CheckViewSize(0, 10); ok {
		t.Error("CheckViewSize(0, 10) succeeded")
	}

	if err := instance.AttachView(0x1234); err != nil {
		t.Fatalf("AttachView: %v", err)
	}
	if width, height, ok := instance.TakeViewResize(); !ok || width != 400 || height != 300 {
		t.Errorf("TakeViewResize = %d x %d, %v", width, height, ok)
	}
	if _, _, ok := instance.TakeViewResize(); ok {
		t.Error("TakeViewResize returned the same request twice")
	}
	if err := instance.AttachView(0x5678); err == nil {
		t.Error("AttachView accepted a second attachment")
	}
	fds, ok := instance.RunLoopFDs()
	if !ok || len(fds) != 2 || fds[0] != 7 || fds[1] != 8 {
		t.Errorf("RunLoopFDs = %v, %v", fds, ok)
	}
	instance.DispatchRunLoopFD(7)
	instance.DispatchRunLoopFD(8)
	instance.DispatchRunLoopFD(-1)
	instance.PumpRunLoopTimers()
	if err := instance.OnViewSize(640, 480); err != nil {
		t.Errorf("OnViewSize: %v", err)
	}
	if width, height, ok := instance.ViewSize(); !ok || width != 640 || height != 480 {
		t.Errorf("ViewSize after resize = %d x %d, %v", width, height, ok)
	}
	if err := instance.OnViewSize(0, 480); err == nil {
		t.Error("OnViewSize accepted a zero width")
	}
	instance.SetViewFocus(true)
	instance.SetViewFocus(false)

	instance.DetachView()
	if fds, ok := instance.RunLoopFDs(); !ok || len(fds) != 0 {
		t.Errorf("RunLoopFDs after detach = %v, %v", fds, ok)
	}
	instance.DetachView()
	if err := instance.AttachView(0x9abc); err != nil {
		t.Errorf("AttachView after detach: %v", err)
	}

	instance.DestroyView()
	if _, _, ok := instance.ViewSize(); ok {
		t.Error("ViewSize succeeded after DestroyView")
	}
	instance.DestroyView()

	// Recreating the view after destruction must work.
	if err := instance.CreateView(); err != nil {
		t.Errorf("CreateView after DestroyView: %v", err)
	}
}

func TestEditorViewClosed(t *testing.T) {
	t.Parallel()
	instance := openFixtureInstance(t)
	if err := instance.CreateView(); err != nil {
		t.Fatal(err)
	}
	if err := instance.Close(); err != nil {
		t.Fatal(err)
	}
	// Close destroys the view and the remaining calls are inert.
	instance.DestroyView()
	instance.DetachView()
	instance.SetViewFocus(true)
	instance.PumpRunLoopTimers()
	instance.DispatchRunLoopFD(7)
	if instance.HasEditor() {
		t.Error("HasEditor after Close = true")
	}
	if width, height, ok := instance.ViewSize(); ok || width != 0 || height != 0 {
		t.Errorf("ViewSize after Close = %d x %d, %v", width, height, ok)
	}
	if fds, ok := instance.RunLoopFDs(); ok || fds != nil {
		t.Errorf("RunLoopFDs after Close = %v, %v", fds, ok)
	}
	if err := instance.OnViewSize(10, 10); err == nil {
		t.Error("OnViewSize after Close succeeded")
	}
}

func TestRunLoopNegativeFDIsIgnored(t *testing.T) {
	t.Parallel()
	instance := openFixtureInstance(t)
	if err := instance.CreateView(); err != nil {
		t.Fatal(err)
	}
	if err := instance.AttachView(0x1234); err != nil {
		t.Fatal(err)
	}
	before, ok := instance.RunLoopFDs()
	if !ok {
		t.Fatal("RunLoopFDs failed")
	}
	instance.DispatchRunLoopFD(-1)
	after, ok := instance.RunLoopFDs()
	if !ok || len(after) != len(before) {
		t.Errorf("RunLoopFDs changed after a negative dispatch: before=%v after=%v", before, after)
	}
}

func TestEditorViewWithoutX11Support(t *testing.T) {
	t.Setenv("PW_VST3_FIXTURE_NO_X11_VIEW", "1")
	instance := openFixtureInstance(t)
	if !instance.HasEditor() {
		t.Fatal("HasEditor = false, want the edit controller to be reported")
	}
	if instance.HasEditorView() {
		t.Fatal("HasEditorView = true although the view rejects X11")
	}
	if err := instance.CreateView(); err == nil {
		t.Fatal("CreateView accepted a view without X11 support")
	}
	if instance.HasEditorView() {
		t.Fatal("HasEditorView stayed true after a failed CreateView")
	}
}
