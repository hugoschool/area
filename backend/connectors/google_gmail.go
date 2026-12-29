package connectors

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"mime"
	"mime/quotedprintable"
	"net/mail"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/hugoschool/area/backend/workflow"
)

var (
	googleHTMLTagPattern    = regexp.MustCompile(`<[^>]*>`)
	googleHTMLScriptPattern = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)>`)
	googleHTMLBreakPattern  = regexp.MustCompile(`(?i)<br\s*/?>`)
	googleHTMLParaPattern   = regexp.MustCompile(`(?i)</p\s*>`)
)

type gmailProfile struct {
	EmailAddress string `json:"emailAddress"`
	HistoryID    string `json:"historyId"`
}

type gmailMessageResponse struct {
	ID           string   `json:"id"`
	ThreadID     string   `json:"threadId"`
	LabelIDs     []string `json:"labelIds"`
	Snippet      string   `json:"snippet"`
	InternalDate string   `json:"internalDate"`
	Payload      struct {
		MimeType string `json:"mimeType"`
		Headers  []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"headers"`
		Body  gmailPartBody `json:"body"`
		Parts []gmailPart   `json:"parts"`
	} `json:"payload"`
}

type gmailPart struct {
	MimeType string        `json:"mimeType"`
	Headers  []gmailHeader `json:"headers"`
	Body     gmailPartBody `json:"body"`
	Parts    []gmailPart   `json:"parts"`
}

type gmailHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type gmailPartBody struct {
	Data string `json:"data"`
}

func (r *Runtime) googleGmailProfile(ctx context.Context, accessToken string) (gmailProfile, error) {
	base, err := r.googleGmailBaseURL()
	if err != nil {
		return gmailProfile{}, err
	}
	body, err := googleJSONRequest(ctx, r.googleHTTPClient(), "GET", base+"/users/me/profile", accessToken, nil)
	if err != nil {
		return gmailProfile{}, err
	}
	var profile gmailProfile
	if err := json.Unmarshal(body, &profile); err != nil {
		return gmailProfile{}, fmt.Errorf("google: decoding Gmail profile: %w", err)
	}
	return profile, nil
}

type gmailHistoryResult struct {
	MessageIDs []string
	HistoryID  string
	NextPage   string
}

func (r *Runtime) googleGmailHistory(ctx context.Context, accessToken, startHistoryID, pageToken string) (gmailHistoryResult, error) {
	base, err := r.googleGmailBaseURL()
	if err != nil {
		return gmailHistoryResult{}, err
	}
	query := url.Values{}
	query.Set("startHistoryId", startHistoryID)
	query.Set("historyTypes", "messageAdded")
	query.Set("labelId", "INBOX")
	query.Set("maxResults", "100")
	if pageToken != "" {
		query.Set("pageToken", pageToken)
	}
	body, err := googleJSONRequest(ctx, r.googleHTTPClient(), "GET", base+"/users/me/history?"+query.Encode(), accessToken, nil)
	if err != nil {
		return gmailHistoryResult{}, err
	}
	var response struct {
		History []struct {
			ID            string `json:"id"`
			MessagesAdded []struct {
				Message struct {
					ID       string `json:"id"`
					ThreadID string `json:"threadId"`
				} `json:"message"`
			} `json:"messagesAdded"`
		} `json:"history"`
		NextPageToken string `json:"nextPageToken"`
		HistoryID     string `json:"historyId"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return gmailHistoryResult{}, fmt.Errorf("google: decoding Gmail history: %w", err)
	}
	seen := make(map[string]struct{})
	result := gmailHistoryResult{HistoryID: response.HistoryID, NextPage: response.NextPageToken}
	for _, record := range response.History {
		for _, added := range record.MessagesAdded {
			id := strings.TrimSpace(added.Message.ID)
			if id == "" {
				continue
			}
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			result.MessageIDs = append(result.MessageIDs, id)
		}
	}
	return result, nil
}

func (r *Runtime) googleGmailMessage(ctx context.Context, accessToken, messageID string) (map[string]any, bool, error) {
	base, err := r.googleGmailBaseURL()
	if err != nil {
		return nil, false, err
	}
	endpoint := base + "/users/me/messages/" + url.PathEscape(messageID) + "?format=full"
	body, err := googleJSONRequest(ctx, r.googleHTTPClient(), "GET", endpoint, accessToken, nil)
	if err != nil {
		var apiErr *googleAPIError
		if errors.As(err, &apiErr) && apiErr.notFound() {
			return nil, false, nil
		}
		return nil, false, err
	}
	var raw gmailMessageResponse
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, false, fmt.Errorf("google: decoding Gmail message: %w", err)
	}
	if raw.ID == "" {
		raw.ID = messageID
	}
	labels := raw.LabelIDs
	if !containsString(labels, "INBOX") || containsString(labels, "SENT") || containsString(labels, "DRAFT") {
		return nil, false, nil
	}
	headers := make(map[string]string)
	for _, header := range raw.Payload.Headers {
		key := strings.ToLower(strings.TrimSpace(header.Name))
		if key == "" {
			continue
		}
		if _, exists := headers[key]; !exists {
			headers[key] = decodeGmailHeader(header.Value)
		}
	}
	text, plain := extractGmailBody(raw.Payload.Parts, raw.Payload.MimeType, raw.Payload.Body)
	if !plain || strings.TrimSpace(text) == "" {
		if htmlText, ok := extractGmailHTMLBody(raw.Payload.Parts, raw.Payload.MimeType, raw.Payload.Body); ok {
			text = htmlText
		}
	}
	text = truncateGoogleText(text, googleMaxEmailBodyBytes)
	timestamp := time.Now().UTC()
	if raw.InternalDate != "" {
		if millis, err := parseGmailInternalDate(raw.InternalDate); err == nil {
			timestamp = millis
		}
	}
	message := map[string]any{
		"id":         raw.ID,
		"thread_id":  raw.ThreadID,
		"from":       headers["from"],
		"to":         headers["to"],
		"cc":         headers["cc"],
		"subject":    headers["subject"],
		"snippet":    raw.Snippet,
		"body":       text,
		"timestamp":  timestamp.UTC().Format(time.RFC3339),
		"labels":     labels,
		"message_id": headers["message-id"],
	}
	payload := map[string]any{
		"message_id": raw.ID,
		"thread_id":  raw.ThreadID,
		"from":       headers["from"],
		"to":         headers["to"],
		"cc":         headers["cc"],
		"subject":    headers["subject"],
		"snippet":    raw.Snippet,
		"body":       text,
		"timestamp":  timestamp.UTC().Format(time.RFC3339),
		"labels":     labels,
		"message":    message,
	}
	return payload, true, nil
}

func parseGmailInternalDate(raw string) (time.Time, error) {
	millis, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		return time.Time{}, err
	}
	return time.UnixMilli(millis).UTC(), nil
}

func googleGmailMessageRetryable(err error) bool {
	var apiErr *googleAPIError
	if errors.As(err, &apiErr) {
		return apiErr.unauthorized() || apiErr.rateLimited() || apiErr.scopeMissing()
	}
	message := strings.ToLower(err.Error())
	return !strings.Contains(message, "decoding gmail message") &&
		!strings.Contains(message, "exceeded size limit")
}

func decodeGmailHeader(value string) string {
	decoded, err := new(mime.WordDecoder).DecodeHeader(value)
	if err != nil {
		return value
	}
	return decoded
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func extractGmailBody(parts []gmailPart, mimeType string, body gmailPartBody) (string, bool) {
	if mimeType == "text/plain" && body.Data != "" {
		decoded, err := decodeGmailBody(body.Data)
		if err == nil {
			return decoded, true
		}
	}
	for _, part := range parts {
		if text, ok := extractGmailBody(part.Parts, part.MimeType, part.Body); ok {
			return text, true
		}
	}
	return "", false
}

func extractGmailHTMLBody(parts []gmailPart, mimeType string, body gmailPartBody) (string, bool) {
	if mimeType == "text/html" && body.Data != "" {
		decoded, err := decodeGmailBody(body.Data)
		if err == nil {
			return htmlToText(decoded), true
		}
	}
	for _, part := range parts {
		if text, ok := extractGmailHTMLBody(part.Parts, part.MimeType, part.Body); ok {
			return text, true
		}
	}
	return "", false
}

func decodeGmailBody(data string) (string, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(strings.TrimSpace(data), "="))
	if err != nil {
		return "", err
	}
	return string(decoded), nil
}

func htmlToText(value string) string {
	value = googleHTMLScriptPattern.ReplaceAllString(value, " ")
	value = googleHTMLBreakPattern.ReplaceAllString(value, "\n")
	value = googleHTMLParaPattern.ReplaceAllString(value, "\n")
	value = googleHTMLTagPattern.ReplaceAllString(value, " ")
	value = html.UnescapeString(value)
	return strings.TrimSpace(strings.Join(strings.Fields(value), " "))
}

func truncateGoogleText(value string, maxBytes int) string {
	if len(value) <= maxBytes {
		return value
	}
	if maxBytes <= 0 {
		return ""
	}
	cut := maxBytes
	for cut > 0 && (value[cut]&0xC0) == 0x80 {
		cut--
	}
	return value[:cut]
}

func (r *Runtime) sendGmailMessage(ctx context.Context, node workflow.NodeContext) (map[string]any, error) {
	if err := requireGoogleAccount(node); err != nil {
		return nil, err
	}
	toRaw := stringParam(node.Node.Params, "to")
	subject := stringParam(node.Node.Params, "subject")
	body := stringParam(node.Node.Params, "body")
	if err := validateGmailAddresses(toRaw); err != nil {
		return nil, fmt.Errorf("google: %w", err)
	}
	return r.withGoogleToken(ctx, node, func(accessToken string) (map[string]any, error) {
		profile, err := r.googleGmailProfile(ctx, accessToken)
		if err != nil {
			return nil, err
		}
		raw, err := buildGmailRawMessage(profile.EmailAddress, toRaw, subject, body)
		if err != nil {
			return nil, fmt.Errorf("google: %w", err)
		}
		base, err := r.googleGmailBaseURL()
		if err != nil {
			return nil, err
		}
		responseBody, err := googleJSONRequest(ctx, r.googleHTTPClient(), "POST", base+"/users/me/messages/send", accessToken, map[string]string{"raw": raw})
		if err != nil {
			return nil, err
		}
		var sent struct {
			ID       string   `json:"id"`
			ThreadID string   `json:"threadId"`
			LabelIDs []string `json:"labelIds"`
		}
		if err := json.Unmarshal(responseBody, &sent); err != nil {
			return nil, fmt.Errorf("google: decoding sent message: %w", err)
		}
		if sent.ID == "" {
			return nil, errors.New("google: sending email returned no message ID")
		}
		return map[string]any{
			"message_id": sent.ID,
			"thread_id":  sent.ThreadID,
			"label_ids":  sent.LabelIDs,
		}, nil
	})
}

func validateGmailAddresses(toRaw string) error {
	if strings.ContainsAny(toRaw, "\r\n") {
		return errors.New("email headers must not contain line breaks")
	}
	if strings.TrimSpace(toRaw) == "" {
		return errors.New("to is required")
	}
	if len(toRaw) > 4096 {
		return errors.New("email recipients are too long")
	}
	addresses, err := mail.ParseAddressList(toRaw)
	if err != nil || len(addresses) == 0 {
		return errors.New("to must contain valid email addresses")
	}
	for _, address := range addresses {
		if address == nil || strings.TrimSpace(address.Address) == "" {
			return errors.New("to must contain valid email addresses")
		}
	}
	return nil
}

func formatGmailAddress(address *mail.Address) string {
	if address == nil {
		return ""
	}
	if strings.TrimSpace(address.Name) == "" {
		return address.Address
	}
	return address.String()
}

func buildGmailRawMessage(fromRaw, toRaw, subject, body string) (string, error) {
	if strings.ContainsAny(fromRaw, "\r\n") || strings.ContainsAny(toRaw, "\r\n") || strings.ContainsAny(subject, "\r\n") {
		return "", errors.New("email headers must not contain line breaks")
	}
	if err := validateGmailAddresses(toRaw); err != nil {
		return "", err
	}
	if strings.TrimSpace(fromRaw) == "" {
		return "", errors.New("sender address is missing")
	}
	if strings.TrimSpace(subject) == "" {
		return "", errors.New("subject is required")
	}
	if len(subject) > 998 {
		return "", errors.New("email subject is too long")
	}
	from, err := mail.ParseAddress(fromRaw)
	if err != nil || from == nil || strings.TrimSpace(from.Address) == "" || !strings.Contains(from.Address, "@") {
		return "", errors.New("sender address is invalid")
	}
	addresses, _ := mail.ParseAddressList(toRaw)
	recipients := make([]string, 0, len(addresses))
	for _, address := range addresses {
		recipients = append(recipients, formatGmailAddress(address))
	}
	var raw strings.Builder
	raw.WriteString("From: ")
	raw.WriteString(formatGmailAddress(from))
	raw.WriteString("\r\nTo: ")
	raw.WriteString(strings.Join(recipients, ", "))
	raw.WriteString("\r\nSubject: ")
	raw.WriteString(mime.QEncoding.Encode("utf-8", subject))
	raw.WriteString("\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n")
	writer := quotedprintable.NewWriter(&raw)
	if _, err := writer.Write([]byte(body)); err != nil {
		return "", err
	}
	if err := writer.Close(); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString([]byte(raw.String())), nil
}
