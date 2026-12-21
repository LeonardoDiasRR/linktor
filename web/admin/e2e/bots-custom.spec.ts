import { test, expect, type Page, type Route, type Locator } from '@playwright/test'
import type { Bot } from '../src/types'
import { setupAuth } from './helpers'

// "Modelo custom por bot": the admin lets a bot point at an operator-owned
// OpenAI-compatible endpoint. Discovery and validation both use
// POST /ai/providers/:provider/validate; requests carrying api_style are the
// explicit [Validar] clicks (captured), while auto-load requests (no api_style)
// answer with no models so each test only sees explicit validation.
// The create dialog sends the trimmed input verbatim; the backend normalizes
// it before storing. The detail page sends the trimmed raw URL on [Validar]
// and the normalized form on save (PUT /bots/:id).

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

// Minimal mirror of the real handler's rejection rules (the handler runs
// egress.NormalizeBaseURL on base_url and answers 400 before any upstream
// call): query, fragment, userinfo and '..' segments (raw or %2E-encoded).
function backendWouldReject(raw: string): boolean {
  if (raw.includes('?') || raw.includes('#')) return true
  const authority = raw.slice(raw.indexOf('://') + 3).split(/[/?#]/)[0]
  if (authority.includes('@')) return true
  return /(^|\/)(\.\.|%2e%2e)(\/|$)/i.test(raw)
}

async function mockValidate(page: Page, captures: Body[], all?: Body[], savedBaseUrl?: string) {
  await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
    const body = JSON.parse(route.request().postData() ?? '{}') as Body
    if (all) all.push(body)
    if (!('api_style' in body)) {
      // Silent auto-load: no style yet, no models so tests stay deterministic.
      await fulfillJson(route, { success: true, data: { provider: 'custom', models: [] } })
      return
    }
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
  // Silent discovery for custom bots (GET /models, no inference probe).
  await page.route('**/api/v1/ai/custom-models', (route) =>
    fulfillJson(route, { success: true, data: { models: [] } }),
  )
  await page.route('**/api/v1/bots/bot-1', async (route) => {
    if (route.request().method() === 'PUT') {
      caps.botPuts.push(JSON.parse(route.request().postData() ?? '{}'))
    }
    await fulfillJson(route, { success: true, data: bot })
  })
  await page.route('**/api/v1/bots/bot-1/config', async (route) => {
    caps.configPuts.push(JSON.parse(route.request().postData() ?? '{}'))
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
const detailTokenInput = (page: Page) => page.getByPlaceholder('Leave blank to keep the current token')
const validateButton = (page: Page) => page.getByRole('button', { name: 'Validate' })
const saveChangesButton = (page: Page) => page.getByRole('button', { name: 'Save Changes' })

async function selectModel(page: Page, trigger: Locator, model = 'modelo-1') {
  await trigger.click()
  await page.getByRole('option', { name: model, exact: true }).click()
}

test.describe('Bots — custom provider', () => {
  test.beforeEach(async ({ page }) => {
    await setupAuth(page)
    await mockProviders(page)
  })

  test.describe('create dialog', () => {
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

    test('shows the API style only for custom, defaults to Chat Completions and navigates by keyboard', async ({ page }) => {
      const dialog = await openCreateDialog(page)
      await expect(apiStyleGroup(dialog)).toHaveCount(0)

      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await expect(apiStyleGroup(dialog)).toBeVisible()
      await expect(dialog.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')
      await expect(dialog.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'false')

      // Click changes the selection (visible label of the Radix radio item).
      await dialog.getByText('Responses', { exact: true }).click()
      await expect(dialog.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')

      await pickProvider(page, dialog, 'Custom', 'OpenAI')
      await expect(apiStyleGroup(dialog)).toHaveCount(0)

      // Switching back to custom resets the style to Chat Completions.
      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await expect(dialog.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')

      // Radix RadioGroup: Tab from the provider trigger focuses the checked
      // radio (visible focus ring on the label) and ArrowRight selects Responses.
      await dialog.getByRole('combobox').filter({ hasText: /^Custom$/ }).focus()
      await page.keyboard.press('Tab')
      await expect(dialog.getByRole('radio', { name: 'Chat Completions' })).toBeFocused()
      const chatLabel = dialog.locator('label').filter({ hasText: 'Chat Completions' })
      await expect(chatLabel).toHaveClass(/focus-within:ring-2/)
      await page.keyboard.press('ArrowRight')
      await expect(dialog.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      await expect(dialog.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'false')
    })

    test('discovers models and posts the custom create payload', async ({ page }) => {
      const discovery: Body[] = []
      const created: Body[] = []
      await page.route('**/api/v1/bots', async (route) => {
        if (route.request().method() === 'POST') {
          created.push(JSON.parse(route.request().postData() ?? '{}'))
          await fulfillJson(route, { success: true, data: customBot('https://api.exemplo.com/v1') }, 201)
          return
        }
        await fulfillJson(route, {
          success: true,
          data: { data: [], total: 0, page: 1, per_page: 20, total_pages: 0 },
        })
      })
      await mockValidate(page, discovery)

      const dialog = await openCreateDialog(page)
      await dialog.locator('#name').fill('Bot Custom Novo')
      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await dialog.locator('#custom-base-url').fill('https://api.exemplo.com/v1/')
      await dialog.getByPlaceholder('type to set/update').fill('nk-token-4')
      await dialog.getByRole('button', { name: 'Validate' }).click()

      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery).toEqual([
        { base_url: 'https://api.exemplo.com/v1/', api_key: 'nk-token-4', api_style: 'chat_completions' },
      ])
      await selectModel(page, modelTrigger(dialog))
      await expect(dialog.getByRole('button', { name: 'modelo-1' })).toBeVisible()
      await dialog.getByRole('button', { name: 'Create Bot' }).click()
      await expect(created).toEqual([
        {
          name: 'Bot Custom Novo',
          type: 'customer_service',
          provider: 'custom',
          model: 'modelo-1',
          custom_base_url: 'https://api.exemplo.com/v1/',
          custom_api_key: 'nk-token-4',
          custom_api_style: 'chat_completions',
        },
      ])
      await expect(page.getByRole('dialog')).toHaveCount(0)
    })

    test('changing the API style clears models and validates the chosen style', async ({ page }) => {
      const discovery: Body[] = []
      const created: Body[] = []
      await page.route('**/api/v1/bots', async (route) => {
        if (route.request().method() === 'POST') {
          created.push(JSON.parse(route.request().postData() ?? '{}'))
          await fulfillJson(route, { success: true, data: customBot('https://api.exemplo.com/v1', 'responses') }, 201)
          return
        }
        await fulfillJson(route, {
          success: true,
          data: { data: [], total: 0, page: 1, per_page: 20, total_pages: 0 },
        })
      })
      await mockValidate(page, discovery)

      const dialog = await openCreateDialog(page)
      await dialog.locator('#name').fill('Bot Custom Novo')
      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await dialog.locator('#custom-base-url').fill('https://api.exemplo.com/v1')
      await dialog.getByPlaceholder('type to set/update').fill('nk-token-5')
      await dialog.getByRole('button', { name: 'Validate' }).click()
      await selectModel(page, modelTrigger(dialog))
      await expect(dialog.getByRole('button', { name: 'modelo-1' })).toBeVisible()

      await dialog.getByText('Responses', { exact: true }).click()
      // Changing the style clears both the listed models and the selection.
      await expect(dialog.getByRole('button', { name: 'Select a model' })).toBeVisible()
      await modelTrigger(dialog).click()
      await expect(page.getByText('No models found')).toBeVisible()
      await page.keyboard.press('Escape')

      await dialog.getByRole('button', { name: 'Validate' }).click()
      await expect.poll(() => discovery.length).toBe(2)
      expect(discovery[1]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        api_key: 'nk-token-5',
        api_style: 'responses',
      })
      await selectModel(page, modelTrigger(dialog))
      await dialog.getByRole('button', { name: 'Create Bot' }).click()
      await expect(created).toHaveLength(1)
      expect(created[0]).toMatchObject({
        provider: 'custom',
        model: 'modelo-1',
        custom_api_style: 'responses',
      })
    })

    test('rejects invalid URLs and never creates the bot', async ({ page }) => {
      const discovery: Body[] = []
      const created: Body[] = []
      await page.route('**/api/v1/bots', async (route) => {
        if (route.request().method() === 'POST') {
          created.push(JSON.parse(route.request().postData() ?? '{}'))
        }
        await fulfillJson(route, {
          success: true,
          data: { data: [], total: 0, page: 1, per_page: 20, total_pages: 0 },
        })
      })
      await mockValidate(page, discovery)

      const dialog = await openCreateDialog(page)
      await dialog.locator('#name').fill('Bot Custom Novo')
      await pickProvider(page, dialog, 'OpenAI', 'Custom')

      const backendRejected = ['https://api.exemplo.com/v1?trace=1', 'https://api.exemplo.com/v1#frag']
      for (const [i, bad] of backendRejected.entries()) {
        await dialog.locator('#custom-base-url').fill(bad)
        await dialog.getByRole('button', { name: 'Validate' }).click()
        await expect.poll(() => discovery.length).toBe(i + 1)
        await expect(page.getByText('Token not accepted by the provider').first()).toBeVisible()
      }
      expect(discovery).toEqual(
        backendRejected.map((base_url) => ({ base_url, api_style: 'chat_completions' })),
      )

      await expect(dialog.getByRole('button', { name: 'Create Bot' })).toBeDisabled()
      expect(created).toHaveLength(0)
    })
  })

  test.describe('edit detail', () => {
    const maxTokensCases: { name: string; maxTokens?: number; expected: string }[] = [
      { name: 'zero', maxTokens: 0, expected: '64000' },
      { name: 'absent', expected: '64000' },
      { name: 'positive', maxTokens: 512, expected: '512' },
    ]
    for (const tc of maxTokensCases) {
      test(`displays ${tc.expected} for ${tc.name} max_tokens`, async ({ page }) => {
        const caps: DetailCaptures = { botPuts: [], configPuts: [] }
        const bot = customBot('https://api.exemplo.com/v1')
        if (tc.maxTokens === undefined) {
          delete (bot.config as Partial<Bot['config']>).max_tokens
        } else {
          bot.config.max_tokens = tc.maxTokens
        }
        await mockBotDetail(page, bot, caps)
        await openBotDetail(page)

        await expect(page.locator('input[type="number"]').first()).toHaveValue(tc.expected)
      })
    }

    test('clearing and typing a new max_tokens keeps editing and saves the override', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await openBotDetail(page)

      const maxTokens = page.locator('input[type="number"]').first()
      await expect(maxTokens).toHaveValue('1024')
      await maxTokens.fill('')
      await expect(maxTokens).toHaveValue('')
      await maxTokens.pressSequentially('512')
      await expect(maxTokens).toHaveValue('512')
      await expect(saveChangesButton(page)).toBeEnabled()
      await saveChangesButton(page).click()
      await expect.poll(() => caps.configPuts).toEqual([{ max_tokens: 512 }])
    })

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

      await page.getByText('Responses', { exact: true }).click()
      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      await expect(saveChangesButton(page)).toBeDisabled()

      await validateButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery).toEqual([
        { base_url: 'https://api.exemplo.com/v1', bot_id: 'bot-1', api_style: 'responses' },
      ])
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

    test('changed API style stays unsavable after a 502 probe and unlocks after a successful one', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        const body = JSON.parse(route.request().postData() ?? '{}') as Body
        if (!('api_style' in body)) {
          await fulfillJson(route, { success: true, data: { provider: 'custom', models: [] } })
          return
        }
        discovery.push(body)
        await fulfillJson(
          route,
          { success: false, error: { code: '502', message: 'custom endpoint returned an unexpected response' } },
          502,
        )
      })
      await openBotDetail(page)

      await page.getByText('Responses', { exact: true }).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(page.getByRole('button', { name: 'Test Bot' })).toBeEnabled()

      await validateButton(page).click()
      await expect(page.getByText('Token not accepted by the provider').first()).toBeVisible()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({ base_url: 'https://api.exemplo.com/v1', bot_id: 'bot-1', api_style: 'responses' })
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(page.getByRole('button', { name: 'Test Bot' })).toBeEnabled()
      expect(caps.botPuts).toHaveLength(0)
      expect(caps.configPuts).toHaveLength(0)
    })

    test('saved Responses bot loads Responses without the legacy note', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1', 'responses'), caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'false')
      await expect(page.getByText(/Bot saved without an API style/)).toHaveCount(0)
    })

    test('opening a custom bot discovers models without running the inference probe', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const probes: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await page.route('**/api/v1/ai/custom-models', async (route) => {
        discovery.push(JSON.parse(route.request().postData() ?? '{}') as Body)
        await fulfillJson(route, {
          success: true,
          data: { models: [{ id: 'modelo-1' }, { id: 'modelo-2' }] },
        })
      })
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        probes.push(JSON.parse(route.request().postData() ?? '{}') as Body)
        await fulfillJson(
          route,
          { success: false, error: { code: '502', message: 'custom endpoint returned an unexpected response' } },
          502,
        )
      })
      await openBotDetail(page)

      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery).toEqual([{ base_url: 'https://api.exemplo.com/v1', bot_id: 'bot-1' }])
      expect(probes).toHaveLength(0)
      // Discovery still populates the model list even if a probe would fail.
      await page.getByRole('button', { name: 'modelo-1' }).click()
      await expect(page.getByRole('option', { name: 'modelo-2', exact: true })).toBeVisible()
    })

    test('redaction marker is not a probe credential and cannot unlock save for a new destination', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const savedBaseUrl = 'https://api.exemplo.com/v1'
      await mockBotDetail(page, customBot(savedBaseUrl), caps)
      await mockValidate(page, discovery, undefined, savedBaseUrl)
      await openBotDetail(page)

      await detailUrlInput(page).fill('https://novo.exemplo.com/v2')
      await detailTokenInput(page).fill('__redacted__')
      await expect(saveChangesButton(page)).toBeDisabled()
      await validateButton(page).click()
      await expect(page.getByText('Token not accepted by the provider').first()).toBeVisible()
      await expect.poll(() => discovery.length).toBe(1)
      // Treated like the backend PUT: keep the stored token, so no literal
      // marker is sent and the stored token cannot validate the new host (400).
      expect(discovery[0]).toEqual({
        base_url: 'https://novo.exemplo.com/v2',
        bot_id: 'bot-1',
        api_style: 'chat_completions',
      })
      await expect(saveChangesButton(page)).toBeDisabled()
      expect(caps.botPuts).toHaveLength(0)

      // Back on the stored destination the marker validates the stored token
      // and the save echoes the revision instead of sending the marker.
      await detailUrlInput(page).fill(savedBaseUrl)
      await validateButton(page).click()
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
      await validateButton(page).click()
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
      await validateButton(page).click()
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
      await validateButton(page).click()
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
      const all: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1', 'responses'), caps)
      await mockValidate(page, discovery, all)
      await openBotDetail(page)

      await page.getByRole('combobox').filter({ hasText: 'Custom' }).click()
      await page.getByRole('option', { name: 'OpenAI', exact: true }).click()
      await page.getByRole('combobox').filter({ hasText: 'OpenAI' }).click()
      await page.getByRole('option', { name: 'Custom', exact: true }).click()

      // No automatic validation request when returning to custom: the custom
      // page open uses discovery-only /ai/custom-models, and only the switch
      // to OpenAI's auto-load hit /validate.
      await expect.poll(() => all.length).toBe(1)
      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      await expect(saveChangesButton(page)).toBeDisabled()

      await validateButton(page).click()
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

      await validateButton(page).click()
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
      await expect(validateButton(page)).toBeEnabled()
      await validateButton(page).click()
      await selectModel(page, page.getByRole('button', { name: 'modelo-1' }))
      await expect(discovery).toEqual([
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

    test('changed destination requires re-auth and sends the normalized URL', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await detailUrlInput(page).fill('https://novo.exemplo.com/v2')
      await detailTokenInput(page).fill('nk-token-2')
      await validateButton(page).click()
      await selectModel(page, page.getByRole('button', { name: 'modelo-1' }))
      await expect(discovery).toEqual([
        { base_url: 'https://novo.exemplo.com/v2', api_key: 'nk-token-2', bot_id: 'bot-1', api_style: 'chat_completions' },
      ])

      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(caps.botPuts).toEqual([
        {
          custom_base_url: 'https://novo.exemplo.com/v2',
          original_custom_base_url: 'https://api.exemplo.com/v1',
          original_custom_api_style: '',
          custom_api_key: 'nk-token-2',
        },
      ])
    })

    test('rejects URLs the backend refuses', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await detailUrlInput(page).fill('https://api.exemplo.com/v1?trace=1')
      await validateButton(page).click()
      await expect(page.getByText('Token not accepted by the provider').first()).toBeVisible()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery).toEqual([
        { base_url: 'https://api.exemplo.com/v1?trace=1', bot_id: 'bot-1', api_style: 'chat_completions' },
      ])
      expect(caps.botPuts).toHaveLength(0)
      expect(caps.configPuts).toHaveLength(0)
    })

    test('converts an openai bot to custom', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const all: Body[] = []
      await mockBotDetail(page, openaiBot, caps)
      await mockValidate(page, discovery, all)
      await openBotDetail(page)

      await page.getByRole('combobox').filter({ hasText: 'OpenAI' }).click()
      await page.getByRole('option', { name: 'Custom', exact: true }).click()
      await expect(page.getByRole('radiogroup', { name: 'API style' })).toBeVisible()
      await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')

      await detailUrlInput(page).fill('https://api.exemplo.com/v1/')
      await detailTokenInput(page).fill('nk-token-3')
      // Only the initial OpenAI auto-load ran; converting to custom has no
      // automatic validation request.
      await expect.poll(() => all.length).toBe(1)
      await expect(saveChangesButton(page)).toBeDisabled()

      await validateButton(page).click()
      await selectModel(page, page.getByRole('button', { name: 'Select a model' }))
      await expect(discovery).toEqual([
        { base_url: 'https://api.exemplo.com/v1/', api_key: 'nk-token-3', bot_id: 'bot-1', api_style: 'chat_completions' },
      ])

      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(caps.botPuts).toEqual([
        {
          provider: 'custom',
          model: 'modelo-1',
          custom_base_url: 'https://api.exemplo.com/v1',
          custom_api_style: 'chat_completions',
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

      await detailUrlInput(page).fill('https://api.exemplo.com/v1')
      await detailTokenInput(page).fill('nk-token-6')
      await validateButton(page).click()
      await selectModel(page, page.getByRole('button', { name: 'Select a model' }))
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery).toEqual([
        { base_url: 'https://api.exemplo.com/v1', api_key: 'nk-token-6', bot_id: 'bot-1', api_style: 'responses' },
      ])

      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(caps.botPuts).toEqual([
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

    test('empty model list still unlocks save after a successful validation', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        const body = JSON.parse(route.request().postData() ?? '{}') as Body
        if ('api_style' in body) discovery.push(body)
        await fulfillJson(route, { success: true, data: { provider: 'custom', models: [] } })
      })
      await openBotDetail(page)

      await page.getByText('Responses', { exact: true }).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await validateButton(page).click()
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

    test('editing URL before the first successful validation blocks save after 400 and editing inputs re-blocks save', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const savedBaseUrl = 'https://api.exemplo.com/v1'
      await mockBotDetail(page, customBot(savedBaseUrl), caps)
      await mockValidate(page, discovery, undefined, savedBaseUrl)
      await page.route('**/api/v1/ai/providers/custom/validate', async (route) => {
        const body = JSON.parse(route.request().postData() ?? '{}') as Body
        if ('api_style' in body) {
          await route.fallback()
          return
        }
        // Opening the bot must not supply a previous successful probe.
        await fulfillJson(route, { success: false, error: { code: '502', message: 'upstream unavailable' } }, 502)
      })
      await openBotDetail(page)

      // Change only the URL: neither the saved legacy style nor the provider
      // changes, and no successful validation precedes this edit.
      await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')
      expect(discovery).toHaveLength(0)
      await detailUrlInput(page).fill('https://api.exemplo.com/v2')
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(page.getByRole('button', { name: 'Test Bot' })).toBeEnabled()
      const rejection = page.waitForResponse((response) =>
        response.url().endsWith('/ai/providers/custom/validate') && response.status() === 400,
      )
      await validateButton(page).click()
      await rejection
      expect(discovery).toHaveLength(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v2',
        bot_id: 'bot-1',
        api_style: 'chat_completions',
      })
      await expect(page.getByText('Token not accepted by the provider').first()).toBeVisible()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(page.getByRole('button', { name: 'Test Bot' })).toBeEnabled()
      expect(caps.botPuts).toHaveLength(0)
      expect(caps.configPuts).toHaveLength(0)

      await detailTokenInput(page).fill('nk-token-7')
      await expect(saveChangesButton(page)).toBeDisabled()
      await validateButton(page).click()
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
      await validateButton(page).click()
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
      await validateButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        bot_id: 'bot-1',
        api_style: 'responses',
      })
      await expect(page.getByText('Token accepted by the provider').first()).toBeVisible()
      await expect(saveChangesButton(page)).toBeEnabled()

      // Editing the token invalidates that probe even though the saved-model
      // fallback still provides a valid model and Test Bot uses the persisted bot.
      await detailTokenInput(page).fill('nk-token-9')
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(page.getByRole('button', { name: 'Test Bot' })).toBeEnabled()
      await validateButton(page).click()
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
        await validateButton(page).click()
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
        const body = JSON.parse(route.request().postData() ?? '{}') as Body
        if ('api_style' in body) discovery.push(body)
        await fulfillJson(route, { success: true, data: { provider: 'custom', models: [] } })
      })
      await openBotDetail(page)

      await page.getByText('Responses', { exact: true }).click()
      await detailTokenInput(page).fill('nk-token-7')
      await expect(saveChangesButton(page)).toBeDisabled()
      await validateButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        api_key: 'nk-token-7',
        bot_id: 'bot-1',
        api_style: 'responses',
      })
      await expect(saveChangesButton(page)).toBeEnabled()
    })

    test('empty list validation keeps bot_id with tokenless', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        const body = JSON.parse(route.request().postData() ?? '{}') as Body
        if ('api_style' in body) discovery.push(body)
        await fulfillJson(route, { success: true, data: { provider: 'custom', models: [] } })
      })
      await openBotDetail(page)

      await page.getByText('Responses', { exact: true }).click()
      await page.getByRole('switch').click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await validateButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        tokenless: true,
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
      await validateButton(page).click()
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
        await validateButton(page).click()
        await expect.poll(() => discovery.length).toBe(1)
        expect(discovery).toEqual([
          { base_url: input, api_key: 'nk-token-1', bot_id: 'bot-1', api_style: 'chat_completions' },
        ])

        await saveChangesButton(page).click()
        await expect(saveChangesButton(page)).toBeDisabled()
        await expect(caps.botPuts).toEqual([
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
