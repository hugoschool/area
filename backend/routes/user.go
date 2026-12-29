package routes

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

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
	user, ok := requireUser(c)
	if !ok {
		return
	}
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
	Username       string `json:"username,omitempty"`
	Email          string `json:"email,omitempty"`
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
func UserProvidersHandler(db *gorm.DB, registry *providers.Registry) gin.HandlerFunc {
	return func(c *gin.Context) {
		user, ok := requireUser(c)
		if !ok {
			return
		}

		var accounts []models.OAuthAccount
		if err := db.WithContext(c.Request.Context()).
			Where("user_id = ?", user.ID).
			Order("provider, id").
			Find(&accounts).Error; err != nil {
			writeInternalError(c)
			return
		}

		// Older provider links may have profile metadata only in the login
		// identity table. Use it as a fallback when the account row has none.
		var identities []models.UserIdentity
		if err := db.WithContext(c.Request.Context()).
			Select("provider", "subject", "username", "email").
			Where("user_id = ?", user.ID).
			Find(&identities).Error; err != nil {
			writeInternalError(c)
			return
		}
		type identityKey struct {
			provider string
			subject  string
		}
		identityByProviderSubject := make(map[identityKey]models.UserIdentity, len(identities))
		for _, identity := range identities {
			key := identityKey{provider: identity.Provider, subject: identity.Subject}
			if _, exists := identityByProviderSubject[key]; !exists {
				identityByProviderSubject[key] = identity
			}
		}

		out := make([]userProviderResponse, 0, len(accounts))
		for _, account := range accounts {
			username := account.Username
			email := account.Email
			if identity, ok := identityByProviderSubject[identityKey{
				provider: account.Provider,
				subject:  account.ProviderUserID,
			}]; ok {
				if username == "" {
					username = identity.Username
				}
				if email == "" {
					email = identity.Email
				}
			}
			item := userProviderResponse{
				ID:             account.Provider,
				Name:           account.Provider,
				ProviderUserID: account.ProviderUserID,
				Username:       username,
				Email:          email,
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
func UserProviderUnlinkHandler(db *gorm.DB, service *workflow.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		user, ok := requireUser(c)
		if !ok {
			return
		}
		providerID := c.Param("provider")

		if service != nil {
			if err := service.CleanupProviderWebhooks(c.Request.Context(), user.ID, providerID); err != nil {
				writeInternalError(c)
				return
			}
		}

		result := db.WithContext(c.Request.Context()).
			Where("user_id = ? AND provider = ?", user.ID, providerID).
			Delete(&models.OAuthAccount{})
		if result.Error != nil {
			writeInternalError(c)
			return
		}
		if result.RowsAffected == 0 {
			writeError(c, http.StatusNotFound, "provider is not linked")
			return
		}
		if service != nil {
			service.NotifyProviderAccountUnlinked(user.ID, providerID)
		}

		c.Status(http.StatusNoContent)
	}
}
