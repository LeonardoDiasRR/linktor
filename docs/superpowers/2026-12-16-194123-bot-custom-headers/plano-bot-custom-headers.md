# Bot Custom Headers Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Permitir configurar por bot um mapa de headers HTTP adicionais (`custom_headers`) enviados ao endpoint do provider custom (ex.: `x-opencode-session` no gateway opencode.ai), com validação por denylist/formato/limites, descoberta simétrica com `api_key` e corpo de erro upstream truncado e redigido em `postCustom`.

**Architecture:** Um campo novo `BotConfig.CustomHeaders map[string]string` (JSONB `bots.config`, sem migration) atravessa create/update/config validado por `service.ValidateCustomHeadersInput`. Em runtime, `buildCustomAIProvider` repassa o mapa a `openai.ProviderConfig` → `ClientConfig` → `Client.setHeaders`, que aplica os headers custom antes dos fixos (que vencem colisão). A descoberta `POST /ai/custom-models` envia `custom_headers` explícito validado e só reusa os headers salvos via `bot_id` na mesma condição do token salvo (mesmo destino normalizado e sem `tokenless`). Em `postCustom`, o ramo de status != 200 lê o corpo com limite, redige `apiKey` e trunca a mensagem.

**Tech Stack:** Go 1.26 + Gin; `pkg/errors` (`AppError` → HTTP status); `internal/egress` (`NormalizeBaseURL`, `NormalizeAPIKey`, `NewHTTPClient`, `BuildEndpoint`, `ReadLimited`); testes com `testing` + `testify` (onde o arquivo já usa) + `httptest`.

## Global Constraints

- Backend somente: sem mudança em `web/admin`, sem migração/coluna nova; `custom_headers` vive no JSONB `bots.config` existente.
- `custom_headers` é `map[string]string` com tag `json:"custom_headers,omitempty"`; persistido e devolvido em texto simples (sem criptografia nem redação); `entity.Bot.MarshalJSON` não redige `custom_headers`.
- Validação no save e na descoberta explícita (`service.ValidateCustomHeadersInput`, `errors.ErrCodeBadRequest`): mapa nil/vazio válido; máximo `10` entradas; nome denylist case-insensitive `Authorization` e `Content-Type`, token HTTP RFC 7230 (`tchar`: alfanuméricos e ``!#$%&'*+-.^_`|~``), não vazio, ≤ 64 caracteres; valor sem bytes de controle `0x00–0x1F` e `0x7F` (bloqueia CRLF/header injection), ≤ 4096 caracteres (runas), valor vazio permitido. Mensagens em inglês no estilo `custom_headers must ...`.
- Create valida e grava; Update (`UpdateForTenant`/`Update`) com `CustomHeaders == nil` (ausente/`null`) preserva os salvos, map não nil substitui (`{}` limpa), valida quando não nil antes de aplicar; UpdateConfig (`PUT /bots/:id/config`) herda o mapa do bot carregado no handler (`config := bot.Config`) e valida no service; `req.CustomHeaders != nil` substitui.
- Runtime: `buildCustomAIProvider` passa `CustomHeaders: bot.Config.CustomHeaders`; `openai.ProviderConfig`/`openai.ClientConfig` ganham `CustomHeaders map[string]string`; `setHeaders` aplica os custom primeiro e depois os fixos (`Content-Type`, `Authorization`, `OpenAI-Organization`), que vencem colisão; endpoint custom tokenless nunca envia `Authorization`. Providers `openai`, `anthropic` e `ollama` e bots sem `custom_headers` mantêm o comportamento atual.
- Descoberta: `CustomModelsRequest.CustomHeaders map[string]string json:"custom_headers"`; explícito não nil tem precedência e é validado com `ValidateCustomHeadersInput` (400 se inválido); sem explícito, no ramo `bot_id` que reusa credencial salva (mesmo destino normalizado e sem `tokenless`) usa `bot.Config.CustomHeaders`; senão nenhum header. `fetchCustomModels` ganha `headers map[string]string` e os aplica na request `GET /models` antes do `Authorization`, mantendo egress policy, timeout de 10s e filtro de reflexão.
- Erro upstream em `postCustom` (status != 200): ler corpo com limite `maxCustomErrorBodyBytes = 4096` (best-effort, erro de leitura não mascara o status), redigir `c.apiKey` (normalizado no `NewClient`) para `[redacted]` e truncar para `maxCustomErrorBodyRunes = 512` runas; devolver `fmt.Errorf("API error (%d): %s", resp.StatusCode, corpo)`. Caminho 200 não muda.
- Escopo fora: admin UI, criptografia/redação de headers, allowlist fixa de nomes, geração automática de UUID por request, outros dialetos de provider, headers em providers globais.
- Cada task escreve **exatamente um arquivo**; só o controller commita (apenas o arquivo da task, após o implementador reportar).
- Estilo existente: erros via `pkg/errors` (`errors.New`/`errors.Wrap` + códigos), respostas via helpers `RespondSuccess`/`RespondError`/`RespondValidationError`, comentários no idioma/estilo dos arquivos vizinhos.
- Checks que compilam/testam rodam no snapshot estável abaixo (evita interferência entre tasks em edição no mesmo worktree).
- Commits: controller commita somente o arquivo de `Files:` da task, após o implementador reportar; o implementador deixa as mudanças não commitadas.

## Setup (controller — executar uma vez antes de despachar a Fase 1)

- [ ] Confirmar baseline verde nos pacotes afetados.

Run (raiz do repo): `go test ./internal/domain/entity/ ./internal/application/service/ ./internal/adapters/ai/openai/ ./internal/api/handlers/ ./cmd/server/`
Expected: PASS em todos os 5 pacotes.

### Snapshot estável por verificação (PowerShell, a partir da raiz)

Para cada check multifile, selecione o caminho único de `Files:` (sem o intervalo de linhas) em `$file`. Rode este bloco após terminar de editar esse arquivo; para a baseline de arquivo novo, omita a cópia se o arquivo ainda não existir. `HEAD` é capturado uma vez e contém todos os pré-requisitos aprovados da task; nenhum outro arquivo em edição é copiado. No snapshot, rode o comando `Verify` da task. Não edite nem commite no snapshot.

```powershell
$root = (Get-Location).Path
$base = git rev-parse HEAD
if ($LASTEXITCODE -ne 0) { throw 'Não foi possível capturar HEAD' }
$snapshot = Join-Path ([IO.Path]::GetTempPath()) ("linktor-verify-" + [guid]::NewGuid())
git worktree add --detach $snapshot $base
if ($LASTEXITCODE -ne 0) { throw 'Não foi possível criar o snapshot' }
try {
    if (Test-Path -LiteralPath (Join-Path $root $file) -PathType Leaf) {
        $target = Join-Path $snapshot $file
        [IO.Directory]::CreateDirectory((Split-Path $target)) | Out-Null
        Copy-Item -LiteralPath (Join-Path $root $file) -Destination $target -ErrorAction Stop
    }
    Set-Location -LiteralPath $snapshot
} catch {
    git worktree remove --force $snapshot
    throw
}
```

Depois do check, registre `$LASTEXITCODE` antes de limpar. Retorne com `Set-Location -LiteralPath $root` e remova apenas esse snapshot com `git worktree remove --force $snapshot`. Uma saída não zero do check é falha mesmo se a limpeza passar.

## File Structure

| Arquivo | Responsabilidade | Task |
|---|---|---|
| `internal/domain/entity/bot.go` | campo `BotConfig.CustomHeaders` (json `custom_headers,omitempty`) | 1 |
| `internal/adapters/ai/openai/client.go` | `ClientConfig.CustomHeaders`, `Client.customHeaders`, `NewClient`, `setHeaders` com fixos vencendo | 2 |
| `internal/adapters/ai/openai/custom_provider_test.go` | atualiza expectativa do erro upstream (red) | 3 |
| `internal/application/service/bot.go` | `ValidateCustomHeadersInput` + constantes, campos nos inputs, Create/Update/UpdateConfig | 4 |
| `internal/domain/entity/bot_test.go` | round-trip JSON de `custom_headers` (sem redação, omitido vazio) | 5 |
| `internal/adapters/ai/openai/provider.go` | `ProviderConfig.CustomHeaders` repassado a `ClientConfig` | 6 |
| `internal/adapters/ai/openai/client.go` | corpo de erro de `postCustom` truncado/redigido (`customErrorBody`) | 7 |
| `internal/application/service/bot_test.go` | tabela de validação + Create/Update/UpdateConfig com headers | 8 |
| `internal/adapters/ai/openai/custom_provider_test.go` | testes de headers custom (chat/embeddings/colisão/tokenless/sem headers) e corpo de erro truncado | 9 |
| `cmd/server/main.go` | `buildCustomAIProvider` repassa `CustomHeaders` | 10 |
| `internal/api/handlers/bot.go` | requests/handlers, `CustomModels` com headers (resolução/validação), `fetchCustomModels` com `headers` | 11 |
| `internal/api/handlers/bot_custom_config_test.go` | create/update/config de headers via API (preserva/substitui/limpa/rejeita) | 12 |
| `internal/api/handlers/bot_custom_models_test.go` | descoberta com headers explícitos, validação, `bot_id` same destination/tokenless e precedência de `Authorization` | 13 |
| `cmd/server/custom_provider_test.go` | `buildCustomAIProvider` repassa `CustomHeaders` até o HTTP real | 14 |

---

## Phase 1: Modelo, client headers e teste red do erro upstream

> **Execution:** non-blocking — level 1 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 3 tasks, one subagent each, dispatched as they become available.

### Task 1: Entity — campo `CustomHeaders` em `BotConfig`

**Depends on:** []

**Files:**
- Modify: `internal/domain/entity/bot.go`

**Verify:** `go build ./internal/domain/entity/` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: nada.
- Produces: `entity.BotConfig.CustomHeaders map[string]string` com tag `json:"custom_headers,omitempty"`. Tasks 4, 5, 10, 11 e 12/13 (via 11) dependem deste nome.

- [ ] **Step 1: Baseline**

Run: `go build ./internal/domain/entity/`
Expected: PASS (sem saída).

- [ ] **Step 2: Adicionar o campo**

Em `BotConfig`, logo após `CustomAPIKey` (antes do comentário de `ClearCustomAPIKey`), inserir:

```go
	// CustomHeaders are extra HTTP headers sent on custom-provider requests
	// (e.g. x-opencode-session). Stored and returned in clear text by design;
	// they only take effect at runtime when provider is "custom".
	CustomHeaders map[string]string `json:"custom_headers,omitempty"`
```

O bloco resultante fica:

```go
	CustomBaseURL string `json:"custom_base_url,omitempty"`
	CustomAPIKey  string `json:"custom_api_key,omitempty"`
	// CustomHeaders are extra HTTP headers sent on custom-provider requests
	// (e.g. x-opencode-session). Stored and returned in clear text by design;
	// they only take effect at runtime when provider is "custom".
	CustomHeaders map[string]string `json:"custom_headers,omitempty"`
	// ClearCustomAPIKey is a write-only instruction for BotRepository.Update:
```

`Bot.MarshalJSON` não muda (`custom_headers` não é redigido).

- [ ] **Step 3: Verificar**

Run: `go build ./internal/domain/entity/`
Expected: PASS.

---

### Task 2: OpenAI client — receber e aplicar headers custom com fixos vencendo

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/openai/client.go`

**Verify:** `go build ./internal/adapters/ai/openai/` e `go test ./internal/adapters/ai/openai/ -run 'TestNewClient|TestClient_CreateChatCompletion|TestProvider_Complete_CustomEndpointWithAndWithoutToken' -v` — PASS (comportamento atual preservado quando `CustomHeaders` é vazio).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `http.Request` (stdlib).
- Produces: `ClientConfig.CustomHeaders map[string]string`, campo `Client.customHeaders map[string]string`, `NewClient` armazena `config.CustomHeaders`, `setHeaders` aplica custom primeiro e depois fixos (`Content-Type`, `Authorization`, `OpenAI-Organization`), com `Authorization` removido em endpoint custom tokenless. Tasks 6, 7 e 9 dependem destes nomes/comportamento.

- [ ] **Step 1: Baseline**

Run: `go test ./internal/adapters/ai/openai/ -run 'TestNewClient|TestClient_CreateChatCompletion|TestProvider_Complete_CustomEndpointWithAndWithoutToken' -v`
Expected: PASS.

- [ ] **Step 2: Campo na struct `Client`**

Adicionar `customHeaders map[string]string` logo após `customEndpoint bool`:

```go
	customEndpoint bool
	customHeaders  map[string]string
	mu             sync.RWMutex
```

- [ ] **Step 3: Campo em `ClientConfig` e armazenamento em `NewClient`**

Em `ClientConfig`, após `AllowLocalEndpoints bool`, adicionar:

```go
	CustomHeaders       map[string]string
```

No literal de retorno de `NewClient`, adicionar após `customEndpoint: config.CustomEndpoint,`:

```go
		customHeaders:  config.CustomHeaders,
```

- [ ] **Step 4: `setHeaders` com precedência dos fixos**

Substituir a função:

```go
// setHeaders sets the required headers for API requests
func (c *Client) setHeaders(req *http.Request) {
	req.Header.Set("Content-Type", "application/json")
	if !c.customEndpoint || c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	if c.orgID != "" {
		req.Header.Set("OpenAI-Organization", c.orgID)
	}
}
```

por:

```go
// setHeaders sets the required headers for API requests. Custom headers (only
// populated for custom endpoints) go first so the fixed client headers always
// win a collision.
func (c *Client) setHeaders(req *http.Request) {
	for name, value := range c.customHeaders {
		req.Header.Set(name, value)
	}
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
```

- [ ] **Step 5: Verificar**

Run: `go build ./internal/adapters/ai/openai/`
Expected: PASS.

Run: `go test ./internal/adapters/ai/openai/ -run 'TestNewClient|TestClient_CreateChatCompletion|TestProvider_Complete_CustomEndpointWithAndWithoutToken' -v`
Expected: PASS.

---

### Task 3: Teste red — erro upstream de `postCustom` passa a expor o corpo redigido

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/openai/custom_provider_test.go`

**Verify:** `go test ./internal/adapters/ai/openai/ -run TestProvider_Complete_UpstreamErrorNeverReflectsToken -v` — Expected: FAIL com a mensagem atual `OpenAI completion failed: API error (401)` (sem o corpo). Este teste red é o entregável da task; a Task 7 o torna verde.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: comportamento atual de `postCustom` (`API error (<status>)`).
- Produces: expectativa do teste alinhada à spec do extra (corpo com mensagem do gateway e credencial redigida). Task 7 depende desta expectativa.

- [ ] **Step 1: Editar a expectativa**

Em `TestProvider_Complete_UpstreamErrorNeverReflectsToken`, substituir:

```go
	// Exact text: the custom adapter must not surface the upstream body, only the status.
	require.EqualError(t, err, "OpenAI completion failed: API error (401)")
	assert.NotContains(t, err.Error(), secret)
```

por:

```go
	// The gateway cause is surfaced in the error, with the credential redacted.
	require.EqualError(t, err, `OpenAI completion failed: API error (401): {"error":{"message":"Incorrect API key provided: [redacted]"}}`)
	assert.NotContains(t, err.Error(), secret)
```

- [ ] **Step 2: Verificar (vermelho esperado)**

Run: `go test ./internal/adapters/ai/openai/ -run TestProvider_Complete_UpstreamErrorNeverReflectsToken -v`
Expected: FAIL — actual `OpenAI completion failed: API error (401)` sem `: {“error”...}`.

---

## Phase 2: Service, provider, erro de `postCustom` e teste de entity

> **Execution:** non-blocking — level 2 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 4 tasks, one subagent each, dispatched as they become available.

### Task 4: Service — `ValidateCustomHeadersInput`, inputs e create/update/config

**Depends on:** [1] — consome `entity.BotConfig.CustomHeaders`.

**Files:**
- Modify: `internal/application/service/bot.go`

**Verify:** `go build ./internal/application/service/` e `go test ./internal/application/service/ -run 'TestBotService_(Create_CustomValidationAndNormalization|Update_CustomTokenBinding|UpdateConfig_CustomValidationAndModel)' -v` — PASS (comportamento atual preservado para bots sem headers).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `entity.BotConfig.CustomHeaders` (Task 1), `errors.New(errors.ErrCodeBadRequest, ...)`, `strings`, `utf8` (já importados).
- Produces: constantes `maxCustomHeadersCount = 10`, `maxCustomHeaderNameLength = 64`, `maxCustomHeaderValueLength = 4096`; `ValidateCustomHeadersInput(headers map[string]string) error`; `CreateBotInput.CustomHeaders map[string]string`; `UpdateBotInput.CustomHeaders map[string]string` (nil preserva, não nil substitui); Create/Update/UpdateConfig validam e aplicam. Tasks 8 e 11 dependem destes nomes.

- [ ] **Step 1: Baseline**

Run: `go test ./internal/application/service/ -run 'TestBotService_(Create_CustomValidationAndNormalization|Update_CustomTokenBinding|UpdateConfig_CustomValidationAndModel)' -v`
Expected: PASS.

- [ ] **Step 2: Inputs e create/update/config**

Em `CreateBotInput`, após `CustomAPIKey  string // optional bearer token`, adicionar:

```go
	CustomHeaders map[string]string // extra HTTP headers sent on custom requests
```

Em `UpdateBotInput`, após o campo `CustomAPIKey *string`, adicionar:

```go
	// CustomHeaders: nil preserves the stored headers; a non-nil map
	// (including an empty one) replaces them.
	CustomHeaders map[string]string
```

Em `Create`, após a validação de `ValidateCustomAPIKeyInput(input.CustomAPIKey)`, adicionar:

```go
	if err := ValidateCustomHeadersInput(input.CustomHeaders); err != nil {
		return nil, err
	}
```

Em `Create`, após `bot.Config.CustomAPIKey = input.CustomAPIKey`, adicionar:

```go
	bot.Config.CustomHeaders = input.CustomHeaders
```

Em `Update`, após o bloco `newKey := ""` / `if input.CustomAPIKey != nil { ... }`, adicionar:

```go
	if input.CustomHeaders != nil {
		if err := ValidateCustomHeadersInput(input.CustomHeaders); err != nil {
			return nil, err
		}
		bot.Config.CustomHeaders = input.CustomHeaders
	}
```

Em `UpdateConfig`, logo após o bloco de `ValidateCustomAPIKeyInput(config.CustomAPIKey)`, adicionar:

```go
	if err := ValidateCustomHeadersInput(config.CustomHeaders); err != nil {
		return err
	}
```

- [ ] **Step 3: Constantes e validação**

Imediatamente após `ValidateCustomAPIKeyInput` (antes de `normalizedBaseURLOrEmpty`), inserir:

```go
// Custom header limits for the custom provider. Names follow RFC 7230 token
// syntax (no spaces or control characters); values reject control bytes to
// block header/CRLF injection.
const (
	maxCustomHeadersCount      = 10
	maxCustomHeaderNameLength  = 64
	maxCustomHeaderValueLength = 4096
)

// ValidateCustomHeadersInput validates additional HTTP headers for the custom
// provider. A nil or empty map is valid and means no extra headers. Headers the
// client always controls (Authorization, Content-Type) are rejected, names
// must be HTTP tokens of at most maxCustomHeaderNameLength characters and
// values must be free of control bytes and at most maxCustomHeaderValueLength
// characters (empty values are allowed).
func ValidateCustomHeadersInput(headers map[string]string) error {
	if len(headers) > maxCustomHeadersCount {
		return errors.New(errors.ErrCodeBadRequest, "custom_headers must contain at most 10 headers")
	}
	for name, value := range headers {
		if strings.EqualFold(name, "Authorization") || strings.EqualFold(name, "Content-Type") {
			return errors.New(errors.ErrCodeBadRequest, "custom_headers must not set Authorization or Content-Type")
		}
		if name == "" || len(name) > maxCustomHeaderNameLength {
			return errors.New(errors.ErrCodeBadRequest, "custom_headers header name must be a valid HTTP token of at most 64 characters")
		}
		for i := 0; i < len(name); i++ {
			if !isHTTPTokenChar(name[i]) {
				return errors.New(errors.ErrCodeBadRequest, "custom_headers header name must be a valid HTTP token")
			}
		}
		for i := 0; i < len(value); i++ {
			if value[i] <= 0x1f || value[i] == 0x7f {
				return errors.New(errors.ErrCodeBadRequest, "custom_headers header value must not contain control characters")
			}
		}
		if utf8.RuneCountInString(value) > maxCustomHeaderValueLength {
			return errors.New(errors.ErrCodeBadRequest, "custom_headers header value must be at most 4096 characters")
		}
	}
	return nil
}

// isHTTPTokenChar reports whether b is a valid RFC 7230 tchar.
func isHTTPTokenChar(b byte) bool {
	if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') {
		return true
	}
	return strings.IndexByte("!#$%&'*+-.^_`|~", b) >= 0
}
```

- [ ] **Step 4: Verificar**

Run: `go build ./internal/application/service/`
Expected: PASS.

Run: `go test ./internal/application/service/ -run 'TestBotService_(Create_CustomValidationAndNormalization|Update_CustomTokenBinding|UpdateConfig_CustomValidationAndModel)' -v`
Expected: PASS.

---

### Task 5: Entity test — round-trip JSON de `custom_headers`

**Depends on:** [1] — consome `BotConfig.CustomHeaders`.

**Files:**
- Modify: `internal/domain/entity/bot_test.go`

**Verify:** `go test ./internal/domain/entity/ -run TestBot_ -v` — PASS (4 testes existentes + o novo).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `entity.BotConfig.CustomHeaders` (Task 1), `Bot.MarshalJSON` (existente).
- Produces: nenhum (arquivo de teste).

- [ ] **Step 1: Escrever o teste**

Adicionar ao final de `internal/domain/entity/bot_test.go`:

```go
func TestBot_ConfigCustomHeadersJSONRoundTrip(t *testing.T) {
	bot := NewBot("tenant1", "Bot", BotTypeAI, AIProviderCustom, "modelo-1")
	bot.Config.CustomHeaders = map[string]string{"x-opencode-session": "sess-1"}

	raw, err := json.Marshal(bot)
	require.NoError(t, err)
	// Values stay in clear text: headers are not redacted by design.
	assert.Contains(t, string(raw), `"custom_headers":{"x-opencode-session":"sess-1"}`)

	var got Bot
	require.NoError(t, json.Unmarshal(raw, &got))
	assert.Equal(t, map[string]string{"x-opencode-session": "sess-1"}, got.Config.CustomHeaders)

	// Non-custom bots may carry the field in JSON; it round-trips unchanged.
	nonCustom := NewBot("tenant1", "Bot", BotTypeAI, AIProviderOpenAI, "gpt-4")
	nonCustom.Config.CustomHeaders = map[string]string{"x-test": "v"}
	rawNonCustom, err := json.Marshal(nonCustom)
	require.NoError(t, err)
	var gotNonCustom Bot
	require.NoError(t, json.Unmarshal(rawNonCustom, &gotNonCustom))
	assert.Equal(t, map[string]string{"x-test": "v"}, gotNonCustom.Config.CustomHeaders)

	// Empty maps are omitted from the serialized config.
	empty := NewBot("tenant1", "Bot", BotTypeAI, AIProviderOpenAI, "gpt-4")
	emptyRaw, err := json.Marshal(empty)
	require.NoError(t, err)
	assert.NotContains(t, string(emptyRaw), "custom_headers")
}
```

- [ ] **Step 2: Verificar**

Run: `go test ./internal/domain/entity/ -run TestBot_ -v`
Expected: PASS — 4 testes existentes + `TestBot_ConfigCustomHeadersJSONRoundTrip`.

---

### Task 6: OpenAI provider — repassar `CustomHeaders` ao client

**Depends on:** [2] — consome `ClientConfig.CustomHeaders`.

**Files:**
- Modify: `internal/adapters/ai/openai/provider.go`

**Verify:** `go build ./internal/adapters/ai/openai/` e `go test ./internal/adapters/ai/openai/ -run TestProvider_Complete_CustomEndpointWithAndWithoutToken -v` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `ClientConfig.CustomHeaders` (Task 2).
- Produces: `ProviderConfig.CustomHeaders map[string]string`; `NewProvider` copia para `ClientConfig`. Tasks 9 e 10 dependem deste campo.

- [ ] **Step 1: Baseline**

Run: `go test ./internal/adapters/ai/openai/ -run TestProvider_Complete_CustomEndpointWithAndWithoutToken -v`
Expected: PASS.

- [ ] **Step 2: Adicionar o campo e repassar**

Em `ProviderConfig`, após `AllowLocalEndpoints bool`, adicionar:

```go
	CustomHeaders       map[string]string
```

No literal `clientConfig := &ClientConfig{ ... }` de `NewProvider`, adicionar após `AllowLocalEndpoints: config.AllowLocalEndpoints,`:

```go
		CustomHeaders:       config.CustomHeaders,
```

- [ ] **Step 3: Verificar**

Run: `go build ./internal/adapters/ai/openai/`
Expected: PASS.

Run: `go test ./internal/adapters/ai/openai/ -run TestProvider_Complete_CustomEndpointWithAndWithoutToken -v`
Expected: PASS.

---

### Task 7: OpenAI client — corpo de erro de `postCustom` truncado e redigido

**Depends on:** [2, 3] — serializada após a Task 2 no mesmo arquivo `client.go`; consome a expectativa red da Task 3.

**Files:**
- Modify: `internal/adapters/ai/openai/client.go`

**Verify:** `go test ./internal/adapters/ai/openai/ -run 'TestProvider_Complete_UpstreamErrorNeverReflectsToken|TestNewClient' -v` — PASS (o teste atualizado da Task 3 fica verde).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `c.apiKey` (normalizado no `NewClient`), `io`, `strings` (já importados), Task 3.
- Produces: constantes `maxCustomErrorBodyBytes = 4096` e `maxCustomErrorBodyRunes = 512`; método `(*Client).customErrorBody(r io.Reader) string`; `postCustom` retorna `API error (<status>): <corpo>`. Task 9 depende deste comportamento.

- [ ] **Step 1: Import e constantes**

Adicionar `"unicode/utf8"` ao bloco de imports (após `"time"`).

Após as constantes `defaultBaseURL`, `defaultTimeout`, `defaultMaxRetries`, adicionar:

```go
// maxCustomErrorBodyBytes caps how much of a custom endpoint error response is
// read; maxCustomErrorBodyRunes caps the message surfaced in the error.
const (
	maxCustomErrorBodyBytes = 4096
	maxCustomErrorBodyRunes = 512
)
```

- [ ] **Step 2: Aplicar no ramo de erro de `postCustom`**

Em `postCustom`, substituir:

```go
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("API error (%d)", resp.StatusCode)
	}
```

por:

```go
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("API error (%d): %s", resp.StatusCode, c.customErrorBody(resp.Body))
	}
```

- [ ] **Step 3: Adicionar o helper**

Logo após o final de `postCustom` (antes de `maxCustomScanDepth`), inserir:

```go
// customErrorBody reads the upstream error body best-effort (a read error
// never masks the status) and returns it with the credential redacted and the
// message truncated, so the gateway cause reaches logs and bot test errors
// without leaking the token.
func (c *Client) customErrorBody(r io.Reader) string {
	data, _ := io.ReadAll(io.LimitReader(r, maxCustomErrorBodyBytes))
	msg := string(data)
	if c.apiKey != "" {
		msg = strings.ReplaceAll(msg, c.apiKey, "[redacted]")
	}
	if utf8.RuneCountInString(msg) > maxCustomErrorBodyRunes {
		msg = string([]rune(msg)[:maxCustomErrorBodyRunes])
	}
	return msg
}
```

- [ ] **Step 4: Verificar**

Run: `go test ./internal/adapters/ai/openai/ -run 'TestProvider_Complete_UpstreamErrorNeverReflectsToken|TestNewClient' -v`
Expected: PASS.

---

## Phase 3: Testes de service e OpenAI, wiring do server e handlers

> **Execution:** non-blocking — level 3 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 4 tasks, one subagent each, dispatched as they become available.

### Task 8: Service test — validação e create/update/update-config de headers

**Depends on:** [4] — consome `ValidateCustomHeadersInput` e os campos/regras de Task 4.

**Files:**
- Modify: `internal/application/service/bot_test.go`

**Verify:** `go test ./internal/application/service/ -run 'TestValidateCustomHeadersInput|TestBotService_CustomHeaders' -v` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `ValidateCustomHeadersInput`, `maxCustomHeaderNameLength`, `maxCustomHeaderValueLength`, `CreateBotInput.CustomHeaders`, `UpdateBotInput.CustomHeaders` (Task 4), `MockBotRepository`/`newTestBotService` (existentes).
- Produces: nenhum (arquivo de teste).

- [ ] **Step 1: Adicionar os testes**

Adicionar ao final de `internal/application/service/bot_test.go`:

```go
func TestValidateCustomHeadersInput(t *testing.T) {
	valid := []struct {
		name    string
		headers map[string]string
	}{
		{name: "nil map", headers: nil},
		{name: "empty map", headers: map[string]string{}},
		{name: "session header", headers: map[string]string{"x-opencode-session": "550e8400-e29b-41d4-a716-446655440000"}},
		{name: "empty value", headers: map[string]string{"x-empty": ""}},
		{name: "ten headers", headers: map[string]string{"h1": "1", "h2": "2", "h3": "3", "h4": "4", "h5": "5", "h6": "6", "h7": "7", "h8": "8", "h9": "9", "h10": "10"}},
		{name: "name at max length", headers: map[string]string{strings.Repeat("a", maxCustomHeaderNameLength): "v"}},
		{name: "value at max length", headers: map[string]string{"x-big": strings.Repeat("v", maxCustomHeaderValueLength)}},
		{name: "value at max multibyte length", headers: map[string]string{"x-big": strings.Repeat("é", maxCustomHeaderValueLength)}},
	}
	for _, tc := range valid {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateCustomHeadersInput(tc.headers); err != nil {
				t.Fatalf("expected no error, got %v", err)
			}
		})
	}

	invalid := []struct {
		name    string
		headers map[string]string
	}{
		{name: "too many headers", headers: map[string]string{"h1": "1", "h2": "2", "h3": "3", "h4": "4", "h5": "5", "h6": "6", "h7": "7", "h8": "8", "h9": "9", "h10": "10", "h11": "11"}},
		{name: "denylist Authorization", headers: map[string]string{"Authorization": "Bearer x"}},
		{name: "denylist lowercase authorization", headers: map[string]string{"authorization": "Bearer x"}},
		{name: "denylist uppercase CONTENT-TYPE", headers: map[string]string{"CONTENT-TYPE": "text/plain"}},
		{name: "denylist mixed case Content-Type", headers: map[string]string{"cOnTeNt-TyPe": "text/plain"}},
		{name: "empty name", headers: map[string]string{"": "v"}},
		{name: "name with space", headers: map[string]string{"x bad": "v"}},
		{name: "name with colon", headers: map[string]string{"x:y": "v"}},
		{name: "name with control byte", headers: map[string]string{"x\x01y": "v"}},
		{name: "name over max length", headers: map[string]string{strings.Repeat("a", maxCustomHeaderNameLength+1): "v"}},
		{name: "value with CRLF", headers: map[string]string{"x-test": "a\r\nInjected: 1"}},
		{name: "value with NUL", headers: map[string]string{"x-test": "a\x00b"}},
		{name: "value with tab", headers: map[string]string{"x-test": "a\tb"}},
		{name: "value with DEL", headers: map[string]string{"x-test": "a\x7fb"}},
		{name: "value over max length", headers: map[string]string{"x-test": strings.Repeat("v", maxCustomHeaderValueLength+1)}},
		{name: "value over max multibyte length", headers: map[string]string{"x-test": strings.Repeat("é", maxCustomHeaderValueLength+1)}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateCustomHeadersInput(tc.headers)
			if !apperrors.IsValidation(err) {
				t.Fatalf("expected validation error, got %v", err)
			}
			if !strings.Contains(err.Error(), "custom_headers") {
				t.Fatalf("error message should mention custom_headers, got %q", err.Error())
			}
		})
	}
}

func TestBotService_CustomHeaders_CreateUpdateAndUpdateConfig(t *testing.T) {
	ctx := context.Background()

	t.Run("create stores headers", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, nil)
		bot, err := svc.Create(ctx, &CreateBotInput{
			TenantID: "tenant-1", Name: "Custom Bot", Type: entity.BotTypeAI,
			Provider: entity.AIProviderCustom, Model: "modelo-1",
			CustomBaseURL: "https://api.exemplo.com/v1",
			CustomHeaders: map[string]string{"x-opencode-session": "sess-1"},
		})
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if bot.Config.CustomHeaders["x-opencode-session"] != "sess-1" {
			t.Fatalf("headers not returned on create: %+v", bot.Config.CustomHeaders)
		}
		if botRepo.Bots[bot.ID].Config.CustomHeaders["x-opencode-session"] != "sess-1" {
			t.Fatalf("headers not persisted on create: %+v", botRepo.Bots[bot.ID].Config.CustomHeaders)
		}
	})

	t.Run("create rejects invalid headers", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, nil)
		if _, err := svc.Create(ctx, &CreateBotInput{
			TenantID: "tenant-1", Name: "Custom Bot", Type: entity.BotTypeAI,
			Provider: entity.AIProviderCustom, Model: "modelo-1",
			CustomBaseURL: "https://api.exemplo.com/v1",
			CustomHeaders: map[string]string{"Authorization": "Bearer x"},
		}); !apperrors.IsValidation(err) {
			t.Fatalf("expected validation error, got %v", err)
		}
		if len(botRepo.Bots) != 0 {
			t.Fatal("invalid headers must not persist the bot")
		}
	})

	newRepoWithBot := func() (*MockBotRepository, *BotServiceImpl) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, nil)
		bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
		bot.ID = "bot-1"
		bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
		bot.Config.CustomAPIKey = "sk-stored"
		bot.Config.CustomHeaders = map[string]string{"x-opencode-session": "sess-saved"}
		botRepo.Bots["bot-1"] = bot
		return botRepo, svc
	}

	t.Run("update nil preserves stored headers", func(t *testing.T) {
		botRepo, svc := newRepoWithBot()
		newName := "Renamed"
		if _, err := svc.Update(ctx, "bot-1", &UpdateBotInput{Name: &newName}); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if botRepo.Bots["bot-1"].Config.CustomHeaders["x-opencode-session"] != "sess-saved" {
			t.Fatalf("nil headers should preserve stored headers, got %+v", botRepo.Bots["bot-1"].Config.CustomHeaders)
		}
	})

	t.Run("update non-nil replaces and empty clears", func(t *testing.T) {
		botRepo, svc := newRepoWithBot()
		if _, err := svc.Update(ctx, "bot-1", &UpdateBotInput{CustomHeaders: map[string]string{"x-other": "v2"}}); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if got := botRepo.Bots["bot-1"].Config.CustomHeaders; len(got) != 1 || got["x-other"] != "v2" {
			t.Fatalf("non-nil headers should replace stored headers, got %+v", got)
		}
		if _, err := svc.Update(ctx, "bot-1", &UpdateBotInput{CustomHeaders: map[string]string{}}); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if got := botRepo.Bots["bot-1"].Config.CustomHeaders; len(got) != 0 {
			t.Fatalf("empty map should clear stored headers, got %+v", got)
		}
	})

	t.Run("update rejects invalid headers and keeps stored", func(t *testing.T) {
		botRepo, svc := newRepoWithBot()
		if _, err := svc.Update(ctx, "bot-1", &UpdateBotInput{CustomHeaders: map[string]string{"Content-Type": "text/plain"}}); !apperrors.IsValidation(err) {
			t.Fatalf("expected validation error, got %v", err)
		}
		if botRepo.Bots["bot-1"].Config.CustomHeaders["x-opencode-session"] != "sess-saved" {
			t.Fatalf("invalid update must keep stored headers, got %+v", botRepo.Bots["bot-1"].Config.CustomHeaders)
		}
	})

	t.Run("update config validates and applies headers", func(t *testing.T) {
		botRepo, svc := newRepoWithBot()

		// The handler builds config from the loaded bot, so absent headers keep
		// the stored map.
		cfg := botRepo.Bots["bot-1"].Config
		cfg.SystemPrompt = "new prompt"
		if err := svc.UpdateConfig(ctx, "bot-1", cfg, nil); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if got := botRepo.Bots["bot-1"].Config.CustomHeaders; got["x-opencode-session"] != "sess-saved" {
			t.Fatalf("absent headers should preserve stored headers, got %+v", got)
		}

		// Invalid headers are rejected before writing.
		cfg = botRepo.Bots["bot-1"].Config
		cfg.CustomHeaders = map[string]string{"bad name": "v"}
		if err := svc.UpdateConfig(ctx, "bot-1", cfg, nil); !apperrors.IsValidation(err) {
			t.Fatalf("expected validation error, got %v", err)
		}
		if got := botRepo.Bots["bot-1"].Config.CustomHeaders; got["x-opencode-session"] != "sess-saved" {
			t.Fatalf("invalid config must keep stored headers, got %+v", got)
		}

		// A new map replaces; an empty map clears.
		cfg = botRepo.Bots["bot-1"].Config
		cfg.CustomHeaders = map[string]string{"x-other": "v2"}
		if err := svc.UpdateConfig(ctx, "bot-1", cfg, nil); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if got := botRepo.Bots["bot-1"].Config.CustomHeaders; len(got) != 1 || got["x-other"] != "v2" {
			t.Fatalf("new headers should replace stored headers, got %+v", got)
		}
		cfg = botRepo.Bots["bot-1"].Config
		cfg.CustomHeaders = map[string]string{}
		if err := svc.UpdateConfig(ctx, "bot-1", cfg, nil); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if got := botRepo.Bots["bot-1"].Config.CustomHeaders; len(got) != 0 {
			t.Fatalf("empty map should clear stored headers, got %+v", got)
		}
	})
}
```

- [ ] **Step 2: Verificar**

Run: `go test ./internal/application/service/ -run 'TestValidateCustomHeadersInput|TestBotService_CustomHeaders' -v`
Expected: PASS.

---

### Task 9: OpenAI test — headers custom e corpo de erro truncado/redigido

**Depends on:** [6, 7] — consome `ProviderConfig.CustomHeaders` (Task 6), o corpo de erro de Task 7 e é ordenada após a Task 3 no mesmo arquivo (caminho 3 → 7 → 9).

**Files:**
- Modify: `internal/adapters/ai/openai/custom_provider_test.go`

**Verify:** `go test ./internal/adapters/ai/openai/ -v` — PASS (todos os testes do pacote, incluindo os novos).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `ProviderConfig.CustomHeaders` (Task 6), `Provider.Complete`/`Provider.Embed`, `customErrorBody` (Task 7), `service.CompletionRequest`/`service.EmbeddingRequest` (existentes).
- Produces: nenhum (arquivo de teste).

- [ ] **Step 1: Adicionar os testes**

Adicionar ao final de `internal/adapters/ai/openai/custom_provider_test.go` (os imports atuais já cobrem `context`, `json`, `http`, `httptest`, `strings`, `service`, `assert`, `require`):

```go
func TestProvider_Complete_CustomHeadersSent(t *testing.T) {
	var gotHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeader = r.Header.Get("x-opencode-session")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(ChatCompletionResponse{
			ID:      "chatcmpl-custom",
			Object:  "chat.completion",
			Model:   "modelo-1",
			Choices: []Choice{{Index: 0, Message: ChatMessage{Role: "assistant", Content: "ok"}, FinishReason: "stop"}},
		})
	}))
	defer srv.Close()

	p := NewProvider(&ProviderConfig{
		APIKey:              "sk-custom",
		BaseURL:             srv.URL,
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
		CustomHeaders:       map[string]string{"x-opencode-session": "sess-123"},
	})
	resp, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model:    "modelo-1",
		Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	require.NoError(t, err)
	assert.Equal(t, "ok", resp.Content)
	assert.Equal(t, "sess-123", gotHeader)
}

func TestProvider_Embed_CustomHeadersSent(t *testing.T) {
	var gotHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeader = r.Header.Get("x-opencode-session")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(EmbeddingResponse{
			Object: "list",
			Data:   []EmbeddingData{{Object: "embedding", Embedding: []float64{0.1}, Index: 0}},
			Model:  "text-embedding-ada-002",
		})
	}))
	defer srv.Close()

	p := NewProvider(&ProviderConfig{
		APIKey:              "sk-custom",
		BaseURL:             srv.URL,
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
		CustomHeaders:       map[string]string{"x-opencode-session": "sess-emb"},
	})
	resp, err := p.Embed(context.Background(), &service.EmbeddingRequest{Text: "hi"})
	require.NoError(t, err)
	require.Len(t, resp.Embedding, 1)
	assert.Equal(t, "sess-emb", gotHeader)
}

func TestProvider_Complete_CustomHeadersFixedHeadersWin(t *testing.T) {
	var gotHeaders http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeaders = r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(ChatCompletionResponse{
			ID:      "chatcmpl-custom",
			Object:  "chat.completion",
			Model:   "modelo-1",
			Choices: []Choice{{Index: 0, Message: ChatMessage{Role: "assistant", Content: "ok"}, FinishReason: "stop"}},
		})
	}))
	defer srv.Close()

	p := NewProvider(&ProviderConfig{
		APIKey:              "sk-fixed",
		OrgID:               "org-fixed",
		BaseURL:             srv.URL,
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
		CustomHeaders: map[string]string{
			"content-type":        "text/plain",
			"authorization":       "Bearer custom",
			"openai-organization": "custom-org",
		},
	})
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model:    "modelo-1",
		Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	require.NoError(t, err)
	assert.Equal(t, "application/json", gotHeaders.Get("Content-Type"))
	assert.Equal(t, "Bearer sk-fixed", gotHeaders.Get("Authorization"))
	assert.Equal(t, "org-fixed", gotHeaders.Get("OpenAI-Organization"))
}

func TestProvider_Complete_TokenlessCustomEndpointNeverSendsCustomAuthorization(t *testing.T) {
	var gotHeaders http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeaders = r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(ChatCompletionResponse{
			ID:      "chatcmpl-custom",
			Object:  "chat.completion",
			Model:   "modelo-1",
			Choices: []Choice{{Index: 0, Message: ChatMessage{Role: "assistant", Content: "ok"}, FinishReason: "stop"}},
		})
	}))
	defer srv.Close()

	p := NewProvider(&ProviderConfig{
		BaseURL:             srv.URL,
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
		CustomHeaders:       map[string]string{"Authorization": "Bearer should-not-be-sent"},
	})
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model:    "modelo-1",
		Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	require.NoError(t, err)
	_, present := gotHeaders["Authorization"]
	assert.False(t, present)
}

func TestProvider_Complete_WithoutCustomHeadersUnchanged(t *testing.T) {
	var gotHeaders http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeaders = r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(ChatCompletionResponse{
			ID:      "chatcmpl-custom",
			Object:  "chat.completion",
			Model:   "modelo-1",
			Choices: []Choice{{Index: 0, Message: ChatMessage{Role: "assistant", Content: "ok"}, FinishReason: "stop"}},
		})
	}))
	defer srv.Close()

	p := NewProvider(&ProviderConfig{
		APIKey:              "sk-custom",
		BaseURL:             srv.URL,
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
	})
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model:    "modelo-1",
		Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	require.NoError(t, err)
	_, present := gotHeaders["X-Opencode-Session"]
	assert.False(t, present)
	assert.Equal(t, "application/json", gotHeaders.Get("Content-Type"))
	assert.Equal(t, "Bearer sk-custom", gotHeaders.Get("Authorization"))
}

func TestProvider_Complete_UpstreamErrorTruncatesBody(t *testing.T) {
	body := strings.Repeat("z", 600)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	p := NewProvider(&ProviderConfig{
		APIKey:              "sk-short",
		BaseURL:             srv.URL,
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
	})
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model:    "modelo-1",
		Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	require.EqualError(t, err, "OpenAI completion failed: API error (500): "+strings.Repeat("z", 512))
	assert.NotContains(t, err.Error(), strings.Repeat("z", 513))
}
```

- [ ] **Step 2: Verificar**

Run: `go test ./internal/adapters/ai/openai/ -v`
Expected: PASS — todos os testes do pacote, incluindo os 6 novos e `TestProvider_Complete_UpstreamErrorNeverReflectsToken` atualizado.

---

### Task 10: Server — `buildCustomAIProvider` repassa `CustomHeaders`

**Depends on:** [1, 6] — consome `entity.BotConfig.CustomHeaders` (Task 1) e `ProviderConfig.CustomHeaders` (Task 6).

**Files:**
- Modify: `cmd/server/main.go`

**Verify:** `go build ./cmd/server/` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `entity.BotConfig.CustomHeaders` (Task 1), `openai.ProviderConfig.CustomHeaders` (Task 6).
- Produces: `buildCustomAIProvider` passa `CustomHeaders: bot.Config.CustomHeaders`. Task 14 depende deste wiring.

- [ ] **Step 1: Baseline**

Run: `go build ./cmd/server/`
Expected: PASS.

- [ ] **Step 2: Repassar o mapa**

Substituir:

```go
func buildCustomAIProvider(bot *entity.Bot, allowLocalEndpoints bool) service.AIProvider {
	return openai.NewProvider(&openai.ProviderConfig{
		APIKey:              bot.Config.CustomAPIKey,
		BaseURL:             bot.Config.CustomBaseURL,
		CustomEndpoint:      true,
		AllowLocalEndpoints: allowLocalEndpoints,
	})
}
```

por:

```go
func buildCustomAIProvider(bot *entity.Bot, allowLocalEndpoints bool) service.AIProvider {
	return openai.NewProvider(&openai.ProviderConfig{
		APIKey:              bot.Config.CustomAPIKey,
		BaseURL:             bot.Config.CustomBaseURL,
		CustomEndpoint:      true,
		AllowLocalEndpoints: allowLocalEndpoints,
		CustomHeaders:       bot.Config.CustomHeaders,
	})
}
```

- [ ] **Step 3: Verificar**

Run: `go build ./cmd/server/`
Expected: PASS.

---

### Task 11: Handlers — payloads, create/update/config e descoberta com headers

**Depends on:** [1, 4] — consome `entity.BotConfig.CustomHeaders` (Task 1), `service.ValidateCustomHeadersInput` e campos `CustomHeaders` de `CreateBotInput`/`UpdateBotInput` (Task 4).

**Files:**
- Modify: `internal/api/handlers/bot.go`

**Verify:** `go build ./internal/api/handlers/` e `go test ./internal/api/handlers/` — PASS (todos os testes existentes do pacote).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `service.ValidateCustomHeadersInput`, `CreateBotInput.CustomHeaders`, `UpdateBotInput.CustomHeaders` (Task 4), `entity.BotConfig.CustomHeaders` (Task 1), `egress.Policy`/`egress.NewHTTPClient`/`egress.BuildEndpoint`/`egress.ReadLimited`/`egress.NormalizeBaseURL`/`egress.NormalizeAPIKey` (existentes).
- Produces: `CreateBotRequest`/`UpdateBotRequest`/`UpdateBotConfigRequest` com `CustomHeaders map[string]string json:"custom_headers"`; `CustomModelsRequest.CustomHeaders map[string]string json:"custom_headers"`; resolução de headers na descoberta; `fetchCustomModels(ctx, policy, baseURL, apiKey, headers map[string]string)`. Tasks 12 e 13 dependem destes contratos.

- [ ] **Step 1: Baseline**

Run: `go test ./internal/api/handlers/`
Expected: PASS.

- [ ] **Step 2: Structs de request**

Em `CreateBotRequest`, após `CustomAPIKey  string \`json:"custom_api_key"\``, adicionar:

```go
	// CustomHeaders: additional HTTP headers sent to the custom endpoint.
	CustomHeaders map[string]string `json:"custom_headers"`
```

Em `UpdateBotRequest`, após `CustomAPIKey *string \`json:"custom_api_key"\``, adicionar:

```go
	// CustomHeaders: absent or null preserves the stored headers; a map
	// (including {}) replaces them.
	CustomHeaders map[string]string `json:"custom_headers"`
```

Em `UpdateBotConfigRequest`, após `CustomAPIKey *string \`json:"custom_api_key"\``, adicionar:

```go
	// CustomHeaders: absent or null preserves the stored headers; a map
	// (including {}) replaces them.
	CustomHeaders map[string]string `json:"custom_headers"`
```

Em `CustomModelsRequest`, após `BotID   string \`json:"bot_id"\``, adicionar:

```go
	// CustomHeaders: additional headers sent on GET /models. Absent or null
	// reuses the bot's stored headers only when bot_id resolves the stored
	// credential (same destination, not tokenless); an explicit map (including
	// {}) takes precedence.
	CustomHeaders map[string]string `json:"custom_headers"`
```

- [ ] **Step 3: Handlers Create, Update e UpdateConfig**

Em `Create`, no literal `input := &service.CreateBotInput{ ... }`, adicionar após `CustomAPIKey:  req.CustomAPIKey,`:

```go
		CustomHeaders: req.CustomHeaders,
```

Em `Update`, no literal `input := &service.UpdateBotInput{ ... }`, adicionar após `CustomAPIKey:    req.CustomAPIKey,`:

```go
		CustomHeaders:   req.CustomHeaders,
```

Em `UpdateConfig`, após o bloco `if req.CustomBaseURL != nil { config.CustomBaseURL = *req.CustomBaseURL }`, adicionar:

```go
	if req.CustomHeaders != nil {
		config.CustomHeaders = req.CustomHeaders
	}
```

- [ ] **Step 4: Descoberta — validação, resolução e godoc**

No godoc de `CustomModels`, substituir a linha `@Description`:

```go
// @Description  Calls GET {base_url}/models and returns the available model ids. When api_key is empty and bot_id is given, the stored token of that bot (tenant-scoped) is used only if base_url matches the bot's normalized stored endpoint; another destination requires api_key or tokenless. API-key callers need bots:read when bot_id is used.
```

por:

```go
// @Description  Calls GET {base_url}/models and returns the available model ids. custom_headers are sent on the request and validated like saved headers. When api_key is empty and bot_id is given, the stored token of that bot (tenant-scoped) is used only if base_url matches the bot's normalized stored endpoint; another destination requires api_key or tokenless. The bot's stored headers are reused under the same condition (same destination, not tokenless) when custom_headers is absent. API-key callers need bots:read when bot_id is used.
```

Em `CustomModels`, após o bloco `if req.APIKey != "" { if err := service.ValidateCustomAPIKeyInput(req.APIKey); ... }`, adicionar:

```go
	// Explicitly supplied headers follow the same contract as save.
	if req.CustomHeaders != nil {
		if err := service.ValidateCustomHeadersInput(req.CustomHeaders); err != nil {
			RespondError(c, err)
			return
		}
	}
```

Substituir:

```go
	apiKey := ""
	switch {
```

por:

```go
	apiKey := ""
	headers := req.CustomHeaders
	switch {
```

No ramo `case req.BotID != ""`, dentro de `if sameDestination && !req.Tokenless { ... }`, adicionar após `apiKey = bot.Config.CustomAPIKey`:

```go
			// Stored headers follow the same guard as the stored token: same
			// normalized destination and not tokenless; explicit headers win.
			if headers == nil {
				headers = bot.Config.CustomHeaders
			}
```

E substituir a chamada:

```go
	models, err := fetchCustomModels(c.Request.Context(), h.egressPolicy, baseURL, apiKey)
```

por:

```go
	models, err := fetchCustomModels(c.Request.Context(), h.egressPolicy, baseURL, apiKey, headers)
```

- [ ] **Step 5: `fetchCustomModels` com headers antes do `Authorization`**

Substituir a assinatura:

```go
func fetchCustomModels(ctx context.Context, policy egress.Policy, baseURL, apiKey string) ([]customModel, error) {
```

por:

```go
func fetchCustomModels(ctx context.Context, policy egress.Policy, baseURL, apiKey string, headers map[string]string) ([]customModel, error) {
```

E o bloco de headers da request:

```go
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
```

por:

```go
	// Custom headers first so the fixed Authorization header wins a collision.
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
```

- [ ] **Step 6: Verificar**

Run: `go build ./internal/api/handlers/`
Expected: PASS.

Run: `go test ./internal/api/handlers/`
Expected: PASS.

---

## Phase 4: Testes de handlers e do wiring do server

> **Execution:** non-blocking — level 4 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 3 tasks, one subagent each, dispatched as they become available.

### Task 12: Handlers test — create/update/config de `custom_headers`

**Depends on:** [11] — consome os payloads e o comportamento de Task 11.

**Files:**
- Modify: `internal/api/handlers/bot_custom_config_test.go`

**Verify:** `go test ./internal/api/handlers/ -run TestBotHandler_CustomHeaders -v` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `CreateBotRequest`/`UpdateBotRequest`/`UpdateBotConfigRequest.CustomHeaders` (Task 11), helpers `setupPreservingBotHandler`, `seedCustomBotForHandler`, `newTestContext` (existentes).
- Produces: nenhum (arquivo de teste).

- [ ] **Step 1: Adicionar os testes**

Adicionar ao final de `internal/api/handlers/bot_custom_config_test.go`:

```go
func TestBotHandler_CustomHeaders_CreateUpdateAndUpdateConfig(t *testing.T) {
	t.Run("create stores and returns headers in clear", func(t *testing.T) {
		handler, repo := setupPreservingBotHandler(t)

		w, c := newTestContext(http.MethodPost, "/bots", CreateBotRequest{
			Name:          "Custom Bot",
			Type:          string(entity.BotTypeAI),
			Provider:      string(entity.AIProviderCustom),
			Model:         "modelo-1",
			CustomBaseURL: "https://api.exemplo.com/v1",
			CustomHeaders: map[string]string{"x-opencode-session": "sess-created"},
		})
		c.Set("tenant_id", "tenant-1")
		handler.Create(c)

		require.Equal(t, http.StatusCreated, w.Code)
		var stored *entity.Bot
		for _, b := range repo.Bots {
			stored = b
		}
		require.NotNil(t, stored)
		assert.Equal(t, map[string]string{"x-opencode-session": "sess-created"}, stored.Config.CustomHeaders)
		assert.Contains(t, w.Body.String(), "sess-created")
	})

	t.Run("create rejects invalid headers", func(t *testing.T) {
		handler, repo := setupPreservingBotHandler(t)

		w, c := newTestContext(http.MethodPost, "/bots", CreateBotRequest{
			Name:          "Custom Bot",
			Type:          string(entity.BotTypeAI),
			Provider:      string(entity.AIProviderCustom),
			Model:         "modelo-1",
			CustomBaseURL: "https://api.exemplo.com/v1",
			CustomHeaders: map[string]string{"Authorization": "Bearer x"},
		})
		c.Set("tenant_id", "tenant-1")
		handler.Create(c)

		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Empty(t, repo.Bots)
	})

	t.Run("update preserves absent and null, replaces map and clears with empty", func(t *testing.T) {
		handler, repo := setupPreservingBotHandler(t)
		seedCustomBotForHandler(repo).Config.CustomHeaders = map[string]string{"x-opencode-session": "sess-saved"}

		// Absent custom_headers preserves the stored map.
		w, c := newTestContext(http.MethodPut, "/bots/bot-1", map[string]any{"name": "Renamed"})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.Update(c)
		require.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, map[string]string{"x-opencode-session": "sess-saved"}, repo.Bots["bot-1"].Config.CustomHeaders)

		// Explicit null preserves too.
		w, c = newTestContext(http.MethodPut, "/bots/bot-1", map[string]any{"custom_headers": nil})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.Update(c)
		require.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, map[string]string{"x-opencode-session": "sess-saved"}, repo.Bots["bot-1"].Config.CustomHeaders)

		// A non-nil map replaces the stored headers.
		w, c = newTestContext(http.MethodPut, "/bots/bot-1", UpdateBotRequest{
			CustomHeaders: map[string]string{"x-other": "value-2"},
		})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.Update(c)
		require.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, map[string]string{"x-other": "value-2"}, repo.Bots["bot-1"].Config.CustomHeaders)

		// An empty map clears the stored headers.
		w, c = newTestContext(http.MethodPut, "/bots/bot-1", UpdateBotRequest{
			CustomHeaders: map[string]string{},
		})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.Update(c)
		require.Equal(t, http.StatusOK, w.Code)
		assert.Empty(t, repo.Bots["bot-1"].Config.CustomHeaders)
	})

	t.Run("update rejects invalid headers without changing stored map", func(t *testing.T) {
		handler, repo := setupPreservingBotHandler(t)
		seedCustomBotForHandler(repo).Config.CustomHeaders = map[string]string{"x-opencode-session": "sess-saved"}

		w, c := newTestContext(http.MethodPut, "/bots/bot-1", UpdateBotRequest{
			CustomHeaders: map[string]string{"Content-Type": "application/json"},
		})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.Update(c)

		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Equal(t, map[string]string{"x-opencode-session": "sess-saved"}, repo.Bots["bot-1"].Config.CustomHeaders)
	})

	t.Run("update config preserves absent, replaces map, clears with empty and rejects invalid", func(t *testing.T) {
		handler, repo := setupPreservingBotHandler(t)
		seedCustomBotForHandler(repo).Config.CustomHeaders = map[string]string{"x-opencode-session": "sess-saved"}
		prompt := "new prompt"

		// Absent custom_headers preserves through the loaded config.
		w, c := newTestContext(http.MethodPut, "/bots/bot-1/config", UpdateBotConfigRequest{SystemPrompt: &prompt})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.UpdateConfig(c)
		require.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, "new prompt", repo.Bots["bot-1"].Config.SystemPrompt)
		assert.Equal(t, map[string]string{"x-opencode-session": "sess-saved"}, repo.Bots["bot-1"].Config.CustomHeaders)

		// A non-nil map replaces the stored headers.
		w, c = newTestContext(http.MethodPut, "/bots/bot-1/config", UpdateBotConfigRequest{
			CustomHeaders: map[string]string{"x-other": "value-2"},
		})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.UpdateConfig(c)
		require.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, map[string]string{"x-other": "value-2"}, repo.Bots["bot-1"].Config.CustomHeaders)

		// An empty map clears the stored headers.
		w, c = newTestContext(http.MethodPut, "/bots/bot-1/config", UpdateBotConfigRequest{
			CustomHeaders: map[string]string{},
		})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.UpdateConfig(c)
		require.Equal(t, http.StatusOK, w.Code)
		assert.Empty(t, repo.Bots["bot-1"].Config.CustomHeaders)

		// Invalid headers are rejected by the service and leave the stored map untouched.
		before := repo.Bots["bot-1"].Config.CustomHeaders
		w, c = newTestContext(http.MethodPut, "/bots/bot-1/config", UpdateBotConfigRequest{
			CustomHeaders: map[string]string{"bad name": "v"},
		})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.UpdateConfig(c)
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Equal(t, before, repo.Bots["bot-1"].Config.CustomHeaders)
	})
}
```

- [ ] **Step 2: Verificar**

Run: `go test ./internal/api/handlers/ -run TestBotHandler_CustomHeaders -v`
Expected: PASS.

---

### Task 13: Handlers test — descoberta com headers

**Depends on:** [11] — consome `CustomModelsRequest.CustomHeaders`, a resolução e `fetchCustomModels(..., headers)` de Task 11.

**Files:**
- Modify: `internal/api/handlers/bot_custom_models_test.go`

**Verify:** `go test ./internal/api/handlers/ -run 'TestBotHandler_CustomModels_(SendsExplicitCustomHeaders|RejectsInvalidCustomHeaders|BotIDReusesStoredHeadersOnlyForSameDestinationWithoutTokenless)|TestFetchCustomModels_FixedAuthorizationWinsOverCustomHeader' -v` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `CustomModelsRequest.CustomHeaders`, `fetchCustomModels` com parâmetro `headers` (Task 11), `setupCustomModelsTest`, `newTestContext` (existentes).
- Produces: nenhum (arquivo de teste).

- [ ] **Step 1: Import e testes**

Adicionar `"context"` ao bloco de imports de `internal/api/handlers/bot_custom_models_test.go` (antes de `"encoding/json"`).

Adicionar ao final do arquivo:

```go
func TestBotHandler_CustomModels_SendsExplicitCustomHeaders(t *testing.T) {
	var gotHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeader = r.Header.Get("x-opencode-session")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
	}))
	defer srv.Close()

	handler, _ := setupCustomModelsTest(t)
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL:       srv.URL,
		APIKey:        "sk-test-key",
		CustomHeaders: map[string]string{"x-opencode-session": "sess-explicit"},
	})
	c.Set("tenant_id", "tenant-1")
	handler.CustomModels(c)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "sess-explicit", gotHeader)
}

func TestBotHandler_CustomModels_RejectsInvalidCustomHeaders(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()

	handler, _ := setupCustomModelsTest(t)
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL:       srv.URL,
		CustomHeaders: map[string]string{"Authorization": "Bearer nope"},
	})
	c.Set("tenant_id", "tenant-1")
	handler.CustomModels(c)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Zero(t, hits.Load())
}

func TestBotHandler_CustomModels_BotIDReusesStoredHeadersOnlyForSameDestinationWithoutTokenless(t *testing.T) {
	var gotHeaders http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeaders = r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
	}))
	defer srv.Close()

	handler, botRepo := setupCustomModelsTest(t)
	botRepo.Bots["bot-1"] = &entity.Bot{
		ID:       "bot-1",
		TenantID: "tenant-1",
		Provider: entity.AIProviderCustom,
		Config: entity.BotConfig{
			CustomBaseURL: srv.URL + "/v1",
			CustomAPIKey:  "sk-stored",
			CustomHeaders: map[string]string{"x-opencode-session": "sess-saved"},
		},
	}

	// Same destination (trailing slash normalized) reuses the stored headers.
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL: srv.URL + "/v1/",
		BotID:   "bot-1",
	})
	c.Set("tenant_id", "tenant-1")
	handler.CustomModels(c)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "sess-saved", gotHeaders.Get("x-opencode-session"))

	// Explicit headers replace the stored ones.
	w, c = newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL:       srv.URL + "/v1/",
		BotID:         "bot-1",
		CustomHeaders: map[string]string{"x-opencode-session": "sess-explicit"},
	})
	c.Set("tenant_id", "tenant-1")
	handler.CustomModels(c)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "sess-explicit", gotHeaders.Get("x-opencode-session"))

	// Explicit empty headers also take precedence over stored ones.
	w, c = newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL:       srv.URL + "/v1/",
		BotID:         "bot-1",
		CustomHeaders: map[string]string{},
	})
	c.Set("tenant_id", "tenant-1")
	handler.CustomModels(c)
	require.Equal(t, http.StatusOK, w.Code)
	_, present := gotHeaders["X-Opencode-Session"]
	assert.False(t, present)

	// Same destination with tokenless sends neither token nor stored headers.
	w, c = newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL:   srv.URL + "/v1/",
		BotID:     "bot-1",
		Tokenless: true,
	})
	c.Set("tenant_id", "tenant-1")
	handler.CustomModels(c)
	require.Equal(t, http.StatusOK, w.Code)
	_, present = gotHeaders["X-Opencode-Session"]
	assert.False(t, present)
	_, authPresent := gotHeaders["Authorization"]
	assert.False(t, authPresent)

	// A different destination with a new api_key never receives stored headers.
	var altHeaders http.Header
	alt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		altHeaders = r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m2"}]}`))
	}))
	defer alt.Close()
	w, c = newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL: alt.URL + "/v1",
		BotID:   "bot-1",
		APIKey:  "sk-new-destination",
	})
	c.Set("tenant_id", "tenant-1")
	handler.CustomModels(c)
	require.Equal(t, http.StatusOK, w.Code)
	_, present = altHeaders["X-Opencode-Session"]
	assert.False(t, present)
}

func TestFetchCustomModels_FixedAuthorizationWinsOverCustomHeader(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
	}))
	defer srv.Close()

	_, err := fetchCustomModels(context.Background(), egress.Policy{AllowLocal: true}, srv.URL, "sk-test-key", map[string]string{"authorization": "Bearer custom"})
	require.NoError(t, err)
	assert.Equal(t, "Bearer sk-test-key", gotAuth)
}
```

- [ ] **Step 2: Verificar**

Run: `go test ./internal/api/handlers/ -run 'TestBotHandler_CustomModels_(SendsExplicitCustomHeaders|RejectsInvalidCustomHeaders|BotIDReusesStoredHeadersOnlyForSameDestinationWithoutTokenless)|TestFetchCustomModels_FixedAuthorizationWinsOverCustomHeader' -v`
Expected: PASS.

---

### Task 14: Server test — `buildCustomAIProvider` repassa `CustomHeaders`

**Depends on:** [10] — consome o wiring de `buildCustomAIProvider` (Task 10).

**Files:**
- Modify: `cmd/server/custom_provider_test.go`

**Verify:** `go test ./cmd/server/ -run TestBuildCustomAIProvider_PassesCustomHeaders -v` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `buildCustomAIProvider` (Task 10), `entity.Bot`/`entity.BotConfig.CustomHeaders` (Task 1), `service.CompletionRequest` (existente).
- Produces: nenhum (arquivo de teste).

- [ ] **Step 1: Adicionar o teste**

Adicionar ao final de `cmd/server/custom_provider_test.go` (os imports atuais já cobrem `context`, `json`, `http`, `httptest`, `testing`, `service`, `entity`, `assert`, `require`):

```go
func TestBuildCustomAIProvider_PassesCustomHeaders(t *testing.T) {
	var gotHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeader = r.Header.Get("x-opencode-session")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"id":     "chatcmpl-1",
			"object": "chat.completion",
			"model":  "modelo-1",
			"choices": []map[string]interface{}{{
				"index":         0,
				"message":       map[string]string{"role": "assistant", "content": "ok"},
				"finish_reason": "stop",
			}},
			"usage": map[string]int{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
		})
	}))
	defer srv.Close()

	bot := &entity.Bot{
		Provider: entity.AIProviderCustom,
		Model:    "modelo-1",
		Config: entity.BotConfig{
			CustomBaseURL: srv.URL,
			CustomHeaders: map[string]string{"x-opencode-session": "sess-1"},
		},
	}
	provider := buildCustomAIProvider(bot, true)
	resp, err := provider.Complete(context.Background(), &service.CompletionRequest{
		Model:    "modelo-1",
		Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	require.NoError(t, err)
	assert.Equal(t, "ok", resp.Content)
	assert.Equal(t, "sess-1", gotHeader)
}
```

- [ ] **Step 2: Verificar**

Run: `go test ./cmd/server/ -run TestBuildCustomAIProvider_PassesCustomHeaders -v`
Expected: PASS.

---

## Verificação global (controller — após a Task 14 aprovada e commitada)

- [ ] **Step 1: Testes dos pacotes afetados**

Run (raiz do repo): `go test ./internal/domain/entity/ ./internal/application/service/ ./internal/adapters/ai/openai/ ./internal/api/handlers/ ./cmd/server/`
Expected: PASS em todos os pacotes.

- [ ] **Step 2: Lint**

Run (raiz do repo): `golangci-lint run`
Expected: PASS (exit 0, sem issues novos; config `.golangci.yml` existente).

- [ ] **Step 3: Escopo**

Run (raiz do repo): `git diff --stat main...HEAD`
Expected: somente os arquivos do plano (`internal/domain/entity/bot.go`, `internal/domain/entity/bot_test.go`, `internal/application/service/bot.go`, `internal/application/service/bot_test.go`, `internal/adapters/ai/openai/client.go`, `internal/adapters/ai/openai/provider.go`, `internal/adapters/ai/openai/custom_provider_test.go`, `internal/api/handlers/bot.go`, `internal/api/handlers/bot_custom_config_test.go`, `internal/api/handlers/bot_custom_models_test.go`, `cmd/server/main.go`, `cmd/server/custom_provider_test.go`) e docs do plano/spec; nenhum arquivo em `web/admin/`, nenhuma migration, nenhum `go.mod`/`go.sum`.

- [ ] **Step 4 (opcional, manual): cenário da issue**

Bot `provider=custom` contra `https://opencode.ai/zen/go/v1` com `custom_headers: {"x-opencode-session": "<uuid>"}` e `model` válido responde 200 no teste de bot (`POST /bots/:id/test`).
