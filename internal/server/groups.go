package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"tokenpulse/internal/database"
)

// apiRunGroup is the wire format for a run group: run_ids as a real
// JSON array instead of the encoded text column.
type apiRunGroup struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	RunIDs []string `json:"run_ids"`
}

func toAPIGroup(g database.RunGroup) apiRunGroup {
	ids := []string{}
	if g.RunIDs != "" {
		_ = json.Unmarshal([]byte(g.RunIDs), &ids)
	}
	if ids == nil {
		ids = []string{}
	}
	return apiRunGroup{ID: g.ID, Name: g.Name, RunIDs: ids}
}

// handleListGroups returns all run groups
func (s *Server) handleListGroups(c *gin.Context) {
	var groups []database.RunGroup
	if err := database.DB.Find(&groups).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to fetch groups: %v", err)})
		return
	}
	out := make([]apiRunGroup, 0, len(groups))
	for _, g := range groups {
		out = append(out, toAPIGroup(g))
	}
	c.JSON(http.StatusOK, out)
}

// handleCreateGroup creates a new run group
func (s *Server) handleCreateGroup(c *gin.Context) {
	var body struct {
		Name   string   `json:"name"`
		RunIDs []string `json:"run_ids"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.Name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "name is required"})
		return
	}
	if body.RunIDs == nil {
		body.RunIDs = []string{}
	}
	runIDsJSON, err := json.Marshal(body.RunIDs)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to encode run ids: %v", err)})
		return
	}
	g := database.RunGroup{
		// Nanosecond precision avoids collisions on rapid creates.
		ID:     fmt.Sprintf("g%d", time.Now().UnixNano()),
		Name:   body.Name,
		RunIDs: string(runIDsJSON),
	}
	if err := database.DB.Create(&g).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to create group: %v", err)})
		return
	}
	c.JSON(http.StatusCreated, toAPIGroup(g))
}

// handleUpdateGroup renames a group and/or replaces its run membership
func (s *Server) handleUpdateGroup(c *gin.Context) {
	id := c.Param("id")
	var body struct {
		Name   *string   `json:"name"`
		RunIDs *[]string `json:"run_ids"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("Invalid body: %v", err)})
		return
	}

	var g database.RunGroup
	if err := database.DB.Where("id = ?", id).First(&g).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Group not found"})
		return
	}

	updates := map[string]any{}
	if body.Name != nil && *body.Name != "" {
		g.Name = *body.Name
		updates["name"] = g.Name
	}
	if body.RunIDs != nil {
		runIDsJSON, err := json.Marshal(*body.RunIDs)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to encode run ids: %v", err)})
			return
		}
		g.RunIDs = string(runIDsJSON)
		updates["run_ids"] = g.RunIDs
	}
	if len(updates) > 0 {
		if err := database.DB.Model(&g).Updates(updates).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to update group: %v", err)})
			return
		}
	}
	c.JSON(http.StatusOK, toAPIGroup(g))
}

// handleDeleteGroup deletes a run group (run data is untouched)
func (s *Server) handleDeleteGroup(c *gin.Context) {
	id := c.Param("id")
	result := database.DB.Where("id = ?", id).Delete(&database.RunGroup{})
	if result.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to delete group: %v", result.Error)})
		return
	}
	if result.RowsAffected == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "Group not found"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}
