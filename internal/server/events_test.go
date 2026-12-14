package server

import (
	"sync"
	"testing"
	"time"

	"tokenpulse/internal/bench"
)

// recv waits for one event from ch or fails the test on timeout.
func recv(t *testing.T, name string, ch chan any) any {
	t.Helper()
	select {
	case evt, ok := <-ch:
		if !ok {
			t.Fatalf("subscriber %s: channel closed unexpectedly", name)
		}
		return evt
	case <-time.After(2 * time.Second):
		t.Fatalf("subscriber %s timed out waiting for an event", name)
		return nil
	}
}

// TestEventHubFanOut pins the multi-subscriber guarantee the hub exists for:
// every subscriber must receive every broadcast event. The bug it fixes was
// two viewers of the same run splitting events between one shared channel, so
// each saw only half the stream.
func TestEventHubFanOut(t *testing.T) {
	hub := newEventHub()

	a, ok := hub.subscribe()
	if !ok {
		t.Fatal("subscribe on open hub failed")
	}
	b, ok := hub.subscribe()
	if !ok {
		t.Fatal("second subscribe on open hub failed")
	}

	hub.broadcast(map[string]any{"type": "point", "seq": 1})
	hub.broadcast(map[string]any{"type": "finished"})

	// Both subscribers must see both events, in order.
	for name, ch := range map[string]chan any{"a": a, "b": b} {
		evt := recv(t, name, ch)
		if m, ok := evt.(map[string]any); !ok || m["type"] != "point" {
			t.Errorf("subscriber %s: first event = %v, want point", name, evt)
		}
		evt = recv(t, name, ch)
		if m, ok := evt.(map[string]any); !ok || m["type"] != "finished" {
			t.Errorf("subscriber %s: second event = %v, want finished", name, evt)
		}
	}
}

// TestEventHubReplaysCfgToLateSubscriber pins the start-race guarantee: the
// engine emits "cfg" the moment Run() starts, but the browser only subscribes
// after the POST /api/runs response lands and its EventSource is open. A
// subscriber connecting after that emission must still receive cfg, or the
// monitor never learns the run's tiers/scenarios and its progress chips and
// expected totals stay empty (the regression the hub refactor introduced).
func TestEventHubReplaysCfgToLateSubscriber(t *testing.T) {
	hub := newEventHub()

	// The engine's cfg broadcast lands while nobody is subscribed yet.
	cfgEvt := map[string]any{"type": bench.EventCfg, "cfg": map[string]any{"contexts": []int{4096}}}
	hub.broadcast(cfgEvt)

	// The browser connects afterwards: cfg must be queued on its channel at
	// connect time, ahead of anything broadcast later.
	late, ok := hub.subscribe()
	if !ok {
		t.Fatal("subscribe on open hub failed")
	}

	// A second, later subscriber gets the same replay before live events.
	later, ok := hub.subscribe()
	if !ok {
		t.Fatal("second late subscribe failed")
	}
	hub.broadcast(map[string]any{"type": "point", "seq": 1})
	for name, ch := range map[string]chan any{"late": late, "later": later} {
		if evt := recv(t, name, ch); !isCfgEvent(evt) {
			t.Errorf("subscriber %s: first event = %v, want cfg replay", name, evt)
		}
		if evt := recv(t, name, ch); !isType(evt, "point") {
			t.Errorf("subscriber %s: second event = %v, want point", name, evt)
		}
	}
}

func isCfgEvent(evt any) bool { return isType(evt, bench.EventCfg) }

func isType(evt any, want string) bool {
	m, ok := evt.(map[string]any)
	return ok && m["type"] == want
}

// TestEventHubCloseSemantics covers the run-finished path: closeHub closes
// every subscriber channel (ending SSE loops), a late subscribe reports the
// run as finished, and broadcasts/unsubscribes after close are safe no-ops.
func TestEventHubCloseSemantics(t *testing.T) {
	hub := newEventHub()
	a, ok := hub.subscribe()
	if !ok {
		t.Fatal("subscribe failed")
	}

	hub.closeHub()

	// The subscriber channel must be closed so the handler loop ends.
	select {
	case _, ok := <-a:
		if ok {
			t.Error("closed hub delivered an event instead of closing the channel")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("closeHub did not close the subscriber channel")
	}

	// Late subscriber: the run already finished — the handler must get ok=false
	// (and serve a 404) instead of hanging on a dead stream.
	if _, ok := hub.subscribe(); ok {
		t.Error("subscribe after closeHub should report the run as finished")
	}

	// Neither of these may panic.
	hub.broadcast(map[string]any{"type": "point"})
	hub.unsubscribe(a) // already closed by closeHub — must be a no-op
	hub.unsubscribe(a) // double unsubscribe — must stay a no-op
}

// TestEventHubUnsubscribeKeepsOthers checks that removing one subscriber does
// not disturb the rest: their channels stay open and keep receiving events.
func TestEventHubUnsubscribeKeepsOthers(t *testing.T) {
	hub := newEventHub()
	a, _ := hub.subscribe()
	b, _ := hub.subscribe()

	hub.unsubscribe(a)

	// a's channel is closed after unsubscribe.
	select {
	case _, ok := <-a:
		if ok {
			t.Error("unsubscribed channel delivered an event")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("unsubscribe did not close the subscriber channel")
	}

	// b still receives broadcasts.
	hub.broadcast("evt")
	evt := recv(t, "b", b)
	if evt != "evt" {
		t.Errorf("subscriber b got %v, want evt", evt)
	}
}

// TestEventHubConcurrentAccess hammers subscribe/broadcast/unsubscribe and
// closeHub from multiple goroutines under the race detector: the hub must not
// panic, deadlock, or double-close.
func TestEventHubConcurrentAccess(t *testing.T) {
	hub := newEventHub()
	var wg sync.WaitGroup

	for i := range 8 {
		wg.Go(func() {
			for range 100 {
				ch, ok := hub.subscribe()
				if !ok {
					return // hub closed mid-flight: legal
				}
				hub.broadcast(i)
				// Drain once so the buffer never stays full.
				select {
				case <-ch:
				default:
				}
				hub.unsubscribe(ch)
			}
		})
	}

	wg.Go(func() {
		for j := range 500 {
			hub.broadcast(j)
		}
	})

	wg.Wait()
	hub.closeHub()
	if _, ok := hub.subscribe(); ok {
		t.Error("subscribe after closeHub should report the run as finished")
	}
}
