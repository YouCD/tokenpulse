package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"tokenpulse/internal/database"
)

// handleListProviders returns all providers
func (s *Server) handleListProviders(c *gin.Context) {
	var providers []database.Provider
	if err := database.DB.Find(&providers).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to fetch providers: %v", err)})
		return
	}

	c.JSON(http.StatusOK, providers)
}

// handleCreateProvider creates a new provider
func (s *Server) handleCreateProvider(c *gin.Context) {
	var provider database.Provider
	if err := c.ShouldBindJSON(&provider); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("Invalid provider data: %v", err)})
		return
	}

	// Check for duplicate BaseURL
	var count int64
	database.DB.Model(&database.Provider{}).Where("base_url = ?", provider.BaseURL).Count(&count)
	if count > 0 {
		c.JSON(http.StatusConflict, gin.H{"error": "Provider with this Base URL already exists"})
		return
	}

	// Generate the provider id server-side. Identity belongs to the server: a
	// client-supplied ProviderID (or ID) is discarded rather than trusted.
	//
	// Nanosecond precision matches the run and group ids — provider_id carries a
	// uniqueIndex, so the old time.Now().Unix() fallback would collide on two
	// providers created within the same second and surface as a 500.
	provider.ID = 0
	provider.ProviderID = fmt.Sprintf("p-%d", time.Now().UnixNano())

	if err := database.DB.Create(&provider).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to create provider: %v", err)})
		return
	}

	c.JSON(http.StatusCreated, provider)
}

// handleUpdateProvider updates an existing provider
func (s *Server) handleUpdateProvider(c *gin.Context) {
	id := c.Param("id")

	var provider database.Provider
	if err := database.DB.Where("provider_id = ?", id).First(&provider).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Provider not found"})
		return
	}

	// Get update data
	var updateData database.Provider
	if err := c.ShouldBindJSON(&updateData); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("Invalid update data: %v", err)})
		return
	}

	// Check for duplicate BaseURL (excluding current provider)
	var count int64
	database.DB.Model(&database.Provider{}).Where("base_url = ? AND provider_id != ?", updateData.BaseURL, id).Count(&count)
	if count > 0 {
		c.JSON(http.StatusConflict, gin.H{"error": "Provider with this Base URL already exists"})
		return
	}

	// Update fields
	provider.Name = updateData.Name
	provider.Kind = updateData.Kind
	provider.BaseURL = updateData.BaseURL
	provider.APIKey = updateData.APIKey
	if updateData.Models != "" {
		provider.Models = updateData.Models
	}
	if updateData.Status != "" {
		provider.Status = updateData.Status
	}
	if updateData.Err != "" {
		provider.Err = updateData.Err
	}

	if err := database.DB.Save(&provider).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to update provider: %v", err)})
		return
	}

	c.JSON(http.StatusOK, provider)
}

// handleDeleteProvider deletes a provider
func (s *Server) handleDeleteProvider(c *gin.Context) {
	id := c.Param("id")

	result := database.DB.Where("provider_id = ?", id).Delete(&database.Provider{})
	if result.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to delete provider: %v", result.Error)})
		return
	}

	if result.RowsAffected == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "Provider not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Provider deleted successfully"})
}

// handleLoadModels loads models from a provider
func (s *Server) handleLoadModels(c *gin.Context) {
	id := c.Param("id")

	// Look up the provider
	var provider database.Provider
	if err := database.DB.Where("provider_id = ?", id).First(&provider).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Provider not found"})
		return
	}

	// Update status to loading
	database.DB.Model(&provider).Update("status", "loading")

	// Call the provider's API to get models
	modelsURL := provider.BaseURL + "/models"
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodGet, modelsURL, nil)
	if err != nil {
		database.DB.Model(&provider).Updates(map[string]any{
			"status": "error",
			"err":    fmt.Sprintf("Failed to create request: %v", err),
		})
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to create request: %v", err)})
		return
	}

	// Add authorization header if API key is provided
	if provider.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+provider.APIKey)
	}

	client := &http.Client{
		Timeout: 30 * time.Second,
	}

	resp, err := client.Do(req)
	if err != nil {
		database.DB.Model(&provider).Updates(map[string]any{
			"status": "error",
			"err":    fmt.Sprintf("Failed to fetch models: %v", err),
		})
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to fetch models: %v", err)})
		return
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		database.DB.Model(&provider).Updates(map[string]any{
			"status": "error",
			"err":    fmt.Sprintf("HTTP %d: %s", resp.StatusCode, resp.Status),
		})
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("HTTP %d: %s", resp.StatusCode, resp.Status)})
		return
	}

	// Parse the response
	var data struct {
		Data   []map[string]any `json:"data"`
		Models []map[string]any `json:"models"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		database.DB.Model(&provider).Updates(map[string]any{
			"status": "error",
			"err":    fmt.Sprintf("Failed to parse response: %v", err),
		})
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to parse response: %v", err)})
		return
	}

	// Extract model IDs
	var models []string
	if len(data.Data) > 0 {
		for _, m := range data.Data {
			if id, ok := m["id"].(string); ok {
				models = append(models, id)
			}
		}
	} else if len(data.Models) > 0 {
		for _, m := range data.Models {
			if id, ok := m["id"].(string); ok {
				models = append(models, id)
			}
		}
	}

	if len(models) == 0 {
		database.DB.Model(&provider).Updates(map[string]any{
			"status": "error",
			"err":    "返回模型列表为空",
		})
		c.JSON(http.StatusInternalServerError, gin.H{"error": "返回模型列表为空"})
		return
	}

	// Update provider with models
	modelsJSON, err := json.Marshal(models)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to marshal models: %v", err)})
		return
	}
	database.DB.Model(&provider).Updates(map[string]any{
		"models":     string(modelsJSON),
		"status":     "ready",
		"err":        "",
		"updated_at": time.Now(),
	})

	c.JSON(http.StatusOK, gin.H{
		"models": models,
		"count":  len(models),
	})
}
