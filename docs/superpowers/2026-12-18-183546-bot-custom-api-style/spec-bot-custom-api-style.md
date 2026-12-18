# Spec — Padrão da API (Chat Completions | Responses) para o provedor custom

Feature: `bot-custom-api-style` · Branch: `feat/bot-custom-api-style`
Issue: #16 — https://github.com/LeonardoDiasRR/linktor/issues/16
Protótipo aprovado: `proto-bot-custom-api-style.html` (nesta pasta)

## Contexto

- O provedor `custom` é um endpoint OpenAI-compatible por bot (`custom_base_url` +
  `custom_api_key` em `BotConfig`). Hoje o backend sempre chama
  `POST {baseURL}/chat/completions` (`internal/adapters/ai/openai/client.go`).
- A validação de custom (`POST /ai/providers/custom/validate`) lista modelos via
  `GET {baseURL}/models` (`fetchCustomModels`, `internal/api/handlers/bot.go`).
- A UI de criação (`web/admin/src/app/(dashboard)/bots/page.tsx`) e de edição
  (`bots/[id]/page.tsx`) exibem, para custom: URL do endpoint, token + [Validar] e
  (edição) tokenless.

## Requisitos (aprovados pelo usuário)

- **R1** — Campo **“Padrão da API”** nas duas telas, exibido somente quando o provedor
  é `custom`, **logo abaixo do campo Provedor** (acima da URL do endpoint), com as duas
  opções **na mesma linha**: `Chat Completions` e `Responses`. Sem selo “novo”.
- **R2** — Bot novo (criação): padrão pré-selecionado = **Responses**.
- **R3** — Bot existente sem padrão salvo: permanece **Chat Completions**
  (compatibilidade com o comportamento atual).
- **R4** — A escolha fica salva na config do bot e determina o endpoint de inferência:
  `chat_completions` → `POST {baseURL}/chat/completions` (caminho atual);
  `responses` → `POST {baseURL}/responses` (OpenAI Responses API).
- **R5** — O botão **[Validar]** valida de acordo com o padrão escolhido.
- **R6** — Escopo: somente o provedor `custom`. Nenhum outro provedor muda.

## Contrato de dados

- `BotConfig.custom_api_style` (string): `"chat_completions"` | `"responses"`.
  Ausente ou vazio = `chat_completions` (legado, R3). Serialização `omitempty`
  como os campos custom vizinhos em `internal/domain/entity/bot.go`.
- Requests `CreateBotRequest`, `UpdateBotRequest`/`UpdateBotConfigRequest`
  (`internal/api/handlers/bot.go`) ganham `custom_api_style` (string, somente
  custom). Valor fora do conjunto → 400, seguindo as validações custom existentes
  (`validateCustomBotConfig`).
- `ValidateProviderModelsRequest` (`internal/api/handlers/ai.go`) ganha `api_style`
  (somente custom; ausente → padrão salvo do bot, ou `chat_completions` se não houver).
- Tipos admin (`web/admin/src/types/index.ts`): `BotConfig.custom_api_style`,
  `CreateBotInput.custom_api_style`, `UpdateBotConfigInput.custom_api_style`.

## Comportamento

### Inferência (runtime)

- `chat_completions`: caminho atual, inalterado.
- `responses`: novo método no client do adapter OpenAI que chama
  `POST {baseURL}/responses` com corpo `{"model", "input": [...], "max_output_tokens"}`
  e lê o texto de `output[].content[].type == "output_text"` (fallback: campo
  `output_text`), mapeando para o mesmo `CompletionResponse` interno.
- Ambas as chamadas passam pelo egress policy existente (`egress.BuildEndpoint` +
  `egress.NewHTTPClient`), como hoje.

### Validação ([Validar])

1. `GET {baseURL}/models` — inalterado; continua sendo a fonte da lista de modelos.
2. Sonda mínima no endpoint do padrão escolhido, usando o primeiro modelo da lista:
   `chat_completions` → `POST {baseURL}/chat/completions` com `max_tokens: 1` e
   mensagem `ping`; `responses` → `POST {baseURL}/responses` com `max_output_tokens: 1`
   e input equivalente.
   Falha da sonda ou resposta de erro → 502 no estilo de erro atual da validação.

### UI (criação e edição)

- Trocar o provedor esconde/mostra o campo junto com o bloco custom; trocar para
  `custom` na criação reseta o padrão para `responses` (R2); na edição carrega o
  padrão salvo (ausente → `chat_completions`, R3).
- Trocar o padrão limpa a lista de modelos (mesma reação de URL/token) e exige
  nova validação.
- [Validar] envia `api_style` quando o provedor é custom.
- Layout/reações conforme o protótipo aprovado.

## Tratamento de erros

- `custom_api_style` inválido em criação/edição/validação → 400.
- Endpoint custom sem suporte ao padrão escolhido na inferência → erro propagado
  pelos caminhos de erro atuais (o adapter não tenta o outro endpoint).
- Token redigido/indisponível e regras tokenless permanecem exatamente como hoje.

## Testes

- Go: serialização do `BotConfig` (`custom_api_style` omitempty + default legado);
  validação 400 nos handlers; adapter OpenAI com `httptest`: corpo da requisição
  `responses`, parse da resposta (incl. fallback `output_text`), sonda da validação
  por padrão; default legado ao carregar bot sem o campo.
- Admin: extensão de `web/admin/e2e/bots-custom.spec.ts` — campo visível só para
  custom, default `responses` na criação, `chat_completions` em bot legado na edição,
  troca de padrão limpa modelos, [Validar] envia `api_style`.

## Fora de escopo

- Outros provedores OpenAI-compatible (openrouter, opencode-go, opencode-zen).
- Migração de bots existentes (o default legado resolve).
- Qualquer mudança em prompts, fluxo, canais ou escalonamento.
