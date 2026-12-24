package routes

import (
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/hugoschool/area/backend/models"
)

func writeError(c *gin.Context, status int, message string) {
	c.JSON(status, errorResponse{Error: message})
}

func abortWithError(c *gin.Context, status int, message string) {
	c.AbortWithStatusJSON(status, errorResponse{Error: message})
}

func writeInternalError(c *gin.Context) {
	writeError(c, http.StatusInternalServerError, "internal error")
}

// currentUser returns the user stored by AuthMiddleware, if present.
func currentUser(c *gin.Context) (models.User, bool) {
	value, ok := c.Get("user")
	if !ok {
		return models.User{}, false
	}
	user, ok := value.(models.User)
	return user, ok
}

// requireUser returns the authenticated user or writes the same 401 response
// as AuthMiddleware when the handler is invoked without authentication.
func requireUser(c *gin.Context) (models.User, bool) {
	user, ok := currentUser(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, "missing bearer token")
		return models.User{}, false
	}
	return user, true
}

func parsePathID(c *gin.Context, param, message string) (int64, bool) {
	id, err := strconv.ParseInt(c.Param(param), 10, 64)
	if err != nil || id <= 0 {
		writeError(c, http.StatusBadRequest, message)
		return 0, false
	}
	return id, true
}

func workflowID(c *gin.Context) (int64, bool) {
	return parsePathID(c, "id", "invalid workflow id")
}

func parseRunID(c *gin.Context) (int64, bool) {
	return parsePathID(c, "runId", "invalid run id")
}

func bindJSON(c *gin.Context, dst any, message string) bool {
	if err := c.ShouldBindJSON(dst); err != nil {
		writeError(c, http.StatusBadRequest, message)
		return false
	}
	return true
}

func bindOptionalJSON(c *gin.Context, dst any, message string) bool {
	if err := c.ShouldBindJSON(dst); err != nil && !errors.Is(err, io.EOF) {
		writeError(c, http.StatusBadRequest, message)
		return false
	}
	return true
}
