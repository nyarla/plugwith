package clap

import (
	"errors"
	"math"
	"testing"
)

func TestGUIEmbedded(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	if !inst.HasGUI() || !inst.HasEditor() {
		t.Fatal("fixture does not expose clap.gui")
	}
	api, floating, ok := inst.GUIPreferredAPI()
	if !ok || api != GUIApiX11 || floating {
		t.Fatalf("preferred API = %q/%v/%v", api, floating, ok)
	}
	if !inst.GUISupported(GUIApiX11, false) {
		t.Fatal("X11 embedded is not supported")
	}
	if inst.GUISupported("wayland", false) {
		t.Fatal("wayland was reported as supported")
	}
	if inst.GUIIsCreated() {
		t.Fatal("GUI is already created")
	}
	if err := inst.CreateGUI(GUIApiX11, false); err != nil {
		t.Fatalf("CreateGUI: %v", err)
	}
	if !inst.GUIIsCreated() {
		t.Fatal("GUIIsCreated = false")
	}
	if err := inst.CreateGUI(GUIApiX11, false); err == nil {
		t.Fatal("second CreateGUI succeeded")
	}
	if !inst.SetGUIScale(1.5) {
		t.Fatal("SetGUIScale failed")
	}
	width, height, ok := inst.GUISize()
	if !ok || width != 320 || height != 240 {
		t.Fatalf("GUISize = %d/%d/%v", width, height, ok)
	}
	if !inst.CanResizeGUI() {
		t.Fatal("CanResizeGUI = false")
	}
	hints, err := inst.GUIGetResizeHints()
	if err != nil {
		t.Fatalf("GUIGetResizeHints: %v", err)
	}
	if !hints.CanResizeHorizontally || !hints.CanResizeVertically || !hints.PreserveAspectRatio {
		t.Fatalf("hints = %+v", hints)
	}
	if hints.AspectRatioWidth != 16 || hints.AspectRatioHeight != 9 {
		t.Fatalf("aspect ratio = %d:%d", hints.AspectRatioWidth, hints.AspectRatioHeight)
	}
	width, height, ok = inst.AdjustGUISize(50, 50)
	if !ok || width != 100 || height != 80 {
		t.Fatalf("AdjustGUISize = %d/%d/%v", width, height, ok)
	}
	if err := inst.SetGUISize(400, 300); err != nil {
		t.Fatalf("SetGUISize: %v", err)
	}
	if width, height, _ := inst.GUISize(); width != 400 || height != 300 {
		t.Fatalf("GUISize after resize = %d/%d", width, height)
	}
	if err := inst.SetGUIParent(GUIApiX11, 0x1234); err != nil {
		t.Fatalf("SetGUIParent: %v", err)
	}
	if err := inst.SetGUIParent(GUIApiX11, 0); err == nil {
		t.Fatal("SetGUIParent accepted a zero window")
	}
	if err := inst.ShowGUI(); err != nil {
		t.Fatalf("ShowGUI: %v", err)
	}
	requests := inst.TakeGUIRequests()
	if !requests.Resize || requests.Width != 640 || requests.Height != 480 {
		t.Fatalf("resize request = %+v", requests)
	}
	if !requests.ResizeHintsChanged || !requests.Show {
		t.Fatalf("GUI requests missing show/hints: %+v", requests)
	}
	if again := inst.TakeGUIRequests(); again.Resize || again.ResizeHintsChanged || again.Show {
		t.Fatalf("GUI requests were not cleared: %+v", again)
	}
	if err := inst.HideGUI(); err != nil {
		t.Fatalf("HideGUI: %v", err)
	}
	if requests := inst.TakeGUIRequests(); !requests.Hide || requests.Closed {
		t.Fatalf("hide request = %+v", requests)
	}
	inst.DestroyGUI()
	if inst.GUIIsCreated() {
		t.Fatal("DestroyGUI left the GUI created")
	}
	inst.DestroyGUI()
}

func TestGUIFloating(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain-guifloat", OpenOptions{})
	api, floating, ok := inst.GUIPreferredAPI()
	if !ok || api != GUIApiX11 || !floating {
		t.Fatalf("preferred API = %q/%v/%v", api, floating, ok)
	}
	if err := inst.CreateGUI(GUIApiX11, true); err != nil {
		t.Fatal(err)
	}
	if err := inst.SetGUITransient(GUIApiX11, 0x5678); err != nil {
		t.Fatalf("SetGUITransient: %v", err)
	}
	inst.SuggestGUITitle("Floating Gain")
	if err := inst.SetGUIParent(GUIApiX11, 0x1234); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("SetGUIParent on floating GUI = %v", err)
	}
	if err := inst.SetGUISize(100, 100); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("SetGUISize on floating GUI = %v", err)
	}
	if inst.CanResizeGUI() {
		t.Fatal("floating GUI reported resize support")
	}
	if _, _, ok := inst.AdjustGUISize(100, 100); ok {
		t.Fatal("floating GUI adjusted its size")
	}
	if _, err := inst.GUIGetResizeHints(); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("floating resize hints = %v", err)
	}
	if err := inst.ShowGUI(); err != nil {
		t.Fatal(err)
	}
	inst.DestroyGUI()
}

func TestGUIShowFailure(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain-guifail", OpenOptions{})
	if err := inst.CreateGUI(GUIApiX11, false); err != nil {
		t.Fatal(err)
	}
	if err := inst.ShowGUI(); err == nil {
		t.Fatal("ShowGUI succeeded for the failing fixture")
	}
	inst.DestroyGUI()
}

func TestGUINoExtension(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain-nogui", OpenOptions{})
	if inst.HasGUI() || inst.HasEditor() {
		t.Fatal("HasGUI/HasEditor = true")
	}
	if inst.GUISupported(GUIApiX11, false) {
		t.Fatal("GUISupported = true")
	}
	if err := inst.CreateGUI(GUIApiX11, false); err == nil {
		t.Fatal("CreateGUI succeeded")
	}
	if _, _, ok := inst.GUISize(); ok {
		t.Fatal("GUISize returned data")
	}
	if _, _, ok := inst.GUIPreferredAPI(); ok {
		t.Fatal("GUIPreferredAPI returned data")
	}
	if _, err := inst.GUIGetResizeHints(); err == nil {
		t.Fatal("GUIGetResizeHints succeeded")
	}
	if err := inst.ShowGUI(); err == nil {
		t.Fatal("ShowGUI succeeded")
	}
}

func TestGUIErrors(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	if err := inst.ShowGUI(); err == nil {
		t.Fatal("ShowGUI before create succeeded")
	}
	if err := inst.HideGUI(); err == nil {
		t.Fatal("HideGUI before create succeeded")
	}
	if err := inst.SetGUIParent(GUIApiX11, 1); err == nil {
		t.Fatal("SetGUIParent before create succeeded")
	}
	if err := inst.SetGUITransient(GUIApiX11, 1); err == nil {
		t.Fatal("SetGUITransient before create succeeded")
	}
	if err := inst.SetGUISize(100, 100); err == nil {
		t.Fatal("SetGUISize before create succeeded")
	}
	if inst.SetGUIScale(1) {
		t.Fatal("SetGUIScale before create succeeded")
	}
	if _, _, ok := inst.AdjustGUISize(100, 100); ok {
		t.Fatal("AdjustGUISize before create succeeded")
	}
	if _, err := inst.GUIGetResizeHints(); err == nil {
		t.Fatal("GUIGetResizeHints before create succeeded")
	}
	if err := inst.CreateGUI("wayland", false); err == nil {
		t.Fatal("CreateGUI accepted an unsupported API")
	}
	if err := inst.CreateGUI("", false); err == nil {
		t.Fatal("CreateGUI accepted an empty API")
	}
	if err := inst.CreateGUI(GUIApiX11, false); err != nil {
		t.Fatal(err)
	}
	if inst.SetGUIScale(math.NaN()) || inst.SetGUIScale(math.Inf(1)) {
		t.Fatal("SetGUIScale accepted a non-finite scale")
	}
	if err := inst.SetGUIParent(GUIApiWayland, 1); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("SetGUIParent(wayland) = %v, want ErrUnsupported", err)
	}
	if err := inst.SetGUITransient(GUIApiWayland, 1); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("SetGUITransient(wayland) = %v, want ErrUnsupported", err)
	}
	if err := inst.SetGUISize(0, 100); err == nil {
		t.Fatal("SetGUISize accepted zero width")
	}
	if err := inst.SetGUISize(100, -1); err == nil {
		t.Fatal("SetGUISize accepted a negative height")
	}
	if err := inst.Close(); err != nil {
		t.Fatal(err)
	}
	if err := inst.CreateGUI(GUIApiX11, false); !errors.Is(err, ErrClosed) {
		t.Fatalf("CreateGUI after Close = %v", err)
	}
	if err := inst.ShowGUI(); !errors.Is(err, ErrClosed) {
		t.Fatalf("ShowGUI after Close = %v", err)
	}
}

func TestGUICloseDestroys(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	if err := inst.CreateGUI(GUIApiX11, false); err != nil {
		t.Fatal(err)
	}
	if err := inst.Close(); err != nil {
		t.Fatal(err)
	}
	if inst.GUIIsCreated() {
		t.Fatal("Close left the GUI created")
	}
}

func TestGUIClosedRequests(t *testing.T) {
	t.Parallel()
	tests := []struct {
		fixture      string
		wasDestroyed bool
	}{
		{"gain-guiclosed", false},
		{"gain-guidestroyed", true},
	}
	for _, test := range tests {
		t.Run(test.fixture, func(t *testing.T) {
			inst := openFixture(t, test.fixture, OpenOptions{})
			if err := inst.CreateGUI(GUIApiX11, false); err != nil {
				t.Fatal(err)
			}
			if err := inst.HideGUI(); err != nil {
				t.Fatal(err)
			}
			requests := inst.TakeGUIRequests()
			if !requests.Hide || !requests.Closed {
				t.Fatalf("GUI requests = %+v", requests)
			}
			if requests.WasDestroyed != test.wasDestroyed {
				t.Fatalf("WasDestroyed = %v, want %v", requests.WasDestroyed, test.wasDestroyed)
			}
			inst.DestroyGUI()
		})
	}
}
