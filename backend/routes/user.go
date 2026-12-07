package routes

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/hugoschool/area/backend/models"
)

type meResponse struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
}

// MeHandler godoc
// @Summary Current user
// @Description Returns the user linked to the bearer token.
// @Produce json
// @Success 200 {object} meResponse
// @Failure 401 {object} errorResponse
// @Router /users/me [get]
func MeHandler(c *gin.Context) {
	user := c.MustGet("user").(models.User)
	c.JSON(http.StatusOK, meResponse{ID: user.ID, Username: user.Username})
}
