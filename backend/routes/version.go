package routes

import (
	"net/http"
	"os"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/hugoschool/area/backend/buildinfo"
)

type versionResponse struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
}

// VersionHandler godoc
// @Summary Product version
// @Description Reports the deployed release version and the commit the server was built from.
// @Tags System
// @Produce json
// @Success 200 {object} versionResponse
// @Router /version [get]
func VersionHandler(c *gin.Context) {
	version := strings.TrimSpace(os.Getenv("APP_VERSION"))
	if version == "" {
		version = "dev"
	}
	commit := strings.TrimSpace(buildinfo.Commit)
	if commit == "" {
		commit = "unknown"
	}
	c.JSON(http.StatusOK, versionResponse{Version: version, Commit: commit})
}
