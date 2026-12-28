package pwnetpluginhost

import (
	"fmt"
	"math"
	"sync"
	"testing"

	"github.com/nyarla/plugwith/internal/clapfixture"
	"github.com/nyarla/plugwith/internal/vst2fixture"
	"github.com/nyarla/plugwith/internal/vst3fixture"
	netpluginhost "github.com/nyarla/plugwith/network/pluginhost"
	"github.com/nyarla/plugwith/network/proto"
)

func TestPWN204ParameterCapabilitiesAndErrorsAllFormats(t *testing.T) {
	requireNativeFormatFixtures(t)

	clapPath, err := clapfixture.BuildVariant("gain")
	if err != nil {
		t.Fatalf("build CLAP fixture: %v", err)
	}
	vst2Path, err := vst2fixture.BuildVariant("plugin")
	if err != nil {
		t.Fatalf("build VST2 fixture: %v", err)
	}
	vst3Path, err := vst3fixture.BuildVariant("gain")
	if err != nil {
		t.Fatalf("build VST3 fixture: %v", err)
	}

	cases := []struct {
		name          string
		format        string
		path          string
		count         int
		idPrefix      string
		targetID      string
		otherID       string
		unknownID     string
		wrongNSID     string
		readOnlyID    string
		firstDisplay  string
		targetDisplay string
	}{
		{
			name:          "clap",
			format:        netpluginhost.PluginFormatCLAP,
			path:          clapPath,
			count:         10,
			idPrefix:      "id:",
			targetID:      "id:1",
			otherID:       "id:2",
			unknownID:     "id:999",
			wrongNSID:     "index:0",
			readOnlyID:    "id:3",
			firstDisplay:  "+0.00 dB",
			targetDisplay: "-10.00 dB",
		},
		{
			name:          "vst2",
			format:        netpluginhost.PluginFormatVST2,
			path:          vst2Path,
			count:         2,
			idPrefix:      "index:",
			targetID:      "index:0",
			otherID:       "index:1",
			unknownID:     "index:9",
			wrongNSID:     "id:0",
			firstDisplay:  "0.50",
			targetDisplay: "0.25",
		},
		{
			name:          "vst3",
			format:        netpluginhost.PluginFormatVST3,
			path:          vst3Path,
			count:         4,
			idPrefix:      "id:",
			targetID:      "id:0",
			otherID:       "id:1",
			unknownID:     "id:999",
			wrongNSID:     "index:0",
			readOnlyID:    "id:3",
			firstDisplay:  "+50.00",
			targetDisplay: "+25.00",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := pluginTestConfig(t, tc.path)
			cfg.PluginFormat = tc.format
			instance, err := NewPluginInstance(cfg)
			if err != nil {
				t.Fatalf("NewPluginInstance: %v", err)
			}
			defer func() {
				if err := instance.Close(); err != nil {
					t.Errorf("Close: %v", err)
				}
			}()

			params, perr := instance.ListParams()
			if perr != nil {
				t.Fatalf("ListParams: %v", perr)
			}
			if len(params) != tc.count {
				t.Fatalf("ListParams len = %d, want %d", len(params), tc.count)
			}
			for index, param := range params {
				if param.Index != index {
					t.Fatalf("ListParams[%d].Index = %d", index, param.Index)
				}
				if len(param.ParameterID) <= len(tc.idPrefix) ||
					param.ParameterID[:len(tc.idPrefix)] != tc.idPrefix {
					t.Fatalf("ListParams[%d].ParameterID = %q, want prefix %q",
						index, param.ParameterID, tc.idPrefix)
				}
			}
			first := params[0]
			if first.ParameterID != tc.targetID || first.Name != "Gain" ||
				math.Abs(first.Value-0.5) > 1e-6 || math.Abs(first.DefaultValue-0.5) > 1e-6 ||
				first.Display != tc.firstDisplay || first.ReadOnly {
				t.Fatalf("ListParams[0] = %+v", first)
			}

			indexZero := 0
			got, perr := instance.GetParam(&indexZero, tc.targetID)
			if perr != nil {
				t.Fatalf("GetParam: %v", perr)
			}
			if got.Index != 0 || got.ParameterID != tc.targetID ||
				math.Abs(got.Value-0.5) > 1e-6 || got.Display != tc.firstDisplay {
				t.Fatalf("GetParam = %+v", got)
			}

			// Errors are distinguished by stable codes and non-empty messages.
			messages := map[proto.ErrorCode]string{}
			checkError := func(label string, gotPerr *proto.Error, want proto.ErrorCode) {
				t.Helper()
				if gotPerr == nil || gotPerr.Code != want {
					t.Fatalf("%s error = %v, want %s", label, gotPerr, want)
				}
				if gotPerr.Message == "" {
					t.Fatalf("%s error has an empty message", label)
				}
				if previous, ok := messages[want]; ok && previous != gotPerr.Message {
					// Different operations under the same code may have distinct
					// messages; both must still be non-empty and stable.
					if previous == "" {
						t.Fatalf("%s previous message is empty", label)
					}
				}
				messages[want] = gotPerr.Message
			}

			_, perr = instance.GetParam(nil, "")
			checkError("GetParam missing selector", perr, proto.ErrorCodeInvalidMessage)
			negative := -1
			_, perr = instance.GetParam(&negative, "")
			checkError("GetParam negative index", perr, proto.ErrorCodeInvalidMessage)
			for _, malformed := range []string{"gain", "id:", "id:01", "id:4294967296", "index:0x1"} {
				_, perr = instance.GetParam(nil, malformed)
				checkError("GetParam malformed "+malformed, perr, proto.ErrorCodeInvalidMessage)
			}
			_, perr = instance.GetParam(nil, tc.wrongNSID)
			checkError("GetParam wrong namespace", perr, proto.ErrorCodeParameterNotFound)
			_, perr = instance.GetParam(nil, tc.unknownID)
			checkError("GetParam unknown id", perr, proto.ErrorCodeParameterNotFound)
			unknownIndex := 99
			_, perr = instance.GetParam(&unknownIndex, "")
			checkError("GetParam unknown index", perr, proto.ErrorCodeParameterNotFound)
			_, perr = instance.GetParam(&indexZero, tc.otherID)
			checkError("GetParam mismatched selectors", perr, proto.ErrorCodeInvalidMessage)

			for _, value := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), -0.001, 1.001} {
				_, perr = instance.SetParam(nil, tc.targetID, value)
				checkError(fmt.Sprintf("SetParam value %v", value), perr, proto.ErrorCodeInvalidParameterValue)
			}
			_, perr = instance.SetParam(nil, tc.targetID, math.NaN())
			if perr == nil || perr.Code != proto.ErrorCodeInvalidParameterValue || perr.Message == "" {
				t.Fatalf("SetParam NaN error = %v", perr)
			}
			_, perr = instance.SetParam(nil, tc.unknownID, 0.5)
			checkError("SetParam unknown id", perr, proto.ErrorCodeParameterNotFound)
			if tc.readOnlyID != "" {
				_, perr = instance.SetParam(nil, tc.readOnlyID, 0.5)
				checkError("SetParam read-only", perr, proto.ErrorCodeParameterReadOnly)
				if messages[proto.ErrorCodeParameterReadOnly] == messages[proto.ErrorCodeParameterNotFound] ||
					messages[proto.ErrorCodeParameterReadOnly] == messages[proto.ErrorCodeInvalidParameterValue] {
					t.Fatalf("error messages are not distinguishable: %+v", messages)
				}
			}

			// Setting the same value succeeds, and setting a different value
			// updates the current value and display without changing the default.
			same, perr := instance.SetParam(nil, tc.targetID, 0.5)
			if perr != nil || math.Abs(same.Value-0.5) > 1e-6 || same.Display != tc.firstDisplay {
				t.Fatalf("SetParam(same) = %+v, %v", same, perr)
			}
			set, perr := instance.SetParam(nil, tc.targetID, 0.25)
			if perr != nil {
				t.Fatalf("SetParam: %v", perr)
			}
			if set.Index != 0 || set.ParameterID != tc.targetID ||
				math.Abs(set.Value-0.25) > 1e-6 || set.Display != tc.targetDisplay {
				t.Fatalf("SetParam = %+v, want value 0.25 display %q", set, tc.targetDisplay)
			}
			got, perr = instance.GetParam(nil, tc.targetID)
			if perr != nil || math.Abs(got.Value-0.25) > 1e-6 || got.Display != tc.targetDisplay {
				t.Fatalf("GetParam after set = %+v, %v", got, perr)
			}
			params, perr = instance.ListParams()
			if perr != nil {
				t.Fatalf("ListParams after set: %v", perr)
			}
			updated := params[0]
			if math.Abs(updated.Value-0.25) > 1e-6 || math.Abs(updated.DefaultValue-0.5) > 1e-6 ||
				updated.Display != tc.targetDisplay {
				t.Fatalf("ListParams[0] after set = %+v, want value 0.25 default 0.5 display %q",
					updated, tc.targetDisplay)
			}
			for _, boundary := range []float64{0, 1} {
				got, perr = instance.SetParam(nil, tc.targetID, boundary)
				if perr != nil || math.Abs(got.Value-boundary) > 1e-6 {
					t.Fatalf("SetParam(%v) = %+v, %v", boundary, got, perr)
				}
			}
		})
	}
}

func TestPWN204VST3ProgramChangeCapability(t *testing.T) {
	requireNativeFormatFixtures(t)

	programPath, err := vst3fixture.BuildVariant("gain-programchange")
	if err != nil {
		t.Fatalf("build VST3 programchange fixture: %v", err)
	}
	cfg := pluginTestConfig(t, programPath)
	cfg.PluginFormat = netpluginhost.PluginFormatVST3
	instance, err := NewPluginInstance(cfg)
	if err != nil {
		t.Fatalf("NewPluginInstance(programchange): %v", err)
	}
	defer func() {
		if err := instance.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	params, perr := instance.ListParams()
	if perr != nil {
		t.Fatalf("ListParams: %v", perr)
	}
	if len(params) != 5 {
		t.Fatalf("ListParams len = %d, want 5", len(params))
	}
	program := params[4]
	if program.Index != 4 || program.ParameterID != "id:4" || program.Name != "Program" ||
		program.StepCount != 1 || !program.Automatable || program.ReadOnly ||
		program.Value != 0 || program.DefaultValue != 0 || program.Display != "Init" {
		t.Fatalf("program change parameter = %+v", program)
	}
	set, perr := instance.SetParam(nil, "id:4", 1)
	if perr != nil || set.Value != 1 || set.Display != "Loud" {
		t.Fatalf("SetParam(program=1) = %+v, %v", set, perr)
	}
	got, perr := instance.GetParam(nil, "id:4")
	if perr != nil || got.Value != 1 || got.Display != "Loud" {
		t.Fatalf("GetParam(program) = %+v, %v", got, perr)
	}
	index := 4
	reset, perr := instance.SetParam(&index, "", 0)
	if perr != nil || reset.Value != 0 || reset.Display != "Init" {
		t.Fatalf("SetParam(program=0) = %+v, %v", reset, perr)
	}
	if _, perr := instance.GetParam(nil, "id:5"); perr == nil || perr.Code != proto.ErrorCodeParameterNotFound {
		t.Fatalf("GetParam(id:5) error = %v, want parameter_not_found", perr)
	}

	// The standard VST3 fixture has no program change parameter; its
	// parameter table ends at id:3.
	plainPath, err := vst3fixture.BuildVariant("gain")
	if err != nil {
		t.Fatalf("build VST3 gain fixture: %v", err)
	}
	plainCfg := pluginTestConfig(t, plainPath)
	plainCfg.PluginFormat = netpluginhost.PluginFormatVST3
	plain, err := NewPluginInstance(plainCfg)
	if err != nil {
		t.Fatalf("NewPluginInstance(gain): %v", err)
	}
	defer func() {
		if err := plain.Close(); err != nil {
			t.Errorf("Close(gain): %v", err)
		}
	}()
	plainParams, perr := plain.ListParams()
	if perr != nil || len(plainParams) != 4 {
		t.Fatalf("plain ListParams = %+v, %v, want 4", plainParams, perr)
	}
	if _, perr := plain.GetParam(nil, "id:4"); perr == nil || perr.Code != proto.ErrorCodeParameterNotFound {
		t.Fatalf("plain GetParam(id:4) error = %v, want parameter_not_found", perr)
	}
}

func TestPWN204ParameterRescanRejectsStaleIDs(t *testing.T) {
	requireNativeFormatFixtures(t)

	t.Run("clap rescan after process", func(t *testing.T) {
		path, err := clapfixture.BuildVariant("gain")
		if err != nil {
			t.Fatalf("build CLAP fixture: %v", err)
		}
		t.Setenv("PWCLAP_PARAM_DROP_AFTER_PROCESS", "1")
		instance, err := NewPluginInstance(pluginTestConfig(t, path))
		if err != nil {
			t.Fatalf("NewPluginInstance: %v", err)
		}
		defer func() {
			if err := instance.Close(); err != nil {
				t.Errorf("Close: %v", err)
			}
		}()
		params, perr := instance.ListParams()
		if perr != nil || len(params) != 10 || params[9].ParameterID != "id:10" {
			t.Fatalf("initial ListParams = %+v, %v", params, perr)
		}
		const frames = 8
		inputs := [][]float32{make([]float32, frames), make([]float32, frames)}
		outputs := [][]float32{make([]float32, frames), make([]float32, frames)}
		if err := instance.ProcessFloat(frames, inputs, outputs); err != nil {
			t.Fatalf("ProcessFloat: %v", err)
		}
		params, perr = instance.ListParams()
		if perr != nil {
			t.Fatalf("ListParams after rescan: %v", perr)
		}
		if len(params) != 9 || params[8].ParameterID != "id:9" {
			t.Fatalf("ListParams after rescan = %+v, want 9 parameters ending at id:9", params)
		}
		if _, perr := instance.GetParam(nil, "id:10"); perr == nil || perr.Code != proto.ErrorCodeParameterNotFound {
			t.Fatalf("GetParam stale id:10 error = %v, want parameter_not_found", perr)
		}
		if _, perr := instance.SetParam(nil, "id:10", 0.5); perr == nil || perr.Code != proto.ErrorCodeParameterNotFound {
			t.Fatalf("SetParam stale id:10 error = %v, want parameter_not_found", perr)
		}
		if got, perr := instance.GetParam(nil, "id:1"); perr != nil || got.ParameterID != "id:1" {
			t.Fatalf("GetParam surviving id:1 = %+v, %v", got, perr)
		}
	})

	t.Run("vst3 restart rescan", func(t *testing.T) {
		path, err := vst3fixture.BuildVariant("gain")
		if err != nil {
			t.Fatalf("build VST3 fixture: %v", err)
		}
		t.Setenv("PW_VST3_FIXTURE_DROP_LAST_ON_TRIGGER", "1")
		cfg := pluginTestConfig(t, path)
		cfg.PluginFormat = netpluginhost.PluginFormatVST3
		instance, err := NewPluginInstance(cfg)
		if err != nil {
			t.Fatalf("NewPluginInstance: %v", err)
		}
		defer func() {
			if err := instance.Close(); err != nil {
				t.Errorf("Close: %v", err)
			}
		}()
		params, perr := instance.ListParams()
		if perr != nil || len(params) != 4 || params[3].ParameterID != "id:3" {
			t.Fatalf("initial ListParams = %+v, %v", params, perr)
		}
		// Setting Trigger (id:2) makes the fixture request a restartComponent
		// rescan that removes its trailing Read Only parameter (id:3).
		if _, perr := instance.SetParam(nil, "id:2", 1); perr != nil {
			t.Fatalf("SetParam(trigger): %v", perr)
		}
		params, perr = instance.ListParams()
		if perr != nil {
			t.Fatalf("ListParams after restart: %v", perr)
		}
		if len(params) != 3 || params[2].ParameterID != "id:2" {
			t.Fatalf("ListParams after restart = %+v, want 3 parameters ending at id:2", params)
		}
		if _, perr := instance.GetParam(nil, "id:3"); perr == nil || perr.Code != proto.ErrorCodeParameterNotFound {
			t.Fatalf("GetParam stale id:3 error = %v, want parameter_not_found", perr)
		}
		if _, perr := instance.SetParam(nil, "id:3", 0.5); perr == nil || perr.Code != proto.ErrorCodeParameterNotFound {
			t.Fatalf("SetParam stale id:3 error = %v, want parameter_not_found", perr)
		}
		if got, perr := instance.GetParam(nil, "id:0"); perr != nil || got.ParameterID != "id:0" {
			t.Fatalf("GetParam surviving id:0 = %+v, %v", got, perr)
		}
	})
}

func TestPWN204ParameterSetDuringProcessingAllFormats(t *testing.T) {
	requireNativeFormatFixtures(t)

	clapPath, err := clapfixture.BuildVariant("gain")
	if err != nil {
		t.Fatalf("build CLAP fixture: %v", err)
	}
	vst2Path, err := vst2fixture.BuildVariant("plugin")
	if err != nil {
		t.Fatalf("build VST2 fixture: %v", err)
	}
	vst3Path, err := vst3fixture.BuildVariant("gain")
	if err != nil {
		t.Fatalf("build VST3 fixture: %v", err)
	}
	clapLow := float64(math.Pow(10, -10.0/20.0))
	cases := []struct {
		name    string
		format  string
		path    string
		paramID string
		low     float64
		high    float64
	}{
		{
			name:    "clap",
			format:  netpluginhost.PluginFormatCLAP,
			path:    clapPath,
			paramID: "id:1",
			low:     clapLow,
			high:    1,
		},
		{
			name:    "vst2",
			format:  netpluginhost.PluginFormatVST2,
			path:    vst2Path,
			paramID: "index:0",
			low:     0.25,
			high:    0.5,
		},
		{
			name:    "vst3",
			format:  netpluginhost.PluginFormatVST3,
			path:    vst3Path,
			paramID: "id:0",
			low:     0.25,
			high:    0.5,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := pluginTestConfig(t, tc.path)
			cfg.PluginFormat = tc.format
			instance, err := NewPluginInstance(cfg)
			if err != nil {
				t.Fatalf("NewPluginInstance: %v", err)
			}
			defer func() {
				if err := instance.Close(); err != nil {
					t.Errorf("Close: %v", err)
				}
			}()

			const frames = 32
			inputs := [][]float32{make([]float32, frames), make([]float32, frames)}
			outputs := [][]float32{make([]float32, frames), make([]float32, frames)}
			for channel := range inputs {
				for frame := range inputs[channel] {
					inputs[channel][frame] = 1
				}
			}
			matchesGain := func(value float64) bool {
				const epsilon = 1e-5
				return math.Abs(value-tc.low) <= epsilon || math.Abs(value-tc.high) <= epsilon
			}

			stop := make(chan struct{})
			errCh := make(chan error, 4)
			started := make(chan struct{})
			var startOnce sync.Once
			signalStarted := func() { startOnce.Do(func() { close(started) }) }
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				defer signalStarted()
				blocks := 0
				for {
					select {
					case <-stop:
						if blocks == 0 {
							errCh <- fmt.Errorf("no audio blocks processed")
						} else {
							errCh <- nil
						}
						return
					default:
					}
					if err := instance.ProcessFloat(frames, inputs, outputs); err != nil {
						errCh <- err
						return
					}
					blocks++
					signalStarted()
					first := float64(outputs[0][0])
					if math.IsNaN(first) || math.IsInf(first, 0) || !matchesGain(first) {
						errCh <- fmt.Errorf("block %d output[0][0] = %v, want %v or %v",
							blocks, first, tc.low, tc.high)
						return
					}
					for channel := range outputs {
						for frame := range outputs[channel] {
							value := float64(outputs[channel][frame])
							if math.IsNaN(value) || math.IsInf(value, 0) ||
								math.Abs(value-first) > 1e-5 || !matchesGain(value) {
								errCh <- fmt.Errorf("block %d output[%d][%d] = %v, block gain %v",
									blocks, channel, frame, value, first)
								return
							}
						}
					}
				}
			}()
			go func() {
				defer wg.Done()
				// Ensure at least one audio block has been processed before
				// the parameter loop can stop the processing goroutine.
				<-started
				for iteration := 0; iteration < 30; iteration++ {
					value := 0.25
					if iteration%2 == 1 {
						value = 0.5
					}
					if _, perr := instance.SetParam(nil, tc.paramID, value); perr != nil {
						errCh <- perr
						close(stop)
						return
					}
					if _, perr := instance.GetParam(nil, tc.paramID); perr != nil {
						errCh <- perr
						close(stop)
						return
					}
					if _, perr := instance.ListParams(); perr != nil {
						errCh <- perr
						close(stop)
						return
					}
				}
				close(stop)
				errCh <- nil
			}()
			wg.Wait()
			close(errCh)
			for err := range errCh {
				if err != nil {
					t.Fatalf("concurrent parameter/process error: %v", err)
				}
			}

			// The final host set must still be applied consistently to audio.
			if _, perr := instance.SetParam(nil, tc.paramID, 0.25); perr != nil {
				t.Fatalf("final SetParam: %v", perr)
			}
			if err := instance.ProcessFloat(frames, inputs, outputs); err != nil {
				t.Fatalf("final ProcessFloat: %v", err)
			}
			for channel := range outputs {
				for frame := range outputs[channel] {
					value := float64(outputs[channel][frame])
					if math.Abs(value-tc.low) > 1e-5 {
						t.Fatalf("final output[%d][%d] = %v, want %v",
							channel, frame, value, tc.low)
					}
				}
			}
		})
	}
}
