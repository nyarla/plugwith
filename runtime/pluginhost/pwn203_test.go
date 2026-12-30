package pluginhost

import "testing"

func TestPWN203VST2AutomationAsOutputParameterChanges(t *testing.T) {
	t.Run("without automate callback", func(t *testing.T) {
		host := pwn105Open(t, "vst2", "plugin-param-step", OpenOptions{})
		pwn105Prepare(t, host)
		const frames = 8
		values := make([]float32, 0, 2)
		for call := 0; call < 2; call++ {
			in := pwn105Channels(2, frames, 0)
			out := pwn105Channels(2, frames, 0)
			if _, err := host.ProcessFloat(frames, in, out, nil); err != nil {
				t.Fatalf("ProcessFloat %d: %v", call, err)
			}
			changes := host.TakeOutputParameterChanges()
			if len(changes) != 1 {
				t.Fatalf("TakeOutputParameterChanges %d = %+v, want 1 change", call, changes)
			}
			if changes[0].Index != 1 || changes[0].Value != float32(call) {
				t.Fatalf("change %d = %+v, want index 1 value %d", call, changes[0], call)
			}
			values = append(values, changes[0].Value)
		}
		if len(values) != 2 || values[0] != 0 || values[1] != 1 {
			t.Fatalf("automation values = %v, want [0 1]", values)
		}
		if again := host.TakeOutputParameterChanges(); again != nil {
			t.Fatalf("second TakeOutputParameterChanges = %+v, want nil", again)
		}
	})

	t.Run("with automate callback does not duplicate", func(t *testing.T) {
		var got []float32
		host := pwn105Open(t, "vst2", "plugin-param-step", OpenOptions{
			Callbacks: Callbacks{
				Automate: func(index int32, value float32) {
					if index != 1 {
						t.Errorf("Automate index = %d, want 1", index)
					}
					got = append(got, value)
				},
			},
		})
		pwn105Prepare(t, host)
		const frames = 8
		for call := 0; call < 2; call++ {
			in := pwn105Channels(2, frames, 0)
			out := pwn105Channels(2, frames, 0)
			if _, err := host.ProcessFloat(frames, in, out, nil); err != nil {
				t.Fatalf("ProcessFloat %d: %v", call, err)
			}
			if changes := host.TakeOutputParameterChanges(); changes != nil {
				t.Fatalf("TakeOutputParameterChanges with callback = %+v, want nil", changes)
			}
		}
		if len(got) != 2 || got[0] != 0 || got[1] != 1 {
			t.Fatalf("Automate values = %v, want [0 1]", got)
		}
	})
}
