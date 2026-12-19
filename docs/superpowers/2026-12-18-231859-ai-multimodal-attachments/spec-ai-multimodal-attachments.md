# Spec — Inferência de IA multimodal: múltiplos anexos na API de IA (Chat Completions e Responses)

Issue: https://github.com/LeonardoDiasRR/linktor/issues/17
Feature: `ai-multimodal-attachments` · Branch: `feat/ai-multimodal-attachments`

Origem: decomposição da issue #9 (sub-spec 3 — inferência de IA multimodal). O núcleo de múltiplos
anexos (sub-spec 1) foi entregue no PR #14. A consolidação de grupos de mídia inbound (sub-spec 2)
não é tratada aqui.

**Dependência:** feature `bot-custom-api-style` (issue #16), em andamento na branch
`feat/bot-custom-api-style`, que fornece:

- `BotConfig.custom_api_style` (`"chat_completions"` | `"responses"`) e
  `BotConfig.EffectiveCustomAPIStyle()`;
- `openai.Client.CreateResponse` (`POST {baseURL}/responses`) e `custombody.ResponsesResponse`;
- roteamento de `openai.Provider.Complete` para `/chat/completions` ou `/responses` conforme o
  estilo, e `buildCustomAIProvider` propagando o estilo do bot.

Esta spec consome esse contrato; onde a issue #16 ainda não estiver mergeada, o plano deve
ordenar/rebasear sua implementação depois dela. Base do restante do código: `main` (`c7801ed`).

## Contexto

A issue #17 pede que o Linktor encaminhe mensagens com múltiplos anexos de diferentes tipos
(imagens, vídeos, áudios e documentos) ao endpoint de inferência do modelo de IA e processe
respostas contendo múltiplos anexos. A interface de acesso à inferência multimodal deve suportar
os dois tipos de API: **Chat Completions** (`POST {baseURL}/chat/completions`) e **Responses**
(`POST {baseURL}/responses`).

Decisões de escopo do dono da issue:

- **Somente o provedor `custom`** (o bot com `Provider == "custom"`, que usa o adapter OpenAI com
  endpoint próprio). Os dois estilos são selecionados por `custom_api_style` (issue #16).
- Provedores não-custom (OpenAI nativo, Anthropic, Ollama, OpenRouter, OpenCode) não encaminham
  anexos nesta entrega: registram aviso estruturado e seguem com texto.
- Só a **mensagem atual** leva anexos; o histórico da conversa continua apenas texto.
- Anexos não suportados no estilo/API, inacessíveis ou acima do teto **degradam com aviso
  visível**, sem descarte silencioso.
- Rejeição HTTP 4xx do endpoint quando havia partes de anexo faz um **único retry texto-only**
  com aviso/notas.
- A resposta da IA extrai **toda parte multimídia** (imagem, áudio, vídeo, PDF/arquivo/URL) por
  MIME, nos dois estilos, e entrega os anexos pelo pipeline outbound multi-anexo existente;
  anexo incompatível com o canal é descartado individualmente com log e aviso visível ao contato.

## Estado atual do código (base: `main` = `c7801ed`, com issue #16 aplicada)

- **Contrato de IA** (`internal/application/service/ai_provider.go`):
  `Message{Role, Content string}` e `CompletionRequest{Messages, Model, MaxTokens, Temperature,
  SystemPrompt, Tools, ToolChoice, ConversationID}` são só texto. `CompletionResponse` tem
  `Content`, tokens, `FinishReason`, `ToolCalls`; não tem anexos.
- **Adapter OpenAI** (`internal/adapters/ai/openai/`):
  - `ChatCompletionRequest.Messages []ChatMessage` e `ChatMessage.Content string`; respostas
    desserializam `choices[].message.content` como string.
  - `Provider.Complete` monta `messages` texto-only e chama `CreateChatCompletion`; com a issue
    #16, `responses` chama `CreateResponse` com `ResponsesRequest.Input []ChatMessage`.
  - `custombody.ResponsesResponse` desserializa `output[]` apenas com `content[].text`
    (`ValidateResponses` exige `output_text`).
  - `Client.postCustomWithScan` devolve erro genérico `"API error (%d)"` sem tipo/status
    estruturado.
  - O adapter OpenAI é usado tanto pelo provedor `openai` nativo (`CustomEndpoint == false`)
    quanto pelo `custom` (`CustomEndpoint == true`), via `buildCustomAIProvider`
    (`cmd/server/main.go`).
- **Outros provedores** (`anthropic`, `ollama`, `openrouter`, `opencode`): `Complete` texto-only.
- **Geração de resposta** (`internal/application/usecase/generate_ai_response.go`):
  `GenerateAIResponseInput{MessageID, ConversationID, TenantID, ChannelID, Content, Bot}`;
  monta o prompt via `ConversationContextService.BuildMessagesForAI(ctx, conversationID,
  systemPrompt, input.Content, contextSize)` — só texto. Não consulta `MessageRepository`, não
  tem storage de mídia. `GenerateAIResponseOutput` tem `Response`, `Confidence`, `TokensUsed`,
  `LatencyMs`, `Model`, `ShouldEscalate`, `EscalateReason`, `QuickReplies`, `FlowID`,
  `FlowEnded`; sem anexos.
- **Disparo do bot** (`cmd/server/main.go`): `maybeTriggerBot` publica
  `nats.BotResponseRequest` com `Content: out.Message.Content` (os anexos existem em
  `out.Message.Attachments`, mas não são repassados). O callback de `SubscribeBotResponse`
  chama `generateAIResponseUC.Execute` e, se `result.Response != "" && !result.ShouldEscalate`,
  chama `sendMessageUC.Execute` com `ContentType: text` e `Content: result.Response` — sem
  anexos.
- **Persistência de anexos**: core entregue no PR #14 —
  `MessageAttachment` tem `ID, MessageID, Type, Filename, MimeType, SizeBytes, URL,
  ThumbnailURL, Metadata, Position, Delivery*`; `MessageRepository.FindAttachmentsByMessage`
  devolve em ordem `position, created_at, id`; `FindByID` também carrega anexos.
- **Mídia e storage**: `outbound.FetchMedia` (`internal/outbound/fetch.go`) baixa mídia
  limitada a 64 MiB (usado por senders mattermost/email/slack). `AttachmentHandler.Upload`
  grava no `storagelib.Client` (`Upload(ctx, key, data, contentType)`) em
  `attachments/<tenantID>/<uuid><ext>`.
- **Canal/capabilities**: `plugin.DeliveryCapabilitiesFor(channelType)` e
  `plugin.ValidateAttachment(caps, channelType, plugin.AttachmentInput{Type, MimeType,
  Filename, SizeBytes, URL, BodyBytes})` validam tipo/MIME/tamanho; `plugin.ChannelDisplayName`
  devolve o nome de exibição do canal. `SendMessageUseCase.Execute` já valida
  `input.Attachments` contra a capability e publica o outbound multi-anexo (entrega adaptativa
  do core).
- **Caminho legado**: `BotServiceImpl.processAIMessage` (`internal/application/service/bot.go`)
  chama `BuildMessagesForAI` e `provider.Complete` só com texto.

## Decisões

1. **Escopo**: somente bots `Provider == "custom"`, nos estilos `chat_completions` e `responses`
   da issue #16. Demais provedores: anexos não são encaminhados; log estruturado de aviso e
   inferência segue texto-only.
2. **Contrato canônico aditivo em `service`**: novo `MediaAttachment`; `Message.Attachments` e
   `CompletionResponse.Attachments`. Campos novos com `omitempty`; mensagens sem anexos
   produzem payloads byte a byte iguais aos atuais nos dois estilos.
3. **Tradução no adapter custom**: `openai.Provider` (somente quando `CustomEndpoint == true`)
   traduz `MediaAttachment` para partes de `content` (Chat Completions) ou itens de `input`
   (Responses), e extrai mídia das respostas dos dois estilos para
   `CompletionResponse.Attachments`.
4. **Conteúdo**: envia URL quando a API aceita URL; obtém por download + base64 apenas quando a
   API exige inline, usando helper de fetch compartilhado (extraído de `outbound.FetchMedia`).
   Tetos: 64 MiB por download/base64; 50 MiB para `audio_url` em Responses.
5. **Degradação visível (entrada)**: anexo com tipo/MIME não suportado no estilo, URL
   ausente/inválida, falha de download ou excesso de tamanho não é enviado; gera nota textual no
   prompt e log estruturado. Nunca descarta em silêncio.
6. **Retry texto-only**: se pelo menos uma parte de anexo foi enviada e o endpoint custom
   responde HTTP 4xx, o provider refaz uma única vez sem partes de anexo, com as notas de
   degradação e log estruturado. Se o retry também falhar, o erro segue o fallback/escalonamento
   existente do bot. Transporte/5xx não faz retry; 4xx sem anexos não faz retry.
7. **Extração de resposta**: nos dois estilos, extrai por MIME toda parte multimídia de campos de
   mídia conhecidos (imagem, áudio, vídeo, documento/arquivo/URL), em ordem, sem transformar
   citações/anotações em anexos. `ValidateResponses` aceita resposta válida só com mídia.
8. **Entrega de saída**: anexos gerados são persistidos no storage do Linktor e validados contra
   a capability do canal de destino. Incompatível (tipo/MIME/tamanho) é descartado
   individualmente, com log estruturado e nota visível acrescentada ao texto enviado ao contato.
   Anexos válidos seguem pelo pipeline outbound multi-anexo existente.
9. **Somente mensagem atual**: `GenerateAIResponseUseCase` carrega anexos apenas da mensagem que
   disparou a inferência; o histórico continua texto.
10. **Segurança**: erro HTTP do client custom leva apenas status tipado (sem corpo/credencial);
    URL externa devolvida pela IA é buscada com a política de egresso da IA (mesmo `AllowLocal`
    da feature custom) e teto 64 MiB; logs nunca incluem credenciais nem bytes binários.

## Escopo

### 1. Contrato canônico (`internal/application/service/ai_provider.go`)

```go
// MediaAttachment descreve um anexo de entrada ou saída da inferência.
// Data é usado apenas na saída (bytes inline do provedor); entrada usa URL.
type MediaAttachment struct {
    Type      string // image | video | audio | document
    MimeType  string
    Filename  string
    URL       string
    Data      []byte `json:"-"`
    SizeBytes int64
}

type Message struct {
    Role        string            `json:"role"`
    Content     string            `json:"content"`
    Attachments []MediaAttachment `json:"attachments,omitempty"`
}
```

- `CompletionResponse` ganha `Attachments []MediaAttachment \`json:"attachments,omitempty"\``.
- Sem anexos, `Message.Attachments` fica nil/vazio e o JSON não inclui o campo.
- O tipo canônico é derivado do MIME/`Type` do anexo: `image/*` → `image`, `audio/*` →
  `audio`, `video/*` → `video`, demais → `document`. Tipos já canônicos são preservados.
- O `Data` de saída não é serializado (`json:"-"`) e não entra no `promptData` da auditoria; o
  `promptData` de `saveAIResponse` registra apenas metadados/URLs dos anexos de entrada.

### 2. Adapter OpenAI — provedor custom

Aplicar somente quando o provider for custom (`customEndpoint == true`). Para o provedor
`openai` nativo, `Message.Attachments` não é mapeado (texto-only; o aviso de não encaminhamento
fica no use case).

#### 2.1 Tipos de request/response

- `ChatMessage.Content` passa a ser um tipo JSON que aceita **string** (marshaliza como string,
  preservando payloads atuais) ou **lista de content parts**; usado tanto no request quanto na
  leitura de `choices[].message.content`.
- `ResponsesRequest.Input` aceita mensagens com `content` string ou lista de input parts
  (`input_text`, `input_image`, `input_audio`, `input_file`). Mensagens sem anexos continuam
  serializando `content` como string.
- `custombody.ResponsesResponse` é estendido para ler, além de `output_text`:
  - `output[].type == "image_generation_call"` com `status`, `result` (base64);
  - partes de mídia em `output[].content[]` (campos `image_url`, `url`, `file_data`, `file_url`,
    `data`, `format`, `mime_type`, `filename`, conforme o tipo);
  - `ResponsesOutputItem` com campos opcionais para status/resultado de itens de mídia.
- `ChatCompletionResponse`/`ChatMessage` passam a ler `choices[0].message.audio`
  (`data` base64) e `choices[0].message.images` (array de `image_url`/URL, extensão comum de
  gateways OpenAI-compatible).

#### 2.2 Montagem da mensagem atual (entrada)

Partes enviadas quando a mensagem atual tem `Attachments`; se não tiver, payload atual
inalterado.

**Chat Completions** — `messages[user].content` vira array:

| Anexo | Parte | Conteúdo |
|---|---|---|
| texto | `{type:"text", text:"<conteúdo + notas>"}` | presente se houver texto ou notas |
| image | `{type:"image_url", image_url:{url:"<URL>"}}` | URL http(s) do anexo |
| audio | `{type:"input_audio", input_audio:{data:"<base64>", format:"wav"\|"mp3"}}` | download (`FetchMedia`), MIME `audio/wav`, `audio/x-wav`, `audio/mpeg`, `audio/mp3` |
| document | `{type:"file", file:{file_data:"data:application/pdf;base64,<...>", filename:"<nome>"}}` | somente `application/pdf`; download |
| video | não enviado | degrada com nota |

- Somente `wav` e `mp3` são aceitos em `input_audio` no Chat; outros MIMEs de áudio degradam.
- Somente PDF é aceito em `file` no Chat Completions; outros documentos degradam.

**Responses** — `input[].content` vira array:

| Anexo | Parte | Conteúdo |
|---|---|---|
| texto | `{type:"input_text", text:"<conteúdo + notas>"}` | presente se houver texto ou notas |
| image | `{type:"input_image", image_url:"<URL>"}` | URL http(s) do anexo |
| audio | `{type:"input_audio", audio_url:"data:<mime>;base64,<...>", format:{type:"<mime>"}}` | download; MIME `audio/wav`, `audio/mpeg`, `audio/mp4`, `audio/webm`, `audio/ogg`; data URL ≤ 50 MiB |
| document | `{type:"input_file", file_url:"<URL>", filename:"<nome>"}` | URL http(s) do anexo |
| video | não enviado (exige Files API/`input_video_reference`) | degrada com nota |

**Regras comuns:**

- Ordem: parte de texto primeiro (quando existir texto ou nota), depois as partes de anexo na
  ordem persistida (`position` / ordem recebida em `Message.Attachments`).
- Composição das notas: texto da mensagem e cada nota de degradação são unidos por `\n`
  (ignorando texto vazio). Sem texto e com todas as notas, a parte de texto contém apenas as
  notas. Exemplo de nota:
  `[anexo não suportado pela API: video/foto.mp4 (video/mp4)]`.
  Motivos usados na nota: MIME/tipo não suportado, URL ausente/inválida, falha ao obter o
  arquivo, tamanho acima do limite.
- Download: helper compartilhado com teto 64 MiB por arquivo; para `audio_url` em Responses,
  rejeita se o data URL ultrapassar 50 MiB. O tamanho declarado pode ser checado antes do
  download; o teto efetivo é reaplicado sobre os bytes baixados.
- Cada degradação emite log estruturado `ai_attachment_degraded` com `message_id` (quando
  disponível no contexto), `conversation_id`, `attachment_id`, `type`, `mime_type`, `reason`.
- Se todos os anexos forem degradados e não houver texto, a chamada ainda envia a mensagem com
  as notas como conteúdo (o modelo não recebe mensagem vazia).

#### 2.3 Retry texto-only

- O client custom expõe o status HTTP em erro tipado (`errors.As`), sem corpo nem credencial
  (mantendo a sanitização atual). `postCustom`/`postCustomWithScan` retornam esse erro para
  status ≠ 200.
- No `openai.Provider.Complete` (custom): se haviam partes de anexo no request e a chamada
  falhou com erro de status HTTP 4xx, refaz **uma vez** o request com o mesmo modelo/texto e sem
  partes de anexo, substituindo-as pelas notas de degradação.
- O retry emite log estruturado `ai_multimodal_retry_text_only` (status, quantidade de anexos,
  `message_id`/`conversation_id` quando disponíveis).
- Se o retry falhar, retorna erro para o fluxo atual de fallback/escalonamento do bot. Não há
  retry para erro de transporte, 5xx, nem 4xx quando não havia partes de anexo. Erro de validação
  de resposta em HTTP 200 (`ValidateResponses`) não dispara retry.

#### 2.4 Extração de resposta

Preserva a ordem de aparição; múltiplos anexos de tipos diferentes são suportados. Cada item
vira `MediaAttachment` com `Type`, `MimeType`, `Filename`, `URL` ou `Data`, `SizeBytes`.

**Chat Completions (`choices[0].message`):**

- `content` string: comportamento atual (texto).
- `content` array: partes `text` compõem `CompletionResponse.Content`; partes de mídia:
  - `image_url` → imagem (URL http(s) ou data URL);
  - `audio` / `input_audio` / `output_audio` → áudio (`data` base64 + formato/MIME);
  - `file` / `input_file` / `output_file` → documento (`file_data`, `file_url`/`url`,
    `filename`);
  - `video` / `video_url` / `output_video` → vídeo (`url`/`data` quando presentes);
  - parte genérica com `mime_type`/`url` → classificada pelo MIME.
- `message.audio` (`data` base64) → áudio.
- `message.images` (`image_url`/URL) → imagem.
- Parte de mídia sem dados bytes/URL decodificáveis é descartada com log
  `ai_output_attachment_skipped` (motivo).

**Responses (`output[]`):**

- Item `type == "message"`: `output_text` → texto; partes de mídia conhecidas
  (`output_image`, `image_url`, `input_image`, `input_file`, `output_file`, áudio/vídeo) →
  anexos pelo MIME.
- Item `type == "image_generation_call"`: apenas `status == "completed"` com `result` base64
  não vazio → imagem; MIME por magic bytes; filename `image-<n>.<ext>`.
- Itens/partes de mídia são lidos somente de campos de mídia conhecidos. Citações/anotações
  (`annotations[].url`, `file_citation`, `url_citation`, etc.) **não** viram anexos.
- Mídia malformada (base64 inválido/vazio, sem MIME detectável) é descartada com log
  `ai_output_attachment_skipped`. Se não sobrar texto nem mídia válida, a resposta é tratada
  como inválida (`ErrInvalidResponse`).

**Validação (`custombody.ValidateResponses`):** aceita resposta válida quando houver
`output_text` **ou** mídia válida extraível. Mantém: rejeição de `status == "failed"`/`error`
não nulo em HTTP 200; `output_text` com `text` ausente/`null` é inválido; resposta parcial
`incomplete` com saída válida é preservada; scan `custombody.ScanJSON` e verificação da
credencial no texto final continuam.

**MIME:** prioriza MIME explícito/data URL; confirma por magic bytes (`mimetype.Detect`) quando
há bytes. `Data` é preenchido com os bytes decodificados; `URL` é preenchido quando a mídia é
referenciada por URL. `SizeBytes = len(Data)` quando há bytes.

### 3. Helper compartilhado de mídia

- Extrair `FetchMedia` de `internal/outbound/fetch.go` para um pacote comum (ex.:
  `internal/media`), preservando contrato atual (`FetchMedia(ctx, mediaURL, fallbackName)
  ([]byte, string, error)`, teto 64 MiB, derivação de filename) e atualizar os chamadores
  (`outbound`, senders mattermost/email/slack).
- Adicionar ao helper, no mesmo pacote, uma variante com política de egresso
  (`egress.Policy{AllowLocal: ...}`) para download de URL externa devolvida pela IA; usada pelo
  use case na saída. O `AllowLocal` é o mesmo da feature de IA custom
  (`LINKTOR_AI_ALLOW_LOCAL_ENDPOINTS`).
- Teto de download/base64 continua 64 MiB; para `audio_url` do Responses o teto específico é
  50 MiB.

### 4. Orquestração no `GenerateAIResponseUseCase`

- Construtor ganha `messageRepo repository.MessageRepository` e
  `mediaStore storagelib.Client` (ambos opcionais/nil-safe; atualizar wiring e testes).
- `GenerateAIResponseInput` mantém os campos atuais.
- Execução:
  1. Resolve canal, conversa, bot e provider como hoje.
  2. Se `input.MessageID != ""` e `messageRepo != nil`: carrega os anexos da mensagem atual
     (`FindAttachmentsByMessage`, em ordem). Converte para `service.MediaAttachment` (type,
     mime, filename, URL, size). **Não** carrega anexos do histórico.
  3. Monta `messages` com `BuildMessagesForAI` como hoje. Se o bot é `custom` e há anexos,
     atribui `Attachments` à última mensagem do slice (a mensagem atual do usuário — última
     mensagem construída por `BuildMessagesForAI`); sem anexos, nada muda.
  4. Se o bot **não** é `custom` e há anexos: emite log estruturado
     `ai_attachment_not_forwarded_non_custom` (provider, message_id, conversation_id, quantidade)
     e segue sem anexos no prompt.
  5. Chama `provider.Complete`; o adapter custom faz o mapeamento/extração/retry descritos nas
     seções 2.2–2.4.
  6. Processa `completion.Attachments` (seção 4.1) e compõe o texto final
     (`output.Response = completion.Content + notas de anexos incompatíveis`).
  7. `GenerateAIResponseOutput` ganha `Attachments []*AttachmentInput \`json:"attachments,omitempty"\``;
     `usecase.AttachmentInput` ganha tags JSON (`type`, `url`, `filename`, `mime_type`,
     `size_bytes`, `thumbnail_url`). No `POST /ai/generate` a resposta JSON passa a expor esses
     anexos.
  8. `saveAIResponse` continua salvando `messages` no `promptData`; o campo
     `Attachments` (metadados/URLs, sem `Data`) fica registrado no JSONB quando presente.
  9. `publishResponseEvent` mantém o payload atual; a entrega dos anexos ao contato ocorre pela
     mensagem outbound persistida (item 5).

#### 4.1 Processamento dos anexos de saída

Para cada `MediaAttachment` retornado pelo provider, em ordem:

1. Resolver bytes: usar `Data` quando presente; se só houver `URL`, baixar com a variante de
   egresso da IA (teto 64 MiB). Falha de download/URL inválida → anexo descartado, log
   `ai_output_attachment_skipped` (motivo).
2. Validar tamanho/mídia: base64/bytes > 64 MiB → descarta com log; detectar/confirmar MIME por
   `mimetype.Detect` (se ausente); derivar tipo canônico (`image|video|audio|document`).
   Filename: o do provedor ou `<tipo>-<n>.<ext>`.
3. Persistir no storage de mídia do Linktor:
   `mediaStore.Upload(ctx, "attachments/ai/<tenantID>/<uuid><ext>", data, mimeType)` → URL
   pública. `mediaStore == nil` ou falha no upload → descarta com log
   `ai_output_attachment_skipped` (motivo) e nota ao contato.
4. Validar contra a capability do canal de destino:
   `caps := plugin.DeliveryCapabilitiesFor(string(channel.Type))` e
   `plugin.ValidateAttachment(caps, string(channel.Type), plugin.AttachmentInput{Type, MimeType,
   Filename, SizeBytes, URL})`. Incompatível → descarta **somente** esse anexo, emite log
   estruturado `ai_output_attachment_rejected` (anexo, canal, motivo/limite) e acumula nota
   visível ao contato. A checagem do limite total/corpo continua no `SendMessageUseCase`; a
   pré-validação usa os mesmos campos para evitar rejeição em bloco.
5. Nota ao contato por anexo rejeitado/descartado, acrescentada ao texto final da resposta:
   `[Anexo "<filename>" não enviado: <motivo> no canal <ChannelDisplayName>.]`.
   Se não houver texto do modelo, o texto final são as notas (a mensagem ainda é enviada como
   texto).
6. Anexos válidos compõem `GenerateAIResponseOutput.Attachments` e seguem no pipeline outbound
   multi-anexo existente (planejador adaptativo do core decide envio conjunto/agrupado/individual
   e aplica os limites do canal).

### 5. Wiring da entrega e HTTP

- `cmd/server/main.go`:
  - injetar `messageRepo` e `mediaStore` no `NewGenerateAIResponseUseCase`;
  - `buildCustomAIProvider` passa `CustomAPIStyle: bot.Config.EffectiveCustomAPIStyle()` ao
    provider OpenAI (conforme issue #16);
  - no callback de `SubscribeBotResponse`: permitir envio quando
    `result.Response != "" || len(result.Attachments) > 0` (hoje só testa `result.Response != ""`)
    e mapear `result.Attachments` para `sendMessageUC.Execute` (`SendMessageInput.Attachments`).
    `ContentType`: `entity.ContentTypeText` quando houver texto; se só houver anexos, o tipo do
    primeiro anexo válido. `Metadata` atual (`ai_model`, `ai_confidence`) preservado.
- `internal/api/handlers/ai.go`: `POST /ai/generate` usa o mesmo use case; o output passa a
  incluir `attachments` (formato do item 7 da seção 4). Nenhuma mudança no request.
- `BotServiceImpl.processAIMessage` (`internal/application/service/bot.go`, caminho legado):
  usar o mesmo helper de montagem de `CompletionRequest` com `message.Attachments` para o
  provider custom, mantendo texto-only para os demais.
- `SendMessageUseCase`, `plugin` e o planejador outbound não mudam (reutilizados como estão).

### 6. Observabilidade

Logs estruturados (`pkg/logger`) sem credenciais nem conteúdo binário:

- `ai_attachment_degraded` — anexo de entrada não enviado (tipo/MIME/URL/download/tamanho).
- `ai_multimodal_retry_text_only` — retry texto-only após 4xx com mídia.
- `ai_output_attachment_skipped` — mídia de resposta descartada (malformada, fetch, storage).
- `ai_output_attachment_rejected` — mídia de resposta incompatível com o canal.
- `ai_attachment_not_forwarded_non_custom` — anexos presentes em bot não-custom.

Campos comuns: `message_id`, `conversation_id`, `channel_type`, `attachment_id` (quando houver),
`type`, `mime_type`, `reason`.

### 7. Testes

- **Adapter `internal/adapters/ai/openai`** (`httptest` para endpoint custom, dois estilos):
  - Chat: sem anexos → payload atual idêntico; com anexos → partes na ordem (imagem URL; áudio
    base64 + `format` wav/mp3; PDF `file_data` + filename); áudio não wav/mp3, documento não-PDF
    e vídeo → nota + `ai_attachment_degraded`; composição texto+notas.
  - Responses: `input_text`/`input_image`/`input_audio`/`input_file` conforme matriz; vídeo e
    data URL > 50 MiB → nota; ordem; payload texto-only inalterado.
  - Retry: 400 no request multimodal + 200 no texto-only → exatamente 1 retry, sem partes de
    mídia e com notas; 5xx/transporte não retry; 4xx sem anexo não retry.
  - Extração Chat: `content` string e array, `image_url`, `file`, áudio, `message.audio`,
    `message.images`; ordem; MIME por sniff; item malformado descartado com log.
  - Extração Responses: `output_text` + partes de mídia; múltiplos `image_generation_call`
    (`completed` com `result`; `failed`/`in_progress` ignorados); citações não viram anexo;
    `ValidateResponses`: resposta só de mídia aceita; `failed`/`error`, `output_text` sem texto
    e vazamento de credencial continuam rejeitados.
  - Regressão: testes atuais de texto dos dois estilos verdes; `CustomEndpoint == false` não
    mapeia anexos.
- **Helper de mídia**: testes de `FetchMedia` migrados de `outbound` (teto 64 MiB, filename
  fallback) e da variante com política de egresso.
- **Use case (`generate_ai_response`)**: carrega só anexos da mensagem atual (não do histórico);
  anexa à última mensagem; provedor não-custom não recebe anexos e loga aviso; upload em storage
  fake; validação de canal com descarte individual + nota ao contato; mistura de válidos e
  inválidos; storage nil; falha de fetch; `Attachments` no output e em `POST /ai/generate`;
  `promptData` sem `Data`.
- **Wiring (`cmd/server`)**: callback de `SubscribeBotResponse` envia anexos ao
  `sendMessageUseCase` (incluindo caso só-anexos); `buildCustomAIProvider` recebe estilo efetivo;
  `BotServiceImpl.processAIMessage` usa o mesmo mapeamento.
- **Geral**: `go test ./...` verde nos pacotes afetados e `golangci-lint run` limpo.

## Fora de escopo

- Multimodal em provedores não-custom (OpenAI nativo, Anthropic, Ollama, OpenRouter, OpenCode).
- Consolidação inbound de grupos de mídia (sub-spec 2 da #9).
- Transcodificação, compressão, conversão de formato ou redimensionamento (ex.: converter
  ogg→wav/mp3, vídeo para formato suportado).
- Files API (`/files`, `file_id`) e `input_video_reference`/execução client para vídeo; apenas
  URL/data inline e formatos já aceitos pelos dois endpoints.
- Anexos de mensagens do histórico (só a mensagem atual).
- Habilitar `tools` de geração de mídia (ex.: `image_generation`) no request; a extração cobre
  mídia que já venha na resposta, inclusive `image_generation_call`.
- Mudanças em admin/UI ou `BotConfig` (o estilo já é da issue #16).
- Alterações no planejador/entrega adaptativa do outbound (o core já faz o agrupamento,
  separação e entrega por canal).

## Critérios de aceite

1. Mensagem custom com N anexos gera request multimodal ordenado no estilo escolhido
   (`chat_completions` ou `responses`), com URL/base64 conforme a matriz; sem anexos o payload é
   idêntico ao atual.
2. Tipo/MIME não suportado, URL inválida, falha de download ou excesso de tamanho nunca são
   descartados em silêncio: geram nota no prompt e log estruturado.
3. Rejeição HTTP 4xx do endpoint com mídia faz um único retry texto-only com notas/log; falha no
   retry segue o fallback/escalonamento existente.
4. Respostas dos dois estilos com partes multimídia (inclusive `image_generation_call`,
   `message.audio`, `message.images`) são extraídas por MIME e em ordem; `ValidateResponses`
   aceita resposta válida só de mídia; citações não viram anexos.
5. Anexos gerados são persistidos no storage do Linktor e validados contra a capability do
   canal; incompatíveis são descartados individualmente com log e nota visível ao contato;
   válidos seguem pelo pipeline outbound multi-anexo existente.
6. Somente bots `custom` encaminham mídia; demais provedores logam aviso e seguem texto-only.
7. Nenhuma credencial em logs/erros; URL externa de saída passa pela política de egresso da IA;
   tetos de download/base64 respeitados.
8. Testes acima verdes; `go test ./...` e `golangci-lint run` limpos.

## Riscos e notas

- **Dependência da issue #16**: `custom_api_style`, `CreateResponse` e o roteamento de
  `Provider.Complete` vêm de `feat/bot-custom-api-style`. O plano deve posicionar esta
  implementação depois do merge da #16 (ou rebase sobre ela), sem duplicar esses mecanismos.
- **Capacidade do modelo é desconhecida no endpoint custom**: um tipo pode ser válido no
  contrato da API mas o modelo rejeitar em runtime; o retry texto-only (4xx) cobre esse caso com
  aviso, respeitando o botão de fallback existente.
- **Custo/tamanho de payloads**: anexos inline (áudio/PDF no Chat) ampliam o JSON em ~33%;
  tetos de 64 MiB (e 50 MiB para `audio_url`) limitam o pior caso. Imagens e arquivos no
  Responses seguem por URL.
- **Retry em 4xx genérico**: um 4xx que não seja causado por mídia (ex.: modelo inválido,
  credencial) também sofrerá um retry texto-only antes de falhar; é custo de uma chamada extra
  para manter a degradação visível sem classificar mensagens do provedor.
- **Anexos de saída via URL**: a URL é externa e passível de SSRF; a política de egresso da IA
  bloqueia destinos locais/privados por padrão (`LINKTOR_AI_ALLOW_LOCAL_ENDPOINTS`).
- **Formato de resposta de gateways custom**: `message.images`/content parts de mídia são
  extensões comuns a endpoints OpenAI-compatible; a extração é best-effort e descarta com log o
  que não reconhecer, sem quebrar o texto.
