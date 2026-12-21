package connectors

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hugoschool/area/backend/workflow"
)

const maxGitHubWebhookBody int64 = 5 << 20

type githubProviderWebhookReceiver struct{}

func (githubProviderWebhookReceiver) MaxBodyBytes() int64 {
	return maxGitHubWebhookBody
}

func (githubProviderWebhookReceiver) Receive(_ context.Context, delivery workflow.ProviderWebhookDelivery, registration workflow.ProviderWebhookRegistration) (workflow.ProviderWebhookResult, error) {
	signature := delivery.Headers.Get("X-Hub-Signature-256")
	if !verifyGitHubSignature(registration.Secret, signature, delivery.Body) {
		return workflow.ProviderWebhookResult{}, workflow.ErrInvalidSignature
	}
	payload, err := decodeGitHubWebhookPayload(delivery.Body)
	if err != nil {
		return workflow.ProviderWebhookResult{}, err
	}
	return workflow.ProviderWebhookResult{
		Event:   strings.TrimSpace(delivery.Headers.Get("X-GitHub-Event")),
		Payload: payload,
	}, nil
}

func verifyGitHubSignature(secret, signature string, body []byte) bool {
	const prefix = "sha256="
	if secret == "" || !strings.HasPrefix(signature, prefix) {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(strings.ToLower(strings.TrimPrefix(signature, prefix))), []byte(expected))
}

func decodeGitHubWebhookPayload(body []byte) (map[string]any, error) {
	if len(body) == 0 {
		return nil, fmt.Errorf("%w: webhook request body must be valid JSON", workflow.ErrInvalidPayload)
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil || payload == nil {
		return nil, fmt.Errorf("%w: webhook request body must be a JSON object", workflow.ErrInvalidPayload)
	}
	return payload, nil
}
