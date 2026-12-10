package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/youcd/toolkit/log"
)

// handleRunEvents streams SSE events for a specific run
func (s *Server) handleRunEvents(c *gin.Context) {
	runID := c.Param("run_id")

	s.mu.RLock()
	eventCh, ok := s.eventChs[runID]
	s.mu.RUnlock()

	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "Run not found or already completed"})
		return
	}

	// Set SSE headers
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")

	log.GetLogger().Infof("SSE subscription started for run %s", runID)

	// Stream events
	for {
		select {
		case event, ok := <-eventCh:
			if !ok {
				// Channel closed, run finished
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

// handleEvents streams all events (for dashboard)
func (s *Server) handleEvents(c *gin.Context) {
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")

	// TODO: Stream events from all active runs

	// Keep connection alive
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			fmt.Fprintf(c.Writer, ":\n\n") // Comment line to keep connection alive
			c.Writer.Flush()
		case <-c.Request.Context().Done():
			return
		}
	}
}
