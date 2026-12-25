package clap

import (
	"testing"
	"time"
)

func waitForTimer(t *testing.T, inst *Instance) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		inst.FireTimers()
		if value, ok := inst.ParameterValue(5); ok && value > 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("plugin timer did not fire")
}

func TestFireTimers(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	_ = inst.TakeRequests() // clear the requests made by Activate
	if value, _ := inst.ParameterValue(5); value != 0 {
		t.Fatalf("initial timer ticks = %v", value)
	}
	waitForTimer(t, inst)
	if value, _ := inst.ParameterValue(5); value < 1 {
		t.Fatalf("timer ticks = %v", value)
	}
	requests := inst.TakeRequests()
	if !requests.Callback {
		t.Fatalf("timer did not request a main-thread callback: %+v", requests)
	}
}

func TestFireTimersWithoutExtension(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain-notimer", OpenOptions{})
	time.Sleep(30 * time.Millisecond)
	inst.FireTimers()
	if value, _ := inst.ParameterValue(5); value != 0 {
		t.Fatalf("timer ticks = %v, want 0", value)
	}
}

func TestFireTimersAfterClose(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	_ = inst.Close()
	inst.FireTimers()
	var nilInstance *Instance
	nilInstance.FireTimers()
}
