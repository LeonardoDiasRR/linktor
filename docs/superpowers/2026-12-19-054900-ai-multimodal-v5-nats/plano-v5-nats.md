# Concorrência NATS `bot.response` com FIFO por conversa (V5) — Plano de implementação

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.
> **Execução:** um subagente por task, despachado pelo controller assim que as tasks em `Depends on:` estiverem aprovadas e commitadas e o arquivo da task estiver livre. O implementador nunca commita: o controller commita somente o arquivo listado em `Files:`.

**Goal:** Paralelizar o consumo de `bot.response` no JetStream (`ConsumerAIResponder`) com até `max(1, MaxAckPending)` workers, preservando a ordem de chegada por `[tenant, conversation]` na admissão, sem alterar `SubscribeBotAnalysis`/`SubscribeBotEscalation`.

**Architecture:** Toda a mudança de produção fica em `internal/infrastructure/nats/ai_consumer.go`. Um consumidor dedicado `subscribeResponses` (usado por `SubscribeBotResponse`) executa `workers = max(1, MaxAckPending)` goroutines; cada worker livre faz `Fetch(1)` e reserva sua posição na fila FIFO da conversa **antes** de liberar um gate de pull compartilhado, de modo que a ordem de reserva é exatamente a ordem de entrega do broker (não a ordem de escalonamento das goroutines). A admissão por `[tenant, conversation]` usa `botResponseSlots` com tickets (`reserve`/`wait`/`release`); `acquire(ctx, key)` permanece como o contrato combinado `reserve`+`wait` da spec. O handler recebe um `deliveryCtx` cancelável derivado do prazo desde a entrega (50 s com `AckWait` 60 s). Sucesso do handler é sempre ACKado; erro com a inscrição viva segue `deliveryExhausted`/`deadLetter`/`NakWithDelay(5s)`; erro com a inscrição cancelada (shutdown) deixa a entrega sem ACK para redelivery. O laço serial genérico `subscribe` (análise/escalonamento) é preservado; só a criação do consumer é extraída para um helper comum.

**Tech Stack:** Go 1.26 (`go.mod:3`; toolchain local go1.27.4 windows/amd64), `github.com/nats-io/nats.go v1.32.0` (`jetstream`), `github.com/stretchr/testify`, `nats-server` v2.15.4 (`C:\Users\leonardo.lad\go\bin\nats-server.exe`, disponível via `Get-Command nats-server`), `config.NATSConfig`.

## Restrições globais (Global Constraints)

- **Escopo de produção:** apenas `internal/infrastructure/nats/ai_consumer.go` (uma única task de implementação, Task 6). **Não editar** `consumer.go` (`ConsumerConfig`, `deliveryExhausted`, `deadLetter` são consumidos como estão), `subjects.go`, `client.go`, `SubscribeBotAnalysis`/`SubscribeBotEscalation` (mantêm o laço serial), `cmd/server/*` (V7), `repository.MessageRepository` e o callback multimodal (V7).
- **Só `bot.response` paraleliza:** análise e escalonamento permanecem com o laço serial original (`subscribe`).
- **Capacidade antes do pull:** no máximo `workers = max(1, cfg.MaxAckPending)` entregas em andamento; um worker ocupado não faz novo pull; excedente permanece pendente no servidor (`consumer.Info().NumPending`).
- **FIFO por conversa (achado 3, correção obrigatória):** exclusão mútua simples não garante ordem porque cada `Fetch` tem inbox/buffer próprios e o worker que recebeu antes pode chamar `acquire` depois. A reserva FIFO por `[tenant, conversation]` deve ocorrer **na ordem de entrega**, dentro do gate que serializa `Fetch(1)` + `reserve`, antes de liberar o gate; a espera (que pode bloquear) acontece fora do gate. O teste obrigatório publica **duas entregas já pendentes no broker antes da primeira aquisição do slot** (Task 3).
- **Prazo desde a entrega:** cada entrega recebe `deliveryCtx, cancel := context.WithTimeout(ctx, botResponseBudget(cfg.AckWait))` no instante da entrega; a espera pela conversa consome esse mesmo prazo. `botResponseBudget` = `AckWait` menos reserva de 10 s limitada a `AckWait/6` (para `AckWait` 60 s → **50 s**; para `AckWait` curto de teste → `5/6` do valor). Vale para todos os provedores: o consumer não filtra por provider.
- **ACK (requisito 5):** `err == nil` → `msg.Ack()` **sempre** (inclusive com `ctx` da inscrição cancelado); `err != nil` e `ctx.Err() != nil` (shutdown) → **sem ACK e sem Nak**, para redelivery após `AckWait`; `err != nil` com `ctx` vivo → `deliveryExhausted(msg, cfg.MaxDeliver)` ? `deadLetter(ctx, c.client, cfg.Name, msg, err)` : `msg.NakWithDelay(5 * time.Second)`.
- **Sem lock distribuído:** `botResponseSlots` é local à inscrição (um mapa no escopo de `subscribeResponses`); não ordena entre réplicas nem produtores externos ao consumer de resposta. Registrar isso em comentário no tipo.
- **Um arquivo por task** (um `Create` ou um `Modify` por task); commits somente pelo controller, apenas com o arquivo da task, após atualizar o code graph index (`code-review-graph update`; se o grafo foi construído em outro branch, `build`), conforme `AGENTS.md`.
- **Gate JetStream descartável:** testes de integração leem `AI_MULTIMODAL_TEST_NATS_URL`; sem a variável, `t.Skip("AI_MULTIMODAL_TEST_NATS_URL não definido")`; com a variável, conectam a um `nats-server -js` descartável **iniciado e descartado pelo comando de verificação** (fora dos testes), com subjects/consumers/tenants únicos por teste/rodada e cleanup explícito (cancelar inscrição, deletar consumer, purge do subject, fechar cliente). Os testes **não** iniciam `nats-server` nem usam `t.Parallel()`.
- **Verificação por pacote (Windows):** rodar `go test ./internal/infrastructure/nats/... -count=1 -timeout 90s` sem a variável e `-timeout 120s -v` com a variável. **Não** usar `go test ./...` como gate desta fatia: há skips/falhas pré-existentes fora do pacote `nats` no Windows. Baseline medido neste worktree (`8f4fdcc`, sem `AI_MULTIMODAL_TEST_NATS_URL`): `go test ./internal/infrastructure/nats/... -count=1 -timeout 90s` → `ok github.com/msgfy/linktor/internal/infrastructure/nats 4.256s`.

### Comando de verificação com JetStream descartável (vale para todas as tasks após a Task 6)

```powershell
$nats = (Get-Command nats-server -ErrorAction SilentlyContinue).Source
if (-not $nats) { $nats = Join-Path $HOME 'go\bin\nats-server.exe' }
$dir = Join-Path $env:TEMP ("ai-nats-v5-" + [guid]::NewGuid())
New-Item -ItemType Directory -Path $dir | Out-Null
$srv = Start-Process -FilePath $nats -ArgumentList @('-js','-p','14223','-sd',$dir) -PassThru -WindowStyle Hidden
try {
    $ready = $false
    for ($i = 0; $i -lt 50; $i++) {
        try {
            $c = [System.Net.Sockets.TcpClient]::new(); $c.Connect('127.0.0.1', 14223); $c.Close()
            $ready = $true; break
        } catch { Start-Sleep -Milliseconds 100 }
    }
    if (-not $ready) { throw 'nats-server nao aceitou conexao em 127.0.0.1:14223' }
    $env:AI_MULTIMODAL_TEST_NATS_URL = 'nats://127.0.0.1:14223'
    go test ./internal/infrastructure/nats/... -count=1 -timeout 120s -v
    if ($LASTEXITCODE -ne 0) { throw 'testes nats falharam' }
} finally {
    Remove-Item Env:AI_MULTIMODAL_TEST_NATS_URL -ErrorAction SilentlyContinue
    if ($srv -and -not $srv.HasExited) { Stop-Process -Id $srv.Id -Force -ErrorAction SilentlyContinue }
    Start-Sleep -Milliseconds 200
    Remove-Item -Recurse -Force $dir -ErrorAction SilentlyContinue
}
```

Sem a variável (inclui `t.Skip` dos testes de integração e roda os testes unitários):

```powershell
go test ./internal/infrastructure/nats/... -count=1 -timeout 90s
```

## Contratos consumidos (conferidos no HEAD `8f4fdcc`)

```go
// internal/infrastructure/nats/consumer.go
type ConsumerConfig struct {
	Stream, Name, FilterSubject string
	MaxDeliver                  int
	AckWait                     time.Duration
	MaxAckPending               int
	outbound                    bool
}
func deliveryExhausted(msg jetstream.Msg, maxDeliver int) bool
func deadLetter(ctx context.Context, client *Client, consumerName string, msg jetstream.Msg, cause error)

// internal/infrastructure/nats/ai_consumer.go (atuais)
type BotResponseRequest struct {
	MessageID, ConversationID, TenantID, ChannelID, ContactID, BotID, Content string
	Metadata  map[string]string
	Timestamp time.Time
}
type BotResponseHandler func(ctx context.Context, req *BotResponseRequest) error
func NewAIConsumer(client *Client) *AIConsumer
func (c *AIConsumer) EnsureStream(ctx context.Context) error
func (c *AIConsumer) SubscribeBotResponse(ctx context.Context, handler BotResponseHandler) error
// cfg atual de SubscribeBotResponse: StreamAI, ConsumerAIResponder,
// SubjectBotResponseAll, MaxDeliver 3, AckWait 60s, MaxAckPending 50.
// subscribe(ctx, cfg, handler func(jetstream.Msg) error) é o laço serial atual,
// usado por SubscribeBotAnalysis (MaxDeliver 3, AckWait 30s, MaxAckPending 100)
// e SubscribeBotEscalation (MaxDeliver 5, AckWait 30s, MaxAckPending 100).

// internal/infrastructure/nats/subjects.go
const StreamAI = "LINKTOR_AI"
const StreamDLQ = "LINKTOR_DLQ"
const ConsumerAIResponder = "ai-responder"
const ConsumerAIAnalyzer = "ai-analyzer"
const ConsumerAIEscalation = "ai-escalation"
const SubjectBotResponseAll = "linktor.bot.response.>"
func SubjectBotResponse(tenantID string) string
func SubjectBotAnalyze(tenantID string) string
func SubjectBotEscalate(tenantID string) string
func SubjectDLQ(consumerName string) string
```

## Contratos a produzir (Task 6 — `internal/infrastructure/nats/ai_consumer.go`)

```go
// botResponseSlot serializa as respostas de um tenant+conversa. Waiters são
// servidos em FIFO. Proteção local à inscrição; sem lock distribuído entre réplicas.
type botResponseSlot struct {
	mu    sync.Mutex
	held  bool
	queue []chan struct{}
	refs  int
}

type botResponseSlots struct {
	mu             sync.Mutex
	byConversation map[[2]string]*botResponseSlot
}

// botResponseTicket é a posição reservada de uma entrega na fila FIFO da conversa.
type botResponseTicket struct {
	slots *botResponseSlots
	key   [2]string
	slot  *botResponseSlot
	ready chan struct{} // nil quando reserve concedeu o slot de imediato
}

// reserve registra uma posição FIFO sem bloquear; deve ser chamado na ordem de entrega.
func (s *botResponseSlots) reserve(key [2]string) *botResponseTicket
// wait bloqueia até o slot ser entregue a este ticket ou ctx terminar. Sucesso exige release.
// Em erro o ticket já foi limpo (removido da fila ou repassado adiante) e não deve ser liberado.
func (t *botResponseTicket) wait(ctx context.Context) error
// release entrega o slot ao próximo da fila FIFO ou o libera, e solta a referência.
func (t *botResponseTicket) release()
// acquire = reserve(key) + wait(ctx); em sucesso devolve closure que chama release.
func (s *botResponseSlots) acquire(ctx context.Context, key [2]string) (func(), error)

// botResponseBudget = AckWait - min(10s, AckWait/6); 60s -> 50s; <=0 -> 0.
func botResponseBudget(ackWait time.Duration) time.Duration

type botResponseDeliveryHandler func(ctx context.Context, msg jetstream.Msg, req *BotResponseRequest) error

// subscribeResponses cria o consumer (via createConsumer) e inicia workers = max(1, MaxAckPending).
// Cada worker livre faz Fetch(1), faz unmarshal de BotResponseRequest e reserve sob o gate,
// então libera o gate e aguarda o slot com o deliveryCtx criado na entrega.
func (c *AIConsumer) subscribeResponses(ctx context.Context, cfg ConsumerConfig, handler botResponseDeliveryHandler) error

// createConsumer extrai a criação/registro do consumer usada por subscribe e subscribeResponses.
func (c *AIConsumer) createConsumer(ctx context.Context, cfg ConsumerConfig) (jetstream.Consumer, error)
```

## Decisões e divergências justificadas

1. **Achado 3 — por que gate de pull + `reserve`/`wait`:** o plano superado usava `Fetch(1)` concorrente por worker chamando `acquire(ctx, key)`; a fila FIFO do slot ordenava apenas a ordem das chamadas a `acquire`, não a ordem de entrega — dois workers podiam receber mensagens já pendentes e o que recebeu a segunda podia chamar `acquire` primeiro. A correção mantém uma única porta ordenada: cada worker, ao ficar livre, adquire o gate (`chan struct{}` de capacidade 1), faz `Fetch(1)` + unmarshal + `reserve(key)` na conversa **enquanto segura o gate**, e só então libera. Como só existe um `Fetch(1)` em voo por vez, o broker entrega na ordem do stream e as reservas são criadas nessa mesma ordem; a espera e o handler ocorrem fora do gate, preservando concorrência entre conversas/tenants diferentes. `acquire(ctx, key)` é mantido exatamente como contrato da spec, implementado como `reserve` + `wait`, e testado na Task 2.
2. **Workers = `max(1, MaxAckPending)` com `Fetch(1)`:** cada worker só volta ao gate depois de terminar seu handler (capacidade antes do pull; worker ocupado não faz novo pull). Como cada worker carrega no máximo uma entrega, o máximo de entregas em voo é `MaxAckPending` e o excedente fica `NumPending` no servidor. O gate de pull adiciona um round-trip por entrega e nunca serializa handlers de conversas diferentes.
3. **Prazo desde a entrega com `AckWait` curto de teste:** `botResponseBudget` usa 10 s de reserva limitada a `AckWait/6` para que `AckWait` 60 s produza exatamente os 50 s da spec e `AckWait` curto (ex.: 6 s no teste de prazo) produza um orçamento proporcional que permita exercitar a expiração da espera sem esperar 50 s. O `deliveryCtx` é criado logo após o `Fetch` retornar, antes de liberar o gate; `ticket.wait(deliveryCtx)` e `handler(deliveryCtx, ...)` compartilham o mesmo prazo. O caminho de erro usa o `ctx` da inscrição (não o `deliveryCtx`) para distinguir prazo vencido em operação normal (→ Nak/dead-letter) de shutdown (→ sem ACK).
4. **ACK em shutdown:** `complete` verifica sucesso antes de verificar `ctx.Err()`; assim um handler que concluiu com nil (outbound já publicado) sempre recebe `Ack`, mesmo que o `ctx` da inscrição tenha sido cancelado durante o handler. Só erro com `ctx` cancelado fica sem ACK/Nak (redelivery após `AckWait`).
5. **Formato dos testes:** os testes de integração chamam `subscribeResponses` diretamente com `cfg` enxuto (`AckWait` 2 s/6 s, `MaxAckPending` 5/2, consumer com nome único), pois `SubscribeBotResponse` fixa `AckWait` 60 s/`MaxAckPending` 50 e não permitiria observar a janela contra `AckWait` nem saturação em tempo razoável. `SubscribeBotResponse` passa a ser um wrapper fino com os mesmos valores de configuração e o mesmo `BotResponseHandler` público. Os testes usam handler interno `func(ctx, msg, req) error` para exigir `msg.Metadata()` sem depender do handler público.

## Cobertura: requisitos/critérios da spec → tasks

| Requisito / critério da spec V5 | Task(s) |
|---|---|
| Req. 1 — só `bot.response` paraleliza; análise/escalonamento seriais | 6 (impl preserva `subscribe`), 7 (guarda de serialidade) |
| Req. 2 — capacidade antes do pull, excedente no servidor, worker ocupado não faz pull | 5 (`TestAIConsumerBurst`: `NumAckPending==5`, `NumPending==2`), 6 |
| Req. 3 / achado 3 — FIFO por `[tenant, conversation]` com reserva na ordem de entrega; teste com duas entregas já pendentes antes da 1ª aquisição | 2 (unit FIFO/cancel/handoff), 3 (`TestBotResponseFIFOPendingDeliveries`), 6 |
| Critério: conversas/tenants diferentes não bloqueiam entre si | 3 (`TestBotResponseDifferentConversationsDoNotBlock`) |
| Req. 4 — prazo desde a entrega cobre a espera pela conversa (50 s @ `AckWait` 60 s), todos os provedores | 2 (`TestBotResponseBudget`), 4 (`TestBotResponseSlotWaitCountsAgainstDeliveryDeadline`), 6 |
| Req. 5 — sucesso sempre ACKado (mesmo em shutdown); interrompido em shutdown sem ACK; erros seguem Ack/Nak/dead-letter | 4 (wait timeout → dead-letter + sucesso ackado), 5 (`cancel_success_acks`, `cancel_incomplete`, `TestBotResponseErrorDeadLetters`), 6 |
| Req. 6 — sem lock distribuído (local à inscrição) | 6 (comentário no tipo e escopo local de `subscribeResponses`) |
| Critério T83 — rajada 7 msgs/5 workers contra `AckWait` real: prazo comum < `AckWait`, metadados/ACKs via `AckFloor`, sem redelivery em janela ≥ `AckWait`, saturação e cancelamento | 5, 6 |
| Critério `go test ./internal/infrastructure/nats/...` verde com e sem `AI_MULTIMODAL_TEST_NATS_URL` | 6, 7 (verificação final nas duas formas) |

## Handoffs e limites (o que NÃO entra)

- **Análise e escalonamento:** `SubscribeBotAnalysis`/`SubscribeBotEscalation` e o laço serial `subscribe` mantêm comportamento idêntico (só extração de `createConsumer`); a Task 7 é a guarda de regressão.
- **V7 (wiring/`cmd/server`):** fora desta fatia. V5 não toca `cmd/server/main.go`; o callback público `BotResponseHandler` continua recebendo `context.Context` — agora com deadline derivado da entrega (50 s com `AckWait` 60 s, incluindo a espera pelo slot). O `botResponseCallbackWithTimeout` da V7 deve derivar seu timeout a partir desse `ctx` recebido (prazo anterior prevalece; nunca estender). A V7 deve manter o teste de rajada na mesma conversa sem regressão; a prova do achado 3 (duas entregas pendentes) é desta V5 (Task 3).
- **Multimodal callback / `repository.MessageRepository` / adapter / use case:** fora, não editados.
- **Sem lock distribuído:** a ordem FIFO vale por inscrição local; réplicas diferentes ou produtores externos ao consumer de resposta não são ordenados.
- **Gate global (`go test ./...`):** não é gate desta fatia; usa-se apenas verificação do pacote `nats` com e sem a variável de ambiente, conforme baseline registrado.

---

## Phase 1: Nível 1 do grafo — helpers de teste e contrato FIFO unitário

> **Execution:** non-blocking — level 1 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 2 tasks, one subagent each, dispatched as they become available.

### Task 1: Helpers de teste do JetStream descartável e gate por ambiente

**Depends on:** []

**Files:**
- Create: `internal/infrastructure/nats/ai_consumer_test_helpers_test.go` — helpers compartilhados pelos testes de integração desta fatia (`package nats`).

**Verify:** `go test ./internal/infrastructure/nats/... -run '^$' -count=1` — Expected: exit 0 (pacote e testes compilam; nenhum teste é executado; a saída pode ser `No tests found`). Sem `AI_MULTIMODAL_TEST_NATS_URL` também exit 0 (o arquivo não é gateado).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `NewClient`, `config.NATSConfig{URL, StreamReplicas}`, `NewAIConsumer`, `EnsureStream`, `Client.JetStream()`, `Client.Close()`, `SubjectBotResponse`/`SubjectBotAnalyze`/`SubjectBotEscalate`, `SubjectDLQ`, `StreamAI`, `StreamDLQ`, `ConsumerAIResponder`, `require`.
- Produces (assinaturas exatas no arquivo de teste):
  - `func uniqueTestID(kind string) string` — `kind + "-" + sufixo único` (UnixNano + contador atômico de pacote), sem caracteres inválidos para subject/consumer.
  - `func uniqueTestConsumer(kind string) string` — `ConsumerAIResponder + "-" + uniqueTestID(kind)`.
  - `func newTestNATSClient(t *testing.T) (*Client, *AIConsumer)` — lê `AI_MULTIMODAL_TEST_NATS_URL`; se vazio chama `t.Skip("AI_MULTIMODAL_TEST_NATS_URL não definido")`; conecta `NewClient(&config.NATSConfig{URL: endpoint, StreamReplicas: 1})` com `require.NoError`; cria `ai := NewAIConsumer(client)`; chama `ai.EnsureStream(ctx)` com `context.WithTimeout(context.Background(), 5*time.Second)` e `require.NoError`; registra `t.Cleanup(client.Close)`; devolve `(client, ai)`.
  - `func publishTestMessage(t *testing.T, ctx context.Context, client *Client, subject string, payload any) uint64` — `json.Marshal(payload)` (require.NoError), `client.JetStream().Publish(ctx, subject, data)` (require.NoError) e retorna `PubAck.Sequence`. Só pode ser chamada da goroutine do teste.
  - `func newTestDLQConsumer(t *testing.T, ctx context.Context, client *Client, consumerName string) jetstream.Consumer` — obtém `StreamDLQ` via `client.JetStream().Stream(ctx, StreamDLQ)`, cria consumer efêmero com `FilterSubject: SubjectDLQ(consumerName)`, `AckPolicy: jetstream.AckExplicitPolicy`, `DeliverPolicy: jetstream.DeliverAllPolicy`; registra em `t.Cleanup` (com `context.Background()` + timeout 5 s) a deleção do consumer e `Purge` do subject `SubjectDLQ(consumerName)`; devolve o consumer.
  - `func cleanupTestConsumer(t *testing.T, client *Client, consumerName, subject string)` — com `context.Background()` + timeout 5 s: `stream := client.JetStream().Stream(ctx, StreamAI)`, `require.NoError(t, stream.DeleteConsumer(ctx, consumerName))`, `require.NoError(t, stream.Purge(ctx, jetstream.WithPurgeSubject(subject)))`. Deve ser chamada em cleanup registrado após a criação bem-sucedida do consumer da inscrição.

- [ ] **Step 1: Escrever o arquivo de helpers** com as assinaturas e comportamentos acima (`package nats`, imports `context`, `encoding/json`, `fmt`, `os`, `sync/atomic`, `testing`, `time`, `config`, `jetstream`, `require`). Comentário de uma linha em `newTestNATSClient` registrando que o `nats-server` é iniciado/descartado fora dos testes pelo comando de verificação.
- [ ] **Step 2: Compilar o pacote de testes**

Run: `go test ./internal/infrastructure/nats/... -run '^$' -count=1`
Expected: exit 0 (compilação bem-sucedida do pacote e do binário de testes; nenhum teste executado).

---

### Task 2: Teste unitário do FIFO por conversa (`botResponseSlots`) e do orçamento de entrega

**Depends on:** []

**Files:**
- Create: `internal/infrastructure/nats/ai_consumer_slots_test.go`

**Verify:** `go test ./internal/infrastructure/nats/... -run 'TestBotResponseSlots|TestBotResponseBudget' -count=1 -v` — Expected no baseline: FAIL [build failed] (`undefined: botResponseSlots`, `botResponseSlot`, `botResponseTicket`, `reserve`, `botResponseBudget`); após a Task 6: PASS sem a variável de ambiente.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: contratos a produzir da Task 6 (`botResponseSlots` zero-value ou `&botResponseSlots{}`, `botResponseTicket`, `reserve(key [2]string)`, `ticket.wait(ctx)`, `ticket.release()`, `acquire(ctx, key) (func(), error)`, `botResponseBudget(time.Duration) time.Duration`). Não usa JetStream nem `AI_MULTIMODAL_TEST_NATS_URL`.
- Produces: cobertura unitária determinística do FIFO, cancelamento, handoff, refs/limpeza do mapa e fórmula do orçamento.

- [ ] **Step 1: Escrever os testes** (devem compilar contra as assinaturas acima; falham no baseline só por ausência da implementação):
  - `TestBotResponseSlotsFIFOOrder`: `slots := &botResponseSlots{}`; `t1 := slots.reserve([2]string{"tenant","conv"})`; `require.NoError(t1.wait(ctx))` (slot concedido de imediato, `ready == nil`); `t2 := slots.reserve(key)` e `t3 := slots.reserve(key)`; iniciar `t2.wait(ctx)` e `t3.wait(ctx)` em goroutines sinalizando `readyCh`/`errCh`; verificar que `t2` não é liberado antes de `t1.release()` (select com timeout curto, p.ex. 50 ms); `t1.release()` → `t2.wait` retorna nil; verificar que `t3` continua bloqueado; `t2.release()` → `t3.wait` retorna nil; `t3.release()`; verificar `len(slots.byConversation) == 0` (refs zeradas, mapa limpo).
  - `TestBotResponseSlotsDifferentKeysIndependent`: reservar `A` (concedido) e `B` (outra chave, concedido de imediato — `B.wait(ctx)` retorna nil sem esperar `A.release()`); liberar ambos; mapa vazio.
  - `TestBotResponseSlotsAcquireAndCancel`: `acquire(ctx, key)` em chave livre devolve `release != nil` e `err == nil`; com slot ocupado, `acquire` com `ctx` já cancelado retorna `context.Canceled` sem bloquear e sem tomar o slot; `release()` libera; novo `acquire` com `ctx` com timeout curto obtém o slot; liberar; mapa vazio.
  - `TestBotResponseSlotsHandoffWhenCanceledAfterGrant`: `t1` concedido; `t2` e `t3` enfileirados; `t1.release()` entrega o slot a `t2`; `t2.wait(ctxJaCancelado)` retorna `context.Canceled` e **repassa** o slot a `t3`; `t3.wait(ctx)` retorna nil; `t3.release()`; mapa vazio.
  - `TestBotResponseSlotsCancelQueuedWaiter`: `t1` concedido; `t2` enfileirado com `wait` usando `ctx` cancelado → retorna `context.Canceled` e `t2` sai da fila; `t3` enfileirado; `t1.release()` → `t3` recebe o slot; `t3.release()`; mapa vazio. (Garante que um waiter cancelado não consome o slot nem bloqueia os próximos.)
  - `TestBotResponseBudget`: `botResponseBudget(60*time.Second) == 50*time.Second`; `botResponseBudget(6*time.Second) == 5*time.Second`; `botResponseBudget(2*time.Second)` é `> 0` e `< 2*time.Second`; `botResponseBudget(0) == 0`.
  - Todos os waits em goroutine usam `select` com timeout de teste (evitam travamento em regressão); aguardar as goroutines terminarem (receber de canal de conclusão) antes de inspecionar `len(slots.byConversation)`, para o teste ser limpo com `-race`.

- [ ] **Step 2: Rodar e registrar o baseline vermelho**

Run: `go test ./internal/infrastructure/nats/... -run 'TestBotResponseSlots|TestBotResponseBudget' -count=1 -v`
Expected: FAIL [build failed] com `undefined: botResponseSlots`/`botResponseBudget` (red baseline desta task; fechada pela Task 6).

---

## Phase 2: Nível 2 do grafo — testes de integração (achado 3, prazo, rajada T83)

> **Execution:** non-blocking — level 2 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 3 tasks, one subagent each, dispatched as they become available.

### Task 3: Teste de ordem FIFO com duas entregas já pendentes no broker (achado 3) e independência entre conversas/tenants

**Depends on:** [1]

**Files:**
- Create: `internal/infrastructure/nats/ai_consumer_fifo_test.go`

**Verify:** `go test ./internal/infrastructure/nats/... -run 'TestBotResponseFIFOPendingDeliveries|TestBotResponseDifferentConversationsDoNotBlock' -count=1 -v` (com o bloco de JetStream descartável acima) — Expected no baseline: FAIL [build failed] (`undefined: subscribeResponses`); após a Task 6: PASS. Sem `AI_MULTIMODAL_TEST_NATS_URL`: `t.Skip`.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 1 (`newTestNATSClient`, `uniqueTestID`, `uniqueTestConsumer`, `publishTestMessage`, `cleanupTestConsumer`); Task 6 (`subscribeResponses(ctx, cfg, handler)` com `cfg` de `ConsumerConfig` e handler interno `func(ctx context.Context, msg jetstream.Msg, req *BotResponseRequest) error`); `BotResponseRequest`, `SubjectBotResponse`, `StreamAI`.
- Produces: prova de que duas entregas da mesma conversa/tenant, já pendentes antes da primeira aquisição do slot, são processadas na ordem de chegada; prova de que chaves diferentes não se bloqueiam e de que a chave inclui tenant **e** conversation.

- [ ] **Step 1: Escrever `TestBotResponseFIFOPendingDeliveries` (achado 3):**
  - `client, ai := newTestNATSClient(t)` (gate + skip). `ctx` com timeout 25 s. `defer cancel`.
  - Constantes: `rounds = 10`, `workers = 5`. Cada rodada é um subteste `t.Run(fmt.Sprintf("round-%02d", r), ...)`, o que garante cancelamento e cleanup isolados por rodada (defers do subteste rodam antes dos `t.Cleanup` do subteste):
    - `tenant := uniqueTestID("fifo")`; `subject := SubjectBotResponse(tenant)`; `name := uniqueTestConsumer("fifo")`; `consumeCtx, cancelConsume := context.WithCancel(ctx)`; `t.Cleanup` do subteste chama `cleanupTestConsumer(t, client, name, subject)` (registrado depois de `require.NoError` no `subscribeResponses`, com `cancelConsume` em `defer` para rodar antes).
    - Config: `ConsumerConfig{Stream: StreamAI, Name: name, FilterSubject: subject, MaxDeliver: 3, AckWait: 2 * time.Second, MaxAckPending: workers}`.
    - **Antes de qualquer subscribe:** publicar `BotResponseRequest{MessageID: "m1", TenantID: tenant, ConversationID: "conv-1"}` e depois `BotResponseRequest{MessageID: "m2", TenantID: tenant, ConversationID: "conv-1"}` via `publishTestMessage` aguardando cada `PubAck` (registrar as sequências; `seq1 < seq2`). As duas entregas estão pendentes no broker antes da primeira aquisição do slot.
    - Iniciar `ai.subscribeResponses(consumeCtx, cfg, handler)`; `require.NoError`. Handler envia `req.MessageID` para um canal `seen` (buffer 2) e retorna nil (sem chamar `t.FailNow` na goroutine do handler).
    - Ler exatamente 2 IDs de `seen` com timeout do `ctx`; asserir `[]string{"m1","m2"}` (ordem de chegada/publicação preservada em todas as 10 rodadas).
  - Subteste adicional `serial_blocked_first`: mesma preparação (duas entregas pendentes da mesma chave antes de assinar); handler sinaliza o início do `m1` e bloqueia em `release` (select também em `<-consumeCtx.Done()`); o `m2` apenas envia seu ID para outro canal. Após iniciar a inscrição, aguardar `m1` iniciado e asserir que `m2` **não** inicia enquanto `m1` está bloqueado (select com janela de 100 ms); fechar `release`; asserir que `m2` inicia depois e a ordem observada é `m1` então `m2`; cleanup com `sync.Once` para fechar `release` e cancelar também em falha.

- [ ] **Step 2: Escrever `TestBotResponseDifferentConversationsDoNotBlock`:**
  - `client, ai := newTestNATSClient(t)`; `ctx` timeout 20 s.
  - `tenantA := uniqueTestID("tenant-a")`, `tenantB := uniqueTestID("tenant-b")`; `name := uniqueTestConsumer("keys")`; filtro `FilterSubject: SubjectBotResponseAll` (cobre os dois tenants; o consumer tem nome único e o cleanup purge os subjects dos dois tenants).
  - **Antes de assinar:** publicar `m1` em `SubjectBotResponse(tenantA)` (`TenantID: tenantA, ConversationID: "same-conv"`), `m2` em `SubjectBotResponse(tenantB)` (`TenantID: tenantB, ConversationID: "same-conv"` — mesmo id de conversa, tenant diferente) e `m3` em `SubjectBotResponse(tenantA)` (`TenantID: tenantA, ConversationID: "other-conv"`), aguardando cada `PubAck`.
  - Handler: para `m1`, sinaliza início e bloqueia em `release` (select com `<-consumeCtx.Done()`); para `m2`/`m3`, envia o ID para canal `others` e retorna nil.
  - Iniciar `subscribeResponses` com `MaxAckPending: 5`, `AckWait: 2s`; aguardar `m1` iniciado; asserir que `m2` e `m3` chegam em `others` enquanto `m1` continua bloqueado (timeout 2 s) — conversas/tenants diferentes não bloqueiam entre si e a chave do slot é o par `[tenant, conversation]` (mesmo `ConversationID` em tenant diferente não espera). Fechar `release`; aguardar os acks dos 3 via `require.Eventually` em `consumer.Info` (`AckFloor.Consumer == 3 && NumAckPending == 0`). Cleanup com contexto fresco (`context.Background()` + 5 s): `stream := client.JetStream().Stream(cleanupCtx, StreamAI)`; `require.NoError(t, stream.DeleteConsumer(cleanupCtx, name))`; `require.NoError(t, stream.Purge(cleanupCtx, jetstream.WithPurgeSubject(SubjectBotResponse(tenantA))))`; `require.NoError(t, stream.Purge(cleanupCtx, jetstream.WithPurgeSubject(SubjectBotResponse(tenantB))))`; cancelar `consumeCtx` em `defer` (roda antes dos `t.Cleanup`).

- [ ] **Step 3: Rodar e registrar o baseline vermelho**

Run: `go test ./internal/infrastructure/nats/... -run 'TestBotResponseFIFOPendingDeliveries|TestBotResponseDifferentConversationsDoNotBlock' -count=1 -v` (com o bloco de JetStream descartável)
Expected: FAIL [build failed] `undefined: subscribeResponses` (red desta task; fechada pela Task 6).

---

### Task 4: Teste de que a espera pelo slot conta no prazo desde a entrega

**Depends on:** [1]

**Files:**
- Create: `internal/infrastructure/nats/ai_consumer_deadline_test.go`

**Verify:** `go test ./internal/infrastructure/nats/... -run 'TestBotResponseSlotWaitCountsAgainstDeliveryDeadline' -count=1 -v` (com o bloco de JetStream descartável) — Expected no baseline: FAIL [build failed] (`undefined: subscribeResponses`); após a Task 6: PASS (≈5 s por causa do orçamento de 5 s). Sem `AI_MULTIMODAL_TEST_NATS_URL`: `t.Skip`.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 1 (`newTestNATSClient`, `uniqueTestID`, `uniqueTestConsumer`, `publishTestMessage`, `newTestDLQConsumer`, `cleanupTestConsumer`); Task 6 (`subscribeResponses`, `botResponseBudget` indiretamente via `cfg.AckWait = 6s` → orçamento 5 s); `StreamAI`, `StreamDLQ`, `SubjectDLQ`, `deliveryExhausted`, `deadLetter`.
- Produces: prova de que uma entrega enfileirada na mesma conversa expira o prazo de entrega enquanto aguarda o slot (sem invocar o handler e seguindo `dead-letter` normal), e que o handler que conclui com sucesso depois do prazo ainda recebe ACK.

- [ ] **Step 1: Escrever o teste:**
  - `client, ai := newTestNATSClient(t)`; `ctx` timeout 30 s.
  - `tenant := uniqueTestID("deadline")`; `subject := SubjectBotResponse(tenant)`; `name := uniqueTestConsumer("deadline")`; `cfg := ConsumerConfig{Stream: StreamAI, Name: name, FilterSubject: subject, MaxDeliver: 1, AckWait: 6 * time.Second, MaxAckPending: 2}` (workers = 2; orçamento esperado = 5 s).
  - `dlq := newTestDLQConsumer(t, ctx, client, name)` **antes** de iniciar a inscrição (captura `SubjectDLQ(name)` no `StreamDLQ`).
  - **Antes de assinar:** publicar `m1` e `m2` (`TenantID: tenant, ConversationID: "conv-1"`, IDs `"m1"`/`"m2"`) aguardando cada `PubAck`.
  - `consumeCtx, cancelConsume := context.WithCancel(ctx)`; `release := make(chan struct{})` com `sync.Once` para fechar em cleanup.
  - Handler: no `m1`, sinaliza `m1Started` e bloqueia em `select { case <-release: return nil; case <-consumeCtx.Done(): return consumeCtx.Err() }` — ignora deliberadamente `ctx` recebido (simula provedor que não honra cancelamento); no `m2`, envia `"m2"` para `m2Seen` e retorna nil (não deve ocorrer).
  - Iniciar `subscribeResponses(consumeCtx, cfg, handler)`; aguardar `m1Started`.
  - Ler 1 mensagem de `dlq.Fetch(1, jetstream.FetchMaxWait(7*time.Second))` (ou iterar `Messages()` com timeout do `ctx`): deve chegar dentro de ~5 s (orçamento desde a entrega) com payload JSON decodificando `BotResponseRequest.MessageID == "m2"`; isso prova que `ticket.wait(deliveryCtx)` expirou durante a espera (se o prazo só começasse após adquirir o slot, nada chegaria enquanto `m1` bloqueia) e que o erro seguiu o caminho normal (`deliveryExhausted` → `deadLetter` + Ack).
  - Asserir que `m2Seen` está vazio (handler de `m2` nunca foi invocado).
  - Fechar `release`; aguardar `consumer.Info`: `AckFloor.Consumer == 2 && NumAckPending == 0` via `require.Eventually` (≤2 s) — `m1` concluiu com sucesso mesmo com o `deliveryCtx` expirado e recebeu ACK; `m2` foi ACKado pelo `deadLetter`.
  - Cleanup registrado antes das asserções: fechar `release` via `sync.Once`, `cancelConsume()`, `cleanupTestConsumer(t, client, name, subject)`; cleanup do DLQ já registrado pelo helper.
  - Evitar `t.FailNow` na goroutine do handler; usar canais e `require` apenas na goroutine do teste.

- [ ] **Step 2: Rodar e registrar o baseline vermelho**

Run: `go test ./internal/infrastructure/nats/... -run 'TestBotResponseSlotWaitCountsAgainstDeliveryDeadline' -count=1 -v` (com o bloco de JetStream descartável)
Expected: FAIL [build failed] `undefined: subscribeResponses` (red desta task; fechada pela Task 6).

---

### Task 5: Teste de rajada contra `AckWait` (T83) e caminho de erro/dead-letter do consumidor de resposta

**Depends on:** [1]

**Files:**
- Create: `internal/infrastructure/nats/ai_consumer_burst_test.go`

**Verify:** `go test ./internal/infrastructure/nats/... -run 'TestAIConsumerBurst|TestBotResponseErrorDeadLetters' -count=1 -v` (com o bloco de JetStream descartável) — Expected no baseline: FAIL [build failed] (`undefined: subscribeResponses`); após a Task 6: PASS. Sem `AI_MULTIMODAL_TEST_NATS_URL`: `t.Skip`.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 1 (`newTestNATSClient`, `uniqueTestID`, `uniqueTestConsumer`, `publishTestMessage`, `newTestDLQConsumer`, `cleanupTestConsumer`); Task 6 (`subscribeResponses`); `ConsumerConfig`, `StreamAI`, `jetstream.Msg`, `jetstream.MsgMetadata`, `SubjectBotResponse`, `SubjectDLQ`, `jetstream.FetchMaxWait`.
- Produces: T83 — 7 mensagens para 5 workers com `AckWait` 2 s, prazo comum de 1,5 s (< `AckWait`) para saturar, drenar e confirmar ACKs via `AckFloor`; metadados obrigatórios (`Metadata()`, `NumDelivered == 1`), IDs únicos, saturação (`NumAckPending == 5`, `NumPending == 2`), observação de ausência de redelivery por janela ≥ `AckWait` (`AckWait + 100 ms`), cancelamento com trabalho incompleto sem ACK e cancelamento com sucesso ACKado. Mais um teste de erro vivo → `deadLetter`.

- [ ] **Step 1: Escrever `TestAIConsumerBurst` (T83):**
  - `client, ai := newTestNATSClient(t)`; `ctx` timeout 25 s; `const capacity, burst = 5, 7`; `const ackWait = 2 * time.Second`.
  - Subtests `ack` (`shutdownMode ""`), `cancel_incomplete` (`"incomplete"`) e `cancel_success_acks` (`"success"`), sequenciais (sem `t.Parallel()`).
  - Em cada subteste: `tenant := uniqueTestID("burst")`; `subject := SubjectBotResponse(tenant)`; `name := uniqueTestConsumer("burst")`; `cfg := ConsumerConfig{Stream: StreamAI, Name: name, FilterSubject: subject, MaxDeliver: 3, AckWait: ackWait, MaxAckPending: capacity}`; `consumeCtx, cancelConsume := context.WithCancel(ctx)`; `release := make(chan struct{})` com `sync.Once`; `started := make(chan delivery, 3*burst)`; `finished := make(chan struct{}, 3*burst)`; tipo local `delivery{id string; meta *jetstream.MsgMetadata; err error}`.
  - Handler interno: `meta, err := msg.Metadata()`; envia `delivery{req.MessageID, meta, err}` para `started`; `defer finished <- struct{}{}`; `select { case <-consumeCtx.Done(): if shutdownMode=="success" { return nil }; return consumeCtx.Err(); case <-release: return nil }`. (Seleciona no `consumeCtx` capturado, não no `deliveryCtx` recebido; `require` só nas asserções do teste a partir de `delivery.err`/`d.meta`.)
  - Cleanup registrado antes das asserções: `cancelConsume()`, fechar `release` via `sync.Once`, `cleanupTestConsumer(t, client, name, subject)`.
  - Iniciar `ai.subscribeResponses(consumeCtx, cfg, handler)`; obter `consumer, err := stream.Consumer(ctx, name)`.
  - **Prazo comum** a partir de antes do primeiro publish: `budget, cancelBudget := context.WithTimeout(ctx, 1500*time.Millisecond)` (< `AckWait` 2 s). Publicar 7 mensagens com **conversas distintas** (`TenantID: tenant`, `ConversationID: fmt.Sprintf("conv-%d", i)`, `MessageID: fmt.Sprintf("m-%d", i)`) aguardando cada `PubAck`; registrar `last = seq` da última.
  - `waitStarted(n)`: ler `n` de `started` dentro de `budget`; `require.NoError(d.err)`, `require.NotNil(d.meta)`, `require.Equal(uint64(1), d.meta.NumDelivered)`, `require.True(want[d.id])` e remover do mapa `want` (detecta duplicata/ID inesperado).
  - `waitStarted(capacity)`; `info, err := consumer.Info(budget)`; `require.Equal(capacity, info.NumAckPending)`; `require.Equal(uint64(burst-capacity), info.NumPending)` (excedente fica no servidor; nenhum worker ocupado fez novo pull).
  - `cancel_incomplete`: `cancelConsume()`; aguardar `finished` de `capacity` handlers dentro de `budget`; janela sem nova invocação: select em `started` vs `time.After(ackWait + 100*time.Millisecond)` (dentro de `ctx`) → não pode chegar handler novo; `info = consumer.Info(ctx)`; `require.Zero(info.NumRedelivered)`; `require.Zero(info.AckFloor.Consumer)` (entregas interrompidas sem ACK para redelivery); `require.Equal(uint64(capacity), info.Delivered.Consumer)`; `require.Equal(uint64(burst-capacity), info.NumPending)`.
  - `cancel_success_acks`: `cancelConsume()`; aguardar `finished` de `capacity` handlers; `require.Eventually` (dentro do `budget`): `info, err = consumer.Info(budget)` com `info.AckFloor.Consumer == capacity && info.NumAckPending == 0 && info.NumPending == burst-capacity` (sucesso ACKado mesmo em shutdown; overflow continua pendente no servidor); janela sem nova invocação por `ackWait + 100*time.Millisecond`; `info = consumer.Info(ctx)`; `require.Zero(info.NumRedelivered)`; `require.Equal(uint64(capacity), info.AckFloor.Consumer)`; `require.Equal(uint64(capacity), info.Delivered.Consumer)`; `require.Equal(uint64(burst-capacity), info.NumPending)`.
  - `ack`: `close(release)` (via `sync.Once`); `waitStarted(burst - capacity)`; `require.Eventually` (dentro de `budget`): `info.AckFloor.Stream == last && info.AckFloor.Consumer == burst && info.NumAckPending == 0 && info.NumPending == 0` (ACKs confirmados via `AckFloor`); janela sem nova invocação por `ackWait + 100*time.Millisecond`; `info = consumer.Info(ctx)`; `require.Zero(info.NumRedelivered)`; `require.Equal(uint64(burst), info.Delivered.Consumer)`.

- [ ] **Step 2: Escrever `TestBotResponseErrorDeadLetters`:**
  - `client, ai := newTestNATSClient(t)`; `ctx` timeout 20 s; `tenant := uniqueTestID("err")`, `subject := SubjectBotResponse(tenant)`, `name := uniqueTestConsumer("err")`, `cfg := ConsumerConfig{Stream: StreamAI, Name: name, FilterSubject: subject, MaxDeliver: 1, AckWait: 2 * time.Second, MaxAckPending: 5}`.
  - `dlq := newTestDLQConsumer(t, ctx, client, name)`; publicar 1 `BotResponseRequest{MessageID: "e1", TenantID: tenant, ConversationID: "conv-1"}` antes de assinar.
  - `consumeCtx, cancelConsume := context.WithCancel(ctx)`; handler envia `req.MessageID` para `called` (buffer 1) e retorna `errors.New("falha de negocio")`; `require.NoError(t, ai.subscribeResponses(consumeCtx, cfg, handler))`.
  - Ler 1 mensagem de `dlq.Fetch(1, jetstream.FetchMaxWait(2*time.Second))`; decodificar JSON e asserir `MessageID == "e1"` (erro com `ctx` vivo segue `deliveryExhausted` → `deadLetter` + Ack, não é engolido pelo caminho de shutdown).
  - `require.Eventually`: `consumer.Info`: `AckFloor.Consumer == 1 && NumAckPending == 0`; `called` recebeu exatamente 1 `"e1"` (sem nova invocação).
  - Cleanup: `cancelConsume()`, `cleanupTestConsumer(t, client, name, subject)`.

- [ ] **Step 3: Rodar e registrar o baseline vermelho**

Run: `go test ./internal/infrastructure/nats/... -run 'TestAIConsumerBurst|TestBotResponseErrorDeadLetters' -count=1 -v` (com o bloco de JetStream descartável)
Expected: FAIL [build failed] `undefined: subscribeResponses` (red destas tasks; fechadas pela Task 6).

---

## Phase 3: Nível 3 do grafo — implementação em `ai_consumer.go`

> **Execution:** non-blocking — level 3 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 6: Implementar o consumidor concorrente de `bot.response` com admissão FIFO por conversa

**Depends on:** [2, 3, 4, 5]

**Files:**
- Modify: `internal/infrastructure/nats/ai_consumer.go` — adicionar `botResponseSlot`, `botResponseSlots`, `botResponseTicket`, `reserve`/`wait`/`release`/`acquire`, `botResponseBudget`, `botResponseDeliveryHandler`, `subscribeResponses`, `createConsumer`; refatorar `subscribe` para usar `createConsumer`; trocar `SubscribeBotResponse` para chamar `subscribeResponses`. **Único arquivo de produção desta fatia.**

**Verify:**
1. Sem `AI_MULTIMODAL_TEST_NATS_URL`: `go test ./internal/infrastructure/nats/... -count=1 -timeout 90s` — Expected: PASS (testes de integração com `t.Skip`; `TestBotResponseSlots*`/`TestBotResponseBudget` e testes pré-existentes passam).
2. Com o bloco de JetStream descartável acima: `go test ./internal/infrastructure/nats/... -count=1 -timeout 120s -v` — Expected: PASS (todos os testes: slots, FIFO achado 3, prazo, rajada T83, erro/dead-letter, existentes).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 2 (testes unitários das assinaturas), Task 3 (teste FIFO/independência), Task 4 (teste de prazo), Task 5 (T83 + erro), `ConsumerConfig`, `deliveryExhausted`, `deadLetter`, `StreamAI`, `ConsumerAIResponder`, `SubjectBotResponseAll`, `BotResponseRequest`, `BotResponseHandler`, `jetstream.Msg`, `jetstream.ConsumerConfig`/`Consumer`/`Fetch`/`FetchMaxWait`/`AckExplicitPolicy`/`DeliverAllPolicy`.
- Produces: exatamente os contratos da seção "Contratos a produzir" (`reserve`/`wait`/`release`/`acquire`, `botResponseBudget`, `botResponseDeliveryHandler`, `subscribeResponses`, `createConsumer`); `SubscribeBotResponse` com cfg inalterada (`AckWait: 60s`, `MaxAckPending: 50`, `MaxDeliver: 3`, `Name: ConsumerAIResponder`, `FilterSubject: SubjectBotResponseAll`).

- [ ] **Step 1: Confirmar o baseline vermelho das tasks de teste**

Run: `go test ./internal/infrastructure/nats/... -count=1 -timeout 90s`
Expected: FAIL [build failed] com `undefined: subscribeResponses`, `undefined: botResponseSlots`, `undefined: botResponseBudget` (testes das Tasks 2–5).

- [ ] **Step 2: Adicionar `botResponseSlot`, `botResponseSlots`, `botResponseTicket` e métodos** (importar `sync`):

  - `reserve(key)`: sob `s.mu`, inicializar `s.byConversation` se nil, obter/criar `slot`, `slot.refs++`, liberar `s.mu`; então sob `slot.mu`: se `!slot.held && len(slot.queue) == 0`, marcar `slot.held = true` e devolver ticket com `ready == nil` (concedido de imediato); senão criar `ready := make(chan struct{})`, `slot.queue = append(slot.queue, ready)` e devolver ticket com `ready`.
  - `wait(ctx)`: (a) `ready == nil`: se `ctx.Err() != nil`, chamar `release()` e devolver `ctx.Err()`; senão `nil`. (b) `select` entre `<-ready` e `<-ctx.Done()`: em `<-ready`, se `ctx.Err() != nil`, chamar `release()` e devolver `ctx.Err()`, senão `nil`; em `<-ctx.Done()`, sob `slot.mu` remover `ready` de `slot.queue` preservando ordem; se removido, apenas soltar referência (`refs--`; deletar do mapa se 0); se não encontrado (o slot já foi entregue a este ticket), chamar `release()` (repassa ao próximo da fila ou libera) e devolver `ctx.Err()`. Em erro o ticket fica limpo; não pode ser liberado de novo.
  - `release()`: sob `slot.mu`, se `len(slot.queue) > 0`, retirar o primeiro (`next := slot.queue[0]; slot.queue = slot.queue[1:]`) e `close(next)` mantendo `held = true`; senão `slot.held = false`. Depois soltar referência sob `s.mu` (`refs--`; se 0, `delete(s.byConversation, key)`).
  - `acquire(ctx, key)`: chamar `reserve(key)`, depois `wait(ctx)`; em erro devolver `nil, err`; em sucesso devolver `ticket.release, nil`.
  - **Ordem de locks:** nunca manter `slots.mu` e `slot.mu` simultaneamente (`reserve`: `slots.mu` → solta → `slot.mu`; `release`: `slot.mu` → solta → `slots.mu`). Comentário de uma linha no tipo `botResponseSlot`: FIFO local à inscrição, sem lock distribuído entre réplicas.
  - `botResponseBudget(ackWait)`: se `ackWait <= 0` devolver 0; `reserve := 10 * time.Second`; se `ackWait/6 < reserve`, `reserve = ackWait / 6`; devolver `ackWait - reserve` (60 s → 50 s; 6 s → 5 s).

- [ ] **Step 3: Extrair `createConsumer(ctx, cfg)` e usá-lo em `subscribe`:**

  - Mover para `createConsumer` o bloco atual de `subscribe` que busca o stream (`c.client.js.Stream(ctx, cfg.Stream)`) e cria/atualiza o consumer com o mesmo `jetstream.ConsumerConfig` (Name, Durable, FilterSubject, AckPolicy, MaxDeliver, AckWait, MaxAckPending, DeliverPolicy) e o mesmo tratamento de erros; manter `c.consumers = append(c.consumers, consumer)` dentro do helper e devolver `(jetstream.Consumer, error)`.
  - Em `subscribe`, substituir só esse bloco pela chamada `consumer, err := c.createConsumer(ctx, cfg)` + `if err != nil { return err }`; o restante do laço serial permanece idêntico (inclusive `Fetch(10)` e a lógica Ack/Nak/dead-letter), preservando `SubscribeBotAnalysis`/`SubscribeBotEscalation`.

- [ ] **Step 4: Implementar `subscribeResponses(ctx, cfg, handler)`:**

  - `consumer, err := c.createConsumer(ctx, cfg)`; se erro, devolver erro.
  - `slots := &botResponseSlots{}`; `workers := max(1, cfg.MaxAckPending)`; `gate := make(chan struct{}, 1)`.
  - Definir `complete := func(msg jetstream.Msg, err error)` com a ordem exata: `err == nil` → `_ = msg.Ack()` e retornar (comentário: handler já publicou o outbound ao suceder; ACK sempre, inclusive em shutdown, para não duplicar na redelivery); `err != nil && ctx.Err() != nil` → retornar sem Ack/Nak (interrompido pelo shutdown; fica para redelivery após `AckWait`); `err != nil && deliveryExhausted(msg, cfg.MaxDeliver)` → `deadLetter(ctx, c.client, cfg.Name, msg, err)`; caso contrário → `_ = msg.NakWithDelay(5 * time.Second)`.
  - Iniciar `workers` goroutines; cada uma repete enquanto `ctx.Err() == nil`:
    1. Adquirir o gate: `select { case gate <- struct{}{}: case <-ctx.Done(): return }`; se `ctx.Err() != nil` após adquirir, devolver o token e retornar.
    2. `batch, err := consumer.Fetch(1, jetstream.FetchMaxWait(250*time.Millisecond))`. Em erro: liberar gate; se `ctx.Err() != nil` retornar; backoff de 1 s com `select` entre timer e `ctx.Done()` (em `ctx.Done()` retornar); continuar.
    3. Ler a primeira mensagem de `batch.Messages()`; se não houver, liberar gate e continuar.
    4. **Ainda com o gate:** criar `deliveryCtx, cancel := context.WithTimeout(ctx, botResponseBudget(cfg.AckWait))` no instante da entrega; `json.Unmarshal(msg.Data(), &req)` em `BotResponseRequest`; se ok, `ticket := slots.reserve([2]string{req.TenantID, req.ConversationID})`; **só então** liberar o gate (`<-gate`). Invariante (comentar): `Fetch(1)` serializado + reserva antes de liberar o gate ⇒ ordem de reserva = ordem de entrega do broker, mesmo com duas entregas já pendentes antes da primeira aquisição do slot; a espera/handler fora do gate mantém concorrência entre chaves diferentes.
    5. Se erro de unmarshal: `cancel()`; `complete(msg, fmt.Errorf("failed to unmarshal bot response request: %w", decodeErr))`; continuar.
    6. `if err := ticket.wait(deliveryCtx); err != nil { cancel(); complete(msg, err); continue }` (em erro `wait` já limpou o ticket; se `ctx` da inscrição estiver cancelado, `complete` não ACKa/NAKa; se for prazo de entrega com `ctx` vivo, segue Nak/dead-letter).
    7. `err = handler(deliveryCtx, msg, &req)`; `ticket.release()`; `cancel()`; `complete(msg, err)`.
  - Não iniciar trabalho novo depois de `ctx` cancelado (o gate/loop param; mensagens já entregues tratadas pelo item 6/7 deixam o comportamento de shutdown descrito); `FetchMaxWait(250ms)` limita a latência de saída do worker.
  - Não usar `runWithInProgress` neste consumidor (não está no contrato da V5); o handler da V7 controla seu próprio prazo.

- [ ] **Step 5: Trocar `SubscribeBotResponse` para usar `subscribeResponses`:**

  - Manter `cfg` com os valores atuais (`StreamAI`, `ConsumerAIResponder`, `SubjectBotResponseAll`, `MaxDeliver: 3`, `AckWait: 60 * time.Second`, `MaxAckPending: 50`).
  - Chamar `c.subscribeResponses(ctx, cfg, func(deliveryCtx context.Context, _ jetstream.Msg, req *BotResponseRequest) error { return handler(deliveryCtx, req) })`.
  - O unmarshal e a mensagem de erro `"failed to unmarshal bot response request: %w"` passam a viver em `subscribeResponses`; o `BotResponseHandler` público e a assinatura de `SubscribeBotResponse` não mudam.

- [ ] **Step 6: Rodar os testes sem a variável de ambiente**

Run: `go test ./internal/infrastructure/nats/... -count=1 -timeout 90s`
Expected: PASS (testes unitários das slots e pré-existentes; integração com `t.Skip`).

- [ ] **Step 7: Rodar os testes com o JetStream descartável**

Executar o bloco PowerShell "Comando de verificação com JetStream descartável" (start do `nats-server -js -p 14223 -sd <temp único>`, `AI_MULTIMODAL_TEST_NATS_URL`, `go test ... -timeout 120s -v`, `finally` com `Stop-Process` e remoção do diretório).
Expected: PASS em todos os testes, incluindo `TestBotResponseSlots*`, `TestBotResponseFIFOPendingDeliveries`, `TestBotResponseDifferentConversationsDoNotBlock`, `TestBotResponseSlotWaitCountsAgainstDeliveryDeadline`, `TestAIConsumerBurst` (3 subtestes) e `TestBotResponseErrorDeadLetters`.

---

## Phase 4: Nível 4 do grafo — guarda de serialidade de análise e escalonamento

> **Execution:** non-blocking — level 4 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 7: Teste-guarda de que análise e escalonamento permanecem seriais

**Depends on:** [1, 6]

**Files:**
- Create: `internal/infrastructure/nats/ai_consumer_serial_test.go`

**Verify:** `go test ./internal/infrastructure/nats/... -run 'TestSubscribeBotAnalysisAndEscalationRemainSerial' -count=1 -v` (com o bloco de JetStream descartável) — Expected: PASS (baseline verde contra a implementação da Task 6; guarda de regressão). Sem `AI_MULTIMODAL_TEST_NATS_URL`: `t.Skip`.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 1 (`newTestNATSClient`, `uniqueTestID`, `publishTestMessage`, `cleanupTestConsumer`); Task 6 (`SubscribeBotAnalysis`, `SubscribeBotEscalation` e laço `subscribe` preservados); `BotAnalysisRequest`, `BotEscalationRequest`, `SubjectBotAnalyze`, `SubjectBotEscalate`, `ConsumerAIAnalyzer`, `ConsumerAIEscalation`, `StreamAI`.
- Produces: prova de que `bot.analyze` e `bot.escalate` continuam processando uma mensagem por vez (segunda mensagem não inicia enquanto a primeira está bloqueada no handler).

- [ ] **Step 1: Escrever `TestSubscribeBotAnalysisAndEscalationRemainSerial`:**
  - `client, ai := newTestNATSClient(t)`; `ctx` timeout 25 s.
  - Subtests `analysis` e `escalation` (sem `t.Parallel()`):
    - `tenant := uniqueTestID("serial-analysis")` (ou `"serial-escalation"`); `subject := SubjectBotAnalyze(tenant)` (ou `SubjectBotEscalate(tenant)`); `name := ConsumerAIAnalyzer` (ou `ConsumerAIEscalation`).
    - **Antes de assinar:** publicar 2 mensagens no subject: para analysis, `BotAnalysisRequest{MessageID: "a1", TenantID: tenant, ConversationID: "conv-1", Content: "one"}` e `{MessageID: "a2", ...}`; para escalation, `BotEscalationRequest{ConversationID: "conv-1", TenantID: tenant, Reason: "one"}` e `{"two"}`; aguardar cada `PubAck`.
    - `consumeCtx, cancelConsume := context.WithCancel(ctx)`; `release := make(chan struct{})` com `sync.Once`; `started := make(chan string, 2)`; handler recebe `req` (captura o identificador `MessageID` ou `Reason`), envia para `started`, e na primeira invocação bloqueia em `select { case <-release: return nil; case <-consumeCtx.Done(): return consumeCtx.Err() }`; na segunda retorna nil.
    - Iniciar `ai.SubscribeBotAnalysis(consumeCtx, handler)` (ou `ai.SubscribeBotEscalation(consumeCtx, handler)`) — `require.NoError`.
    - Ler 1 identificador de `started` (primeira mensagem iniciada); asserir que nenhum segundo handler inicia durante 300 ms (`select` em `started` vs timer — o laço serial segura a segunda mensagem no batch local).
    - Fechar `release`; ler o segundo identificador de `started` (ordem preservada); aguardar ACKs via `require.Eventually` em `consumer.Info` (`AckFloor.Consumer == 2 && NumAckPending == 0`, consumidor obtido por `client.JetStream().Stream(ctx, StreamAI)` + `Consumer(ctx, name)`).
    - Cleanup registrado antes das asserções: `cancelConsume()`, fechar `release` via `sync.Once`, `cleanupTestConsumer(t, client, name, subject)`.

- [ ] **Step 2: Rodar e registrar o baseline verde**

Run: `go test ./internal/infrastructure/nats/... -run 'TestSubscribeBotAnalysisAndEscalationRemainSerial' -count=1 -v` (com o bloco de JetStream descartável)
Expected: PASS (guarda de regressão; a implementação da Task 6 não altera a serialidade de análise/escalonamento).

---

## Verificação final da fatia (controller, após Task 7)

1. `go test ./internal/infrastructure/nats/... -count=1 -timeout 90s` sem `AI_MULTIMODAL_TEST_NATS_URL` → PASS (integração em `t.Skip`; unitários e pré-existentes verdes).
2. Bloco PowerShell de JetStream descartável (`nats-server -js -p 14223 -sd <temp>` + `AI_MULTIMODAL_TEST_NATS_URL`) com `go test ./internal/infrastructure/nats/... -count=1 -timeout 120s -v` → PASS; servidor e diretório temporário removidos no `finally`.
3. Confirmar `git diff --name-only` contém apenas `internal/infrastructure/nats/ai_consumer.go` + os arquivos de teste desta fatia (sem `cmd/server`, `consumer.go`, `subjects.go`, `client.go`, `repository`).
