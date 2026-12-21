# Plano de Implementação — Campos de IA unificados, [Ver modelos] e validação do token nos formulários de bot

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Unificar os campos de IA do modal de criação e da página de edição de bot em componentes compartilhados (`BotModelFields` + `useBotModelDiscovery`), substituindo o botão [Validar] e o auto-load silencioso por um único botão **[Ver modelos]** (com toast de erro e descarte de respostas obsoletas) e removendo o switch "Endpoint sem autenticação", com a derivação de `tokenless` da R2.

**Architecture:** Tudo em `web/admin/**`. Um hook (`src/hooks/use-bot-model-discovery.ts`) centraliza a montagem do body de `POST /ai/providers/{provider}/validate`, a guarda de geração contra respostas obsoletas, o estado de loading e o toast de erro (título `modelsFetchFailed`, descrição = `error.message` do envelope ou fallback `modelsFetchErrorHint`). Um componente (`src/components/bot-model-fields.tsx`) renderiza os cinco campos (provedor, padrão da API, URL base, token, modelo + [Ver modelos] na mesma linha) e calcula o label do token por `credential_policy`. `ProviderTokenField` passa a renderizar [Validar] só quando `onValidate` é fornecido (mantendo `AIProvidersSettings` intacto) e sem badge `opcional`. As duas telas só mantêm o contexto de persistência: na edição, `bot_id` na validação, snapshots/revisão no save e gating de probe; no custom, `tokenless` passa a ser estado derivado (URL alterada ou "Limpar token do bot"). O backend Go não muda.

**Tech Stack:** Next.js 16.3.0 (App Router), React 19, TypeScript 5.7, next-intl 4, TanStack Query 5, Radix/shadcn (`src/components/ui/*`), Tailwind; Playwright 1.58 (e2e); Node 24 / npm 11.

## Global Constraints

- **Escopo:** apenas `web/admin/**`; nenhum arquivo do backend Go, specs, docs ou migrações. Arquivos tocados: `src/hooks/use-bot-model-discovery.ts` (novo), `src/components/bot-model-fields.tsx` (novo), `src/components/provider-token-field.tsx`, `src/app/(dashboard)/bots/page.tsx`, `src/app/(dashboard)/bots/[id]/page.tsx`, `src/i18n/locales/{pt-BR,en,es}.json`, `e2e/bots-custom.spec.ts` e `e2e/ai-providers-settings.spec.ts` (novo). `e2e/settings.spec.ts` NÃO é editado.
- **Ambiente:** Node 24 / npm 11. Se `web/admin/node_modules` não existir, em `web/admin` rodar `npm ci --no-audit --no-fund` (o `package-lock.json` está versionado; `node_modules` é gitignored). Se os navegadores do Playwright não estiverem instalados, rodar `npx playwright install chromium`. Nenhum arquivo versionado é criado por esses comandos.
- **Sem dependências novas:** usar somente `web/admin/package.json` e os componentes `src/components/ui/*` existentes.
- **i18n obrigatório:** todo texto novo/alterado existe em `src/i18n/locales/pt-BR.json`, `en.json` e `es.json`; nenhuma string hardcoded na UI. Os e2e fixam `locale=en` via `setupAuth`, então os seletores dos testes usam os valores de `en.json`.
- **Contratos preservados:** request de validação `POST /ai/providers/{provider}/validate` com body `{ api_key?, bot_id?, base_url?, api_style?, tokenless? }` (precedência `api_key` > override do bot via `bot_id` > credencial global > env; `api_key` e `tokenless` mutuamente exclusivos; `bot_id` em custom é sempre aceito). Save da edição continua com `PUT /bots/:id` (provider/model/custom_base_url/custom_api_style/token/revisão/snapshots) e `PUT /bots/:id/config` (demais campos). Criação continua com `POST /bots` e `custom_api_key` vazio = endpoint sem autenticação.
- **TDD:** a Task 1 atualiza `e2e/bots-custom.spec.ts` e registra o baseline vermelho contra a implementação original; NENHUMA outra task (inclusive locales, `ProviderTokenField` e a nova spec de Settings) pode rodar antes dela — Tasks 2, 3, 4 e 6 dependem da Task 1 (direta ou transitivamente), e as Tasks 9 e 10 (telas) dependem dela e só ficam verdes quando a respectiva tela é atualizada. O gate de saída exige `npx tsc --noEmit`, `npm run build`, `e2e/settings.spec.ts` inalterado e passando, `e2e/ai-providers-settings.spec.ts` verde (comprova [Validate] da configuração de provedores), e a suíte Playwright completa verde.
- **Verificação de tipos por task:** rode a partir da raiz do repositório, em PowerShell, a função abaixo (precisa de `web/admin/node_modules`). Ela tolera diagnósticos em OUTROS arquivos (tasks intermediárias quebram temporariamente os callers antigos) e falha se o arquivo da task tiver diagnóstico ou se o `tsc` não executar.

```powershell
function Test-TaskTypes([string]$file) {
@'
const {spawnSync}=require("node:child_process");
const file=process.argv[2];
const r=spawnSync(process.execPath,["node_modules/typescript/bin/tsc","--noEmit","--incremental","false","--pretty","false"],{cwd:"web/admin",encoding:"utf8"});
const out=(r.stdout||"").trim();
const diag=out.split(/\r?\n/).filter(l=>l.trim()&&!/^\s/.test(l));
const safe=diag.length>0&&diag.every(l=>{
  const m=/^(.+)\(\d+,\d+\): error TS\d+:/.exec(l);
  return m&&m[1].replace(/\\/g,"/")!==file;
});
if(r.error||r.signal||r.stderr||!(r.status===0&&!out||[1,2].includes(r.status)&&safe)){
  console.error(r.error||r.signal||r.stderr||out||"tsc failed without diagnostics");
  process.exit(1);
}
console.log("TSC "+file+" OK");
'@ | node - $file
}
```

- **Build:** `npm run build` exige `NEXT_PUBLIC_API_URL` e `NEXT_PUBLIC_WS_URL` (ver `web/admin/next.config.ts:assertBuildTimeEnv`). Em PowerShell, a partir da raiz: `$env:NEXT_PUBLIC_API_URL='http://localhost:8081/api/v1'; $env:NEXT_PUBLIC_WS_URL='ws://localhost:8081/api/v1/ws'` antes de `cd web/admin; npm run build`.
- **Playwright:** em `web/admin`, `npx playwright test <arquivo> -g "<regex>"`. O `webServer` sobe `npm run dev` na porta 3000.
- **Commits (controller only):** o implementador deixa as mudanças sem commit; o agente principal commita somente o arquivo de `Files:` de cada task aprovada. Antes de cada `git commit`, o agente principal roda `code-review-graph update` no root — isso NÃO é passo do implementador e não aparece nas tasks de código.
- **Idioma:** plano e relatórios em pt-BR; código, comentários e chaves i18n seguem o estilo do repositório.

## Contexto

- `web/admin/src/app/(dashboard)/bots/page.tsx` define o `CreateBotDialog` (modal de criação).
- `web/admin/src/app/(dashboard)/bots/[id]/page.tsx` define a página de edição do bot, aba Geral.
- Hoje as duas telas duplicam o bloco de campos de IA (provedor, padrão da API/URL base do custom, token do provedor, modelo) e a lógica de descoberta/validação:
  - `useEffect` de auto-load silencioso lista modelos ao abrir a tela e ao trocar o provedor (na edição o custom carregado usa `POST /ai/custom-models`; ao converter para custom não roda auto-load);
  - botão **[Validar]** (`handleValidate`) envia o token digitado e lista modelos, com toast `tokenAccepted`/`tokenRejected`.
- `ProviderTokenField` (`src/components/provider-token-field.tsx`) é compartilhado por criação, edição e `AIProvidersSettings` (`src/components/ai-providers-settings.tsx`) e renderiza input + botão [Validar] + badge `opcional`.
- `POST /api/v1/ai/providers/:provider/validate` (`internal/api/handlers/ai.go`, `ValidateProviderModels` + `resolveCustomValidation` em `internal/api/handlers/bot.go`) já devolve `{ provider, models }` e implementa a precedência de credencial e a política de `tokenless`/`bot_id` do custom.
- `CreateBotRequest` não possui `tokenless`: `custom_api_key` vazio cria endpoint sem autenticação. `UpdateBotRequest` aceita `tokenless: true`, `custom_api_key` ou vazio/`__redacted__` (preserva o token salvo só na mesma URL normalizada). `custom_api_key_revision`, `original_custom_base_url` e `original_custom_api_style` fazem o controle de concorrência do probe.
- O backend não muda nesta spec.

## Objetivo

Unificar o bloco de campos de IA dos formulários de criação e edição de bot em componentes compartilhados, com os mesmos campos e o mesmo comportamento nas duas telas. Remover o botão [Validar] e o switch "Endpoint sem autenticação"; a validação do token (quando houver) e a listagem de modelos passam a ocorrer exclusivamente no clique em **[Ver modelos]**, com erros exibidos em toast e sem toast de sucesso.

## Decisões

1. **Separação UI x controlador:** `BotModelFields` é somente apresentação/handlers dos campos (recebe `providers`, valores, callbacks de mudança, `models`, `onViewModels`); `useBotModelDiscovery` concentra request (`POST /ai/providers/{provider}/validate`), body compartilhado, guarda de geração contra respostas obsoletas, loading, bloqueio de duplo clique e toast de erro. As telas só mantêm o contexto de persistência e o tratamento de seleção/probe via callbacks (`onSuccess`, `onError`, `onClear`). O hook captura `onSuccess`/`onError` no momento do clique (antes do `await`), preservando a semântica atual de snapshots quando um refetch chega durante a requisição.
2. **Label e placeholder do token:** `BotModelFields` calcula o label único a partir de `credential_policy` (`optional` → `bots.providerTokenOptionalLabel`; senão `bots.providerToken`) e usa o placeholder único `settings.aiProviders.tokenPlaceholderSet` ("type to set/update") nas duas telas, eliminando a diferença de placeholder entre criação e edição. Ficam órfãs e são removidas das três locales: `bots.providerTokenOptional`, `bots.detail.customBaseUrl`, `bots.detail.customApiKeyKeepPlaceholder`, `bots.detail.customTokenless`, `bots.detail.aiProvider` e `bots.detail.model` (todos só usados no bloco extraído ou no switch removido). `bots.validate`, `bots.validating`, `bots.tokenAccepted`, `bots.tokenRejected` permanecem (usados por `ProviderTokenField`/`AIProvidersSettings`).
3. **`tokenless` derivado na edição (R2):** removido o estado `customTokenless` do switch; entra `clearCustomToken` (flag do botão "Limpar token do bot") e:
   `customTokenless = activeProvider === 'custom' && !customToken && (clearCustomToken || customDestinationChanged)`, onde `customDestinationChanged` compara as chaves de URL normalizada (com fallback para o raw trim, exatamente como o `currentProbeKey`/`savedProbeKey` atuais). Token digitado contém `customToken` não vazio e zera o modo sem auth; a limpeza pendente (`clearCustomToken`/`clearProviderToken`) só é cancelada quando o texto digitado é uma credencial efetiva — espaços em branco (trim vazio) e o marcador `__redacted__` no custom NÃO cancelam a limpeza, preservando o modo sem auth/clear. "Limpar token do bot" no custom só aparece quando há token salvo aplicável e o destino não mudou (`savedCustomToken && !customTokenless && !customDestinationChanged`); após o clique o modo tokenless ativa e o botão some. O `POST /ai/custom-models` e o switch saem da UI.
4. **Estilo padrão ao entrar em custom (R1 item 2) — decisão aprovada:** na criação, entrar em `custom` continua definindo `custom_api_style: 'responses'`. Na edição: (a) bot já `custom` com estilo salvo restaura o estilo salvo ao voltar para `custom` (teste existente de reconversão); (b) bot `custom` persistido sem estilo (legado) continua abrindo com `Chat Completions` + nota de compatibilidade (o backend usa `chat_completions` como default legado); (c) entrar em `custom` sem estilo salvo aplicável (ex.: converter bot OpenAI sem `custom_api_style`, ou reconverter um custom legado após trocar de provedor) define o draft `custom_api_style: 'responses'`, como na criação. A nota de compatibilidade (`customApiStyleLegacyNote`) é restrita a bots originalmente `custom` sem estilo persistido (`bot.provider === 'custom' && !hasSavedCustomApiStyle`): um bot OpenAI convertido que seleciona Chat Completions mostra a ajuda normal (`Calls POST /chat/completions`), nunca a nota de legado.
5. **Mensagem do toast de erro (R4) — decisão aprovada:** a descrição usa a mensagem pública do envelope (`error.message` ou `message`, via `err.data` do `ApiError`) quando presente e não vazia; se `err` não for `ApiError` (rede/timeout) ou o envelope não tiver mensagem, usa o fallback traduzido `bots.modelsFetchErrorHint`. Não é exibido o texto sintetizado `API Error: <status> ...` do construtor do `ApiError` (evita string não traduzida e garante o fallback quando o backend não manda mensagem).
6. **Criação sem token:** mantém o payload atual do modal, com `custom_api_key: ''` (string vazia) no provedor custom, que o backend interpreta como endpoint sem autenticação.
7. **Seleção de modelo:** criação mantém a seleção apenas se o modelo ainda constar da lista recém-listada; edição derruba somente a escolha pendente (`selectedModel`) que saiu da lista (volta ao modelo salvo, que continua ofertado via `modelOptions`). Falha limpa modelos e seleção; sucesso não emite toast.
8. **Remoção de props órfãs:** `ProviderTokenField` perde `optional`, `optionalLabel`, `validateDisabled` e `disabled` (o único caller de `disabled` era o switch removido; `AIProvidersSettings` não passa nenhum deles). `onValidate`/`validating` viram opcionais e só renderizam o botão [Validar] quando `onValidate` é fornecido.
9. **Ciclo de vida da descoberta (stale guard):** o hook ganha `invalidateDiscovery()` (incrementa a geração, libera o in-flight e zera o loading sem limpar a lista nem chamar `onClear`) e um cleanup de desmontagem (incrementa a geração e libera o in-flight, sem setState). `clearDiscovery()` delega a `invalidateDiscovery()` e também limpa a lista e chama `onClear`. O `CreateBotDialog` (que não desmonta ao fechar) chama `clearDiscovery()` num efeito quando `open` fica `false` (fechar/cancelar/Escape), e `resetModelDraft` da edição chama `invalidateDiscovery()` ao salvar. Assim nenhuma resposta pendente restaura modelos/snapshots nem emite toast após fechar, desmontar ou salvar.
10. **Settings [Validate] preservado:** `e2e/settings.spec.ts` permanece inalterado (só cobre perfil/navegação); nova spec `e2e/ai-providers-settings.spec.ts` acessa a seção "AI Providers" em `/settings`, digita token, clica `[Validate]` e observa `POST /ai/providers/openai/validate` com `{ api_key }` e os toasts `tokenAccepted`/`tokenRejected` (sucesso e falha). Ela roda como baseline verde antes da Task 6 (Task 4) e é reexecutada na Task 6 e no gate.

## Estrutura de arquivos

| Arquivo | Responsabilidade | Task |
|---|---|---|
| `web/admin/e2e/bots-custom.spec.ts` | e2e de criação/edição custom e não-custom, paridade dos campos, [Ver modelos], `tokenless`/`clear_provider_api_key`, toast de erro, respostas obsoletas/fechamento/salvamento | 1 |
| `web/admin/e2e/ai-providers-settings.spec.ts` | e2e do [Validate] da configuração de provedores (`/settings` → AI Providers), request e toasts | 4 |
| `web/admin/src/i18n/locales/pt-BR.json` | novas chaves `bots.*`, remoção das órfãs | 2 |
| `web/admin/src/i18n/locales/en.json` | novas chaves `bots.*`, remoção das órfãs | 3 |
| `web/admin/src/i18n/locales/es.json` | novas chaves `bots.*`, remoção das órfãs + paridade | 5 |
| `web/admin/src/hooks/use-bot-model-discovery.ts` | hook de descoberta: request, body, stale guard, invalidação de ciclo de vida, loading, toast de erro | 7 |
| `web/admin/src/components/provider-token-field.tsx` | campo de token com validação opcional e label único, sem badge | 6 |
| `web/admin/src/components/bot-model-fields.tsx` | bloco compartilhado dos 5 campos de IA + [Ver modelos] | 8 |
| `web/admin/src/app/(dashboard)/bots/page.tsx` | `CreateBotDialog` usa hook + componente compartilhado; sem auto-load/[Validar]; invalida ao fechar | 9 |
| `web/admin/src/app/(dashboard)/bots/[id]/page.tsx` | edição usa hook + componente; tokenless derivado; sem switch/auto-load/[Validar]; invalida ao salvar/desmontar | 10 |

## Rastreabilidade (spec → tasks → verificação)

| Requisito da spec | Tasks | Verificação |
|---|---|---|
| **R1** — componentes compartilhados, paridade, ProviderTokenField com validação opcional e label único | 4, 6, 7, 8, 9, 10 | Task 8: `Test-TaskTypes`; Tasks 9/10: blocos `create dialog` e `edit detail` do `bots-custom.spec.ts` verdes (labels, posição do botão, mesmos campos); Task 4: `ai-providers-settings.spec.ts` verde (botão `Validate`, `POST /ai/providers/openai/validate` com `{api_key}`, toasts); Gate: `npx tsc --noEmit` + `npm run build` |
| **R2** — remoção do switch, semântica do token vazio no custom, "Limpar token do bot", token digitado vence, não-custom `clear_provider_api_key` | 1, 9, 10 | Task 1: baseline vermelho com testes de `tokenless`/`bot_id`/`api_key`/ausência do switch/lista vazia com tokenless/`clear_provider_api_key`/cancelamento por token efetivo; Task 10: `edit detail` verde (`changed destination with empty token...`, `removing the bot token...`, `unchanged destination keeps the stored token`, `redaction marker...`, `whitespace after removing...`, `non-custom...`, `empty list validation keeps bot_id with tokenless`); Task 9: criação sem token (`custom_api_key: ''`) |
| **R3** — [Ver modelos] como única ação, request, sucesso/edição/snapshots, limpeza, stale | 1, 7, 8, 9, 10 | Task 7: `Test-TaskTypes` + probe do hook; Tasks 9/10: e2e de listagem só após clique, loading/duplo clique, seleção, snapshots e gating existentes; Task 1: testes de resposta obsoleta, fechamento do modal com request pendente e save com request pendente |
| **R4** — erros em toast, fallback, stale sem toast, i18n | 1, 2, 3, 5, 7 | Tasks 2, 3 e 5: probes das chaves/valores e remoção das órfãs; Task 7: toast/título/descrição no hook; Task 1/9/10: testes de toast com mensagem do backend e fallback |
| **Testes** — `bots-custom.spec.ts`, paridade do modal, `settings.spec.ts` inalterado, `[Validate]` de Settings comprovado, build | 1, 4, 6, 9, 10, Gate | TDD: Tasks 2, 3, 4 e 6 dependem da Task 1 (Task 1 vermelho contra o código original; Task 4 baseline verde antes da Task 6); Task 6 reexecuta `ai-providers-settings.spec.ts`; Tasks 9/10 verdes; Gate: `npx playwright test e2e/bots-custom.spec.ts e2e/ai-providers-settings.spec.ts e2e/settings.spec.ts`, `git diff --exit-code origin/main -- web/admin/e2e/settings.spec.ts`, `npm run build`, suíte completa |

---

## Phase 1: Baseline vermelho (Task 1)

> **Execution:** non-blocking — level 1 of the dependency graph. 1 task, one subagent, dispatched immediately. Nenhuma outra task pode ser despachada antes desta ser aprovada e commitada, garantindo que o vermelho seja registrado contra a implementação original.

### Task 1: Atualizar `e2e/bots-custom.spec.ts` (baseline vermelho)

**Depends on:** []

**Files:**
- Modify: `web/admin/e2e/bots-custom.spec.ts`

**Verify:** em `web/admin`, `npx playwright test e2e/bots-custom.spec.ts --max-failures=1` — **esperado FALHAR (vermelho)**: o botão `View models` ainda não existe, o switch ainda está na edição e há auto-load. Também rode, a partir da raiz, `Test-TaskTypes 'e2e/bots-custom.spec.ts'` — esperado `TSC e2e/bots-custom.spec.ts OK`.

**Commit (controller only):** o implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/e2e/bots-custom.spec.ts` após o retorno do implementador. Antes do commit o controlador roda `code-review-graph update`.

**Interfaces:**
- Consumes: nada (teste de UI contra o app real).
- Produces: spec com blocos `create dialog`, `edit detail` e `normalization parity with egress.NormalizeBaseURL` usados como verificação das Tasks 9 e 10. Seletores fixados: botão `View models`; primeiro campo de token com placeholder `type to set/update`; labels `Provider token` / `Provider token (optional)`; botão `Remove bot token`; toasts `Could not list models` / `Check the token and the endpoint and try again.`.

- [ ] **Step 1: Substituir o conteúdo completo do arquivo** por:

```ts
import { test, expect, type Page, type Route, type Locator } from '@playwright/test'
import type { Bot } from '../src/types'
import { setupAuth } from './helpers'

// "Modelo custom por bot": the admin lets a bot point at an operator-owned
// OpenAI-compatible endpoint. [View models] is the only discovery action:
// POST /ai/providers/:provider/validate with the typed token, the bot_id on
// edit and, for custom, base_url/api_style (+ tokenless per the token rules).
// Nothing is fetched on open or provider change; the list stays empty until
// the click. The create dialog sends the trimmed URL verbatim (the backend
// normalizes it); the detail page sends it trimmed on [View models] and the
// normalized form on save (PUT /bots/:id).

type Body = Record<string, unknown>

const MODELS = ['modelo-1', 'modelo-2']

const PROVIDERS = [
  { name: 'openai', label: 'OpenAI', credential_policy: 'required', global_credential: true, configured: true, source: 'env', has_stored_token: false },
  { name: 'anthropic', label: 'Anthropic', credential_policy: 'required', global_credential: true, configured: true, source: 'env', has_stored_token: false },
  { name: 'ollama', label: 'Ollama', credential_policy: 'optional', global_credential: true, configured: false, source: 'none', has_stored_token: false },
  { name: 'custom', label: 'Custom', credential_policy: 'optional', global_credential: false, configured: false, source: 'none', has_stored_token: false },
  { name: 'openrouter', label: 'OpenRouter', credential_policy: 'required', global_credential: true, configured: true, source: 'env', has_stored_token: false },
  { name: 'opencode-go', label: 'Opencode Go', credential_policy: 'required', global_credential: true, configured: true, source: 'env', has_stored_token: false },
  { name: 'opencode-zen', label: 'Opencode Zen', credential_policy: 'required', global_credential: true, configured: true, source: 'env', has_stored_token: false },
]

async function fulfillJson(route: Route, payload: unknown, status = 200) {
  await route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(payload) })
}

async function mockProviders(page: Page) {
  await page.route('**/api/v1/ai/providers', (route) =>
    fulfillJson(route, { success: true, data: { providers: PROVIDERS } }),
  )
}

const baseConfig = {
  system_prompt: '',
  temperature: 0.7,
  max_tokens: 1024,
  context_window: 4096,
  confidence_threshold: 0.7,
  welcome_message: '',
  fallback_message: '',
  knowledge_base_ids: [],
  escalation_rules: [],
}

const customBot = (customBaseUrl: string, apiStyle?: 'chat_completions' | 'responses'): Bot => ({
  id: 'bot-1',
  tenant_id: 'tenant-1',
  name: 'Bot Custom',
  type: 'customer_service',
  provider: 'custom',
  model: 'modelo-1',
  status: 'active',
  channels: [],
  config: {
    ...baseConfig,
    custom_base_url: customBaseUrl,
    custom_api_key: '__redacted__',
    ...(apiStyle ? { custom_api_style: apiStyle } : {}),
  },
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-15T00:00:00Z',
})

const openaiBot: Bot = {
  ...customBot(''),
  provider: 'openai',
  model: 'gpt-4',
  config: { ...baseConfig },
}

const openaiBotWithDormantResponses: Bot = {
  ...openaiBot,
  config: { ...baseConfig, custom_api_style: 'responses' },
}

const openaiBotWithToken: Bot = {
  ...openaiBot,
  config: { ...baseConfig, provider_api_key: '__redacted__' },
}

// Minimal mirror of the real handler's rejection rules (the handler runs
// egress.NormalizeBaseURL on base_url and answers 400 before any upstream
// call): query, fragment, userinfo and '..' segments (raw or %2E-encoded).
function backendWouldReject(raw: string): boolean {
  if (raw.includes('?') || raw.includes('#')) return true
  const authority = raw.slice(raw.indexOf('://') + 3).split(/[/?#]/)[0]
  if (authority.includes('@')) return true
  return /(^|\/)(\.\.|%2e%2e)(\/|$)/i.test(raw)
}

async function mockValidate(page: Page, captures: Body[], savedBaseUrl?: string) {
  await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
    const body = JSON.parse(route.request().postData() ?? '{}') as Body
    captures.push(body)
    if (backendWouldReject(String(body.base_url ?? ''))) {
      await fulfillJson(route, { success: false, error: { code: '400', message: 'invalid base_url' } }, 400)
      return
    }
    if (savedBaseUrl && body.bot_id && body.base_url !== savedBaseUrl && !body.api_key && body.tokenless !== true) {
      await fulfillJson(route, {
        success: false,
        error: { code: '400', message: "base_url differs from the bot's configured endpoint: provide api_key or set tokenless" },
      }, 400)
      return
    }
    await fulfillJson(route, { success: true, data: { provider: 'custom', models: MODELS } })
  })
}

type DetailCaptures = { botPuts: Body[]; configPuts: Body[] }

async function mockBotDetail(page: Page, bot: Bot, caps: DetailCaptures) {
  // List first: Playwright matches the most recently registered route first,
  // so the specific routes below take precedence.
  await page.route('**/api/v1/bots**', (route) =>
    fulfillJson(route, { success: true, data: { data: [], total: 0, page: 1, per_page: 20, total_pages: 0 } }),
  )
  await page.route('**/api/v1/bots/bot-1', async (route) => {
    if (route.request().method() === 'PUT') {
      caps.botPuts.push(JSON.parse(route.request().postData() ?? '{}') as Body)
    }
    await fulfillJson(route, { success: true, data: bot })
  })
  await page.route('**/api/v1/bots/bot-1/config', async (route) => {
    caps.configPuts.push(JSON.parse(route.request().postData() ?? '{}') as Body)
    await fulfillJson(route, { success: true, data: {} })
  })
  await page.route('**/api/v1/channels**', (route) => fulfillJson(route, { success: true, data: [] }))
  await page.route('**/api/v1/knowledge-bases**', (route) => fulfillJson(route, { success: true, data: [] }))
}

async function openBotDetail(page: Page) {
  await page.goto('/bots/bot-1')
  await expect(page.getByRole('button', { name: 'Save Changes' })).toBeVisible({ timeout: 15000 })
}

const detailUrlInput = (page: Page) => page.getByPlaceholder('https://api.exemplo.com/v1')
const detailTokenInput = (page: Page) => page.getByPlaceholder('type to set/update')
const viewModelsButton = (scope: Page | Locator) => scope.getByRole('button', { name: 'View models' })
const saveChangesButton = (page: Page) => page.getByRole('button', { name: 'Save Changes' })

// Small settle wait for negative assertions (no request / no toast yet).
const settle = (page: Page) => page.waitForTimeout(250)

async function selectModel(page: Page, trigger: Locator, model = 'modelo-1') {
  await trigger.click()
  await page.getByRole('option', { name: model, exact: true }).click()
}

async function mockBotsList(page: Page, onPost?: (body: Body) => void) {
  await page.route('**/api/v1/bots', async (route) => {
    if (route.request().method() === 'POST') {
      const body = JSON.parse(route.request().postData() ?? '{}') as Body
      onPost?.(body)
      await fulfillJson(route, { success: true, data: customBot('https://api.exemplo.com/v1') }, 201)
      return
    }
    await fulfillJson(route, {
      success: true,
      data: { data: [], total: 0, page: 1, per_page: 20, total_pages: 0 },
    })
  })
}

test.describe('Bots — custom provider', () => {
  test.beforeEach(async ({ page }) => {
    await setupAuth(page)
    await mockProviders(page)
  })

  test.describe('create dialog', () => {
    test.beforeEach(async ({ page }) => {
      await mockBotsList(page)
    })

    async function openCreateDialog(page: Page) {
      await page.goto('/bots')
      await page.getByRole('button', { name: 'Create Bot' }).first().click()
      const dialog = page.getByRole('dialog')
      await expect(dialog).toBeVisible({ timeout: 15000 })
      return dialog
    }

    // The modal has two comboboxes (Bot type and AI provider); the provider
    // trigger is identified by the label it currently shows. The match is
    // anchored so "Custom" does not also hit "Customer Service" (Bot type).
    async function pickProvider(page: Page, dialog: Locator, current: string, target: string) {
      await dialog.getByRole('combobox').filter({ hasText: new RegExp(`^${current}$`) }).click()
      await page.getByRole('option', { name: target, exact: true }).click()
    }

    const modelTrigger = (dialog: Locator) => dialog.getByRole('button', { name: 'Select a model' })
    const apiStyleGroup = (dialog: Locator) => dialog.getByRole('radiogroup', { name: 'API style' })

    test('shows the API style only for custom, resets to Responses and navigates by keyboard', async ({ page }) => {
      const dialog = await openCreateDialog(page)
      await expect(apiStyleGroup(dialog)).toHaveCount(0)

      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await expect(apiStyleGroup(dialog)).toBeVisible()
      await expect(dialog.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      await expect(dialog.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'false')

      // Click changes the selection (visible label of the Radix radio item).
      await dialog.getByText('Chat Completions', { exact: true }).click()
      await expect(dialog.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')

      await pickProvider(page, dialog, 'Custom', 'OpenAI')
      await expect(apiStyleGroup(dialog)).toHaveCount(0)

      // Switching back to custom resets the style to Responses (R2).
      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await expect(dialog.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')

      // Radix RadioGroup: Tab from the provider trigger focuses the checked
      // radio (visible focus ring on the label) and ArrowLeft selects Chat.
      await dialog.getByRole('combobox').filter({ hasText: /^Custom$/ }).focus()
      await page.keyboard.press('Tab')
      await expect(dialog.getByRole('radio', { name: 'Responses' })).toBeFocused()
      const responsesLabel = dialog.locator('label').filter({ hasText: 'Responses' })
      await expect(responsesLabel).toHaveClass(/focus-within:ring-2/)
      await page.keyboard.press('ArrowLeft')
      await expect(dialog.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')
      await expect(dialog.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'false')
    })

    test('uses the unified token label and places View models beside Model with no automatic request', async ({ page }) => {
      const discovery: Body[] = []
      await mockValidate(page, discovery)
      const dialog = await openCreateDialog(page)

      await expect(dialog.getByLabel('Provider token', { exact: true })).toBeVisible()
      await expect(dialog.getByText('optional', { exact: true })).toHaveCount(0)
      await expect(dialog.getByRole('button', { name: 'Validate' })).toHaveCount(0)
      await expect(dialog.getByPlaceholder('type to set/update')).toBeVisible()

      await pickProvider(page, dialog, 'OpenAI', 'Ollama')
      await expect(dialog.getByLabel('Provider token (optional)', { exact: true })).toBeVisible()
      await settle(page)
      expect(discovery).toEqual([])

      await pickProvider(page, dialog, 'Ollama', 'Anthropic')
      await expect(dialog.getByLabel('Provider token', { exact: true })).toBeVisible()

      await pickProvider(page, dialog, 'Anthropic', 'Custom')
      await expect(dialog.getByLabel('Provider token (optional)', { exact: true })).toBeVisible()
      const model = modelTrigger(dialog)
      const viewModels = viewModelsButton(dialog)
      await expect(viewModels).toBeVisible()
      const modelBox = await model.boundingBox()
      const buttonBox = await viewModels.boundingBox()
      expect(modelBox).not.toBeNull()
      expect(buttonBox).not.toBeNull()
      expect(buttonBox!.x).toBeGreaterThan(modelBox!.x)
      expect(Math.abs(buttonBox!.y - modelBox!.y)).toBeLessThan(8)
      await settle(page)
      expect(discovery).toEqual([])
      // Opening the combobox before the click lists nothing.
      await model.click()
      await expect(page.getByText('No models found')).toBeVisible()
      await page.keyboard.press('Escape')
    })

    test('View models lists models and posts the custom create payload', async ({ page }) => {
      const discovery: Body[] = []
      const created: Body[] = []
      await mockBotsList(page, (body) => created.push(body))
      await mockValidate(page, discovery)

      const dialog = await openCreateDialog(page)
      await dialog.locator('#name').fill('Bot Custom Novo')
      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await dialog.locator('#custom-base-url').fill('https://api.exemplo.com/v1/')
      await dialog.getByPlaceholder('type to set/update').fill('nk-token-4')
      await settle(page)
      expect(discovery).toEqual([])

      await viewModelsButton(dialog).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery).toEqual([
        { base_url: 'https://api.exemplo.com/v1/', api_key: 'nk-token-4', api_style: 'responses' },
      ])
      await expect(page.getByText('Token accepted by the provider')).toHaveCount(0)
      await selectModel(page, modelTrigger(dialog))
      await expect(dialog.getByRole('button', { name: 'modelo-1' })).toBeVisible()
      await dialog.getByRole('button', { name: 'Create Bot' }).click()
      await expect.poll(() => created).toEqual([
        {
          name: 'Bot Custom Novo',
          type: 'customer_service',
          provider: 'custom',
          model: 'modelo-1',
          custom_base_url: 'https://api.exemplo.com/v1/',
          custom_api_key: 'nk-token-4',
          custom_api_style: 'responses',
        },
      ])
      await expect(page.getByRole('dialog')).toHaveCount(0)
    })

    test('creates a custom bot without a token as an endpoint without authentication', async ({ page }) => {
      const discovery: Body[] = []
      const created: Body[] = []
      await mockBotsList(page, (body) => created.push(body))
      await mockValidate(page, discovery)

      const dialog = await openCreateDialog(page)
      await dialog.locator('#name').fill('Bot Sem Auth')
      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await dialog.locator('#custom-base-url').fill('https://api.exemplo.com/v1')
      await viewModelsButton(dialog).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({ base_url: 'https://api.exemplo.com/v1', api_style: 'responses' })
      expect(discovery[0]).not.toHaveProperty('api_key')
      await selectModel(page, modelTrigger(dialog))
      await dialog.getByRole('button', { name: 'Create Bot' }).click()
      await expect.poll(() => created).toEqual([
        {
          name: 'Bot Sem Auth',
          type: 'customer_service',
          provider: 'custom',
          model: 'modelo-1',
          custom_base_url: 'https://api.exemplo.com/v1',
          custom_api_key: '',
          custom_api_style: 'responses',
        },
      ])
    })

    test('changing the API style clears models and lists the chosen style', async ({ page }) => {
      const discovery: Body[] = []
      const created: Body[] = []
      await mockBotsList(page, (body) => created.push(body))
      await mockValidate(page, discovery)

      const dialog = await openCreateDialog(page)
      await dialog.locator('#name').fill('Bot Custom Novo')
      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await dialog.locator('#custom-base-url').fill('https://api.exemplo.com/v1')
      await dialog.getByPlaceholder('type to set/update').fill('nk-token-5')
      await viewModelsButton(dialog).click()
      await expect.poll(() => discovery.length).toBe(1)
      await selectModel(page, modelTrigger(dialog))
      await expect(dialog.getByRole('button', { name: 'modelo-1' })).toBeVisible()

      await dialog.getByText('Chat Completions', { exact: true }).click()
      // Changing the style clears both the listed models and the selection.
      await expect(dialog.getByRole('button', { name: 'Select a model' })).toBeVisible()
      await modelTrigger(dialog).click()
      await expect(page.getByText('No models found')).toBeVisible()
      await page.keyboard.press('Escape')

      await viewModelsButton(dialog).click()
      await expect.poll(() => discovery.length).toBe(2)
      expect(discovery[1]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        api_key: 'nk-token-5',
        api_style: 'chat_completions',
      })
      await selectModel(page, modelTrigger(dialog))
      await dialog.getByRole('button', { name: 'Create Bot' }).click()
      await expect.poll(() => created).toHaveLength(1)
      expect(created[0]).toMatchObject({
        provider: 'custom',
        model: 'modelo-1',
        custom_api_style: 'chat_completions',
      })
    })

    test('keeps the create selection only while the model is still listed', async ({ page }) => {
      const calls: Body[] = []
      let responseModels = ['modelo-1', 'modelo-2']
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        calls.push(JSON.parse(route.request().postData() ?? '{}') as Body)
        await fulfillJson(route, { success: true, data: { provider: 'custom', models: responseModels } })
      })

      const dialog = await openCreateDialog(page)
      await dialog.locator('#name').fill('Bot Custom Novo')
      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await dialog.locator('#custom-base-url').fill('https://api.exemplo.com/v1')
      await viewModelsButton(dialog).click()
      await expect.poll(() => calls.length).toBe(1)
      await selectModel(page, modelTrigger(dialog), 'modelo-1')
      await expect(dialog.getByRole('button', { name: 'modelo-1' })).toBeVisible()

      responseModels = ['modelo-2']
      await viewModelsButton(dialog).click()
      await expect.poll(() => calls.length).toBe(2)
      await expect(modelTrigger(dialog)).toBeVisible()
      await expect(dialog.getByRole('button', { name: 'Create Bot' })).toBeDisabled()
    })

    test('disables View models while a request is in flight and ignores a second click', async ({ page }) => {
      let release: () => void = () => {}
      let calls = 0
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        calls += 1
        await new Promise<void>((resolve) => {
          release = resolve
        })
        await fulfillJson(route, { success: true, data: { provider: 'custom', models: MODELS } })
      })

      const dialog = await openCreateDialog(page)
      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await dialog.locator('#custom-base-url').fill('https://api.exemplo.com/v1')
      const viewModels = viewModelsButton(dialog)
      await viewModels.click()
      await expect.poll(() => calls).toBe(1)
      await expect(viewModels).toBeDisabled()
      await expect(modelTrigger(dialog)).toBeDisabled()
      await viewModels.evaluate((el: HTMLButtonElement) => el.click())
      await settle(page)
      expect(calls).toBe(1)
      release()
      await expect(viewModels).toBeEnabled()
      await modelTrigger(dialog).click()
      await expect(page.getByRole('option', { name: 'modelo-1', exact: true })).toBeVisible()
    })

    test('rejects invalid URLs, shows the backend error toast and never creates the bot', async ({ page }) => {
      const discovery: Body[] = []
      const created: Body[] = []
      await mockBotsList(page, (body) => created.push(body))
      await mockValidate(page, discovery)

      const dialog = await openCreateDialog(page)
      await dialog.locator('#name').fill('Bot Custom Novo')
      await pickProvider(page, dialog, 'OpenAI', 'Custom')

      const backendRejected = ['https://api.exemplo.com/v1?trace=1', 'https://api.exemplo.com/v1#frag']
      for (const [i, bad] of backendRejected.entries()) {
        await dialog.locator('#custom-base-url').fill(bad)
        await viewModelsButton(dialog).click()
        await expect.poll(() => discovery.length).toBe(i + 1)
        await expect(page.getByText('Could not list models').first()).toBeVisible()
        await expect(page.getByText('invalid base_url').first()).toBeVisible()
        await expect(page.getByText('Token not accepted by the provider')).toHaveCount(0)
        await expect(modelTrigger(dialog)).toBeVisible()
      }
      expect(discovery).toEqual(
        backendRejected.map((base_url) => ({ base_url, api_style: 'responses' })),
      )
      await expect(dialog.getByRole('button', { name: 'Create Bot' })).toBeDisabled()
      expect(created).toHaveLength(0)
    })

    test('shows the fallback toast description when the failure carries no backend message', async ({ page }) => {
      await page.route('**/api/v1/ai/providers/*/validate', (route) =>
        fulfillJson(route, { success: false, error: { code: '500' } }, 500),
      )

      const dialog = await openCreateDialog(page)
      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await dialog.locator('#custom-base-url').fill('https://api.exemplo.com/v1')
      await viewModelsButton(dialog).click()
      await expect(page.getByText('Could not list models').first()).toBeVisible()
      await expect(page.getByText('Check the token and the endpoint and try again.').first()).toBeVisible()
      await expect(page.getByText(/API Error:/)).toHaveCount(0)
    })

    test('ignores a stale View models response after the inputs change', async ({ page }) => {
      let releaseFirst: () => void = () => {}
      const bodies: Body[] = []
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        const body = JSON.parse(route.request().postData() ?? '{}') as Body
        bodies.push(body)
        if (bodies.length === 1) {
          await new Promise<void>((resolve) => {
            releaseFirst = resolve
          })
          await fulfillJson(route, { success: false, error: { code: '502', message: 'stale failure' } }, 502)
          return
        }
        await fulfillJson(route, { success: true, data: { provider: 'custom', models: ['modelo-b'] } })
      })

      const dialog = await openCreateDialog(page)
      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await dialog.locator('#custom-base-url').fill('https://api.exemplo.com/v1')
      const viewModels = viewModelsButton(dialog)
      await viewModels.click()
      await expect.poll(() => bodies.length).toBe(1)
      await expect(viewModels).toBeDisabled()

      // Changing an input invalidates the in-flight generation and re-enables.
      await dialog.locator('#custom-base-url').fill('https://api.exemplo.com/v2')
      await expect(viewModels).toBeEnabled()
      await viewModels.click()
      await expect.poll(() => bodies.length).toBe(2)
      expect(bodies[1]).toEqual({ base_url: 'https://api.exemplo.com/v2', api_style: 'responses' })
      await modelTrigger(dialog).click()
      await expect(page.getByRole('option', { name: 'modelo-b', exact: true })).toBeVisible()
      await page.keyboard.press('Escape')

      const staleDone = page.waitForResponse(
        (response) => response.url().endsWith('/ai/providers/custom/validate') && response.status() === 502,
      )
      releaseFirst()
      await staleDone
      await settle(page)
      await expect(page.getByText('Could not list models')).toHaveCount(0)
      await expect(page.getByText('stale failure')).toHaveCount(0)
      await expect(viewModels).toBeEnabled()
      await modelTrigger(dialog).click()
      await expect(page.getByRole('option', { name: 'modelo-b', exact: true })).toBeVisible()
      await expect(page.getByRole('option', { name: 'modelo-1', exact: true })).toHaveCount(0)
    })

    test('closing the dialog invalidates an in-flight View models request', async ({ page }) => {
      let release: () => void = () => {}
      let calls = 0
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        calls += 1
        await new Promise<void>((resolve) => {
          release = resolve
        })
        await fulfillJson(route, { success: false, error: { code: '502', message: 'stale close failure' } }, 502)
      })

      const dialog = await openCreateDialog(page)
      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await dialog.locator('#custom-base-url').fill('https://api.exemplo.com/v1')
      await viewModelsButton(dialog).click()
      await expect.poll(() => calls).toBe(1)
      await expect(viewModelsButton(dialog)).toBeDisabled()

      await dialog.getByRole('button', { name: 'Cancel' }).click()
      await expect(page.getByRole('dialog')).toHaveCount(0)
      const staleDone = page.waitForResponse(
        (response) => response.url().endsWith('/ai/providers/custom/validate') && response.status() === 502,
      )
      release()
      await staleDone
      await settle(page)
      await expect(page.getByText('Could not list models')).toHaveCount(0)
      await expect(page.getByText('stale close failure')).toHaveCount(0)

      // Reopening starts with an empty list (the stale answer was discarded).
      await page.getByRole('button', { name: 'Create Bot' }).first().click()
      const reopened = page.getByRole('dialog')
      await expect(reopened).toBeVisible({ timeout: 15000 })
      await expect(reopened.getByRole('button', { name: 'Select a model' })).toBeVisible()
      await reopened.getByRole('button', { name: 'Select a model' }).click()
      await expect(page.getByText('No models found')).toBeVisible()
    })
  })

  test.describe('edit detail', () => {
    test('legacy custom bot loads Chat Completions and saves the chosen style in PUT /bots/:id', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')
      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'false')
      await expect(
        page.getByText('Bot saved without an API style: keeps Chat Completions (compatibility).'),
      ).toBeVisible()
      await expect(page.getByLabel('Provider token (optional)', { exact: true })).toBeVisible()
      await expect(page.getByRole('button', { name: 'Validate' })).toHaveCount(0)
      await expect(page.getByRole('button', { name: 'Remove bot token' })).toBeVisible()
      await expect(page.getByRole('switch')).toHaveCount(0)
      await expect(page.getByText('Endpoint without authentication')).toHaveCount(0)
      await expect(page.getByPlaceholder('type to set/update')).toBeVisible()

      // View models sits to the right of the Model combobox, on the same row.
      const modelBox = await page.getByRole('button', { name: 'modelo-1' }).boundingBox()
      const viewModelsBox = await viewModelsButton(page).boundingBox()
      expect(modelBox).not.toBeNull()
      expect(viewModelsBox).not.toBeNull()
      expect(viewModelsBox!.x).toBeGreaterThan(modelBox!.x)
      expect(Math.abs(viewModelsBox!.y - modelBox!.y)).toBeLessThan(8)
      await settle(page)
      expect(discovery).toEqual([])

      await page.getByText('Responses', { exact: true }).click()
      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      await expect(saveChangesButton(page)).toBeDisabled()

      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery).toEqual([
        { base_url: 'https://api.exemplo.com/v1', bot_id: 'bot-1', api_style: 'responses' },
      ])
      await expect(page.getByText('Token accepted by the provider')).toHaveCount(0)
      await expect(saveChangesButton(page)).toBeEnabled()
      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect.poll(() => caps.botPuts).toEqual([{
        custom_api_style: 'responses',
        original_custom_base_url: 'https://api.exemplo.com/v1',
        original_custom_api_style: '',
        custom_api_key_revision: 0,
      }])
      expect(caps.configPuts).toHaveLength(0)
    })

    test('uses the required-provider token label on edit and renders no Validate button', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, openaiBot, caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await expect(page.getByLabel('Provider token', { exact: true })).toBeVisible()
      await expect(page.getByLabel('Provider token (optional)', { exact: true })).toHaveCount(0)
      await expect(page.getByRole('button', { name: 'Validate' })).toHaveCount(0)
      await expect(page.getByRole('button', { name: 'Remove bot token' })).toHaveCount(0)
      await settle(page)
      expect(discovery).toEqual([])
    })

    test('non-custom View models sends bot_id and removing the bot token sends clear_provider_api_key', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, openaiBotWithToken, caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await expect(page.getByRole('button', { name: 'Remove bot token' })).toBeVisible()
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({ bot_id: 'bot-1' })
      await expect(saveChangesButton(page)).toBeDisabled()

      await page.getByRole('button', { name: 'Remove bot token' }).click()
      await expect(page.getByRole('button', { name: 'Remove bot token' })).toHaveCount(0)
      // Whitespace is not an effective credential: the pending clear stands.
      await detailTokenInput(page).fill('   ')
      await expect(page.getByRole('button', { name: 'Remove bot token' })).toHaveCount(0)
      await expect(saveChangesButton(page)).toBeEnabled()
      await saveChangesButton(page).click()
      await expect.poll(() => caps.botPuts).toEqual([{ clear_provider_api_key: true }])
      expect(caps.configPuts).toHaveLength(0)
    })

    test('a typed non-custom token cancels a pending clear and validates with api_key only', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, openaiBotWithToken, caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await page.getByRole('button', { name: 'Remove bot token' }).click()
      await expect(page.getByRole('button', { name: 'Remove bot token' })).toHaveCount(0)
      await detailTokenInput(page).fill('nk-openai-key')
      await expect(page.getByRole('button', { name: 'Remove bot token' })).toBeVisible()

      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({ api_key: 'nk-openai-key' })
      await expect(saveChangesButton(page)).toBeEnabled()
      await saveChangesButton(page).click()
      await expect.poll(() => caps.botPuts).toEqual([{ provider_api_key: 'nk-openai-key' }])
      expect(caps.configPuts).toHaveLength(0)
    })

    test('changed API style stays unsavable after a failing View models and unlocks after a successful one', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      let shouldFail = true
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        const body = JSON.parse(route.request().postData() ?? '{}') as Body
        discovery.push(body)
        if (shouldFail) {
          await fulfillJson(
            route,
            { success: false, error: { code: '502', message: 'custom endpoint returned an unexpected response' } },
            502,
          )
          return
        }
        await fulfillJson(route, { success: true, data: { provider: 'custom', models: MODELS } })
      })
      await openBotDetail(page)

      await page.getByText('Responses', { exact: true }).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(page.getByRole('button', { name: 'Test Bot' })).toBeEnabled()

      await viewModelsButton(page).click()
      await expect(page.getByText('Could not list models').first()).toBeVisible()
      await expect(page.getByText('custom endpoint returned an unexpected response').first()).toBeVisible()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({ base_url: 'https://api.exemplo.com/v1', bot_id: 'bot-1', api_style: 'responses' })
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(page.getByRole('button', { name: 'Test Bot' })).toBeEnabled()
      expect(caps.botPuts).toHaveLength(0)
      expect(caps.configPuts).toHaveLength(0)

      shouldFail = false
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(2)
      await expect(saveChangesButton(page)).toBeEnabled()
    })

    test('saved Responses bot loads Responses without the legacy note', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1', 'responses'), caps)
      await openBotDetail(page)

      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'false')
      await expect(page.getByText(/Bot saved without an API style/)).toHaveCount(0)
      await expect(viewModelsButton(page)).toBeVisible()
    })

    test('opening a custom bot lists nothing until View models is clicked', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const customModelsCalls: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await mockValidate(page, discovery)
      await page.route('**/api/v1/ai/custom-models', async (route) => {
        customModelsCalls.push(JSON.parse(route.request().postData() ?? '{}') as Body)
        await fulfillJson(route, { success: true, data: { models: [{ id: 'modelo-1' }, { id: 'modelo-2' }] } })
      })
      await openBotDetail(page)

      await settle(page)
      expect(discovery).toEqual([])
      expect(customModelsCalls).toEqual([])
      await page.getByRole('button', { name: 'modelo-1' }).click()
      await expect(page.getByRole('option', { name: 'modelo-1', exact: true })).toBeVisible()
      await expect(page.getByRole('option', { name: 'modelo-2', exact: true })).toHaveCount(0)
      await page.keyboard.press('Escape')

      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        bot_id: 'bot-1',
        api_style: 'chat_completions',
      })
      expect(customModelsCalls).toEqual([])
      await page.getByRole('button', { name: 'modelo-1' }).click()
      await expect(page.getByRole('option', { name: 'modelo-2', exact: true })).toBeVisible()
    })

    test('View models keeps the saved model offered and drops only a picked model missing from the list', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      let listed = ['modelo-2']
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        discovery.push(JSON.parse(route.request().postData() ?? '{}') as Body)
        await fulfillJson(route, { success: true, data: { provider: 'custom', models: listed } })
      })
      await openBotDetail(page)

      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      await page.getByRole('button', { name: 'modelo-1' }).click()
      await expect(page.getByRole('option', { name: 'modelo-2', exact: true })).toBeVisible()
      await page.getByRole('option', { name: 'modelo-2', exact: true }).click()
      await expect(page.getByRole('button', { name: 'modelo-2' })).toBeVisible()

      listed = ['modelo-3']
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(2)
      // The picked model is gone from the list: falls back to the saved model,
      // which stays offered alongside the fresh listing.
      await expect(page.getByRole('button', { name: 'modelo-1' })).toBeVisible()
      await page.getByRole('button', { name: 'modelo-1' }).click()
      await expect(page.getByRole('option', { name: 'modelo-1', exact: true })).toBeVisible()
      await expect(page.getByRole('option', { name: 'modelo-3', exact: true })).toBeVisible()
      await expect(page.getByRole('option', { name: 'modelo-2', exact: true })).toHaveCount(0)
    })

    test('View models failure clears the listed models and selection and shows the backend message', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      let calls = 0
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        calls += 1
        discovery.push(JSON.parse(route.request().postData() ?? '{}') as Body)
        if (calls === 1) {
          await fulfillJson(route, { success: true, data: { provider: 'custom', models: MODELS } })
          return
        }
        await fulfillJson(route, { success: false, error: { code: '502', message: 'upstream unavailable' } }, 502)
      })
      await openBotDetail(page)

      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      await page.getByRole('button', { name: 'modelo-1' }).click()
      await page.getByRole('option', { name: 'modelo-2', exact: true }).click()
      await expect(page.getByRole('button', { name: 'modelo-2' })).toBeVisible()

      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(2)
      await expect(page.getByText('Could not list models').first()).toBeVisible()
      await expect(page.getByText('upstream unavailable').first()).toBeVisible()
      await expect(page.getByRole('button', { name: 'modelo-1' })).toBeVisible()
      await page.getByRole('button', { name: 'modelo-1' }).click()
      await expect(page.getByRole('option', { name: 'modelo-1', exact: true })).toBeVisible()
      await expect(page.getByRole('option', { name: 'modelo-2', exact: true })).toHaveCount(0)
    })

    test('saving invalidates an in-flight View models request', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      let release: () => void = () => {}
      let calls = 0
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        calls += 1
        await new Promise<void>((resolve) => {
          release = resolve
        })
        await fulfillJson(route, { success: false, error: { code: '502', message: 'stale save failure' } }, 502)
      })
      await openBotDetail(page)

      await page.locator('input[type="number"]').first().fill('2048')
      await expect(saveChangesButton(page)).toBeEnabled()
      await viewModelsButton(page).click()
      await expect.poll(() => calls).toBe(1)
      await expect(viewModelsButton(page)).toBeDisabled()

      await saveChangesButton(page).click()
      await expect.poll(() => caps.configPuts).toEqual([{ max_tokens: 2048 }])
      await expect(saveChangesButton(page)).toBeDisabled()
      const staleDone = page.waitForResponse(
        (response) => response.url().endsWith('/ai/providers/custom/validate') && response.status() === 502,
      )
      release()
      await staleDone
      await settle(page)
      await expect(page.getByText('Could not list models')).toHaveCount(0)
      await expect(page.getByText('stale save failure')).toHaveCount(0)
    })

    test('redaction marker is not a probe credential and falls back to the tokenless or stored-token rules', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const savedBaseUrl = 'https://api.exemplo.com/v1'
      await mockBotDetail(page, customBot(savedBaseUrl), caps)
      await mockValidate(page, discovery, savedBaseUrl)
      await openBotDetail(page)

      await detailUrlInput(page).fill('https://novo.exemplo.com/v2')
      await detailTokenInput(page).fill('__redacted__')
      await expect(saveChangesButton(page)).toBeDisabled()
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      // Treated like the backend PUT: the marker is not a credential; on a new
      // destination the empty token means tokenless, never a literal marker.
      expect(discovery[0]).toEqual({
        base_url: 'https://novo.exemplo.com/v2',
        bot_id: 'bot-1',
        api_style: 'chat_completions',
        tokenless: true,
      })
      expect(discovery[0]).not.toHaveProperty('api_key')

      // Back on the stored destination the marker still means "keep stored
      // token": View models uses bot_id and Save echoes the revision.
      await detailUrlInput(page).fill(savedBaseUrl)
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(2)
      expect(discovery[1]).toEqual({
        base_url: savedBaseUrl,
        bot_id: 'bot-1',
        api_style: 'chat_completions',
      })
      await expect(saveChangesButton(page)).toBeEnabled()
      await saveChangesButton(page).click()
      await expect.poll(() => caps.botPuts).toEqual([{
        original_custom_base_url: savedBaseUrl,
        original_custom_api_style: '',
        custom_api_key_revision: 0,
      }])
      expect(caps.botPuts[0]).not.toHaveProperty('custom_api_key')
      expect(caps.configPuts).toHaveLength(0)
    })

    test('removing the bot token switches the custom endpoint to tokenless', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await expect(page.getByRole('switch')).toHaveCount(0)
      await expect(page.getByText('Endpoint without authentication')).toHaveCount(0)
      await page.getByRole('button', { name: 'Remove bot token' }).click()
      await expect(page.getByRole('button', { name: 'Remove bot token' })).toHaveCount(0)
      await expect(saveChangesButton(page)).toBeDisabled()

      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        bot_id: 'bot-1',
        api_style: 'chat_completions',
        tokenless: true,
      })
      await expect(saveChangesButton(page)).toBeEnabled()
      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect.poll(() => caps.botPuts).toEqual([{
        original_custom_base_url: 'https://api.exemplo.com/v1',
        original_custom_api_style: '',
        tokenless: true,
      }])
      expect(caps.configPuts).toHaveLength(0)
    })

    test('whitespace or the redaction marker after removing the bot token keeps tokenless and a typed token cancels it', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await page.getByRole('button', { name: 'Remove bot token' }).click()
      const tokenlessProbe = {
        base_url: 'https://api.exemplo.com/v1',
        bot_id: 'bot-1',
        api_style: 'chat_completions',
        tokenless: true,
      }

      // Whitespace is not an effective credential: the pending clear stands.
      await detailTokenInput(page).fill('   ')
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual(tokenlessProbe)
      expect(discovery[0]).not.toHaveProperty('api_key')

      // The custom redaction marker is not a credential either.
      await detailTokenInput(page).fill('__redacted__')
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(2)
      expect(discovery[1]).toEqual(tokenlessProbe)
      expect(discovery[1]).not.toHaveProperty('api_key')

      // A real typed token cancels the pending clear and wins.
      await detailTokenInput(page).fill('nk-token-x')
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(3)
      expect(discovery[2]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        api_key: 'nk-token-x',
        bot_id: 'bot-1',
        api_style: 'chat_completions',
      })
      expect(discovery[2]).not.toHaveProperty('tokenless')
      await expect(saveChangesButton(page)).toBeEnabled()
      await saveChangesButton(page).click()
      await expect.poll(() => caps.botPuts).toEqual([{
        original_custom_base_url: 'https://api.exemplo.com/v1',
        original_custom_api_style: '',
        custom_api_key: 'nk-token-x',
      }])
      expect(caps.botPuts[0]).not.toHaveProperty('tokenless')
      expect(caps.configPuts).toHaveLength(0)
    })

    test('save carries the probed endpoint snapshots and a concurrent change returns 409', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const initial = customBot('https://api.exemplo.com/v1')
      await mockBotDetail(page, initial, caps)
      await mockValidate(page, discovery)
      let concurrentChanged = false
      await page.route('**/api/v1/bots/bot-1', async (route) => {
        if (route.request().method() !== 'PUT') {
          await route.fallback()
          return
        }
        const body = JSON.parse(route.request().postData() ?? '{}') as Body
        caps.botPuts.push(body)
        const storedUrl = concurrentChanged ? 'https://outro.exemplo.com/v1' : (initial.config.custom_base_url ?? '')
        const storedStyle = concurrentChanged ? 'chat_completions' : (initial.config.custom_api_style ?? '')
        if (body.original_custom_base_url !== storedUrl || body.original_custom_api_style !== storedStyle) {
          await fulfillJson(route, {
            success: false,
            error: { code: '409', message: 'bot or custom endpoint changed; reload before saving' },
          }, 409)
          return
        }
        await fulfillJson(route, { success: true, data: initial })
      })
      await openBotDetail(page)

      await page.getByText('Responses', { exact: true }).click()
      await detailTokenInput(page).fill('nk-token-9')
      await expect(saveChangesButton(page)).toBeDisabled()
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        api_key: 'nk-token-9',
        bot_id: 'bot-1',
        api_style: 'responses',
      })
      await expect(saveChangesButton(page)).toBeEnabled()

      concurrentChanged = true
      await saveChangesButton(page).click()
      await expect(page.getByText('bot or custom endpoint changed; reload before saving').first()).toBeVisible()
      expect(caps.botPuts).toEqual([{
        custom_api_style: 'responses',
        original_custom_base_url: 'https://api.exemplo.com/v1',
        original_custom_api_style: '',
        custom_api_key: 'nk-token-9',
      }])
      expect(caps.configPuts).toHaveLength(0)
    })

    test('a refetch between validation and Save keeps the probed snapshot baseline', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const initial = customBot('https://api.exemplo.com/v1')
      const concurrent = customBot('https://outro.exemplo.com/v1')
      concurrent.config.custom_api_key_revision = 1
      let refetched = false
      let reads = 0
      await mockBotDetail(page, initial, caps)
      await mockValidate(page, discovery)
      await page.route('**/api/v1/bots/bot-1', async (route) => {
        if (route.request().method() === 'GET') {
          reads += 1
          await fulfillJson(route, { success: true, data: refetched ? concurrent : initial })
          return
        }
        if (route.request().method() !== 'PUT') {
          await route.fallback()
          return
        }
        const body = JSON.parse(route.request().postData() ?? '{}') as Body
        caps.botPuts.push(body)
        const storedUrl = refetched ? concurrent.config.custom_base_url : initial.config.custom_base_url
        if (body.original_custom_base_url !== storedUrl) {
          await fulfillJson(route, {
            success: false,
            error: { code: '409', message: 'bot or custom endpoint changed; reload before saving' },
          }, 409)
          return
        }
        await fulfillJson(route, { success: true, data: initial })
      })
      await page.clock.install()
      await openBotDetail(page)

      await detailUrlInput(page).fill('https://novo.exemplo.com/v2')
      await detailTokenInput(page).fill('nk-token-9')
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      await expect(saveChangesButton(page)).toBeEnabled()

      // Another session's URL arrives through a focus refetch while the
      // explicitly edited URL keeps the probe key valid.
      refetched = true
      await page.clock.fastForward('01:30')
      await page.evaluate(() => {
        window.dispatchEvent(new Event('visibilitychange'))
      })
      await expect.poll(() => reads, { timeout: 5000 }).toBeGreaterThan(1)
      await expect(detailUrlInput(page)).toHaveValue('https://novo.exemplo.com/v2')
      await expect(saveChangesButton(page)).toBeEnabled()

      await saveChangesButton(page).click()
      await expect(page.getByText('bot or custom endpoint changed; reload before saving').first()).toBeVisible()
      expect(caps.botPuts).toEqual([{
        custom_base_url: 'https://novo.exemplo.com/v2',
        original_custom_base_url: 'https://api.exemplo.com/v1',
        original_custom_api_style: '',
        custom_api_key: 'nk-token-9',
      }])
      expect(caps.configPuts).toHaveLength(0)
    })

    test('a refetch switching the stored style after a preserve-token probe still 409s with the unchanged revision', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const initial = customBot('https://api.exemplo.com/v1', 'chat_completions')
      initial.config.custom_api_key_revision = 1
      const concurrent = customBot('https://api.exemplo.com/v1', 'responses')
      concurrent.name = 'Bot Custom Atualizado'
      concurrent.config.custom_api_key_revision = 1
      let refetched = false
      let reads = 0
      await mockBotDetail(page, initial, caps)
      await mockValidate(page, discovery)
      await page.route('**/api/v1/bots/bot-1', async (route) => {
        if (route.request().method() === 'GET') {
          reads += 1
          await fulfillJson(route, { success: true, data: refetched ? concurrent : initial })
          return
        }
        if (route.request().method() !== 'PUT') {
          await route.fallback()
          return
        }
        const body = JSON.parse(route.request().postData() ?? '{}') as Body
        caps.botPuts.push(body)
        // Backend guard arms only on echoed snapshots; the credential revision
        // is unchanged (1 on both rows), so only the endpoint snapshots 409.
        const storedUrl = refetched ? concurrent.config.custom_base_url : initial.config.custom_base_url
        const storedStyle = refetched ? concurrent.config.custom_api_style : initial.config.custom_api_style
        if (
          (body.original_custom_base_url !== undefined && body.original_custom_base_url !== storedUrl) ||
          (body.original_custom_api_style !== undefined && body.original_custom_api_style !== storedStyle)
        ) {
          await fulfillJson(route, {
            success: false,
            error: { code: '409', message: 'bot or custom endpoint changed; reload before saving' },
          }, 409)
          return
        }
        await fulfillJson(route, { success: true, data: refetched ? concurrent : initial })
      })
      await page.clock.install()
      await openBotDetail(page)

      // Explicit Chat Completions draft restored to the saved style, probed
      // with the stored credential (preserve-token path, no endpoint edit).
      await page.getByText('Responses', { exact: true }).click()
      await page.getByText('Chat Completions', { exact: true }).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        bot_id: 'bot-1',
        api_style: 'chat_completions',
      })
      await expect(saveChangesButton(page)).toBeEnabled()

      // Another session switches the bot to Responses without touching the
      // credential; a focus refetch brings that row in.
      refetched = true
      await page.clock.fastForward('01:30')
      await page.evaluate(() => {
        window.dispatchEvent(new Event('visibilitychange'))
      })
      await expect.poll(() => reads, { timeout: 5000 }).toBeGreaterThan(1)
      await expect(page.getByRole('heading', { level: 1, name: 'Bot Custom Atualizado' })).toBeVisible()
      await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')
      await expect(saveChangesButton(page)).toBeEnabled()

      await saveChangesButton(page).click()
      await expect(page.getByText('bot or custom endpoint changed; reload before saving').first()).toBeVisible()
      expect(caps.botPuts).toEqual([{
        original_custom_base_url: 'https://api.exemplo.com/v1',
        original_custom_api_style: 'chat_completions',
        custom_api_key_revision: 1,
      }])
      expect(caps.configPuts).toHaveLength(0)
    })

    test('reconverts an existing custom bot after switching provider away and back, requiring validation', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1', 'responses'), caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await page.getByRole('combobox').filter({ hasText: 'Custom' }).click()
      await page.getByRole('option', { name: 'OpenAI', exact: true }).click()
      await page.getByRole('combobox').filter({ hasText: 'OpenAI' }).click()
      await page.getByRole('option', { name: 'Custom', exact: true }).click()

      // No automatic request on provider switches: only [View models] lists.
      await settle(page)
      expect(discovery).toEqual([])
      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      await expect(saveChangesButton(page)).toBeDisabled()

      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        bot_id: 'bot-1',
        api_style: 'responses',
      })
      await expect(saveChangesButton(page)).toBeEnabled()
      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect.poll(() => caps.botPuts).toEqual([{
        original_custom_base_url: 'https://api.exemplo.com/v1',
        original_custom_api_style: 'responses',
        custom_api_key_revision: 0,
      }])
      expect(caps.configPuts).toHaveLength(0)
    })

    test('reconverts an existing custom bot restoring the saved style after a divergent draft', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1', 'responses'), caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      // Unsaved draft style diverges from the saved Responses style.
      await page.getByText('Chat Completions', { exact: true }).click()
      await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')

      await page.getByRole('combobox').filter({ hasText: 'Custom' }).click()
      await page.getByRole('option', { name: 'OpenAI', exact: true }).click()
      await page.getByRole('combobox').filter({ hasText: 'OpenAI' }).click()
      await page.getByRole('option', { name: 'Custom', exact: true }).click()

      // Returning to custom restores the saved style, not the abandoned draft.
      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'false')
      await expect(saveChangesButton(page)).toBeDisabled()

      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        bot_id: 'bot-1',
        api_style: 'responses',
      })
      await expect(saveChangesButton(page)).toBeEnabled()
    })

    test('unchanged destination keeps the stored token', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1/'), caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await detailUrlInput(page).fill('https://api.exemplo.com/v1//')
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      await selectModel(page, page.getByRole('button', { name: 'modelo-1' }))
      expect(discovery).toEqual([
        { base_url: 'https://api.exemplo.com/v1//', bot_id: 'bot-1', api_style: 'chat_completions' },
      ])

      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect.poll(() => caps.botPuts).toEqual([{
        original_custom_base_url: 'https://api.exemplo.com/v1/',
        original_custom_api_style: '',
        custom_api_key_revision: 0,
      }])
      expect(caps.configPuts).toHaveLength(0)
    })

    test('changed destination with a typed token sends api_key and the normalized URL', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await detailUrlInput(page).fill('https://novo.exemplo.com/v2')
      await detailTokenInput(page).fill('nk-token-2')
      await viewModelsButton(page).click()
      await selectModel(page, page.getByRole('button', { name: 'modelo-1' }))
      expect(discovery).toEqual([
        { base_url: 'https://novo.exemplo.com/v2', api_key: 'nk-token-2', bot_id: 'bot-1', api_style: 'chat_completions' },
      ])

      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect.poll(() => caps.botPuts).toEqual([
        {
          custom_base_url: 'https://novo.exemplo.com/v2',
          original_custom_base_url: 'https://api.exemplo.com/v1',
          original_custom_api_style: '',
          custom_api_key: 'nk-token-2',
        },
      ])
    })

    test('changed destination with an empty token runs tokenless on View models and save', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await detailUrlInput(page).fill('https://novo.exemplo.com/v2')
      await expect(saveChangesButton(page)).toBeDisabled()
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://novo.exemplo.com/v2',
        bot_id: 'bot-1',
        api_style: 'chat_completions',
        tokenless: true,
      })
      expect(discovery[0]).not.toHaveProperty('api_key')
      await expect(saveChangesButton(page)).toBeEnabled()

      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect.poll(() => caps.botPuts).toEqual([{
        custom_base_url: 'https://novo.exemplo.com/v2',
        original_custom_base_url: 'https://api.exemplo.com/v1',
        original_custom_api_style: '',
        tokenless: true,
      }])
      expect(caps.botPuts[0]).not.toHaveProperty('custom_api_key')
      expect(caps.configPuts).toHaveLength(0)
    })

    test('rejects URLs the backend refuses', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await detailUrlInput(page).fill('https://api.exemplo.com/v1?trace=1')
      await viewModelsButton(page).click()
      await expect(page.getByText('Could not list models').first()).toBeVisible()
      await expect(page.getByText('invalid base_url').first()).toBeVisible()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery).toEqual([
        { base_url: 'https://api.exemplo.com/v1?trace=1', bot_id: 'bot-1', api_style: 'chat_completions', tokenless: true },
      ])
      await expect(saveChangesButton(page)).toBeDisabled()
      expect(caps.botPuts).toHaveLength(0)
      expect(caps.configPuts).toHaveLength(0)
    })

    test('converts an openai bot to custom', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, openaiBot, caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await page.getByRole('combobox').filter({ hasText: 'OpenAI' }).click()
      await page.getByRole('option', { name: 'Custom', exact: true }).click()
      await expect(page.getByRole('radiogroup', { name: 'API style' })).toBeVisible()
      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      await expect(page.getByText(/Bot saved without an API style/)).toHaveCount(0)

      // A converted bot is not a legacy custom bot: selecting Chat Completions
      // shows the normal help line, never the legacy compatibility note.
      await page.getByText('Chat Completions', { exact: true }).click()
      await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')
      await expect(page.getByText('Calls POST /chat/completions')).toBeVisible()
      await expect(page.getByText(/Bot saved without an API style/)).toHaveCount(0)
      await page.getByText('Responses', { exact: true }).click()
      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      await expect(page.getByText('Calls POST /responses')).toBeVisible()

      await detailUrlInput(page).fill('https://api.exemplo.com/v1/')
      await detailTokenInput(page).fill('nk-token-3')
      await settle(page)
      expect(discovery).toEqual([])
      await expect(saveChangesButton(page)).toBeDisabled()

      await viewModelsButton(page).click()
      await selectModel(page, page.getByRole('button', { name: 'Select a model' }))
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery).toEqual([
        { base_url: 'https://api.exemplo.com/v1/', api_key: 'nk-token-3', bot_id: 'bot-1', api_style: 'responses' },
      ])

      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect.poll(() => caps.botPuts).toEqual([
        {
          provider: 'custom',
          model: 'modelo-1',
          custom_base_url: 'https://api.exemplo.com/v1',
          custom_api_style: 'responses',
          original_custom_base_url: '',
          original_custom_api_style: '',
          custom_api_key: 'nk-token-3',
        },
      ])
    })

    test('converts an openai bot with dormant responses style requiring explicit validation', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, openaiBotWithDormantResponses, caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await page.getByRole('combobox').filter({ hasText: 'OpenAI' }).click()
      await page.getByRole('option', { name: 'Custom', exact: true }).click()
      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      await expect(saveChangesButton(page)).toBeDisabled()
      await settle(page)
      expect(discovery).toEqual([])

      await detailUrlInput(page).fill('https://api.exemplo.com/v1')
      await detailTokenInput(page).fill('nk-token-6')
      await viewModelsButton(page).click()
      await selectModel(page, page.getByRole('button', { name: 'Select a model' }))
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery).toEqual([
        { base_url: 'https://api.exemplo.com/v1', api_key: 'nk-token-6', bot_id: 'bot-1', api_style: 'responses' },
      ])

      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect.poll(() => caps.botPuts).toEqual([
        {
          provider: 'custom',
          model: 'modelo-1',
          custom_base_url: 'https://api.exemplo.com/v1',
          custom_api_style: 'responses',
          original_custom_base_url: '',
          original_custom_api_style: 'responses',
          custom_api_key: 'nk-token-6',
        },
      ])
    })

    test('empty model list still unlocks save after a successful View models', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        discovery.push(JSON.parse(route.request().postData() ?? '{}') as Body)
        await fulfillJson(route, { success: true, data: { provider: 'custom', models: [] } })
      })
      await openBotDetail(page)

      await page.getByText('Responses', { exact: true }).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({ base_url: 'https://api.exemplo.com/v1', bot_id: 'bot-1', api_style: 'responses' })
      await expect(saveChangesButton(page)).toBeEnabled()
      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect.poll(() => caps.botPuts).toEqual([{
        custom_api_style: 'responses',
        original_custom_base_url: 'https://api.exemplo.com/v1',
        original_custom_api_style: '',
        custom_api_key_revision: 0,
      }])
      expect(caps.configPuts).toHaveLength(0)
    })

    test('empty list validation keeps bot_id with tokenless', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        discovery.push(JSON.parse(route.request().postData() ?? '{}') as Body)
        await fulfillJson(route, { success: true, data: { provider: 'custom', models: [] } })
      })
      await openBotDetail(page)

      await page.getByText('Responses', { exact: true }).click()
      await page.getByRole('button', { name: 'Remove bot token' }).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        tokenless: true,
        bot_id: 'bot-1',
        api_style: 'responses',
      })
      await expect(saveChangesButton(page)).toBeEnabled()
    })

    test('editing URL before the first successful validation blocks save after 400 and editing inputs re-blocks save', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const savedBaseUrl = 'https://api.exemplo.com/v1'
      await mockBotDetail(page, customBot(savedBaseUrl), caps)
      await mockValidate(page, discovery, savedBaseUrl)
      await openBotDetail(page)

      // Invalid URL: destination changed + empty token sends tokenless, but the
      // backend rejects base_url before any credential check.
      await detailUrlInput(page).fill('https://api.exemplo.com/v1?trace=1')
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(page.getByRole('button', { name: 'Test Bot' })).toBeEnabled()
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v1?trace=1',
        bot_id: 'bot-1',
        api_style: 'chat_completions',
        tokenless: true,
      })
      await expect(page.getByText('Could not list models').first()).toBeVisible()
      await expect(page.getByText('invalid base_url').first()).toBeVisible()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(page.getByRole('button', { name: 'Test Bot' })).toBeEnabled()
      expect(caps.botPuts).toHaveLength(0)
      expect(caps.configPuts).toHaveLength(0)

      await detailUrlInput(page).fill('https://api.exemplo.com/v2')
      await detailTokenInput(page).fill('nk-token-7')
      await expect(saveChangesButton(page)).toBeDisabled()
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(2)
      expect(discovery[1]).toEqual({
        base_url: 'https://api.exemplo.com/v2',
        api_key: 'nk-token-7',
        bot_id: 'bot-1',
        api_style: 'chat_completions',
      })
      await expect(saveChangesButton(page)).toBeEnabled()

      // Editing the token also invalidates the successful validation.
      await detailTokenInput(page).fill('nk-token-8')
      await expect(saveChangesButton(page)).toBeDisabled()
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(3)
      expect(discovery[2]).toEqual({ ...discovery[1], api_key: 'nk-token-8' })
      await expect(saveChangesButton(page)).toBeEnabled()

      await detailUrlInput(page).fill('https://api.exemplo.com/v3')
      await expect(saveChangesButton(page)).toBeDisabled()
    })

    test('editing token after a successful validation re-blocks save without a style change', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1', 'responses'), caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      // Save starts disabled (no changes); an unrelated config edit (max
      // tokens) enables it without touching style or provider.
      await expect(saveChangesButton(page)).toBeDisabled()
      await page.locator('input[type="number"]').first().fill('2048')
      await expect(saveChangesButton(page)).toBeEnabled()
      await expect(page.getByRole('button', { name: 'Test Bot' })).toBeEnabled()

      // Validate the existing custom bot without changing style or provider,
      // and wait for the first probe to succeed before editing the token.
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        bot_id: 'bot-1',
        api_style: 'responses',
      })
      await expect(page.getByText('Token accepted by the provider')).toHaveCount(0)
      await expect(saveChangesButton(page)).toBeEnabled()

      // Editing the token invalidates that probe even though the saved-model
      // fallback still provides a valid model and Test Bot uses the persisted bot.
      await detailTokenInput(page).fill('nk-token-9')
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(page.getByRole('button', { name: 'Test Bot' })).toBeEnabled()
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(2)
      expect(discovery[1]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        api_key: 'nk-token-9',
        bot_id: 'bot-1',
        api_style: 'responses',
      })
      await expect(saveChangesButton(page)).toBeEnabled()
    })

    test('stale credential revision surfaces 409 and requires a new probe after reload', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const baseUrl = 'https://api.exemplo.com/v1'
      const bot = customBot(baseUrl, 'chat_completions')
      bot.config.custom_api_key_revision = 3
      await mockBotDetail(page, bot, caps)
      await mockValidate(page, discovery)
      await page.route('**/api/v1/bots/bot-1', async (route) => {
        if (route.request().method() !== 'PUT') {
          await route.fallback()
          return
        }
        const body = JSON.parse(route.request().postData() ?? '{}') as Body
        caps.botPuts.push(body)
        if (body.custom_api_key_revision !== bot.config.custom_api_key_revision) {
          await fulfillJson(route, {
            success: false,
            error: { code: '409', message: 'bot or custom endpoint changed; reload before saving' },
          }, 409)
          return
        }
        if (body.custom_api_style === 'responses') bot.config.custom_api_style = 'responses'
        await fulfillJson(route, { success: true, data: bot })
      })
      await openBotDetail(page)

      const probe = { base_url: baseUrl, bot_id: 'bot-1', api_style: 'responses' }
      const switchAndValidate = async (count: number) => {
        await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')
        await page.getByText('Responses', { exact: true }).click()
        await expect(saveChangesButton(page)).toBeDisabled()
        expect(discovery).toHaveLength(count - 1)
        await viewModelsButton(page).click()
        await expect.poll(() => discovery).toEqual(Array(count).fill(probe))
        await expect(saveChangesButton(page)).toBeEnabled()
      }
      await switchAndValidate(1)
      bot.config.custom_api_key_revision = 4 // Another session replaces the token after validation.
      await saveChangesButton(page).click()
      await expect(page.getByText('bot or custom endpoint changed; reload before saving').first()).toBeVisible()
      const stale = {
        custom_api_style: 'responses',
        original_custom_base_url: baseUrl,
        original_custom_api_style: 'chat_completions',
        custom_api_key_revision: 3,
      }
      expect(caps.botPuts).toEqual([stale])
      expect(caps.configPuts).toHaveLength(0)

      await page.reload()
      await switchAndValidate(2)
      await saveChangesButton(page).click()
      await expect.poll(() => caps.botPuts).toEqual([stale, { ...stale, custom_api_key_revision: 4 }])
      await expect(saveChangesButton(page)).toBeDisabled()
      await page.reload()
      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      expect(caps.configPuts).toHaveLength(0)
    })

    test('empty list validation keeps bot_id with typed token', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        discovery.push(JSON.parse(route.request().postData() ?? '{}') as Body)
        await fulfillJson(route, { success: true, data: { provider: 'custom', models: [] } })
      })
      await openBotDetail(page)

      await page.getByText('Responses', { exact: true }).click()
      await detailTokenInput(page).fill('nk-token-7')
      await expect(saveChangesButton(page)).toBeDisabled()
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        api_key: 'nk-token-7',
        bot_id: 'bot-1',
        api_style: 'responses',
      })
      await expect(saveChangesButton(page)).toBeEnabled()
    })

    test('partial save sends style with URL/token in the first PUT and retry does not resend them', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const initial = customBot('https://api.exemplo.com/v1')
      let saved: Bot = initial
      let configRequests = 0
      await mockBotDetail(page, initial, caps)
      await page.route('**/api/v1/bots/bot-1', async (route) => {
        if (route.request().method() === 'PUT') {
          const body = JSON.parse(route.request().postData() ?? '{}') as Body
          caps.botPuts.push(body)
          saved = {
            ...saved,
            provider: (body.provider as Bot['provider'] | undefined) ?? saved.provider,
            model: typeof body.model === 'string' ? body.model : saved.model,
            config: {
              ...saved.config,
              custom_base_url:
                typeof body.custom_base_url === 'string' ? body.custom_base_url : saved.config.custom_base_url,
              custom_api_key:
                typeof body.custom_api_key === 'string' ? '__redacted__' : saved.config.custom_api_key,
              custom_api_key_revision:
                (saved.config.custom_api_key_revision ?? 0) + (typeof body.custom_api_key === 'string' ? 1 : 0),
              ...(typeof body.custom_api_style === 'string'
                ? { custom_api_style: body.custom_api_style as 'chat_completions' | 'responses' }
                : {}),
            },
          }
        }
        await fulfillJson(route, { success: true, data: saved })
      })
      await page.route('**/api/v1/bots/bot-1/config', async (route) => {
        caps.configPuts.push(JSON.parse(route.request().postData() ?? '{}') as Body)
        configRequests += 1
        if (configRequests === 1) {
          await fulfillJson(
            route,
            { success: false, error: { code: '500', message: 'config save failed' } },
            500,
          )
          return
        }
        await fulfillJson(route, { success: true, data: {} })
      })
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await detailUrlInput(page).fill('https://novo.exemplo.com/v2')
      await detailTokenInput(page).fill('nk-token-4')
      await page.getByText('Responses', { exact: true }).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery).toEqual([
        { base_url: 'https://novo.exemplo.com/v2', api_key: 'nk-token-4', bot_id: 'bot-1', api_style: 'responses' },
      ])
      await page.locator('input[type="number"]').first().fill('2048')

      await saveChangesButton(page).click()
      await expect(
        page.getByText('Model settings saved. Retry saving the remaining settings.').first(),
      ).toBeVisible()
      await expect(saveChangesButton(page)).toBeEnabled()
      expect(caps.botPuts).toEqual([
        {
          custom_base_url: 'https://novo.exemplo.com/v2',
          custom_api_style: 'responses',
          original_custom_base_url: 'https://api.exemplo.com/v1',
          original_custom_api_style: '',
          custom_api_key: 'nk-token-4',
        },
      ])
      expect(caps.configPuts).toEqual([{ max_tokens: 2048 }])

      await saveChangesButton(page).click()
      await expect.poll(() => caps.configPuts.length).toBe(2)
      await expect(saveChangesButton(page)).toBeDisabled()
      expect(caps.botPuts).toHaveLength(2)
      expect(caps.botPuts[1]).toEqual({ custom_api_key_revision: 1 })
      expect(caps.configPuts).toEqual([{ max_tokens: 2048 }, { max_tokens: 2048 }])
      for (const payload of caps.configPuts) {
        expect(payload).not.toHaveProperty('custom_api_key')
        expect(payload).not.toHaveProperty('custom_base_url')
        expect(payload).not.toHaveProperty('custom_api_style')
      }
    })
  })

  test.describe('normalization parity with egress.NormalizeBaseURL', () => {
    const cases: [string, string][] = [
      ['https://api.exemplo.com/v1/', 'https://api.exemplo.com/v1'],
      ['https://api.exemplo.com/v1///', 'https://api.exemplo.com/v1'],
      ['https://API.Exemplo.COM:8443/v1', 'https://API.Exemplo.COM:8443/v1'],
      ['http://localhost:11434/api/', 'http://localhost:11434/api'],
      ['https://api.exemplo.com/v1%2Fopenai', 'https://api.exemplo.com/v1%2Fopenai'],
      ['https://api.exemplo.com/v1%ff', 'https://api.exemplo.com/v1%ff'],
      ["https://api.exemplo.com/v1!x'y(z)[q]*w", "https://api.exemplo.com/v1!x'y(z)[q]*w"],
      ['https://api.exemplo.com/./v1', 'https://api.exemplo.com/./v1'],
    ]

    for (const [input, expected] of cases) {
      test(`sends ${expected} for ${input}`, async ({ page }) => {
        const caps: DetailCaptures = { botPuts: [], configPuts: [] }
        const discovery: Body[] = []
        await mockBotDetail(page, customBot('https://salvo.exemplo.com/v1'), caps)
        await mockValidate(page, discovery)
        await openBotDetail(page)

        await detailUrlInput(page).fill(input)
        await detailTokenInput(page).fill('nk-token-1')
        await viewModelsButton(page).click()
        await expect.poll(() => discovery.length).toBe(1)
        expect(discovery).toEqual([
          { base_url: input, api_key: 'nk-token-1', bot_id: 'bot-1', api_style: 'chat_completions' },
        ])

        await saveChangesButton(page).click()
        await expect(saveChangesButton(page)).toBeDisabled()
        await expect.poll(() => caps.botPuts).toEqual([
          {
            custom_base_url: expected,
            original_custom_base_url: 'https://salvo.exemplo.com/v1',
            original_custom_api_style: '',
            custom_api_key: 'nk-token-1',
          },
        ])
        expect(caps.configPuts).toHaveLength(0)
      })
    }
  })
})
```

- [ ] **Step 2: Rodar o spec e registrar o vermelho**

Run (em `web/admin`): `npx playwright test e2e/bots-custom.spec.ts --max-failures=1`
Expected: FALHAR (vermelho) porque `View models` ainda não existe, o switch ainda existe e há auto-load. O teste vermelho é o entregável desta task; ele fica verde nas Tasks 9/10.

- [ ] **Step 3: Verificar tipos do spec**

Run (na raiz): `Test-TaskTypes 'e2e/bots-custom.spec.ts'`
Expected: `TSC e2e/bots-custom.spec.ts OK`.

---

## Phase 2: Locales e regressão de Settings

> **Execution:** non-blocking — level 2 of the dependency graph. 3 tasks, one subagent each, dispatched as soon as Task 1 is approved and committed and their files are free.

### Task 2: i18n pt-BR — chaves `bots.*` novas e remoção das órfãs

**Depends on:** [1]

**Files:**
- Modify: `web/admin/src/i18n/locales/pt-BR.json`

**Verify:** em `web/admin`, `node -e "const j=require('./src/i18n/locales/pt-BR.json');const b=j.bots;const want={providerTokenOptionalLabel:'Token do provedor (opcional)',viewModels:'Ver modelos',modelsFetchFailed:'Não foi possível listar os modelos',modelsFetchErrorHint:'Verifique o token e o endpoint e tente novamente.'};for(const [k,v] of Object.entries(want)){if(b[k]!==v){console.error('bad bots.'+k);process.exit(1)}}if('providerTokenOptional' in b){console.error('orphan providerTokenOptional');process.exit(1)}for(const k of ['customBaseUrl','customApiKeyKeepPlaceholder','customTokenless','aiProvider','model']){if(k in j.bots.detail){console.error('orphan detail.'+k);process.exit(1)}}for(const k of ['validate','validating','tokenAccepted','tokenRejected']){if(typeof b[k]!=='string'){console.error('missing '+k);process.exit(1)}}console.log('PTBR_I18N_OK')"` — esperado `PTBR_I18N_OK`.

**Commit (controller only):** o implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/i18n/locales/pt-BR.json` após o retorno do implementador. Antes do commit o controlador roda `code-review-graph update`.

**Interfaces:**
- Consumes: nada.
- Produces: `bots.providerTokenOptionalLabel`, `bots.viewModels`, `bots.modelsFetchFailed`, `bots.modelsFetchErrorHint`; remove `bots.providerTokenOptional` e `bots.detail.{customBaseUrl,customApiKeyKeepPlaceholder,customTokenless,aiProvider,model}`.

- [ ] **Step 1: Editar o bloco `bots`**

Substituir a linha:

```json
    "providerTokenOptional": "opcional",
```

por:

```json
    "providerTokenOptionalLabel": "Token do provedor (opcional)",
```

Logo após a linha `"clearModel": "Limpar modelo",`, inserir:

```json
    "viewModels": "Ver modelos",
    "modelsFetchFailed": "Não foi possível listar os modelos",
    "modelsFetchErrorHint": "Verifique o token e o endpoint e tente novamente.",
```

- [ ] **Step 2: Limpar o bloco `bots.detail`**

Remover as chaves `"customBaseUrl"`, `"customApiKeyKeepPlaceholder"`, `"customTokenless"`, `"aiProvider"` e `"model"`. O bloco deve ficar assim no trecho afetado:

```json
    "configureModel": "Configure os parâmetros do modelo de IA",
    "partialSave": "Configuração do modelo salva. Tente salvar as demais alterações novamente.",
    "temperature": "Temperatura",
```

(Mantenha as demais chaves do bloco intactas, com vírgulas válidas.)

- [ ] **Step 3: Rodar a verificação**

Run (em `web/admin`): o comando `node -e ...` do **Verify**.
Expected: `PTBR_I18N_OK`.

---

### Task 3: i18n en — chaves `bots.*` novas e remoção das órfãs

**Depends on:** [1]

**Files:**
- Modify: `web/admin/src/i18n/locales/en.json`

**Verify:** em `web/admin`, `node -e "const j=require('./src/i18n/locales/en.json');const b=j.bots;const want={providerTokenOptionalLabel:'Provider token (optional)',viewModels:'View models',modelsFetchFailed:'Could not list models',modelsFetchErrorHint:'Check the token and the endpoint and try again.'};for(const [k,v] of Object.entries(want)){if(b[k]!==v){console.error('bad bots.'+k);process.exit(1)}}if('providerTokenOptional' in b){console.error('orphan providerTokenOptional');process.exit(1)}for(const k of ['customBaseUrl','customApiKeyKeepPlaceholder','customTokenless','aiProvider','model']){if(k in j.bots.detail){console.error('orphan detail.'+k);process.exit(1)}}for(const k of ['validate','validating','tokenAccepted','tokenRejected']){if(typeof b[k]!=='string'){console.error('missing '+k);process.exit(1)}}console.log('EN_I18N_OK')"` — esperado `EN_I18N_OK`.

**Commit (controller only):** o implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/i18n/locales/en.json` após o retorno do implementador. Antes do commit o controlador roda `code-review-graph update`.

**Interfaces:**
- Consumes: nada.
- Produces: as mesmas chaves da Task 2 em inglês, incluindo os valores usados pelos seletores e2e.

- [ ] **Step 1: Editar o bloco `bots`**

Substituir a linha:

```json
    "providerTokenOptional": "optional",
```

por:

```json
    "providerTokenOptionalLabel": "Provider token (optional)",
```

Logo após a linha `"clearModel": "Clear model",`, inserir:

```json
    "viewModels": "View models",
    "modelsFetchFailed": "Could not list models",
    "modelsFetchErrorHint": "Check the token and the endpoint and try again.",
```

- [ ] **Step 2: Limpar o bloco `bots.detail`**

Remover as chaves `"customBaseUrl"`, `"customApiKeyKeepPlaceholder"`, `"customTokenless"`, `"aiProvider"` e `"model"`. O trecho afetado deve ficar:

```json
    "configureModel": "Configure the AI model parameters",
    "partialSave": "Model settings saved. Retry saving the remaining settings.",
    "temperature": "Temperature",
```

- [ ] **Step 3: Rodar a verificação**

Run (em `web/admin`): o comando `node -e ...` do **Verify**.
Expected: `EN_I18N_OK`.

---

### Task 4: `e2e/ai-providers-settings.spec.ts` — regressão do [Validate] da configuração de provedores

**Depends on:** [1]

**Files:**
- Create: `web/admin/e2e/ai-providers-settings.spec.ts`

**Verify:** em `web/admin`, `npx playwright test e2e/ai-providers-settings.spec.ts` — esperado PASS (baseline verde sobre o comportamento atual; precisa continuar verde após a Task 6 e no gate). Também rode, na raiz, `Test-TaskTypes 'e2e/ai-providers-settings.spec.ts'` — esperado `TSC e2e/ai-providers-settings.spec.ts OK`.

**Commit (controller only):** o implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/e2e/ai-providers-settings.spec.ts` após o retorno do implementador. Antes do commit o controlador roda `code-review-graph update`.

**Interfaces:**
- Consumes: `setupAuth` (`./helpers`), a seção "AI Providers" de `/settings` (`AIProvidersSettings`), `GET /settings/ai-providers`, `POST /ai/providers/:provider/validate` e as chaves i18n existentes `settings.aiProviders.*`/`bots.{providerToken,validate,validating,tokenAccepted,tokenRejected}`.
- Produces: spec que comprova, com request e retorno observáveis, que a tela de configurações de provedores mantém o campo de token, o botão `[Validate]`, o envio de `{ api_key }` e os toasts de sucesso/erro.

- [ ] **Step 1: Criar o arquivo** com o conteúdo completo:

```ts
import { test, expect } from '@playwright/test'
import { setupAuth } from './helpers'

const SETTINGS_PROVIDERS = [
  { name: 'openai', label: 'OpenAI', credential_policy: 'required', global_credential: true, configured: true, source: 'env', has_stored_token: false },
]

test.describe('AI providers settings — Validate action', () => {
  test('renders Validate and sends the typed token with success and failure toasts', async ({ page }) => {
    await setupAuth(page)
    for (const endpoint of ['conversations', 'channels', 'contacts', 'bots', 'flows', 'knowledge-bases']) {
      await page.route(`**/api/v1/${endpoint}**`, (route) =>
        route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ success: true, data: [] }),
        }),
      )
    }
    await page.route('**/api/v1/settings/ai-providers', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ success: true, data: { providers: SETTINGS_PROVIDERS } }),
      }),
    )
    const validates: Record<string, unknown>[] = []
    let fail = false
    await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
      validates.push(JSON.parse(route.request().postData() ?? '{}') as Record<string, unknown>)
      if (fail) {
        // 400 (not 401) keeps the api client from triggering its refresh/retry.
        await route.fulfill({
          status: 400,
          contentType: 'application/json',
          body: JSON.stringify({ success: false, error: { code: '400', message: 'invalid token' } }),
        })
        return
      }
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ success: true, data: { provider: 'openai', models: ['gpt-4'] } }),
      })
    })

    await page.goto('/settings')
    await page.getByRole('button', { name: 'AI Providers' }).click()
    await expect(page.getByRole('heading', { name: 'AI Providers' })).toBeVisible({ timeout: 15000 })
    await expect(page.getByLabel('Provider token', { exact: true })).toBeVisible()
    const input = page.getByPlaceholder('type to set/update')
    const validate = page.getByRole('button', { name: 'Validate' })
    await expect(validate).toBeVisible()

    await input.fill('sk-settings-key')
    await validate.click()
    await expect.poll(() => validates.length).toBe(1)
    expect(validates[0]).toEqual({ api_key: 'sk-settings-key' })
    await expect(page.getByText('Token accepted by the provider').first()).toBeVisible()

    fail = true
    await input.fill('sk-bad-key')
    await validate.click()
    await expect.poll(() => validates.length).toBe(2)
    expect(validates[1]).toEqual({ api_key: 'sk-bad-key' })
    await expect(page.getByText('Token not accepted by the provider').first()).toBeVisible()
  })
})
```

- [ ] **Step 2: Rodar as verificações**

Run (em `web/admin`): `npx playwright test e2e/ai-providers-settings.spec.ts`
Expected: PASS (o comportamento atual de `AIProvidersSettings` já satisfaz o teste; ele vira regressão obrigatória da Task 6 e do gate).

Run (na raiz): `Test-TaskTypes 'e2e/ai-providers-settings.spec.ts'`
Expected: `TSC e2e/ai-providers-settings.spec.ts OK`.

---

## Phase 3: Locale es e ProviderTokenField

> **Execution:** non-blocking — level 3 of the dependency graph. 2 tasks, one subagent each, dispatched as soon as their `Depends on:` tasks are approved and committed and their files are free.

### Task 5: i18n es — chaves `bots.*` novas, remoção das órfãs e paridade

**Depends on:** [2, 3]

**Files:**
- Modify: `web/admin/src/i18n/locales/es.json`

**Verify:** em `web/admin`, `node -e "const fs=require('fs');const keys=(o,p='')=>Object.entries(o).flatMap(([k,v])=>v&&typeof v==='object'&&!Array.isArray(v)?keys(v,p+k+'.'):[p+k]);const files=['pt-BR','en','es'];const data=Object.fromEntries(files.map(f=>[f,JSON.parse(fs.readFileSync('src/i18n/locales/'+f+'.json','utf8'))]));const es=data.es;const b=es.bots;const want={providerTokenOptionalLabel:'Token del proveedor (opcional)',viewModels:'Ver modelos',modelsFetchFailed:'No se pudieron listar los modelos',modelsFetchErrorHint:'Verifique el token y el endpoint e inténtelo de nuevo.'};for(const [k,v] of Object.entries(want)){if(b[k]!==v){console.error('bad bots.'+k);process.exit(1)}}if('providerTokenOptional' in b){console.error('orphan providerTokenOptional');process.exit(1)}for(const k of ['customBaseUrl','customApiKeyKeepPlaceholder','customTokenless','aiProvider','model']){if(k in es.bots.detail){console.error('orphan detail.'+k);process.exit(1)}}const botsKeys=j=>keys(j.bots).sort().join(',');const base=botsKeys(data['pt-BR']);for(const f of ['en','es']){if(botsKeys(data[f])!==base){console.error('bots.* parity mismatch:',f);process.exit(1)}}console.log('ES_I18N_OK')"` — esperado `ES_I18N_OK`.

**Commit (controller only):** o implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/i18n/locales/es.json` após o retorno do implementador. Antes do commit o controlador roda `code-review-graph update`.

**Interfaces:**
- Consumes: estrutura de chaves de `pt-BR.json`/`en.json` (Tasks 2 e 3).
- Produces: as mesmas chaves nos três idiomas (`bots.*` com paridade de estrutura).

- [ ] **Step 1: Editar o bloco `bots`**

Substituir a linha:

```json
    "providerTokenOptional": "opcional",
```

por:

```json
    "providerTokenOptionalLabel": "Token del proveedor (opcional)",
```

Logo após a linha `"clearModel": "Borrar modelo",`, inserir:

```json
    "viewModels": "Ver modelos",
    "modelsFetchFailed": "No se pudieron listar los modelos",
    "modelsFetchErrorHint": "Verifique el token y el endpoint e inténtelo de nuevo.",
```

- [ ] **Step 2: Limpar o bloco `bots.detail`**

Remover as chaves `"customBaseUrl"`, `"customApiKeyKeepPlaceholder"`, `"customTokenless"`, `"aiProvider"` e `"model"`. O trecho afetado deve ficar:

```json
    "configureModel": "Configure los parámetros del modelo de IA",
    "partialSave": "Configuración del modelo guardada. Vuelve a guardar los demás cambios.",
    "temperature": "Temperatura",
```

- [ ] **Step 3: Rodar a verificação**

Run (em `web/admin`): o comando `node -e ...` do **Verify**.
Expected: `ES_I18N_OK`.

---

### Task 6: `ProviderTokenField` — validação opcional, label único e remoção de props órfãs

**Depends on:** [1, 4]

**Files:**
- Modify: `web/admin/src/components/provider-token-field.tsx`

**Verify:** na raiz, `Test-TaskTypes 'src/components/provider-token-field.tsx'` — esperado `TSC src/components/provider-token-field.tsx OK`; em `web/admin`, `node -e "const s=require('fs').readFileSync('src/components/provider-token-field.tsx','utf8');for(const bad of ['optionalLabel','Badge','validateDisabled']){if(s.includes(bad)){console.error('leftover '+bad);process.exit(1)}}if(!s.includes('onValidate?')){console.error('onValidate not optional');process.exit(1)}console.log('TOKEN_FIELD_OK')"` — esperado `TOKEN_FIELD_OK`; em `web/admin`, `npx playwright test e2e/ai-providers-settings.spec.ts` — esperado PASS (o [Validate] da configuração de provedores continua funcionando após a mudança).

**Commit (controller only):** o implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/components/provider-token-field.tsx` após o retorno do implementador. Antes do commit o controlador roda `code-review-graph update`.

**Interfaces:**
- Consumes: `Button` (com `loading`), `Input`, `Label`, `useTranslations('bots')`.
- Produces: `ProviderTokenFieldProps` sem `optional`, `optionalLabel`, `validateDisabled` e `disabled`; `onValidate?: () => void`, `validating?: boolean`; o botão [Validar] só é renderizado quando `onValidate` é fornecido. `AIProvidersSettings` continua passando `onValidate`/`validating` e mantém o botão exatamente como hoje.

- [ ] **Step 1: Substituir o arquivo completo** por:

```tsx
'use client'

import { useId } from 'react'
import { useTranslations } from 'next-intl'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

export interface ProviderTokenFieldProps {
  label: string
  value: string
  onValueChange: (value: string) => void
  // Optional validation action: the [Validate] button renders only when
  // `onValidate` is provided (AI providers settings). Bot forms validate
  // through [View models] instead.
  onValidate?: () => void
  validating?: boolean
  placeholder: string
  statusText?: string
  savedTokenLabel?: string
  onClearSavedToken?: () => void
  clearSavedTokenLabel?: string
}

/**
 * Write-only provider token field, shared by the bot create/edit forms and the
 * AI providers settings section. The value is never prefilled with a saved
 * token (the API only ever returns it redacted), so an empty input means
 * "keep the stored credential". Any text change calls `onValueChange` so the
 * parent can invalidate the model list/selection for the new credential.
 */
export function ProviderTokenField({
  label,
  value,
  onValueChange,
  onValidate,
  validating,
  placeholder,
  statusText,
  savedTokenLabel,
  onClearSavedToken,
  clearSavedTokenLabel,
}: ProviderTokenFieldProps) {
  const t = useTranslations('bots')
  const inputId = useId()

  return (
    <div className="grid gap-2">
      <Label htmlFor={inputId}>{label}</Label>
      <div className="flex gap-2">
        <Input
          id={inputId}
          type="password"
          className="flex-1"
          value={value}
          placeholder={placeholder}
          onChange={(e) => onValueChange(e.target.value)}
        />
        {onValidate && (
          <Button
            type="button"
            onClick={onValidate}
            loading={validating}
          >
            {validating ? t('validating') : t('validate')}
          </Button>
        )}
      </div>
      {(statusText || savedTokenLabel || onClearSavedToken) && (
        <div className="flex items-center gap-2">
          {statusText && <p className="text-xs text-muted-foreground">{statusText}</p>}
          {savedTokenLabel && (
            <span className="text-xs text-muted-foreground">{savedTokenLabel}</span>
          )}
          {onClearSavedToken && (
            <Button
              type="button"
              variant="ghost"
              size="sm"
              onClick={onClearSavedToken}
            >
              {clearSavedTokenLabel}
            </Button>
          )}
        </div>
      )}
    </div>
  )
}
```

- [ ] **Step 2: Rodar as verificações**

Run (na raiz): `Test-TaskTypes 'src/components/provider-token-field.tsx'`
Expected: `TSC src/components/provider-token-field.tsx OK`.

Run (em `web/admin`): o probe `node -e ...` do **Verify**.
Expected: `TOKEN_FIELD_OK`.

Run (em `web/admin`): `npx playwright test e2e/ai-providers-settings.spec.ts`
Expected: PASS (a Task 4 já está commitada; o botão `Validate` da tela de configurações permanece funcional com request e toasts observáveis).

---

## Phase 4: Hook de descoberta e componente compartilhado

> **Execution:** non-blocking — level 4 of the dependency graph. 2 tasks, one subagent each, dispatched as soon as their `Depends on:` tasks are approved and committed and their files are free.

### Task 7: `use-bot-model-discovery.ts` — hook compartilhado de descoberta

**Depends on:** [5]

**Files:**
- Create: `web/admin/src/hooks/use-bot-model-discovery.ts`

**Verify:** na raiz, `Test-TaskTypes 'src/hooks/use-bot-model-discovery.ts'` — esperado `TSC src/hooks/use-bot-model-discovery.ts OK`; em `web/admin`, `node -e "const s=require('fs').readFileSync('src/hooks/use-bot-model-discovery.ts','utf8');for(const n of ['useBotModelDiscovery','discoverModels','clearDiscovery','invalidateDiscovery','useEffect','modelsFetchFailed','modelsFetchErrorHint','tokenless'])if(!s.includes(n)){console.error('missing '+n);process.exit(1)}console.log('DISCOVERY_HOOK_OK')"` — esperado `DISCOVERY_HOOK_OK`.

**Commit (controller only):** o implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/hooks/use-bot-model-discovery.ts` após o retorno do implementador. Antes do commit o controlador roda `code-review-graph update`.

**Interfaces:**
- Consumes: `api.post`, `ApiError` (`@/lib/api`), `useToast` (`@/hooks/use-toast`), `useTranslations('bots')` (chaves das Tasks 2, 3 e 5), tipos `AIProvider`, `AIProviderValidateResponse`, `CustomAPIStyle` (`@/types`).
- Produces: `useBotModelDiscovery(options?)` retornando `{ models: string[], loading: boolean, discoverModels(input: BotModelDiscoveryInput): Promise<void>, clearDiscovery(): void, invalidateDiscovery(): void }`; `BotModelDiscoveryInput = { provider; token; botId?; baseUrl?; apiStyle?; tokenless? }`; `BotModelDiscoveryOptions = { onSuccess?(models); onError?(); onClear?() }`. Body: `api_key` quando token trim não vazio; custom sempre `base_url` (trim) e `api_style` (default `responses`), `bot_id` quando presente, `tokenless: true` quando `tokenless && !api_key`; não-custom envia `bot_id` somente quando presente e sem token digitado. Sucesso sem toast; falha limpa modelos, chama `onError` e emite toast `variant: 'error'` com título `modelsFetchFailed` e descrição = `error.message`/`message` do envelope (`err.data`) ou `modelsFetchErrorHint`. Respostas de geração antiga não alteram estado/loading nem emitem toast. `invalidateDiscovery` incrementa a geração, libera o in-flight e zera o loading sem limpar a lista nem chamar `onClear`; `clearDiscovery` delega a `invalidateDiscovery` e também limpa modelos e chama `onClear`; um `useEffect` de cleanup no unmount incrementa a geração e libera o in-flight (sem setState), impedindo toast/estado de resposta pendente após desmontar.

- [ ] **Step 1: Criar o arquivo** com o conteúdo completo:

```ts
'use client'

import { useEffect, useRef, useState } from 'react'
import { useTranslations } from 'next-intl'
import { useToast } from '@/hooks/use-toast'
import { api, ApiError } from '@/lib/api'
import type { AIProvider, AIProviderValidateResponse, CustomAPIStyle } from '@/types'

export interface BotModelDiscoveryInput {
  provider: AIProvider
  /** Raw typed token; trimmed here. Empty means stored/global credential. */
  token: string
  /** Edit only: bot being edited. Custom always sends it; others only without a typed token. */
  botId?: string
  /** Custom only: current base URL input (trimmed here; the backend normalizes it). */
  baseUrl?: string
  /** Custom only: current API style. */
  apiStyle?: CustomAPIStyle
  /** Custom edit: endpoint runs without authentication. A typed token wins. */
  tokenless?: boolean
}

export interface BotModelDiscoveryOptions {
  /** Latest-generation success: the listed models. */
  onSuccess?: (models: string[]) => void
  /** Latest-generation failure (after models are cleared; the toast is emitted here). */
  onError?: () => void
  /** Inputs changed: models/selection were invalidated. */
  onClear?: () => void
}

export interface BotModelDiscovery {
  models: string[]
  loading: boolean
  discoverModels: (input: BotModelDiscoveryInput) => Promise<void>
  clearDiscovery: () => void
  invalidateDiscovery: () => void
}

// Public message from the backend envelope; the client-synthesized
// "API Error: <status> ..." fallback is never shown to the user.
function backendErrorMessage(error: unknown): string {
  if (!(error instanceof ApiError)) return ''
  const data = error.data as { error?: { message?: string }; message?: string } | null | undefined
  const message = data?.error?.message ?? data?.message ?? ''
  return typeof message === 'string' ? message.trim() : ''
}

/**
 * Shared [View models] controller for the bot create dialog and the edit page:
 * builds POST /ai/providers/{provider}/validate, guards against stale
 * responses, owns loading state, blocks double clicks and shows the error
 * toast. Success/failure/clear callbacks let each screen update its own
 * selection and probe context.
 */
export function useBotModelDiscovery(options: BotModelDiscoveryOptions = {}): BotModelDiscovery {
  const t = useTranslations('bots')
  const { toast } = useToast()
  const optionsRef = useRef(options)
  optionsRef.current = options
  const [models, setModels] = useState<string[]>([])
  const [loading, setLoading] = useState(false)
  const requestRef = useRef(0)
  const inFlightRef = useRef(false)

  // Unmounting invalidates any in-flight request so a late answer cannot call
  // screen callbacks, update state or show the global error toast.
  useEffect(() => {
    return () => {
      requestRef.current += 1
      inFlightRef.current = false
    }
  }, [])

  // Invalidate pending responses and end loading without touching the listed
  // models or the screen selection (used when saving the edit page).
  const invalidateDiscovery = () => {
    requestRef.current += 1
    inFlightRef.current = false
    setLoading(false)
  }

  const clearDiscovery = () => {
    invalidateDiscovery()
    setModels([])
    optionsRef.current.onClear?.()
  }

  const discoverModels = async (input: BotModelDiscoveryInput) => {
    if (inFlightRef.current) return
    const requestId = ++requestRef.current
    inFlightRef.current = true
    setLoading(true)
    // Capture the callbacks at click time so a refetch while the request is in
    // flight cannot rebase the probe snapshots on newer persisted values.
    const { onSuccess, onError } = optionsRef.current
    const body: Record<string, string | boolean> = {}
    const typedToken = input.token.trim()
    if (typedToken) body.api_key = typedToken
    if (input.provider === 'custom') {
      body.base_url = (input.baseUrl ?? '').trim()
      body.api_style = input.apiStyle ?? 'responses'
      if (input.botId) body.bot_id = input.botId
      if (input.tokenless && !typedToken) body.tokenless = true
    } else if (input.botId && !typedToken) {
      body.bot_id = input.botId
    }
    try {
      const data = await api.post<AIProviderValidateResponse>(
        `/ai/providers/${input.provider}/validate`,
        body,
      )
      if (requestId !== requestRef.current) return
      const list = data.models ?? []
      setModels(list)
      onSuccess?.(list)
    } catch (error) {
      if (requestId !== requestRef.current) return
      setModels([])
      onError?.()
      toast({
        title: t('modelsFetchFailed'),
        description: backendErrorMessage(error) || t('modelsFetchErrorHint'),
        variant: 'error',
      })
    } finally {
      if (requestId === requestRef.current) {
        inFlightRef.current = false
        setLoading(false)
      }
    }
  }

  return { models, loading, discoverModels, clearDiscovery, invalidateDiscovery }
}
```

- [ ] **Step 2: Rodar as verificações**

Run (na raiz): `Test-TaskTypes 'src/hooks/use-bot-model-discovery.ts'`
Expected: `TSC src/hooks/use-bot-model-discovery.ts OK`.

Run (em `web/admin`): o probe `node -e ...` do **Verify**.
Expected: `DISCOVERY_HOOK_OK`.

---

### Task 8: `bot-model-fields.tsx` — bloco compartilhado dos campos de IA

**Depends on:** [5, 6]

**Files:**
- Create: `web/admin/src/components/bot-model-fields.tsx`

**Verify:** na raiz, `Test-TaskTypes 'src/components/bot-model-fields.tsx'` — esperado `TSC src/components/bot-model-fields.tsx OK`; em `web/admin`, `node -e "const s=require('fs').readFileSync('src/components/bot-model-fields.tsx','utf8');for(const n of ['BotModelFields','providerTokenOptionalLabel','viewModels','onViewModels','https://api.exemplo.com/v1','ProviderTokenField','CustomApiStyleField','ModelCombobox'])if(!s.includes(n)){console.error('missing '+n);process.exit(1)}console.log('BOT_MODEL_FIELDS_OK')"` — esperado `BOT_MODEL_FIELDS_OK`.

**Commit (controller only):** o implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/components/bot-model-fields.tsx` após o retorno do implementador. Antes do commit o controlador roda `code-review-graph update`.

**Interfaces:**
- Consumes: `ProviderTokenField` (Task 6, sem `onValidate`), `CustomApiStyleField`, `ModelCombobox`, `Select`, `Button` (`loading`), `Input`, `Label`; chaves `bots.providerToken`, `bots.providerTokenOptionalLabel`, `bots.viewModels` (Task 5) e `settings.aiProviders.tokenPlaceholderSet`.
- Produces: `BotModelFieldsProps` e `BotModelFields`, renderizando, nesta ordem e iguais nas duas telas: Provedor de IA (select), Padrão da API (somente custom, com `legacyNote` opcional), URL base (somente custom, `id="custom-base-url"`, placeholder `https://api.exemplo.com/v1`), Token do provedor (label único conforme `credential_policy`; repassa `statusText`/`onClearSavedToken`/`clearSavedTokenLabel`), Modelo (combobox) com botão outline [Ver modelos] à direita na mesma linha (`flex items-start gap-2`, botão `shrink-0`, `loading` e `disabled` enquanto `modelsLoading`).

- [ ] **Step 1: Criar o arquivo** com o conteúdo completo:

```tsx
'use client'

import { useTranslations } from 'next-intl'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { CustomApiStyleField } from '@/components/custom-api-style-field'
import { ModelCombobox } from '@/components/model-combobox'
import { ProviderTokenField } from '@/components/provider-token-field'
import type { AIProvider, AIProviderInfo, CustomAPIStyle } from '@/types'

export interface BotModelFieldsProps {
  providers: AIProviderInfo[]
  provider: AIProvider
  onProviderChange: (provider: AIProvider) => void
  customBaseUrl: string
  onCustomBaseUrlChange: (value: string) => void
  customApiStyle: CustomAPIStyle
  onCustomApiStyleChange: (style: CustomAPIStyle) => void
  customApiStyleLegacyNote?: boolean
  token: string
  onTokenChange: (value: string) => void
  tokenStatusText?: string
  onClearSavedToken?: () => void
  clearSavedTokenLabel?: string
  models: string[]
  model: string
  onModelChange: (model: string) => void
  modelsLoading?: boolean
  onViewModels: () => void
}

/**
 * Shared AI fields for the bot create dialog and the bot edit page: provider,
 * custom endpoint (API style + base URL), provider token and model with the
 * [View models] action on the same row. The screens own the persistence
 * context and side effects; the markup and labels are identical on both.
 */
export function BotModelFields({
  providers,
  provider,
  onProviderChange,
  customBaseUrl,
  onCustomBaseUrlChange,
  customApiStyle,
  onCustomApiStyleChange,
  customApiStyleLegacyNote,
  token,
  onTokenChange,
  tokenStatusText,
  onClearSavedToken,
  clearSavedTokenLabel,
  models,
  model,
  onModelChange,
  modelsLoading,
  onViewModels,
}: BotModelFieldsProps) {
  const t = useTranslations('bots')
  const tSettingsAi = useTranslations('settings.aiProviders')
  const providerInfo = providers.find((info) => info.name === provider)
  const tokenLabel =
    providerInfo?.credential_policy === 'optional'
      ? t('providerTokenOptionalLabel')
      : t('providerToken')

  return (
    <>
      <div className="grid gap-2">
        <Label>{t('aiProvider')}</Label>
        <Select value={provider} onValueChange={(value: AIProvider) => onProviderChange(value)}>
          <SelectTrigger>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {providers.map((info) => (
              <SelectItem key={info.name} value={info.name}>
                {info.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>

      {provider === 'custom' && (
        <CustomApiStyleField
          value={customApiStyle}
          legacyNote={customApiStyleLegacyNote}
          onChange={onCustomApiStyleChange}
        />
      )}

      <div className="grid gap-4">
        {provider === 'custom' && (
          <div className="grid gap-2">
            <Label htmlFor="custom-base-url">{t('customBaseUrl')}</Label>
            <Input
              id="custom-base-url"
              type="url"
              placeholder="https://api.exemplo.com/v1"
              value={customBaseUrl}
              onChange={(e) => onCustomBaseUrlChange(e.target.value)}
              required
            />
          </div>
        )}
        <ProviderTokenField
          label={tokenLabel}
          value={token}
          onValueChange={onTokenChange}
          placeholder={tSettingsAi('tokenPlaceholderSet')}
          statusText={tokenStatusText}
          onClearSavedToken={onClearSavedToken}
          clearSavedTokenLabel={clearSavedTokenLabel}
        />
      </div>

      <div className="grid gap-2">
        <Label>{t('model')}</Label>
        <div className="flex items-start gap-2">
          <div className="min-w-0 flex-1">
            <ModelCombobox
              models={models}
              value={model}
              onChange={onModelChange}
              placeholder={t('modelPlaceholder')}
              emptyText={t('noModelsFound')}
              clearLabel={t('clearModel')}
              loading={modelsLoading}
            />
          </div>
          <Button
            type="button"
            variant="outline"
            className="shrink-0"
            loading={modelsLoading}
            disabled={modelsLoading}
            onClick={onViewModels}
          >
            {t('viewModels')}
          </Button>
        </div>
      </div>
    </>
  )
}
```

- [ ] **Step 2: Rodar as verificações**

Run (na raiz): `Test-TaskTypes 'src/components/bot-model-fields.tsx'`
Expected: `TSC src/components/bot-model-fields.tsx OK`.

Run (em `web/admin`): o segundo probe `node -e ...` do **Verify**.
Expected: `BOT_MODEL_FIELDS_OK`.

---

## Phase 5: Telas de criação e edição

> **Execution:** non-blocking — level 5 of the dependency graph. 2 tasks, one subagent each, dispatched as soon as Tasks 1, 7 and 8 are approved and committed and their files are free. Cada task roda apenas o bloco do spec correspondente à sua tela.

### Task 9: `bots/page.tsx` — `CreateBotDialog` com hook e campos compartilhados

**Depends on:** [1, 7, 8]

**Files:**
- Modify: `web/admin/src/app/(dashboard)/bots/page.tsx`

**Verify:** na raiz, `Test-TaskTypes 'src/app/(dashboard)/bots/page.tsx'` — esperado `TSC src/app/(dashboard)/bots/page.tsx OK`; em `web/admin`, `npx playwright test e2e/bots-custom.spec.ts -g "create dialog"` — esperado PASS (todos os testes de `create dialog`).

**Commit (controller only):** o implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/app/(dashboard)/bots/page.tsx` após o retorno do implementador. Antes do commit o controlador roda `code-review-graph update`.

**Interfaces:**
- Consumes: `useBotModelDiscovery` e `BotModelFields` (Tasks 7 e 8); i18n das Tasks 2, 3 e 5.
- Produces: `CreateBotDialog` sem `useEffect` de auto-load, sem `handleValidate`/botão [Validar], sem toast de sucesso; token vazio no custom mantém o payload atual (`custom_api_key: ''` = endpoint sem autenticação); `canSubmit` usa `discovery.models`; um `useEffect` de fechamento (`!open`) chama `discovery.clearDiscovery()`, invalidando requisições pendentes e limpando a lista (o componente não desmonta ao fechar).

- [ ] **Step 1: Baseline**

Run (em `web/admin`): `npx playwright test e2e/bots-custom.spec.ts -g "create dialog" --max-failures=1`
Expected: FALHAR (o modal ainda tem [Validar] e auto-load).

- [ ] **Step 2: Ajustar imports**

- Trocar `import { useState, useRef, useEffect } from 'react'` por `import { useState, useEffect } from 'react'` (o `useEffect` de auto-load sai, mas entra o efeito de fechamento do dialog).
- Remover `import { ProviderTokenField } from '@/components/provider-token-field'`, `import { ModelCombobox } from '@/components/model-combobox'` e `import { CustomApiStyleField } from '@/components/custom-api-style-field'`.
- Adicionar `import { BotModelFields } from '@/components/bot-model-fields'` e `import { useBotModelDiscovery } from '@/hooks/use-bot-model-discovery'` (junto aos demais imports de hooks/componentes).
- Remover `AIProviderValidateResponse` da lista de imports de `@/types` (manter `AIProvider` e `CustomAPIStyle`).

- [ ] **Step 3: Substituir o estado/logica do `CreateBotDialog`**

Dentro de `CreateBotDialog`, remover `const tSettingsAi = useTranslations('settings.aiProviders')`, `const { toast } = useToast()`, o estado `models/modelsLoading/validating/modelsRequestRef`, `clearDiscovery`, o `useEffect` de auto-load e `handleValidate`. O bloco entre o `useState<CreateBotInput>` e `const createMutation` deve ficar (incluindo o novo `useEffect` de fechamento):

```tsx
  const [formData, setFormData] = useState<CreateBotInput>({
    name: '',
    type: 'customer_service',
    provider: 'openai',
    model: '',
  })

  const queryClient = useQueryClient()

  // Write-only per-bot token: never prefilled; empty means "no override"
  // (non-custom) or "endpoint without authentication" (custom).
  const [token, setToken] = useState('')

  const discovery = useBotModelDiscovery({
    onSuccess: (list) => {
      // Keep the selection only while it still belongs to the listed models.
      setFormData((prev) => (list.includes(prev.model) ? prev : { ...prev, model: '' }))
    },
    onError: () => {
      setFormData((prev) => (prev.model ? { ...prev, model: '' } : prev))
    },
    onClear: () => {
      setFormData((prev) => (prev.model ? { ...prev, model: '' } : prev))
    },
  })

  // Closing the dialog does not unmount CreateBotDialog: invalidate any
  // in-flight View models request and clear the listed models so a late
  // answer cannot restore them or emit a toast.
  useEffect(() => {
    if (!open) discovery.clearDiscovery()
  }, [open])

  const selectedProvider = providers.find((provider) => provider.name === formData.provider)

  const handleProviderChange = (value: AIProvider) => {
    discovery.clearDiscovery()
    setToken('')
    setFormData((prev) => ({
      ...prev,
      provider: value,
      ...(value === 'custom' ? { custom_api_style: 'responses' as CustomAPIStyle } : {}),
    }))
  }

  const handleCustomApiStyleChange = (style: CustomAPIStyle) => {
    discovery.clearDiscovery()
    setFormData((prev) => ({ ...prev, custom_api_style: style }))
  }

  const handleCustomBaseUrlChange = (value: string) => {
    discovery.clearDiscovery()
    setFormData((prev) => ({ ...prev, custom_base_url: value }))
  }

  const handleTokenChange = (value: string) => {
    setToken(value)
    discovery.clearDiscovery()
  }

  const handleViewModels = () => {
    void discovery.discoverModels({
      provider: formData.provider,
      token,
      baseUrl: formData.custom_base_url,
      apiStyle: formData.custom_api_style ?? 'responses',
    })
  }
```

- [ ] **Step 4: Atualizar `createMutation.onSuccess` e `canSubmit`**

No `onSuccess` de `createMutation`, trocar o reset manual de `modelsRequestRef/models/modelsLoading/validating` por `discovery.clearDiscovery()` antes de `setToken('')` e do `setFormData({...})`:

```tsx
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.bots.all })
      onOpenChange(false)
      discovery.clearDiscovery()
      setToken('')
      setFormData({
        name: '',
        type: 'customer_service',
        provider: 'openai',
        model: '',
      })
      onSuccess()
    },
```

Trocar o `canSubmit` para usar `discovery.models`:

```tsx
  const canSubmit =
    !!formData.name &&
    !!formData.model &&
    (discovery.models.length === 0 || discovery.models.includes(formData.model)) &&
    !missingCredential
```

(Mantenha `buildCreatePayload`, `missingCredential` e `handleSubmit` inalterados; o payload custom continua enviando `custom_api_key: typedToken`, ou seja `''` sem token.)

- [ ] **Step 5: Substituir o JSX dos campos de IA**

Substituir o bloco JSX que vai do `<div className="grid gap-2">` do Provedor de IA (após o campo Tipo do Bot) até o fechamento do `<div className="grid gap-2">` do Modelo por:

```tsx
            <BotModelFields
              providers={providers}
              provider={formData.provider}
              onProviderChange={handleProviderChange}
              customBaseUrl={formData.custom_base_url ?? ''}
              onCustomBaseUrlChange={handleCustomBaseUrlChange}
              customApiStyle={formData.custom_api_style ?? 'responses'}
              onCustomApiStyleChange={handleCustomApiStyleChange}
              token={token}
              onTokenChange={handleTokenChange}
              models={discovery.models}
              model={formData.model}
              onModelChange={(model) => setFormData((prev) => ({ ...prev, model }))}
              modelsLoading={discovery.loading}
              onViewModels={handleViewModels}
            />
```

(Os campos Nome do Bot e Tipo do Bot antes, e o `DialogFooter` depois, permanecem como estão.)

- [ ] **Step 6: Rodar as verificações**

Run (na raiz): `Test-TaskTypes 'src/app/(dashboard)/bots/page.tsx'`
Expected: `TSC src/app/(dashboard)/bots/page.tsx OK`.

Run (em `web/admin`): `npx playwright test e2e/bots-custom.spec.ts -g "create dialog"`
Expected: PASS (todos os testes do bloco `create dialog`).

---

### Task 10: `bots/[id]/page.tsx` — edição com hook, campos compartilhados e `tokenless` derivado

**Depends on:** [1, 7, 8]

**Files:**
- Modify: `web/admin/src/app/(dashboard)/bots/[id]/page.tsx`

**Verify:** na raiz, `Test-TaskTypes 'src/app/(dashboard)/bots/[id]/page.tsx'` — esperado `TSC src/app/(dashboard)/bots/[id]/page.tsx OK`; em `web/admin`, `npx playwright test e2e/bots-custom.spec.ts -g "edit detail|normalization parity"` — esperado PASS.

**Commit (controller only):** o implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/app/(dashboard)/bots/[id]/page.tsx` após o retorno do implementador. Antes do commit o controlador roda `code-review-graph update`.

**Interfaces:**
- Consumes: `useBotModelDiscovery` (incluindo `invalidateDiscovery`) e `BotModelFields` (Tasks 7 e 8); i18n das Tasks 2, 3 e 5.
- Produces: página sem `useEffect` de auto-load, sem `handleValidate`/[Validar] e sem switch "Endpoint sem autenticação"; `customTokenless` derivado de `clearCustomToken || customDestinationChanged && !customToken`; botão "Limpar token do bot" só quando `savedCustomToken && !customTokenless && !customDestinationChanged`; `handleViewModels` envia `botId` (sempre no custom; não-custom só sem token digitado, via hook), `base_url`/`api_style`/`tokenless` no custom e token mascarado (`__redacted__` → vazio); save inalterado em estrutura (usa `customTokenless` derivado, `tokenless: true`/`custom_api_key`/`custom_api_key_revision`); `onSuccess` do hook atualiza `selectedModel` e, no custom, `pendingStyleValidation`/`validatedProbeKey`/`probeSnapshots` com os valores do clique; hook instanciado antes de `modelOptions`/`validModel`, que passam a ler `discovery.models` (preservando o fallback do modelo salvo e o gating); `resetModelDraft` chama `discovery.invalidateDiscovery()`; `handleTokenChange` só cancela `clearCustomToken`/`clearProviderToken` quando o texto digitado é uma credencial efetiva (trim não vazio e, no custom, diferente de `__redacted__`); `customApiStyleLegacyNote` só é verdadeiro para bot originalmente `custom` sem estilo persistido (`bot.provider === 'custom' && !hasSavedCustomApiStyle`).

- [ ] **Step 1: Baseline**

Run (em `web/admin`): `npx playwright test e2e/bots-custom.spec.ts -g "edit detail|normalization parity" --max-failures=1`
Expected: FALHAR (ainda há [Validar], switch e auto-load).

- [ ] **Step 2: Ajustar imports**

- Trocar `import { useState, useRef, useEffect, type ReactNode } from 'react'` por `import { useState, type ReactNode } from 'react'`.
- Remover `import { CustomApiStyleField } from '@/components/custom-api-style-field'`, `import { ProviderTokenField } from '@/components/provider-token-field'`, `import { ModelCombobox } from '@/components/model-combobox'` e `import { Switch } from '@/components/ui/switch'`.
- Adicionar `import { BotModelFields } from '@/components/bot-model-fields'` e `import { useBotModelDiscovery } from '@/hooks/use-bot-model-discovery'`.
- Remover `AIProviderValidateResponse` da lista de imports de `@/types` (manter `AIProvider`, `AIProviderInfo`, `CustomAPIStyle`, `UpdateBotInput` etc.).

- [ ] **Step 3: Substituir o estado de discovery/token**

Substituir o bloco de `selectedProvider`/`token`/`customTokenless`/`clearProviderToken`/`models`/`modelsLoading`/`validating`/`selectedModel`/`modelsRequestRef` e o `clearDiscovery` local por:

```tsx
  const [selectedProvider, setSelectedProvider] = useState<AIProvider | null>(null)
  // Write-only token: never prefilled with a saved token (the API only ever
  // returns it redacted); empty keeps the stored credential on the same
  // custom destination (or uses the global/env credential otherwise).
  const [token, setToken] = useState('')
  // Pending "remove bot token": non-custom sends clear_provider_api_key;
  // custom switches the endpoint to tokenless on validation and save.
  const [clearProviderToken, setClearProviderToken] = useState(false)
  const [clearCustomToken, setClearCustomToken] = useState(false)
  // null = untouched (the bot's saved model is selected); '' = user cleared
  // it; anything else = a model picked from the list.
  const [selectedModel, setSelectedModel] = useState<string | null>(null)

  // Local state for editing
  const [config, setConfig] = useState<Partial<BotConfig>>({})
  const [pendingStyleValidation, setPendingStyleValidation] = useState(false)
  const [validatedProbeKey, setValidatedProbeKey] = useState<string | null>(null)
  const [probeSnapshots, setProbeSnapshots] = useState<EndpointSnapshot | null>(null)
```

- [ ] **Step 4: Derivar `customTokenless` e ajustar o probe key/botão limpar**

Substituir o trecho de `currentCustomBaseUrlRaw` até `const currentProbeKey = JSON.stringify([...])` por:

```tsx
  const currentCustomBaseUrlRaw = (config.custom_base_url ?? savedCustomBaseUrlRaw).trim()
  const currentCustomBaseUrlKey =
    normalizeBaseUrl(currentCustomBaseUrlRaw) || currentCustomBaseUrlRaw
  const savedCustomBaseUrlKey = savedCustomBaseUrl || savedCustomBaseUrlRaw.trim()
  const customDestinationChanged = currentCustomBaseUrlKey !== savedCustomBaseUrlKey
  // The backend PUT treats the reserved redaction marker as "keep the stored
  // token"; never probe or save it as a literal credential.
  const customToken = token.trim() === '__redacted__' ? '' : token.trim()
  // Custom empty token: the stored token is preserved only for the same
  // destination. A new destination or "Remove bot token" runs tokenless; a
  // typed token always wins and cancels the tokenless mode.
  const customTokenless =
    activeProvider === 'custom' &&
    !customToken &&
    (clearCustomToken || customDestinationChanged)
  // An unprobed draft may keep the persisted model and credential, but not
  // silently move them to a different destination. In keep-stored mode the
  // key also carries the loaded credential revision; a typed token or
  // tokenless is its own credential and needs no revision binding.
  const savedProbeKey = JSON.stringify([
    savedCustomBaseUrlKey, '', false, savedCustomApiStyle,
    savedCustomApiKeyRevision,
  ])
  const currentProbeKey = JSON.stringify([
    currentCustomBaseUrlKey,
    customToken,
    customTokenless,
    activeCustomApiStyle,
    customToken === '' && !customTokenless ? savedCustomApiKeyRevision : 0,
  ])
```

Trocar `canClearSavedToken` por:

```tsx
  const canClearSavedToken =
    activeProvider === 'custom'
      ? savedCustomToken && !customTokenless && !customDestinationChanged
      : hasOwnToken
```

Logo após `const hasSavedCustomApiStyle = Boolean(bot?.config?.custom_api_style)`, adicionar a flag da nota de compatibilidade:

```tsx
  // Legacy compatibility note only applies to bots originally saved as custom
  // without an API style; a converted non-custom bot must show the normal help.
  const customApiStyleLegacyNote = bot?.provider === 'custom' && !hasSavedCustomApiStyle
```

- [ ] **Step 5: Instanciar o hook antes de `modelOptions`/`validModel` e remover o auto-load**

Remover `const loadedBotId = bot?.id` e todo o `useEffect` de auto-load (do comentário `// Silent auto-load...` até `}, [loadedBotId, activeProvider])`).

Inserir o hook logo APÓS `const styleNeedsValidation = ...` e ANTES de `const modelOptions = ...` (todas as variáveis usadas pelos callbacks — `activeProvider`, `currentProbeKey`, `savedCustomBaseUrlRaw`, `savedCustomApiStyleRaw`, `savedCustomApiKeyRevision` — já estão definidas nesse ponto):

```tsx
  const discovery = useBotModelDiscovery({
    onSuccess: (list) => {
      // A picked model not served by the current list is dropped; the
      // untouched state (null) keeps the bot's saved model selected and the
      // saved model stays offered through modelOptions.
      setSelectedModel((prev) => (prev !== null && !list.includes(prev) ? null : prev))
      if (activeProvider === 'custom') {
        setPendingStyleValidation(true)
        setValidatedProbeKey(currentProbeKey)
        setProbeSnapshots({
          baseUrlRaw: savedCustomBaseUrlRaw,
          apiStyleRaw: savedCustomApiStyleRaw,
          apiKeyRevision: savedCustomApiKeyRevision,
        })
      }
    },
    onError: () => {
      setSelectedModel(null)
      setValidatedProbeKey(null)
      setProbeSnapshots(null)
    },
    onClear: () => {
      setSelectedModel(null)
      setValidatedProbeKey(null)
      setProbeSnapshots(null)
    },
  })
```

Substituir `modelOptions` e `validModel` (que antes liam o estado removido `models`) por:

```tsx
  const modelOptions =
    bot && activeProvider === bot.provider && bot.model && !discovery.models.includes(bot.model)
      ? [bot.model, ...discovery.models]
      : discovery.models
  const validModel =
    activeModel !== '' && (discovery.models.includes(activeModel) || activeModel === savedModel)
```

- [ ] **Step 6: Ajustar `resetModelDraft`**

Trocar `setCustomTokenless(false)` por `setClearCustomToken(false)`, invalidar requisições pendentes de discovery (`discovery.invalidateDiscovery()`) e atualizar o comentário:

```tsx
  const resetModelDraft = () => {
    // Invalidate in-flight discovery so a late answer cannot restore models,
    // snapshots or emit a toast after the reset; the listed models stay and
    // are refreshed on demand by [View models].
    discovery.invalidateDiscovery()
    setSelectedProvider(null)
    setSelectedModel(null)
    setToken('')
    setClearProviderToken(false)
    setClearCustomToken(false)
    setPendingStyleValidation(false)
    setValidatedProbeKey(null)
    setProbeSnapshots(null)
  }
```

- [ ] **Step 7: Substituir `handleValidate` por handlers compartilhados e ajustar `handleClearSavedToken`**

Remover `handleValidate` e inserir os handlers abaixo antes de `handleClearSavedToken`:

```tsx
  // [View models] is the single validation/listing action: the shared hook
  // builds the request, guards stale responses and shows the error toast.
  const handleViewModels = () => {
    if (!bot) return
    void discovery.discoverModels({
      provider: activeProvider,
      token: activeProvider === 'custom' ? customToken : token,
      botId,
      baseUrl: currentCustomBaseUrlRaw,
      apiStyle: activeCustomApiStyle,
      tokenless: customTokenless,
    })
  }

  const handleProviderChange = (value: AIProvider) => {
    if (value === 'custom' || activeProvider === 'custom') {
      setPendingStyleValidation(true)
      setValidatedProbeKey(null)
    }
    if (value === 'custom') {
      // Returning to custom restores a persisted custom style; a new custom
      // endpoint (no saved style) starts at the default Responses.
      setConfig((prev) => {
        const next = { ...prev }
        if (bot?.provider === 'custom' && bot.config?.custom_api_style) {
          delete next.custom_api_style
        } else {
          next.custom_api_style = bot?.config?.custom_api_style ?? 'responses'
        }
        return next
      })
    }
    setSelectedProvider(value)
    // Switching provider clears the typed token, pending clear/no-auth flags,
    // the listed models and the selection; the previous provider's stored
    // token is not inherited (the backend clears it on save).
    setToken('')
    setClearProviderToken(false)
    setClearCustomToken(false)
    discovery.clearDiscovery()
    setHasChanges(true)
  }

  const handleCustomApiStyleChange = (style: CustomAPIStyle) => {
    discovery.clearDiscovery()
    setConfig({ ...config, custom_api_style: style })
    setPendingStyleValidation(true)
    setValidatedProbeKey(null)
    setHasChanges(true)
  }

  const handleCustomBaseUrlChange = (value: string) => {
    discovery.clearDiscovery()
    setConfig({ ...config, custom_base_url: value })
    setHasChanges(true)
  }

  const handleTokenChange = (value: string) => {
    setToken(value)
    // Only an effective credential replaces a pending clear/tokenless mode:
    // whitespace (trim empty) and the custom redaction marker keep the clear.
    const typed = activeProvider === 'custom'
      ? (value.trim() === '__redacted__' ? '' : value.trim())
      : value.trim()
    if (typed) {
      setClearProviderToken(false)
      setClearCustomToken(false)
    }
    discovery.clearDiscovery()
    setHasChanges(true)
  }
```

E ajustar `handleClearSavedToken`:

```tsx
  // Clearing a stored token: non-custom sends clear_provider_api_key on the
  // update; custom has no such flag, so clearing switches the endpoint to
  // tokenless, the existing contract.
  const handleClearSavedToken = () => {
    if (activeProvider === 'custom') {
      setClearCustomToken(true)
    } else {
      setClearProviderToken(true)
    }
    setToken('')
    discovery.clearDiscovery()
    setHasChanges(true)
  }
```

(`handleSave` permanece igual: `customTokenless`, `customToken`, `custom_api_key_revision` e os snapshots já são usados como antes; agora `customTokenless` é derivado.)

- [ ] **Step 8: Substituir o JSX dos campos de IA pelo componente compartilhado**

No `TabsContent value="general"`, substituir o bloco JSX que vai do `<div className="space-y-2">` do Provedor de IA (logo após `<CardContent className="space-y-6">`) até o fechamento do `<div className="space-y-2">` do Modelo (antes do bloco de Temperatura) por:

```tsx
                <BotModelFields
                  providers={providers}
                  provider={activeProvider}
                  onProviderChange={handleProviderChange}
                  customBaseUrl={config.custom_base_url ?? bot.config?.custom_base_url ?? ''}
                  onCustomBaseUrlChange={handleCustomBaseUrlChange}
                  customApiStyle={activeCustomApiStyle}
                  onCustomApiStyleChange={handleCustomApiStyleChange}
                  customApiStyleLegacyNote={customApiStyleLegacyNote}
                  token={token}
                  onTokenChange={handleTokenChange}
                  tokenStatusText={tokenStatusText}
                  onClearSavedToken={canClearSavedToken ? handleClearSavedToken : undefined}
                  clearSavedTokenLabel={tBots('clearBotToken')}
                  models={modelOptions}
                  model={activeModel}
                  onModelChange={(model) => {
                    setSelectedModel(model)
                    setHasChanges(true)
                  }}
                  modelsLoading={discovery.loading}
                  onViewModels={handleViewModels}
                />
```

(O bloco de Temperatura, `maxTokens`, `confidenceThreshold` e as demais abas ficam inalterados.)

- [ ] **Step 9: Rodar as verificações**

Run (na raiz): `Test-TaskTypes 'src/app/(dashboard)/bots/[id]/page.tsx'`
Expected: `TSC src/app/(dashboard)/bots/[id]/page.tsx OK`.

Run (em `web/admin`): `npx playwright test e2e/bots-custom.spec.ts -g "edit detail|normalization parity"`
Expected: PASS.

---

## Critérios de aceite da spec

- [ ] **R1** — `CreateBotDialog` e a página de edição usam os mesmos componentes (`BotModelFields`, `useBotModelDiscovery`); nenhuma das telas duplica markup/labels/hints do bloco de IA, montagem do request, guarda de resposta obsoleta, loading ou toast de erro.
- [ ] **R1** — Ordem e conteúdo dos campos idênticos nas duas telas: Provedor de IA; Padrão da API (somente custom; default Responses em custom novo/sem estilo salvo; legado persistido mantém Chat Completions + nota de compatibilidade apenas para bot originalmente `custom` sem estilo persistido — bot convertido mostra a ajuda normal); URL base (custom, placeholder `https://api.exemplo.com/v1`); Token do provedor; Modelo com [Ver modelos] à direita na mesma linha.
- [ ] **R1** — `ProviderTokenField`: botão [Validar] só renderiza com `onValidate`; `AIProvidersSettings` inalterada e com [Validar] funcional comprovado por `e2e/ai-providers-settings.spec.ts` (botão visível, `POST /ai/providers/openai/validate` com `{ api_key }` e toasts de sucesso/erro); label único "Token do provedor (opcional)" para `credential_policy === 'optional'` e "Token do provedor" para obrigatórios; sem badge `opcional`; props órfãs removidas (`optional`, `optionalLabel`, `validateDisabled`, `disabled`).
- [ ] **R1** — Troca de provedor limpa token digitado, modelos/seleção, flags de clear/sem-auth e invalida requisições em voo; entrar/sair de custom invalida o probe da edição.
- [ ] **R2** — Switch "Endpoint sem autenticação" removido da edição; "Limpar token do bot" permanece quando aplicável; criação sem token = endpoint sem auth (`custom_api_key: ''`); edição mesma URL + token vazio = preserva token (`bot_id` na validação, `custom_api_key_revision` no save); edição URL alterada + token vazio = `tokenless: true` na validação e no save; "Limpar token do bot" (custom) = `tokenless: true`; token digitado sempre vence (`api_key`, cancela clear/tokenless) somente quando é credencial efetiva (espaços e `__redacted__` no custom mantêm a limpeza/tokenless); não-custom mantém `bot_id` na validação sem token, `clear_provider_api_key: true` ao salvar após limpar e cancelamento da limpeza por token digitado (`provider_api_key`).
- [ ] **R3** — [Validar] e auto-load removidos das duas telas; lista começa vazia até o clique em [Ver modelos]; botão outline à direita do Modelo, loading/desabilitado e sem dupla requisição; request via `api.post` conforme R3; sucesso sem toast; criação mantém seleção só se ainda listada; edição derruba só escolha pendente que saiu da lista e preserva `modelOptions` (modelo salvo sempre ofertado); edição custom marca `pendingStyleValidation`/`validatedProbeKey` e captura `probeSnapshots`; mudanças limpam lista/seleção e incrementam geração; gating de save preservado; fechar o modal, desmontar a tela ou salvar (`resetModelDraft`) invalida requisições pendentes sem restaurar modelos/snapshots nem emitir toast.
- [ ] **R4** — Falha do [Ver modelos] limpa lista/seleção, encerra loading e mostra toast `variant: 'error'` com título `bots.modelsFetchFailed` e descrição = mensagem pública do backend ou `bots.modelsFetchErrorHint`; respostas obsoletas nunca emitem toast nem alteram estado/loading; todas as chaves novas nos três locales; `providerTokenOptional` removida; `validate`/`validating`/`tokenAccepted`/`tokenRejected` mantidas para `ProviderTokenField`/`AIProvidersSettings`.
- [ ] Backend Go, `e2e/settings.spec.ts` e demais campos dos formulários de bot fora do escopo ficam inalterados.

## Testes

- `web/admin/e2e/bots-custom.spec.ts` atualizado na Task 1 (baseline vermelho contra o código original):
  - criação: labels obrigatório/opcional, ausência de badge/Validate, [Ver models] ao lado do Modelo, sem auto-load, payload custom com token, payload custom sem token (`custom_api_key: ''`), troca de estilo limpa lista, seleção mantida só se listada, loading/duplo clique, toast de erro com `invalid base_url`, fallback sem mensagem, resposta obsoleta ignorada, fechamento do modal com requisição pendente invalidando a resposta;
  - edição: sem auto-load (nem `/validate` nem `/ai/custom-models`), corpo de validação (`bot_id`/`api_key`/`tokenless`/`base_url`/`api_style`), URL nova + token vazio → `tokenless: true` na validação e save, URL igual + token vazio → `bot_id` + revisão, "Remove bot token" → `tokenless: true`, lista vazia com `tokenless` + `bot_id`, espaços/`__redacted__` após limpar mantêm tokenless e token digitado cancela a limpeza, não-custom com `bot_id`, `clear_provider_api_key: true` e cancelamento da limpeza por token digitado, marcador `__redacted__` nunca vira `api_key`, ausência do switch, modelo salvo ofertado, falha limpa lista/seleção, toast com mensagem do backend, salvar com requisição pendente invalida a resposta, snapshots/409, reconversão, conversão (default Responses, sem nota de legado ao escolher Chat Completions), lista vazia, re-bloqueio de save, parcial, revisão obsoleta, normalização.
- `web/admin/e2e/ai-providers-settings.spec.ts` (Task 4, criado após o vermelho da Task 1 e antes da Task 6): acessa `/settings` → "AI Providers", comprova o campo de token, o botão `Validate`, o request `POST /ai/providers/openai/validate` com `{ api_key }` e os toasts de sucesso/erro; baseline verde e reexecutado após a Task 6.
- `web/admin/e2e/settings.spec.ts` permanece inalterado e deve continuar passando.
- `web/admin/e2e/bots.spec.ts` não é editado e deve continuar passando na suíte completa.
- Gate final (controller, após as Tasks 1–10 aprovadas e commitadas, com `code-review-graph update` antes de cada commit):
  - `cd web/admin; npx tsc --noEmit` — exit 0;
  - `$env:NEXT_PUBLIC_API_URL='http://localhost:8081/api/v1'; $env:NEXT_PUBLIC_WS_URL='ws://localhost:8081/api/v1/ws'; cd web/admin; npm run build` — exit 0;
  - `cd web/admin; npx playwright test e2e/bots-custom.spec.ts e2e/ai-providers-settings.spec.ts e2e/settings.spec.ts` — todos verdes;
  - `git diff --exit-code origin/main -- web/admin/e2e/settings.spec.ts` (na raiz) — exit 0 (arquivo inalterado);
  - `cd web/admin; npx playwright test` — suíte completa verde;
  - `node -e` de paridade dos locales (`bots.*` com mesmas chaves em pt-BR/en/es).

## Riscos

- **Estilo padrão ao entrar em custom na edição (Decisão 4, aprovada):** a spec (R1 item 2) diz "default `responses` em custom novo/sem estilo salvo" e "ao entrar em `custom`, define o estilo padrão". O plano aplica Responses ao converter um bot não-custom sem estilo salvo e mantém Chat Completions + nota de compatibilidade ao abrir um bot custom legado sem estilo; a nota é restrita a `bot.provider === 'custom' && !hasSavedCustomApiStyle`, então um bot OpenAI convertido que escolhe Chat Completions exibe `Calls POST /chat/completions`, nunca a nota de legado (coberto no teste de conversão).
- **Mudança de comportamento intencional da R2:** na edição, alterar a URL com token vazio agora envia `tokenless: true` (antes enviava `bot_id` sem token e o backend respondia 400 "base_url differs..."). Os testes foram atualizados para o novo contrato; o backend já aceita `tokenless` no validate e no PUT.
- **Limpeza preservada com texto não efetivo:** digitar apenas espaços (ou `__redacted__` no custom) após "Limpar token do bot" mantém a flag de limpeza/tokenless; só uma credencial efetivamente preenchida cancela `clearCustomToken`/`clearProviderToken`. Coberto nos testes de custom e não-custom.
- **Requisições pendentes após fechar/desmontar/salvar:** o hook invalida a geração no cleanup de unmount e via `invalidateDiscovery`; o modal limpa no efeito de `open=false` e a edição invalida em `resetModelDraft`. Coberto por testes de fechamento do modal e de save com request pendente; o toast global não é emitido por respostas descartadas.
- **Placeholder do token unificado (decisão aprovada):** a edição passa a exibir `type to set/update` (via `settings.aiProviders.tokenPlaceholderSet`) em vez de "Deixe em branco para manter o token atual"; `bots.detail.customApiKeyKeepPlaceholder` é removida. Se algum fluxo externo depender do texto antigo, é só manter a chave, mas os e2e já usam o novo placeholder.
- **Erro sem mensagem do backend (decisão aprovada):** o hook não usa o texto sintetizado `API Error: <status>` do `ApiError` e cai no fallback traduzido; cobre rede/timeout (`TypeError`) e envelopes sem `error.message`.
- **Settings [Validate] fora do `settings.spec.ts`:** o `settings.spec.ts` existente só cobre perfil/navegação; a regressão do botão [Validar] em `AIProvidersSettings` fica em `e2e/ai-providers-settings.spec.ts` (Task 4), executada antes e depois da Task 6 e no gate.
- **Ordem de commits intermediária:** as Tasks 6, 9 e 10 quebram temporariamente o type-check global até a outra tela ser atualizada (por isso `Test-TaskTypes` tolera diagnósticos em outros arquivos); o `npx tsc --noEmit` global só é exigido no gate final.
- **Testes e2e com espera negativa:** as asserções de "nenhuma requisição/toast" usam `waitForTimeout(250)` após a UI estabilizar; são pequenas e determinísticas com os mocks locais, mas podem precisar de ajuste se o dev server estiver lento numa máquina específica.
- **Sem runner unitário no `web/admin`:** a cobertura de UI é o Playwright; o hook e o componente são exercitados via e2e (paridade, loading/lastre, toast/fallback). `npm run build` cobre o TypeScript estrito.

## Handoff

**Plan complete and saved to `docs/superpowers/2026-12-21-113715-bot-view-models/plano-bot-view-models.md`. Execution will be Subagent-Driven: one fresh subagent per task, each dispatched the moment its `Depends on:` tasks are approved and committed and its files are free — no phase barriers, maximum parallelism, review after every task.**

- **REQUIRED SUB-SKILL:** Use superpowers:subagent-driven-development
- Ordem de despacho (grafo de dependências): Task 1 imediatamente (única da Fase 1; o baseline vermelho é registrado contra o código original antes de qualquer mudança); após Task 1 aprovada e commitada, Tasks 2, 3 e 4 (Fase 2); após as dependências de cada uma, Tasks 5 e 6 (Fase 3); depois Tasks 7 e 8 (Fase 4); por fim Tasks 9 e 10 (Fase 5). Nenhuma fase é barreira: cada task sai assim que seus `Depends on:` estão aprovados/commitados e seus arquivos livres.
- O controlador commita apenas o arquivo de cada task após aprovação, rodando `code-review-graph update` antes de cada commit.
