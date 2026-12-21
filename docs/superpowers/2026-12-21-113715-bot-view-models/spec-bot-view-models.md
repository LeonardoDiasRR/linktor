# Spec — Campos de IA unificados, [Ver modelos] e validação do token nos formulários de bot

**Origem:** protótipo aprovado da UI admin (modal de criação de bot e página de edição de bot).
**Branch sugerido:** `feat/bot-view-models` (a partir de `main`).

## Contexto

- `web/admin/src/app/(dashboard)/bots/page.tsx` define o `CreateBotDialog` (modal de criação).
- `web/admin/src/app/(dashboard)/bots/[id]/page.tsx` define a página de edição do bot, aba Geral.
- Hoje as duas telas duplicam o bloco de campos de IA (provedor, padrão da API/URL base do custom, token do provedor, modelo) e a lógica de descoberta/validação de modelos:
  - um `useEffect` de auto-load silencioso lista modelos ao abrir a tela e ao trocar o provedor (em `bots/[id]/page.tsx` o custom carregado usa `POST /ai/custom-models`; ao converter para custom não roda auto-load);
  - um botão **[Validar]** (`handleValidate`) envia o token digitado e lista modelos, com toast `tokenAccepted`/`tokenRejected`.
- `ProviderTokenField` (`web/admin/src/components/provider-token-field.tsx`) é compartilhado por criação, edição e `AIProvidersSettings` (`web/admin/src/components/ai-providers-settings.tsx`). Ele renderiza o input + botão `[Validar]` e uma badge `opcional` ao lado do label.
- `POST /api/v1/ai/providers/:provider/validate` (`AIHandler.ValidateProviderModels`, `internal/api/handlers/ai.go`) já devolve `{ provider, models }`:
  - precedência de credencial: `api_key` digitado > override salvo do bot (mesmo provedor, via `bot_id`) > credencial global da UI > env;
  - para `custom`: normaliza `base_url` e aplica a política de egress; a credencial pode ser `api_key`, `tokenless: true`, ou o token salvo do bot quando `bot_id` é informado e a URL normalizada é o mesmo destino; faz também o probe do `api_style` (Chat Completions ou Responses) e devolve `models`.
- No `custom`, `CreateBotRequest` não possui `tokenless`: `custom_api_key` vazio cria um endpoint sem autenticação. `UpdateBotRequest` aceita `tokenless: true` (remove o token salvo e configura endpoint sem autenticação), `custom_api_key` (substitui) ou vazio/`__redacted__` (preserva o token salvo apenas na mesma URL normalizada). `custom_api_key_revision`, `original_custom_base_url` e `original_custom_api_style` fazem o controle de concorrência do probe.
- O backend não muda nesta spec.

## Objetivo

Unificar o bloco de campos de IA dos formulários de criação e edição de bot em componentes compartilhados, com os mesmos campos e o mesmo comportamento nas duas telas. Remover o botão [Validar] e o seletor "Endpoint sem autenticação" (aprovado no protótipo); a validação do token (quando houver) e a listagem de modelos passam a ocorrer exclusivamente no clique em **[Ver modelos]**, com erros exibidos de forma clara em toast.

## Requisitos

### R1 — Componentes compartilhados e paridade total entre criação e edição

- Extrair um componente de campos (ex.: `web/admin/src/components/bot-model-fields.tsx`) e um hook/controlador de descoberta (ex.: `web/admin/src/hooks/use-bot-model-discovery.ts`) usados tanto pelo `CreateBotDialog` quanto pela página de edição.
- As duas telas NÃO podem duplicar: markup e estilos dos campos, labels/hints, montagem do request de validação, guarda contra respostas obsoletas, estado de loading, tratamento de sucesso e toast de erro.
- Campos, ordem, rótulos, hints, layout e comportamento são idênticos nas duas telas:
  1. **Provedor de IA** (select com os provedores do registry `GET /ai/providers`).
  2. **Padrão da API** (somente `custom`): seletor segmentado com `Chat Completions` e `Responses` (default `responses` em custom novo/sem estilo salvo) + texto de ajuda da opção selecionada.
  3. **URL base** (somente `custom`), placeholder `https://api.exemplo.com/v1`.
  4. **Token do provedor** (R2).
  5. **Modelo** (combobox pesquisável) com o botão **[Ver modelos]** à direita, na mesma linha (R3).
- As únicas diferenças permitidas entre as telas são de contexto de persistência, nunca de campos ou comportamento:
  - na edição há um bot persistido: o request de validação leva `bot_id` quando aplicável e o save usa revisão/snapshots (R2, R3);
  - na edição o campo de token pode exibir o status da credencial (`botTokenSaved`/`useGlobalCredential`) e a ação **"Limpar token do bot"** quando houver token salvo aplicável; na criação esses dados não existem.
- Troca de provedor nas duas telas: limpa token digitado, modelos e seleção pendente, cancela flags de clear/sem-auth e invalida respostas em voo; ao entrar em `custom`, define o estilo padrão (R1, item 2). Entrar/sair de custom invalida o probe da edição (comportamento atual).
- `ProviderTokenField`:
  - a ação de validação passa a ser opcional: `onValidate`/`validating` (e props correlatas de validação) só renderizam o botão [Validar] quando fornecidos. A tela `AIProvidersSettings` continua passando a validação e mantém o botão [Validar] exatamente como hoje; criação e edição de bot não passam ação de validação.
  - O label passa a ser uma única string, sem a badge `opcional`:
    - `credential_policy === 'optional'` (ex.: Ollama, Custom) → **"Token do provedor (opcional)"** (nova chave i18n);
    - credenciais obrigatórias (ex.: OpenAI, Anthropic) → **"Token do provedor"** (chave atual).
  - Props `optional`/`optionalLabel` deixam de existir se ficarem sem uso; remover código/tradução órfãos.

### R2 — Token do provedor e remoção de "Endpoint sem autenticação"

- O seletor/switch **"Endpoint sem autenticação"** e seu label/estado de UI são removidos da página de edição (o modal de criação nunca o exibiu). O botão existente **"Limpar token do bot"** permanece quando há token salvo aplicável.
- Semântica do token vazio no provedor `custom`, idêntica nas duas telas:
  - **Criação:** token vazio ⇒ endpoint sem autenticação (payload atual, sem `custom_api_key` preenchido).
  - **Edição, URL normalizada atual igual à URL salva e token vazio (sem clicar em "Limpar token do bot"):** mantém o token salvo. A validação usa `bot_id` (backend resolve o token salvo/global/env); o save ecoa `custom_api_key_revision` (modo preservar atual).
  - **Edição, URL normalizada atual diferente da URL salva e token vazio:** o novo endpoint passa a ser sem autenticação ⇒ validação e save enviam `tokenless: true` (o token antigo, vinculado ao destino anterior, é descartado).
  - **"Limpar token do bot" (custom):** liga o modo sem autenticação para a URL atual ⇒ validação e save enviam `tokenless: true`.
  - **Token digitado sempre vence:** envia `api_key` (e cancela o modo sem autenticação/clear).
- Outros provedores (não-custom):
  - criação sem token usa a credencial global/env (bloqueio de salvar quando `credential_policy === 'required'` e não há credencial configurada nem token digitado, como hoje);
  - edição com token vazio mantém override salvo/global (`bot_id` na validação e revisão no save como hoje);
  - "Limpar token do bot" continua enviando `clear_provider_api_key: true` no save.

### R3 — [Ver modelos]: única ação de validação e listagem

- Remover das duas telas de bot o botão [Validar], os handlers associados e o `useEffect` de auto-load silencioso. A lista de modelos começa vazia até o clique em [Ver modelos].
- **[Ver modelos]** fica à direita do campo Modelo, na mesma linha, nas duas telas; estilo outline; enquanto a requisição está em andamento o botão fica em loading/desabilitado e um segundo clique não dispara outra requisição.
- Request no clique: `POST /ai/providers/{provider}/validate` via `api.post` existente.
  - `api_key`: token digitado (trim) somente quando não vazio;
  - provedores não-custom sem token digitado: sem `api_key` (usa credencial global/env; na edição envia `bot_id`);
  - `custom`: sempre `base_url` (input atual com trim; o backend normaliza) e `api_style` atual; `api_key` se token digitado; na edição `bot_id`; `tokenless: true` conforme R2.
- Sucesso (`data.models`):
  - popula a lista de modelos;
  - criação: mantém o modelo selecionado somente se ele ainda constar na lista; senão limpa a seleção;
  - edição: derruba apenas o modelo escolhido pelo usuário que saiu da lista; o modelo salvo do bot continua válido e ofertado no combobox (`modelOptions` atual preservado);
  - edição `custom`: marca o probe do conjunto atual de entradas como validado e captura os snapshots usados no save (comportamento atual de `pendingStyleValidation`, `validatedProbeKey` e `probeSnapshots`);
  - **sem toast de sucesso** (a lista no combobox é o retorno).
- Alterações em token, provedor, URL base ou estilo limpam a lista de modelos e a seleção pendente (comportamento atual de `clearDiscovery`). Qualquer mudança incrementa a geração da requisição, descartando respostas em voo; apenas a resposta mais recente atualiza estado/loading.
- Bloqueios de salvar existentes preservados: `custom` com estilo/URL/token/modo sem-auth diferindo do probe validado não salva até um [Ver modelos] bem-sucedido; bot `custom` aberto sem alterações de probe continua salvável sem precisar listar modelos.

### R4 — Erros em toast

- Qualquer falha no clique em [Ver modelos] (400/401/403/404/409/502/500, erro de rede ou timeout): limpa a lista de modelos e a seleção pendente, encerra o loading e exibe um toast de erro (`variant: 'error'`) com:
  - título traduzido **"Não foi possível listar os modelos"**;
  - descrição = mensagem pública do backend (`ApiError.message`, que extrai `error.message` do envelope) quando presente e não vazia;
  - fallback traduzido quando não houver mensagem (ex.: **"Verifique o token e o endpoint e tente novamente."**).
- Respostas obsoletas (geração antiga) nunca exibem toast nem alteram estado/loading.
- Todos os textos em `pt-BR.json`, `en.json` e `es.json`; nenhuma string hardcoded.
- Novas chaves em `bots` (pt-BR / en / es):
  - `providerTokenOptionalLabel`: "Token do provedor (opcional)" / "Provider token (optional)" / "Token del proveedor (opcional)";
  - `viewModels`: "Ver modelos" / "View models" / "Ver modelos";
  - `modelsFetchFailed`: "Não foi possível listar os modelos" / "Could not list models" / "No se pudieron listar los modelos";
  - `modelsFetchErrorHint`: "Verifique o token e o endpoint e tente novamente." / "Check the token and the endpoint and try again." / "Verifique el token y el endpoint e inténtelo de nuevo.".
- `providerTokenOptional` é removida se ficar sem uso; `validate`, `validating`, `tokenAccepted` e `tokenRejected` continuam necessárias para `ProviderTokenField`/`AIProvidersSettings`. As telas de bot deixam de usar `tokenAccepted`/`tokenRejected`.

## Erros e mensagens

| Situação | Comportamento |
|---|---|
| Falha no [Ver modelos] | Toast de erro com título traduzido + `ApiError.message` ou fallback; modelos/seleção limpos |
| Falha no [Ver modelos] obsoleta | Ignorada (sem toast, sem mudança de estado) |
| Custom sem token em URL nova / após limpar token | Válido como endpoint sem autenticação (`tokenless: true` em validação e save) |
| Custom alterado sem [Ver modelos] bem-sucedido | Salvar bloqueado pelo gating de probe existente |
| Erros de salvar/criar bot | Sem mudança (payload existente, com derivação de `tokenless` da R2) |

## Testes

- Atualizar `web/admin/e2e/bots-custom.spec.ts`: substituir `validateButton`/`Validate` pelo botão de modelos (`View models` no locale de teste); remover expectativas de auto-load (lista vazia até o clique); validar payloads do custom (URL nova + token vazio → `tokenless: true`; URL igual + token vazio → `bot_id` sem token; token digitado → `api_key`; "Limpar token do bot" → `tokenless`); ausência do switch "Endpoint sem autenticação"; toast de erro visível com título e mensagem do backend (e fallback quando sem mensagem); respostas obsoletas ignoradas.
- Cobrir o modal de criação (`e2e/bots-custom.spec.ts` ou `e2e/bots.spec.ts`), garantindo paridade: label "Provider token (optional)" para provedor opcional e "Provider token" para obrigatório, [Ver models] à direita do Modelo na mesma linha, listagem só após clique, token vazio no custom cria endpoint sem auth, toast de erro no clique que falha.
- Confirmar que `e2e/settings.spec.ts` continua passando com o [Validar] da tela de configurações de provedores inalterado.
- `npm run build` em `web/admin` (TypeScript compila sem erros).

## Fora de escopo

- Mudanças no backend (Go), contratos HTTP, migrations ou docs Swagger.
- Alterar a validação da tela de configurações de provedores de IA (`AIProvidersSettings`).
- Redesenhar os demais campos dos formulários de bot (nome, tipo, temperatura, tokens máximos, prompts, canais, conhecimento, escalação) ou a persistência além da derivação de `tokenless` descrita.
