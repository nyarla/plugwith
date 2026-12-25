package vst3plugin

import (
	"testing"

	"github.com/nyarla/plugwith/runtime/pluginhost"
)

func testDescription() pluginhost.Description {
	return pluginhost.Description{
		Name:        "Gain",
		Vendor:      "nyarla",
		Product:     "Gain",
		Version:     pluginhost.VersionNumber("1.2.3"),
		VersionText: "1.2.3",
		UniqueID:    0x74736574,
		SourcePath:  "/plugins/a/Gain.vst3",
		SourceID:    "0123456789abcdef0123456789abcdef",
	}
}

func TestPluginUIDsIgnoreSourcePathWithSourceID(t *testing.T) {
	t.Parallel()
	first := testDescription()
	second := testDescription()
	second.SourcePath = "/somewhere/else/Gain.vst3"

	firstProcessor, firstController := pluginUIDs(first)
	secondProcessor, secondController := pluginUIDs(second)
	if firstProcessor != secondProcessor {
		t.Errorf("processor ID changed with the source path: %x != %x", firstProcessor, secondProcessor)
	}
	if firstController != secondController {
		t.Errorf("controller ID changed with the source path: %x != %x", firstController, secondController)
	}
}

func TestPluginUIDsIgnoreSourcePathWithUniqueIDOnly(t *testing.T) {
	t.Parallel()
	first := testDescription()
	first.SourceID = ""
	second := first
	second.SourcePath = "/somewhere/else/Gain.vst3"

	firstProcessor, firstController := pluginUIDs(first)
	secondProcessor, secondController := pluginUIDs(second)
	if firstProcessor != secondProcessor || firstController != secondController {
		t.Error("class IDs changed with the source path although the inner plugin has a unique ID")
	}
}

func TestPluginUIDsUseSourcePathWithoutStableIDs(t *testing.T) {
	t.Parallel()
	first := testDescription()
	first.SourceID = ""
	first.UniqueID = 0
	second := first
	second.SourcePath = "/somewhere/else/Gain.vst3"

	firstProcessor, _ := pluginUIDs(first)
	secondProcessor, _ := pluginUIDs(second)
	if firstProcessor == secondProcessor {
		t.Error("class IDs did not change although neither a source ID nor a unique ID was available")
	}
}

func TestPluginUIDsDistinguishSourceAndController(t *testing.T) {
	t.Parallel()
	processor, controller := pluginUIDs(testDescription())
	if isZeroUID(processor) {
		t.Error("processor class ID is all zero")
	}
	if isZeroUID(controller) {
		t.Error("controller class ID is all zero")
	}
	if processor == controller {
		t.Error("processor and controller class IDs are equal")
	}
}

func TestPluginUIDsChangeWithSidecarIdentity(t *testing.T) {
	t.Parallel()
	first := testDescription()
	second := first
	second.Name = "Gain (wrapped)"

	firstProcessor, _ := pluginUIDs(first)
	secondProcessor, _ := pluginUIDs(second)
	if firstProcessor == secondProcessor {
		t.Error("class IDs did not change with the wrapper display name")
	}
}
