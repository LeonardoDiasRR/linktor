# Bot Custom Headers Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Permitir configurar por bot um mapa de headers HTTP adicionais (`custom_headers`) enviados ao endpoint do provider custom (ex.: `x-opencode-session` no gateway opencode.ai), com validação por denylist/formato/limites, descoberta simétrica com `api_key` e corpo de erro upstream truncado e redigido em `postCustom`, cujo diagnóstico sanitizado aparece no teste do bot e nos logs.

**Architecture:** Um campo novo `BotConfig.CustomHeaders map[string]string` (JSONB `bots.config`, sem migration) atravessa create/update/config validado por `service.ValidateCustomHeadersInput`. Em runtime, `buildCustomAIProvider` repassa o mapa a `openai.ProviderConfig` → `ClientConfig` → `Client.setHeaders`, que aplica os headers custom antes dos fixos (que vencem colisão). A descoberta `POST /ai/custom-models` envia `custom_headers` explícito validado e só reusa os headers salvos via `bot_id` na mesma condição do token salvo (mesmo destino normalizado e sem `tokenless`). Em `postCustom`, o ramo de status != 200 devolve `*openai.CustomAPIError` com corpo lido com limite, redigido em forma bruta e JSON-escapada e truncado; o corpo ainda é validado como JSON completo quando a resposta declara tipo de mídia JSON ou começa como JSON (JSON declarado inválido, inclusive com BOM, vira `[redacted]`). `service.TestBot` reconhece o diagnóstico sanitizado via interface, registra no log e o inclui na mensagem do `AppError` apenas para esse tipo de erro (erros genéricos continuam ocultos). Todas as entregas seguem TDD: a task de teste red-first escreve o teste primeiro (compilando e falhando por asserção), e a(s) task(s) de implementação dependem dela e verificam o teste verde.

**Tech Stack:** Go 1.26 + Gin; `pkg/errors` (`AppError` → HTTP status); `pkg/logger` (zap); `internal/egress` (`NormalizeBaseURL`, `NormalizeAPIKey`, `NewHTTPClient`, `BuildEndpoint`, `ReadLimited`); testes com `testing` + `testify` (onde o arquivo já usa) + `httptest` + `go test -race`.

## Global Constraints

- Backend somente: sem mudança em `web/admin`, sem migração/coluna nova; `custom_headers` vive no JSONB `bots.config` existente.
- `custom_headers` é `map[string]string` com tag `json:"custom_headers,omitempty"`; persistido e devolvido em texto simples (sem criptografia nem redação); `entity.Bot.MarshalJSON` não redige `custom_headers`.
- Validação no create/update/config e na descoberta explícita (`service.ValidateCustomHeadersInput`, HTTP 400 com `errors.ErrCodeBadRequest`): mapa nil/vazio válido; máximo `10` entradas; denylist case-insensitive `Authorization`, `Content-Type`, `Host`, `Content-Length`, `Transfer-Encoding`, `Connection`, `Keep-Alive`, `Proxy-Connection`, `TE`, `Trailer` e `Upgrade`; nome token HTTP RFC 7230 (`tchar`: alfanuméricos e ``!#$%&'*+-.^_`|~``), não vazio, ≤ 64 caracteres; valor sem bytes de controle `0x00-0x1F` e `0x7F` (bloqueia CRLF/header injection), ≤ 4096 caracteres (runas), valor vazio permitido. Mensagens em inglês no estilo `custom_headers must ...`. A denylist impede aceitar campos ignorados ou capazes de interferir no destino, enquadramento ou conexão.
- Create valida e grava; Update (`UpdateForTenant`/`Update`) com `CustomHeaders == nil` (ausente/`null`) preserva os salvos, map não nil substitui (`{}` limpa), valida quando não nil antes de aplicar; UpdateConfig (`PUT /bots/:id/config`) herda o mapa do bot carregado no handler (`config := bot.Config`) e valida no service; `req.CustomHeaders != nil` substitui.
- Runtime: `buildCustomAIProvider` passa `CustomHeaders: bot.Config.CustomHeaders`; `openai.ProviderConfig`/`openai.ClientConfig` ganham `CustomHeaders map[string]string`; `setHeaders` aplica os custom primeiro e depois os fixos (`Content-Type`, `Authorization`, `OpenAI-Organization`), que vencem colisão; endpoint custom tokenless nunca envia `Authorization`. Providers `openai`, `anthropic` e `ollama` e bots sem `custom_headers` mantêm o comportamento atual.
- Descoberta: `CustomModelsRequest.CustomHeaders map[string]string json:"custom_headers"`; explícito não nil tem precedência e é validado com `ValidateCustomHeadersInput` (400 se inválido); sem explícito, no ramo `bot_id` que reusa credencial salva (mesmo destino normalizado e sem `tokenless`) usa `bot.Config.CustomHeaders`; senão nenhum header. `fetchCustomModels` ganha `headers map[string]string` e os aplica na request `GET /models` antes do `Authorization`, mantendo egress policy, timeout de 10s e filtro de reflexão.
- Inferência e descoberta usam `egress.SetCustomHeaders`: se nomes diferem só em casing, a maior chave original em ordem lexicográfica de bytes vence após `Header.Set` canonicalizar (não é nova regra de denylist nem altera o mapa salvo). Headers de transporte listados acima não são aplicados mesmo se contornarem a validação; nenhuma alteração a destino, framing ou campos estruturais de `http.Request`.
- Erro upstream em `postCustom` (status != 200): ler corpo com limite `maxCustomErrorBodyBytes = 4096`; em erro de leitura ou ao atingir o teto, preservar status e substituir todo o corpo por `[redacted]` sem publicar nenhum byte parcial. Em leitura completa, redigir `c.apiKey` (normalizado no `NewClient`) na forma bruta **e** em strings JSON decodificadas (detecta escape como `\u0073...`). Decidir se o corpo é JSON pelo tipo de mídia declarado (`*/json` ou sufixo `+json`, ignorando parâmetros) **e** pela heurística de bytes: após remover espaços e um BOM UTF-8 (`\xef\xbb\xbf`) opcional, o primeiro byte (`{`, `[` ou `"`) inicia JSON aparente; resposta declarada JSON é sempre validada com `json.Valid` independentemente do primeiro byte (inclusive BOM sem tipo declarado), e JSON declarado ou aparente que não possa ser validado vira `[redacted]` (fallback seguro). Truncar texto publicável a `maxCustomErrorBodyRunes = 512` runas; devolver `*openai.CustomAPIError{StatusCode, Body}` cujo `Error()` é `API error (<status>): <corpo>`. Caminho 200 não muda.
- Diagnóstico do bot test/logs: `*openai.CustomAPIError` implementa `SanitizedUpstreamDiagnostic() string` (o próprio `Error()`); `service.TestBot` detecta a interface via `errors.As`, registra o diagnóstico sanitizado com `logger.Error` (`bot_id`, `diagnostic`) e devolve `AppError` interno com mensagem `AI generation failed: <diagnóstico>`. Somente esse tipo é propagado; erros genéricos continuam com `AI generation failed` e `RespondError` não muda (não abrir exposição genérica de erros).
- Godoc (Swagger) dos handlers que documentam payloads (`Create`, `Update`, `UpdateConfig`, `CustomModels`) deve documentar a denylist ampliada (11 nomes: Authorization, Content-Type, Host, Content-Length, Transfer-Encoding, Connection, Keep-Alive, Proxy-Connection, TE, Trailer, Upgrade), formato/limites e, nos updates, ausência/`null` preservando vs `{}` substituindo/limpando.
- Escopo fora: admin UI, criptografia/redação de headers, allowlist fixa de nomes, geração automática de UUID por request, outros dialetos de provider, headers em providers globais.
- TDD (AGENTS.md E4): cada arquivo de teste é uma task própria, **red-first**, escrita antes da implementação correspondente. Os testes red-first compilam contra o código atual e falham por asserção (não por erro de build). A(s) task(s) de implementação listam a task de teste em `Depends on:` e verificam o teste verde.
- Cada task escreve **exatamente um arquivo**; só o controller commita (apenas o arquivo da task, após o implementador reportar). O implementador deixa as mudanças não commitadas.
- Captura de requests em testes com `httptest`: usar `chan http.Header` (bufferizado) ou `atomic.Int32`; nunca variável compartilhada sem sincronização. Todas as verificações de teste usam `go test -race -count=1` (o CI executa `go test -race -count=1 ./...`).
- Estilo existente: erros via `pkg/errors` (`errors.New`/`errors.Wrap` + códigos), respostas via helpers `RespondSuccess`/`RespondError`/`RespondValidationError`, comentários no idioma/estilo dos arquivos vizinhos.
- Checks que compilam/testam rodam no snapshot estável abaixo (evita interferência entre tasks em edição no mesmo worktree).
- Commits: controller commita somente o arquivo de `Files:` da task, após o implementador reportar.

## Setup (controller — executar uma vez antes de despachar a Fase 1)

- [ ] Confirmar baseline verde nos pacotes afetados.

Run (raiz do repo): `go test -race -count=1 ./internal/egress/ ./internal/domain/entity/ ./internal/application/service/ ./internal/adapters/ai/openai/ ./internal/api/handlers/ ./cmd/server/`
Expected: PASS em todos os 6 pacotes.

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

Depois do check, registre `$LASTEXITCODE` antes de limpar. Retorne com `Set-Location -LiteralPath $root` e remova apenas esse snapshot com `git worktree remove --force $snapshot`. Uma saída não zero do check é falha mesmo se a limpeza passar, **com uma única exceção**: nas tasks de teste red-first (Tasks 1–9, 11–14 e 17, cujo `Verify` diz `Expected: FAIL (red)`), o exit não zero é aceito **somente** quando a saída contiver a falha de asserção esperada documentada na task; o controller registra `RED` com a saída. Erros de compilação/build, setup, panic, ausência de output ou falha diferente do padrão documentado são falha mesmo nessas tasks (todos os testes red-first devem compilar contra o código atual). Para todas as demais tasks e para a verificação global, qualquer saída não zero é falha.

### Registro red/green (controller)

Para cada par teste → implementação: (1) registre o `RED` descrito no `Verify`, depois o controller commita só o arquivo de teste e submete o commit à revisão da task; (2) com as dependências commitadas e aprovadas, implemente e registre o `GREEN`, depois o controller commita só o arquivo de implementação e submete o commit à revisão da task. O controller guarda as duas saídas no relatório de execução. A revisão do conjunto vem após todos os commits, as aprovações individuais e a verificação global.

## File Structure

| Arquivo | Responsabilidade | Task |
|---|---|---|
| `internal/domain/entity/bot_test.go` | red: round-trip JSON de `custom_headers` (sem redação, omitido vazio) | 1 |
| `internal/adapters/ai/openai/client_test.go` | red: headers custom no client (chat/embeddings/colisão/tokenless/sem headers) | 2 |
| `internal/adapters/ai/openai/custom_provider_test.go` | red: erro upstream básico (expectativa atualizada, escape JSON, JSON incompleto, multibyte, limite em bytes, falha de leitura, diagnóstico tipado) | 3 |
| `internal/adapters/ai/openai/provider_test.go` | red: `NewProvider` repassa `CustomHeaders` | 4 |
| `internal/application/service/bot_test.go` | red: tabela de validação de `custom_headers` (denylist ampliada/formato/limites) | 5 |
| `internal/api/handlers/bot_test.go` | red: `POST /bots/:id/test` propaga diagnóstico sanitizado só do custom | 6 |
| `internal/api/handlers/bot_custom_config_test.go` | red: create/update de headers via API (ausente/null/`{}`/rejeição) | 7 |
| `internal/api/handlers/bot_custom_models_test.go` | red: descoberta com headers explícitos enviados/validados | 8 |
| `cmd/server/custom_provider_test.go` | red: `buildCustomAIProvider` repassa `CustomHeaders` até o HTTP real | 9 |
| `internal/egress/custom_headers.go` | aplicação determinística de headers custom e nomes de transporte reservados | 10 |
| `internal/application/service/bot_test.go` | red: Create/Update/UpdateConfig com headers | 11 |
| `internal/api/handlers/bot_custom_config_test.go` | red: UpdateConfig (`PUT /bots/:id/config`) com headers | 12 |
| `internal/api/handlers/bot_custom_models_test.go` | red: `bot_id` mesmo destino/sobreposição/tokenless e guardas de outro destino/`Authorization` fixo | 13 |
| `internal/adapters/ai/openai/custom_provider_test.go` | red: tipo de mídia JSON declarado (BOM e fallback) no erro upstream | 14 |
| `internal/domain/entity/bot.go` | campo `BotConfig.CustomHeaders` (json `custom_headers,omitempty`) | 15 |
| `internal/adapters/ai/openai/client.go` | `ClientConfig.CustomHeaders`, `Client.customHeaders`, `NewClient`, `setHeaders` com fixos vencendo | 16 |
| `internal/application/service/bot_test.go` | red: `TestBot` propaga diagnóstico sanitizado só do erro upstream custom | 17 |
| `internal/adapters/ai/openai/provider.go` | `ProviderConfig.CustomHeaders` repassado a `ClientConfig` | 18 |
| `internal/adapters/ai/openai/client.go` | `CustomAPIError`, `customErrorBody`/`scanJSONStringsForCredential` base (leitura/redação/`json.Valid`/limite/truncamento), `postCustom` | 19 |
| `internal/application/service/bot.go` | `ValidateCustomHeadersInput` + constantes, campos nos inputs, Create/Update/UpdateConfig | 20 |
| `internal/adapters/ai/openai/client.go` | validação JSON por tipo de mídia declarado e BOM aparente (BOM/JSON inválido → `[redacted]`) | 21 |
| `internal/api/handlers/bot.go` | requests/handlers Create/Update/UpdateConfig + godoc (denylist ampliada) | 22 |
| `cmd/server/main.go` | `buildCustomAIProvider` repassa `CustomHeaders` | 23 |
| `internal/application/service/bot.go` | `TestBot` propaga e registra diagnóstico sanitizado custom | 24 |
| `internal/api/handlers/bot.go` | `CustomModels`/`fetchCustomModels` com headers + godoc | 25 |

---

## Phase 1: Testes red-first e aplicação compartilhada de headers

> **Execution:** non-blocking — level 1 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 10 tasks, one subagent each, dispatched as they become available.

### Task 1: Entity test red — round-trip JSON de `custom_headers`

**Depends on:** []

**Files:**
- Modify: `internal/domain/entity/bot_test.go`

**Verify:** `go test -race -count=1 ./internal/domain/entity/ -run TestBot_ConfigCustomHeaders -v` — Expected: FAIL (red): o unmarshal ignora `custom_headers` hoje, então `decoded.Config["custom_headers"]` é nil e a asserção falha. O teste deve compilar.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `Bot`, `NewBot`, JSON tags existentes de `entity.BotConfig`.
- Produces: teste red que valida o contrato JSON de `custom_headers` (persistência, texto simples, omitido vazio) sem referenciar o campo Go (compila antes da Task 15). Task 15 depende deste teste.

- [ ] **Step 1: Adicionar o teste**

Adicionar ao final de `internal/domain/entity/bot_test.go`:

```go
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
```

- [ ] **Step 2: Verificar (vermelho esperado)**

Run: `go test -race -count=1 ./internal/domain/entity/ -run TestBot_ConfigCustomHeaders -v`
Expected: FAIL — compila e falha na asserção de `decoded.Config["custom_headers"]` (nil em vez do mapa).

---

### Task 2: OpenAI client test red — headers custom, colisão, tokenless e ausência

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/openai/client_test.go`

**Verify:** `go test -race -count=1 ./internal/adapters/ai/openai/ -run 'TestClient_(CustomHeaders|WithoutCustomHeaders)' -v` — Expected: FAIL (red): chat recebe lista `nil` para as chaves que diferem apenas no casing; embeddings recebe `""` no header de sessão; fixos/tokenless/sem headers passam como guardas. O teste deve compilar.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `Client`, `NewClient`, `ClientConfig`, `CreateChatCompletion`, `CreateEmbedding`, `ChatCompletionResponse`/`EmbeddingResponse` (existentes); configura `ClientConfig` via JSON (`"CustomHeaders"`) para compilar antes da Task 16.
- Produces: testes red de `setHeaders` no client (headers em chat e embeddings, chaves equivalentes em casing, fixos vencem colisão, transporte protegido, tokenless sem `Authorization`, sem headers comportamento atual) com captura sincronizada por canal. Task 16 depende deste teste.

- [ ] **Step 1: Adicionar helper e testes**

Adicionar ao final de `internal/adapters/ai/openai/client_test.go`:

```go
func newCustomTestClient(t *testing.T, baseURL, apiKey, orgID string, headers map[string]string) *Client {
	t.Helper()
	payload := map[string]any{
		"APIKey": apiKey, "OrgID": orgID, "BaseURL": baseURL,
		"CustomEndpoint": true, "AllowLocalEndpoints": true, "RateLimit": 60000,
	}
	if headers != nil {
		payload["CustomHeaders"] = headers
	}
	raw, err := json.Marshal(payload)
	require.NoError(t, err)
	var cfg ClientConfig
	require.NoError(t, json.Unmarshal(raw, &cfg))
	return NewClient(&cfg)
}

func TestClient_CustomHeadersSent(t *testing.T) {
	headersCh := make(chan http.Header, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headersCh <- r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(ChatCompletionResponse{
			ID: "chatcmpl-custom", Object: "chat.completion", Model: "modelo-1",
			Choices: []Choice{{Index: 0, Message: ChatMessage{Role: "assistant", Content: "ok"}, FinishReason: "stop"}},
		})
	}))
	defer srv.Close()

	client := newCustomTestClient(t, srv.URL, "sk-custom", "", map[string]string{
		"X-Opencode-Session": "sess-uppercase",
		"x-opencode-session": "sess-123",
		"cOnNeCtIoN":         "keep-alive",
	})
	// Repeat with the same map so a single fortunate iteration cannot pass.
	for range 64 {
		_, err := client.CreateChatCompletion(context.Background(), &ChatCompletionRequest{
			Model: "modelo-1", Messages: []ChatMessage{{Role: "user", Content: "hi"}},
		})
		require.NoError(t, err)
		got := <-headersCh
		// Egress disables keep-alives; only the transport's close is sent.
		assert.Equal(t, []string{"close"}, got.Values("Connection"))
		require.Equal(t, []string{"sess-123"}, got.Values("x-opencode-session"))
	}
}

func TestClient_CustomHeadersSentOnEmbeddings(t *testing.T) {
	headersCh := make(chan http.Header, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headersCh <- r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(EmbeddingResponse{
			Object: "list",
			Data:   []EmbeddingData{{Object: "embedding", Embedding: []float64{0.1}, Index: 0}},
			Model:  "text-embedding-ada-002",
		})
	}))
	defer srv.Close()

	client := newCustomTestClient(t, srv.URL, "sk-custom", "", map[string]string{"x-opencode-session": "sess-emb"})
	_, err := client.CreateEmbedding(context.Background(), &EmbeddingRequest{
		Model: "text-embedding-ada-002", Input: "hi",
	})
	require.NoError(t, err)
	got := <-headersCh
	assert.Equal(t, "sess-emb", got.Get("x-opencode-session"))
}

func TestClient_CustomHeadersFixedHeadersWin(t *testing.T) {
	headersCh := make(chan http.Header, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headersCh <- r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(ChatCompletionResponse{
			ID: "chatcmpl-custom", Object: "chat.completion", Model: "modelo-1",
			Choices: []Choice{{Index: 0, Message: ChatMessage{Role: "assistant", Content: "ok"}, FinishReason: "stop"}},
		})
	}))
	defer srv.Close()

	client := newCustomTestClient(t, srv.URL, "sk-fixed", "org-fixed", map[string]string{
		"content-type":        "text/plain",
		"authorization":       "Bearer custom",
		"openai-organization": "custom-org",
	})
	_, err := client.CreateChatCompletion(context.Background(), &ChatCompletionRequest{
		Model: "modelo-1", Messages: []ChatMessage{{Role: "user", Content: "hi"}},
	})
	require.NoError(t, err)
	got := <-headersCh
	assert.Equal(t, "application/json", got.Get("Content-Type"))
	assert.Equal(t, "Bearer sk-fixed", got.Get("Authorization"))
	assert.Equal(t, "org-fixed", got.Get("OpenAI-Organization"))
}

func TestClient_CustomHeadersTokenlessNeverSendsAuthorization(t *testing.T) {
	headersCh := make(chan http.Header, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headersCh <- r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(ChatCompletionResponse{
			ID: "chatcmpl-custom", Object: "chat.completion", Model: "modelo-1",
			Choices: []Choice{{Index: 0, Message: ChatMessage{Role: "assistant", Content: "ok"}, FinishReason: "stop"}},
		})
	}))
	defer srv.Close()

	client := newCustomTestClient(t, srv.URL, "", "", map[string]string{"Authorization": "Bearer should-not-be-sent"})
	_, err := client.CreateChatCompletion(context.Background(), &ChatCompletionRequest{
		Model: "modelo-1", Messages: []ChatMessage{{Role: "user", Content: "hi"}},
	})
	require.NoError(t, err)
	got := <-headersCh
	_, present := got["Authorization"]
	assert.False(t, present)
}

func TestClient_WithoutCustomHeadersUnchanged(t *testing.T) {
	headersCh := make(chan http.Header, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headersCh <- r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(ChatCompletionResponse{
			ID: "chatcmpl-custom", Object: "chat.completion", Model: "modelo-1",
			Choices: []Choice{{Index: 0, Message: ChatMessage{Role: "assistant", Content: "ok"}, FinishReason: "stop"}},
		})
	}))
	defer srv.Close()

	client := newCustomTestClient(t, srv.URL, "sk-custom", "", nil)
	_, err := client.CreateChatCompletion(context.Background(), &ChatCompletionRequest{
		Model: "modelo-1", Messages: []ChatMessage{{Role: "user", Content: "hi"}},
	})
	require.NoError(t, err)
	got := <-headersCh
	_, present := got["X-Opencode-Session"]
	assert.False(t, present)
	assert.Equal(t, "application/json", got.Get("Content-Type"))
	assert.Equal(t, "Bearer sk-custom", got.Get("Authorization"))
}
```

- [ ] **Step 2: Verificar (vermelho esperado)**

Run: `go test -race -count=1 ./internal/adapters/ai/openai/ -run 'TestClient_(CustomHeaders|WithoutCustomHeaders)' -v`
Expected: FAIL — `TestClient_CustomHeadersSent` recebe `nil` em vez de `[]string{"sess-123"}` e o de embeddings recebe `""` em vez de `"sess-emb"`; o guarda de `Connection` e os demais testes passam.

---

### Task 3: OpenAI client test red — corpo de erro upstream, escape JSON, fallback, limites e diagnóstico tipado

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/openai/custom_provider_test.go`

**Verify:** `go test -race -count=1 ./internal/adapters/ai/openai/ -run 'TestProvider_Complete_(UpstreamError|CustomUpstreamDiagnostic)' -v` — Expected: FAIL (red): o erro atual é só `API error (<status>)`, sem o corpo esperado (incluindo os casos de JSON incompleto, limite de bytes e leitura parcial) e `errors.As` para a interface de diagnóstico é falso. O teste deve compilar.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `NewProvider`, `Provider.Complete`, `ProviderConfig`/`service.CompletionRequest` existentes; config via literal (campos existentes).
- Produces: teste red do extra de `postCustom` e do tipo de erro com `SanitizedUpstreamDiagnostic() string`, usando apenas a interface (compila antes da Task 19). Task 19 depende deste teste; os casos de tipo de mídia JSON/BOM ficam na Task 14.

- [ ] **Step 1: Imports**

Adicionar `"errors"` e `"io"` ao bloco de imports de `internal/adapters/ai/openai/custom_provider_test.go` (ordenados entre `encoding/json` e `net/http`).

- [ ] **Step 2: Atualizar a expectativa do erro upstream**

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

- [ ] **Step 3: Adicionar helpers e testes**

Adicionar ao final de `internal/adapters/ai/openai/custom_provider_test.go`:

```go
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
```

- [ ] **Step 4: Verificar (vermelho esperado)**

Run: `go test -race -count=1 ./internal/adapters/ai/openai/ -run 'TestProvider_Complete_(UpstreamError|CustomUpstreamDiagnostic)' -v`
Expected: FAIL — o erro atual não inclui o corpo esperado em `NeverReflectsToken`, no escape JSON, no JSON incompleto sem credencial, no texto multibyte e na leitura parcial (status 502 e ausência do fragmento passam, mas falta `: [redacted]`). O teste de limite também observa `readBytes == 0`, em vez de `4096`, e falta o fallback; o teste de diagnóstico falha em `errors.As`.

---

### Task 4: OpenAI provider test red — `NewProvider` repassa `CustomHeaders`

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/openai/provider_test.go`

**Verify:** `go test -race -count=1 ./internal/adapters/ai/openai/ -run TestNewProvider_CustomHeaders -v` — Expected: FAIL (red): o header custom não chega à request (`got.Get("x-opencode-session")` vazio). O teste deve compilar.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `Provider`, `NewProvider`, `ProviderConfig`, `Provider.Complete`, `ChatCompletionResponse` (existentes); configura `ProviderConfig` via JSON (`"CustomHeaders"`) para compilar antes da Task 18.
- Produces: teste red do repasse `ProviderConfig.CustomHeaders` → `ClientConfig.CustomHeaders` com captura sincronizada por canal. Task 18 depende deste teste.

- [ ] **Step 1: Adicionar helper e teste**

Adicionar ao final de `internal/adapters/ai/openai/provider_test.go`:

```go
func newProviderFromJSON(t *testing.T, baseURL string, headers map[string]string) *Provider {
	t.Helper()
	payload := map[string]any{
		"APIKey": "sk-provider", "BaseURL": baseURL,
		"CustomEndpoint": true, "AllowLocalEndpoints": true,
	}
	if headers != nil {
		payload["CustomHeaders"] = headers
	}
	raw, err := json.Marshal(payload)
	require.NoError(t, err)
	var cfg ProviderConfig
	require.NoError(t, json.Unmarshal(raw, &cfg))
	return NewProvider(&cfg)
}

func TestNewProvider_CustomHeaders(t *testing.T) {
	headersCh := make(chan http.Header, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headersCh <- r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(ChatCompletionResponse{
			ID: "chatcmpl-provider", Object: "chat.completion", Model: "modelo-1",
			Choices: []Choice{{Index: 0, Message: ChatMessage{Role: "assistant", Content: "ok"}, FinishReason: "stop"}},
		})
	}))
	defer srv.Close()

	p := newProviderFromJSON(t, srv.URL, map[string]string{"x-opencode-session": "sess-provider"})
	resp, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model: "modelo-1", Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	require.NoError(t, err)
	assert.Equal(t, "ok", resp.Content)
	got := <-headersCh
	assert.Equal(t, "sess-provider", got.Get("x-opencode-session"))
}
```

- [ ] **Step 2: Verificar (vermelho esperado)**

Run: `go test -race -count=1 ./internal/adapters/ai/openai/ -run TestNewProvider_CustomHeaders -v`
Expected: FAIL — `got.Get("x-opencode-session")` é `""`.

---

### Task 5: Service test red — validação de `custom_headers` (denylist ampliada, formato e limites)

**Depends on:** []

**Files:**
- Modify: `internal/application/service/bot_test.go`

**Verify:** `go test -race -count=1 ./internal/application/service/ -run TestBotService_CustomHeadersValidation -v` — Expected: FAIL (red): inputs decodificados de JSON ignoram `CustomHeaders` hoje, então headers válidos não aparecem no config e headers inválidos (denylist ampliada, formato, limites) são aceitos. O teste deve compilar.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `BotServiceImpl.Create`, `CreateBotInput`, `entity.Bot`, `MockBotRepository`, `newTestBotService` (existentes); decodifica inputs via JSON (`"CustomHeaders"`) para compilar antes da Task 20 e exercita `ValidateCustomHeadersInput` através de `Create`.
- Produces: helpers de teste (`decodeTestJSON`, `customBotConfigMap`, `createCustomBotInputFromHeaders`, `assertConfigHeaders`) e teste red de todas as regras de validação (válidos/nil/vazio/casing preservado/limites multibyte; inválidos: quantidade, 11 nomes da denylist variando casing, nome vazio/espaço/dois-pontos/controle/tamanho, valor CRLF/NUL/tab/DEL/tamanho). Task 11 reutiliza os helpers; Task 20 depende deste teste.

- [ ] **Step 1: Imports**

Adicionar `"encoding/json"` e `"reflect"` ao bloco de imports de `internal/application/service/bot_test.go`.

- [ ] **Step 2: Adicionar helpers e teste**

Adicionar ao final de `internal/application/service/bot_test.go`:

```go
func decodeTestJSON[T any](t *testing.T, raw []byte) *T {
	t.Helper()
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
	return &out
}

func customBotConfigMap(t *testing.T, bot *entity.Bot) map[string]any {
	t.Helper()
	raw, err := json.Marshal(bot)
	if err != nil {
		t.Fatalf("marshal bot: %v", err)
	}
	var decoded struct {
		Config map[string]any `json:"config"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("decode bot config: %v", err)
	}
	return decoded.Config
}

func createCustomBotInputFromHeaders(t *testing.T, headers map[string]string) *CreateBotInput {
	t.Helper()
	payload := map[string]any{
		"TenantID": "tenant-1", "Name": "Custom Bot", "Type": "ai",
		"Provider": "custom", "Model": "modelo-1",
		"CustomBaseURL": "https://api.exemplo.com/v1",
	}
	if headers != nil {
		payload["CustomHeaders"] = headers
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal input: %v", err)
	}
	return decodeTestJSON[CreateBotInput](t, raw)
}

func assertConfigHeaders(t *testing.T, bot *entity.Bot, want map[string]string) {
	t.Helper()
	cfg := customBotConfigMap(t, bot)
	got, ok := cfg["custom_headers"]
	if len(want) == 0 {
		if ok {
			t.Fatalf("expected no custom_headers, got %+v", got)
		}
		return
	}
	wantAny := make(map[string]any, len(want))
	for k, v := range want {
		wantAny[k] = v
	}
	if !reflect.DeepEqual(wantAny, got) {
		t.Fatalf("custom_headers mismatch: got %+v want %+v", got, wantAny)
	}
}

func TestBotService_CustomHeadersValidation(t *testing.T) {
	ctx := context.Background()

	valid := []struct {
		name    string
		headers map[string]string
	}{
		{name: "nil map", headers: nil},
		{name: "empty map", headers: map[string]string{}},
		{name: "session header", headers: map[string]string{"x-opencode-session": "550e8400-e29b-41d4-a716-446655440000"}},
		{name: "case variants stay in configuration", headers: map[string]string{"X-Session": "one", "x-session": "two"}},
		{name: "empty value", headers: map[string]string{"x-empty": ""}},
		{name: "ten headers", headers: map[string]string{"h1": "1", "h2": "2", "h3": "3", "h4": "4", "h5": "5", "h6": "6", "h7": "7", "h8": "8", "h9": "9", "h10": "10"}},
		{name: "name at max length", headers: map[string]string{strings.Repeat("a", 64): "v"}},
		{name: "value at max length", headers: map[string]string{"x-big": strings.Repeat("v", 4096)}},
		{name: "value at max multibyte length", headers: map[string]string{"x-big": strings.Repeat("é", 4096)}},
	}
	for _, tc := range valid {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			botRepo := NewMockBotRepository()
			svc := newTestBotService(botRepo, nil, nil)
			bot, err := svc.Create(ctx, createCustomBotInputFromHeaders(t, tc.headers))
			if err != nil {
				t.Fatalf("expected no error, got %v", err)
			}
			assertConfigHeaders(t, bot, tc.headers)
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
		{name: "denylist Host", headers: map[string]string{"hOsT": "v"}},
		{name: "denylist Content-Length", headers: map[string]string{"CONTENT-length": "v"}},
		{name: "denylist Transfer-Encoding", headers: map[string]string{"transfer-encoding": "v"}},
		{name: "denylist Connection", headers: map[string]string{"cOnNeCtIoN": "v"}},
		{name: "denylist Keep-Alive", headers: map[string]string{"KEEP-ALIVE": "v"}},
		{name: "denylist Proxy-Connection", headers: map[string]string{"proxy-Connection": "v"}},
		{name: "denylist TE", headers: map[string]string{"te": "v"}},
		{name: "denylist Trailer", headers: map[string]string{"trailer": "v"}},
		{name: "denylist Upgrade", headers: map[string]string{"UPGRADE": "v"}},
		{name: "empty name", headers: map[string]string{"": "v"}},
		{name: "name with space", headers: map[string]string{"x bad": "v"}},
		{name: "name with colon", headers: map[string]string{"x:y": "v"}},
		{name: "name with control byte", headers: map[string]string{"x\x01y": "v"}},
		{name: "name over max length", headers: map[string]string{strings.Repeat("a", 65): "v"}},
		{name: "value with CRLF", headers: map[string]string{"x-test": "a\r\nInjected: 1"}},
		{name: "value with NUL", headers: map[string]string{"x-test": "a\x00b"}},
		{name: "value with tab", headers: map[string]string{"x-test": "a\tb"}},
		{name: "value with DEL", headers: map[string]string{"x-test": "a\x7fb"}},
		{name: "value over max length", headers: map[string]string{"x-test": strings.Repeat("v", 4097)}},
		{name: "value over max multibyte length", headers: map[string]string{"x-test": strings.Repeat("é", 4097)}},
	}
	for _, tc := range invalid {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			botRepo := NewMockBotRepository()
			svc := newTestBotService(botRepo, nil, nil)
			if _, err := svc.Create(ctx, createCustomBotInputFromHeaders(t, tc.headers)); !apperrors.IsValidation(err) {
				t.Fatalf("expected validation error, got %v", err)
			}
			if len(botRepo.Bots) != 0 {
				t.Fatal("invalid headers must not persist the bot")
			}
		})
	}
}
```

- [ ] **Step 3: Verificar (vermelho esperado)**

Run: `go test -race -count=1 ./internal/application/service/ -run TestBotService_CustomHeadersValidation -v`
Expected: FAIL — headers válidos não aparecem em `custom_headers` no config (asserção de `assertConfigHeaders`) e casos inválidos de `Create` retornam nil (aceitos); o teste compila.

---

### Task 6: Handlers test red — `POST /bots/:id/test` propaga diagnóstico sanitizado custom

**Depends on:** []

**Files:**
- Modify: `internal/api/handlers/bot_test.go`

**Verify:** `go test -race -count=1 ./internal/api/handlers/ -run TestBotHandler_Test_CustomUpstreamDiagnostic -v` — Expected: FAIL (red): a resposta atual traz `AI generation failed` sem `MissingSessionID`; o subteste de erro genérico passa. O teste deve compilar.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `BotHandler.Test`, `TestBotRequest`, `Response`/`ErrorResponse`, `setupBotTest`, `newTestContext`, `service.SetCustomProviderBuilder`, `service.AIProvider` (existentes); usa um erro fake local com método `SanitizedUpstreamDiagnostic() string` (interface por duck typing; compila antes da Task 24).
- Produces: teste red da resposta HTTP `POST /bots/:id/test`: diagnóstico sanitizado custom aparece na mensagem; erro genérico continua oculto. Task 24 depende deste teste.

- [ ] **Step 1: Import**

Adicionar `"net/http/httptest"` ao bloco de imports de `internal/api/handlers/bot_test.go`.

- [ ] **Step 2: Adicionar tipos e teste**

Adicionar ao final de `internal/api/handlers/bot_test.go`:

```go
type botTestDiagnosticError struct {
	diagnostic string
}

func (e *botTestDiagnosticError) Error() string                       { return e.diagnostic }
func (e *botTestDiagnosticError) SanitizedUpstreamDiagnostic() string { return e.diagnostic }

type botTestErrorProvider struct {
	err error
}

func (p *botTestErrorProvider) Name() entity.AIProviderType { return entity.AIProviderCustom }
func (p *botTestErrorProvider) Models() []string            { return nil }
func (p *botTestErrorProvider) DefaultModel() string        { return "" }
func (p *botTestErrorProvider) Complete(context.Context, *service.CompletionRequest) (*service.CompletionResponse, error) {
	return nil, p.err
}
func (p *botTestErrorProvider) Embed(context.Context, *service.EmbeddingRequest) (*service.EmbeddingResponse, error) {
	return nil, nil
}
func (p *botTestErrorProvider) ClassifyIntent(context.Context, *service.IntentClassificationRequest) (*entity.IntentResult, error) {
	return nil, nil
}
func (p *botTestErrorProvider) AnalyzeSentiment(context.Context, *service.SentimentAnalysisRequest) (*entity.SentimentResult, error) {
	return nil, nil
}
func (p *botTestErrorProvider) IsAvailable() bool { return true }

func TestBotHandler_Test_CustomUpstreamDiagnostic(t *testing.T) {
	callTest := func(t *testing.T, providerErr error) *httptest.ResponseRecorder {
		t.Helper()
		service.SetCustomProviderBuilder(func(*entity.Bot) service.AIProvider {
			return &botTestErrorProvider{err: providerErr}
		})
		t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })
		handler, repo, _ := setupBotTest(t)
		bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
		bot.ID = "bot-1"
		bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
		repo.Bots["bot-1"] = bot
		w, c := newTestContext(http.MethodPost, "/bots/bot-1/test", TestBotRequest{Message: "hi"})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.Test(c)
		return w
	}

	t.Run("surfaces sanitized custom upstream diagnostic", func(t *testing.T) {
		diagnostic := `API error (400): {"type":"error","error":{"type":"MissingSessionID"}}`
		w := callTest(t, &botTestDiagnosticError{diagnostic: diagnostic})
		require.Equal(t, http.StatusInternalServerError, w.Code)
		var resp Response
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		require.False(t, resp.Success)
		require.NotNil(t, resp.Error)
		assert.Contains(t, resp.Error.Message, "MissingSessionID")
		assert.Contains(t, resp.Error.Message, "AI generation failed: API error (400):")
	})

	t.Run("keeps generic provider errors hidden", func(t *testing.T) {
		w := callTest(t, fmt.Errorf("internal secret detail"))
		require.Equal(t, http.StatusInternalServerError, w.Code)
		var resp Response
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		require.NotNil(t, resp.Error)
		assert.Equal(t, "AI generation failed", resp.Error.Message)
		assert.NotContains(t, w.Body.String(), "internal secret detail")
	})
}
```

- [ ] **Step 3: Verificar (vermelho esperado)**

Run: `go test -race -count=1 ./internal/api/handlers/ -run TestBotHandler_Test_CustomUpstreamDiagnostic -v`
Expected: FAIL — `AI generation failed` não contém `MissingSessionID` nem o prefixo `AI generation failed: API error (400):`; o subteste genérico passa.

---

### Task 7: Handlers test red — create/update de `custom_headers` via API

**Depends on:** []

**Files:**
- Modify: `internal/api/handlers/bot_custom_config_test.go`

**Verify:** `go test -race -count=1 ./internal/api/handlers/ -run TestBotHandler_CustomHeaders_CreateAndUpdate -v` — Expected: FAIL (red): os mapas esperados não aparecem no config; rejeições de `Host` e `Transfer-Encoding` não devolvem o 400 nem a mensagem esperada. O teste deve compilar.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `setupPreservingBotHandler`, `newTestContext`, `entity.Bot` JSON tags, `BotHandler.Create/Update` (existentes); payloads são `map[string]any` (JSON cru) para distinguir chave ausente de `null` e compilar antes da Task 22.
- Produces: helpers de teste (`seedCustomBotHeadersJSON`, `storedBotConfigHeaders`, `newSeededCustomHeadersHandler`) e testes red de Create (grava/retorna em claro; rejeita inválido) e Update (ausente preserva, `null` preserva, mapa substitui, `{}` limpa, inválido rejeita sem alterar). Task 12 reutiliza os helpers; Task 22 depende deste teste.

- [ ] **Step 1: Import**

Adicionar `"encoding/json"` ao bloco de imports de `internal/api/handlers/bot_custom_config_test.go`.

- [ ] **Step 2: Adicionar helpers e teste**

Adicionar ao final de `internal/api/handlers/bot_custom_config_test.go`:

```go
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
```

- [ ] **Step 3: Verificar (vermelho esperado)**

Run: `go test -race -count=1 ./internal/api/handlers/ -run TestBotHandler_CustomHeaders_CreateAndUpdate -v`
Expected: FAIL — `storedBotConfigHeaders` retorna nil nas asserções que esperam um mapa, e create/update com headers reservados não devolvem o 400 nem a mensagem esperada. O teste compila.

---

### Task 8: Handlers test red — descoberta envia headers explícitos e rejeita inválidos

**Depends on:** []

**Files:**
- Modify: `internal/api/handlers/bot_custom_models_test.go`

**Verify:** `go test -race -count=1 ./internal/api/handlers/ -run 'TestBotHandler_CustomModels_(SendsExplicitCustomHeaders|RejectsInvalidCustomHeaders)' -v` — Expected: FAIL (red): o header explícito não chega ao upstream e os payloads da denylist retornam 200 em vez de 400. O teste deve compilar.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `BotHandler.CustomModels`, `setupCustomModelsTest`, `newTestContext`, `entity.Bot` JSON tags (existentes); payloads são `map[string]any` (JSON cru) para compilar antes da Task 25; captura de headers por `chan http.Header` e contagem por `atomic.Int32` (`-race`).
- Produces: helpers de teste (`seedDiscoveryBotJSON`, `newDiscoveryCaptureServer`) e testes red de envio de headers explícitos (chave vencedora para casing diferente) e validação dos headers explícitos (`Authorization`, `Content-Length` variando casing → 400 sem request upstream). Task 13 reutiliza os helpers; Task 25 depende deste teste.

- [ ] **Step 1: Adicionar helpers e testes**

Adicionar ao final de `internal/api/handlers/bot_custom_models_test.go`:

```go
func seedDiscoveryBotJSON(t *testing.T, repo *mockBotRepository, baseURL, apiKey string, headers map[string]string) {
	t.Helper()
	payload := map[string]any{
		"id": "bot-1", "tenant_id": "tenant-1", "provider": "custom",
		"config": map[string]any{
			"custom_base_url": baseURL,
			"custom_api_key":  apiKey,
			"custom_headers":  headers,
		},
	}
	raw, err := json.Marshal(payload)
	require.NoError(t, err)
	var bot entity.Bot
	require.NoError(t, json.Unmarshal(raw, &bot))
	repo.Bots["bot-1"] = &bot
}

func newDiscoveryCaptureServer(t *testing.T) (*httptest.Server, chan http.Header) {
	t.Helper()
	headersCh := make(chan http.Header, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headersCh <- r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
	}))
	t.Cleanup(srv.Close)
	return srv, headersCh
}

func TestBotHandler_CustomModels_SendsExplicitCustomHeaders(t *testing.T) {
	srv, headersCh := newDiscoveryCaptureServer(t)
	handler, _ := setupCustomModelsTest(t)
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", map[string]any{
		"base_url": srv.URL,
		"api_key":  "sk-test-key",
		"custom_headers": map[string]string{
			"X-Opencode-Session": "sess-uppercase",
			"x-opencode-session": "sess-explicit",
		},
	})
	c.Set("tenant_id", "tenant-1")
	handler.CustomModels(c)

	require.Equal(t, http.StatusOK, w.Code)
	got := <-headersCh
	assert.Equal(t, []string{"sess-explicit"}, got.Values("x-opencode-session"))
}

func TestBotHandler_CustomModels_RejectsInvalidCustomHeaders(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()

	for name, want := range map[string]string{
		"Authorization":  "authorization",
		"cOnTeNt-LeNgTh": "content-length",
	} {
		t.Run(name, func(t *testing.T) {
			handler, _ := setupCustomModelsTest(t)
			before := hits.Load()
			w, c := newTestContext(http.MethodPost, "/ai/custom-models", map[string]any{
				"base_url":       srv.URL,
				"custom_headers": map[string]string{name: "1"},
			})
			c.Set("tenant_id", "tenant-1")
			handler.CustomModels(c)

			assert.Equal(t, http.StatusBadRequest, w.Code)
			assert.Contains(t, w.Body.String(), "custom_headers must not set "+want)
			assert.Equal(t, before, hits.Load())
		})
	}
}
```

- [ ] **Step 2: Verificar (vermelho esperado)**

Run: `go test -race -count=1 ./internal/api/handlers/ -run 'TestBotHandler_CustomModels_(SendsExplicitCustomHeaders|RejectsInvalidCustomHeaders)' -v`
Expected: FAIL — o header explícito não chega ao upstream e os payloads da denylist retornam 200 em vez de 400. O teste compila.

---

### Task 9: Server test red — `buildCustomAIProvider` repassa `CustomHeaders`

**Depends on:** []

**Files:**
- Modify: `cmd/server/custom_provider_test.go`

**Verify:** `go test -race -count=1 ./cmd/server/ -run TestBuildCustomAIProvider_PassesCustomHeaders -v` — Expected: FAIL (red): o header custom não chega ao HTTP (`got.Get("x-opencode-session")` vazio). O teste deve compilar.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `buildCustomAIProvider`, `entity.Bot` JSON tags, `service.CompletionRequest` (existentes); captura de headers por `chan http.Header` (`-race`).
- Produces: teste red do wiring `bot.Config.CustomHeaders` → `ProviderConfig.CustomHeaders` no HTTP real. Task 23 depende deste teste.

- [ ] **Step 1: Adicionar o teste**

Adicionar ao final de `cmd/server/custom_provider_test.go`:

```go
func TestBuildCustomAIProvider_PassesCustomHeaders(t *testing.T) {
	headersCh := make(chan http.Header, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headersCh <- r.Header.Clone()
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

	payload := map[string]any{
		"provider": "custom",
		"model":    "modelo-1",
		"config": map[string]any{
			"custom_base_url": srv.URL,
			"custom_headers":  map[string]string{"x-opencode-session": "sess-1"},
		},
	}
	raw, err := json.Marshal(payload)
	require.NoError(t, err)
	var bot entity.Bot
	require.NoError(t, json.Unmarshal(raw, &bot))

	provider := buildCustomAIProvider(&bot, true)
	resp, err := provider.Complete(context.Background(), &service.CompletionRequest{
		Model:    "modelo-1",
		Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	require.NoError(t, err)
	assert.Equal(t, "ok", resp.Content)
	got := <-headersCh
	assert.Equal(t, "sess-1", got.Get("x-opencode-session"))
}
```

- [ ] **Step 2: Verificar (vermelho esperado)**

Run: `go test -race -count=1 ./cmd/server/ -run TestBuildCustomAIProvider_PassesCustomHeaders -v`
Expected: FAIL — `got.Get("x-opencode-session")` é `""`.

---

### Task 10: Egress — aplicar headers custom de forma determinística e reservar nomes de transporte

**Depends on:** []

**Files:**
- Create: `internal/egress/custom_headers.go`

**Verify:** `go test -race -count=1 ./internal/egress/ -v` — PASS (regressão da política existente; o comportamento novo é exercitado sobre HTTP nas Tasks 16 e 25 pelos testes red das Tasks 2, 8 e 13).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `http.Header` (stdlib).
- Produces: `egress.SetCustomHeaders(dst http.Header, headers map[string]string)` (Tasks 16 e 25) e `egress.IsTransportHeader(name string) bool` (Task 20). A lista de nomes de transporte cobre `Host`, `Content-Length`, `Transfer-Encoding`, `Connection`, `Keep-Alive`, `Proxy-Connection`, `TE`, `Trailer` e `Upgrade`.

- [ ] **Step 1: Criar o arquivo**

```go
package egress

import (
	"maps"
	"net/http"
	"slices"
	"strings"
)

// IsTransportHeader reports headers reserved for the HTTP transport.
func IsTransportHeader(name string) bool {
	switch strings.ToLower(name) {
	case "host", "content-length", "transfer-encoding", "connection", "keep-alive",
		"proxy-connection", "te", "trailer", "upgrade":
		return true
	default:
		return false
	}
}

// SetCustomHeaders applies additional headers before the caller's fixed
// headers. The lexicographically last spelling wins case collisions.
func SetCustomHeaders(dst http.Header, headers map[string]string) {
	for _, name := range slices.Sorted(maps.Keys(headers)) {
		if !IsTransportHeader(name) {
			dst.Set(name, headers[name])
		}
	}
}
```

- [ ] **Step 2: Verificar**

Run: `go test -race -count=1 ./internal/egress/ -v`
Expected: PASS.

---

## Phase 2: Testes complementares red-first, entity impl, client headers impl e teste red do TestBot

> **Execution:** non-blocking — level 2 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 6 tasks, one subagent each, dispatched as they become available.

### Task 11: Service test red — Create/Update/UpdateConfig com headers

**Depends on:** [5] — ordenada após a Task 5 no mesmo arquivo `internal/application/service/bot_test.go`; reutiliza os helpers de teste da Task 5 e o teste não exige que a Task 20 esteja pronta.

**Files:**
- Modify: `internal/application/service/bot_test.go`

**Verify:** `go test -race -count=1 ./internal/application/service/ -run TestBotService_CustomHeaders_CreateUpdateAndUpdateConfig -v` — Expected: FAIL (red): inputs/configs decodificados de JSON ignoram `CustomHeaders` hoje, então headers válidos não aparecem no config e headers inválidos são aceitos. O teste deve compilar.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `decodeTestJSON`, `createCustomBotInputFromHeaders`, `assertConfigHeaders` (Task 5), `BotServiceImpl.Create/Update/UpdateConfig`, `MockBotRepository`, `newTestBotService` (existentes).
- Produces: helpers `updateBotInputFromJSON`, `seedCustomBotWithStoredHeaders`, `configWithHeaders` e teste red de Create (grava/retorna em claro), Update (nil preserva, mapa substitui, `{}` limpa, inválido rejeita sem alterar) e UpdateConfig (herdado preserva, mapa substitui, `{}` limpa, inválido rejeita). Task 17 é ordenada após esta no mesmo arquivo; Task 20 depende deste teste.

- [ ] **Step 1: Adicionar helpers e teste**

Adicionar ao final de `internal/application/service/bot_test.go`:

```go
func updateBotInputFromJSON(t *testing.T, payload map[string]any) *UpdateBotInput {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal update: %v", err)
	}
	return decodeTestJSON[UpdateBotInput](t, raw)
}

func seedCustomBotWithStoredHeaders(t *testing.T, repo *MockBotRepository) *entity.Bot {
	t.Helper()
	raw := `{"id":"bot-1","tenant_id":"tenant-1","name":"Custom Bot","type":"ai","provider":"custom","model":"modelo-1","status":"inactive","config":{"custom_base_url":"https://api.exemplo.com/v1","custom_api_key":"sk-stored","system_prompt":"","custom_headers":{"x-opencode-session":"sess-saved"}}}`
	var bot entity.Bot
	if err := json.Unmarshal([]byte(raw), &bot); err != nil {
		t.Fatalf("seed bot: %v", err)
	}
	repo.Bots["bot-1"] = &bot
	return &bot
}

func configWithHeaders(t *testing.T, cfg entity.BotConfig, headers map[string]string) entity.BotConfig {
	t.Helper()
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("decode config: %v", err)
	}
	if headers == nil {
		delete(payload, "custom_headers")
	} else {
		payload["custom_headers"] = headers
	}
	outRaw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal config payload: %v", err)
	}
	var out entity.BotConfig
	if err := json.Unmarshal(outRaw, &out); err != nil {
		t.Fatalf("decode config payload: %v", err)
	}
	return out
}

func TestBotService_CustomHeaders_CreateUpdateAndUpdateConfig(t *testing.T) {
	ctx := context.Background()

	t.Run("create stores headers and returns them in clear", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, nil)
		want := map[string]string{"x-opencode-session": "sess-1"}
		bot, err := svc.Create(ctx, createCustomBotInputFromHeaders(t, want))
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		assertConfigHeaders(t, bot, want)
		assertConfigHeaders(t, botRepo.Bots[bot.ID], want)
		raw, err := json.Marshal(bot)
		if err != nil {
			t.Fatalf("marshal bot: %v", err)
		}
		if !strings.Contains(string(raw), "sess-1") {
			t.Fatalf("custom_headers must be returned in clear, got %s", raw)
		}
	})

	t.Run("update nil preserves, non-nil replaces and empty clears", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, nil)
		seedCustomBotWithStoredHeaders(t, botRepo)
		saved := map[string]string{"x-opencode-session": "sess-saved"}

		if _, err := svc.Update(ctx, "bot-1", updateBotInputFromJSON(t, map[string]any{"Name": "Renamed"})); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		assertConfigHeaders(t, botRepo.Bots["bot-1"], saved)

		if _, err := svc.Update(ctx, "bot-1", updateBotInputFromJSON(t, map[string]any{
			"CustomHeaders": map[string]string{"x-other": "v2"},
		})); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		assertConfigHeaders(t, botRepo.Bots["bot-1"], map[string]string{"x-other": "v2"})

		if _, err := svc.Update(ctx, "bot-1", updateBotInputFromJSON(t, map[string]any{
			"CustomHeaders": map[string]string{},
		})); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		assertConfigHeaders(t, botRepo.Bots["bot-1"], nil)
	})

	t.Run("update rejects invalid headers and keeps stored", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, nil)
		seedCustomBotWithStoredHeaders(t, botRepo)
		if _, err := svc.Update(ctx, "bot-1", updateBotInputFromJSON(t, map[string]any{
			"CustomHeaders": map[string]string{"Content-Type": "text/plain"},
		})); !apperrors.IsValidation(err) {
			t.Fatalf("expected validation error, got %v", err)
		}
		assertConfigHeaders(t, botRepo.Bots["bot-1"], map[string]string{"x-opencode-session": "sess-saved"})
	})

	t.Run("update config validates and applies headers", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, nil)
		seedCustomBotWithStoredHeaders(t, botRepo)
		saved := map[string]string{"x-opencode-session": "sess-saved"}

		// The handler builds config from the loaded bot, so absent headers keep
		// the stored map.
		cfg := botRepo.Bots["bot-1"].Config
		cfg.SystemPrompt = "new prompt"
		if err := svc.UpdateConfig(ctx, "bot-1", cfg, nil); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		assertConfigHeaders(t, botRepo.Bots["bot-1"], saved)

		cfg = configWithHeaders(t, botRepo.Bots["bot-1"].Config, map[string]string{"bad name": "v"})
		if err := svc.UpdateConfig(ctx, "bot-1", cfg, nil); !apperrors.IsValidation(err) {
			t.Fatalf("expected validation error, got %v", err)
		}
		assertConfigHeaders(t, botRepo.Bots["bot-1"], saved)

		cfg = configWithHeaders(t, botRepo.Bots["bot-1"].Config, map[string]string{"x-other": "v2"})
		if err := svc.UpdateConfig(ctx, "bot-1", cfg, nil); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		assertConfigHeaders(t, botRepo.Bots["bot-1"], map[string]string{"x-other": "v2"})

		cfg = configWithHeaders(t, botRepo.Bots["bot-1"].Config, map[string]string{})
		if err := svc.UpdateConfig(ctx, "bot-1", cfg, nil); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		assertConfigHeaders(t, botRepo.Bots["bot-1"], nil)
	})
}
```

- [ ] **Step 2: Verificar (vermelho esperado)**

Run: `go test -race -count=1 ./internal/application/service/ -run TestBotService_CustomHeaders_CreateUpdateAndUpdateConfig -v`
Expected: FAIL — headers válidos não aparecem em `custom_headers` no config (asserção de `assertConfigHeaders`) e updates inválidos são aceitos; o teste compila.

---

### Task 12: Handlers test red — UpdateConfig (`PUT /bots/:id/config`) com `custom_headers`

**Depends on:** [7] — ordenada após a Task 7 no mesmo arquivo `internal/api/handlers/bot_custom_config_test.go`; reutiliza os helpers de teste da Task 7.

**Files:**
- Modify: `internal/api/handlers/bot_custom_config_test.go`

**Verify:** `go test -race -count=1 ./internal/api/handlers/ -run TestBotHandler_CustomHeaders_UpdateConfig -v` — Expected: FAIL (red): update config não preserva/substitui/limpa os headers today e rejeições de `Connection` não devolvem 400. O teste deve compilar.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `newSeededCustomHeadersHandler`, `storedBotConfigHeaders` (Task 7), `BotHandler.UpdateConfig`, `newTestContext` (existentes); payloads JSON crus (`map[string]any`) para distinguir chave ausente de `null`.
- Produces: teste red de UpdateConfig: chave ausente preserva, `null` preserva, mapa substitui, `{}` limpa, header de transporte inválido (`cOnNeCtIoN`) rejeita com 400 e mensagem `custom_headers must not set connection` sem alterar o salvo. Task 22 depende deste teste.

- [ ] **Step 1: Adicionar o teste**

Adicionar ao final de `internal/api/handlers/bot_custom_config_test.go`:

```go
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
```

- [ ] **Step 2: Verificar (vermelho esperado)**

Run: `go test -race -count=1 ./internal/api/handlers/ -run TestBotHandler_CustomHeaders_UpdateConfig -v`
Expected: FAIL — `storedBotConfigHeaders` retorna nil nas asserções que esperam mapa, `update config` com header reservado retorna 200 em vez de 400; os asserts de mapa ausente após `{}` passam; o teste compila.

---

### Task 13: Handlers test red — descoberta com `bot_id` (mesmo destino, sobreposição e guardas)

**Depends on:** [8] — ordenada após a Task 8 no mesmo arquivo `internal/api/handlers/bot_custom_models_test.go`; reutiliza `seedDiscoveryBotJSON`/`newDiscoveryCaptureServer`.

**Files:**
- Modify: `internal/api/handlers/bot_custom_models_test.go`

**Verify:** `go test -race -count=1 ./internal/api/handlers/ -run 'TestBotHandler_CustomModels_(BotIDReusesStoredHeadersOnSameDestination|BotIDDoesNotReuseStoredHeadersOnDifferentDestination|StoredHeadersFixedAuthorizationWins)' -v` — Expected: FAIL (red): os cenários de mesmo destino não recebem os headers salvos; os guardas de destino diferente/tokenless e o `Authorization` fixo passam (o teste de `Authorization` fixo também confere o header de sessão salvo no mesmo destino, que falha hoje). O teste deve compilar.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `seedDiscoveryBotJSON`, `newDiscoveryCaptureServer` (Task 8), `BotHandler.CustomModels`, `setupCustomModelsTest`, `newTestContext`, `atomic.Int32` (existentes).
- Produces: testes red de descoberta via `bot_id`: mesmo destino (trailing slash normalizado) reusa salvos com chave vencedora para casing, header de transporte salvo ignorado e `Authorization` fixo; explícitos (inclusive `{}`) têm precedência; mesmo destino com `tokenless` não envia token nem salvos; outro destino sem chave/tokenless → 400 e zero requests; outro destino com tokenless → 200 sem salvos; outro destino com nova `api_key` → sem salvos; headers salvos não sobrescrevem `Authorization` fixo. Task 25 depende deste teste.

- [ ] **Step 1: Adicionar os testes**

Adicionar ao final de `internal/api/handlers/bot_custom_models_test.go`:

```go
func TestBotHandler_CustomModels_BotIDReusesStoredHeadersOnSameDestination(t *testing.T) {
	t.Run("same destination uses stored headers", func(t *testing.T) {
		srv, headersCh := newDiscoveryCaptureServer(t)
		handler, botRepo := setupCustomModelsTest(t)
		seedDiscoveryBotJSON(t, botRepo, srv.URL+"/v1", "sk-stored", map[string]string{
			"X-Opencode-Session": "sess-uppercase",
			"x-opencode-session": "sess-saved",
			"cOnNeCtIoN":         "keep-alive",
		})

		w, c := newTestContext(http.MethodPost, "/ai/custom-models", map[string]any{
			"base_url": srv.URL + "/v1/",
			"bot_id":   "bot-1",
		})
		c.Set("tenant_id", "tenant-1")
		handler.CustomModels(c)
		require.Equal(t, http.StatusOK, w.Code)
		got := <-headersCh
		assert.Equal(t, []string{"sess-saved"}, got.Values("x-opencode-session"))
		// Egress disables keep-alives; only the transport's close is sent.
		assert.Equal(t, []string{"close"}, got.Values("Connection"))
		assert.Equal(t, "Bearer sk-stored", got.Get("Authorization"))
	})

	t.Run("explicit headers override stored", func(t *testing.T) {
		srv, headersCh := newDiscoveryCaptureServer(t)
		handler, botRepo := setupCustomModelsTest(t)
		seedDiscoveryBotJSON(t, botRepo, srv.URL+"/v1", "sk-stored", map[string]string{"x-opencode-session": "sess-saved"})

		w, c := newTestContext(http.MethodPost, "/ai/custom-models", map[string]any{
			"base_url":       srv.URL + "/v1/",
			"bot_id":         "bot-1",
			"custom_headers": map[string]string{"x-opencode-session": "sess-explicit"},
		})
		c.Set("tenant_id", "tenant-1")
		handler.CustomModels(c)
		require.Equal(t, http.StatusOK, w.Code)
		got := <-headersCh
		assert.Equal(t, "sess-explicit", got.Get("x-opencode-session"))
	})

	t.Run("explicit empty headers override stored", func(t *testing.T) {
		srv, headersCh := newDiscoveryCaptureServer(t)
		handler, botRepo := setupCustomModelsTest(t)
		seedDiscoveryBotJSON(t, botRepo, srv.URL+"/v1", "sk-stored", map[string]string{"x-opencode-session": "sess-saved"})

		w, c := newTestContext(http.MethodPost, "/ai/custom-models", map[string]any{
			"base_url":       srv.URL + "/v1/",
			"bot_id":         "bot-1",
			"custom_headers": map[string]string{},
		})
		c.Set("tenant_id", "tenant-1")
		handler.CustomModels(c)
		require.Equal(t, http.StatusOK, w.Code)
		got := <-headersCh
		_, present := got["X-Opencode-Session"]
		assert.False(t, present)
	})

	t.Run("same destination tokenless sends neither token nor stored headers", func(t *testing.T) {
		srv, headersCh := newDiscoveryCaptureServer(t)
		handler, botRepo := setupCustomModelsTest(t)
		seedDiscoveryBotJSON(t, botRepo, srv.URL+"/v1", "sk-stored", map[string]string{"x-opencode-session": "sess-saved"})

		w, c := newTestContext(http.MethodPost, "/ai/custom-models", map[string]any{
			"base_url":  srv.URL + "/v1/",
			"bot_id":    "bot-1",
			"tokenless": true,
		})
		c.Set("tenant_id", "tenant-1")
		handler.CustomModels(c)
		require.Equal(t, http.StatusOK, w.Code)
		got := <-headersCh
		_, present := got["X-Opencode-Session"]
		assert.False(t, present)
		_, authPresent := got["Authorization"]
		assert.False(t, authPresent)
	})
}

func TestBotHandler_CustomModels_BotIDDoesNotReuseStoredHeadersOnDifferentDestination(t *testing.T) {
	seed := map[string]string{"x-opencode-session": "sess-saved"}

	t.Run("different destination without key and without tokenless is rejected without upstream call", func(t *testing.T) {
		var altHits atomic.Int32
		alt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			altHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
		}))
		defer alt.Close()
		handler, botRepo := setupCustomModelsTest(t)
		seedDiscoveryBotJSON(t, botRepo, "https://api.exemplo.com/v1", "sk-stored", seed)

		w, c := newTestContext(http.MethodPost, "/ai/custom-models", map[string]any{
			"base_url": alt.URL + "/v1",
			"bot_id":   "bot-1",
		})
		c.Set("tenant_id", "tenant-1")
		handler.CustomModels(c)
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Zero(t, altHits.Load())
		assert.NotContains(t, w.Body.String(), "sess-saved")
	})

	t.Run("different destination with tokenless sends no stored headers", func(t *testing.T) {
		alt, altHeadersCh := newDiscoveryCaptureServer(t)
		handler, botRepo := setupCustomModelsTest(t)
		seedDiscoveryBotJSON(t, botRepo, "https://api.exemplo.com/v1", "sk-stored", seed)

		w, c := newTestContext(http.MethodPost, "/ai/custom-models", map[string]any{
			"base_url":  alt.URL + "/v1",
			"bot_id":    "bot-1",
			"tokenless": true,
		})
		c.Set("tenant_id", "tenant-1")
		handler.CustomModels(c)
		require.Equal(t, http.StatusOK, w.Code)
		got := <-altHeadersCh
		_, present := got["X-Opencode-Session"]
		assert.False(t, present)
		_, authPresent := got["Authorization"]
		assert.False(t, authPresent)
	})

	t.Run("different destination with new api key sends no stored headers", func(t *testing.T) {
		alt, altHeadersCh := newDiscoveryCaptureServer(t)
		handler, botRepo := setupCustomModelsTest(t)
		seedDiscoveryBotJSON(t, botRepo, "https://api.exemplo.com/v1", "sk-stored", seed)

		w, c := newTestContext(http.MethodPost, "/ai/custom-models", map[string]any{
			"base_url": alt.URL + "/v1",
			"bot_id":   "bot-1",
			"api_key":  "sk-new-destination",
		})
		c.Set("tenant_id", "tenant-1")
		handler.CustomModels(c)
		require.Equal(t, http.StatusOK, w.Code)
		got := <-altHeadersCh
		_, present := got["X-Opencode-Session"]
		assert.False(t, present)
		assert.Equal(t, "Bearer sk-new-destination", got.Get("Authorization"))
	})
}

func TestBotHandler_CustomModels_StoredHeadersFixedAuthorizationWins(t *testing.T) {
	srv, headersCh := newDiscoveryCaptureServer(t)
	handler, botRepo := setupCustomModelsTest(t)
	seedDiscoveryBotJSON(t, botRepo, srv.URL, "sk-stored", map[string]string{
		"x-opencode-session": "sess-saved",
		"Authorization":      "Bearer saved",
	})

	w, c := newTestContext(http.MethodPost, "/ai/custom-models", map[string]any{
		"base_url": srv.URL,
		"bot_id":   "bot-1",
	})
	c.Set("tenant_id", "tenant-1")
	handler.CustomModels(c)
	require.Equal(t, http.StatusOK, w.Code)
	got := <-headersCh
	assert.Equal(t, "Bearer sk-stored", got.Get("Authorization"))
	assert.Equal(t, "sess-saved", got.Get("x-opencode-session"))
}
```

- [ ] **Step 2: Verificar (vermelho esperado)**

Run: `go test -race -count=1 ./internal/api/handlers/ -run 'TestBotHandler_CustomModels_(BotIDReusesStoredHeadersOnSameDestination|BotIDDoesNotReuseStoredHeadersOnDifferentDestination|StoredHeadersFixedAuthorizationWins)' -v`
Expected: FAIL — `same destination uses stored headers`, `explicit headers override stored` e `StoredHeadersFixedAuthorizationWins` não recebem os headers salvos (ex.: `sess-saved`); guardas de `Connection: close`, mapa explícito vazio, destino diferente/tokenless, nova `api_key` e `Authorization` fixo passam.

---

### Task 14: OpenAI client test red — tipo de mídia JSON declarado e BOM aparente no erro upstream

**Depends on:** [3] — ordenada após a Task 3 no mesmo arquivo `internal/adapters/ai/openai/custom_provider_test.go`; reutiliza imports e helpers da Task 3.

**Files:**
- Modify: `internal/adapters/ai/openai/custom_provider_test.go`

**Verify:** `go test -race -count=1 ./internal/adapters/ai/openai/ -run 'TestCustomErrorBodyMediaType' -v` — Expected: FAIL (red): o erro atual é só `API error (<status>)`; mesmo após a base da Task 19 (heurística por primeiro byte), os três casos continuam vermelhos porque a resposta declara JSON mas não começa em `{`/`[`/`"` (BOM/texto) ou é BOM seguido de JSON sem tipo declarado (`text/plain`), tratada como texto. O teste deve compilar.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `NewProvider`, `ProviderConfig`, `service.CompletionRequest`, `httptest`/`assert`/`require` (existentes).
- Produces: testes red de resposta com `Content-Type` JSON declarado (`application/json`, `application/json; charset=utf-8`, `application/problem+json`): corpo com BOM + credencial JSON-escapada vira `[redacted]` sem vazar a credencial nem a forma escapada; corpo declarado JSON não parseável (`gateway unavailable`) vira `[redacted]`; corpo BOM + credencial JSON-escapada com `Content-Type: text/plain; charset=utf-8` (sem tipo JSON declarado) também vira `[redacted]`. Task 21 depende deste teste.

- [ ] **Step 1: Adicionar os testes**

Adicionar ao final de `internal/adapters/ai/openai/custom_provider_test.go`:

```go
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
```

- [ ] **Step 2: Verificar (vermelho esperado)**

Run: `go test -race -count=1 ./internal/adapters/ai/openai/ -run 'TestCustomErrorBodyMediaType' -v`
Expected: FAIL — o erro atual não contém `: [redacted]`; na base da Task 19 os três testes seguem falhando (BOM declarado JSON, texto declarado JSON e BOM seguido de JSON com `text/plain` são tratados como texto e ecoados no erro). O teste compila.

---

### Task 15: Entity — campo `CustomHeaders` em `BotConfig`

**Depends on:** [1] — consome o teste red da Task 1.

**Files:**
- Modify: `internal/domain/entity/bot.go`

**Verify:** `go test -race -count=1 ./internal/domain/entity/ -run TestBot_ -v` — PASS (testes existentes + `TestBot_ConfigCustomHeadersJSONRoundTrip` verde).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: teste red da Task 1.
- Produces: `entity.BotConfig.CustomHeaders map[string]string` com tag `json:"custom_headers,omitempty"`. Tasks 20, 22, 23 e 25 dependem deste nome.

- [ ] **Step 1: Adicionar o campo**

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

- [ ] **Step 2: Verificar**

Run: `go test -race -count=1 ./internal/domain/entity/ -run TestBot_ -v`
Expected: PASS.

---

### Task 16: OpenAI client — receber e aplicar headers custom com fixos vencendo

**Depends on:** [2, 10] — consome o teste red da Task 2 e `egress.SetCustomHeaders` da Task 10.

**Files:**
- Modify: `internal/adapters/ai/openai/client.go`

**Verify:** `go test -race -count=1 ./internal/adapters/ai/openai/ -run 'TestClient_(CustomHeaders|WithoutCustomHeaders)' -v` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: teste red da Task 2; `http.Request` (stdlib) e `egress.SetCustomHeaders` (Task 10).
- Produces: `ClientConfig.CustomHeaders map[string]string`, campo `Client.customHeaders map[string]string`, `NewClient` armazena `config.CustomHeaders`, `setHeaders` aplica custom primeiro e depois fixos (`Content-Type`, `Authorization`, `OpenAI-Organization`), com `Authorization` removido em endpoint custom tokenless. Task 18 usa o contrato; Tasks 19 e 21 alteram o mesmo arquivo; Task 23 consome o repasse via Task 18.

- [ ] **Step 1: Campo na struct `Client`**

Adicionar `customHeaders map[string]string` logo após `customEndpoint bool`:

```go
	customEndpoint bool
	customHeaders  map[string]string
	mu             sync.RWMutex
```

- [ ] **Step 2: Campo em `ClientConfig` e armazenamento em `NewClient`**

Em `ClientConfig`, após `AllowLocalEndpoints bool`, adicionar:

```go
	CustomHeaders       map[string]string
```

No literal de retorno de `NewClient`, adicionar após `customEndpoint: config.CustomEndpoint,`:

```go
		customHeaders:  config.CustomHeaders,
```

- [ ] **Step 3: `setHeaders` com precedência dos fixos**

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
```

- [ ] **Step 4: Verificar**

Run: `go test -race -count=1 ./internal/adapters/ai/openai/ -run 'TestClient_(CustomHeaders|WithoutCustomHeaders)' -v`
Expected: PASS.

---

## Phase 3: Teste red do TestBot, provider impl, sanitização base impl e service headers impl

> **Execution:** non-blocking — level 3 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 4 tasks, one subagent each, dispatched as they become available.

### Task 17: Service test red — `TestBot` propaga diagnóstico sanitizado só do custom

**Depends on:** [11] — ordenada após a Task 11 no mesmo arquivo `internal/application/service/bot_test.go`; o teste não exige que a Task 24 esteja pronta.

**Files:**
- Modify: `internal/application/service/bot_test.go`

**Verify:** `go test -race -count=1 ./internal/application/service/ -run TestBotService_TestBot_CustomUpstreamDiagnostic -v` — Expected: FAIL (red): hoje `TestBot` devolve `AI generation failed` sem o diagnóstico; o subteste de erro genérico passa. O teste deve compilar.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `BotServiceImpl.TestBot`, `NewAIProviderFactory`, `SetCustomProviderBuilder`, `apperrors.GetAppError`; usa `testBotErrorProvider` local para injetar o erro com `SanitizedUpstreamDiagnostic() string`.
- Produces: teste red do contrato de `TestBot`: diagnóstico sanitizado de erro tipado custom aparece em `AppError.Message` (`AI generation failed: <diagnóstico>`); erro genérico mantém `AI generation failed`. Task 24 depende deste teste.

- [ ] **Step 1: Adicionar tipos e teste**

Adicionar ao final de `internal/application/service/bot_test.go`:

```go
type customDiagnosticError struct {
	diagnostic string
}

func (e *customDiagnosticError) Error() string                       { return e.diagnostic }
func (e *customDiagnosticError) SanitizedUpstreamDiagnostic() string { return e.diagnostic }

type testBotErrorProvider struct {
	err error
}

func (p *testBotErrorProvider) Name() entity.AIProviderType { return entity.AIProviderCustom }
func (p *testBotErrorProvider) Models() []string            { return nil }
func (p *testBotErrorProvider) DefaultModel() string        { return "" }
func (p *testBotErrorProvider) Complete(context.Context, *CompletionRequest) (*CompletionResponse, error) {
	return nil, p.err
}
func (p *testBotErrorProvider) Embed(context.Context, *EmbeddingRequest) (*EmbeddingResponse, error) {
	return nil, nil
}
func (p *testBotErrorProvider) ClassifyIntent(context.Context, *IntentClassificationRequest) (*entity.IntentResult, error) {
	return nil, nil
}
func (p *testBotErrorProvider) AnalyzeSentiment(context.Context, *SentimentAnalysisRequest) (*entity.SentimentResult, error) {
	return nil, nil
}
func (p *testBotErrorProvider) IsAvailable() bool { return true }

func TestBotService_TestBot_CustomUpstreamDiagnostic(t *testing.T) {
	ctx := context.Background()
	newSvc := func(t *testing.T, providerErr error) *BotServiceImpl {
		t.Helper()
		botRepo := NewMockBotRepository()
		bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
		bot.ID = "bot-1"
		bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
		botRepo.Bots["bot-1"] = bot
		factory := NewAIProviderFactory()
		svc := newTestBotService(botRepo, nil, factory)
		SetCustomProviderBuilder(func(*entity.Bot) AIProvider {
			return &testBotErrorProvider{err: providerErr}
		})
		t.Cleanup(func() { SetCustomProviderBuilder(nil) })
		return svc
	}

	t.Run("propagates sanitized custom upstream diagnostic", func(t *testing.T) {
		diagnostic := `API error (400): {"type":"error","error":{"type":"MissingSessionID"}}`
		svc := newSvc(t, &customDiagnosticError{diagnostic: diagnostic})
		_, err := svc.TestBot(ctx, "bot-1", "hi")
		appErr := apperrors.GetAppError(err)
		if appErr == nil {
			t.Fatalf("expected AppError, got %v", err)
		}
		if appErr.Message != "AI generation failed: "+diagnostic {
			t.Fatalf("expected diagnostic in message, got %q", appErr.Message)
		}
	})

	t.Run("keeps generic errors hidden", func(t *testing.T) {
		svc := newSvc(t, fmt.Errorf("internal secret detail"))
		_, err := svc.TestBot(ctx, "bot-1", "hi")
		appErr := apperrors.GetAppError(err)
		if appErr == nil {
			t.Fatalf("expected AppError, got %v", err)
		}
		if appErr.Message != "AI generation failed" {
			t.Fatalf("generic errors must stay hidden, got %q", appErr.Message)
		}
	})
}
```

- [ ] **Step 2: Verificar (vermelho esperado)**

Run: `go test -race -count=1 ./internal/application/service/ -run TestBotService_TestBot_CustomUpstreamDiagnostic -v`
Expected: FAIL — subteste de diagnóstico falha porque `appErr.Message` é `AI generation failed`; o genérico passa.

---

### Task 18: OpenAI provider — repassar `CustomHeaders` ao client

**Depends on:** [16, 4] — consome `ClientConfig.CustomHeaders` (Task 16) e o teste red da Task 4.

**Files:**
- Modify: `internal/adapters/ai/openai/provider.go`

**Verify:** `go test -race -count=1 ./internal/adapters/ai/openai/ -run 'TestNewProvider_CustomHeaders|TestProvider_Complete_CustomEndpointWithAndWithoutToken' -v` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `ClientConfig.CustomHeaders` (Task 16), teste red da Task 4.
- Produces: `ProviderConfig.CustomHeaders map[string]string`; `NewProvider` copia para `ClientConfig`. Task 23 depende deste campo.

- [ ] **Step 1: Adicionar o campo e repassar**

Em `ProviderConfig`, após `AllowLocalEndpoints bool`, adicionar:

```go
	CustomHeaders       map[string]string
```

No literal `clientConfig := &ClientConfig{ ... }` de `NewProvider`, adicionar após `AllowLocalEndpoints: config.AllowLocalEndpoints,`:

```go
		CustomHeaders:       config.CustomHeaders,
```

- [ ] **Step 2: Verificar**

Run: `go test -race -count=1 ./internal/adapters/ai/openai/ -run 'TestNewProvider_CustomHeaders|TestProvider_Complete_CustomEndpointWithAndWithoutToken' -v`
Expected: PASS.

---

### Task 19: OpenAI client — `CustomAPIError` e corpo de erro sanitizado base em `postCustom`

**Depends on:** [16, 3] — serializada após a Task 16 no mesmo arquivo `client.go`; consome o teste red da Task 3.

**Files:**
- Modify: `internal/adapters/ai/openai/client.go`

**Verify:** `go test -race -count=1 ./internal/adapters/ai/openai/ -run 'TestProvider_Complete_(UpstreamError|CustomUpstreamDiagnostic)' -v` — PASS (testes de erro da Task 3 verdes; os testes de tipo de mídia/BOM da Task 14 continuam vermelhos e são cobertos pela Task 21).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `c.apiKey` (normalizado no `NewClient`), `io`, `strings`, `encoding/json` (já importados), teste red da Task 3.
- Produces: `openai.CustomAPIError{StatusCode int, Body string}` com `Error() string` (`API error (<status>): <body>`) e `SanitizedUpstreamDiagnostic() string`; constantes `maxCustomErrorBodyBytes = 4096`, `maxCustomErrorBodyRunes = 512`, `redactedCredential = "[redacted]"`; `(*Client).customErrorBody(io.Reader) string` e `scanJSONStringsForCredential(msg, apiKey string) (found, ok bool)` com heurística de primeiro byte + `json.Valid`; `postCustom` retorna `*CustomAPIError` no status != 200. Task 21 estende a decisão de JSON com tipo de mídia e BOM aparente; Task 24 depende do método `SanitizedUpstreamDiagnostic`.

- [ ] **Step 1: Import e constantes**

Adicionar `"unicode/utf8"` ao bloco de imports (após `"sync"`). Após as constantes `defaultBaseURL`, `defaultTimeout`, `defaultMaxRetries`, adicionar:

```go
// maxCustomErrorBodyBytes caps how much of a custom endpoint error response is
// read; maxCustomErrorBodyRunes caps the message surfaced in the error.
const (
	maxCustomErrorBodyBytes = 4096
	maxCustomErrorBodyRunes = 512
	redactedCredential      = "[redacted]"
)
```

- [ ] **Step 2: Tipo de erro e uso em `postCustom`**

Após a struct `APIError` (antes de `CreateChatCompletion`), inserir:

```go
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
```

Em `postCustom`, substituir:

```go
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("API error (%d)", resp.StatusCode)
	}
```

por:

```go
	if resp.StatusCode != http.StatusOK {
		return &CustomAPIError{StatusCode: resp.StatusCode, Body: c.customErrorBody(resp.Body)}
	}
```

- [ ] **Step 3: Adicionar os helpers de sanitização base**

Logo após o final de `postCustom` (antes de `maxCustomScanDepth`), inserir:

```go
// customErrorBody discards an uncertain read or incomplete JSON before
// publishing the body: redacting a full credential cannot hide a fragment.
func (c *Client) customErrorBody(r io.Reader) string {
	data, err := io.ReadAll(io.LimitReader(r, maxCustomErrorBodyBytes))
	// At the cap, LimitReader cannot tell whether the upstream body ended.
	if err != nil || len(data) == maxCustomErrorBodyBytes {
		return redactedCredential
	}
	msg := string(data)
	if c.apiKey != "" {
		msg = strings.ReplaceAll(msg, c.apiKey, redactedCredential)
	}
	found, ok := scanJSONStringsForCredential(msg, c.apiKey)
	if !ok || found {
		return redactedCredential
	}
	if utf8.RuneCountInString(msg) > maxCustomErrorBodyRunes {
		msg = string([]rune(msg)[:maxCustomErrorBodyRunes])
	}
	return msg
}

// scanJSONStringsForCredential decodes every JSON string value in msg and
// reports whether any of them contains apiKey after unescaping. ok is false
// when msg looks like JSON but cannot be decoded completely (malformed or
// truncated), so the caller can fall back to a fixed placeholder.
func scanJSONStringsForCredential(msg, apiKey string) (found, ok bool) {
	trimmed := strings.TrimSpace(msg)
	if trimmed == "" || (trimmed[0] != '{' && trimmed[0] != '[' && trimmed[0] != '"') {
		return false, true
	}
	// Token may end with EOF even with unclosed objects or arrays.
	if !json.Valid([]byte(msg)) {
		return false, false
	}
	if apiKey == "" {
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
		if s, isString := tok.(string); isString && strings.Contains(s, apiKey) {
			return true, true
		}
	}
}
```

- [ ] **Step 4: Verificar**

Run: `go test -race -count=1 ./internal/adapters/ai/openai/ -run 'TestProvider_Complete_(UpstreamError|CustomUpstreamDiagnostic)' -v`
Expected: PASS — inclui `NeverReflectsToken` atualizado, escape JSON, fallback para JSON incompleto sem credencial, truncamento multibyte, fallback no teto de 4096 bytes, fallback sem publicar fragmento na falha de leitura (status preservado) e `errors.As` no diagnóstico. Os testes `TestCustomErrorBodyMediaType*` da Task 14 não entram nesse filtro e ficam para a Task 21.

---

### Task 20: Service — `ValidateCustomHeadersInput`, inputs e create/update/config

**Depends on:** [15, 11, 10] — consome `entity.BotConfig.CustomHeaders` (Task 15), o teste red da Task 11 e `egress.IsTransportHeader` (Task 10).

**Files:**
- Modify: `internal/application/service/bot.go`

**Verify:** `go test -race -count=1 ./internal/application/service/ -run TestBotService_CustomHeaders -v` — PASS (validação da Task 5 e create/update/config da Task 11 verdes).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `entity.BotConfig.CustomHeaders` (Task 15), `egress.IsTransportHeader` (Task 10), `errors.New(errors.ErrCodeBadRequest, ...)`, `strings`, `utf8` (já importados), testes red das Tasks 5 e 11.
- Produces: constantes `maxCustomHeadersCount = 10`, `maxCustomHeaderNameLength = 64`, `maxCustomHeaderValueLength = 4096`; `ValidateCustomHeadersInput(headers map[string]string) error` (denylist case-insensitive Authorization/Content-Type + `egress.IsTransportHeader`); `CreateBotInput.CustomHeaders map[string]string`; `UpdateBotInput.CustomHeaders map[string]string` (nil preserva, não nil substitui); Create/Update/UpdateConfig validam e aplicam. Tasks 22 (mesmo arquivo), 23 e 25 dependem desses nomes.

- [ ] **Step 1: Inputs e create/update/config**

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

- [ ] **Step 2: Constantes e validação**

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
// provider. A nil or empty map is valid and means no extra headers. Headers
// reserved by the client or transport are rejected, names
// must be HTTP tokens of at most maxCustomHeaderNameLength characters and
// values must be free of control bytes and at most maxCustomHeaderValueLength
// characters (empty values are allowed).
func ValidateCustomHeadersInput(headers map[string]string) error {
	if len(headers) > maxCustomHeadersCount {
		return errors.New(errors.ErrCodeBadRequest, "custom_headers must contain at most 10 headers")
	}
	for name, value := range headers {
		if strings.EqualFold(name, "Authorization") || strings.EqualFold(name, "Content-Type") || egress.IsTransportHeader(name) {
			return errors.New(errors.ErrCodeBadRequest, "custom_headers must not set "+strings.ToLower(name))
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

- [ ] **Step 3: Verificar**

Run: `go test -race -count=1 ./internal/application/service/ -run TestBotService_CustomHeaders -v`
Expected: PASS.

---

## Phase 4: Sanitização por tipo de mídia/BOM, handlers CRUD/godoc e server main

> **Execution:** non-blocking — level 4 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 3 tasks, one subagent each, dispatched as they become available.

### Task 21: OpenAI client — validação JSON por tipo de mídia declarado e BOM aparente (BOM/JSON inválido → `[redacted]`)

**Depends on:** [19, 14] — serializada após a Task 19 no mesmo arquivo `client.go`; consome o teste red da Task 14.

**Files:**
- Modify: `internal/adapters/ai/openai/client.go`

**Verify:** `go test -race -count=1 ./internal/adapters/ai/openai/ -run 'TestCustomErrorBodyMediaType|TestProvider_Complete_(UpstreamError|CustomUpstreamDiagnostic)' -v` — PASS (testes de tipo de mídia/BOM da Task 14 e todos os testes de erro das Tasks 3 verdes, incluindo `text/plain` + BOM seguido de JSON).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: helpers da Task 19 (`customErrorBody`, `scanJSONStringsForCredential`, constantes), teste red da Task 14.
- Produces: `(*Client).customErrorBody(contentType string, r io.Reader) string`; `isJSONMediaType(contentType string) bool` (`*/json` ou sufixo `+json`, ignorando parâmetros); `scanJSONStringsForCredential(msg, apiKey string, jsonDeclared bool)` que valida com `json.Valid` sempre que o tipo de mídia declara JSON (independentemente do primeiro byte) ou quando, após remover espaços e um BOM UTF-8 opcional (`\xef\xbb\xbf`), o primeiro byte inicia JSON aparente (`{`, `[` ou `"`), usando `[redacted]` como fallback quando `json.Valid` falha (BOM, malformado, truncado); `postCustom` passa `resp.Header.Get("Content-Type")`.

- [ ] **Step 1: Passar o `Content-Type` em `postCustom`**

Substituir:

```go
	if resp.StatusCode != http.StatusOK {
		return &CustomAPIError{StatusCode: resp.StatusCode, Body: c.customErrorBody(resp.Body)}
	}
```

por:

```go
	if resp.StatusCode != http.StatusOK {
		return &CustomAPIError{
			StatusCode: resp.StatusCode,
			Body:       c.customErrorBody(resp.Header.Get("Content-Type"), resp.Body),
		}
	}
```

- [ ] **Step 2: Substituir os helpers de sanitização**

Substituir o bloco de `customErrorBody` e `scanJSONStringsForCredential` por:

```go
// customErrorBody discards an uncertain read or unverifiable JSON before
// publishing the body: redacting a full credential cannot hide a fragment.
func (c *Client) customErrorBody(contentType string, r io.Reader) string {
	data, err := io.ReadAll(io.LimitReader(r, maxCustomErrorBodyBytes))
	// At the cap, LimitReader cannot tell whether the upstream body ended.
	if err != nil || len(data) == maxCustomErrorBodyBytes {
		return redactedCredential
	}
	msg := string(data)
	if c.apiKey != "" {
		msg = strings.ReplaceAll(msg, c.apiKey, redactedCredential)
	}
	found, ok := scanJSONStringsForCredential(msg, c.apiKey, isJSONMediaType(contentType))
	if !ok || found {
		return redactedCredential
	}
	if utf8.RuneCountInString(msg) > maxCustomErrorBodyRunes {
		msg = string([]rune(msg)[:maxCustomErrorBodyRunes])
	}
	return msg
}

// isJSONMediaType reports whether contentType declares a JSON media type
// (a */json type or a structured +json suffix), ignoring parameters.
func isJSONMediaType(contentType string) bool {
	mediaType := strings.ToLower(strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0]))
	return strings.HasSuffix(mediaType, "/json") || strings.HasSuffix(mediaType, "+json")
}

// scanJSONStringsForCredential decodes every JSON string value in msg and
// reports whether any of them contains apiKey after unescaping. A body is
// treated as JSON when the response declares a JSON media type or when, after
// trimming spaces and an optional UTF-8 BOM, its first byte starts a JSON
// object, array or string; ok is false when such a body is not a complete JSON
// document (malformed, truncated or carrying a BOM), so the caller falls back
// to a fixed placeholder.
func scanJSONStringsForCredential(msg, apiKey string, jsonDeclared bool) (found, ok bool) {
	trimmed := strings.TrimSpace(msg)
	trimmed = strings.TrimPrefix(trimmed, "\xef\xbb\xbf")
	trimmed = strings.TrimSpace(trimmed)
	looksJSON := trimmed != "" && (trimmed[0] == '{' || trimmed[0] == '[' || trimmed[0] == '"')
	if !jsonDeclared && !looksJSON {
		return false, true
	}
	// Token may end with EOF even with unclosed objects or arrays; a BOM is
	// rejected here even when the media type declares JSON.
	if !json.Valid([]byte(msg)) {
		return false, false
	}
	if apiKey == "" {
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
		if s, isString := tok.(string); isString && strings.Contains(s, apiKey) {
			return true, true
		}
	}
}
```

- [ ] **Step 3: Verificar**

Run: `go test -race -count=1 ./internal/adapters/ai/openai/ -run 'TestCustomErrorBodyMediaType|TestProvider_Complete_(UpstreamError|CustomUpstreamDiagnostic)' -v`
Expected: PASS — inclui BOM + credencial escapada com `application/json`, `application/json; charset=utf-8` e `application/problem+json` → `[redacted]`, JSON declarado não parseável → `[redacted]`, BOM + credencial escapada sem tipo JSON declarado (`text/plain; charset=utf-8`) → `[redacted]`, e todos os testes de erro/limite/leitura/diagnóstico das Tasks 3 e 19.

---

### Task 22: Handlers — payloads e handlers de Create/Update/UpdateConfig + godoc (denylist ampliada)

**Depends on:** [15, 20, 7, 12] — consome `entity.BotConfig.CustomHeaders` (Task 15), `service.ValidateCustomHeadersInput` e campos `CustomHeaders` de `CreateBotInput`/`UpdateBotInput` (Task 20) e os testes red das Tasks 7 e 12.

**Files:**
- Modify: `internal/api/handlers/bot.go`

**Verify:** `go test -race -count=1 ./internal/api/handlers/ -run 'TestBotHandler_(CustomHeaders|Update|UpdateConfig)' -v` — PASS (novos testes das Tasks 7 e 12 verdes + existentes de Update/UpdateConfig).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `service.ValidateCustomHeadersInput`, `CreateBotInput.CustomHeaders`, `UpdateBotInput.CustomHeaders` (Task 20), `entity.BotConfig.CustomHeaders` (Task 15), testes das Tasks 7 e 12.
- Produces: `CreateBotRequest`/`UpdateBotRequest`/`UpdateBotConfigRequest` com `CustomHeaders map[string]string json:"custom_headers"`; handlers Create/Update/UpdateConfig repassam/validam via service (UpdateConfig herda `config := bot.Config` do bot carregado e substitui quando `req.CustomHeaders != nil`); godoc de `Create`, `Update` e `UpdateConfig` documentando a denylist ampliada, formato/limites e semântica ausente/`null` vs `{}` (em `Update`/`UpdateConfig`). Task 25 altera o mesmo arquivo.

- [ ] **Step 1: Structs de request**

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

- [ ] **Step 2: Handlers Create, Update e UpdateConfig**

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

- [ ] **Step 3: Godoc dos handlers que documentam os payloads**

Em `Create` godoc, substituir:

```go
// @Description  Create a new AI bot
```

por:

```go
// @Description  Create a new AI bot. For provider custom, custom_headers are optional additional HTTP headers. Names are rejected case-insensitively when reserved by the client or transport (Authorization, Content-Type, Host, Content-Length, Transfer-Encoding, Connection, Keep-Alive, Proxy-Connection, TE, Trailer, Upgrade); headers must also pass HTTP token/value format and limits (name <= 64 characters, value without control characters and <= 4096 characters, at most 10 headers).
```

Em `Update` godoc, substituir:

```go
// @Description  Update a bot's basic properties
```

por:

```go
// @Description  Update a bot's basic properties. For custom bots, custom_headers absent or null preserves the stored headers, a map (including {}) replaces them, and supplied headers are validated with the same denylist (Authorization, Content-Type, Host, Content-Length, Transfer-Encoding, Connection, Keep-Alive, Proxy-Connection, TE, Trailer, Upgrade), name/value format and limits as on create.
```

Em `UpdateConfig` godoc, substituir:

```go
// @Description  Update a bot's advanced configuration including prompts, escalation rules, and working hours
```

por:

```go
// @Description  Update a bot's advanced configuration including prompts, escalation rules, and working hours. custom_headers absent or null preserves the stored headers, a map (including {}) replaces them, and supplied headers are validated with the same denylist (Authorization, Content-Type, Host, Content-Length, Transfer-Encoding, Connection, Keep-Alive, Proxy-Connection, TE, Trailer, Upgrade), name/value format and limits as on create.
```

- [ ] **Step 4: Verificar**

Run: `go test -race -count=1 ./internal/api/handlers/ -run 'TestBotHandler_(CustomHeaders|Update|UpdateConfig)' -v`
Expected: PASS.

---

### Task 23: Server — `buildCustomAIProvider` repassa `CustomHeaders`

**Depends on:** [15, 18, 9] — consome `entity.BotConfig.CustomHeaders` (Task 15), `ProviderConfig.CustomHeaders` (Task 18) e o teste red da Task 9.

**Files:**
- Modify: `cmd/server/main.go`

**Verify:** `go test -race -count=1 ./cmd/server/ -run 'Test(BuildCustomAIProvider_PassesCustomHeaders|CustomProviderFactory_RealHTTP)' -v` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `entity.BotConfig.CustomHeaders` (Task 15), `openai.ProviderConfig.CustomHeaders` (Task 18), teste red da Task 9.
- Produces: `buildCustomAIProvider` passa `CustomHeaders: bot.Config.CustomHeaders`.

- [ ] **Step 1: Repassar o mapa**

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

- [ ] **Step 2: Verificar**

Run: `go test -race -count=1 ./cmd/server/ -run 'Test(BuildCustomAIProvider_PassesCustomHeaders|CustomProviderFactory_RealHTTP)' -v`
Expected: PASS.

---

## Phase 5: TestBot impl e descoberta de modelos com headers

> **Execution:** non-blocking — level 5 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free. 2 tasks, one subagent each, dispatched as they become available.

### Task 24: Service — `TestBot` propaga e registra diagnóstico sanitizado custom

**Depends on:** [20, 19, 17, 6, 21] — serializada após a Task 20 no mesmo arquivo `bot.go`; consome o contrato de diagnóstico da Task 19, a sanitização completa por tipo de mídia/BOM da Task 21 (aprovada e commitada antes de publicar o diagnóstico) e os testes red da Task 17 (service) e da Task 6 (handlers `POST /bots/:id/test`).

**Files:**
- Modify: `internal/application/service/bot.go`

**Verify:**
Run: `go test -race -count=1 ./internal/application/service/ -run 'TestBotService_(CustomHeaders|TestBot)|TestBotForTenantWrappers' -v` — PASS.
Run: `go test -race -count=1 ./internal/api/handlers/ -run TestBotHandler_Test_CustomUpstreamDiagnostic -v` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: erro provider que implementa `interface{ SanitizedUpstreamDiagnostic() string }` (Task 19), `logger`/`zap` (existentes), testes das Tasks 17 e 6.
- Produces: `TestBot` detecta o diagnóstico via `stderrors.As`, chama `logger.Error("custom AI provider request failed", zap.String("bot_id", bot.ID), zap.String("diagnostic", diagnostic))` e retorna `errors.Wrap(err, errors.ErrCodeInternal, "AI generation failed: "+diagnostic)`; demais erros mantêm `AI generation failed`. `RespondError` inalterado.

- [ ] **Step 1: Imports**

Adicionar ao bloco de imports de `internal/application/service/bot.go`:

```go
	stderrors "errors"
```

e, no grupo de terceiros (junto de `github.com/msgfy/linktor/internal/egress`):

```go
	"github.com/msgfy/linktor/pkg/logger"
	"go.uber.org/zap"
```

- [ ] **Step 2: Propagar e registrar o diagnóstico em `TestBot`**

Em `TestBot`, substituir:

```go
	if err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "AI generation failed")
	}
```

por:

```go
	if err != nil {
		// Only the custom provider's sanitized upstream diagnostic (credential
		// redacted, truncated) is logged and surfaced in the bot test response.
		// Generic provider errors keep the generic message so internal details
		// are not exposed.
		var upstream interface{ SanitizedUpstreamDiagnostic() string }
		if stderrors.As(err, &upstream) {
			diagnostic := upstream.SanitizedUpstreamDiagnostic()
			logger.Error("custom AI provider request failed", zap.String("bot_id", bot.ID), zap.String("diagnostic", diagnostic))
			return nil, errors.Wrap(err, errors.ErrCodeInternal, "AI generation failed: "+diagnostic)
		}
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "AI generation failed")
	}
```

- [ ] **Step 3: Verificar**

Run: `go test -race -count=1 ./internal/application/service/ -run 'TestBotService_(CustomHeaders|TestBot)|TestBotForTenantWrappers' -v`
Expected: PASS.

Run: `go test -race -count=1 ./internal/api/handlers/ -run TestBotHandler_Test_CustomUpstreamDiagnostic -v`
Expected: PASS.

---

### Task 25: Handlers — descoberta `CustomModels`/`fetchCustomModels` com headers e godoc

**Depends on:** [22, 8, 13] — serializada após a Task 22 no mesmo arquivo `bot.go`; consome os testes red das Tasks 8 e 13 e `egress.SetCustomHeaders` (Task 10, já ordenada via Task 20 → Task 22).

**Files:**
- Modify: `internal/api/handlers/bot.go`

**Verify:** `go test -race -count=1 ./internal/api/handlers/ -run TestBotHandler_CustomModels -v` — PASS (novos testes das Tasks 8 e 13 verdes + existentes de `CustomModels`).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `service.ValidateCustomHeadersInput` (Task 20), `CustomModelsRequest`/`CustomModels`/`fetchCustomModels` (existentes), `egress.SetCustomHeaders` (Task 10 via Task 22), testes das Tasks 8 e 13.
- Produces: `CustomModelsRequest.CustomHeaders map[string]string json:"custom_headers"`; validação de headers explícitos via `ValidateCustomHeadersInput` (400); resolução explícito > salvos no ramo `bot_id` de mesmo destino sem `tokenless`; `fetchCustomModels(ctx context.Context, policy egress.Policy, baseURL, apiKey string, headers map[string]string) ([]customModel, error)` aplicando `egress.SetCustomHeaders(req.Header, headers)` antes do `Authorization` fixo; godoc de `CustomModels` documentando a denylist ampliada e a reutilização condicionada ao `bot_id`.

- [ ] **Step 1: Request e godoc de `CustomModels`**

Em `CustomModelsRequest`, após `BotID   string \`json:"bot_id"\``, adicionar:

```go
	// CustomHeaders: additional headers sent on GET /models. Absent or null
	// reuses the bot's stored headers only when bot_id resolves the stored
	// credential (same destination, not tokenless); an explicit map (including
	// {}) takes precedence.
	CustomHeaders map[string]string `json:"custom_headers"`
```

Em `CustomModels` godoc, substituir a linha `@Description`:

```go
// @Description  Calls GET {base_url}/models and returns the available model ids. When api_key is empty and bot_id is given, the stored token of that bot (tenant-scoped) is used only if base_url matches the bot's normalized stored endpoint; another destination requires api_key or tokenless. API-key callers need bots:read when bot_id is used.
```

por:

```go
// @Description  Calls GET {base_url}/models and returns the available model ids. custom_headers are sent on the request and validated with the same denylist (Authorization, Content-Type, Host, Content-Length, Transfer-Encoding, Connection, Keep-Alive, Proxy-Connection, TE, Trailer, Upgrade), name/value format and limits as saved headers. When api_key is empty and bot_id is given, the stored token of that bot (tenant-scoped) is used only if base_url matches the bot's normalized stored endpoint; another destination requires api_key or tokenless. The bot's stored headers are reused under the same condition (same destination, not tokenless) when custom_headers is absent. API-key callers need bots:read when bot_id is used.
```

- [ ] **Step 2: Descoberta — validação e resolução**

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

- [ ] **Step 3: `fetchCustomModels` com headers antes do `Authorization`**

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
	egress.SetCustomHeaders(req.Header, headers)
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
```

- [ ] **Step 4: Verificar**

Run: `go test -race -count=1 ./internal/api/handlers/ -run TestBotHandler_CustomModels -v`
Expected: PASS.

---

## Verificação global (controller — após TODAS as tasks 1–25 commitadas e aprovadas)

O checkpoint global só começa quando **todas** as tasks do grafo estiverem commitadas e aprovadas. Ramos terminais: Task 23 (consome Task 18), Task 24 (consome Task 20, Task 19, Task 21 e Task 17) e Task 25 (consome Task 22). Concluir qualquer um deles não libera sozinho o fechamento.

- [ ] **Step 0: Registrar o snapshot do conjunto**

Run (raiz do repo): `git status --porcelain` (esperado vazio) e `git rev-parse HEAD` (registrar o SHA). Rode o checkpoint no checkout limpo desse SHA e submeta o mesmo SHA à revisão do conjunto depois dos checks obrigatórios. Se houver novo commit, revalide no novo SHA.

- [ ] **Step 1: Testes dos pacotes afetados com race**

Run (raiz do repo): `go test -race -count=1 ./internal/egress/ ./internal/domain/entity/ ./internal/application/service/ ./internal/adapters/ai/openai/ ./internal/api/handlers/ ./cmd/server/`
Expected: PASS em todos os 6 pacotes.

- [ ] **Step 2: Vet, lint e build**

Run (raiz do repo): `go vet ./...`
Expected: PASS (sem saída).

Run (raiz do repo): `golangci-lint run`
Expected: PASS (exit 0, sem issues novos; config `.golangci.yml` existente).

Run (raiz do repo): `go build ./...`
Expected: PASS.

- [ ] **Step 3: Escopo**

Run (raiz do repo): `git diff --stat main...HEAD`
Expected: somente os arquivos em **File Structure** e docs do plano/spec; nenhum arquivo em `web/admin/`, nenhuma migration, nenhum `go.mod`/`go.sum`.

- [ ] **Step 4 (opcional, manual): cenário da issue**

Bot `provider=custom` contra `https://opencode.ai/zen/go/v1` com `custom_headers: {"x-opencode-session": "<uuid>"}` e `model` válido responde 200 no teste de bot (`POST /bots/:id/test`).

