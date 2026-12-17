# Spec — Headers HTTP adicionais no provider custom

Issue: https://github.com/LeonardoDiasRR/linktor/issues/6

## Contexto

O gateway `https://opencode.ai/zen/go/v1` exige o header `x-opencode-session` no
`POST /chat/completions`; sem ele responde HTTP 400
(`{"type":"error","error":{"type":"MissingSessionID",...}}`). O cliente custom
(`internal/adapters/ai/openai/client.go`, `postCustom`/`setHeaders`) envia apenas
`Content-Type`, `Authorization` (quando há token) e `OpenAI-Organization`, então o
teste de bot com `provider=custom` falha. Além disso, `postCustom` devolve apenas
`API error (<status>)` e descarta o corpo do erro upstream, sem registrar no log a
mensagem real do gateway.

A base do provider custom já existe em `main`: `entity.BotConfig` traz
`custom_base_url`/`custom_api_key` (token criptografado e redigido), o adapter
OpenAI tem o caminho `postCustom` com egress policy e filtro anti-reflexão de
credencial, `buildCustomAIProvider` (`cmd/server/main.go`) monta o provider por bot
e `fetchCustomModels` (`internal/api/handlers/bot.go`) faz a descoberta de modelos.

## Decisões

- **Validação por denylist + formato**, não allowlist fixa de nomes: o mapa precisa
  atender qualquer provider custom que exija um header extra (pedido explícito da
  issue). Além de `Authorization` e `Content-Type`, controlados pelo cliente,
  a denylist rejeita headers que o transporte pode ignorar ou que interferem no
  destino, no enquadramento da mensagem ou na conexão (lista completa na seção 2).
  `Accept-Encoding` também entra na denylist: o transporte `net/http` gerencia a
  negociação de content-coding (pede gzip e descomprime automaticamente); um
  valor manual desliga o auto-decompress do Go e pode pedir codificações que o
  cliente não decodifica, quebrando inferência e descoberta. Rejeitar na entrada
  evita aceitar uma configuração sem efeito ou que altere o transporte.
- **Valores em texto simples**: sem criptografia em repouso nem redação nas
  respostas. O caso de uso é identificador de sessão/roteamento
  (`x-opencode-session: <uuid>`); valores aparecem em claro nas respostas de bot
  (Get/List/Create/Update) e no JSONB `bots.config`. Decisão consciente do dono da
  issue; se um header vier a carregar token sensível, isso exige revisão (criptografia
  como `custom_api_key`).
- **Escopo: somente backend.** Sem mudança no admin UI (`web/admin`); configuração
  via API (`custom_headers` nos payloads de create/update/config e na descoberta).
- **Descoberta simétrica com `api_key`**: `custom_headers` explícito no request de
  descoberta tem precedência; sem ele, os headers salvos do bot são usados via
  `bot_id` somente na mesma condição já exigida para o token salvo (mesmo destino
  normalizado e sem `tokenless`) — nunca enviar valores salvos para um endpoint
  diferente.
- **Precedência dos headers fixos do cliente**: em tempo de request, os headers fixos
  (`Content-Type`, `Authorization`, `OpenAI-Organization`) vencem qualquer header
  custom com o mesmo nome. A denylist no save é a primeira barreira; a ordem em
  `setHeaders` é a segunda.

## Escopo

### 1. Modelo de dados

`internal/domain/entity/bot.go` — novo campo em `BotConfig`:

| Campo JSON | Tipo | Descrição |
|---|---|---|
| `custom_headers` | map string→string | Headers HTTP adicionais enviados ao endpoint custom (opcional) |

- Tag `json:"custom_headers,omitempty"`; persistido no JSONB `bots.config` existente
  (sem migração, sem coluna nova, sem criptografia).
- `entity.Bot.MarshalJSON` não muda: `custom_headers` não é redigido (decisão acima).
- Bots não custom podem carregar o campo no JSON, mas ele só tem efeito no runtime
  quando `provider == "custom"` (único caminho que o repassa ao provider).

### 2. Validação no save

`internal/application/service/bot.go` — nova função exportada
`ValidateCustomHeadersInput(headers map[string]string) error` (mesmo padrão de
`ValidateCustomAPIKeyInput`, com `errors.ErrCodeBadRequest`), mais as constantes, ao
lado de `minCustomAPIKeyLength`:

- `maxCustomHeadersCount = 10`; `maxCustomHeaderNameLength = 64`;
  `maxCustomHeaderValueLength = 4096`.

Regras (mapa nil/vazio é válido e significa "sem headers"):

1. **Quantidade**: no máximo 10 entradas.
2. **Nome**:
   - denylist (comparação case-insensitive): `Authorization`, `Content-Type`,
     `Host`, `Content-Length`, `Transfer-Encoding`, `Connection`, `Keep-Alive`,
     `Proxy-Connection`, `TE`, `Trailer`, `Upgrade` e `Accept-Encoding` →
     rejeita; `Accept-Encoding` é gerenciado pelo transporte `net/http`, que
     negocia gzip e descomprime automaticamente (header manual desliga o
     auto-decompress do Go e pede codificações que o cliente não decodifica);
   - formato: token HTTP válido (RFC 7230 `tchar`: apenas alfanuméricos e
     ``!#$%&'*+-.^_`|~`` — sem espaço, sem caracteres de controle), não vazio,
     ≤ 64 caracteres.
3. **Valor**: sem caracteres de controle (bytes 0x00–0x1F e 0x7F, o que bloqueia
   injeção de header/CRLF); ≤ 4096 caracteres. Valor vazio é permitido.

Qualquer violação rejeita o mapa inteiro com 400 e mensagem clara no estilo
`custom_headers must ...` (mensagens de erro em inglês, como as existentes).

### 3. API — create/update/config

- `CreateBotRequest`, `UpdateBotRequest` e `UpdateBotConfigRequest`
  (`internal/api/handlers/bot.go`) ganham `CustomHeaders map[string]string` com json
  `custom_headers`; os handlers repassam para `CreateBotInput`/`UpdateBotInput`
  (`internal/application/service/bot.go`, campos novos com o mesmo tipo).
- **Create**: valida (`ValidateCustomHeadersInput`) e grava no `bot.Config`.
- **Update** (`UpdateForTenant`): campo nil (ausente/`null` no JSON) preserva os
  headers salvos; mapa não nil substitui (`{}` limpa). Valida quando não nil, antes
  de aplicar.
- **UpdateConfig** (`PUT /bots/:id/config`): o handler já monta o config a partir do
  bot carregado (`config := bot.Config`), então headers ausentes preservam o salvo
  sem código extra; `req.CustomHeaders != nil` substitui. A validação entra no
  `UpdateConfig` do service, ao lado de `ValidateCustomAPIKeyInput`.
- Sem mecânica de redação/`tokenless`/preservação atômica (isso é específico do
  `custom_api_key` criptografado): headers são config em claro e viajam no marshal do
  config pelo repositório.
- Atualizar os comentários godoc (Swagger) dos handlers que documentam os payloads.

### 4. Runtime de inferência

Encaminhar o mapa até o client OpenAI:

1. `buildCustomAIProvider` (`cmd/server/main.go`) passa
   `CustomHeaders: bot.Config.CustomHeaders`.
2. `openai.ProviderConfig` e `openai.ClientConfig` ganham o campo
   `CustomHeaders map[string]string`; `NewProvider` repassa; `NewClient` armazena no
   `Client.customHeaders`.
3. `setHeaders` (`internal/adapters/ai/openai/client.go`): aplica os headers custom
   primeiro (quando o mapa é não vazio — só o provider custom o preenche) e só depois
   define os fixos (`Content-Type`, `Authorization`, `OpenAI-Organization`), garantindo
   precedência dos fixos. Vale para `postCustom` (`/chat/completions` e
   `/embeddings`) e para o caminho não custom (onde o mapa é vazio e nada muda).
4. Providers `openai`, `anthropic` e `ollama` não mudam: nunca preenchem
   `customHeaders`.

### 5. Descoberta de modelos (`POST /ai/custom-models`)

- `CustomModelsRequest` (`internal/api/handlers/bot.go`) ganha
  `CustomHeaders map[string]string` json `custom_headers`.
- `custom_headers` explícito é validado com `ValidateCustomHeadersInput`, inclusive
  a mesma denylist case-insensitive da seção 2 usada no save; responde 400 com
  mensagem clara se inválido.
- Resolução (simétrica ao `api_key`):
  1. `custom_headers` explícito (não nil) → usar o explícito;
  2. senão, no ramo `bot_id` que já reusa credencial salva (mesmo destino normalizado
     e sem `tokenless`) → usar `bot.Config.CustomHeaders` do bot;
  3. senão → nenhum header.
- `fetchCustomModels` ganha o parâmetro `headers map[string]string` e os aplica na
  request `GET /models` antes do `Authorization` (fixo vence), mantendo o egress
  policy, o timeout de 10s e o filtro de reflexão já existentes.
- Observação da issue: o `/models` do opencode.ai responde 200 mesmo sem o header; o
  suporte existe para gateways que o exijam também na descoberta.

### 6. Extra — corpo do erro upstream em `postCustom`

Hoje `postCustom` devolve `fmt.Errorf("API error (%d)", resp.StatusCode)` sem ler o
corpo. Passar a:

1. No ramo de status != 200, ler o corpo com limite pequeno (constante nova, ex.
   `maxCustomErrorBodyBytes = 4096`; leitura best-effort, erro de leitura não mascar
   o status).
2. Truncar a mensagem a ~512 runas.
3. Redigir a credencial: substituir ocorrências de `c.apiKey` (já normalizado no
   `NewClient`) por `[redacted]` — mesma preocupação do filtro `checkCustomResponse`.
4. Devolver `fmt.Errorf("API error (%d): %s", resp.StatusCode, corpo)`, para que a
   mensagem real do gateway (ex. `MissingSessionID`) apareça no teste do bot e nos
   logs, em vez de um 500 sem causa.

O caminho de sucesso (status 200) não muda: continua `ReadLimited(4 MiB)` +
`checkCustomResponse` + unmarshal.

## Fora de escopo

- Admin UI (`web/admin`): campos no formulário e integração com "Ver modelos".
- Criptografia/redação dos valores de `custom_headers`.
- Allowlist fixa de nomes de header permitidos.
- Geração automática de UUID por request para `x-opencode-session` (a issue cita como
  alternativa; o mapa explícito atende).
- Outros dialetos de provider (Anthropic/Ollama) e headers nos providers globais.
- Migração de banco (o campo vive no JSONB existente).

## Critérios de aceite

1. Bot `provider=custom` com `{"custom_headers": {"x-opencode-session": "<uuid>"}}`
   envia esse header no `POST /chat/completions` (e `/embeddings`); o cenário do
   gateway opencode.ai passa a responder 200.
2. Save de create/update/config rejeita com 400: header `Authorization` ou
   `Content-Type` (qualquer casing), nome fora do contrato de token HTTP, valor com
   caracteres de controle, e excessos de quantidade/tamanho.
3. Edições que não tocam `custom_headers` preservam o salvo; objeto presente
   substitui; `{}` limpa.
4. Descoberta envia headers explícitos (validados) e, via `bot_id`, os headers
   salvos apenas no mesmo destino sem `tokenless`; endpoint diferente não recebe
   valores salvos.
5. Erro de status != 200 em `postCustom` inclui o corpo upstream truncado com a
   credencial redigida.
6. Headers fixos do cliente vencem colisão com headers custom em runtime.
7. Providers `openai`, `anthropic`, `ollama` e bots sem `custom_headers` mantêm o
   comportamento atual byte a byte nas requests.

## Testes

- **service** (`internal/application/service/bot_test.go`): tabela para
  `ValidateCustomHeadersInput` (válido; denylist em casing variado; nome com espaço/
  controle/vazio; valor com `\r\n`/NUL; limites de quantidade, nome e valor);
  Create/Update/UpdateConfig com headers (aceita, rejeita, preserva quando ausente,
  limpa com `{}`).
- **openai** (`internal/adapters/ai/openai/`): `postCustom` envia os headers
  configurados (httptest capturando a request); header fixo vence colisão; corpo de
  erro status != 200 aparece na mensagem, truncado e com `apiKey` redigido; client sem
  headers não muda as requests.
- **handlers** (`internal/api/handlers/bot_custom_models_test.go`): descoberta com
  headers explícitos (enviados e validados); via `bot_id` no mesmo destino (usa os
  salvos); destino diferente sem headers explícitos (não envia salvos); 400 para
  headers inválidos.
- **cmd/server** (`cmd/server/custom_provider_test.go`): `buildCustomAIProvider`
  repassa `CustomHeaders` ao provider.
- **entity** (`internal/domain/entity/bot_test.go`): `custom_headers` round-trip no
  JSON do config.

## Verificação

- `go test ./...` nos pacotes afetados: `internal/domain/entity`,
  `internal/application/service`, `internal/adapters/ai/openai`,
  `internal/api/handlers`, `cmd/server`.
- `golangci-lint run` (config existente `.golangci.yml`).
- Teste manual opcional do cenário da issue: bot custom contra
  `https://opencode.ai/zen/go/v1` com `x-opencode-session` preenchido responde 200 no
  teste de bot.