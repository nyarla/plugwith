package audiostop

import (
	"sync"
	"testing"
	"time"
)

func TestHandshakeWaitWithoutRequest(t *testing.T) {
	var h Handshake
	if !h.Wait(0) || !h.Wait(time.Second) {
		t.Error("Wait returned false without a pending request")
	}
}

func TestHandshakeCompleteWakesWaiter(t *testing.T) {
	var h Handshake
	h.Begin()
	if !h.TakeRequest() {
		t.Fatal("Begin did not record a request")
	}
	if h.TakeRequest() {
		t.Fatal("TakeRequest returned true twice")
	}
	go func() {
		time.Sleep(5 * time.Millisecond)
		h.Complete()
	}()
	if !h.Wait(time.Second) {
		t.Fatal("Wait timed out after Complete")
	}
}

func TestHandshakeTimeoutAndCancel(t *testing.T) {
	var h Handshake
	h.Begin()
	if h.Wait(5 * time.Millisecond) {
		t.Fatal("Wait succeeded without Complete")
	}
	h.Cancel()
	if h.TakeRequest() {
		t.Error("Cancel left the request set")
	}
	if !h.Wait(0) {
		t.Error("Wait reported a pending request after Cancel")
	}
}

func TestHandshakeBeginPublishesChannelBeforeRequest(t *testing.T) {
	var h Handshake
	h.mu.Lock()
	done := make(chan struct{})
	go func() {
		h.Begin()
		close(done)
	}()
	// Begin must block on h.mu before it can set the request flag. An audio
	// thread observing the flag here could otherwise complete before the
	// channel exists and leave Wait blocked until its timeout.
	time.Sleep(5 * time.Millisecond)
	if h.TakeRequest() {
		h.mu.Unlock()
		t.Fatal("Begin published the request before creating the completion channel")
	}
	h.mu.Unlock()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Begin did not finish after releasing the lock")
	}
	if !h.TakeRequest() {
		t.Fatal("Begin did not publish the request")
	}
	h.Complete()
	if !h.Wait(time.Second) {
		t.Fatal("Complete did not wake Wait")
	}
}

func TestHandshakeRepeatedBeginSharesCompletion(t *testing.T) {
	var h Handshake
	h.Begin()
	h.Begin()
	h.Complete()
	if !h.Wait(time.Second) {
		t.Error("repeated Begin lost the completion channel")
	}
}

func TestHandshakeZeroTimeout(t *testing.T) {
	var h Handshake
	h.Begin()
	if h.Wait(0) {
		t.Error("Wait(0) succeeded before Complete")
	}
	h.Complete()
	if !h.Wait(0) {
		t.Error("Wait(0) failed after Complete")
	}
}

func TestHandshakeConcurrentBeginComplete(t *testing.T) {
	var h Handshake
	var wg sync.WaitGroup
	for i := 0; i < 200; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			h.Begin()
			h.TakeRequest()
		}()
		go func() {
			defer wg.Done()
			h.Complete()
		}()
	}
	wg.Wait()
	h.Cancel()
	if !h.Wait(0) {
		t.Error("Wait did not settle after concurrent Begin/Complete")
	}
}
