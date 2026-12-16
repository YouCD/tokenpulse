package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"

	"tokenpulse/internal/bench"

	"github.com/gin-gonic/gin"
	"github.com/youcd/toolkit/log"
)

// subscriberChannelBuf is the per-subscriber event buffer. Result events are
// guaranteed delivery upstream (the engine blocks until they are accepted), so
// this buffer only absorbs brief bursts between the hub and a slow client.
// Preview frames are the flood source (one per streamed chunk), so the buffer
// has to cover a multi-second stall of the client's main thread — at 64 slots
// a busy tab could overflow it and lose a point event outright (the 11/12
// incident). 256 slots keep the drop-instead-of-stall semantics but give the
// client a much wider grace window; the frontend still reconciles any residual
// gap from the REST detail API at settle.
const subscriberChannelBuf = 256

// eventHub fans one run's events out to every SSE subscriber. The engine emits
// to a single channel; without a fan-out, two viewers of the same run would
// compete for each event and both would see an incomplete stream. Every
// subscriber gets its own channel and receives every broadcast event.
type eventHub struct {
	mu     sync.Mutex
	closed bool
	subs   map[chan any]struct{}
	// cfg caches the run's "cfg" event. The engine emits cfg the instant
	// Run() starts, but a browser only subscribes once the POST /api/runs
	// response has landed and the EventSource is open — that race window
	// would otherwise drop cfg for every subscriber, so the monitor never
	// learns the run's tiers/scenarios and its progress chips and expected
	// totals stay empty. Every subscriber is replayed the cached cfg at
	// connect time, before any live event.
	cfg any
}

func newEventHub() *eventHub {
	return &eventHub{subs: make(map[chan any]struct{})}
}

// subscribe returns a fresh subscriber channel. ok is false when the run has
// already finished (hub closed): the client should read results via the REST
// API instead of waiting on a dead stream.
func (h *eventHub) subscribe() (chan any, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, false
	}
	ch := make(chan any, subscriberChannelBuf)
	h.subs[ch] = struct{}{}
	// Replay the cached cfg (emitted before this subscriber existed) so the
	// client knows the run's shape even if it connected after Run() started.
	if h.cfg != nil {
		select {
		case ch <- h.cfg:
		default:
		}
	}
	return ch, true
}

// unsubscribe drops a subscriber and closes its channel. It is a no-op for a
// channel closeHub already removed, so a concurrent close/unsubscribe never
// double-closes.
func (h *eventHub) unsubscribe(ch chan any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.subs[ch]; ok {
		delete(h.subs, ch)
		close(ch)
	}
}

// broadcast delivers evt to every subscriber. Sends are non-blocking: a
// subscriber too slow to read loses this event rather than stalling the run
// for it — the client reconciles gaps from the REST detail API.
func (h *eventHub) broadcast(evt any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	if m, ok := evt.(map[string]any); ok && m["type"] == bench.EventCfg {
		h.cfg = evt
	}
	for ch := range h.subs {
		select {
		case ch <- evt:
		default:
		}
	}
}

// closeHub marks the hub finished and closes every subscriber channel, which
// ends each SSE handler's loop. Broadcasts after close are no-ops.
func (h *eventHub) closeHub() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for ch := range h.subs {
		close(ch)
		delete(h.subs, ch)
	}
}

// handleRunEvents streams SSE events for a specific run. Every subscriber gets
// its own channel fanned out by the run's eventHub, so multiple viewers (or a
// reconnecting client whose old connection lingers) each see the complete
// event stream instead of splitting it.
func (s *Server) handleRunEvents(c *gin.Context) {
	runID := c.Param("run_id")

	s.mu.RLock()
	hub, ok := s.hubs[runID]
	s.mu.RUnlock()

	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "Run not found or already completed"})
		return
	}

	subCh, ok := hub.subscribe()
	if !ok {
		// The run finished between the map lookup and the subscribe: same
		// outcome as above, the client falls back to the REST detail API.
		c.JSON(http.StatusNotFound, gin.H{"error": "Run not found or already completed"})
		return
	}
	defer hub.unsubscribe(subCh)

	// Set SSE headers
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")

	log.GetLogger().Infof("SSE subscription started for run %s", runID)

	// Stream events
	for {
		select {
		case event, ok := <-subCh:
			if !ok {
				// Hub closed (run finished): the loop ends here.
				log.GetLogger().Infof("SSE subscription ended for run %s", runID)
				return
			}

			data, err := json.Marshal(event)
			if err != nil {
				log.GetLogger().Errorf("Failed to marshal SSE event for run %s: %v", runID, err)
				continue
			}
			fmt.Fprintf(c.Writer, "data: %s\n\n", data)
			c.Writer.Flush()

			// Check if run finished
			if evt, ok := event.(map[string]any); ok {
				if evt["type"] == "finished" {
					log.GetLogger().Infof("Run %s finished, closing SSE subscription", runID)
					return
				}
			}
		case <-c.Request.Context().Done():
			log.GetLogger().Infof("SSE client disconnected for run %s", runID)
			return
		}
	}
}
