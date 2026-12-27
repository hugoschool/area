package routes

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/hugoschool/area/backend/identity"
	"github.com/hugoschool/area/backend/oauth"
	"github.com/hugoschool/area/backend/providers"
	"github.com/hugoschool/area/backend/workflow"
)

// writeWorkflowError maps workflow service errors shared by the workflow CRUD,
// run and incoming webhook handlers.
func writeWorkflowError(c *gin.Context, err error) {
	writeWorkflowErrorWithNotFound(c, err, "workflow not found")
}

// writeRunError maps workflow run errors, preserving the run-specific not-found
// message.
func writeRunError(c *gin.Context, err error) {
	writeWorkflowErrorWithNotFound(c, err, "run not found")
}

func writeWorkflowErrorWithNotFound(c *gin.Context, err error, notFound string) {
	var validation *workflow.ValidationError
	switch {
	case errors.As(err, &validation):
		c.JSON(http.StatusBadRequest, validationErrorResponse{
			Error:   "invalid workflow",
			Details: validation.Problems,
		})
	case errors.Is(err, workflow.ErrNotFound):
		writeError(c, http.StatusNotFound, notFound)
	case errors.Is(err, workflow.ErrDisabled):
		writeError(c, http.StatusConflict, "workflow is disabled")
	case errors.Is(err, workflow.ErrServiceDisabled):
		writeError(c, http.StatusConflict, "a service used by this workflow is disabled")
	case errors.Is(err, workflow.ErrUserDisabled):
		writeError(c, http.StatusConflict, "workflow owner is disabled")
	default:
		writeInternalError(c)
	}
}

// writeProviderWebhookError maps provider webhook processing errors.
func writeProviderWebhookError(c *gin.Context, err error) {
	var validation *workflow.ValidationError
	switch {
	case errors.Is(err, workflow.ErrInvalidSignature):
		writeError(c, http.StatusUnauthorized, "invalid webhook signature")
	case errors.Is(err, workflow.ErrInvalidPayload):
		writeError(c, http.StatusBadRequest, "invalid webhook payload")
	case errors.Is(err, workflow.ErrNotFound):
		writeError(c, http.StatusNotFound, "webhook not found")
	case errors.As(err, &validation):
		writeError(c, http.StatusBadRequest, validation.Problem())
	default:
		writeInternalError(c)
	}
}

// writeLoginProviderError maps errors from external login provider flows.
func writeLoginProviderError(c *gin.Context, err error) {
	var providerErr *loginProviderError
	if errors.As(err, &providerErr) {
		writeError(c, providerErr.status, providerErr.message)
		return
	}
	writeInternalError(c)
}

// writeOAuthConfigError maps provider OAuth configuration errors.
func writeOAuthConfigError(c *gin.Context, err error) {
	if errors.Is(err, providers.ErrNotConfigured) {
		writeError(c, http.StatusServiceUnavailable, "provider is not configured")
		return
	}
	writeInternalError(c)
}

// writeExternalLinkError maps errors from linking an external identity to an
// authenticated local user.
func writeExternalLinkError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, errExternalProviderDisabled):
		writeError(c, http.StatusForbidden, "provider is disabled")
	case errors.Is(err, errExternalAccountDisabled):
		writeError(c, http.StatusForbidden, "account is disabled")
	case errors.Is(err, identity.ErrIdentityLinked):
		writeError(c, http.StatusConflict, "external identity is already linked to another user")
	case errors.Is(err, oauth.ErrAccountLinked):
		writeError(c, http.StatusConflict, "provider account is already linked to another user")
	case errors.Is(err, identity.ErrProviderAlreadyLinked), errors.Is(err, oauth.ErrProviderAlreadyLinked):
		writeError(c, http.StatusConflict, "another identity is already linked for this provider")
	case errors.Is(err, identity.ErrInvalidProfile), errors.Is(err, oauth.ErrInvalidProfile):
		writeError(c, http.StatusBadGateway, "oauth profile request failed")
	default:
		writeInternalError(c)
	}
}

// writeExternalLoginError maps errors from resolving an external login.
func writeExternalLoginError(c *gin.Context, err error) {
	if errors.Is(err, errExternalAccountDisabled) {
		writeError(c, http.StatusForbidden, "account is disabled")
		return
	}
	if errors.Is(err, identity.ErrInvalidProfile) || errors.Is(err, oauth.ErrInvalidProfile) {
		writeError(c, http.StatusBadGateway, "oauth profile request failed")
		return
	}
	writeInternalError(c)
}

// writeOAuthLinkError maps errors from linking a workflow OAuth 2.0 provider.
func writeOAuthLinkError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, oauth.ErrAccountLinked):
		writeError(c, http.StatusConflict, "provider account is already linked to another user")
	case errors.Is(err, oauth.ErrProviderAlreadyLinked):
		writeError(c, http.StatusConflict, "another account is already linked for this provider")
	case errors.Is(err, oauth.ErrInvalidProfile):
		writeError(c, http.StatusBadGateway, "oauth profile request failed")
	default:
		writeInternalError(c)
	}
}
