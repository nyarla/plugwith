package vst3

import (
	"testing"
)

func TestViewBeforeCreate(t *testing.T) {
	t.Parallel()
	module := buildModule(t)
	inst, err := Open(module, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	if _, _, ok := inst.ViewSize(); ok {
		t.Error("ViewSize succeeded before CreateView")
	}
	if inst.ViewCanResize() {
		t.Error("ViewCanResize = true before CreateView")
	}
	if _, _, ok := inst.CheckViewSize(320, 240); ok {
		t.Error("CheckViewSize succeeded before CreateView")
	}
	if _, _, ok := inst.TakeViewResize(); ok {
		t.Error("TakeViewResize succeeded before CreateView")
	}
	if fds := inst.RunLoopFDs(); fds != nil {
		t.Errorf("RunLoopFDs = %v before CreateView", fds)
	}
	if err := inst.AttachView(0x1234); err == nil {
		t.Error("AttachView succeeded before CreateView")
	}
	// All of these must be safe without a view.
	inst.DestroyView()
	inst.DetachView()
	inst.SetViewFocus(true)
	inst.DispatchRunLoopFD(7)
	inst.PumpRunLoopTimers()
}

func TestViewSizeValidation(t *testing.T) {
	t.Parallel()
	module := buildModule(t)
	inst, err := Open(module, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if err := inst.CreateView(); err != nil {
		t.Fatalf("CreateView: %v", err)
	}
	defer inst.DestroyView()

	for _, tc := range []struct {
		name          string
		width, height int
	}{
		{"zero width", 0, 240},
		{"zero height", 320, 0},
		{"negative width", -1, 240},
		{"negative height", 320, -1},
	} {
		if _, _, ok := inst.CheckViewSize(tc.width, tc.height); ok {
			t.Errorf("%s: CheckViewSize succeeded", tc.name)
		}
		if err := inst.OnViewSize(tc.width, tc.height); err == nil {
			t.Errorf("%s: OnViewSize succeeded", tc.name)
		}
	}

	if err := inst.AttachView(0); err == nil {
		t.Error("AttachView(0) succeeded")
	}
}

func TestDestroyViewIdempotent(t *testing.T) {
	t.Parallel()
	module := buildModule(t)
	inst, err := Open(module, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if err := inst.CreateView(); err != nil {
		t.Fatalf("CreateView: %v", err)
	}
	inst.DestroyView()
	inst.DestroyView()
	if _, _, ok := inst.ViewSize(); ok {
		t.Error("ViewSize succeeded after DestroyView")
	}
	if err := inst.CreateView(); err != nil {
		t.Errorf("CreateView after DestroyView: %v", err)
	}
	inst.DestroyView()
}

func TestCloseWithOpenView(t *testing.T) {
	t.Parallel()
	module := buildModule(t)
	inst, err := Open(module, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := inst.CreateView(); err != nil {
		t.Fatalf("CreateView: %v", err)
	}
	if err := inst.AttachView(0x1234); err != nil {
		t.Fatalf("AttachView: %v", err)
	}
	if err := inst.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Close destroys attached views through lib/vst3.
	inst.DestroyView()
	inst.DetachView()
}

func TestOpenHasEditorRequiresX11View(t *testing.T) {
	t.Setenv("PW_VST3_FIXTURE_NO_X11_VIEW", "1")
	inst, err := Open(fixtureModule(t, "nox11"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if inst.Info.HasEditor {
		t.Error("Info.HasEditor = true although createView cannot make an X11 view")
	}
	if inst.HasEditor() {
		t.Error("Instance.HasEditor = true although createView cannot make an X11 view")
	}
	if err := inst.CreateView(); err == nil {
		t.Error("CreateView accepted a view without X11 support")
	}
	if inst.HasEditor() {
		t.Error("HasEditor stayed true after a failed CreateView")
	}
}
