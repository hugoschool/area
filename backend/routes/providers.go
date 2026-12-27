package routes

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/hugoschool/area/backend/providers"
)

type providerResponse struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Auth        string   `json:"auth"`
	Configured  bool     `json:"configured"`
	Installable bool     `json:"installable"`
	Scopes      []string `json:"scopes,omitempty"`
}

type providersResponse struct {
	Providers []providerResponse `json:"providers"`
}

// ProvidersHandler godoc
// @Summary List providers
// @Description Returns the external providers known by the server and whether they are ready to use.
// @Tags Providers
// @Produce json
// @Success 200 {object} providersResponse
// @Router /providers [get]
func ProvidersHandler(registry *providers.Registry) gin.HandlerFunc {
	return func(c *gin.Context) {
		list := registry.List()
		out := make([]providerResponse, 0, len(list))

		for _, p := range list {
			item := providerResponse{
				ID:          p.ID,
				Name:        p.Name,
				Description: p.Description,
				Auth:        string(p.Auth),
				Configured:  p.Configured(),
				Installable: p.Installable(),
			}
			if p.OAuth2 != nil {
				item.Scopes = p.OAuth2.Scopes
			}
			out = append(out, item)
		}

		c.JSON(http.StatusOK, providersResponse{Providers: out})
	}
}
