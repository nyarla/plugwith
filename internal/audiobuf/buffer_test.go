package audiobuf

import "testing"

func TestAllocFloat32(t *testing.T) {
	if got := AllocFloat32(0, 8); got != nil {
		t.Errorf("AllocFloat32(0) = %v, want nil", got)
	}
	buffers := AllocFloat32(2, 4)
	if len(buffers) != 2 || len(buffers[0]) != 4 || len(buffers[1]) != 4 {
		t.Fatalf("AllocFloat32 = %d channels of %d/%d", len(buffers), len(buffers[0]), len(buffers[1]))
	}
	if &buffers[0][0] == &buffers[1][0] {
		t.Error("AllocFloat32 shared a backing array between channels")
	}
	if got := AllocFloat32(1, -1); len(got) != 1 || len(got[0]) != 0 {
		t.Errorf("AllocFloat32 negative frames = %v", got)
	}
}

func TestAllocFloat64(t *testing.T) {
	if got := AllocFloat64(-1, 8); got != nil {
		t.Errorf("AllocFloat64(-1) = %v, want nil", got)
	}
	buffers := AllocFloat64(3, 5)
	if len(buffers) != 3 || len(buffers[2]) != 5 {
		t.Fatalf("AllocFloat64 = %v", buffers)
	}
}

func TestResizeViews(t *testing.T) {
	views := make([][]float32, 1, 4)
	got := ResizeViews(views, 3)
	if len(got) != 3 || cap(got) != 4 {
		t.Fatalf("ResizeViews reuse = len %d cap %d, want 3/4", len(got), cap(got))
	}
	grown := ResizeViews(views, 5)
	if len(grown) != 5 {
		t.Fatalf("ResizeViews grow = len %d, want 5", len(grown))
	}
	if empty := ResizeViews(views, 0); len(empty) != 0 {
		t.Errorf("ResizeViews(0) = len %d", len(empty))
	}
}
