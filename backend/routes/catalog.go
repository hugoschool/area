package routes

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/hugoschool/area/backend/providers"
	"github.com/hugoschool/area/backend/workflow"
)

const catalogVersion = 1

type catalogService struct {
	ID          string                        `json:"id"`
	Name        string                        `json:"name"`
	Description string                        `json:"description"`
	Auth        string                        `json:"auth"`
	Configured  bool                          `json:"configured"`
	Actions     []workflow.ActionDefinition   `json:"actions"`
	Reactions   []workflow.ReactionDefinition `json:"reactions"`
}

type catalogResponse struct {
	Version    int                            `json:"version"`
	Services   []catalogService               `json:"services"`
	Conditions []workflow.ConditionDefinition `json:"conditions"`
}

// CatalogHandler godoc
// @Summary Service catalog
// @Description Returns the services, actions, reactions and conditions clients can use.
// @Tags Catalog
// @Produce json
// @Success 200 {object} catalogResponse
// @Router /catalog [get]
func CatalogHandler(registry *providers.Registry, catalog *workflow.Catalog) gin.HandlerFunc {
	return func(c *gin.Context) {
		actions := catalog.Actions()
		reactions := catalog.Reactions()

		services := make([]catalogService, 0)
		for _, provider := range registry.List() {
			service := catalogService{
				ID:          provider.ID,
				Name:        provider.Name,
				Description: provider.Description,
				Auth:        string(provider.Auth),
				Configured:  provider.Configured(),
				Actions:     make([]workflow.ActionDefinition, 0),
				Reactions:   make([]workflow.ReactionDefinition, 0),
			}
			for _, action := range actions {
				if action.Service == provider.ID {
					service.Actions = append(service.Actions, action)
				}
			}
			for _, reaction := range reactions {
				if reaction.Service == provider.ID {
					service.Reactions = append(service.Reactions, reaction)
				}
			}
			services = append(services, service)
		}

		c.JSON(http.StatusOK, catalogResponse{
			Version:    catalogVersion,
			Services:   services,
			Conditions: catalog.Conditions(),
		})
	}
}
