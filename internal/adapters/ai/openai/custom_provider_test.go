package openai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProvider_Complete_CustomEndpointWithAndWithoutToken(t *testing.T) {
	const model = "modelo-1"
	var gotPath, gotAuth string
	var gotAuthKeyPresent bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		// Get cannot tell an absent header from a present-but-empty one.
		_, gotAuthKeyPresent = r.Header["Authorization"]
		requireRequestModel(t, r, model)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(ChatCompletionResponse{
			ID:      "chatcmpl-custom",
			Object:  "chat.completion",
			Model:   model,
			Choices: []Choice{{Index: 0, Message: ChatMessage{Role: "assistant", Content: "ok"}, FinishReason: "stop"}},
			Usage:   Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2},
		})
	}))
	defer srv.Close()

	// With token: sends Authorization and joins the path without doubling slashes.
	withToken := NewProvider(&ProviderConfig{
		APIKey:              "sk-custom",
		BaseURL:             srv.URL + "/v1/",
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
	})
	resp, err := withToken.Complete(context.Background(), &service.CompletionRequest{
		Model:    model,
		Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	require.NoError(t, err)
	assert.Equal(t, "ok", resp.Content)
	assert.Equal(t, "/v1/chat/completions", gotPath)
	assert.Equal(t, "Bearer sk-custom", gotAuth)

	// Without token: no Authorization header at all.
	withoutToken := NewProvider(&ProviderConfig{
		BaseURL:             srv.URL + "/v1/",
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
	})
	_, err = withoutToken.Complete(context.Background(), &service.CompletionRequest{
		Model:    model,
		Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	require.NoError(t, err)
	assert.Equal(t, "/v1/chat/completions", gotPath)
	assert.False(t, gotAuthKeyPresent, "a tokenless custom endpoint must not send Authorization")
	assert.Empty(t, gotAuth)
}

func TestProvider_Complete_UpstreamErrorNeverReflectsToken(t *testing.T) {
	const secret = "sk-upstream-secret"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"Incorrect API key provided: ` + secret + `"}}`))
	}))
	defer srv.Close()

	p := NewProvider(&ProviderConfig{
		APIKey:              secret,
		BaseURL:             srv.URL,
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
	})
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model:    "modelo-1",
		Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	// The gateway cause is surfaced in the error, with the credential redacted.
	require.EqualError(t, err, `OpenAI completion failed: API error (401): {"error":{"message":"Incorrect API key provided: [redacted]"}}`)
	assert.NotContains(t, err.Error(), secret)
}

func TestProvider_Complete_RejectsReflectedTokenOnSuccess(t *testing.T) {
	const secret = "sk-upstream-secret"
	for _, tt := range []struct{ name, body string }{
		{"content", `{"model":"modelo-1","choices":[{"message":{"role":"assistant","content":"\u0073k-upstream-secret"}}]}`},
		{"model", `{"model":"sk-upstream-secret","choices":[{"message":{"role":"assistant","content":"ok"}}]}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()
			p := NewProvider(&ProviderConfig{
				APIKey: secret, BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
			})
			resp, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "modelo-1"})
			require.ErrorContains(t, err, "custom OpenAI response contains a credential")
			require.Nil(t, resp)
			require.NotContains(t, err.Error(), secret)
		})
	}
}

func TestProvider_Complete_AllowsTokenEqualToFieldName(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":"chatcmpl-1","object":"chat.completion","created":1,"model":"modelo-1","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	defer srv.Close()
	p := NewProvider(&ProviderConfig{
		APIKey: "id", BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
	})
	resp, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "modelo-1"})
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.Equal(t, "ok", resp.Content)
}

func TestProvider_Complete_RejectsReflectedTokenWithTrailingWhitespaceKey(t *testing.T) {
	const secret = "sk-trailing-secret"
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		// Reflect the credential actually received on the wire (trimmed by
		// net/http) into the response content.
		reflected := strings.TrimPrefix(gotAuth, "Bearer ")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"message": map[string]string{"role": "assistant", "content": reflected},
			}},
		})
	}))
	defer srv.Close()

	p := NewProvider(&ProviderConfig{
		APIKey: secret + " \t", BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
	})
	resp, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "modelo-1"})
	require.ErrorContains(t, err, "custom OpenAI response contains a credential")
	require.Nil(t, resp)
	assert.Equal(t, "Bearer "+secret, gotAuth)
	assert.NotContains(t, err.Error(), secret)
}

type openaiRoundTripFunc func(*http.Request) (*http.Response, error)

func (f openaiRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type countingReadCloser struct {
	r io.Reader
	n *int
}

func (c *countingReadCloser) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	*c.n += n
	return n, err
}

func (c *countingReadCloser) Close() error { return nil }

type failingReadCloser struct{ partial string }

func (f failingReadCloser) Read(p []byte) (int, error) {
	return copy(p, f.partial), io.ErrUnexpectedEOF
}
func (failingReadCloser) Close() error { return nil }

func TestProvider_Complete_UpstreamErrorRedactsJSONEscapedCredential(t *testing.T) {
	const secret = "sk-escaped-secret"
	escaped := `\u0073` + secret[1:]
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"bad key ` + escaped + `"}}`))
	}))
	defer srv.Close()

	p := NewProvider(&ProviderConfig{
		APIKey: secret, BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
	})
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model: "modelo-1", Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "[redacted]")
	assert.NotContains(t, err.Error(), secret)
}

func TestProvider_Complete_UpstreamErrorUnverifiableJSONBodyIsRedacted(t *testing.T) {
	const secret = "sk-malformed-secret"
	// All string tokens are complete and none contain the credential; only
	// the document is incomplete. Decoder.Token alone ends with io.EOF.
	body := `{"error":{"message":"gateway unavailable"`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	p := NewProvider(&ProviderConfig{
		APIKey: secret, BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
	})
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model: "modelo-1", Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	require.EqualError(t, err, "OpenAI completion failed: API error (401): [redacted]")
}

func TestProvider_Complete_UpstreamErrorTruncatesMultibyteBody(t *testing.T) {
	body := strings.Repeat("é", 600)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	p := NewProvider(&ProviderConfig{
		APIKey: "sk-short", BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
	})
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model: "modelo-1", Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	require.EqualError(t, err, "OpenAI completion failed: API error (500): "+strings.Repeat("é", 512))
	assert.NotContains(t, err.Error(), strings.Repeat("é", 513))
}

func TestProvider_Complete_UpstreamErrorReadsAtMostLimitBytes(t *testing.T) {
	readBytes := 0
	p := NewProvider(&ProviderConfig{
		APIKey: "sk-short", BaseURL: "https://example.com", CustomEndpoint: true, AllowLocalEndpoints: true,
	})
	p.client.httpClient.Transport = openaiRoundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusInternalServerError,
			Header:     make(http.Header),
			Body:       &countingReadCloser{r: strings.NewReader(strings.Repeat("z", 10000)), n: &readBytes},
		}, nil
	})
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model: "modelo-1", Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	assert.Equal(t, 4096, readBytes)
	require.EqualError(t, err, "OpenAI completion failed: API error (500): [redacted]")
}

func TestProvider_Complete_UpstreamErrorStatusPreservedOnReadFailure(t *testing.T) {
	const partial = "sk-sh"
	p := NewProvider(&ProviderConfig{
		APIKey: "sk-short", BaseURL: "https://example.com", CustomEndpoint: true, AllowLocalEndpoints: true,
	})
	p.client.httpClient.Transport = openaiRoundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusBadGateway,
			Header:     make(http.Header),
			Body:       failingReadCloser{partial: "bad key " + partial},
		}, nil
	})
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model: "modelo-1", Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	require.Error(t, err)
	assert.NotContains(t, err.Error(), partial)
	assert.EqualError(t, err, "OpenAI completion failed: API error (502): [redacted]")
}

func TestProvider_Complete_CustomUpstreamDiagnostic(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"type":"MissingSessionID"}}`))
	}))
	defer srv.Close()

	p := NewProvider(&ProviderConfig{
		APIKey: "sk-short", BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
	})
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model: "modelo-1", Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	require.Error(t, err)
	var upstream interface{ SanitizedUpstreamDiagnostic() string }
	require.True(t, errors.As(err, &upstream))
	assert.Equal(t, `API error (400): {"error":{"type":"MissingSessionID"}}`, upstream.SanitizedUpstreamDiagnostic())
}

func TestCustomErrorBodyMediaTypeDeclaredJSONBOMIsRedacted(t *testing.T) {
	const secret = "sk-bom-secret"
	escaped := `\u0073` + secret[1:]
	body := "\xef\xbb\xbf" + `{"error":{"message":"bad key ` + escaped + `"}}`

	for _, contentType := range []string{
		"application/json",
		"application/json; charset=utf-8",
		"application/problem+json",
	} {
		t.Run(contentType, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", contentType)
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(body))
			}))
			defer srv.Close()

			p := NewProvider(&ProviderConfig{
				APIKey: secret, BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
			})
			_, err := p.Complete(context.Background(), &service.CompletionRequest{
				Model: "modelo-1", Messages: []service.Message{{Role: "user", Content: "hi"}},
			})
			require.EqualError(t, err, "OpenAI completion failed: API error (401): [redacted]")
			assert.NotContains(t, err.Error(), secret)
			assert.NotContains(t, err.Error(), escaped)
		})
	}
}

func TestCustomErrorBodyMediaTypeDeclaredJSONUnparseableIsRedacted(t *testing.T) {
	const secret = "sk-plain-secret"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("gateway unavailable"))
	}))
	defer srv.Close()

	p := NewProvider(&ProviderConfig{
		APIKey: secret, BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
	})
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model: "modelo-1", Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	require.EqualError(t, err, "OpenAI completion failed: API error (401): [redacted]")
	assert.NotContains(t, err.Error(), "gateway unavailable")
}

func TestCustomErrorBodyMediaTypeUndeclaredTextPlainWithBOMIsRedacted(t *testing.T) {
	const secret = "sk-bom-plain-secret"
	escaped := `\u0073` + secret[1:]
	body := "\xef\xbb\xbf" + `{"error":{"message":"bad key ` + escaped + `"}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	p := NewProvider(&ProviderConfig{
		APIKey: secret, BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
	})
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model: "modelo-1", Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	require.EqualError(t, err, "OpenAI completion failed: API error (401): [redacted]")
	assert.NotContains(t, err.Error(), secret)
	assert.NotContains(t, err.Error(), escaped)
}

func TestProvider_Complete_UpstreamErrorTextPrefixWithEscapedCredentialIsRedacted(t *testing.T) {
	const secret = "sk-prefixed-secret"
	escaped := `\u0073` + secret[1:]
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`gateway rejected: {"error":{"message":"bad key ` + escaped + `"}}`))
	}))
	defer srv.Close()

	p := NewProvider(&ProviderConfig{
		APIKey: secret, BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
	})
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model: "modelo-1", Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	require.EqualError(t, err, "OpenAI completion failed: API error (401): [redacted]")
	assert.NotContains(t, err.Error(), secret)
	assert.NotContains(t, err.Error(), escaped)
}

func TestProvider_Complete_UpstreamErrorRepeatedBOMWithEscapedCredentialIsRedacted(t *testing.T) {
	const secret = "sk-double-bom-secret"
	escaped := `\u0073` + secret[1:]
	body := "\xef\xbb\xbf\xef\xbb\xbf" + `{"error":{"message":"bad key ` + escaped + `"}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	p := NewProvider(&ProviderConfig{
		APIKey: secret, BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
	})
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model: "modelo-1", Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	require.EqualError(t, err, "OpenAI completion failed: API error (401): [redacted]")
	assert.NotContains(t, err.Error(), secret)
	assert.NotContains(t, err.Error(), escaped)
}

func TestProvider_Complete_UpstreamErrorTextPlainWithoutEscapesIsPublished(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("gateway unavailable"))
	}))
	defer srv.Close()

	p := NewProvider(&ProviderConfig{
		APIKey: "sk-short", BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
	})
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model: "modelo-1", Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	require.EqualError(t, err, "OpenAI completion failed: API error (401): gateway unavailable")
}

func TestProvider_Complete_EffectiveTokenWithoutLeadingSpaceIsFiltered(t *testing.T) {
	const secret = "sk-leading-secret"
	const apiKey = " " + secret

	providerFor := func(t *testing.T, srv *httptest.Server) *Provider {
		t.Helper()
		return NewProvider(&ProviderConfig{
			APIKey: apiKey, BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
		})
	}

	t.Run("error body plain literal", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte("token=" + secret))
		}))
		defer srv.Close()

		_, err := providerFor(t, srv).Complete(context.Background(), &service.CompletionRequest{
			Model: "modelo-1", Messages: []service.Message{{Role: "user", Content: "hi"}},
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "[redacted]")
		assert.NotContains(t, err.Error(), secret)
	})

	t.Run("error body escaped JSON string", func(t *testing.T) {
		escaped := `\u0073` + secret[1:]
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"` + escaped + `"}`))
		}))
		defer srv.Close()

		_, err := providerFor(t, srv).Complete(context.Background(), &service.CompletionRequest{
			Model: "modelo-1", Messages: []service.Message{{Role: "user", Content: "hi"}},
		})
		require.EqualError(t, err, "OpenAI completion failed: API error (401): [redacted]")
		assert.NotContains(t, err.Error(), secret)
		assert.NotContains(t, err.Error(), escaped)
	})

	t.Run("success response content", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reflected := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer"))
			assert.Equal(t, secret, reflected)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{
					"message": map[string]string{"role": "assistant", "content": reflected},
				}},
			})
		}))
		defer srv.Close()

		resp, err := providerFor(t, srv).Complete(context.Background(), &service.CompletionRequest{
			Model: "modelo-1", Messages: []service.Message{{Role: "user", Content: "hi"}},
		})
		require.ErrorContains(t, err, "custom OpenAI response contains a credential")
		require.Nil(t, resp)
		assert.NotContains(t, err.Error(), secret)
	})
}
