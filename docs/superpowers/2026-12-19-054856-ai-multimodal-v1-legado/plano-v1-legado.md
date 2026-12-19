# Caminho legado `BotServiceImpl.processAIMessage` (V1) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Dar ao caminho legado de geração (`BotServiceImpl.processAIMessage`, em `internal/application/service/bot.go`) o mesmo tratamento multimodal de entrada dos bots `custom`: anexos da mensagem atual assinados na última mensagem do usuário, `MessageID` propagado, e aviso estruturado para provedores não-custom.

**Architecture:** `BotServiceImpl` ganha um assinador opcional (`SetMediaSigner`) e, ao montar o `CompletionRequest` em `processAIMessage`, copia a fatia de mensagens e só mapeia `message.Attachments` para a última mensagem `user` quando `bot.Provider == entity.AIProviderCustom` e `message.ConversationID == conversation.ID`. Cada anexo passa por `media.ScopedInputURL`; no escopo vira `MediaAttachment` com URL assinada (`mediaSigner.SignURL`, nil-safe) e `Filename` sanitizado (`media.SafeFilename`); fora do escopo gera nota textual no prompt + log `ai_attachment_degraded` (`reason: media_out_of_scope`). Não-custom loga `ai_attachment_not_forwarded_non_custom` e segue texto-only; `MessageID` (`json:"-"`) é sempre preenchido.

**Tech Stack:** Go 1.26 (`go.mod`), testes com `testing` + `github.com/stretchr/testify` (`assert`/`require`), logger `go.uber.org/zap` via `pkg/logger`, contratos F0 `internal/media` e `internal/infrastructure/storage` (`storage.MediaSigner`).

## Global Constraints

- Somente bots `Provider == "custom"` encaminham anexos; demais provedores logam `ai_attachment_not_forwarded_non_custom` e seguem texto-only.
- Payload texto-only (sem anexos) permanece **byte a byte idêntico** nos dois estilos custom e nos provedores nativos (OpenAI nativo/OpenRouter).
- Tetos: 64 MiB binários por mídia e agregado por direção; 50 MiB para `audio_url` no Responses; 88 MiB de corpo JSON agregado só nas completions de conversa custom. Go 1.26 (`go.mod`).
- Segurança: `filename` do provedor sanitizado (`media.SafeFilename`); URL externa devolvida pela IA buscada com a política de egresso (`egress.Policy`, mesmo `AllowLocal` da #16); logs nunca incluem credenciais, bytes binários nem URLs.
- **Um arquivo por task**; commits somente pelo controller, apenas com o arquivo da task.
- Só `bot.response` usa workers concorrentes; análise e escalonamento seguem seriais.
- Escopo V1: apenas `internal/application/service/bot.go` e `internal/application/service/bot_multimodal_test.go`; sem adapter real nem JetStream; nada de `GenerateAIResponseUseCase` (V4) ou adapter (V6).
- Vínculo obrigatório: só usa anexos quando `message.ConversationID == conversation.ID`; fora disso ignora (não vaza anexo de outra conversa).
- Escopo de mídia: cada anexo passa por `media.ScopedInputURL`; fora do escopo degrada com nota textual no prompt + log `ai_attachment_degraded` (`reason` `media_out_of_scope`), sem assinatura nem encaminhamento.
- URL enviada ao modelo é a cópia assinada (`mediaSigner.SignURL`, nil-safe); nome do anexo sanitizado (`media.SafeFilename`).

## Decisões do plano (ambiguidades resolvidas)

- **`media.SafeFilename` no mapeamento:** o trecho de detalhe T37 do monólito copiava `att.Filename` cru; a spec V1 (req. 4) exige sanitização, então o plano usa `Filename: media.SafeFilename(att.Filename)` (se sanitizar para `""`, o campo fica vazio e `omitempty` o omite do JSON; o adapter decide fallback).
- **Ordem teste → implementação:** Task 1 cria o teste (vermelho de compilação por `SetMediaSigner` indefinido) e Task 2 implementa e fecha; preserva o encadeamento T36→T37 do monólito e a fase derivada (Task 2 = fase 2).
- **Import sem alias:** `bot.go` usa `"github.com/msgfy/linktor/internal/infrastructure/storage"` como `storage` (não há conflito de nome no arquivo; o monólito usava alias `storageLib` sem necessidade).
- **Log non-custom exige vínculo:** a condição externa `message.ConversationID == conversation.ID` precede tanto o mapeamento custom quanto o log `ai_attachment_not_forwarded_non_custom` (mesmo recorte do T37/`prepareInputMessages` do monólito); mensagem não vinculada é ignorada por completo — sem encaminhamento, nota ou log.
- **Nota de degradação por anexo:** cada anexo fora do escopo acrescenta `"\n[Anexo não enviado ao modelo: origem ou chave de mídia fora do escopo.]"` (texto idêntico ao monólito); dois anexos fora do escopo geram duas notas. A nota não inclui URL, filename nem bytes.
- **`MessageID` incondicional:** preenchido em todo `CompletionRequest` de `processAIMessage` (custom e não-custom), via helper `messageID(message)`; o campo tem `json:"-"` (F0), então o payload texto-only permanece byte a byte igual.
- **Anexos todos degradados:** `atts` é slice vazio (`make(..., 0, n)`), atribuído à mensagem; `attachments,omitempty` omite slice vazio no JSON, mantendo o payload texto-only idêntico.

---

## Phase 1: Teste do caminho legado

> **Execution:** non-blocking — level 1 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as it becomes available.

### Task 1: Teste do caminho legado `BotServiceImpl.processAIMessage` com anexos

**Depends on:** []

**Files:**
- Create: `internal/application/service/bot_multimodal_test.go`

**Verify:** `go test ./internal/application/service/... -run TestProcessAIMessage_Multimodal -v` — Expected: FAIL [build failed] — `svc.SetMediaSigner undefined` (baseline vermelho; Task 2 fecha imediatamente).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `service.MediaAttachment`, `Message`, `CompletionRequest` (F0, `internal/application/service/ai_provider.go`); `entity.Message`/`entity.MessageAttachment`; `storage.NewMediaSigner` (`internal/infrastructure/storage/mediasign.go`); helpers `newTestBotService`, `mockAIProvider`, `NewMockBotRepository` de `internal/application/service/bot_test.go`; `NewAIProviderFactory`, `SetCustomProviderBuilder` de `internal/application/service/ai_provider.go`.
- Produces: testes `TestProcessAIMessage_Multimodal_LegacyCustomGetsSignedAttachments`, `TestProcessAIMessage_Multimodal_LegacyGuardAndNonCustom`, `TestProcessAIMessage_Multimodal_LegacyOutOfScopeDegrades` e helper `legacyCustomBot() *entity.Bot` no pacote `service`.

- [ ] **Step 1: Write the test file**

Criar `internal/application/service/bot_multimodal_test.go`:

```go
package service

import (
	"context"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func legacyCustomBot() *entity.Bot {
	bot := entity.NewBot("tenant-1", "Custom", entity.BotTypeAI, entity.AIProviderCustom, "m")
	bot.ID = "bot-1"
	bot.Config.CustomBaseURL = "https://ai.example/v1"
	return bot
}

func TestProcessAIMessage_Multimodal_LegacyCustomGetsSignedAttachments(t *testing.T) {
	ctx := context.Background()
	botRepo := NewMockBotRepository()
	factory := NewAIProviderFactory()
	mock := &mockAIProvider{name: entity.AIProviderCustom, available: true}
	SetCustomProviderBuilder(func(*entity.Bot) AIProvider { return mock })
	t.Cleanup(func() { SetCustomProviderBuilder(nil) })
	svc := newTestBotService(botRepo, nil, factory)
	svc.SetMediaSigner(storage.NewMediaSigner("secret", "https://api.test", time.Hour), "https://api.test")
	require.NoError(t, svc.contextService.AddUserMessage(ctx, "conv-1", "hi", "msg-1"))
	message := &entity.Message{
		ID: "msg-1", ConversationID: "conv-1", Content: "hi",
		Attachments: []*entity.MessageAttachment{{
			ID: "att-1", Type: "image", MimeType: "image/png",
			Filename: "bad\r\nname.png",
			URL:      "https://api.test/api/v1/media/attachments/tenant-1/a.png", SizeBytes: 10,
		}},
	}
	_, err := svc.processAIMessage(ctx, message, &entity.Conversation{ID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1"}, legacyCustomBot(), &entity.ConversationContext{})
	require.NoError(t, err)
	require.NotNil(t, mock.lastReq)
	assert.Equal(t, "msg-1", mock.lastReq.MessageID)
	last := mock.lastReq.Messages[len(mock.lastReq.Messages)-1]
	require.Len(t, last.Attachments, 1)
	att := last.Attachments[0]
	assert.Equal(t, "att-1", att.ID)
	assert.Equal(t, "image", att.Type)
	assert.Equal(t, "image/png", att.MimeType)
	assert.Equal(t, "bad__name.png", att.Filename)
	assert.Equal(t, int64(10), att.SizeBytes)
	assert.Contains(t, att.URL, "exp=")
	assert.Contains(t, att.URL, "sig=")
}

func TestProcessAIMessage_Multimodal_LegacyGuardAndNonCustom(t *testing.T) {
	ctx := context.Background()
	botRepo := NewMockBotRepository()
	factory := NewAIProviderFactory()
	mock := &mockAIProvider{name: entity.AIProviderOpenAI, available: true}
	factory.Register(mock)
	svc := newTestBotService(botRepo, nil, factory)
	require.NoError(t, svc.contextService.AddUserMessage(ctx, "conv-1", "hi", "msg-1"))
	bot := entity.NewBot("tenant-1", "OpenAI", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	message := &entity.Message{
		ID: "msg-1", ConversationID: "conv-1", Content: "hi",
		Attachments: []*entity.MessageAttachment{{ID: "att-1", Type: "image", MimeType: "image/png", Filename: "a.png", URL: "https://api.test/a.png"}},
	}
	_, err := svc.processAIMessage(ctx, message, &entity.Conversation{ID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1"}, bot, &entity.ConversationContext{})
	require.NoError(t, err)
	require.NotNil(t, mock.lastReq)
	assert.Equal(t, "msg-1", mock.lastReq.MessageID)
	for _, m := range mock.lastReq.Messages {
		assert.Empty(t, m.Attachments)
	}

	customMock := &mockAIProvider{name: entity.AIProviderCustom, available: true}
	SetCustomProviderBuilder(func(*entity.Bot) AIProvider { return customMock })
	t.Cleanup(func() { SetCustomProviderBuilder(nil) })
	_, err = svc.processAIMessage(ctx, message, &entity.Conversation{ID: "other-conv"}, legacyCustomBot(), &entity.ConversationContext{})
	require.NoError(t, err)
	require.NotNil(t, customMock.lastReq)
	assert.Equal(t, "msg-1", customMock.lastReq.MessageID)
	for _, m := range customMock.lastReq.Messages {
		assert.Empty(t, m.Attachments)
	}
	last := customMock.lastReq.Messages[len(customMock.lastReq.Messages)-1]
	assert.Equal(t, "hi", last.Content)
}

func TestProcessAIMessage_Multimodal_LegacyOutOfScopeDegrades(t *testing.T) {
	ctx := context.Background()
	botRepo := NewMockBotRepository()
	factory := NewAIProviderFactory()
	mock := &mockAIProvider{name: entity.AIProviderCustom, available: true}
	SetCustomProviderBuilder(func(*entity.Bot) AIProvider { return mock })
	t.Cleanup(func() { SetCustomProviderBuilder(nil) })
	svc := newTestBotService(botRepo, nil, factory)
	svc.SetMediaSigner(storage.NewMediaSigner("secret", "https://api.test", time.Hour), "https://api.test")
	require.NoError(t, svc.contextService.AddUserMessage(ctx, "conv-1", "hi", "msg-1"))
	message := &entity.Message{
		ID: "msg-1", ConversationID: "conv-1", Content: "hi",
		Attachments: []*entity.MessageAttachment{
			{ID: "att-1", Type: "image", MimeType: "image/png", Filename: "a.png", URL: "https://evil.example/a.png"},
			{ID: "att-2", Type: "image", MimeType: "image/png", Filename: "b.png", URL: "https://api.test/api/v1/media/attachments/tenant-2/b.png"},
		},
	}
	_, err := svc.processAIMessage(ctx, message, &entity.Conversation{ID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1"}, legacyCustomBot(), &entity.ConversationContext{})
	require.NoError(t, err)
	require.NotNil(t, mock.lastReq)
	last := mock.lastReq.Messages[len(mock.lastReq.Messages)-1]
	assert.Empty(t, last.Attachments)
	assert.Contains(t, last.Content, "hi\n[Anexo não enviado ao modelo: origem ou chave de mídia fora do escopo.]")
	assert.NotContains(t, last.Content, "evil.example")
	assert.NotContains(t, last.Content, "tenant-2")
	assert.NotContains(t, last.Content, "sig=")
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/service/... -run TestProcessAIMessage_Multimodal -v`
Expected: FAIL [build failed] — `svc.SetMediaSigner undefined`.

---

## Phase 2: Implementação do mapeamento multimodal

> **Execution:** non-blocking — level 2 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 2: Mapeamento multimodal e `SetMediaSigner` em `BotServiceImpl`

**Depends on:** [1]

**Files:**
- Modify: `internal/application/service/bot.go` — imports (linhas 3–17); campos de `BotServiceImpl` (linhas 76–84) e `SetMediaSigner` junto de `SetVREService` (linhas 105–108); `processAIMessage` (linhas 537–569) e helper `messageID` logo após `processAIMessage` (linha 623).

**Verify:** `go test ./internal/application/service/...` — Expected: PASS (inclui os três `TestProcessAIMessage_Multimodal_*` da Task 1 e a suíte existente do pacote).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 1 (testes `TestProcessAIMessage_Multimodal_*`); `message.Attachments` (`[]*entity.MessageAttachment`), `entity.Channel.Type`/`TenantID` e `repository.ChannelRepository.FindByID`; `media.ScopedInputURL(raw, base, tenant, channelType, channelID) (string, bool)` (`internal/media/urls.go`); `media.SafeFilename(name) string` (`internal/media/filename.go`); `(*storage.MediaSigner).SignURL(raw string) string` nil-safe (`internal/infrastructure/storage/mediasign.go`); `CompletionRequest.MessageID` e `Message.Attachments` (`service.MediaAttachment`, `internal/application/service/ai_provider.go`).
- Produces: `func (s *BotServiceImpl) SetMediaSigner(signer *storage.MediaSigner, mediaBase string)`; campos `mediaSigner *storage.MediaSigner` e `mediaBase string` em `BotServiceImpl`; `processAIMessage` envia `Messages: requestMessages` (cópia com anexos assinados na última mensagem `user` quando custom+vinculada+no escopo; nota de degradação quando fora do escopo), loga `ai_attachment_not_forwarded_non_custom` para não-custom vinculado, e preenche `MessageID` via `messageID(message)`.

- [ ] **Step 1: Run the red baseline**

Run: `go test ./internal/application/service/... -run TestProcessAIMessage_Multimodal -v`
Expected: FAIL [build failed] — `svc.SetMediaSigner undefined` (baseline registrado na Task 1; nenhuma edição ainda).

- [ ] **Step 2: Write the minimal implementation in `internal/application/service/bot.go`**

Em `internal/application/service/bot.go`, adicionar os imports `storage` e `media` ao bloco existente:

```go
import (
	"context"
	stderrors "errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/pkg/errors"
	"github.com/msgfy/linktor/pkg/logger"
	"go.uber.org/zap"
)
```

No struct `BotServiceImpl`, adicionar os campos de mídia:

```go
type BotServiceImpl struct {
	botRepo        repository.BotRepository
	channelRepo    repository.ChannelRepository
	contextRepo    repository.ConversationContextRepository
	contextService *ConversationContextService
	aiFactory      *AIProviderFactory
	flowEngine     *FlowEngineService
	vreService     *VREService // VRE for visual responses
	mediaSigner    *storage.MediaSigner
	mediaBase      string
}
```

Ao lado de `SetVREService`, adicionar o setter:

```go
// SetMediaSigner installs the optional media URL signer used for legacy
// processAIMessage input attachments (nil-safe). Must be called before the
// first ProcessMessage on a custom bot.
func (s *BotServiceImpl) SetMediaSigner(signer *storage.MediaSigner, mediaBase string) {
	s.mediaSigner = signer
	s.mediaBase = mediaBase
}
```

Em `processAIMessage`, logo após `tools := bot.GetTools()` e antes de `provider.Complete`, inserir o mapeamento:

```go
	// Map the current message's attachments onto the last user message only
	// for custom bots linked to this conversation; non-custom providers get
	// a structured warning and keep the text-only payload.
	requestMessages := append([]Message(nil), messages...)
	if message != nil && message.ConversationID == conversation.ID && len(message.Attachments) > 0 {
		if bot.Provider != entity.AIProviderCustom {
			logger.Warn("ai_attachment_not_forwarded_non_custom",
				zap.String("provider", string(bot.Provider)),
				zap.String("message_id", message.ID),
				zap.String("conversation_id", conversation.ID),
				zap.Int("attachments", len(message.Attachments)))
		} else if len(requestMessages) > 0 && requestMessages[len(requestMessages)-1].Role == "user" {
			channelType := ""
			if s.channelRepo != nil {
				if ch, err := s.channelRepo.FindByID(ctx, conversation.ChannelID); err == nil && ch != nil && ch.TenantID == conversation.TenantID {
					channelType = string(ch.Type)
				}
			}
			atts := make([]MediaAttachment, 0, len(message.Attachments))
			for _, att := range message.Attachments {
				if att == nil {
					continue
				}
				durable, allowed := media.ScopedInputURL(att.URL, s.mediaBase, conversation.TenantID, channelType, conversation.ChannelID)
				if !allowed {
					requestMessages[len(requestMessages)-1].Content += "\n[Anexo não enviado ao modelo: origem ou chave de mídia fora do escopo.]"
					logger.Warn("ai_attachment_degraded",
						zap.String("reason", "media_out_of_scope"),
						zap.String("message_id", message.ID),
						zap.String("conversation_id", conversation.ID),
						zap.String("attachment_id", att.ID))
					continue
				}
				atts = append(atts, MediaAttachment{
					ID:        att.ID,
					Type:      att.Type,
					MimeType:  att.MimeType,
					Filename:  media.SafeFilename(att.Filename),
					URL:       s.mediaSigner.SignURL(durable),
					SizeBytes: att.SizeBytes,
				})
			}
			requestMessages[len(requestMessages)-1].Attachments = atts
		}
	}
```

Na chamada `provider.Complete`, trocar `Messages: messages` por `Messages: requestMessages` e adicionar `MessageID: messageID(message)`:

```go
	completion, err := provider.Complete(ctx, &CompletionRequest{
		Messages:       requestMessages,
		Model:          bot.Model,
		MaxTokens:      bot.Config.MaxTokens,
		Temperature:    bot.Config.Temperature,
		Tools:          tools,
		ToolChoice:     bot.Config.ToolChoice,
		ConversationID: conversation.ID,
		MessageID:      messageID(message),
	})
```

Logo após o fechamento de `processAIMessage` e antes de `handleToolCalls`, adicionar o helper:

```go
// messageID returns the current message id for adapter log correlation.
func messageID(message *entity.Message) string {
	if message == nil {
		return ""
	}
	return message.ID
}
```

- [ ] **Step 3: Run the tests and watch them pass**

Run: `go test ./internal/application/service/...`
Expected: PASS (`ok github.com/msgfy/linktor/internal/application/service`), incluindo os três testes da Task 1 e a suíte existente.
