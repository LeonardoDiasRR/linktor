package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/msgfy/linktor/internal/egress"
	"golang.org/x/time/rate"
)

const (
	defaultBaseURL    = "https://api.openai.com/v1"
	defaultTimeout    = 60 * time.Second
	defaultMaxRetries = 3
)

// maxCustomErrorBodyBytes caps how much of a custom endpoint error response is
// read; maxCustomErrorBodyRunes caps the message surfaced in the error.
const (
	maxCustomErrorBodyBytes = 4096
	maxCustomErrorBodyRunes = 512
	redactedCredential      = "[redacted]"
)

// Client is an OpenAI API client
type Client struct {
	httpClient     *http.Client
	baseURL        string
	apiKey         string
	orgID          string
	rateLimiter    *rate.Limiter
	customEndpoint bool
	customHeaders  map[string]string
	mu             sync.RWMutex
}

// ClientConfig holds configuration for the OpenAI client
type ClientConfig struct {
	APIKey              string
	OrgID               string
	BaseURL             string
	Timeout             time.Duration
	MaxRetries          int
	RateLimit           int // requests per minute
	CustomEndpoint      bool
	AllowLocalEndpoints bool
	CustomHeaders       map[string]string
}

// NewClient creates a new OpenAI client
func NewClient(config *ClientConfig) *Client {
	baseURL := config.BaseURL
	if baseURL == "" && !config.CustomEndpoint {
		baseURL = defaultBaseURL
	}
	timeout := config.Timeout
	if timeout == 0 {
		timeout = defaultTimeout
	}

	rateLimit := config.RateLimit
	if rateLimit == 0 {
		rateLimit = 60 // Default 60 requests per minute
	}

	httpClient := &http.Client{Timeout: timeout}
	apiKey := config.APIKey
	if config.CustomEndpoint {
		// net/http trims trailing spaces/tabs from header values; use the same
		// effective credential for the Authorization header and response
		// filtering. Built-in providers keep the raw key unchanged.
		httpClient = egress.NewHTTPClient(egress.Policy{AllowLocal: config.AllowLocalEndpoints}, timeout)
		apiKey = egress.NormalizeAPIKey(apiKey)
	}
	return &Client{
		httpClient:     httpClient,
		baseURL:        baseURL,
		apiKey:         apiKey,
		orgID:          config.OrgID,
		rateLimiter:    rate.NewLimiter(rate.Every(time.Minute/time.Duration(rateLimit)), 1),
		customEndpoint: config.CustomEndpoint,
		customHeaders:  config.CustomHeaders,
	}
}

// ChatCompletionRequest represents a chat completion request
type ChatCompletionRequest struct {
	Model            string          `json:"model"`
	Messages         []ChatMessage   `json:"messages"`
	MaxTokens        int             `json:"max_tokens,omitempty"`
	Temperature      float64         `json:"temperature,omitempty"`
	TopP             float64         `json:"top_p,omitempty"`
	N                int             `json:"n,omitempty"`
	Stream           bool            `json:"stream,omitempty"`
	Stop             []string        `json:"stop,omitempty"`
	PresencePenalty  float64         `json:"presence_penalty,omitempty"`
	FrequencyPenalty float64         `json:"frequency_penalty,omitempty"`
	User             string          `json:"user,omitempty"`
	ResponseFormat   *ResponseFormat `json:"response_format,omitempty"`
}

// ChatMessage represents a message in the chat
type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
	Name    string `json:"name,omitempty"`
}

// ResponseFormat specifies the format of the response
type ResponseFormat struct {
	Type string `json:"type"` // text, json_object
}

// ChatCompletionResponse represents a chat completion response
type ChatCompletionResponse struct {
	ID                string   `json:"id"`
	Object            string   `json:"object"`
	Created           int64    `json:"created"`
	Model             string   `json:"model"`
	Choices           []Choice `json:"choices"`
	Usage             Usage    `json:"usage"`
	SystemFingerprint string   `json:"system_fingerprint,omitempty"`
}

// Choice represents a completion choice
type Choice struct {
	Index        int         `json:"index"`
	Message      ChatMessage `json:"message"`
	FinishReason string      `json:"finish_reason"`
}

// Usage represents token usage
type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// EmbeddingRequest represents an embedding request
type EmbeddingRequest struct {
	Model string `json:"model"`
	Input string `json:"input"`
	User  string `json:"user,omitempty"`
}

// EmbeddingResponse represents an embedding response
type EmbeddingResponse struct {
	Object string          `json:"object"`
	Data   []EmbeddingData `json:"data"`
	Model  string          `json:"model"`
	Usage  Usage           `json:"usage"`
}

// EmbeddingData represents embedding data
type EmbeddingData struct {
	Object    string    `json:"object"`
	Embedding []float64 `json:"embedding"`
	Index     int       `json:"index"`
}

// APIError represents an OpenAI API error
type APIError struct {
	Error struct {
		Message string      `json:"message"`
		Type    string      `json:"type"`
		Param   interface{} `json:"param"`
		Code    interface{} `json:"code"`
	} `json:"error"`
}

// CustomAPIError is a non-200 response from a custom endpoint. Body holds the
// sanitized upstream body (credential redacted, truncated); Error keeps the
// historic "API error (<status>): <body>" text.
type CustomAPIError struct {
	StatusCode int
	Body       string
}

func (e *CustomAPIError) Error() string {
	return fmt.Sprintf("API error (%d): %s", e.StatusCode, e.Body)
}

// SanitizedUpstreamDiagnostic exposes the sanitized upstream cause to the
// service layer (bot test response/logs). Other error types do not implement
// it, so generic errors stay hidden.
func (e *CustomAPIError) SanitizedUpstreamDiagnostic() string {
	return e.Error()
}

// CreateChatCompletion creates a chat completion
func (c *Client) CreateChatCompletion(ctx context.Context, req *ChatCompletionRequest) (*ChatCompletionResponse, error) {
	// Wait for rate limiter
	if err := c.rateLimiter.Wait(ctx); err != nil {
		return nil, fmt.Errorf("rate limit wait: %w", err)
	}

	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	if c.customEndpoint {
		var result ChatCompletionResponse
		if err := c.postCustom(ctx, "/chat/completions", body, &result); err != nil {
			return nil, err
		}
		return &result, nil
	}

	httpReq, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}

	c.setHeaders(httpReq)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("execute request: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		var apiErr APIError
		if err := json.Unmarshal(respBody, &apiErr); err == nil && apiErr.Error.Message != "" {
			return nil, fmt.Errorf("API error (%d): %s", resp.StatusCode, apiErr.Error.Message)
		}
		return nil, fmt.Errorf("API error (%d): %s", resp.StatusCode, string(respBody))
	}

	var result ChatCompletionResponse
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("unmarshal response: %w", err)
	}

	return &result, nil
}

// CreateEmbedding creates an embedding
func (c *Client) CreateEmbedding(ctx context.Context, req *EmbeddingRequest) (*EmbeddingResponse, error) {
	// Wait for rate limiter
	if err := c.rateLimiter.Wait(ctx); err != nil {
		return nil, fmt.Errorf("rate limit wait: %w", err)
	}

	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	if c.customEndpoint {
		var result EmbeddingResponse
		if err := c.postCustom(ctx, "/embeddings", body, &result); err != nil {
			return nil, err
		}
		return &result, nil
	}

	httpReq, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/embeddings", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}

	c.setHeaders(httpReq)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("execute request: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		var apiErr APIError
		if err := json.Unmarshal(respBody, &apiErr); err == nil && apiErr.Error.Message != "" {
			return nil, fmt.Errorf("API error (%d): %s", resp.StatusCode, apiErr.Error.Message)
		}
		return nil, fmt.Errorf("API error (%d): %s", resp.StatusCode, string(respBody))
	}

	var result EmbeddingResponse
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("unmarshal response: %w", err)
	}

	return &result, nil
}

func (c *Client) postCustom(ctx context.Context, path string, body []byte, result any) error {
	endpoint, err := egress.BuildEndpoint(c.baseURL, path)
	if err != nil {
		return fmt.Errorf("invalid custom OpenAI endpoint")
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("could not create custom OpenAI request")
	}
	c.setHeaders(httpReq)
	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return fmt.Errorf("custom OpenAI request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &CustomAPIError{
			StatusCode: resp.StatusCode,
			Body:       c.customErrorBody(resp.Header.Get("Content-Type"), resp.Body),
		}
	}
	respBody, err := egress.ReadLimited(resp.Body, egress.MaxResponseBytes)
	if err != nil {
		return fmt.Errorf("could not read custom OpenAI response")
	}
	credentials := credentialForms(c.apiKey)
	if len(credentials) > 0 {
		if err := checkCustomResponse(respBody, credentials); err != nil {
			return err
		}
	}
	if err := json.Unmarshal(respBody, result); err != nil {
		return fmt.Errorf("invalid custom OpenAI response")
	}
	return nil
}

// customErrorBody discards an uncertain read or unverifiable JSON before
// publishing the body: redacting a full credential cannot hide a fragment.
func (c *Client) customErrorBody(contentType string, r io.Reader) string {
	data, err := io.ReadAll(io.LimitReader(r, maxCustomErrorBodyBytes))
	// At the cap, LimitReader cannot tell whether the upstream body ended.
	if err != nil || len(data) == maxCustomErrorBodyBytes {
		return redactedCredential
	}
	msg := string(data)
	credentials := credentialForms(c.apiKey)
	for _, credential := range credentials {
		msg = strings.ReplaceAll(msg, credential, redactedCredential)
	}
	found, ok := scanJSONStringsForCredential(msg, credentials, isJSONMediaType(contentType))
	if !ok || found {
		return redactedCredential
	}
	if utf8.RuneCountInString(msg) > maxCustomErrorBodyRunes {
		msg = string([]rune(msg)[:maxCustomErrorBodyRunes])
	}
	return msg
}

// credentialForms returns the normalized API key and, when different, the
// effective token a gateway sees after stripping leading whitespace from the
// Bearer value, so both spellings are filtered from upstream responses.
func credentialForms(apiKey string) []string {
	if apiKey == "" {
		return nil
	}
	effective := strings.TrimSpace(apiKey)
	if effective == "" || effective == apiKey {
		return []string{apiKey}
	}
	return []string{effective, apiKey}
}

func containsCredential(s string, credentials []string) bool {
	for _, credential := range credentials {
		if strings.Contains(s, credential) {
			return true
		}
	}
	return false
}

// isJSONMediaType reports whether contentType declares a JSON media type
// (a */json type or a structured +json suffix), ignoring parameters.
func isJSONMediaType(contentType string) bool {
	mediaType := strings.ToLower(strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0]))
	return strings.HasSuffix(mediaType, "/json") || strings.HasSuffix(mediaType, "+json")
}

// scanJSONStringsForCredential decodes every JSON string token in msg (object
// keys included) and reports whether any of them contains a credential after
// unescaping. A body is treated as JSON when the response declares a JSON
// media type or when, after trimming spaces and any number of UTF-8 BOMs, its
// first byte starts a JSON object, array or string; ok is false when such a
// body is not a complete JSON document (malformed, truncated or carrying a
// BOM), or when a non-JSON body contains a JSON escape sequence that could
// hide a reflected credential.
func scanJSONStringsForCredential(msg string, credentials []string, jsonDeclared bool) (found, ok bool) {
	trimmed := msg
	for {
		trimmed = strings.TrimSpace(trimmed)
		if !strings.HasPrefix(trimmed, "\xef\xbb\xbf") {
			break
		}
		trimmed = trimmed[len("\xef\xbb\xbf"):]
	}
	looksJSON := trimmed != "" && (trimmed[0] == '{' || trimmed[0] == '[' || trimmed[0] == '"')
	if !jsonDeclared && !looksJSON {
		// A body that is not JSON cannot be decoded token by token, so any JSON
		// escape may hide a reflected credential; discard it.
		if hasJSONEscape(msg) {
			return false, false
		}
		return false, true
	}
	// Token may end with EOF even with unclosed objects or arrays; a BOM is
	// rejected here even when the media type declares JSON.
	if !json.Valid([]byte(msg)) {
		return false, false
	}
	if len(credentials) == 0 {
		return false, true
	}
	dec := json.NewDecoder(strings.NewReader(msg))
	dec.UseNumber()
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return false, true
		}
		if err != nil {
			return false, false
		}
		if s, isString := tok.(string); isString && containsCredential(s, credentials) {
			return true, true
		}
	}
}

// hasJSONEscape reports whether s contains a JSON string escape sequence,
// which could encode a reflected credential in a body that is not verified JSON.
func hasJSONEscape(s string) bool {
	for i := 0; i+1 < len(s); i++ {
		if s[i] != '\\' {
			continue
		}
		switch s[i+1] {
		case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
			return true
		case 'u':
			if i+5 < len(s) && isHexDigit(s[i+2]) && isHexDigit(s[i+3]) &&
				isHexDigit(s[i+4]) && isHexDigit(s[i+5]) {
				return true
			}
		}
	}
	return false
}

func isHexDigit(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

// maxCustomScanDepth caps JSON nesting scanned by checkCustomResponse so deep
// bodies are rejected before the scan allocates per-object frame state.
const maxCustomScanDepth = 128

// checkCustomResponse scans the raw JSON token stream of a custom response:
// every string value is checked against the credentials and duplicate keys in
// the same object are rejected, so duplicate keys cannot hide a credential
// from the final struct decode. Field names are keys, never values, so they
// are never checked; any response shape works (chat, embeddings, custom).
// UseNumber keeps out-of-range numeric literals from failing the scan, and
// nesting beyond maxCustomScanDepth is rejected before allocation.
func checkCustomResponse(respBody []byte, credentials []string) error {
	type frame struct {
		object    bool
		keys      map[string]bool
		expectKey bool
	}
	var stack []frame
	dec := json.NewDecoder(bytes.NewReader(respBody))
	dec.UseNumber()
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("invalid custom OpenAI response")
		}
		switch t := tok.(type) {
		case json.Delim:
			switch t {
			case '{':
				if len(stack) >= maxCustomScanDepth {
					return fmt.Errorf("invalid custom OpenAI response")
				}
				stack = append(stack, frame{object: true, keys: map[string]bool{}, expectKey: true})
			case '[':
				if len(stack) >= maxCustomScanDepth {
					return fmt.Errorf("invalid custom OpenAI response")
				}
				stack = append(stack, frame{})
			case '}', ']':
				if len(stack) == 0 {
					return fmt.Errorf("invalid custom OpenAI response")
				}
				stack[len(stack)-1] = frame{} // release per-object state before dropping the frame
				stack = stack[:len(stack)-1]
				if len(stack) > 0 && stack[len(stack)-1].object {
					stack[len(stack)-1].expectKey = true
				}
			case ',':
				if len(stack) > 0 && stack[len(stack)-1].object {
					stack[len(stack)-1].expectKey = true
				}
			}
		case string:
			if len(stack) > 0 && stack[len(stack)-1].object && stack[len(stack)-1].expectKey {
				// Key position: track duplicates; names are never values.
				if stack[len(stack)-1].keys[t] {
					return fmt.Errorf("invalid custom OpenAI response")
				}
				stack[len(stack)-1].keys[t] = true
				stack[len(stack)-1].expectKey = false
			} else {
				if len(stack) > 0 && stack[len(stack)-1].object {
					stack[len(stack)-1].expectKey = true
				}
				if containsCredential(t, credentials) {
					return fmt.Errorf("custom OpenAI response contains a credential")
				}
			}
		default:
			if len(stack) > 0 && stack[len(stack)-1].object && !stack[len(stack)-1].expectKey {
				stack[len(stack)-1].expectKey = true
			}
		}
	}
}

// setHeaders sets the required headers for API requests. Custom headers (only
// populated for custom endpoints) go first so the fixed client headers always
// win a collision.
func (c *Client) setHeaders(req *http.Request) {
	egress.SetCustomHeaders(req.Header, c.customHeaders)
	req.Header.Set("Content-Type", "application/json")
	if !c.customEndpoint || c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	} else {
		// A tokenless custom endpoint never sends Authorization, even if a
		// caller tried to supply one as a custom header.
		req.Header.Del("Authorization")
	}
	if c.orgID != "" {
		req.Header.Set("OpenAI-Organization", c.orgID)
	}
}

// IsConfigured returns true if the client is configured with an API key
func (c *Client) IsConfigured() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.apiKey != ""
}

// Models returns a list of available models
func (c *Client) Models() []string {
	return []string{
		"gpt-4-turbo-preview",
		"gpt-4-turbo",
		"gpt-4",
		"gpt-4-0125-preview",
		"gpt-4-1106-preview",
		"gpt-3.5-turbo",
		"gpt-3.5-turbo-0125",
		"gpt-3.5-turbo-1106",
	}
}

// EmbeddingModels returns a list of available embedding models
func (c *Client) EmbeddingModels() []string {
	return []string{
		"text-embedding-ada-002",
		"text-embedding-3-small",
		"text-embedding-3-large",
	}
}

// DefaultModel returns the default chat model
func (c *Client) DefaultModel() string {
	return "gpt-4-turbo-preview"
}

// DefaultEmbeddingModel returns the default embedding model
func (c *Client) DefaultEmbeddingModel() string {
	return "text-embedding-ada-002"
}
