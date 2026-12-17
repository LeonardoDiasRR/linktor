package entity

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBot_MarshalJSON_RedactsCustomAPIKey(t *testing.T) {
	bot := NewBot("tenant1", "Bot", BotTypeAI, AIProviderCustom, "modelo-1")
	bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
	bot.Config.CustomAPIKey = "sk-super-secret"

	// Both the value and the pointer must redact the token, keyed by the
	// exact JSON names, so a renamed key or a broken receiver cannot pass.
	tests := []struct {
		name  string
		input any
	}{
		{"Bot", *bot},
		{"*Bot", bot},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw, err := json.Marshal(tt.input)
			require.NoError(t, err)

			var got struct {
				Config map[string]any `json:"config"`
			}
			require.NoError(t, json.Unmarshal(raw, &got))

			// The token never leaks; the removed alias key never comes back.
			assert.NotContains(t, string(raw), "sk-super-secret")
			assert.Equal(t, RedactedSecret, got.Config["custom_api_key"])
			assert.NotContains(t, string(raw), "custom_model_alias")
			assert.Equal(t, "https://api.exemplo.com/v1", got.Config["custom_base_url"])
		})
	}

	// The in-memory struct is untouched (redaction happens on a copy).
	assert.Equal(t, "sk-super-secret", bot.Config.CustomAPIKey)
}

func TestBot_MarshalJSON_EmptyTokenNotRedacted(t *testing.T) {
	bot := NewBot("tenant1", "Bot", BotTypeAI, AIProviderOpenAI, "gpt-4")

	raw, err := json.Marshal(bot)
	require.NoError(t, err)
	s := string(raw)

	assert.NotContains(t, s, RedactedSecret)
	assert.NotContains(t, s, "custom_api_key")
}

func TestBot_MarshalJSON_ClearFlagNotSerialized(t *testing.T) {
	bot := NewBot("tenant1", "Bot", BotTypeAI, AIProviderCustom, "modelo-1")
	bot.Config.ClearCustomAPIKey = true
	bot.Config.CustomAPIKeyUnavailable = true

	raw, err := json.Marshal(bot)
	require.NoError(t, err)

	assert.NotContains(t, string(raw), "clear_custom_api_key")
	assert.NotContains(t, string(raw), "custom_api_key_unavailable")
}

func TestBot_UnmarshalJSON_LegacyAliasKeyIgnoredAndAbsentFromResponse(t *testing.T) {
	legacy := `{"tenant_id":"tenant1","name":"Bot","type":"ai","provider":"custom","model":"modelo-1",` +
		`"config":{"system_prompt":"oi","custom_model_alias":"meu endpoint","custom_base_url":"https://api.exemplo.com/v1","custom_api_key":"sk-super-secret"}}`
	var bot Bot
	require.NoError(t, json.Unmarshal([]byte(legacy), &bot))

	// Reading legacy JSON ignores the unknown alias key and keeps the rest.
	assert.Equal(t, "oi", bot.Config.SystemPrompt)
	assert.Equal(t, "https://api.exemplo.com/v1", bot.Config.CustomBaseURL)
	assert.Equal(t, "sk-super-secret", bot.Config.CustomAPIKey)

	raw, err := json.Marshal(bot)
	require.NoError(t, err)
	assert.Contains(t, string(raw), "custom_base_url")
	assert.NotContains(t, string(raw), "custom_model_alias")
	assert.NotContains(t, string(raw), "meu endpoint")
	assert.NotContains(t, string(raw), "sk-super-secret")
}

func TestBot_ConfigCustomHeadersJSONRoundTrip(t *testing.T) {
	raw := `{"id":"bot-1","tenant_id":"tenant1","name":"Bot","type":"ai","provider":"custom","model":"modelo-1","config":{"system_prompt":"oi","custom_base_url":"https://api.exemplo.com/v1","custom_headers":{"x-opencode-session":"sess-1"}}}`
	var bot Bot
	require.NoError(t, json.Unmarshal([]byte(raw), &bot))
	out, err := json.Marshal(bot)
	require.NoError(t, err)
	var decoded struct {
		Config map[string]any `json:"config"`
	}
	require.NoError(t, json.Unmarshal(out, &decoded))
	assert.Equal(t, map[string]any{"x-opencode-session": "sess-1"}, decoded.Config["custom_headers"])
	assert.Contains(t, string(out), "sess-1")

	// Non-custom bots may carry the field in JSON; it round-trips unchanged.
	nonCustom := `{"tenant_id":"tenant1","name":"Bot","type":"ai","provider":"openai","model":"gpt-4","config":{"custom_headers":{"x-test":"v"}}}`
	var openAIBot Bot
	require.NoError(t, json.Unmarshal([]byte(nonCustom), &openAIBot))
	openAIOut, err := json.Marshal(openAIBot)
	require.NoError(t, err)
	var decodedOpenAI struct {
		Config map[string]any `json:"config"`
	}
	require.NoError(t, json.Unmarshal(openAIOut, &decodedOpenAI))
	assert.Equal(t, map[string]any{"x-test": "v"}, decodedOpenAI.Config["custom_headers"])

	// An empty map is omitted from the serialized config.
	empty := NewBot("tenant1", "Bot", BotTypeAI, AIProviderOpenAI, "gpt-4")
	emptyOut, err := json.Marshal(empty)
	require.NoError(t, err)
	assert.NotContains(t, string(emptyOut), "custom_headers")
}
