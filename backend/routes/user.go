package routes

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/hugoschool/area/backend/database"
	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/providers"
	"github.com/hugoschool/area/backend/workflow"
)

type meResponse struct {
	ID        int64     `json:"id"`
	Username  string    `json:"username"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at"`
}

// MeHandler godoc
// @Summary Current user
// @Description Returns the user linked to the bearer token.
// @Tags Users
// @Produce json
// @Success 200 {object} meResponse
// @Failure 401 {object} errorResponse
// @Router /users/me [get]
func MeHandler(c *gin.Context) {
	user := c.MustGet("user").(models.User)
	c.JSON(http.StatusOK, meResponse{
		ID:        user.ID,
		Username:  user.Username,
		Role:      user.Role,
		CreatedAt: user.CreatedAt,
	})
}

type userProviderResponse struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	ProviderUserID string `json:"provider_user_id"`
}

type userProvidersResponse struct {
	Providers []userProviderResponse `json:"providers"`
}

// UserProvidersHandler godoc
// @Summary List linked providers
// @Description Returns the external providers linked to the authenticated user.
// @Tags Users
// @Produce json
// @Success 200 {object} userProvidersResponse
// @Failure 401 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Router /users/me/providers [get]
func UserProvidersHandler(registry *providers.Registry) gin.HandlerFunc {
	return func(c *gin.Context) {
		user := c.MustGet("user").(models.User)

		var accounts []models.OAuthAccount
		if err := database.DB().WithContext(c.Request.Context()).
			Where("user_id = ?", user.ID).
			Order("provider, id").
			Find(&accounts).Error; err != nil {
			c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
			return
		}

		out := make([]userProviderResponse, 0, len(accounts))
		for _, account := range accounts {
			item := userProviderResponse{
				ID:             account.Provider,
				Name:           account.Provider,
				ProviderUserID: account.ProviderUserID,
			}
			if provider, ok := registry.Get(account.Provider); ok {
				item.Name = provider.Name
			}
			out = append(out, item)
		}

		c.JSON(http.StatusOK, userProvidersResponse{Providers: out})
	}
}

// UserProviderUnlinkHandler godoc
// @Summary Unlink provider
// @Description Removes the external provider linked to the authenticated user.
// @Tags Users
// @Produce json
// @Param provider path string true "Provider ID"
// @Success 204 "No Content"
// @Failure 401 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Router /users/me/providers/{provider} [delete]
func UserProviderUnlinkHandler(service *workflow.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		user := c.MustGet("user").(models.User)
		providerID := c.Param("provider")

		if service != nil {
			if err := service.CleanupProviderWebhooks(c.Request.Context(), user.ID, providerID); err != nil {
				c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
				return
			}
		}

		result := database.DB().WithContext(c.Request.Context()).
			Where("user_id = ? AND provider = ?", user.ID, providerID).
			Delete(&models.OAuthAccount{})
		if result.Error != nil {
			c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
			return
		}
		if result.RowsAffected == 0 {
			c.JSON(http.StatusNotFound, errorResponse{Error: "provider is not linked"})
			return
		}

		c.Status(http.StatusNoContent)
	}
}
