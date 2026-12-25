package pluginhost

import "testing"

func TestOpenOptionsReachInnerAdapters(t *testing.T) {
	t.Parallel()
	opts := OpenOptions{
		SampleRate:     96000,
		BlockSize:      128,
		MaxBlockFrames: 16384,
	}

	clapPath := buildTracedCLAPFixture(t)
	clapHost, err := openCLAPHosted(clapPath, "", opts)
	if err != nil {
		t.Fatalf("openCLAPHosted: %v", err)
	}
	clapInner, ok := clapHost.(*mainThreadHosted).Hosted.(*clapHosted)
	if !ok {
		t.Fatalf("CLAP host type = %T", clapHost.(*mainThreadHosted).Hosted)
	}
	if clapInner.sampleRate != opts.SampleRate || clapInner.blockSize != opts.BlockSize || clapInner.maxBlock != opts.MaxBlockFrames {
		t.Fatalf("CLAP options = rate %v block %d max %d, want %+v",
			clapInner.sampleRate, clapInner.blockSize, clapInner.maxBlock, opts)
	}
	if err := clapHost.Close(); err != nil {
		t.Fatalf("CLAP Close: %v", err)
	}

	vst3Path := buildTracedVST3Fixture(t)
	vst3Host, err := openVST3Hosted(vst3Path, "", opts)
	if err != nil {
		t.Fatalf("openVST3Hosted: %v", err)
	}
	vst3Inner, ok := vst3Host.(*mainThreadHosted).Hosted.(*vst3Hosted)
	if !ok {
		t.Fatalf("VST3 host type = %T", vst3Host.(*mainThreadHosted).Hosted)
	}
	if vst3Inner.sampleRate != opts.SampleRate || vst3Inner.blockSize != opts.BlockSize || vst3Inner.maxBlock != opts.MaxBlockFrames {
		t.Fatalf("VST3 options = rate %v block %d max %d, want %+v",
			vst3Inner.sampleRate, vst3Inner.blockSize, vst3Inner.maxBlock, opts)
	}
	if err := vst3Host.Close(); err != nil {
		t.Fatalf("VST3 Close: %v", err)
	}
}
