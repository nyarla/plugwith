package clap

import (
	"errors"
	"math"
	"testing"

	core "github.com/nyarla/plugwith/lib/clap"
)

func TestGUIEmbedded(t *testing.T) {
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	if !inst.HasGUI() || !inst.Info.HasEditor {
		t.Fatal("plugin GUI was not detected")
	}
	api, floating, ok := inst.GUIPreferredAPI()
	if !ok || api != GUIApiX11 || floating {
		t.Errorf("preferred API = %q/%v (%v)", api, floating, ok)
	}
	if !inst.GUISupported(GUIApiX11, false) || !inst.GUISupported(GUIApiX11, true) {
		t.Error("X11 is not supported")
	}
	if inst.GUISupported("wayland", false) {
		t.Error("Wayland is unexpectedly supported")
	}
	if inst.GUISupported("", false) {
		t.Error("empty API is supported")
	}
	if requests := inst.TakeGUIRequests(); requests != (GUIRequests{}) {
		t.Errorf("requests before create = %+v", requests)
	}
	if inst.GUIIsCreated() {
		t.Error("GUIIsCreated = true before CreateGUI")
	}
	if _, _, ok := inst.GUISize(); ok {
		t.Error("GUISize succeeded before CreateGUI")
	}
	if inst.CanResizeGUI() {
		t.Error("CanResizeGUI = true before CreateGUI")
	}
	if _, _, ok := inst.AdjustGUISize(50, 50); ok {
		t.Error("AdjustGUISize succeeded before CreateGUI")
	}
	if inst.SetGUIScale(1) {
		t.Error("SetGUIScale succeeded before CreateGUI")
	}
	if err := inst.SetGUIParent(GUIApiX11, 0x1234); err == nil {
		t.Error("SetGUIParent succeeded before CreateGUI")
	}
	if err := inst.ShowGUI(); err == nil {
		t.Error("ShowGUI succeeded before CreateGUI")
	}
	if err := inst.HideGUI(); err == nil {
		t.Error("HideGUI succeeded before CreateGUI")
	}

	if err := inst.CreateGUI("", false); err == nil {
		t.Error("CreateGUI accepted an empty API")
	}
	if err := inst.CreateGUI("wayland", false); err == nil {
		t.Error("CreateGUI accepted an unsupported API")
	}
	if err := inst.CreateGUI(GUIApiX11, false); err != nil {
		t.Fatalf("CreateGUI: %v", err)
	}
	if !inst.GUIIsCreated() {
		t.Error("GUIIsCreated = false after CreateGUI")
	}
	if err := inst.CreateGUI(GUIApiX11, false); err == nil {
		t.Error("second CreateGUI succeeded")
	}
	if !inst.SetGUIScale(1) {
		t.Error("SetGUIScale failed")
	}
	if inst.SetGUIScale(0) || inst.SetGUIScale(-1) || inst.SetGUIScale(math.Inf(1)) {
		t.Error("SetGUIScale accepted an invalid scale")
	}
	if width, height, ok := inst.GUISize(); !ok || width != 320 || height != 240 {
		t.Errorf("GUISize = %dx%d (%v)", width, height, ok)
	}
	if !inst.CanResizeGUI() {
		t.Error("CanResizeGUI = false")
	}
	if width, height, ok := inst.AdjustGUISize(50, 50); !ok || width != 100 || height != 80 {
		t.Errorf("AdjustGUISize = %dx%d (%v)", width, height, ok)
	}
	if _, _, ok := inst.AdjustGUISize(0, 100); ok {
		t.Error("AdjustGUISize accepted a zero width")
	}
	if err := inst.SetGUISize(640, 480); err != nil {
		t.Errorf("SetGUISize: %v", err)
	}
	if err := inst.SetGUISize(0, 480); err == nil {
		t.Error("SetGUISize accepted a zero width")
	}
	if err := inst.SetGUIParent(GUIApiX11, 0x1234); err != nil {
		t.Errorf("SetGUIParent: %v", err)
	}
	if err := inst.SetGUIParent("cocoa", 0x1234); !errors.Is(err, core.ErrUnsupported) {
		t.Errorf("SetGUIParent(cocoa) = %v, want ErrUnsupported", err)
	}
	if err := inst.ShowGUI(); err != nil {
		t.Fatalf("ShowGUI: %v", err)
	}
	requests := inst.TakeGUIRequests()
	if !requests.ResizeHintsChanged || !requests.Resize || !requests.Show {
		t.Errorf("requests = %+v", requests)
	}
	if requests.Width != 640 || requests.Height != 480 {
		t.Errorf("resize request = %dx%d", requests.Width, requests.Height)
	}
	if requests := inst.TakeGUIRequests(); requests != (GUIRequests{}) {
		t.Errorf("requests were not cleared: %+v", requests)
	}
	if err := inst.HideGUI(); err != nil {
		t.Errorf("HideGUI: %v", err)
	}
	requests = inst.TakeGUIRequests()
	if !requests.Hide || requests.Closed {
		t.Errorf("hide requests = %+v", requests)
	}
	inst.DestroyGUI()
	if inst.GUIIsCreated() {
		t.Error("GUIIsCreated = true after DestroyGUI")
	}
	inst.DestroyGUI()
	if _, _, ok := inst.GUISize(); ok {
		t.Error("GUISize succeeded after DestroyGUI")
	}
	if err := inst.ShowGUI(); err == nil {
		t.Error("ShowGUI succeeded after DestroyGUI")
	}
}

func TestGUIFloating(t *testing.T) {
	inst, err := Open(fixtureModule(t, "gain-guifloat"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	api, floating, ok := inst.GUIPreferredAPI()
	if !ok || api != GUIApiX11 || !floating {
		t.Errorf("preferred API = %q/%v (%v)", api, floating, ok)
	}
	if err := inst.CreateGUI(GUIApiX11, true); err != nil {
		t.Fatalf("CreateGUI: %v", err)
	}
	inst.SuggestGUITitle("Floating Gain")
	if err := inst.SetGUITransient(GUIApiX11, 0x55); err != nil {
		t.Errorf("SetGUITransient: %v", err)
	}
	if err := inst.SetGUIParent(GUIApiX11, 0x1234); !errors.Is(err, core.ErrUnsupported) {
		t.Errorf("SetGUIParent on floating = %v, want ErrUnsupported", err)
	}
	if err := inst.SetGUISize(320, 240); !errors.Is(err, core.ErrUnsupported) {
		t.Errorf("SetGUISize on floating = %v, want ErrUnsupported", err)
	}
	if inst.CanResizeGUI() {
		t.Error("CanResizeGUI = true for a floating GUI")
	}
	if _, _, ok := inst.AdjustGUISize(50, 50); ok {
		t.Error("AdjustGUISize succeeded for a floating GUI")
	}
	if width, height, ok := inst.GUISize(); !ok || width != 320 || height != 240 {
		t.Errorf("GUISize = %dx%d (%v)", width, height, ok)
	}
	if err := inst.ShowGUI(); err != nil {
		t.Errorf("ShowGUI: %v", err)
	}
	if err := inst.HideGUI(); err != nil {
		t.Errorf("HideGUI: %v", err)
	}
}

func TestGUIShowFailure(t *testing.T) {
	inst, err := Open(fixtureModule(t, "gain-guifail"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if err := inst.CreateGUI(GUIApiX11, false); err != nil {
		t.Fatalf("CreateGUI: %v", err)
	}
	if err := inst.ShowGUI(); err == nil {
		t.Fatal("ShowGUI succeeded for a failing fixture")
	}
	if err := inst.HideGUI(); err != nil {
		t.Errorf("HideGUI: %v", err)
	}
}

func TestGUIClosedRequests(t *testing.T) {
	tests := []struct {
		fixture      string
		wasDestroyed bool
	}{
		{fixture: "gain-guiclosed"},
		{fixture: "gain-guidestroyed", wasDestroyed: true},
	}
	for _, test := range tests {
		t.Run(test.fixture, func(t *testing.T) {
			inst, err := Open(fixtureModule(t, test.fixture), OpenOptions{})
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer inst.Close()
			if err := inst.CreateGUI(GUIApiX11, false); err != nil {
				t.Fatalf("CreateGUI: %v", err)
			}
			if err := inst.HideGUI(); err != nil {
				t.Fatalf("HideGUI: %v", err)
			}
			requests := inst.TakeGUIRequests()
			if !requests.Closed {
				t.Fatalf("closed request was not reported: %+v", requests)
			}
			if requests.WasDestroyed != test.wasDestroyed {
				t.Errorf("WasDestroyed = %v, want %v", requests.WasDestroyed, test.wasDestroyed)
			}
		})
	}
}
