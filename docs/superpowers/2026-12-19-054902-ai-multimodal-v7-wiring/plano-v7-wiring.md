# V7 — Wiring `cmd/server`, integração ponta a ponta e gate final (#17) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Ligar as dependências multimodais no `cmd/server`, substituir o callback NATS inline por um callback com prazo total de 50 s que envia texto e anexos, instalar o wrapper de prazo HTTP no servidor, alinhar a rota publicada e provar a integração ponta a ponta (dois estilos, escalonamento e rajada na mesma conversa) com o gate final.

**Architecture:** `cmd/server` recebe quatro adições pontuais e ordenadas: (1) helpers de callback (`botResponseSendInput`, `botResponseCallbackWithTimeout`, `botResponseCallback`) com `botResponseTimeout = 50s`; (2) substituição da closure inline de `SubscribeBotResponse`; (3) wiring `SetMultimodalDeps(...)` + `SetMediaSigner(...)` usando a única instância existente de `mediaStore`; (4) `newHTTPServer` com `handlers.WithAIGenerateWriteBudget(router)` mantendo `ReadTimeout`/`WriteTimeout` de 15 s e extração de `registerAIRoutes` compartilhada entre `main` e o teste de rota. A rota publicada `POST /api/v1/ai/generate-response` é preservada (sem alias) e validada pelo router real com o middleware de autenticação e o gate `ScopeAiUse` de produção. O adapter OpenAI recebe uma correção autorizada pelo dono (`customChatPart.MarshalJSON` condicional, espelhando `customResponsesPart`) e o teste de entrada Chat é emendado. Como extensão de escopo autorizada pelo dono, o `ctx` do callback é propagado até a resolução de credenciais de bots nativos (`GetForBot(ctx, bot)` → `get(ctx, ...)` → `ResolveCredential(ctx, ...)` → `GetGlobalCredential(ctx, ...)`), sem alterar `AckWait` nem `botResponseBudget`. Testes de integração em `cmd/server` cobrem entrada multimodal assinada → endpoint custom → extração → storage → capability → `botResponseCallback` real → `SendMessageUseCase` → `PublishOutbound`, escalonamento (com contagem de tentativas de upload) e rajada com bot não-custom (com confirmação via JetStream de entrega pendente de ACK); JetStream descartável só quando `AI_MULTIMODAL_TEST_NATS_URL` está definido.

**Tech Stack:** Go 1.26 (`go.mod`); toolchain local Go 1.27.4 windows/amd64; `gin` v1.9.1; `nats.go` v1.32.0 (`jetstream`); `testify`; `internal/media`; `internal/infrastructure/storage`; `internal/egress`; `pkg/plugin`; `pkg/testutil`; `nats-server -js` v2.15.4 (descartável, fora dos testes).

## Global Constraints

- **Autoridade:** [spec V7](spec-v7-wiring.md), §§ Goal, Escopo, Requisitos 1–5, Correções obrigatórias (achados 1/2), Contratos-chave, Critérios de aceite e Testes; [orquestrador](../2026-12-19-054854-ai-multimodal-orchestrator/plano-orquestrador.md), onda 3 (V7 = T78–T82); [spec-mãe](../2026-12-18-231859-ai-multimodal-attachments/spec-ai-multimodal-attachments.md), §§ 4 e 4.1; specs V1/V4/V5/V6. IDs T78–T82 são do monólito citados pela spec; os IDs de task deste plano são locais e globais ao plano.
- **Branch:** `feat/ai-multimodal-v7-wiring`, criada da F0 `67eff89`. PR com base `feat/ai-multimodal-f0-fundacao` (nunca `main`). Executar somente após `APROVADO` do plano pelo `revisor-senior`.
- **Write set:** `cmd/server/main.go` (Tasks 4, 5, 6, 8), `internal/adapters/ai/openai/custom_types.go` (Task 3), `internal/adapters/ai/openai/input_chat_test.go` (Task 1), `cmd/server/bot_response_callback_test.go` (Tasks 2, 11), `cmd/server/server_wiring_test.go` (Task 7), `cmd/server/multimodal_integration_test.go` (Task 9), `cmd/server/multimodal_burst_test.go` (Task 10). **Extensões de escopo autorizadas pelo dono (obrigatórias):** (a) `internal/adapters/ai/openai/custom_types.go` + `input_chat_test.go` para omitir `text` vazio em mídia Chat (fix Chat); (b) propagação do `ctx` do callback até a resolução de credenciais de bots nativos (achado 1 do revisor r1): `internal/application/service/ai_provider.go`, `internal/application/usecase/generate_ai_response.go`, `internal/application/service/bot.go`, `internal/application/service/ai_provider_test.go`, `cmd/server/dedicated_providers_test.go` (Task 12) e o teste de cancelamento em `cmd/server/bot_response_callback_test.go` (Task 11); (c) extração de `registerAIRoutes` em `cmd/server/main.go` (Task 8) compartilhada com o teste de rota (Task 7). Nenhum outro arquivo, inclusive `internal/infrastructure/nats/*` (orçamento NATS intacto).
- **Sem dependências novas:** usar apenas o que já está em `go.mod` e stdlib. Sem transcodificação, Files API, `file_id`, vídeo de entrada ou alteração de concorrência NATS.
- **Somente bots `custom` encaminham anexos.** Providers nativos/OpenRouter não mudam. Payload texto-only continua byte a byte idêntico (a remoção de `text` vazio vale só para partes de mídia Chat; a parte de texto mantém a chave `text`, inclusive vazia).
- **Tetos:** 64 MiB binários por mídia e agregado por direção; 50 MiB de `audio_url` em Responses; 88 MiB de corpo JSON agregado nas completions custom. Nada disso muda nesta fatia.
- **Segurança:** logs nunca com credenciais, bytes binários ou URLs; `filename` do provedor sanitizado; URL externa de saída pela política de egresso da IA; `SetMultimodalDeps` com erro derruba o boot (`logger.Fatal`).
- **NATS:** `AckWait` 60 s e `botResponseBudget(AckWait)` (50 s desde a entrega, incluindo decode/espere/handler) **não são reduzidos**. `botResponseTimeout = 50s` é defesa em profundidade: `context.WithTimeout` sobre o `deliveryCtx` nunca estende o prazo pai; o deadline efetivo é `min(deliveryCtx deadline, now + 50s)`. O callback cobre geração, downloads, uploads, limpeza e `sendMessageUC.Execute`. O mesmo `ctx` do callback é propagado até a resolução de credenciais de bots nativos (até a consulta de banco em `GetGlobalCredential`; Task 12), cancelando essa consulta no deadline do callback; `AckWait`, `botResponseBudget` e `internal/infrastructure/nats/*` permanecem intactos.
- **HTTP / achado 2:** manter `ReadTimeout: 15 * time.Second`, `WriteTimeout: 15 * time.Second`, `IdleTimeout: 60 * time.Second`; instalar `handlers.WithAIGenerateWriteBudget(router)` como `Handler` do servidor via `newHTTPServer`. O wrapper (V4) calcula `reserve = min(3s, WriteTimeout/5) = 3s` e `budget = min(12s, WriteTimeout - reserve) = 12s`: sobra 3 s para escrever a resposta; a leitura do corpo é limitada à janela anterior à margem sem estender o `ReadTimeout` do servidor. O caminho NATS não passa pelo wrapper HTTP.
- **Rota / achado 1:** a rota publicada é `POST /api/v1/ai/generate-response` (`router.Group("/api/v1")` → `protected.Group("/ai")` → `ai.POST("/generate-response", aiHandler.GenerateResponse)` em `cmd/server/main.go:1248,1545,1556`). Não criar alias `/api/v1/ai/generate`; alinhar o contrato à rota publicada e testar pelo router real (o teste de handler direto da V4 não basta). O registro das rotas de IA sai para `registerAIRoutes(protected, authMiddleware, aiHandler, botHandler)` em `cmd/server/main.go` (Task 8), compartilhado entre o `main` e o teste (Task 7), que exercita o grupo protegido real (`Authenticate()` + `RequireScope(ScopeAiUse)`) com JWT, sem injetar tenant manualmente.
- **Chat `text` vazio (decisão do dono — NÃO opcional):** `customChatPart` ganha `MarshalJSON()` condicional espelhando `customResponsesPart` (`1c97a37`): partes `type=="text"` (ou `Text != ""`) mantêm `text` (inclusive vazio); partes de mídia (`image_url`, `input_audio`, `file`) omitem `text` vazio. Emendar `input_chat_test.go` (Task 5 da V6) para esperar mídia Chat sem `text`; `custom_types_test.go` continua provando a chave `text` no texto.
- **Windows (`go version go1.27.4 windows/amd64`; `go.mod` declara `go 1.26.0`):**
  - **Lint — exceção explícita aprovada pelo dono (mesma abordagem da V6 mergeada):** o lint completo (`golangci-lint run`) é inviável neste ambiente: `golangci-lint` v1.64.8 é incompatível com Go 1.27.4 (export data v5, máximo v2) e o CI Linux não roda `golangci-lint`. A verificação adotada é o analisador `unused` (`U1000`) do Staticcheck (`go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 -checks=U1000 ...`), com baseline documentado; é uma exceção explícita e documentada, não um substituto silencioso do lint completo. Não propor upgrade do `golangci-lint`; `go run` com versão fixa não altera `go.mod`.
  - `go test ./...` não é gate local no Windows: trava em `internal/adapters/whatsapp` no subteste `TestAdapterTestSuite/TestDescarteSaiNoLog` (logger.Sync) e há flakes pré-existentes no Windows (`internal/adapters/webchat` `TestHandleClientMessage_SameSessionKeepsOneConversation` + 3 skips: `TestAdapterTestSuite/TestDescarteSaiNoLog`, `TestInferMimeType/\.aac_extension`, `TestLocalClient_Upload_InvalidDirectory`). Rodar gates **por pacote com `-timeout`**; no pacote `internal/adapters/whatsapp` usar `-skip '^TestAdapterTestSuite$/^TestDescarteSaiNoLog$'` (subteste, não teste de topo); a suíte Linux sem filtro roda no CI via PR final F0→main.
  - Baseline medido neste worktree (`67eff89`, branch `feat/ai-multimodal-v7-wiring`): `go test ./cmd/server -count=1 -timeout 180s` → 36 passed; `go test ./internal/adapters/ai/openai/... -count=1 -timeout 300s` → 302 passed; `go test ./internal/adapters/ai/openai -run '^TestV6ChatInput$' -count=1` → 15 passed. `go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 -checks=U1000 ./internal/adapters/ai/openai/...` → exit 0; `... -tests=false ./cmd/server/...` → exit 0; `... ./cmd/server/...` → apenas o achado pré-existente `cmd\server\call_signals_test.go:136:2: field call is unused (U1000)` (fora do write set; não corrigir, S3); `... ./...` tem 10 achados pré-existentes adicionais em `email`, `voice`, `whatsapp_official`, `service`, `voip` (mesmo baseline, não introduzidos pela V7). O gate T82 exige **zero diagnósticos novos** sobre esse baseline.
- **Testes:** `go test` sem `AI_MULTIMODAL_TEST_NATS_URL` deve compilar e passar (testes JetStream fazem `t.Skip`). Testes JetStream usam tenant/subject únicos, cleanup explícito (stop da subscription, delete do consumer `ai-responder`, purge do subject) e nunca iniciam `nats-server` dentro do teste. Nenhum teste usa `t.Parallel()`.
- **Protocolo por task e checkpoints compiláveis:** executar o `Verify` de cada task e registrar o baseline (RED específico ou PASS) no report; o RED é evidência local e nunca é commitado isoladamente. O implementador deixa os arquivos sem stage/commit; o **controller** atualiza o code graph index (`code-review-graph update`; se o grafo foi de outro branch, `code-review-graph build`) antes de cada commit. **Pares teste+implementação (Tasks 1+3, 2+4, 7+8, 11+12):** o controller não commita a task de teste; após o Verify da task de implementação dependente passar, commita os arquivos do par em **um único commit (teste+implementação)**, garantindo que todo estado commitado compila e passa, e envia o par ao `revisor-pleno` (fallback `revisor-senior`). **Tasks isoladas (5, 6, 9, 10):** um commit contendo somente o arquivo de `Files:`. Um RED contratual de teste é a entrega local da task de teste, não aprovação do produto.

---

## Decisões de design (spec V7 + achados + decisão do dono)

1. **Achado 1 — rota publicada, sem alias:** manter `POST /api/v1/ai/generate-response` e não registrar `/api/v1/ai/generate`. O registro das rotas de IA é extraído para `registerAIRoutes(protected, authMiddleware, aiHandler, botHandler)` em `cmd/server/main.go` (Task 8) e compartilhado com `cmd/server/server_wiring_test.go` (Task 7), que monta `/api/v1` → `protected.Use(authMiddleware.Authenticate())` → `registerAIRoutes(...)`, obtém um JWT real via `AuthService.Login` e serve via `newHTTPServer(...).Handler` em `httptest` real; verifica 200 com anexo assinado (`HTTPOutput`) e 404 em `/api/v1/ai/generate`. Assim o teste exercita o grupo protegido e `RequireScope(ScopeAiUse)` reais, sem injetar tenant manualmente. A rota de `cmd/server/main.go:1556` não é alterada (apenas movida para a função compartilhada).
2. **Achado 2 — prazo HTTP:** a V4 já entregou `handlers.WithAIGenerateWriteBudget` e `httpGenerateResponseTimeout = 12s`; a V7 apenas instala o wrapper no `http.Server` (`Handler: handlers.WithAIGenerateWriteBudget(router)`) mantendo os timeouts de 15 s/15 s/60 s. Conta: `reserve = min(3s, 15s/5) = 3s`; `budget = min(12s, 15s − 3s) = 12s`; sobram 3 s para escrever a resposta. O orçamento NATS (50 s) fica fora do wrapper HTTP e não é tocado. `newHTTPServer(addr, handler)` isola a configuração para teste (campos + comportamento do wrapper com `WriteTimeout` curto).
3. **Reconciliação `botResponseTimeout` × `botResponseBudget`:** `SubscribeBotResponse` usa `AckWait: 60s`; `responseWorker` já cria `deliveryCtx = context.WithTimeout(ctx, botResponseBudget(60s)=50s)` cobrindo decode, reserva FIFO, espera do slot e handler. `botResponseCallbackWithTimeout` aplica `context.WithTimeout(ctx, timeout)` (50 s em produção) sobre esse `deliveryCtx`; como `WithTimeout` nunca estende o pai, o deadline efetivo é o menor entre `deliveryCtx` e `now+50s` (≤ 50 s). Serve como defesa em profundidade se o callback for chamado com contexto sem orçamento (testes, outros chamadores); **não reduz** `AckWait` nem `botResponseBudget` (arquivo `internal/infrastructure/nats/ai_consumer.go` não é editado). O callback usa o mesmo `ctx` em `Execute` e em `sendMessageUC.Execute`, cobrindo geração, downloads, uploads, limpeza e envio. Esse `ctx` também é propagado por `GenerateAIResponseUseCase.Execute` → `AIProviderFactory.GetForBot(ctx, bot)` → `get(ctx, ...)` → `ResolveCredential(ctx, ...)` → `GlobalCredentialStore.GetGlobalCredential(ctx, ...)` (consulta `QueryRow(ctx, ...)` em `internal/infrastructure/database/ai_provider_credential_repo.go:34-38`), substituindo o `context.Background()` de `internal/application/service/ai_provider.go:265`; a consulta é cancelada no deadline do callback (Task 12).
4. **Envio texto+anexos (T78/T79):** `botResponseSendInput(req, result) (*usecase.SendMessageInput, bool)` mapeia `result.Response` + `result.Attachments` (`[]*usecase.AttachmentInput` → mesmo tipo de `SendMessageInput.Attachments`, mapeamento direto com filtro defensivo de entradas nil/tipo vazio). `ContentType = entity.ContentTypeText` quando há texto; quando só há anexos, `entity.ContentType(primeiro.Type)` do primeiro anexo válido. `Metadata` preserva `ai_model` e `ai_confidence` (`fmt.Sprintf("%.2f", result.Confidence)`). Retorna `false` para `result == nil`, `result.ShouldEscalate`, ou sem texto e sem anexo válido; o callback então não chama `sendMessageUC.Execute`.
5. **Wiring (T80):** manter a única inicialização `mediaStore := buildMediaStore()` em `cmd/server/main.go:584` (não mover, não duplicar) e logo após chamar `generateAIResponseUC.SetMultimodalDeps(messageRepo, mediaStore, mediaSigner, aiEgressPolicy, mediaPublicBaseURL())` com `logger.Fatal` em erro, e `botService.SetMediaSigner(mediaSigner, mediaPublicBaseURL())`. `buildCustomAIProvider` já propaga `CustomAPIStyle: bot.Config.EffectiveCustomAPIStyle()` (F0/linha 2374); nenhuma mudança. A V7 não implementa métodos de persistência.
6. **Fix Chat `"text":""`:** `customChatPart.MarshalJSON` usa alias + campo `Text *string` externo (`omitempty`) que sombreia o `Text` embutido; preenche o ponteiro quando `p.Type == "text" || p.Text != ""`. Resultado: `{"type":"text","text":...}` mantém `text`; `image_url`/`input_audio`/`file` omitem `text` vazio. Espelha exatamente `customResponsesPart.MarshalJSON` (V6 `1c97a37`), sem mexer nos demais tipos wire nem no payload texto-only (`content` string). Task própria (teste + impl) antes da integração que expõe a entrada multimodal no servidor.
7. **Ordem/tasks e checkpoints compiláveis:** todos os testes `cmd/server` compilam juntos no mesmo pacote; as tasks que escrevem `cmd/server/main.go` são encadeadas por dependência explícita. Para não commitar estados que não compilam (testes que referenciam símbolos ainda inexistentes), os pares teste+implementação (Tasks 1+3, 2+4, 7+8, 11+12) são commitados em **um único commit contendo teste+implementação** após o Verify da implementação passar; o RED fica como evidência local no report. Todo estado commitado compila e passa.
8. **Gate T82:** regressão por pacote com timeout no Windows (não `go test ./...`), JetStream descartável com e sem `AI_MULTIMODAL_TEST_NATS_URL`, lint pela **exceção explícita e documentada aprovada pelo dono**: `staticcheck -checks=U1000` (mesma abordagem da V6 mergeada) aceitando somente o baseline pré-existente documentado, porque o lint completo (`golangci-lint`) é inviável neste ambiente (v1.64.8 incompatível com Go 1.27.4; CI Linux não roda `golangci-lint`); `git diff --check` no intervalo `feat/ai-multimodal-f0-fundacao...HEAD` e revisão do diff pelo `revisor-senior` antes do merge na branch da F0. Suíte Linux completa roda no CI do PR final F0→main.
9. **Asserções fortes de integração:** no escalonamento, o store de teste conta tentativas de `Upload` e o teste exige zero tentativas (storage vazio no fim não exclui upload+delete); na rajada, o teste confirma via `ConsumerInfo` do JetStream que a segunda entrega está pendente de ACK (`NumAckPending == 2`, `NumPending == 0`) antes de liberar a primeira, em vez de depender de espera fixa de 200 ms.

## Cobertura spec V7 × tasks

| Requisito / achado | Tasks |
|---|---|
| T78/T79 — `botResponseTimeout`, `botResponseSendInput`, `botResponseCallbackWithTimeout`, `botResponseCallback`; substituir closure inline; prazo total e resultado vazio/escalado/nil não enviado | 2 (teste), 4 (helpers), 5 (substituição); 9 e 10 exercitam o callback real |
| T79/T80 — envio texto+anexos, `ContentType` texto ou primeiro anexo válido, `Metadata` preservado | 2 (unit), 9 (integração só-anexos) |
| T80 — `SetMultimodalDeps` com falha no boot, `botService.SetMediaSigner`, única inicialização de `mediaStore` | 6 (+ verificação estática; 9 depende do wiring do use case) |
| T81 — integração dois estilos até `PublishOutbound` com URL durável/objeto existente/auditoria; escalonamento sem objetos/outbound e com zero tentativas de upload; JetStream quando `AI_MULTIMODAL_TEST_NATS_URL` | 9 |
| T81 — rajada mesma conversa bot não-custom preserva janela de contexto (com `NumAckPending == 2` via JetStream antes de liberar a primeira) | 10 |
| Achado 1 — rota publicada `/api/v1/ai/generate-response` testada pelo registro de produção (`registerAIRoutes`) + `Authenticate()`/`RequireScope(ScopeAiUse)` reais; sem alias | 7 (teste), 8 (`registerAIRoutes` + `newHTTPServer`) |
| Achado 2 — prazo HTTP preserva margem de escrita sem reduzir orçamento NATS | 7 (teste), 8 (`newHTTPServer` + wrapper); 2 (constante < AckWait) |
| Achado 1 do revisor r1 — `ctx` do callback propagado até a consulta de credenciais de bots nativos (extensão de escopo autorizada) | 11 (teste de cancelamento), 12 (`ai_provider.go`, `generate_ai_response.go`, `bot.go` + chamadas de teste) |
| Fix Chat `text` vazio (decisão do dono) | 1 (teste), 3 (`custom_types.go`), 9 (asserta wire sem `"text":""`) |
| T82 — gate final global + lint (exceção U1000 aprovada pelo dono) | Seção "Gate final (T82)" |

## Arquivos e execução

Todos os caminhos são relativos à raiz do worktree. Cada task escreve somente os arquivos listados em `Files:`; a Task 12 é a única task multi-arquivo, autorizada como extensão de escopo por ser uma mudança de assinatura compartilhada entre pacotes e é commitada junto com o teste da Task 11 num único commit. Ordem das tasks de `cmd/server` no grafo: 2 (teste RED) → 4 (helpers) → 5 (closure) → 6 (wiring) → 7 (teste RED de servidor) → 8 (`newHTTPServer` + `registerAIRoutes`) → 9/10 (integração/burst); 11 (teste RED de cancelamento) → 12 (propagação de ctx) pode ser despachada assim que a Task 4 fechar. O pacote `internal/adapters/ai/openai` tem 1 (teste RED) → 3 (impl). Pares teste+implementação commitados juntos: 1+3, 2+4, 7+8, 11+12.

**Notação das interfaces:** `Req` = `*nats.BotResponseRequest`; `Result` = `*usecase.GenerateAIResponseOutput`; `Handler` = `nats.BotResponseHandler`; `UC` = `*usecase.GenerateAIResponseUseCase`; `SendUC` = `*usecase.SendMessageUseCase`. Abreviações do plano, não aliases.

---

## Phase 1: Contratos RED

> **Execution:** non-blocking — level 1 of the dependency graph. 2 tasks, one subagent each, dispatched as they become available.

### Task 1: Emendar expectativa do wire Chat sem `text` vazio

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/openai/input_chat_test.go:86-212`

**Verify:** `go test ./internal/adapters/ai/openai -run '^TestV6ChatInput$' -count=1 -v` — Expected: FAIL em runtime (assert.Equal da imagem recebe `"text": ""` extra no mapa decodificado). RED baseline desta task; Task 3 fecha.

**Commit (controller only):** Par teste+implementação com a Task 3: o arquivo fica sem commit após esta task (o RED é evidência local registrada no report); o controller atualiza o code graph index e commita `internal/adapters/ai/openai/input_chat_test.go` + `internal/adapters/ai/openai/custom_types.go` em um único commit após o Verify da Task 3 passar (ver Global Constraints, protocolo por task).

**Interfaces:**
- Consumes: `v6ciPart`, `v6ciRequest`, `newV6CIProvider` existentes no arquivo.
- Produces: expectativa de que partes Chat de mídia (`image_url`, `input_audio`, `file`) não têm a chave `text`; partes de texto continuam com `text` (garantido por `custom_types_test.go`, não alterado).

- [ ] **Step 1: Atualizar comentário e mapas esperados**

Em `internal/adapters/ai/openai/input_chat_test.go`, trocar o comentário de `v6ciPart` (linhas 86-89) por:

```go
// v6ciPart decodes the mapped part through JSON, so the assertions stay on the
// wire shape and never on the concrete Go type. Chat media parts omit the text
// key; only the text part carries it, always present even empty (Task 1
// contract in custom_types_test.go).
func v6ciPart(t *testing.T, part any) map[string]any {
```

E remover `"text": "",` dos quatro mapas esperados:
- `imagem_url_sem_get` → deve ficar `map[string]any{"type": "image_url", "image_url": map[string]any{"url": att.URL}}`;
- `audio_<variante>` → `map[string]any{"type": "input_audio", "input_audio": map[string]any{"data": base64.StdEncoding.EncodeToString(tc.payload), "format": tc.format}}`;
- `pdf_inline_nome_sanitize` → `map[string]any{"type": "file", "file": map[string]any{"file_data": "data:application/pdf;base64," + base64.StdEncoding.EncodeToString(v6ciPDFPayload), "filename": "rel_a_b.pdf"}}`;
- `pdf_nome_inutil_fallback` → `map[string]any{"type": "file", "file": map[string]any{"file_data": "data:application/pdf;base64," + base64.StdEncoding.EncodeToString(v6ciPDFPayload), "filename": "document.pdf"}}`.

Os demais blocos do arquivo (subtestes negativos, `v6ciPart`, `v6ciCtx`, fixtures) permanecem inalterados.

- [ ] **Step 2: Rodar o Verify e registrar o RED**

Run: `go test ./internal/adapters/ai/openai -run '^TestV6ChatInput$' -count=1 -v`
Expected: FAIL — `imagem_url_sem_get` (e áudio/PDF) falha porque `v6ciPart` ainda contém a chave `"text": ""`.

---

### Task 2: Testes do callback, envio texto+anexos e prazo total

**Depends on:** []

**Files:**
- Create: `cmd/server/bot_response_callback_test.go`

**Verify:** `go test ./cmd/server -run '^TestBotResponse' -count=1 -v` — Expected: FAIL [build failed] (`undefined: botResponseSendInput`, `undefined: botResponseCallbackWithTimeout`, `undefined: botResponseCallback`, `undefined: botResponseTimeout`). RED baseline desta task; Task 4 fecha.

**Commit (controller only):** Par teste+implementação com a Task 4: o arquivo fica sem commit após esta task (o RED é evidência local registrada no report); o controller atualiza o code graph index e commita `cmd/server/bot_response_callback_test.go` + `cmd/server/main.go` em um único commit após o Verify da Task 4 passar (ver Global Constraints, protocolo por task).

**Interfaces:**
- Consumes: `usecase.NewGenerateAIResponseUseCase`/`SetMultimodalDeps`, `usecase.NewSendMessageUseCase`, `service.SetCustomProviderBuilder`, `testutil.NewMockProducer`, `nats.BotResponseRequest`.
- Produces: testes de `botResponseSendInput` (texto+anexos → `ContentTypeText` e anexos; só anexos → tipo do primeiro anexo válido; nil/escalado/vazio → não envia; Metadata preservado), `botResponseTimeout == 50s < 60s`, `botResponseCallbackWithTimeout` com provider bloqueante retornando dentro de prazo curto, `botResponseCallback` enviando texto via `SendMessageUseCase` até `PublishOutbound`, e callback que não chama `send` (nil) para escalado/vazio.

- [ ] **Step 1: Criar o arquivo de teste**

```go
package main

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type v7cbMessageRepo struct {
	repository.MessageRepository
	mu      sync.Mutex
	created []*entity.Message
}

func (r *v7cbMessageRepo) FindMessageConversationID(context.Context, string) (string, error) {
	return "conv-1", nil
}

func (r *v7cbMessageRepo) FindByID(context.Context, string) (*entity.Message, error) {
	return &entity.Message{ID: "msg-1", ConversationID: "conv-1"}, nil
}

func (r *v7cbMessageRepo) Create(_ context.Context, m *entity.Message) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.created = append(r.created, m)
	return nil
}

func (r *v7cbMessageRepo) CreateAttachment(context.Context, *entity.MessageAttachment) error {
	return nil
}

func (r *v7cbMessageRepo) UpdateStatus(context.Context, string, entity.MessageStatus, string) error {
	return nil
}

type v7cbChannelRepo struct {
	repository.ChannelRepository
	ch *entity.Channel
}

func (r v7cbChannelRepo) FindByID(context.Context, string) (*entity.Channel, error) { return r.ch, nil }

type v7cbConversationRepo struct {
	repository.ConversationRepository
	conv *entity.Conversation
}

func (r v7cbConversationRepo) FindByID(context.Context, string) (*entity.Conversation, error) {
	return r.conv, nil
}

func (r v7cbConversationRepo) Update(context.Context, *entity.Conversation) error { return nil }

type v7cbBotRepo struct {
	repository.BotRepository
	bot *entity.Bot
}

func (r v7cbBotRepo) FindByChannel(context.Context, string) (*entity.Bot, error) { return r.bot, nil }

type v7cbContactRepo struct {
	repository.ContactRepository
	contact *entity.Contact
}

func (r v7cbContactRepo) FindByID(context.Context, string) (*entity.Contact, error) {
	return r.contact, nil
}

func (r v7cbContactRepo) FindIdentitiesByContact(context.Context, string) ([]*entity.ContactIdentity, error) {
	return []*entity.ContactIdentity{{ChannelType: string(entity.ChannelTypeWebChat), Identifier: "visitor-1"}}, nil
}

type v7cbContextRepo struct{ repository.ConversationContextRepository }

func (r v7cbContextRepo) FindByConversation(context.Context, string) (*entity.ConversationContext, error) {
	return &entity.ConversationContext{ID: "ctx-1", ConversationID: "conv-1"}, nil
}

func (r v7cbContextRepo) Update(context.Context, *entity.ConversationContext) error { return nil }

type v7cbResponseRepo struct{ repository.AIResponseRepository }

func (r v7cbResponseRepo) Create(ctx context.Context, _ *entity.AIResponse) error {
	return ctx.Err()
}

func v7cbFixture() (*entity.Channel, *entity.Conversation, *entity.Contact, *entity.Bot) {
	ch := &entity.Channel{ID: "ch-1", TenantID: "tenant-1", Type: entity.ChannelTypeWebChat, ConnectionStatus: entity.ConnectionStatusConnected, Enabled: true}
	conv := &entity.Conversation{ID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1", ContactID: "contact-1"}
	contact := &entity.Contact{ID: "contact-1", TenantID: "tenant-1"}
	bot := &entity.Bot{
		ID: "bot-1", TenantID: "tenant-1", Status: entity.BotStatusActive, Provider: entity.AIProviderCustom,
		Model: "m", Channels: []string{"ch-1"},
		Config: entity.BotConfig{CustomBaseURL: "https://ai.example/v1", CustomAPIKey: "sk-test"},
	}
	return ch, conv, contact, bot
}

type v7cbBlockingProvider struct {
	service.AIProvider
	started chan struct{}
}

func (p *v7cbBlockingProvider) Name() entity.AIProviderType { return entity.AIProviderCustom }
func (p *v7cbBlockingProvider) IsAvailable() bool           { return true }

func (p *v7cbBlockingProvider) Complete(ctx context.Context, _ *service.CompletionRequest) (*service.CompletionResponse, error) {
	select {
	case p.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

type v7cbFixedProvider struct {
	service.AIProvider
	resp *service.CompletionResponse
}

func (p *v7cbFixedProvider) Name() entity.AIProviderType { return entity.AIProviderCustom }
func (p *v7cbFixedProvider) IsAvailable() bool           { return true }

func (p *v7cbFixedProvider) Complete(context.Context, *service.CompletionRequest) (*service.CompletionResponse, error) {
	return p.resp, nil
}

func TestBotResponseSendInput(t *testing.T) {
	req := &nats.BotResponseRequest{TenantID: "tenant-1", ConversationID: "conv-1", BotID: "bot-1"}
	atts := []*usecase.AttachmentInput{{Type: "image", URL: "https://api.test/api/v1/media/attachments/tenant-1/ai/x.png", Filename: "x.png", MimeType: "image/png", SizeBytes: 10}}

	t.Run("text_and_attachments", func(t *testing.T) {
		in, ok := botResponseSendInput(req, &usecase.GenerateAIResponseOutput{Response: "veja", Model: "m", Confidence: 0.9, Attachments: atts})
		require.True(t, ok)
		require.NotNil(t, in)
		assert.Equal(t, "tenant-1", in.TenantID)
		assert.Equal(t, "conv-1", in.ConversationID)
		assert.Equal(t, "bot-1", in.SenderID)
		assert.Equal(t, entity.SenderTypeBot, in.SenderType)
		assert.Equal(t, entity.ContentTypeText, in.ContentType)
		assert.Equal(t, "veja", in.Content)
		assert.Equal(t, atts, in.Attachments)
		assert.Equal(t, "m", in.Metadata["ai_model"])
		assert.Equal(t, "0.90", in.Metadata["ai_confidence"])
	})

	t.Run("attachments_only_first_valid_type", func(t *testing.T) {
		atts := []*usecase.AttachmentInput{nil, {Type: ""}, {Type: "document", URL: "https://api.test/api/v1/media/attachments/tenant-1/ai/d.pdf"}}
		in, ok := botResponseSendInput(req, &usecase.GenerateAIResponseOutput{Model: "m", Confidence: 0.4, Attachments: atts})
		require.True(t, ok)
		require.NotNil(t, in)
		assert.Equal(t, entity.ContentTypeDocument, in.ContentType)
		assert.Empty(t, in.Content)
		require.Len(t, in.Attachments, 1)
		assert.Same(t, atts[2], in.Attachments[0])
		assert.Equal(t, "m", in.Metadata["ai_model"])
		assert.Equal(t, "0.40", in.Metadata["ai_confidence"])
	})

	t.Run("not_sent", func(t *testing.T) {
		for _, result := range []*usecase.GenerateAIResponseOutput{
			nil,
			{Response: "x", ShouldEscalate: true, Attachments: atts},
			{Response: ""},
			{Response: "", Attachments: []*usecase.AttachmentInput{nil, {Type: ""}}},
		} {
			in, ok := botResponseSendInput(req, result)
			assert.False(t, ok)
			assert.Nil(t, in)
		}
	})
}

func TestBotResponseCallback_TotalDeadline(t *testing.T) {
	assert.Equal(t, 50*time.Second, botResponseTimeout)
	assert.Less(t, botResponseTimeout, 60*time.Second, "callback timeout must stay below the 60s JetStream AckWait")

	provider := &v7cbBlockingProvider{started: make(chan struct{}, 1)}
	service.SetCustomProviderBuilder(func(*entity.Bot) service.AIProvider { return provider })
	t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })

	ch, conv, _, bot := v7cbFixture()
	uc := usecase.NewGenerateAIResponseUseCase(
		service.NewAIProviderFactory(), v7cbBotRepo{bot: bot}, &v7cbResponseRepo{},
		service.NewConversationContextService(v7cbContextRepo{}, nil), nil, testutil.NewMockProducer(),
		v7cbChannelRepo{ch: ch}, v7cbConversationRepo{conv: conv},
	)
	require.NoError(t, uc.SetMultimodalDeps(&v7cbMessageRepo{}, nil, nil, egress.Policy{AllowLocal: true}, "https://api.test"))
	callback := botResponseCallbackWithTimeout(uc, nil, 80*time.Millisecond)
	start := time.Now()
	err := callback(context.Background(), &nats.BotResponseRequest{
		MessageID: "msg-1", ConversationID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1", BotID: "bot-1", Content: "x",
	})
	require.NoError(t, err)
	assert.Less(t, time.Since(start), time.Second)
	select {
	case <-provider.started:
	default:
		t.Fatal("provider não foi chamado")
	}
}

func TestBotResponseCallback_SendsTextResponse(t *testing.T) {
	service.SetCustomProviderBuilder(func(*entity.Bot) service.AIProvider {
		return &v7cbFixedProvider{resp: &service.CompletionResponse{Content: "veja", Model: "m", FinishReason: "stop", TokensUsed: 3}}
	})
	t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })

	ch, conv, contact, bot := v7cbFixture()
	msgRepo := &v7cbMessageRepo{}
	producer := testutil.NewMockProducer()
	uc := usecase.NewGenerateAIResponseUseCase(
		service.NewAIProviderFactory(), v7cbBotRepo{bot: bot}, &v7cbResponseRepo{},
		service.NewConversationContextService(v7cbContextRepo{}, nil), nil, producer,
		v7cbChannelRepo{ch: ch}, v7cbConversationRepo{conv: conv},
	)
	require.NoError(t, uc.SetMultimodalDeps(msgRepo, nil, nil, egress.Policy{AllowLocal: true}, "https://api.test"))
	sendUC := usecase.NewSendMessageUseCase(msgRepo, v7cbConversationRepo{conv: conv}, v7cbChannelRepo{ch: ch}, v7cbContactRepo{contact: contact}, producer)

	err := botResponseCallback(uc, sendUC)(context.Background(), &nats.BotResponseRequest{
		MessageID: "msg-1", ConversationID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1", BotID: "bot-1", Content: "oi",
	})
	require.NoError(t, err)
	require.Len(t, producer.OutboundMessages, 1)
	ob := producer.OutboundMessages[0]
	assert.Equal(t, "veja", ob.Content)
	assert.Equal(t, string(entity.ContentTypeText), ob.ContentType)
	assert.Equal(t, "m", ob.Metadata["ai_model"])
	assert.Equal(t, "0.85", ob.Metadata["ai_confidence"])
	msgRepo.mu.Lock()
	defer msgRepo.mu.Unlock()
	require.Len(t, msgRepo.created, 1)
	assert.Equal(t, "veja", msgRepo.created[0].Content)
	assert.Equal(t, entity.SenderTypeBot, msgRepo.created[0].SenderType)
}

func TestBotResponseCallback_DoesNotSendEscalatedOrEmpty(t *testing.T) {
	cases := []struct {
		name      string
		threshold float64
		resp      *service.CompletionResponse
	}{
		{"escalated", 0.5, &service.CompletionResponse{Content: "escalou", Model: "m", FinishReason: "content_filter", TokensUsed: 1}},
		{"empty", 0, &service.CompletionResponse{Model: "m", FinishReason: "stop", TokensUsed: 1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			service.SetCustomProviderBuilder(func(*entity.Bot) service.AIProvider {
				return &v7cbFixedProvider{resp: tc.resp}
			})
			t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })

			ch, conv, _, bot := v7cbFixture()
			bot.Config.ConfidenceThreshold = tc.threshold
			uc := usecase.NewGenerateAIResponseUseCase(
				service.NewAIProviderFactory(), v7cbBotRepo{bot: bot}, &v7cbResponseRepo{},
				service.NewConversationContextService(v7cbContextRepo{}, nil), nil, testutil.NewMockProducer(),
				v7cbChannelRepo{ch: ch}, v7cbConversationRepo{conv: conv},
			)
			require.NoError(t, uc.SetMultimodalDeps(&v7cbMessageRepo{}, nil, nil, egress.Policy{AllowLocal: true}, "https://api.test"))
			err := botResponseCallback(uc, nil)(context.Background(), &nats.BotResponseRequest{
				MessageID: "msg-1", ConversationID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1", BotID: "bot-1", Content: "oi",
			})
			require.NoError(t, err)
		})
	}
}
```

- [ ] **Step 2: Rodar o Verify e registrar o RED**

Run: `go test ./cmd/server -run '^TestBotResponse' -count=1 -v`
Expected: FAIL [build failed] — `undefined: botResponseSendInput` (e demais helpers).

---

## Phase 2: Correções de contrato

> **Execution:** non-blocking — level 2 of the dependency graph. 2 tasks, one subagent each, dispatched as their Phase 1 dependency is approved and committed.

### Task 3: Implementar `MarshalJSON` condicional de `customChatPart`

**Depends on:** [1]

**Files:**
- Modify: `internal/adapters/ai/openai/custom_types.go:56-64`

**Verify:** `go test ./internal/adapters/ai/openai/... -count=1 -timeout 300s` — Expected: PASS (inclui `TestV6Content` e `TestV6ChatInput` emendado; 302+ testes do pacote). Também `go test ./internal/adapters/ai/openai -run '^TestV6(ChatInput|Content|Bodies|Wire|Retry|CompleteChat)$' -count=1` → PASS.

**Commit (controller only):** Par teste+implementação com a Task 1: após o Verify passar, o controller atualiza o code graph index e commita `internal/adapters/ai/openai/input_chat_test.go` (Task 1) + `internal/adapters/ai/openai/custom_types.go` (Task 3) em um único commit, garantindo estado compilável; envia o par ao `revisor-pleno` (fallback `revisor-senior`).

**Interfaces:**
- Consumes: `customChatPart`, `chatPartsContent`, `customResponsesPart.MarshalJSON` (precedente).
- Produces: `func (p customChatPart) MarshalJSON() ([]byte, error)`: emite `text` quando `p.Type == "text" || p.Text != ""`; omite a chave `text` nas partes de mídia. Não altera struct, tags, `customContent`, `customResponsesPart` nem `requestBody`.

- [ ] **Step 1: Adicionar o `MarshalJSON` espelhando `customResponsesPart`**

Em `internal/adapters/ai/openai/custom_types.go`, atualizar o comentário de `customChatPart` e adicionar imediatamente após a struct:

```go
// customChatPart is one part of a Chat Completions content array (R4). Text is
// present on the text part (even empty) and omitted from media parts; the
// media fields appear only on their own part.
type customChatPart struct {
	Type       string            `json:"type"`
	Text       string            `json:"text"`
	ImageURL   *customImageURL   `json:"image_url,omitempty"`
	InputAudio *customInputAudio `json:"input_audio,omitempty"`
	File       *customFile       `json:"file,omitempty"`
}

// MarshalJSON drops an empty text from the media parts: only the text part
// carries text, and there the key is always present, even empty (Task 1
// contract). The outer *string shadows the embedded Text field: nil omits the
// key, a non-nil pointer emits it even when empty.
func (p customChatPart) MarshalJSON() ([]byte, error) {
	type chatPartAlias customChatPart
	wire := struct {
		chatPartAlias
		Text *string `json:"text,omitempty"`
	}{chatPartAlias: chatPartAlias(p)}
	if p.Type == "text" || p.Text != "" {
		wire.Text = &p.Text
	}
	return json.Marshal(wire)
}
```

- [ ] **Step 2: Rodar o Verify**

Run: `go test ./internal/adapters/ai/openai/... -count=1 -timeout 300s`
Expected: PASS (Task 1 fica verde; `TestV6Content`, `TestV6Bodies`, `TestV6Wire`, `TestV6Retry` e demais preservam o comportamento; `TestV6Content` continua exigindo `type`+`text` na parte `type:"text"`).

---

### Task 4: Adicionar helpers do callback e constante de prazo total

**Depends on:** [2]

**Files:**
- Modify: `cmd/server/main.go` — adicionar, ao lado de `buildCustomAIProvider`/antes dele, `botResponseTimeout`, `botResponseSendInput`, `botResponseCallbackWithTimeout`, `botResponseCallback`.

**Verify:** `go test ./cmd/server -run '^TestBotResponse' -count=1 -v` — Expected: PASS; `go test ./cmd/server -run '^$' -count=1` → exit 0 (compila o pacote e os testes sem executar).

**Commit (controller only):** Par teste+implementação com a Task 2: após o Verify passar, o controller atualiza o code graph index e commita `cmd/server/bot_response_callback_test.go` (Task 2) + `cmd/server/main.go` (Task 4) em um único commit, garantindo estado compilável; envia o par ao `revisor-pleno` (fallback `revisor-senior`).

**Interfaces:**
- Consumes: `usecase.GenerateAIResponseUseCase`, `usecase.GenerateAIResponseOutput`, `usecase.SendMessageUseCase`, `usecase.SendMessageInput`, `usecase.AttachmentInput`, `nats.BotResponseRequest`, `nats.BotResponseHandler`, `entity.SenderTypeBot`, `entity.ContentTypeText`, `entity.ContentType`, `fmt`, `time`, `context` (já importados em `main.go`).
- Produces:
  - `const botResponseTimeout = 50 * time.Second`
  - `func botResponseSendInput(req *nats.BotResponseRequest, result *usecase.GenerateAIResponseOutput) (*usecase.SendMessageInput, bool)`
  - `func botResponseCallbackWithTimeout(generate *usecase.GenerateAIResponseUseCase, send *usecase.SendMessageUseCase, timeout time.Duration) nats.BotResponseHandler`
  - `func botResponseCallback(generate *usecase.GenerateAIResponseUseCase, send *usecase.SendMessageUseCase) nats.BotResponseHandler`

- [ ] **Step 1: Inserir constante e funções em `cmd/server/main.go`**

Inserir o bloco abaixo imediatamente antes de `func buildCustomAIProvider` (o arquivo já importa `context`, `fmt`, `time`, `nats`, `usecase`, `entity`; não há import novo):

```go
// botResponseTimeout bounds the whole callback (generation, downloads, uploads,
// cleanup and outbound send). SubscribeBotResponse already derives deliveryCtx
// from botResponseBudget(AckWait=60s)=50s; this cap is defense in depth:
// WithTimeout never extends the parent deadline (effective = min of both) and
// the NATS budget is not reduced.
const botResponseTimeout = 50 * time.Second

// botResponseSendInput maps a generated AI response (text and/or attachments)
// to the outbound message sent to the contact. Attachment-only responses use
// the first valid attachment type as ContentType; escalation/empty responses
// are not sent.
func botResponseSendInput(req *nats.BotResponseRequest, result *usecase.GenerateAIResponseOutput) (*usecase.SendMessageInput, bool) {
	if result == nil || result.ShouldEscalate {
		return nil, false
	}
	var attachments []*usecase.AttachmentInput
	firstType := ""
	for _, att := range result.Attachments {
		if att == nil || att.Type == "" {
			continue
		}
		attachments = append(attachments, att)
		if firstType == "" {
			firstType = att.Type
		}
	}
	if result.Response == "" && firstType == "" {
		return nil, false
	}
	contentType := entity.ContentTypeText
	if result.Response == "" {
		contentType = entity.ContentType(firstType)
	}
	return &usecase.SendMessageInput{
		TenantID:       req.TenantID,
		ConversationID: req.ConversationID,
		SenderID:       req.BotID,
		SenderType:     entity.SenderTypeBot,
		ContentType:    contentType,
		Content:        result.Response,
		Metadata: map[string]string{
			"ai_model":      result.Model,
			"ai_confidence": fmt.Sprintf("%.2f", result.Confidence),
		},
		Attachments: attachments,
	}, true
}

// botResponseCallbackWithTimeout is the callback shared with production and
// tests; the timeout covers generation, downloads, uploads, cleanup and send.
func botResponseCallbackWithTimeout(generate *usecase.GenerateAIResponseUseCase, send *usecase.SendMessageUseCase, timeout time.Duration) nats.BotResponseHandler {
	return func(ctx context.Context, req *nats.BotResponseRequest) error {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		result, err := generate.Execute(ctx, &usecase.GenerateAIResponseInput{
			MessageID:      req.MessageID,
			ConversationID: req.ConversationID,
			TenantID:       req.TenantID,
			ChannelID:      req.ChannelID,
			Content:        req.Content,
		})
		if err != nil {
			return err
		}
		if input, ok := botResponseSendInput(req, result); ok {
			_, err = send.Execute(ctx, input)
		}
		return err
	}
}

func botResponseCallback(generate *usecase.GenerateAIResponseUseCase, send *usecase.SendMessageUseCase) nats.BotResponseHandler {
	return botResponseCallbackWithTimeout(generate, send, botResponseTimeout)
}
```

- [ ] **Step 2: Rodar o Verify**

Run: `go test ./cmd/server -run '^TestBotResponse' -count=1 -v`
Expected: PASS (Tasks 2 fechada; `TestBotResponseSendInput`, `TestBotResponseCallback_TotalDeadline`, `TestBotResponseCallback_SendsTextResponse`, `TestBotResponseCallback_DoesNotSendEscalatedOrEmpty`).

---

## Phase 3: Callback no consumidor NATS

> **Execution:** non-blocking — level 3 of the dependency graph. 1 task, one subagent, dispatched as soon as its dependency is approved and committed.

### Task 5: Substituir a closure inline de `SubscribeBotResponse` pelo callback compartilhado

**Depends on:** [4]

**Files:**
- Modify: `cmd/server/main.go:1170-1201` — substituir a closure inline de `aiConsumer.SubscribeBotResponse` por `botResponseCallback(generateAIResponseUC, sendMessageUC)`.

**Verify:** `go test ./cmd/server -count=1 -timeout 180s` → PASS; `rg -n 'SubscribeBotResponse\(ctx, func' cmd/server/main.go` → exit 1 (nenhuma closure inline); `rg -n 'SubscribeBotResponse\(ctx, botResponseCallback\(generateAIResponseUC, sendMessageUC\)\)' cmd/server/main.go` → 1 ocorrência.

**Commit (controller only):** Task isolada (não pareada): o implementador deixa o arquivo sem stage/commit; o controller atualiza o code graph index e commita somente `cmd/server/main.go` após o Verify passar.

**Interfaces:**
- Consumes: `botResponseCallback` (Task 4), `generateAIResponseUC`, `sendMessageUC`, `aiConsumer.SubscribeBotResponse` (F0).
- Produces: `SubscribeBotResponse` usa o callback compartilhado com prazo total; remove o mapeamento inline texto-only que ignorava `result.Attachments` e fixava `ContentTypeText`.

- [ ] **Step 1: Trocar o bloco inline**

Em `cmd/server/main.go`, substituir todo o bloco `if err := aiConsumer.SubscribeBotResponse(ctx, func(ctx context.Context, req *nats.BotResponseRequest) error { ... }); err != nil { logger.Warn("Failed to subscribe to bot response: " + err.Error()) }` (linhas 1170-1201) por:

```go
			// Subscribe to bot response requests
			if err := aiConsumer.SubscribeBotResponse(ctx, botResponseCallback(generateAIResponseUC, sendMessageUC)); err != nil {
				logger.Warn("Failed to subscribe to bot response: " + err.Error())
			}
```

- [ ] **Step 2: Rodar o Verify**

Run: `go test ./cmd/server -count=1 -timeout 180s`
Expected: PASS. Confirmar ausência da closure inline e presença de `botResponseCallback(generateAIResponseUC, sendMessageUC)`.

---

## Phase 4: Wiring multimodal no boot (T80)

> **Execution:** non-blocking — level 4 of the dependency graph. 1 task, one subagent, dispatched as soon as its dependency is approved and committed.

### Task 6: Injetar `SetMultimodalDeps`, `SetMediaSigner` e preservar única inicialização de `mediaStore`

**Depends on:** [5]

**Files:**
- Modify: `cmd/server/main.go:584-585` — após `mediaStore := buildMediaStore()`, adicionar o wiring fatal de `generateAIResponseUC.SetMultimodalDeps(...)` e `botService.SetMediaSigner(...)`.

**Verify:** `go test ./cmd/server -run '^$' -count=1` → exit 0 (compila); `go test ./cmd/server -count=1 -timeout 180s` → PASS; `rg -n 'mediaStore := buildMediaStore\(\)' cmd/server/main.go` → 1 ocorrência; `rg -n 'SetMultimodalDeps\(messageRepo, mediaStore, mediaSigner, aiEgressPolicy, mediaPublicBaseURL\(\)\)' cmd/server/main.go` → 1 ocorrência; `rg -n 'botService\.SetMediaSigner\(mediaSigner, mediaPublicBaseURL\(\)\)' cmd/server/main.go` → 1 ocorrência.

**Commit (controller only):** Task isolada (não pareada): o implementador deixa o arquivo sem stage/commit; o controller atualiza o code graph index e commita somente `cmd/server/main.go` após o Verify passar.

**Interfaces:**
- Consumes: `generateAIResponseUC` (linha 487), `botService` (linha 499), `messageRepo` (`*database.MessageRepository`, já implementa `FindMessageConversationID` pela V4/Task 49), `mediaStore` (linha 584), `mediaSigner` (linha 450), `aiEgressPolicy` (linha 252), `mediaPublicBaseURL()` (`inbound_media.go:43`).
- Produces: boot falha com `logger.Fatal` se `SetMultimodalDeps` rejeitar (ex.: repositório sem consulta de vínculo); `botService` recebe `mediaSigner` e `mediaPublicBaseURL()` no caminho legado; `mediaStore` continua única instância compartilhada por webchat/webhook/attachment/media/handler/use case.

- [ ] **Step 1: Adicionar o wiring após `mediaStore := buildMediaStore()`**

Em `cmd/server/main.go`, manter a declaração existente intacta e inserir imediatamente após a linha 584:

```go
	// Wire multimodal inference before serving requests or consuming NATS.
	// SetMultimodalDeps requires the message link lookup; any failure aborts
	// the boot. The legacy bot path receives the same signer/base.
	if err := generateAIResponseUC.SetMultimodalDeps(messageRepo, mediaStore, mediaSigner, aiEgressPolicy, mediaPublicBaseURL()); err != nil {
		logger.Fatal("Failed to configure multimodal AI response: " + err.Error())
	}
	botService.SetMediaSigner(mediaSigner, mediaPublicBaseURL())
```

Não mover `mediaStore := buildMediaStore()` e não criar segunda inicialização. Não alterar `buildCustomAIProvider` (já passa `CustomAPIStyle: bot.Config.EffectiveCustomAPIStyle()`).

- [ ] **Step 2: Rodar o Verify**

Run: `go test ./cmd/server -run '^$' -count=1` e `go test ./cmd/server -count=1 -timeout 180s`
Expected: PASS. Confirmar por `rg` as três ocorrências únicas listadas no Verify.

---

## Phase 5: Teste do servidor HTTP (achados 1 e 2)

> **Execution:** non-blocking — level 5 of the dependency graph. 1 task, one subagent, dispatched as soon as its dependency is approved and committed.

### Task 7: Testar rota publicada pelo router, timeouts do servidor e margem de escrita

**Depends on:** [6]

**Files:**
- Create: `cmd/server/server_wiring_test.go`

**Verify:** `go test ./cmd/server -run '^Test(NewHTTPServer|PublishedAIRoute|HTTPGenerateResponse)' -count=1 -v` — Expected: FAIL [build failed] (`undefined: newHTTPServer`, `undefined: registerAIRoutes`). RED baseline desta task; Task 8 fecha.

**Commit (controller only):** Par teste+implementação com a Task 8: o arquivo fica sem commit após esta task (o RED é evidência local registrada no report); o controller atualiza o code graph index e commita `cmd/server/server_wiring_test.go` + `cmd/server/main.go` em um único commit após o Verify da Task 8 passar (ver Global Constraints, protocolo por task).

**Interfaces:**
- Consumes: `newHTTPServer(addr string, handler http.Handler) *http.Server` e `registerAIRoutes(protected *gin.RouterGroup, authMiddleware *middleware.AuthMiddleware, aiHandler *handlers.AIHandler, botHandler *handlers.BotHandler)` (ambos produzidos na Task 8), `handlers.NewAIHandler`, `handlers.NewBotHandler`, `handlers.WithAIGenerateWriteBudget` (via `newHTTPServer`), `usecase.NewGenerateAIResponseUseCase`, `usecase.SetMultimodalDeps`, `service.NewAuthService`/`Login` com `testutil.NewMockUserRepository`, `middleware.NewAuthMiddleware`/`Authenticate` e `RequireScope(ScopeAiUse)` reais, `storage.NewMediaSigner`, `testutil.NewMockProducer`, `service.SetCustomProviderBuilder`.
- Produces: prova de (a) `newHTTPServer` preserva `ReadTimeout=15s`, `WriteTimeout=15s`, `IdleTimeout=60s` e aplica o wrapper à rota publicada; (b) `POST /api/v1/ai/generate-response` pelo registro de produção (`registerAIRoutes` chamado pelo `main`) atrás do grupo protegido real (`Authenticate()` + `RequireScope(ScopeAiUse)`) com JWT retorna 200 com anexo assinado (`sig=`/`exp=`, MIME `image/png`) e `POST /api/v1/ai/generate` retorna 404 (sem alias); (c) com `WriteTimeout=1s` e provider bloqueante que ignora ctx, o handler responde `502 BAD_GATEWAY` sanitizado (`"AI generation timed out or was canceled"`) antes do deadline de escrita, com o cliente lendo a resposta (margem preservada).

- [ ] **Step 1: Criar o arquivo de teste**

```go
package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/api/handlers"
	"github.com/msgfy/linktor/internal/api/middleware"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/infrastructure/config"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

type v7swMessageRepo struct{ repository.MessageRepository }

func (v7swMessageRepo) FindMessageConversationID(context.Context, string) (string, error) {
	return "conv-1", nil
}

func (v7swMessageRepo) FindByID(context.Context, string) (*entity.Message, error) {
	return &entity.Message{ID: "msg-1", ConversationID: "conv-1"}, nil
}

type v7swChannelRepo struct {
	repository.ChannelRepository
	ch *entity.Channel
}

func (r v7swChannelRepo) FindByID(context.Context, string) (*entity.Channel, error) { return r.ch, nil }

type v7swConversationRepo struct {
	repository.ConversationRepository
	conv *entity.Conversation
}

func (r v7swConversationRepo) FindByID(context.Context, string) (*entity.Conversation, error) {
	return r.conv, nil
}

type v7swBotRepo struct {
	repository.BotRepository
	bot *entity.Bot
}

func (r v7swBotRepo) FindByChannel(context.Context, string) (*entity.Bot, error) { return r.bot, nil }

type v7swContextRepo struct{ repository.ConversationContextRepository }

func (v7swContextRepo) FindByConversation(context.Context, string) (*entity.ConversationContext, error) {
	return &entity.ConversationContext{ID: "ctx-1", ConversationID: "conv-1"}, nil
}

func (v7swContextRepo) Update(context.Context, *entity.ConversationContext) error { return nil }

type v7swResponseRepo struct{ repository.AIResponseRepository }

func (v7swResponseRepo) Create(context.Context, *entity.AIResponse) error { return nil }

type v7swStore struct{}

func (v7swStore) Upload(_ context.Context, key string, _ []byte, _ string) (string, error) {
	return "https://api.test/api/v1/media/" + key, nil
}
func (v7swStore) Delete(context.Context, string) error { return nil }
func (v7swStore) GetURL(_ context.Context, key string) (string, error) {
	return "https://api.test/api/v1/media/" + key, nil
}
func (v7swStore) Open(context.Context, string) (io.ReadCloser, string, int64, error) {
	return nil, "", 0, io.EOF
}

type v7swProvider struct{ service.AIProvider }

func (v7swProvider) Name() entity.AIProviderType { return entity.AIProviderCustom }
func (v7swProvider) IsAvailable() bool           { return true }
func (v7swProvider) Complete(context.Context, *service.CompletionRequest) (*service.CompletionResponse, error) {
	return &service.CompletionResponse{
		Content: "veja", Model: "m",
		Attachments: []service.MediaAttachment{{Type: "image", MimeType: "image/png", Data: []byte("\x89PNG\r\n\x1a\npngdata"), SizeBytes: 14}},
	}, nil
}

type v7swBlockingProvider struct {
	service.AIProvider
	release chan struct{}
	done    chan struct{}
}

func (p *v7swBlockingProvider) Name() entity.AIProviderType { return entity.AIProviderCustom }
func (p *v7swBlockingProvider) IsAvailable() bool           { return true }
func (p *v7swBlockingProvider) Complete(context.Context, *service.CompletionRequest) (*service.CompletionResponse, error) {
	<-p.release
	close(p.done)
	return nil, context.DeadlineExceeded
}

func v7swHandler(t *testing.T) *handlers.AIHandler {
	t.Helper()
	ch := &entity.Channel{ID: "ch-1", TenantID: "tenant-1", Type: entity.ChannelTypeWebChat, ConnectionStatus: entity.ConnectionStatusConnected, Enabled: true}
	conv := &entity.Conversation{ID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1"}
	bot := &entity.Bot{
		ID: "bot-1", TenantID: "tenant-1", Status: entity.BotStatusActive, Provider: entity.AIProviderCustom,
		Model: "m", Channels: []string{"ch-1"},
		Config: entity.BotConfig{CustomBaseURL: "https://ai.example/v1"},
	}
	uc := usecase.NewGenerateAIResponseUseCase(
		service.NewAIProviderFactory(), v7swBotRepo{bot: bot}, v7swResponseRepo{},
		service.NewConversationContextService(v7swContextRepo{}, nil), nil, testutil.NewMockProducer(),
		v7swChannelRepo{ch: ch}, v7swConversationRepo{conv: conv},
	)
	require.NoError(t, uc.SetMultimodalDeps(v7swMessageRepo{}, v7swStore{}, storage.NewMediaSigner("secret", "https://api.test", time.Hour), egress.Policy{AllowLocal: true}, "https://api.test"))
	return handlers.NewAIHandler(nil, nil, uc, nil, nil, nil, egress.Policy{})
}

func v7swAuth(t *testing.T) (*service.AuthService, string) {
	t.Helper()
	userRepo := testutil.NewMockUserRepository()
	hash, err := bcrypt.GenerateFromPassword([]byte("password123"), bcrypt.MinCost)
	require.NoError(t, err)
	user := &entity.User{
		ID: "user-1", TenantID: "tenant-1", Email: "admin@test.com",
		PasswordHash: string(hash), Name: "Admin", Role: entity.UserRoleAdmin, Status: entity.UserStatusActive,
	}
	userRepo.Users[user.ID] = user
	authService := service.NewAuthService(userRepo, &config.JWTConfig{
		Secret:          "test-secret-key-for-jwt-signing",
		AccessTokenTTL:  15,
		RefreshTokenTTL: 168,
		Issuer:          "linktor-test",
	})
	login, err := authService.Login(t.Context(), "admin@test.com", "password123")
	require.NoError(t, err)
	return authService, login.AccessToken
}

func v7swRouter(t *testing.T, h *handlers.AIHandler) (*gin.Engine, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(gin.Recovery())
	authService, token := v7swAuth(t)
	authMiddleware := middleware.NewAuthMiddleware(authService, nil)
	api := router.Group("/api/v1")
	protected := api.Group("")
	protected.Use(authMiddleware.Authenticate())
	// Production route registration (same function cmd/server/main.go calls),
	// including the ai:use scope gate on the protected group.
	registerAIRoutes(protected, authMiddleware, h, handlers.NewBotHandler(nil))
	return router, token
}

func TestNewHTTPServer_PreservesTimeoutsAndWrapsRouter(t *testing.T) {
	var sawDeadline bool
	router := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, sawDeadline = r.Context().Deadline()
	})
	srv := newHTTPServer("127.0.0.1:0", router)
	assert.Equal(t, 15*time.Second, srv.ReadTimeout)
	assert.Equal(t, 15*time.Second, srv.WriteTimeout)
	assert.Equal(t, 60*time.Second, srv.IdleTimeout)
	require.NotNil(t, srv.Handler)
	rec := httptest.NewRecorder()
	srv.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/ai/generate-response", nil))
	assert.True(t, sawDeadline, "published AI generate path must enter WithAIGenerateWriteBudget")
}

func TestPublishedAIRoute_GenerateResponseAndNoAlias(t *testing.T) {
	service.SetCustomProviderBuilder(func(*entity.Bot) service.AIProvider { return v7swProvider{} })
	t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })
	h := v7swHandler(t)
	router, token := v7swRouter(t, h)
	srv := newHTTPServer("", router)
	ts := httptest.NewUnstartedServer(srv.Handler)
	ts.Start()
	t.Cleanup(ts.Close)

	const reqBody = `{"message_id":"msg-1","conversation_id":"conv-1","channel_id":"ch-1","content":"analise","bot_id":"bot-1"}`
	do := func(path string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, ts.URL+path, strings.NewReader(reqBody))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := ts.Client().Do(req)
		require.NoError(t, err)
		return resp
	}
	resp := do("/api/v1/ai/generate-response")
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var envelope struct {
		Data struct {
			Response    string `json:"response"`
			Attachments []struct {
				URL      string `json:"url"`
				MimeType string `json:"mime_type"`
			} `json:"attachments"`
		} `json:"data"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&envelope))
	assert.Equal(t, "veja", envelope.Data.Response)
	require.Len(t, envelope.Data.Attachments, 1)
	assert.Contains(t, envelope.Data.Attachments[0].URL, "sig=")
	assert.Contains(t, envelope.Data.Attachments[0].URL, "exp=")
	assert.Equal(t, "image/png", envelope.Data.Attachments[0].MimeType)

	alias := do("/api/v1/ai/generate")
	defer alias.Body.Close()
	assert.Equal(t, http.StatusNotFound, alias.StatusCode, "contract is aligned to the published route; no alias")
}

func TestHTTPGenerateResponse_TimeoutWritesWithinMargin(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	releaseProvider := func() { once.Do(func() { close(release) }) }
	provider := &v7swBlockingProvider{release: release, done: make(chan struct{})}
	service.SetCustomProviderBuilder(func(*entity.Bot) service.AIProvider { return provider })
	t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })

	h := v7swHandler(t)
	router, token := v7swRouter(t, h)
	srv := newHTTPServer("", router)
	ts := httptest.NewUnstartedServer(srv.Handler)
	ts.Config.WriteTimeout = time.Second
	ts.Config.ReadTimeout = 15 * time.Second
	ts.Start()
	t.Cleanup(ts.Close)
	t.Cleanup(func() {
		releaseProvider()
		select {
		case <-provider.done:
		case <-time.After(2 * time.Second):
		}
	})

	client := ts.Client()
	client.Timeout = 3 * time.Second
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/ai/generate-response", strings.NewReader(`{"message_id":"msg-1","conversation_id":"conv-1","channel_id":"ch-1","content":"analise","bot_id":"bot-1"}`))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	start := time.Now()
	resp, err := client.Do(req)
	require.NoError(t, err, "client must read the 502 before the server WriteTimeout")
	defer resp.Body.Close()
	require.Equal(t, http.StatusBadGateway, resp.StatusCode)
	assert.Less(t, time.Since(start), 2*time.Second)
	var envelope struct {
		Success bool `json:"success"`
		Error   *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&envelope))
	require.NotNil(t, envelope.Error)
	assert.Equal(t, "BAD_GATEWAY", envelope.Error.Code)
	assert.Equal(t, "AI generation timed out or was canceled", envelope.Error.Message)
}
```

- [ ] **Step 2: Rodar o Verify e registrar o RED**

Run: `go test ./cmd/server -run '^Test(NewHTTPServer|PublishedAIRoute|HTTPGenerateResponse)' -count=1 -v`
Expected: FAIL [build failed] — `undefined: newHTTPServer`, `undefined: registerAIRoutes`.

---

## Phase 6: Wiring do servidor HTTP (achado 2)

> **Execution:** non-blocking — level 6 of the dependency graph. 1 task, one subagent, dispatched as soon as its dependency is approved and committed.

### Task 8: Extrair `registerAIRoutes` e `newHTTPServer`, instalar `WithAIGenerateWriteBudget` mantendo os timeouts

**Depends on:** [7]

**Files:**
- Modify: `cmd/server/main.go:1544-1559` — extrair o bloco do grupo `/ai` para `func registerAIRoutes(protected *gin.RouterGroup, authMiddleware *middleware.AuthMiddleware, aiHandler *handlers.AIHandler, botHandler *handlers.BotHandler)` e chamá-la no `main`.
- Modify: `cmd/server/main.go:1829-1836` — substituir o literal `&http.Server{...}` por `newHTTPServer(fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.Port), router)` e adicionar `newHTTPServer` (ex.: antes de `buildMediaStore`).

**Verify:** `go test ./cmd/server -run '^Test(NewHTTPServer|PublishedAIRoute|HTTPGenerateResponse)' -count=1 -v` → PASS; `go test ./cmd/server -run '^$' -count=1` → exit 0 (compila); `rg -n 'func registerAIRoutes\(' cmd/server/main.go` → 1 ocorrência; `rg -n 'registerAIRoutes\(protected, authMiddleware, aiHandler, botHandler\)' cmd/server/main.go` → 1; `rg -n 'Handler:\s+handlers\.WithAIGenerateWriteBudget\(handler\)' cmd/server/main.go` → 1 ocorrência; `rg -n 'WriteTimeout:\s+15 \* time\.Second' cmd/server/main.go` → 1; `rg -n 'ReadTimeout:\s+15 \* time\.Second' cmd/server/main.go` → 1; `rg -n 'IdleTimeout:\s+60 \* time\.Second' cmd/server/main.go` → 1; `rg -n 'ai\.POST\("/generate-response"' cmd/server/main.go` → 1; `rg -n 'ai\.POST\("/generate"' cmd/server/main.go` → exit 1. Orçamento NATS intacto: `git diff -- internal/infrastructure/nats` → vazio (árvore de trabalho) e `git diff feat/ai-multimodal-f0-fundacao...HEAD -- internal/infrastructure/nats` → vazio (histórico).

**Commit (controller only):** Par teste+implementação com a Task 7: após o Verify passar, o controller atualiza o code graph index e commita `cmd/server/server_wiring_test.go` (Task 7) + `cmd/server/main.go` (Task 8) em um único commit, garantindo estado compilável; envia o par ao `revisor-pleno` (fallback `revisor-senior`).

**Interfaces:**
- Consumes: `handlers.WithAIGenerateWriteBudget` (V4, disponível em F0), `handlers`/`http`/`gin`/`middleware` já importados em `main.go`, `router`, `protected`, `authMiddleware`, `aiHandler`, `botHandler`, `cfg.Server.Host`, `cfg.Server.Port`.
- Produces: `func registerAIRoutes(protected *gin.RouterGroup, authMiddleware *middleware.AuthMiddleware, aiHandler *handlers.AIHandler, botHandler *handlers.BotHandler)` com o grupo `/ai`, o middleware `RequireScope(ScopeAiUse)` e a rota publicada `POST /generate-response` (sem alias), compartilhada entre `main` e o teste; `func newHTTPServer(addr string, handler http.Handler) *http.Server` com `Addr: addr`, `Handler: handlers.WithAIGenerateWriteBudget(handler)`, `ReadTimeout: 15 * time.Second`, `WriteTimeout: 15 * time.Second`, `IdleTimeout: 60 * time.Second`. Mantém a rota publicada e o orçamento NATS (fora do wrapper HTTP) inalterados.

- [ ] **Step 1: Extrair `registerAIRoutes`, adicionar `newHTTPServer` e usar no `main`**

Adicionar `registerAIRoutes` (por exemplo, logo antes de `func newHTTPServer`):

```go
// registerAIRoutes mounts the AI endpoints on the protected API group. The
// production router and the server wiring test share this registration so the
// published route and its ai:use scope gate are exercised through the real
// middleware chain.
func registerAIRoutes(protected *gin.RouterGroup, authMiddleware *middleware.AuthMiddleware, aiHandler *handlers.AIHandler, botHandler *handlers.BotHandler) {
	ai := protected.Group("/ai")
	// Gate de escopo para chamadas por API key (no-op para JWT/humanos).
	ai.Use(authMiddleware.RequireScope(middleware.ScopeAiUse))
	{
		ai.GET("/providers", aiHandler.ListProviders)
		ai.POST("/custom-models", botHandler.CustomModels)
		ai.GET("/providers/:provider/models", aiHandler.GetModels)
		ai.POST("/complete", aiHandler.Complete)
		ai.POST("/providers/:provider/validate", aiHandler.ValidateProviderModels)
		ai.POST("/classify-intent", aiHandler.ClassifyIntent)
		ai.POST("/analyze-sentiment", aiHandler.AnalyzeSentiment)
		ai.POST("/generate-response", aiHandler.GenerateResponse)
		ai.POST("/analyze-message", aiHandler.AnalyzeMessage)
		ai.POST("/escalate", aiHandler.Escalate)
	}
}
```

E substituir o bloco `// AI` em `cmd/server/main.go:1544-1559` por:

```go
			// AI
			registerAIRoutes(protected, authMiddleware, aiHandler, botHandler)
```

Adicionar a função `newHTTPServer` (por exemplo, logo antes de `func buildMediaStore`):

```go
// newHTTPServer builds the production HTTP server. WithAIGenerateWriteBudget
// wraps the router outside Gin so the AI generate-response budget starts before
// routing/auth/body binding and bounds the body read to the pre-margin window;
// 15s WriteTimeout keeps a 3s reserve to write the response (15 - min(3, 15/5)
// = 12s budget). The NATS callback budget is independent and unchanged.
func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:         addr,
		Handler:      handlers.WithAIGenerateWriteBudget(handler),
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}
}
```

E substituir em `cmd/server/main.go:1830-1836`:

```go
	// Create HTTP server
	srv := newHTTPServer(fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.Port), router)
```

A rota em `cmd/server/main.go:1556` permanece `ai.POST("/generate-response", aiHandler.GenerateResponse)` dentro de `registerAIRoutes`; nenhum alias é criado.

- [ ] **Step 2: Rodar o Verify**

Run: `go test ./cmd/server -run '^Test(NewHTTPServer|PublishedAIRoute|HTTPGenerateResponse)' -count=1 -v`
Expected: PASS (Tasks 7 fechada; rota publicada 200 pelo registro de produção com auth real, alias 404, timeout com margem, timeouts preservados).

---

## Phase 7: Integração ponta a ponta (T81)

> **Execution:** non-blocking — level 7 of the dependency graph. 2 tasks, one subagent each, dispatched as they become available.

### Task 9: Provar integração dos dois estilos até `PublishOutbound` e escalonamento (com JetStream descartável quando configurado)

**Depends on:** [3, 8]

**Files:**
- Create: `cmd/server/multimodal_integration_test.go`

**Verify:** `go test ./cmd/server -run '^TestGenerateAIResponse_Integration' -count=1 -timeout 180s -v` (sem `AI_MULTIMODAL_TEST_NATS_URL`) → PASS, com `TestGenerateAIResponse_Integration` (Chat e Responses, callback real direto) e `TestGenerateAIResponse_IntegrationEscalation`; com `AI_MULTIMODAL_TEST_NATS_URL` apontando para `nats-server -js` descartável → PASS com entrega real via `SubscribeBotResponse` (script no Gate final).

**Commit (controller only):** Task isolada (não pareada): o implementador deixa o arquivo sem stage/commit; o controller atualiza o code graph index e commita somente `cmd/server/multimodal_integration_test.go` após o Verify passar.

**Interfaces:**
- Consumes: `botResponseCallback` (Task 4), `buildCustomAIProvider`, `service.SetCustomProviderBuilder`, `usecase.NewGenerateAIResponseUseCase`/`SetMultimodalDeps`, `usecase.NewSendMessageUseCase`, `storage.NewMediaSigner`, `media.ProxyURL`, `storage.MediaKeyFromURL`, `testutil.NewMockProducer`, `nats.NewClient`/`NewAIConsumer`/`SubscribeBotResponse`/`NewProducer`/`PublishBotResponse`, `config.NATSConfig`, `jetstream.WithPurgeSubject`, `entity.CustomAPIStyleChatCompletions`/`CustomAPIStyleResponses`.
- Produces: (a) para cada estilo, request ao endpoint custom contém `"type":"image_url"`/`"type":"input_image"` com URL de entrada assinada (`sig=`/`exp=`) e mídia sem `"text":""`; (b) `PublishOutbound` capturado pelo `MockProducer` traz `ContentType="image"`, `Content=""`, anexo `image/png` com URL durável sem assinatura; (c) o objeto existe no storage sob a key extraída da URL; (d) a mensagem persistida e `promptData["output_attachments"]` referenciam a mesma URL durável, e o prompt da auditoria não contém `sig=`/`exp=`; (e) escalonamento não grava objetos, **não tenta nenhum upload (`uploadCount() == 0`, não apenas storage vazio no fim)**, não publica outbound, não cria mensagem e não referencia `output_attachments`; (f) quando `AI_MULTIMODAL_TEST_NATS_URL` está definido, a entrega acontece pela inscrição real `SubscribeBotResponse` com ACK confirmado e cleanup de consumer/subject.

- [ ] **Step 1: Criar o arquivo de teste**

```go
package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/infrastructure/config"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var v7intPNG = []byte("\x89PNG\r\n\x1a\npngdata")

type v7intMessageRepo struct {
	repository.MessageRepository
	mu          sync.Mutex
	convID      string
	msg         *entity.Message
	created     []*entity.Message
	attachments []*entity.MessageAttachment
}

func (r *v7intMessageRepo) FindMessageConversationID(context.Context, string) (string, error) {
	return r.convID, nil
}

func (r *v7intMessageRepo) FindByID(context.Context, string) (*entity.Message, error) {
	return r.msg, nil
}

func (r *v7intMessageRepo) Create(_ context.Context, m *entity.Message) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.created = append(r.created, m)
	return nil
}

func (r *v7intMessageRepo) CreateAttachment(_ context.Context, a *entity.MessageAttachment) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.attachments = append(r.attachments, a)
	return nil
}

func (r *v7intMessageRepo) UpdateStatus(context.Context, string, entity.MessageStatus, string) error {
	return nil
}

type v7intChannelRepo struct {
	repository.ChannelRepository
	ch *entity.Channel
}

func (r v7intChannelRepo) FindByID(context.Context, string) (*entity.Channel, error) { return r.ch, nil }

type v7intConversationRepo struct {
	repository.ConversationRepository
	conv *entity.Conversation
}

func (r v7intConversationRepo) FindByID(context.Context, string) (*entity.Conversation, error) {
	return r.conv, nil
}

func (r v7intConversationRepo) Update(context.Context, *entity.Conversation) error { return nil }

type v7intContactRepo struct {
	repository.ContactRepository
	contact *entity.Contact
}

func (r v7intContactRepo) FindByID(context.Context, string) (*entity.Contact, error) {
	return r.contact, nil
}

func (r v7intContactRepo) FindIdentitiesByContact(context.Context, string) ([]*entity.ContactIdentity, error) {
	return []*entity.ContactIdentity{{ChannelType: string(entity.ChannelTypeWebChat), Identifier: "visitor-1"}}, nil
}

type v7intBotRepo struct {
	repository.BotRepository
	bot *entity.Bot
}

func (r v7intBotRepo) FindByChannel(context.Context, string) (*entity.Bot, error) { return r.bot, nil }

type v7intContextRepo struct {
	repository.ConversationContextRepository
	convID string
}

func (r v7intContextRepo) FindByConversation(context.Context, string) (*entity.ConversationContext, error) {
	return &entity.ConversationContext{ID: "ctx-" + r.convID, ConversationID: r.convID}, nil
}

func (r v7intContextRepo) Update(context.Context, *entity.ConversationContext) error { return nil }

type v7intResponseRepo struct {
	repository.AIResponseRepository
	mu   sync.Mutex
	last *entity.AIResponse
}

func (r *v7intResponseRepo) Create(_ context.Context, a *entity.AIResponse) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.last = a
	return nil
}

func (r *v7intResponseRepo) lastResponse() *entity.AIResponse {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last
}

type v7intStore struct {
	mu             sync.Mutex
	objects        map[string][]byte
	uploadAttempts int
}

func (s *v7intStore) Upload(_ context.Context, key string, data []byte, _ string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.uploadAttempts++
	if s.objects == nil {
		s.objects = map[string][]byte{}
	}
	s.objects[key] = append([]byte(nil), data...)
	return media.ProxyURL("https://api.test", key), nil
}

func (s *v7intStore) Delete(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.objects, key)
	return nil
}

func (s *v7intStore) GetURL(_ context.Context, key string) (string, error) {
	return media.ProxyURL("https://api.test", key), nil
}

func (s *v7intStore) Open(context.Context, string) (io.ReadCloser, string, int64, error) {
	return nil, "", 0, io.EOF
}

func (s *v7intStore) objectCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.objects)
}

func (s *v7intStore) uploadCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.uploadAttempts
}

func (s *v7intStore) object(key string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.objects[key]
	return append([]byte(nil), b...), ok
}

type v7intFixture struct {
	tenant   string
	msgRepo  *v7intMessageRepo
	store    *v7intStore
	producer *testutil.MockProducer
	respRepo *v7intResponseRepo
	callback nats.BotResponseHandler
	req      *nats.BotResponseRequest
	body     func() string
}

func newV7intFixture(t *testing.T, style string, threshold float64, withInputAttachment bool) *v7intFixture {
	t.Helper()
	runID := uuid.NewString()
	tenant := "tenant-" + runID
	channelID := "ch-" + runID
	convID := "conv-" + runID
	contactID := "contact-" + runID
	botID := "bot-" + runID
	msgID := "msg-" + runID

	var bodyMu sync.Mutex
	var captured string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodyMu.Lock()
		captured = string(b)
		bodyMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		png := base64.StdEncoding.EncodeToString(v7intPNG)
		switch r.URL.Path {
		case "/v1/chat/completions":
			_, _ = w.Write([]byte(`{"id":"chatcmpl-v7","object":"chat.completion","model":"m","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,` + png + `"}}]}}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
		case "/v1/responses":
			_, _ = w.Write([]byte(`{"id":"resp-v7","model":"m","status":"completed","output":[{"type":"image_generation_call","status":"completed","result":"` + png + `"}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	service.SetCustomProviderBuilder(func(bot *entity.Bot) service.AIProvider { return buildCustomAIProvider(bot, true) })
	t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })

	ch := &entity.Channel{ID: channelID, TenantID: tenant, Type: entity.ChannelTypeWebChat, ConnectionStatus: entity.ConnectionStatusConnected, Enabled: true}
	conv := &entity.Conversation{ID: convID, TenantID: tenant, ChannelID: channelID, ContactID: contactID}
	contact := &entity.Contact{ID: contactID, TenantID: tenant}
	bot := &entity.Bot{
		ID: botID, TenantID: tenant, Status: entity.BotStatusActive, Provider: entity.AIProviderCustom,
		Model: "m", Channels: []string{channelID},
		Config: entity.BotConfig{CustomBaseURL: srv.URL + "/v1/", CustomAPIKey: "sk-intg", CustomAPIStyle: style, ConfidenceThreshold: threshold},
	}
	var inputAttachments []*entity.MessageAttachment
	if withInputAttachment {
		inputAttachments = []*entity.MessageAttachment{{
			ID: "att-" + runID, Type: "image", MimeType: "image/png", Filename: "a.png",
			URL: media.ProxyURL("https://api.test", "attachments/"+tenant+"/in.png"),
		}}
	}
	msgRepo := &v7intMessageRepo{convID: convID, msg: &entity.Message{ID: msgID, ConversationID: convID, Attachments: inputAttachments}}
	store := &v7intStore{}
	producer := testutil.NewMockProducer()
	respRepo := &v7intResponseRepo{}
	uc := usecase.NewGenerateAIResponseUseCase(
		service.NewAIProviderFactory(), v7intBotRepo{bot: bot}, respRepo,
		service.NewConversationContextService(v7intContextRepo{convID: convID}, nil), nil, producer,
		v7intChannelRepo{ch: ch}, v7intConversationRepo{conv: conv},
	)
	require.NoError(t, uc.SetMultimodalDeps(msgRepo, store, storage.NewMediaSigner("secret", "https://api.test", time.Hour), egress.Policy{AllowLocal: true}, "https://api.test"))
	sendUC := usecase.NewSendMessageUseCase(msgRepo, v7intConversationRepo{conv: conv}, v7intChannelRepo{ch: ch}, v7intContactRepo{contact: contact}, producer)

	return &v7intFixture{
		tenant: tenant, msgRepo: msgRepo, store: store, producer: producer, respRepo: respRepo,
		callback: botResponseCallback(uc, sendUC),
		req:      &nats.BotResponseRequest{MessageID: msgID, ConversationID: convID, TenantID: tenant, ChannelID: channelID, BotID: botID, Content: ""},
		body: func() string {
			bodyMu.Lock()
			defer bodyMu.Unlock()
			return captured
		},
	}
}

func v7intDeliverViaJetStream(t *testing.T, endpoint string, callback nats.BotResponseHandler, req *nats.BotResponseRequest) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	client, err := nats.NewClient(&config.NATSConfig{URL: endpoint, StreamReplicas: 1})
	require.NoError(t, err)
	t.Cleanup(client.Close)
	ai := nats.NewAIConsumer(client)
	require.NoError(t, ai.EnsureStream(ctx))
	subject := nats.SubjectBotResponse(req.TenantID)
	t.Cleanup(func() {
		ai.Stop()
		cleanupCtx, cancelCleanup := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancelCleanup()
		stream, err := client.JetStream().Stream(cleanupCtx, nats.StreamAI)
		if err != nil {
			return
		}
		_ = stream.DeleteConsumer(cleanupCtx, nats.ConsumerAIResponder)
		_ = stream.Purge(cleanupCtx, jetstream.WithPurgeSubject(subject))
	})

	done := make(chan error, 1)
	require.NoError(t, ai.SubscribeBotResponse(ctx, func(deliveryCtx context.Context, r *nats.BotResponseRequest) error {
		err := callback(deliveryCtx, r)
		select {
		case done <- err:
		default:
		}
		return err
	}))
	require.NoError(t, nats.NewProducer(client).PublishBotResponse(ctx, req))
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	consumer, err := client.JetStream().Consumer(ctx, nats.StreamAI, nats.ConsumerAIResponder)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		info, err := consumer.Info(ctx)
		return err == nil && info != nil && info.NumAckPending == 0 && info.NumPending == 0 &&
			info.Delivered.Consumer > 0 && info.AckFloor.Consumer == info.Delivered.Consumer
	}, 5*time.Second, 20*time.Millisecond)
}

func TestGenerateAIResponse_Integration(t *testing.T) {
	for _, style := range []string{entity.CustomAPIStyleChatCompletions, entity.CustomAPIStyleResponses} {
		t.Run(style, func(t *testing.T) {
			f := newV7intFixture(t, style, 0, true)
			if endpoint := os.Getenv("AI_MULTIMODAL_TEST_NATS_URL"); endpoint != "" {
				v7intDeliverViaJetStream(t, endpoint, f.callback, f.req)
			} else {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				require.NoError(t, f.callback(ctx, f.req))
			}

			body := f.body()
			assert.Contains(t, body, "sig=", "input attachment URL must be signed in the provider request")
			assert.Contains(t, body, "exp=")
			assert.Contains(t, body, "in.png?exp=")
			assert.NotContains(t, body, `"text":""`, "media parts must omit the empty text key")
			if style == entity.CustomAPIStyleResponses {
				assert.Contains(t, body, `"type":"input_image"`)
			} else {
				assert.Contains(t, body, `"type":"image_url"`)
			}

			require.Len(t, f.producer.OutboundMessages, 1)
			ob := f.producer.OutboundMessages[0]
			assert.Empty(t, ob.Content)
			assert.Equal(t, string(entity.ContentTypeImage), ob.ContentType)
			require.Len(t, ob.Attachments, 1)
			att := ob.Attachments[0]
			assert.Equal(t, "image", att.Type)
			assert.Equal(t, "image/png", att.MimeType)
			assert.Contains(t, att.URL, "/api/v1/media/attachments/"+f.tenant+"/ai/")
			assert.NotContains(t, att.URL, "sig=")
			assert.NotContains(t, att.URL, "exp=")
			key, ok := storage.MediaKeyFromURL(att.URL)
			require.True(t, ok)
			stored, ok := f.store.object(key)
			require.True(t, ok, "stored object must exist for the durable URL")
			assert.Equal(t, v7intPNG, stored)

			f.msgRepo.mu.Lock()
			require.Len(t, f.msgRepo.created, 1)
			created := f.msgRepo.created[0]
			require.Len(t, f.msgRepo.attachments, 1)
			persisted := f.msgRepo.attachments[0]
			f.msgRepo.mu.Unlock()
			assert.Empty(t, created.Content)
			assert.Equal(t, entity.ContentTypeImage, created.ContentType)
			assert.Equal(t, entity.SenderTypeBot, created.SenderType)
			assert.Equal(t, att.URL, persisted.URL)
			assert.Equal(t, "m", ob.Metadata["ai_model"])
			assert.Equal(t, "0.85", ob.Metadata["ai_confidence"])

			audit := f.respRepo.lastResponse()
			require.NotNil(t, audit)
			refs, ok := audit.Prompt["output_attachments"].([]map[string]interface{})
			require.True(t, ok, "audit must reference output attachments")
			require.Len(t, refs, 1)
			assert.Equal(t, att.URL, refs[0]["url"])
			assert.Equal(t, "image/png", refs[0]["mime_type"])
			promptJSON, err := json.Marshal(audit.Prompt)
			require.NoError(t, err)
			assert.Contains(t, string(promptJSON), "attachments/"+f.tenant+"/in.png")
			assert.NotContains(t, string(promptJSON), "sig=")
			assert.NotContains(t, string(promptJSON), "exp=")
		})
	}
}

func TestGenerateAIResponse_IntegrationEscalation(t *testing.T) {
	f := newV7intFixture(t, entity.CustomAPIStyleResponses, 0.99, false)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	require.NoError(t, f.callback(ctx, f.req))

	assert.Zero(t, f.store.uploadCount(), "escalated result must not attempt any upload")
	assert.Zero(t, f.store.objectCount())
	assert.Empty(t, f.producer.OutboundMessages)
	f.msgRepo.mu.Lock()
	assert.Empty(t, f.msgRepo.created)
	f.msgRepo.mu.Unlock()
	audit := f.respRepo.lastResponse()
	require.NotNil(t, audit)
	_, hasOutput := audit.Prompt["output_attachments"]
	assert.False(t, hasOutput, "escalated result must not reference output attachments")
}
```

- [ ] **Step 2: Rodar o Verify (sem e com JetStream descartável)**

Sem `AI_MULTIMODAL_TEST_NATS_URL`:
Run: `go test ./cmd/server -run '^TestGenerateAIResponse_Integration' -count=1 -timeout 180s -v`
Expected: PASS (Chat, Responses e Escalation; callback direto).

Com `nats-server -js` descartável (bloco no Gate final) e `AI_MULTIMODAL_TEST_NATS_URL` definido:
Run: `go test ./cmd/server -run '^TestGenerateAIResponse_Integration' -count=1 -timeout 180s -v`
Expected: PASS com entrega via `SubscribeBotResponse` real e ACKs confirmados.

---

### Task 10: Provar rajada na mesma conversa com bot não-custom (janela de contexto preservada)

**Depends on:** [8]

**Files:**
- Create: `cmd/server/multimodal_burst_test.go`

**Verify:** sem `AI_MULTIMODAL_TEST_NATS_URL`: `go test ./cmd/server -run '^TestGenerateAIResponse_IntegrationSameConversationBurst$' -count=1 -v` → PASS (skip por variável ausente). Com `AI_MULTIMODAL_TEST_NATS_URL` em `nats-server -js` descartável: `go test ./cmd/server -run '^TestGenerateAIResponse_IntegrationSameConversationBurst$' -count=1 -timeout 180s -v` → PASS (duas entregas na mesma conversa processadas em série; a segunda confirmada como pendente de ACK via JetStream antes de liberar a primeira; janela com `native-1` e `native-2`).

**Commit (controller only):** Task isolada (não pareada): o implementador deixa o arquivo sem stage/commit; o controller atualiza o code graph index e commita somente `cmd/server/multimodal_burst_test.go` após o Verify passar.

**Interfaces:**
- Consumes: `botResponseCallback` (Task 4), `nats.NewClient`/`NewAIConsumer`/`SubscribeBotResponse`/`NewProducer`/`PublishBotResponse`, `config.NATSConfig`, `jetstream.WithPurgeSubject`, `service.NewAIProviderFactory().Register`, `service.NewConversationContextService`, `usecase.NewGenerateAIResponseUseCase`/`SetMultimodalDeps`, `testutil.NewMockProducer`, `entity.AIProviderOpenAI`.
- Produces: prova de que a serialização por conversa do consumidor (V5) preserva a janela de contexto para bot não-custom: antes de liberar a primeira entrega, o JetStream confirma que a segunda está entregue e pendente de ACK (`NumAckPending == 2`, `NumPending == 0`), sem nenhum `Update` da segunda; depois da liberação, a janela tem exatamente `native-1` e `native-2` na ordem.

- [ ] **Step 1: Criar o arquivo de teste**

```go
package main

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/infrastructure/config"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type v7burstProvider struct{ service.AIProvider }

func (*v7burstProvider) Name() entity.AIProviderType { return entity.AIProviderOpenAI }
func (*v7burstProvider) IsAvailable() bool           { return true }

func (*v7burstProvider) Complete(_ context.Context, req *service.CompletionRequest) (*service.CompletionResponse, error) {
	return &service.CompletionResponse{Content: req.Messages[len(req.Messages)-1].Content, Model: "m", FinishReason: "stop"}, nil
}

type v7burstMessageRepo struct {
	repository.MessageRepository
	convID string
}

func (r v7burstMessageRepo) FindMessageConversationID(context.Context, string) (string, error) {
	return r.convID, nil
}

func (r v7burstMessageRepo) FindByID(_ context.Context, id string) (*entity.Message, error) {
	return &entity.Message{ID: id, ConversationID: r.convID}, nil
}

type v7burstBotRepo struct {
	repository.BotRepository
	bot *entity.Bot
}

func (r v7burstBotRepo) FindByChannel(context.Context, string) (*entity.Bot, error) { return r.bot, nil }

type v7burstChannelRepo struct {
	repository.ChannelRepository
	ch *entity.Channel
}

func (r v7burstChannelRepo) FindByID(context.Context, string) (*entity.Channel, error) { return r.ch, nil }

type v7burstConversationRepo struct {
	repository.ConversationRepository
	conv *entity.Conversation
}

func (r v7burstConversationRepo) FindByID(context.Context, string) (*entity.Conversation, error) {
	return r.conv, nil
}

type v7burstResponseRepo struct{ repository.AIResponseRepository }

func (v7burstResponseRepo) Create(context.Context, *entity.AIResponse) error { return nil }

type v7burstContextRepo struct {
	repository.ConversationContextRepository
	mu       sync.Mutex
	windows  map[string][]entity.ContextMessage
	updating chan string
	release  <-chan struct{}
}

func (r *v7burstContextRepo) FindByConversation(_ context.Context, id string) (*entity.ConversationContext, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return &entity.ConversationContext{
		ID: "ctx-" + id, ConversationID: id,
		ContextWindow: append([]entity.ContextMessage(nil), r.windows[id]...),
	}, nil
}

func (r *v7burstContextRepo) Update(ctx context.Context, c *entity.ConversationContext) error {
	last := c.ContextWindow[len(c.ContextWindow)-1].Content
	r.updating <- last
	if last == "native-1" {
		select {
		case <-r.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	r.windows[c.ConversationID] = append([]entity.ContextMessage(nil), c.ContextWindow...)
	return nil
}

func TestGenerateAIResponse_IntegrationSameConversationBurst(t *testing.T) {
	endpoint := os.Getenv("AI_MULTIMODAL_TEST_NATS_URL")
	if endpoint == "" {
		t.Skip("AI_MULTIMODAL_TEST_NATS_URL não definido")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	client, err := nats.NewClient(&config.NATSConfig{URL: endpoint, StreamReplicas: 1})
	require.NoError(t, err)
	t.Cleanup(client.Close)
	ai := nats.NewAIConsumer(client)
	require.NoError(t, ai.EnsureStream(ctx))

	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseFirst := func() { releaseOnce.Do(func() { close(release) }) }

	runID := uuid.NewString()
	tenant := "tenant-" + runID
	channelID := "ch-" + runID
	convID := "conv-" + runID
	ch := &entity.Channel{ID: channelID, TenantID: tenant, Type: entity.ChannelTypeWebChat, ConnectionStatus: entity.ConnectionStatusConnected, Enabled: true}
	conv := &entity.Conversation{ID: convID, TenantID: tenant, ChannelID: channelID}
	bot := &entity.Bot{
		ID: "bot-" + runID, TenantID: tenant, Status: entity.BotStatusActive, Provider: entity.AIProviderOpenAI,
		Model: "m", Channels: []string{channelID},
		Config: entity.BotConfig{ConfidenceThreshold: 0.99, ContextWindowSize: 10},
	}
	repo := &v7burstContextRepo{
		windows:  map[string][]entity.ContextMessage{},
		updating: make(chan string, 4),
		release:  release,
	}
	factory := service.NewAIProviderFactory()
	factory.Register(&v7burstProvider{})
	uc := usecase.NewGenerateAIResponseUseCase(
		factory, v7burstBotRepo{bot: bot}, v7burstResponseRepo{},
		service.NewConversationContextService(repo, nil), nil, testutil.NewMockProducer(),
		v7burstChannelRepo{ch: ch}, v7burstConversationRepo{conv: conv},
	)
	require.NoError(t, uc.SetMultimodalDeps(v7burstMessageRepo{convID: convID}, nil, nil, egress.Policy{}, ""))

	subject := nats.SubjectBotResponse(tenant)
	t.Cleanup(func() {
		ai.Stop()
		cleanupCtx, cancelCleanup := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancelCleanup()
		stream, err := client.JetStream().Stream(cleanupCtx, nats.StreamAI)
		if err != nil {
			return
		}
		_ = stream.DeleteConsumer(cleanupCtx, nats.ConsumerAIResponder)
		_ = stream.Purge(cleanupCtx, jetstream.WithPurgeSubject(subject))
	})

	done := make(chan error, 2)
	callback := botResponseCallback(uc, nil)
	require.NoError(t, ai.SubscribeBotResponse(ctx, func(deliveryCtx context.Context, req *nats.BotResponseRequest) error {
		err := callback(deliveryCtx, req)
		done <- err
		return err
	}))
	consumer, err := client.JetStream().Consumer(ctx, nats.StreamAI, nats.ConsumerAIResponder)
	require.NoError(t, err)

	producer := nats.NewProducer(client)
	publish := func(id string) {
		t.Helper()
		require.NoError(t, producer.PublishBotResponse(ctx, &nats.BotResponseRequest{
			TenantID: tenant, ChannelID: channelID, ConversationID: convID, MessageID: id, Content: id, BotID: bot.ID,
		}))
	}
	expectUpdate := func(want string) {
		t.Helper()
		select {
		case got := <-repo.updating:
			require.Equal(t, want, got)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}

	publish("native-1")
	expectUpdate("native-1")
	publish("native-2")
	// Confirm through JetStream that the second delivery is in-flight and
	// awaiting ACK while the first callback is still blocked on the release.
	require.Eventually(t, func() bool {
		info, err := consumer.Info(ctx)
		return err == nil && info != nil && info.NumAckPending == 2 && info.NumPending == 0
	}, 5*time.Second, 20*time.Millisecond, "second delivery must be pending ACK while the first is blocked")
	select {
	case got := <-repo.updating:
		t.Fatalf("second response updated the context before the first finished: %s", got)
	default:
	}
	releaseFirst()
	expectUpdate("native-2")
	for i := 0; i < 2; i++ {
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	require.Eventually(t, func() bool {
		info, err := consumer.Info(ctx)
		return err == nil && info != nil && info.NumAckPending == 0 && info.NumPending == 0 &&
			info.Delivered.Consumer >= 2 && info.AckFloor.Consumer == info.Delivered.Consumer
	}, 5*time.Second, 20*time.Millisecond)

	window, err := repo.FindByConversation(ctx, convID)
	require.NoError(t, err)
	require.Len(t, window.ContextWindow, 2)
	assert.Equal(t, "native-1", window.ContextWindow[0].Content)
	assert.Equal(t, "native-2", window.ContextWindow[1].Content)
}
```

- [ ] **Step 2: Rodar o Verify (sem e com JetStream descartável)**

Sem `AI_MULTIMODAL_TEST_NATS_URL`:
Run: `go test ./cmd/server -run '^TestGenerateAIResponse_IntegrationSameConversationBurst$' -count=1 -v`
Expected: PASS (skip registrado).

Com `nats-server -js` descartável (bloco no Gate final) e `AI_MULTIMODAL_TEST_NATS_URL` definido:
Run: `go test ./cmd/server -run '^TestGenerateAIResponse_IntegrationSameConversationBurst$' -count=1 -timeout 180s -v`
Expected: PASS; a segunda entrega é confirmada pendente de ACK via JetStream (`NumAckPending == 2`, `NumPending == 0`) antes de liberar a primeira; janela de contexto final com `native-1` e `native-2`; ACKs confirmados; cleanup de consumer/subject.

---

## Phase 8: Propagação de contexto até a resolução de credenciais (achado 1 do revisor r1)

> **Execution:** non-blocking — Tasks 11 (teste RED) e 12 (implementação, extensão de escopo autorizada) podem ser despachadas assim que a Task 4 (par 2+4) for aprovada e commitada. Extensão de escopo autorizada pelo dono; não altera `AckWait`, `botResponseBudget` nem `internal/infrastructure/nats/*`.

### Task 11: Teste de cancelamento da resolução de credenciais pelo timeout do callback

**Depends on:** [4]

**Files:**
- Modify: `cmd/server/bot_response_callback_test.go` — adicionar `v7cbBlockingCredentialStore` e `TestBotResponseCallback_CancelsCredentialResolution`.

**Verify:** `go test ./cmd/server -run '^TestBotResponseCallback_CancelsCredentialResolution$' -count=1 -v` — Expected: FAIL em runtime (o store bloqueante não observa o timeout de 80 ms; o fallback de 2 s estoura `time.Since(start) < 1s` e `store.canceled` não fecha) porque `GetForBot`/`get` usam `context.Background()` em `internal/application/service/ai_provider.go:265`. RED baseline desta task; Task 12 fecha.

**Commit (controller only):** Par teste+implementação com a Task 12: o arquivo fica sem commit após esta task (o RED é evidência local registrada no report); o controller atualiza o code graph index e commita teste+implementação juntos em um único commit após o Verify da Task 12 passar (ver Global Constraints, protocolo por task).

**Interfaces:**
- Consumes: `botResponseCallbackWithTimeout` (Task 4), `v7cbFixture`, `v7cbBotRepo`, `v7cbChannelRepo`, `v7cbConversationRepo`, `v7cbContextRepo`, `v7cbResponseRepo`, `v7cbMessageRepo`, `v7cbFixedProvider` existentes no arquivo; `service.NewAIProviderFactory`, `SetCredentialStore`, `RegisterBuilder`, `service.GlobalCredentialStore`, `entity.AIProviderOpenAI`, `nats.BotResponseRequest`.
- Produces: prova de que o `ctx` derivado do timeout do callback cancela a consulta de credenciais de bot nativo (`GetGlobalCredential`) e o callback retorna erro em menos de 1 s, sem chamar o provider.

- [ ] **Step 1: Adicionar o store bloqueante e o teste de cancelamento**

Acrescentar ao final de `cmd/server/bot_response_callback_test.go`:

```go
type v7cbBlockingCredentialStore struct {
	started  chan struct{}
	canceled chan struct{}
}

func (s *v7cbBlockingCredentialStore) GetGlobalCredential(ctx context.Context, _ entity.AIProviderType) (service.GlobalCredential, error) {
	select {
	case s.started <- struct{}{}:
	default:
	}
	select {
	case <-ctx.Done():
		close(s.canceled)
		return service.GlobalCredential{}, ctx.Err()
	case <-time.After(2 * time.Second):
		return service.GlobalCredential{}, context.DeadlineExceeded
	}
}

func (s *v7cbBlockingCredentialStore) SetGlobalCredential(context.Context, entity.AIProviderType, string, string) error {
	return nil
}

func (s *v7cbBlockingCredentialStore) DeleteGlobalCredential(context.Context, entity.AIProviderType) error {
	return nil
}

func TestBotResponseCallback_CancelsCredentialResolution(t *testing.T) {
	store := &v7cbBlockingCredentialStore{started: make(chan struct{}, 1), canceled: make(chan struct{})}
	factory := service.NewAIProviderFactory()
	factory.SetCredentialStore(store)
	factory.RegisterBuilder(entity.AIProviderOpenAI, func(service.ProviderBuildInput) service.AIProvider {
		return &v7cbFixedProvider{resp: &service.CompletionResponse{Content: "não deve gerar", Model: "m"}}
	})

	ch, conv, _, bot := v7cbFixture()
	bot.Provider = entity.AIProviderOpenAI
	bot.Config.ProviderAPIKey = "sk-bot"
	uc := usecase.NewGenerateAIResponseUseCase(
		factory, v7cbBotRepo{bot: bot}, &v7cbResponseRepo{},
		service.NewConversationContextService(v7cbContextRepo{}, nil), nil, testutil.NewMockProducer(),
		v7cbChannelRepo{ch: ch}, v7cbConversationRepo{conv: conv},
	)
	require.NoError(t, uc.SetMultimodalDeps(&v7cbMessageRepo{}, nil, nil, egress.Policy{AllowLocal: true}, "https://api.test"))

	callback := botResponseCallbackWithTimeout(uc, nil, 80*time.Millisecond)
	start := time.Now()
	err := callback(context.Background(), &nats.BotResponseRequest{
		MessageID: "msg-1", ConversationID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1", BotID: "bot-1", Content: "x",
	})
	require.Error(t, err)
	assert.Less(t, time.Since(start), time.Second)
	select {
	case <-store.started:
	default:
		t.Fatal("credential query was not reached")
	}
	select {
	case <-store.canceled:
	default:
		t.Fatal("credential query did not observe the callback timeout")
	}
}
```

- [ ] **Step 2: Rodar o Verify e registrar o RED**

Run: `go test ./cmd/server -run '^TestBotResponseCallback_CancelsCredentialResolution$' -count=1 -v`
Expected: FAIL — o callback leva ~2 s (fallback do store) e `store.canceled` não fecha, pois a consulta recebe `context.Background()`.

---

### Task 12: Propagar o `ctx` do callback até `GetGlobalCredential` (extensão de escopo autorizada)

**Depends on:** [11]

**Files:**
- Modify: `internal/application/service/ai_provider.go` — `GetForBot` e `get` passam a receber `ctx`; `get` chama `ResolveCredential(ctx, ...)`; `Get` e `ListProviders` passam `context.Background()`.
- Modify: `internal/application/usecase/generate_ai_response.go:176` — `uc.aiFactory.GetForBot(ctx, bot)`.
- Modify: `internal/application/service/bot.go:551,964` — `s.aiFactory.GetForBot(ctx, bot)`.
- Modify: `internal/application/service/ai_provider_test.go` — chamadas de `GetForBot` passam `context.Background()`.
- Modify: `cmd/server/dedicated_providers_test.go` — importar `context` e chamadas de `GetForBot` passam `context.Background()`.

**Verify:** `go test ./cmd/server -run '^TestBotResponse' -count=1 -v` → PASS (inclui `TestBotResponseCallback_CancelsCredentialResolution`); `go test ./internal/application/service/... -count=1 -timeout 240s` → PASS; `go test ./internal/application/usecase/... -count=1 -timeout 240s` → PASS; `go test ./cmd/server -run '^TestBuildAIProvider' -count=1 -v` → PASS; `rg -n 'ResolveCredential\(context\.Background\(\)' internal/application/service/ai_provider.go` → exit 1; `rg -n 'GetForBot\(bot\)|GetForBot\(&entity\.Bot' internal cmd --glob '*.go'` → exit 1 (todas as chamadas passam `ctx`); `git diff -- internal/infrastructure/nats` → vazio (`AckWait`/`botResponseBudget` intactos).

**Commit (controller only):** Par teste+implementação com a Task 11: após o Verify passar, o controller atualiza o code graph index e commita em um único commit os 6 arquivos do par — `cmd/server/bot_response_callback_test.go` (Task 11) + `internal/application/service/ai_provider.go`, `internal/application/usecase/generate_ai_response.go`, `internal/application/service/bot.go`, `internal/application/service/ai_provider_test.go`, `cmd/server/dedicated_providers_test.go` (Task 12); envia o par ao `revisor-pleno` (fallback `revisor-senior`).

**Interfaces:**
- Consumes: `AIProviderFactory.ResolveCredential(ctx, provider, botToken)`, `resolveCredentialState(ctx, ...)`, `GlobalCredentialStore.GetGlobalCredential(ctx, ...)` (já recebem ctx); `GenerateAIResponseUseCase.Execute(ctx, ...)`; `BotServiceImpl.processAIMessage(ctx, ...)`/`TestBot(ctx, ...)`.
- Produces: `func (f *AIProviderFactory) GetForBot(ctx context.Context, bot *entity.Bot) (AIProvider, error)` e `func (f *AIProviderFactory) get(ctx context.Context, providerType entity.AIProviderType, botToken string) (AIProvider, error)`, com `ResolveCredential(ctx, providerType, botToken)` substituindo o `context.Background()` da linha 265; a consulta `QueryRow(ctx, ...)` de `internal/infrastructure/database/ai_provider_credential_repo.go:34-38` é cancelada quando o deadline do callback expira. `AckWait` e `botResponseBudget` não são alterados.

- [ ] **Step 1: Propagar `ctx` em `internal/application/service/ai_provider.go`**

Trocar, em `internal/application/service/ai_provider.go`:
- linha 241 (`Get`): `return f.get(context.Background(), providerType, "")`
- linha 248: `func (f *AIProviderFactory) get(ctx context.Context, providerType entity.AIProviderType, botToken string) (AIProvider, error) {`
- linha 265: `token, _, err := f.ResolveCredential(ctx, providerType, botToken)`
- linha 308: `func (f *AIProviderFactory) GetForBot(ctx context.Context, bot *entity.Bot) (AIProvider, error) {` (comentário: `ctx` limita a consulta de credenciais de provedores nativos)
- linha 324: `return f.get(ctx, bot.Provider, bot.Config.ProviderAPIKey)`
- linha 516 (`ListProviders`): `instance, _ = f.get(context.Background(), meta.Name, "")`

Não alterar o ramo custom de `GetForBot` (não consulta credenciais) nem o caminho `Get`/`ListProviders` (fora do callback, mantêm `context.Background()`).

- [ ] **Step 2: Atualizar os chamadores de produção**

- `internal/application/usecase/generate_ai_response.go:176`: `provider, err := uc.aiFactory.GetForBot(ctx, bot)` (para bot nativo `ctx` é o contexto recebido pelo callback; o ramo custom já ajusta `ctx` antes).
- `internal/application/service/bot.go:551` e `:964`: `provider, err := s.aiFactory.GetForBot(ctx, bot)`.

- [ ] **Step 3: Atualizar as chamadas existentes nos testes (assinatura nova)**

- `internal/application/service/ai_provider_test.go`: substituir as 7 ocorrências `factory.GetForBot(bot)` por `factory.GetForBot(context.Background(), bot)` (o arquivo já importa `context`).
- `cmd/server/dedicated_providers_test.go`: adicionar o import `"context"` e substituir as 2 ocorrências `factory.GetForBot(&entity.Bot{...})` por `factory.GetForBot(context.Background(), &entity.Bot{...})`.

- [ ] **Step 4: Rodar o Verify**

Run: `go test ./cmd/server -run '^TestBotResponse' -count=1 -v` e `go test ./internal/application/service/... -count=1 -timeout 240s` e `go test ./internal/application/usecase/... -count=1 -timeout 240s` e `go test ./cmd/server -run '^TestBuildAIProvider' -count=1 -v`
Expected: PASS; `TestBotResponseCallback_CancelsCredentialResolution` retorna em < 1 s com `store.canceled` fechado; nenhuma chamada restante a `GetForBot` sem `ctx`; `internal/infrastructure/nats` sem diff.

---

## Gate final (T82) — regressão global e lint

**Depends on:** todas as tasks 1–12 aprovadas e commitadas. Sem arquivo/commit próprio; reportar as saídas dos comandos.

### 1. Pacotes alterados e regressão próxima (Windows, por pacote com timeout)

```powershell
go test ./internal/adapters/ai/openai/... -count=1 -timeout 300s
if ($LASTEXITCODE -ne 0) { throw 'openai falhou' }
go test ./cmd/server/... -count=1 -timeout 180s
if ($LASTEXITCODE -ne 0) { throw 'cmd/server sem NATS falhou' }
go test ./internal/application/usecase/... ./internal/application/service/... ./internal/api/handlers/... ./internal/infrastructure/nats/... -count=1 -timeout 300s
if ($LASTEXITCODE -ne 0) { throw 'regressão das verticais falhou' }
```

Expected: todos PASS (testes JetStream de `cmd/server` skipam sem a variável; `openai` com 302+ testes; `cmd/server` com os novos testes de callback/servidor/integração/escalonamento; `internal/application/service` cobre a assinatura nova de `GetForBot`).

### 2. Integração JetStream com `nats-server -js` descartável

```powershell
$nats = (Get-Command nats-server -ErrorAction SilentlyContinue).Source
if (-not $nats) { $nats = Join-Path $HOME 'go\bin\nats-server.exe' }
if (-not (Test-Path $nats)) { throw 'nats-server não encontrado' }
$listener = [System.Net.Sockets.TcpListener]::new([System.Net.IPAddress]::Loopback, 0)
$listener.Start(); $port = $listener.LocalEndpoint.Port; $listener.Stop()
$dir = Join-Path $env:TEMP ("v7-nats-" + [guid]::NewGuid())
New-Item -ItemType Directory -Path $dir | Out-Null
$srv = Start-Process -FilePath $nats -ArgumentList @('-js', '-p', "$port", '-sd', $dir) -PassThru -WindowStyle Hidden
try {
    $deadline = (Get-Date).AddSeconds(10)
    while ($true) {
        if ($srv.HasExited) { throw "nats-server saiu: $($srv.ExitCode)" }
        try {
            $tcp = [System.Net.Sockets.TcpClient]::new('127.0.0.1', $port)
            $tcp.Close(); break
        } catch {
            if ((Get-Date) -gt $deadline) { throw 'nats-server não abriu a porta' }
            Start-Sleep -Milliseconds 100
        }
    }
    $env:AI_MULTIMODAL_TEST_NATS_URL = "nats://127.0.0.1:$port"
    go test ./cmd/server/... -run '^TestGenerateAIResponse_Integration' -count=1 -timeout 240s -v
    if ($LASTEXITCODE -ne 0) { throw 'integração JetStream falhou' }
    if ($srv.HasExited) { throw 'nats-server encerrou durante o teste' }
} finally {
    Remove-Item Env:AI_MULTIMODAL_TEST_NATS_URL -ErrorAction SilentlyContinue
    if ($srv -and -not $srv.HasExited) { Stop-Process -Id $srv.Id -Force }
    Remove-Item $dir -Recurse -Force -ErrorAction SilentlyContinue
}
if (Test-Path Env:AI_MULTIMODAL_TEST_NATS_URL) { throw 'variável herdada não removida' }
```

Expected: PASS em `TestGenerateAIResponse_Integration` (dois estilos via JetStream real), `TestGenerateAIResponse_IntegrationEscalation` e `TestGenerateAIResponse_IntegrationSameConversationBurst`.

### 3. Regressão global por pacote no Windows

```powershell
$knownSkip = 'TestAdapterTestSuite/TestDescarteSaiNoLog|TestInferMimeType/\.aac_extension|TestLocalClient_Upload_InvalidDirectory'
$failed = @()
foreach ($pkg in (go list ./...)) {
    if ($pkg -like '*/internal/adapters/whatsapp') {
        go test $pkg -count=1 -timeout 120s -skip '^TestAdapterTestSuite$/^TestDescarteSaiNoLog$'
    } else {
        go test $pkg -count=1 -timeout 180s -skip $knownSkip
    }
    if ($LASTEXITCODE -ne 0) { $failed += $pkg }
}
if ($failed.Count -gt 0) { throw "Pacotes falharam: $($failed -join ', ')" }
```

Expected: todos os pacotes PASS com os skips pré-existentes de ambiente. Se `internal/adapters/webchat` falhar isoladamente em `TestHandleClientMessage_SameSessionKeepsOneConversation`, repetir apenas esse pacote uma vez (flake pré-existente do Windows); registrar saída. A suíte Linux completa `go test ./...` sem filtro roda no CI do PR final F0→main.

### 4. Lint — exceção explícita aprovada pelo dono (U1000 via Staticcheck; lint completo inviável)

**Exceção explícita e documentada (mesma abordagem da V6 mergeada):** o lint completo (`golangci-lint run`) é inviável neste ambiente — `golangci-lint` v1.64.8 é incompatível com Go 1.27.4 (export data v5, máximo v2) e o CI Linux não roda `golangci-lint`. A verificação adotada é o analisador `unused` (`U1000`) do Staticcheck v0.8.2, executado localmente contra o baseline documentado; isso **não** é um substituto silencioso do lint completo e não há upgrade de `golangci-lint` proposto. `go run` com versão fixa não altera `go.mod`.

```powershell
go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 -checks=U1000 ./internal/adapters/ai/openai/...
if ($LASTEXITCODE -ne 0) { throw 'U1000 em openai' }
go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 -checks=U1000 -tests=false ./cmd/server/...
if ($LASTEXITCODE -ne 0) { throw 'U1000 em produção cmd/server' }
$out = go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 -checks=U1000 ./cmd/server/... 2>&1
$new = $out | Where-Object { $_ -and ($_ -notmatch '^cmd\\server\\call_signals_test\.go:136:2: field call is unused \(U1000\)$') -and ($_ -notmatch '^exit status ') }
if ($new) { $new; throw 'U1000 novo em cmd/server' }
$baseline = @(
    'cmd\server\call_signals_test.go:136:2: field call is unused (U1000)',
    'internal\adapters\email\mailgun.go:273:6: func encodeBase64Attachment is unused (U1000)',
    'internal\adapters\voice\amazon_connect.go:618:6: func sortStrings is unused (U1000)',
    'internal\adapters\whatsapp_official\consumer.go:234:32: func (*SessionAwareConsumer).handleOutboundWithSession is unused (U1000)',
    'internal\adapters\whatsapp_official\consumer.go:246:32: func (*SessionAwareConsumer).sendTemplateMessage is unused (U1000)',
    'internal\application\service\coexistence_monitor_test.go:37:6: func timePtr is unused (U1000)',
    'internal\application\service\history_import.go:319:32: func (*HistoryImportService).importContact is unused (U1000)',
    'internal\application\service\history_import.go:369:32: func (*HistoryImportService).importMessage is unused (U1000)',
    'internal\voip\media\mlow\perc.go:370:2: field bitrateDeltaSmth is unused (U1000)',
    'internal\voip\signaling\callkey.go:33:6: func padRandomMax16 is unused (U1000)',
    'internal\voip\signaling\callkey.go:45:6: func unpadRandomMax16 is unused (U1000)'
)
$all = go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 -checks=U1000 ./... 2>&1
$added = $all | Where-Object { $_ -and ($_ -notin $baseline) -and ($_ -notmatch '^exit status ') }
if ($added) { $added; throw 'U1000 novo na árvore' }
```

Expected: `openai` e `cmd/server` produção exit 0; `cmd/server` completo só com o baseline `call_signals_test.go:136:2`; árvore completa somente com os 11 diagnósticos pré-existentes acima (zero novos da V7). Registro da exceção: o lint completo (`golangci-lint`) permanece inviável neste ambiente (`golangci-lint` v1.64.8 incompatível com Go 1.27.4: export data v5, máximo v2; CI Linux não roda `golangci-lint`); `U1000` via Staticcheck é a exceção explícita aprovada pelo dono, igual à V6 mergeada.

### 5. Diff, rota e NATS intactos

```powershell
git diff --check feat/ai-multimodal-f0-fundacao...HEAD
if ($LASTEXITCODE -ne 0) { throw 'diff com problemas' }
git diff --name-only feat/ai-multimodal-f0-fundacao...HEAD
git diff feat/ai-multimodal-f0-fundacao...HEAD -- internal/infrastructure/nats
```

Expected: `git diff --check` sem erros; `--name-only` contém apenas o plano V7 e os arquivos do write set (`cmd/server/main.go`, `cmd/server/bot_response_callback_test.go`, `cmd/server/server_wiring_test.go`, `cmd/server/multimodal_integration_test.go`, `cmd/server/multimodal_burst_test.go`, `internal/adapters/ai/openai/custom_types.go`, `internal/adapters/ai/openai/input_chat_test.go`, `internal/application/service/ai_provider.go`, `internal/application/usecase/generate_ai_response.go`, `internal/application/service/bot.go`, `internal/application/service/ai_provider_test.go`, `cmd/server/dedicated_providers_test.go`); `git diff feat/ai-multimodal-f0-fundacao...HEAD -- internal/infrastructure/nats` vazio (orçamento NATS inalterado). Rota publicada confirmada por `rg -n 'ai\.POST\("/generate-response"' cmd/server/main.go`, `registerAIRoutes` chamada pelo `main` e ausência de `ai.POST("/generate"`.

### 6. Entrega

- Atualizar o code graph index (`code-review-graph update`; se divergente, `code-review-graph build`) antes de cada commit pelo controller.
- Abrir PR com `gh pr create --base feat/ai-multimodal-f0-fundacao`; revisão final do diff/PR pelo `revisor-senior`; merge somente na branch da F0 (nunca direto em `main`). O PR final F0→main dispara a suíte Linux completa sem filtro.
