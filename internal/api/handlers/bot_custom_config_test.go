package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/errors"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// preservingBotRepository mirrors BotRepository.Update semantics without a DB:
// blank/redacted incoming token keeps the stored value unless ClearCustomAPIKey
// explicitly removes it, and only while the row still sits at the URL the
// handler snapshotted — a row that moved rejects preserve/clear with
// ErrCodeConflict and writes nothing. A brand new token is written together
// with the new destination, guard excluded. FindByID returns a copy so the
// stored row is not mutated before Update.
type preservingBotRepository struct {
	*mockBotRepository
	// rotateStoredURL simulates a concurrent writer committing a new
	// destination after the handler's read and before the UPDATE, so the
	// snapshot URL no longer matches the stored row.
	rotateStoredURL string
}

func (r *preservingBotRepository) FindByID(ctx context.Context, id string) (*entity.Bot, error) {
	bot, err := r.mockBotRepository.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	clone := *bot
	return &clone, nil
}

func (r *preservingBotRepository) Update(ctx context.Context, bot *entity.Bot) error {
	if r.ReturnError != nil {
		return r.ReturnError
	}
	if r.rotateStoredURL != "" {
		if existing := r.mockBotRepository.Bots[bot.ID]; existing != nil {
			moved := *existing
			moved.Config.CustomBaseURL = r.rotateStoredURL
			r.mockBotRepository.Bots[bot.ID] = &moved
		}
	}
	stored := r.mockBotRepository.Bots[bot.ID]
	// The snapshot guard only protects the stored token: preserving or removing
	// it is rejected when the row moved, while an informed new token is written
	// together with the new destination.
	touchesStoredToken := bot.Config.ClearCustomAPIKey ||
		bot.Config.CustomAPIKey == "" || bot.Config.CustomAPIKey == entity.RedactedSecret
	if stored != nil && touchesStoredToken {
		// Expected URL: the captured snapshot when present, otherwise the
		// incoming one — the same selection BotRepository.Update makes.
		expectedURL := bot.Config.CustomBaseURL
		if bot.Config.OriginalCustomBaseURLSet || bot.Config.OriginalCustomBaseURL != "" {
			expectedURL = bot.Config.OriginalCustomBaseURL
		}
		if expectedURL != stored.Config.CustomBaseURL {
			return errors.New(errors.ErrCodeConflict, "bot destination changed after the read")
		}
	}
	out := *bot
	if stored != nil && !out.Config.ClearCustomAPIKey &&
		(out.Config.CustomAPIKey == "" || out.Config.CustomAPIKey == entity.RedactedSecret) {
		out.Config.CustomAPIKey = stored.Config.CustomAPIKey
	}
	out.Config.ClearCustomAPIKey = false
	r.mockBotRepository.Bots[bot.ID] = &out
	return nil
}

func setupPreservingBotHandler(t *testing.T) (*BotHandler, *preservingBotRepository) {
	t.Helper()
	repo := &preservingBotRepository{mockBotRepository: newMockBotRepository()}
	channelRepo := testutil.NewMockChannelRepository()
	contextRepo := &mockConversationContextRepository{}
	contextService := service.NewConversationContextService(contextRepo, nil)
	aiFactory := service.NewAIProviderFactory()
	flowEngine := service.NewFlowEngineService(newMockFlowRepository(), contextRepo)
	botService := service.NewBotService(repo, channelRepo, contextRepo, contextService, aiFactory, flowEngine)
	return NewBotHandler(botService), repo
}

func seedCustomBotForHandler(repo *preservingBotRepository) *entity.Bot {
	bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
	bot.ID = "bot-1"
	bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
	bot.Config.CustomAPIKey = "sk-stored"
	bot.Config.SystemPrompt = ""
	repo.Bots["bot-1"] = bot
	return bot
}

// absentTokenRequest is the body of an update that omits custom_api_key
// entirely: the key is not present in the JSON, unlike an explicit null.
type absentTokenRequest struct {
	SystemPrompt string `json:"system_prompt"`
}

func TestBotHandler_UpdateConfig_CustomPreservesTokenOnAbsentEmptyAndRedacted(t *testing.T) {
	profile := "new profile"
	empty := ""
	redacted := entity.RedactedSecret
	cases := []struct {
		name       string
		body       any
		wantPrompt string
	}{
		{name: "absent", body: absentTokenRequest{SystemPrompt: profile}, wantPrompt: "new profile"},
		{name: "empty", body: UpdateBotConfigRequest{CustomAPIKey: &empty}},
		{name: "redacted", body: UpdateBotConfigRequest{CustomAPIKey: &redacted}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler, repo := setupPreservingBotHandler(t)
			seedCustomBotForHandler(repo)

			w, c := newTestContext(http.MethodPut, "/bots/bot-1/config", tc.body)
			c.Set("tenant_id", "tenant-1")
			c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
			handler.UpdateConfig(c)

			require.Equal(t, http.StatusOK, w.Code)
			assert.Equal(t, tc.wantPrompt, repo.Bots["bot-1"].Config.SystemPrompt)
			assert.Equal(t, "sk-stored", repo.Bots["bot-1"].Config.CustomAPIKey)
			assert.NotContains(t, w.Body.String(), "sk-stored")
			assert.Contains(t, w.Body.String(), entity.RedactedSecret)
		})
	}
}

func TestBotHandler_UpdateConfig_CustomTokenlessClearsAndDestinationChangeRequiresCredential(t *testing.T) {
	t.Run("tokenless clears stored token", func(t *testing.T) {
		handler, repo := setupPreservingBotHandler(t)
		seedCustomBotForHandler(repo)

		w, c := newTestContext(http.MethodPut, "/bots/bot-1/config", UpdateBotConfigRequest{Tokenless: true})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.UpdateConfig(c)

		require.Equal(t, http.StatusOK, w.Code)
		assert.Empty(t, repo.Bots["bot-1"].Config.CustomAPIKey)
		assert.NotContains(t, w.Body.String(), "sk-stored")
	})

	t.Run("changed destination with blank token rejected; new token accepted", func(t *testing.T) {
		handler, repo := setupPreservingBotHandler(t)
		seedCustomBotForHandler(repo)

		newURL := "https://outro.exemplo.com/v1"
		w, c := newTestContext(http.MethodPut, "/bots/bot-1/config", UpdateBotConfigRequest{CustomBaseURL: &newURL})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.UpdateConfig(c)
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Equal(t, "https://api.exemplo.com/v1", repo.Bots["bot-1"].Config.CustomBaseURL)
		assert.Equal(t, "sk-stored", repo.Bots["bot-1"].Config.CustomAPIKey)

		newKey := "sk-dest-new"
		w, c = newTestContext(http.MethodPut, "/bots/bot-1/config", UpdateBotConfigRequest{
			CustomBaseURL: &newURL,
			CustomAPIKey:  &newKey,
		})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.UpdateConfig(c)
		require.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, "https://outro.exemplo.com/v1", repo.Bots["bot-1"].Config.CustomBaseURL)
		assert.Equal(t, "sk-dest-new", repo.Bots["bot-1"].Config.CustomAPIKey)
		assert.NotContains(t, w.Body.String(), "sk-dest-new")
	})

	t.Run("tokenless with new destination saves URL without token", func(t *testing.T) {
		handler, repo := setupPreservingBotHandler(t)
		seedCustomBotForHandler(repo)

		newURL := "https://outro.exemplo.com/v1"
		w, c := newTestContext(http.MethodPut, "/bots/bot-1/config", UpdateBotConfigRequest{
			CustomBaseURL: &newURL,
			Tokenless:     true,
		})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.UpdateConfig(c)

		require.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, "https://outro.exemplo.com/v1", repo.Bots["bot-1"].Config.CustomBaseURL)
		assert.Empty(t, repo.Bots["bot-1"].Config.CustomAPIKey)
		assert.NotContains(t, w.Body.String(), "sk-stored")
	})

	t.Run("tokenless with new token rejected", func(t *testing.T) {
		handler, repo := setupPreservingBotHandler(t)
		seedCustomBotForHandler(repo)

		newURL := "https://outro.exemplo.com/v1"
		newKey := "sk-dest-new"
		w, c := newTestContext(http.MethodPut, "/bots/bot-1/config", UpdateBotConfigRequest{
			CustomBaseURL: &newURL,
			CustomAPIKey:  &newKey,
			Tokenless:     true,
		})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.UpdateConfig(c)

		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Equal(t, "https://api.exemplo.com/v1", repo.Bots["bot-1"].Config.CustomBaseURL)
		assert.Equal(t, "sk-stored", repo.Bots["bot-1"].Config.CustomAPIKey)
		assert.NotContains(t, w.Body.String(), "sk-dest-new")
	})

	t.Run("row moved after the read returns 409 and writes nothing", func(t *testing.T) {
		handler, repo := setupPreservingBotHandler(t)
		seedCustomBotForHandler(repo)
		repo.rotateStoredURL = "https://concorrente.exemplo.com/v1"

		profile := "new profile"
		w, c := newTestContext(http.MethodPut, "/bots/bot-1/config", UpdateBotConfigRequest{SystemPrompt: &profile})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.UpdateConfig(c)

		require.Equal(t, http.StatusConflict, w.Code)
		assert.Equal(t, "https://concorrente.exemplo.com/v1", repo.Bots["bot-1"].Config.CustomBaseURL)
		assert.Equal(t, "sk-stored", repo.Bots["bot-1"].Config.CustomAPIKey)
		assert.Empty(t, repo.Bots["bot-1"].Config.SystemPrompt)
		assert.NotContains(t, w.Body.String(), "sk-stored")
	})
}

func TestBotHandler_UpdateConfig_ReplacesUnavailableCredential(t *testing.T) {
	handler, repo := setupPreservingBotHandler(t)
	bot := seedCustomBotForHandler(repo)
	// Simulate a persisted ciphertext that failed to decrypt: token empty but
	// flagged unavailable, while the stored ciphertext must be replaceable.
	bot.Config.CustomAPIKey = ""
	bot.Config.CustomAPIKeyUnavailable = true

	newKey := "sk-fixed"
	w, c := newTestContext(http.MethodPut, "/bots/bot-1/config", UpdateBotConfigRequest{CustomAPIKey: &newKey})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
	handler.UpdateConfig(c)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "sk-fixed", repo.Bots["bot-1"].Config.CustomAPIKey)
	assert.False(t, repo.Bots["bot-1"].Config.CustomAPIKeyUnavailable)
	assert.NotContains(t, w.Body.String(), "sk-fixed")
}

func TestBotHandler_Update_ProviderValidationAndConversionToCustom(t *testing.T) {
	handler, repo := setupPreservingBotHandler(t)
	bot := entity.NewBot("tenant-1", "OpenAI Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	repo.Bots["bot-1"] = bot

	for _, provider := range []string{"", "garbage"} {
		p := provider
		w, c := newTestContext(http.MethodPut, "/bots/bot-1", UpdateBotRequest{Provider: &p})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.Update(c)
		assert.Equal(t, http.StatusBadRequest, w.Code, "provider %q should be rejected", provider)
		assert.Equal(t, entity.AIProviderOpenAI, repo.Bots["bot-1"].Provider)
	}

	provider := "custom"
	model := "modelo-1"
	baseURL := "https://api.exemplo.com/v1/"
	key := "sk-converted"
	w, c := newTestContext(http.MethodPut, "/bots/bot-1", UpdateBotRequest{
		Provider:      &provider,
		Model:         &model,
		CustomBaseURL: &baseURL,
		CustomAPIKey:  &key,
	})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
	handler.Update(c)

	require.Equal(t, http.StatusOK, w.Code)
	stored := repo.Bots["bot-1"]
	assert.Equal(t, entity.AIProviderCustom, stored.Provider)
	assert.Equal(t, "modelo-1", stored.Model)
	assert.Equal(t, "https://api.exemplo.com/v1", stored.Config.CustomBaseURL)
	assert.Equal(t, "sk-converted", stored.Config.CustomAPIKey)
	assert.NotContains(t, w.Body.String(), "sk-converted")
	assert.Contains(t, w.Body.String(), entity.RedactedSecret)
}

func TestBotHandler_Update_LegacyAliasKeyTreatedAsUnknownField(t *testing.T) {
	const prompt = "novo prompt"
	cases := []struct {
		name         string
		value        any
		absentMarker string
	}{
		{name: "string", value: "meu endpoint", absentMarker: "meu endpoint"},
		{name: "object", value: map[string]int{"x": 1}, absentMarker: `"x"`},
	}
	keys := []string{"custom_model_alias", "campo_desconhecido"}
	for _, tc := range cases {
		for _, key := range keys {
			t.Run(tc.name+"/"+key, func(t *testing.T) {
				handler, repo := setupPreservingBotHandler(t)
				seedCustomBotForHandler(repo)
				body := map[string]any{"system_prompt": prompt, key: tc.value}
				w, c := newTestContext(http.MethodPut, "/bots/bot-1", body)
				c.Set("tenant_id", "tenant-1")
				c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
				handler.Update(c)

				require.Equal(t, http.StatusOK, w.Code)
				assert.Equal(t, prompt, repo.Bots["bot-1"].Config.SystemPrompt)
				for _, absentKey := range keys {
					assert.NotContains(t, w.Body.String(), absentKey)
				}
				assert.NotContains(t, w.Body.String(), tc.absentMarker)
			})
		}
	}
}

func seedCustomBotHeadersJSON(t *testing.T, repo *preservingBotRepository, headers map[string]string) {
	t.Helper()
	payload := map[string]any{
		"id": "bot-1", "tenant_id": "tenant-1", "name": "Custom Bot", "type": "ai",
		"provider": "custom", "model": "modelo-1", "status": "inactive",
		"config": map[string]any{
			"system_prompt": "", "custom_base_url": "https://api.exemplo.com/v1",
			"custom_api_key": "sk-stored", "custom_headers": headers,
		},
	}
	raw, err := json.Marshal(payload)
	require.NoError(t, err)
	var bot entity.Bot
	require.NoError(t, json.Unmarshal(raw, &bot))
	repo.Bots["bot-1"] = &bot
}

func storedBotConfigHeaders(t *testing.T, bot *entity.Bot) any {
	t.Helper()
	raw, err := json.Marshal(bot)
	require.NoError(t, err)
	var decoded struct {
		Config map[string]any `json:"config"`
	}
	require.NoError(t, json.Unmarshal(raw, &decoded))
	return decoded.Config["custom_headers"]
}

func newSeededCustomHeadersHandler(t *testing.T) (*BotHandler, *preservingBotRepository) {
	t.Helper()
	handler, repo := setupPreservingBotHandler(t)
	seedCustomBotHeadersJSON(t, repo, map[string]string{"x-opencode-session": "sess-saved"})
	return handler, repo
}

func TestBotHandler_CustomHeaders_RejectsAcceptEncoding(t *testing.T) {
	t.Run("create", func(t *testing.T) {
		handler, repo := setupPreservingBotHandler(t)
		body := map[string]any{
			"name": "Custom Bot", "type": string(entity.BotTypeAI), "provider": string(entity.AIProviderCustom),
			"model": "modelo-1", "custom_base_url": "https://api.exemplo.com/v1",
			"custom_headers": map[string]string{"Accept-Encoding": "gzip"},
		}
		w, c := newTestContext(http.MethodPost, "/bots", body)
		c.Set("tenant_id", "tenant-1")
		handler.Create(c)
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Contains(t, w.Body.String(), "custom_headers must not set accept-encoding")
		assert.Empty(t, repo.Bots)
	})

	t.Run("update", func(t *testing.T) {
		handler, repo := newSeededCustomHeadersHandler(t)
		w, c := newTestContext(http.MethodPut, "/bots/bot-1", map[string]any{
			"custom_headers": map[string]string{"aCcEpT-eNcOdInG": "gzip"},
		})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.Update(c)
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Contains(t, w.Body.String(), "custom_headers must not set accept-encoding")
		assert.Equal(t, map[string]any{"x-opencode-session": "sess-saved"}, storedBotConfigHeaders(t, repo.Bots["bot-1"]))
	})

	t.Run("update config", func(t *testing.T) {
		handler, repo := newSeededCustomHeadersHandler(t)
		w, c := newTestContext(http.MethodPut, "/bots/bot-1/config", map[string]any{
			"custom_headers": map[string]string{"ACCEPT-ENCODING": "gzip"},
		})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.UpdateConfig(c)
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Contains(t, w.Body.String(), "custom_headers must not set accept-encoding")
		assert.Equal(t, map[string]any{"x-opencode-session": "sess-saved"}, storedBotConfigHeaders(t, repo.Bots["bot-1"]))
	})
}

func TestBotHandler_CustomHeaders_CreateAndUpdate(t *testing.T) {
	t.Run("create stores and returns headers in clear", func(t *testing.T) {
		handler, repo := setupPreservingBotHandler(t)
		body := map[string]any{
			"name": "Custom Bot", "type": string(entity.BotTypeAI), "provider": string(entity.AIProviderCustom),
			"model": "modelo-1", "custom_base_url": "https://api.exemplo.com/v1",
			"custom_headers": map[string]string{"x-opencode-session": "sess-created"},
		}
		w, c := newTestContext(http.MethodPost, "/bots", body)
		c.Set("tenant_id", "tenant-1")
		handler.Create(c)
		require.Equal(t, http.StatusCreated, w.Code)
		var stored *entity.Bot
		for _, b := range repo.Bots {
			stored = b
		}
		require.NotNil(t, stored)
		assert.Equal(t, map[string]any{"x-opencode-session": "sess-created"}, storedBotConfigHeaders(t, stored))
		assert.Contains(t, w.Body.String(), "sess-created")
	})

	t.Run("create rejects invalid headers", func(t *testing.T) {
		handler, repo := setupPreservingBotHandler(t)
		body := map[string]any{
			"name": "Custom Bot", "type": string(entity.BotTypeAI), "provider": string(entity.AIProviderCustom),
			"model": "modelo-1", "custom_base_url": "https://api.exemplo.com/v1",
			"custom_headers": map[string]string{"hOsT": "elsewhere.example"},
		}
		w, c := newTestContext(http.MethodPost, "/bots", body)
		c.Set("tenant_id", "tenant-1")
		handler.Create(c)
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Contains(t, w.Body.String(), "custom_headers must not set host")
		assert.Empty(t, repo.Bots)
	})

	t.Run("update preserves absent key and explicit null", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			body map[string]any
		}{
			{name: "absent key", body: map[string]any{"name": "Renamed"}},
			{name: "explicit null", body: map[string]any{"custom_headers": nil}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				handler, repo := newSeededCustomHeadersHandler(t)
				w, c := newTestContext(http.MethodPut, "/bots/bot-1", tc.body)
				c.Set("tenant_id", "tenant-1")
				c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
				handler.Update(c)
				require.Equal(t, http.StatusOK, w.Code)
				assert.Equal(t, map[string]any{"x-opencode-session": "sess-saved"}, storedBotConfigHeaders(t, repo.Bots["bot-1"]))
			})
		}
	})

	t.Run("update replaces with map and clears with empty map", func(t *testing.T) {
		handler, repo := newSeededCustomHeadersHandler(t)
		w, c := newTestContext(http.MethodPut, "/bots/bot-1", map[string]any{
			"custom_headers": map[string]string{"x-other": "value-2"},
		})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.Update(c)
		require.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, map[string]any{"x-other": "value-2"}, storedBotConfigHeaders(t, repo.Bots["bot-1"]))

		w, c = newTestContext(http.MethodPut, "/bots/bot-1", map[string]any{
			"custom_headers": map[string]string{},
		})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.Update(c)
		require.Equal(t, http.StatusOK, w.Code)
		assert.Nil(t, storedBotConfigHeaders(t, repo.Bots["bot-1"]))
	})

	t.Run("update rejects invalid headers without changing stored map", func(t *testing.T) {
		handler, repo := newSeededCustomHeadersHandler(t)
		w, c := newTestContext(http.MethodPut, "/bots/bot-1", map[string]any{
			"custom_headers": map[string]string{"TRANSFER-Encoding": "chunked"},
		})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.Update(c)
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Contains(t, w.Body.String(), "custom_headers must not set transfer-encoding")
		assert.Equal(t, map[string]any{"x-opencode-session": "sess-saved"}, storedBotConfigHeaders(t, repo.Bots["bot-1"]))
	})
}

func TestBotHandler_CustomHeaders_UpdateConfig(t *testing.T) {
	t.Run("preserves absent key and explicit null", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			body map[string]any
		}{
			{name: "absent key", body: map[string]any{"system_prompt": "new prompt"}},
			{name: "explicit null", body: map[string]any{"custom_headers": nil}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				handler, repo := newSeededCustomHeadersHandler(t)
				w, c := newTestContext(http.MethodPut, "/bots/bot-1/config", tc.body)
				c.Set("tenant_id", "tenant-1")
				c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
				handler.UpdateConfig(c)
				require.Equal(t, http.StatusOK, w.Code)
				assert.Equal(t, map[string]any{"x-opencode-session": "sess-saved"}, storedBotConfigHeaders(t, repo.Bots["bot-1"]))
			})
		}
	})

	t.Run("replaces with map and clears with empty map", func(t *testing.T) {
		handler, repo := newSeededCustomHeadersHandler(t)
		w, c := newTestContext(http.MethodPut, "/bots/bot-1/config", map[string]any{
			"custom_headers": map[string]string{"x-other": "value-2"},
		})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.UpdateConfig(c)
		require.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, map[string]any{"x-other": "value-2"}, storedBotConfigHeaders(t, repo.Bots["bot-1"]))

		w, c = newTestContext(http.MethodPut, "/bots/bot-1/config", map[string]any{
			"custom_headers": map[string]string{},
		})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.UpdateConfig(c)
		require.Equal(t, http.StatusOK, w.Code)
		assert.Nil(t, storedBotConfigHeaders(t, repo.Bots["bot-1"]))
	})

	t.Run("rejects invalid headers without changing stored map", func(t *testing.T) {
		handler, repo := newSeededCustomHeadersHandler(t)
		w, c := newTestContext(http.MethodPut, "/bots/bot-1/config", map[string]any{
			"custom_headers": map[string]string{"cOnNeCtIoN": "close"},
		})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.UpdateConfig(c)
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Contains(t, w.Body.String(), "custom_headers must not set connection")
		assert.Equal(t, map[string]any{"x-opencode-session": "sess-saved"}, storedBotConfigHeaders(t, repo.Bots["bot-1"]))
	})
}
