package ctl

import (
	"testing"
)

func TestPWN304AudioRingSplitJoinWrapAndOverflow(t *testing.T) {
	ring := newAudioRing(2, 8)
	// Write 5 frames per channel; ch0 = 0..4, ch1 = 100..104.
	src := []float32{
		0, 1, 2, 3, 4,
		100, 101, 102, 103, 104,
	}
	if n := ring.writeFlat(src, 5, 5); n != 5 {
		t.Fatalf("writeFlat = %d, want 5", n)
	}
	if ring.buffered() != 5 {
		t.Fatalf("buffered = %d, want 5", ring.buffered())
	}
	// Read 3 frames, retaining 2 frames.
	dst := make([]float32, 2*3)
	if n := ring.readFlat(dst, 3, 3); n != 3 {
		t.Fatalf("readFlat = %d, want 3", n)
	}
	want := []float32{0, 1, 2, 100, 101, 102}
	for i := range want {
		if dst[i] != want[i] {
			t.Fatalf("readFlat[%d] = %v, want %v", i, dst[i], want[i])
		}
	}
	// Write 6 more frames to wrap around the ring (remaining 2 + 6 = 8).
	src2 := []float32{
		10, 11, 12, 13, 14, 15,
		110, 111, 112, 113, 114, 115,
	}
	if n := ring.writeFlat(src2, 6, 6); n != 6 {
		t.Fatalf("wrap writeFlat = %d, want 6", n)
	}
	if ring.buffered() != 8 {
		t.Fatalf("buffered after wrap = %d, want 8", ring.buffered())
	}
	// A non-overwriting write accepts nothing when full.
	if n := ring.writeFlat(src2, 6, 6); n != 0 {
		t.Fatalf("full writeFlat = %d, want 0", n)
	}
	// Read 8 frames in two different chunk sizes to exercise split/join.
	first := make([]float32, 2*5)
	if n := ring.readFlat(first, 5, 5); n != 5 {
		t.Fatalf("read split 5 = %d, want 5", n)
	}
	wantFirst := []float32{3, 4, 10, 11, 12, 103, 104, 110, 111, 112}
	for i := range wantFirst {
		if first[i] != wantFirst[i] {
			t.Fatalf("first[%d] = %v, want %v", i, first[i], wantFirst[i])
		}
	}
	second := make([]float32, 2*4)
	if n := ring.readFlat(second, 4, 4); n != 3 {
		t.Fatalf("read split 3 = %d, want 3", n)
	}
	wantSecond := []float32{13, 14, 15, 0, 113, 114, 115, 0}
	for i := 0; i < 3; i++ {
		if second[i] != wantSecond[i] {
			t.Fatalf("second[%d] = %v, want %v", i, second[i], wantSecond[i])
		}
		if second[4+i] != wantSecond[4+i] {
			t.Fatalf("second[%d] = %v, want %v", 4+i, second[4+i], wantSecond[4+i])
		}
	}
	if ring.buffered() != 0 {
		t.Fatalf("buffered after drain = %d, want 0", ring.buffered())
	}

	// Overwrite mode drops the oldest frames to retain the newest ones.
	if n, dropped := ring.writeFlatOverwrite(src, 5, 5); n != 5 || dropped != 0 {
		t.Fatalf("pre-overwrite write = (%d, %d), want (5, 0)", n, dropped)
	}
	if n, dropped := ring.writeFlatOverwrite(src2, 6, 6); n != 6 || dropped != 3 {
		t.Fatalf("second pre-overwrite write = (%d, %d), want (6, 3)", n, dropped)
	}
	// Ring now holds 8 frames; write 4 new frames and drop 4 oldest.
	extra := []float32{20, 21, 22, 23, 120, 121, 122, 123}
	n, dropped := ring.writeFlatOverwrite(extra, 4, 4)
	if n != 4 || dropped != 4 {
		t.Fatalf("writeFlatOverwrite = (%d, %d), want (4, 4)", n, dropped)
	}
	got := make([]float32, 2*8)
	if n := ring.readFlat(got, 8, 8); n != 8 {
		t.Fatalf("read after overwrite = %d, want 8", n)
	}
	// Remaining old frames were the last 4 written: 13,14,15, then? Let's
	// derive from sequence: after reading first/second ring empty; wrote 5
	// (0..4/100..104) + 6 (10..15/110..115) leaving last 4 of that combined
	// stream (12,13,14,15 / 112..115), then append 4 extra frames -> 12..15,
	// 20..23.
	wantCh0 := []float32{12, 13, 14, 15, 20, 21, 22, 23}
	wantCh1 := []float32{112, 113, 114, 115, 120, 121, 122, 123}
	for i := 0; i < 8; i++ {
		if got[i] != wantCh0[i] || got[8+i] != wantCh1[i] {
			t.Fatalf("overwrite result at %d = (%v, %v), want (%v, %v)",
				i, got[i], got[8+i], wantCh0[i], wantCh1[i])
		}
	}

	// Per-channel API preserves the same layout and overwrite behavior.
	srcChannels := [][]float32{{1, 2, 3}, {4, 5, 6}}
	if n := ring.writeChannels(srcChannels, 3); n != 3 {
		t.Fatalf("writeChannels = %d, want 3", n)
	}
	dstChannels := [][]float32{{0, 0, 0}, {0, 0, 0}}
	if n := ring.readChannels(dstChannels, 3); n != 3 {
		t.Fatalf("readChannels = %d, want 3", n)
	}
	if dstChannels[0][0] != 1 || dstChannels[0][2] != 3 ||
		dstChannels[1][0] != 4 || dstChannels[1][2] != 6 {
		t.Fatalf("readChannels result = %v", dstChannels)
	}

	// Silence fill overwrites oldest data and returns dropped count.
	if n := ring.writeChannels(srcChannels, 3); n != 3 {
		t.Fatalf("write before silence = %d", n)
	}
	fill := make([]float32, 2*8)
	if n, dropped := ring.writeZeroFlatOverwrite(6); n != 6 || dropped != 1 {
		t.Fatalf("writeZeroFlatOverwrite = (%d, %d), want (6, 1)", n, dropped)
	}
	if n := ring.readFlat(fill, 8, 8); n != 8 {
		t.Fatalf("read silence = %d, want 8", n)
	}
	if fill[0] != 2 || fill[1] != 3 || fill[8] != 5 || fill[9] != 6 {
		t.Fatalf("oldest remaining samples = (%v, %v, %v, %v), want (2, 3, 5, 6)",
			fill[0], fill[1], fill[8], fill[9])
	}
	for ch := 0; ch < 2; ch++ {
		for frame := 2; frame < 8; frame++ {
			if fill[ch*8+frame] != 0 {
				t.Fatalf("silence sample ch%d frame%d = %v, want 0",
					ch, frame, fill[ch*8+frame])
			}
		}
	}
}
