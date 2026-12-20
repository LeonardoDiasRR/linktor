# Plano Orquestrador — Issue #13: Super admin de plataforma e gestão de tenants

> **Para o agente orquestrador:** este plano é conduzido pelo agente principal (main agent), que possui TODOS os despachos — subagentes nunca despacham subagentes. As etapas e os fallbacks seguem o `AGENTS.md` do repositório: **planos escritos pelo `dev-senior`**, código pelo `dev-junior`, revisão de código durante execução pelo `revisor-pleno`, revisão de planos e PRs pelo `revisor-senior`. A execução de cada track usa a skill `subagent-driven-development` (um `dev-junior` por tarefa do plano da track, com revisão de cada tarefa). Este plano não antecipa as tarefas arquivo-a-arquivo dos planos das tracks; a granularidade "uma tarefa, um arquivo" vive nesses planos.

**Goal:** Conduzir as 6 specs da issue #13 pelo ciclo completo (spec → plano → código → PR → merge), respeitando as ondas de dependência das specs (01 → 02/03/04 → 05 → 06), com veredito de revisão em cada gate e um PR por track.

**Architecture:** Um gate inicial (Tarefa 1: revisão deste plano + PR de docs com este plano e as 6 specs) publica tudo na `main`. Depois, seis tracks em worktrees isoladas seguem o mesmo pipeline: `dev-senior` escreve o plano de implementação da track (skill `writing-plans`) → `revisor-senior` revisa o plano (gate `APROVADO`, conferindo a rastreabilidade critério→tarefa/verificação) → o agente principal conduz a `subagent-driven-development` (um `dev-junior` por tarefa, revisão de cada tarefa pelo `revisor-pleno`) → revisão final de código pelo `revisor-pleno` sobre o head pós-rebase → PR com `gh` (base `main`) → revisão do PR pelo `revisor-senior` (gate de merge) → merge → `code-review-graph update`. A track A (spec 01) é o gate das demais: B, C e D executam em paralelo após o merge de A; E executa após D; F (UI) executa em paralelo com as backends (arquivos disjuntos em `web/admin`, e2e com API mockada conforme a spec 06) e só faz merge após B e E. Se a `main` avançar antes do PR (outra track mergeou primeiro), a track faz rebase → reroda os testes → nova revisão final do `revisor-pleno` → só então abre ou atualiza o PR.

**Tech Stack:** Go 1.26 + Gin + pgx/goose (backend), Next.js + TypeScript + Playwright (web/admin), `gh` CLI, `code-review-graph`, subagentes `dev-senior`/`dev-junior`/`dev-pleno`/`revisor-pleno`/`revisor-senior`.

## Global Constraints

- Base de tudo: `main` **após o merge da Tarefa 1** (este plano + as 6 specs). Antes desse merge: nenhum branch de track, nenhum código, nenhum despacho de implementação.
- Nunca trabalhar diretamente na `main` (`AGENTS.md`); um branch por track. As specs e este plano vivem apenas no branch/PR de docs da Tarefa 1; cada track acrescenta somente o próprio plano e o próprio código.
- O plano de cada track precisa de `APROVADO` do `revisor-senior` (fallback `revisor-pleno`, skill `reviewing-plans`) antes de qualquer tarefa de implementação ser despachada; o gate do plano confere a rastreabilidade de cada critério de aceite da spec para tarefa(s) e verificação(ões) correspondentes. Critério sem tarefa/verificação → `REJEITADO`.
- Numeração de migrations fixada pelas specs, sem colisão entre tracks: track A usa `00023_super_admin_platform_user.sql`; track E usa `00024_users_one_owner_per_tenant.sql`. Nenhuma outra track cria migration.
- Toda evidência exigida na saída da execução é específica por track (listada em cada tarefa de execução) e deriva dos critérios de aceite da spec correspondente.
- Gate de merge: o agente principal despacha `revisor-senior` (fallback `revisor-pleno`, skill `code-review`) com o número do PR e seu `headRefOid` confirmado via `gh pr view`. Registrar o SHA efetivamente revisado e o veredito. Somente com `APROVED` nesse SHA e `headRefOid` ainda idêntico, executar `gh pr merge $numeroPR --repo LeonardoDiasRR/linktor --match-head-commit $shaAprovado`. Se o head mudar, invalidar a aprovação e repetir os gates do novo head antes de tentar o merge.
- Toda publicação de track, inclusive correções de PR, exige base `origin/main` atualizada, rebase se necessário, testes verdes e revisão final de código aprovada **antes** do push. Reenviar o PR ao mesmo revisor somente após conferir o SHA remoto. Push não fast-forward só com `--force-with-lease` registrado para o branch da própria track.
- Ciclo de rejeição (passos 2–4 do `AGENTS.md`): primeiro corretor é `dev-pleno` (plano ou código); segunda rejeição consecutiva → `dev-senior`; terceira rejeição consecutiva → `dev-senior` reescreve o plano dividindo em subtarefas menores de responsabilidade única, e o ciclo recomeça pela revisão do plano. `dev-junior` nunca corrige artefato rejeitado — só escreve código novo e, como fallback, plano quando `dev-senior` estiver indisponível.
- Após cada merge na `main`: rodar `code-review-graph update` na raiz do repositório; se o graph reportar branch diferente, rodar `code-review-graph build`.
- TDD (critério das specs): testes novos falham antes da implementação (vermelho) e passam depois (verde), com evidência registrada por track.
- Ordem de merge e resolução de conflitos: A → {B, C, D} → E → F. As tracks compartilham `cmd/server/main.go` e `pkg/testutil/mock_repos.go` (sobreposições declaradas no mapa abaixo); conflitos são resolvidos no rebase de cada track sobre a `main` corrente, um PR por vez, com rerodagem dos testes e nova revisão final após cada rebase.
- Idioma: specs e planos em pt-BR; código e comentários Go no estilo do repositório (inglês).
- Repositório de destino dos PRs: `LeonardoDiasRR/linktor` (origin/fork), base `main`.

## Artefatos de origem

- Spec 01: `docs/superpowers/2026-12-19-224547-super-admin-tenants/spec-01-platform-super-admin.md`
- Spec 02: `docs/superpowers/2026-12-19-224547-super-admin-tenants/spec-02-tenant-management-api.md`
- Spec 03: `docs/superpowers/2026-12-19-224547-super-admin-tenants/spec-03-tenant-inactive-enforcement.md`
- Spec 04: `docs/superpowers/2026-12-19-224547-super-admin-tenants/spec-04-tenant-role-guards.md`
- Spec 05: `docs/superpowers/2026-12-19-224547-super-admin-tenants/spec-05-platform-owner-provisioning.md`
- Spec 06: `docs/superpowers/2026-12-19-224547-super-admin-tenants/spec-06-admin-ui-tenants.md`
- Este plano: `docs/superpowers/2026-12-19-224547-super-admin-tenants/plano-issue-13-orchestrator.md`
- Issue: https://github.com/LeonardoDiasRR/linktor/issues/13

## Mapa de arquivos das tracks

| Track | Branch / worktree | Arquivos principais (tocar somente estes; o plano da track pode declarar extras) |
|---|---|---|
| A — spec 01 | `feat/issue-13-super-admin-foundation` / `../linktor-13-foundation` | `internal/domain/entity/user.go`, `role.go`; `internal/infrastructure/database/migrations/00023_super_admin_platform_user.sql`; `internal/infrastructure/database/user_repo.go`, `seed.go`, `observability_repo.go`; `internal/application/service/observability.go`; `internal/api/middleware/auth.go` (+ middleware novo de escopo de tenant); `internal/api/handlers/observability.go`; `cmd/server/main.go` (grupos de rotas); `pkg/testutil/mock_repos.go`; testes dessas áreas |
| B — spec 02 | `feat/issue-13-tenant-management-api` / `../linktor-13-tenant-api` | `internal/api/handlers/admin_tenant.go` (novo); `internal/application/service/tenant.go`; `internal/domain/repository/tenant.go`; `internal/infrastructure/database/tenant_repo.go`, `seed.go` (PlanFree); `cmd/server/main.go` (rotas `/admin/tenants`); `pkg/testutil/mock_repos.go`; artefatos swagger gerados; testes |
| C — spec 03 | `feat/issue-13-tenant-inactive-enforcement` / `../linktor-13-inactive` | `internal/application/service/auth.go`, `message.go`; `internal/api/middleware/` (middleware de tenant ativo, novo); `internal/api/handlers/webhook.go`; `internal/outbound/worker.go`; `cmd/server/main.go` (wiring); mocks; testes |
| D — spec 04 | `feat/issue-13-tenant-role-guards` / `../linktor-13-role-guards` | `internal/api/handlers/user.go`; `internal/application/service/user.go`; `internal/infrastructure/database/user_repo.go` (`FindByEmail` case-insensitive); mocks; testes |
| E — spec 05 | `feat/issue-13-owner-provisioning` / `../linktor-13-owner` | `internal/api/handlers/` (handler de owner de plataforma, novo); `internal/application/service/user.go`; `internal/domain/repository/user.go`; `internal/infrastructure/database/user_repo.go`, `migrations/00024_users_one_owner_per_tenant.sql`; `cmd/server/main.go` (rotas owner); mocks; testes |
| F — spec 06 | `feat/issue-13-admin-ui-tenants` / `../linktor-13-admin-ui` | `web/admin/src/**` (páginas `/tenants`, `nav-config.ts`, `sidebar.tsx`, `rbac.ts`, `api.ts`, `types/index.ts`, `i18n/locales/{pt-BR,en,es}.json`); `web/admin/e2e/tenants*.spec.ts` (novos) |

Sobreposições conhecidas entre tracks: `cmd/server/main.go` (A/B/C/E), `pkg/testutil/mock_repos.go` (A/B/C/D/E), `user_repo.go` (A/D/E), `seed.go` (A/B), `service/user.go` (D/E). Nenhuma track toca `web/admin` além de F. O orquestrador resolve a sobreposição no rebase, mantendo a ordem de merge A → {B, C, D} → E → F; se o plano de uma track precisar tocar arquivo fora do mapa, o plano deve declará-lo e o orquestrador resolve antes de despachar a execução.

---

## Phase 1: Publicação do orquestrador e das specs

> **Execução:** nível 1 do grafo de dependências. Ações diretas do agente orquestrador e um despacho de revisão do plano; sem barreira além das dependências declaradas.

### Task 1: Revisão deste plano e publicação do PR de docs (orquestrador + 6 specs)

**Depends on:** []

**Verificação:** `APROVADO` do `revisor-senior` (skill `reviewing-plans`) sobre este plano, conferido contra as 6 specs; PR de docs mergeado na `main` do fork com `APPROVED` no SHA do head submetido ao merge; após `git fetch origin`, o `mergeCommit.oid` do PR é ancestral de `origin/main`; índice atualizado na raiz.

- [ ] O branch `docs/issue-13-super-admin-plans` já existe a partir de `main` com as 6 specs commitadas; commitar SOMENTE este plano no mesmo branch (as specs não entram em nenhum outro commit nem em PR de track).
- [ ] Despachar `revisor-senior` (fallback `revisor-pleno`) com a skill `reviewing-plans`, passando o caminho deste plano, os caminhos das 6 specs (fonte) e o branch `docs/issue-13-super-admin-plans`. Exigir no gate: coerência com as ondas/dependências das specs (01 → 02/03/04 → 05 → 06), despachos e fallbacks conformes ao `AGENTS.md` vigente (planos pelo `dev-senior`), numeração de migrations sem colisão (00023 na A, 00024 na E) e cobertura de cada critério de aceite das specs por tarefa/verificação das tracks. `REJECTED` → ciclo de rejeição para este plano; reenviar ao mesmo revisor após correção.
- [ ] Com `APROVADO`: registrar `git rev-parse HEAD`, executar `git push -u origin docs/issue-13-super-admin-plans` e conferir o mesmo SHA em `git ls-remote origin refs/heads/docs/issue-13-super-admin-plans`.
- [ ] Somente na abertura: `gh pr create --repo LeonardoDiasRR/linktor --base main --head docs/issue-13-super-admin-plans` com título no padrão do repositório (ex.: `docs(spec): plano orquestrador e specs da issue #13 — super admin e gestão de tenants`); corpo referencia a issue #13. Conferir que o `headRefOid` corresponde ao commit publicado.
- [ ] Despachar `revisor-senior` (fallback `revisor-pleno`, skill `code-review`) para o PR; com `APPROVED`, aplicar o gate global de merge com `--match-head-commit` no head revisado; registrar número/URL e SHA do merge na `main`.
- [ ] Após o merge: atualizar a `main` local para o commit do merge e rodar `code-review-graph update` na raiz sincronizada com a `main`; se o graph reportar que foi construído em branch diferente, rodar `code-review-graph build`.

## Phase 2: Planos de implementação das 6 tracks (dev-senior, paralelas)

> **Execução:** não bloqueante — nível 2 do grafo. 6 tarefas, um despacho `dev-senior` cada, disparadas assim que a T1 for mergeada; cada track cria a própria worktree como primeiro passo. Atraso em uma track não atrasa as outras.

### Task 2: Track A — worktree + plano de implementação (dev-senior)

**Depends on:** [1]

**Dispatch:** subagente `dev-senior` (fallback `dev-pleno`), skill `writing-plans`, trabalhando no worktree A.

**Verificação:** `git -C ../linktor-13-foundation branch --show-current` retorna `feat/issue-13-super-admin-foundation`; o arquivo `docs/superpowers/2026-12-19-224547-super-admin-tenants/plano-platform-super-admin.md` existe no worktree A e mapeia cada critério de aceite da spec 01 para tarefa(s) e verificação(ões) correspondentes.

- [ ] Criar a worktree A (`../linktor-13-foundation`) com branch `feat/issue-13-super-admin-foundation` a partir da `main` pós-T1 (skill `using-git-worktrees`).
- [ ] Despachar `dev-senior` com: caminho da spec 01, worktree A, instrução de salvar o plano como `plano-platform-super-admin.md` na pasta da spec (skill `writing-plans`), escopo restrito ao mapa de arquivos da track A (incluindo a migration `00023_super_admin_platform_user.sql`, o grupo de rotas de plataforma e o middleware de escopo de tenant), e exigência de rastreabilidade explícita de cada critério de aceite da spec 01 para tarefa(s) e verificação(ões) no plano.
- [ ] Agente principal commita o plano no branch A quando o subagente reportar (somente o arquivo do plano).

### Task 3: Track B — worktree + plano de implementação (dev-senior)

**Depends on:** [1]

**Dispatch:** subagente `dev-senior` (fallback `dev-pleno`), skill `writing-plans`, trabalhando no worktree B.

**Verificação:** `git -C ../linktor-13-tenant-api branch --show-current` retorna `feat/issue-13-tenant-management-api`; o arquivo `plano-tenant-management-api.md` existe no worktree B e mapeia cada critério de aceite da spec 02 para tarefa(s) e verificação(ões).

- [ ] Criar a worktree B (`../linktor-13-tenant-api`) com branch `feat/issue-13-tenant-management-api` a partir da `main` pós-T1.
- [ ] Despachar `dev-senior` com: caminho da spec 02, worktree B, instrução de salvar o plano como `plano-tenant-management-api.md` na pasta da spec, escopo restrito ao mapa da track B (rotas `/admin/tenants` no grupo de plataforma criado pela spec 01, seed com `PlanFree`, sem rota DELETE), e rastreabilidade explícita critério→tarefa/verificação. O plano consome os contratos da spec 01 (papel `super_admin`, grupo de plataforma) sem depender do código de A já mergeado para ser escrito.
- [ ] Agente principal commita o plano no branch B quando o subagente reportar.

### Task 4: Track C — worktree + plano de implementação (dev-senior)

**Depends on:** [1]

**Dispatch:** subagente `dev-senior` (fallback `dev-pleno`), skill `writing-plans`, trabalhando no worktree C.

**Verificação:** `git -C ../linktor-13-inactive branch --show-current` retorna `feat/issue-13-tenant-inactive-enforcement`; o arquivo `plano-tenant-inactive-enforcement.md` existe no worktree C e mapeia cada critério de aceite da spec 03 para tarefa(s) e verificação(ões).

- [ ] Criar a worktree C (`../linktor-13-inactive`) com branch `feat/issue-13-tenant-inactive-enforcement` a partir da `main` pós-T1.
- [ ] Despachar `dev-senior` com: caminho da spec 03, worktree C, instrução de salvar o plano como `plano-tenant-inactive-enforcement.md` na pasta da spec, escopo restrito ao mapa da track C (sem migrations; middleware de tenant ativo + checagens em login/refresh, webhooks e envios serviço+worker), e rastreabilidade explícita critério→tarefa/verificação.
- [ ] Agente principal commita o plano no branch C quando o subagente reportar.

### Task 5: Track D — worktree + plano de implementação (dev-senior)

**Depends on:** [1]

**Dispatch:** subagente `dev-senior` (fallback `dev-pleno`), skill `writing-plans`, trabalhando no worktree D.

**Verificação:** `git -C ../linktor-13-role-guards branch --show-current` retorna `feat/issue-13-tenant-role-guards`; o arquivo `plano-tenant-role-guards.md` existe no worktree D e mapeia cada critério de aceite da spec 04 para tarefa(s) e verificação(ões).

- [ ] Criar a worktree D (`../linktor-13-role-guards`) com branch `feat/issue-13-tenant-role-guards` a partir da `main` pós-T1.
- [ ] Despachar `dev-senior` com: caminho da spec 04, worktree D, instrução de salvar o plano como `plano-tenant-role-guards.md` na pasta da spec, escopo restrito ao mapa da track D (guardas de `/users`, proteção do owner, e-mail único global na aplicação com `FindByEmail` case-insensitive), e rastreabilidade explícita critério→tarefa/verificação. O helper de e-mail único criado aqui é consumido pela track E (spec 05).
- [ ] Agente principal commita o plano no branch D quando o subagente reportar.

### Task 6: Track E — worktree + plano de implementação (dev-senior)

**Depends on:** [1]

**Dispatch:** subagente `dev-senior` (fallback `dev-pleno`), skill `writing-plans`, trabalhando no worktree E.

**Verificação:** `git -C ../linktor-13-owner branch --show-current` retorna `feat/issue-13-owner-provisioning`; o arquivo `plano-owner-provisioning.md` existe no worktree E e mapeia cada critério de aceite da spec 05 para tarefa(s) e verificação(ões).

- [ ] Criar a worktree E (`../linktor-13-owner`) com branch `feat/issue-13-owner-provisioning` a partir da `main` pós-T1.
- [ ] Despachar `dev-senior` com: caminho da spec 05, worktree E, instrução de salvar o plano como `plano-owner-provisioning.md` na pasta da spec, escopo restrito ao mapa da track E (rotas `/admin/tenants/:id/owner`, migration `00024_users_one_owner_per_tenant.sql`, reuso do helper de e-mail único da spec 04 e de `HashPassword`), e rastreabilidade explícita critério→tarefa/verificação.
- [ ] Agente principal commita o plano no branch E quando o subagente reportar.

### Task 7: Track F — worktree + plano de implementação (dev-senior)

**Depends on:** [1]

**Dispatch:** subagente `dev-senior` (fallback `dev-pleno`), skill `writing-plans`, trabalhando no worktree F.

**Verificação:** `git -C ../linktor-13-admin-ui branch --show-current` retorna `feat/issue-13-admin-ui-tenants`; o arquivo `plano-admin-ui-tenants.md` existe no worktree F e mapeia cada critério de aceite da spec 06 para tarefa(s) e verificação(ões).

- [ ] Criar a worktree F (`../linktor-13-admin-ui`) com branch `feat/issue-13-admin-ui-tenants` a partir da `main` pós-T1.
- [ ] Despachar `dev-senior` com: caminho da spec 06, worktree F, instrução de salvar o plano como `plano-admin-ui-tenants.md` na pasta da spec, escopo restrito a `web/admin/**` (arquivos disjuntos das backends; e2e Playwright com API mockada conforme a spec 06; i18n nos três locales), e rastreabilidade explícita critério→tarefa/verificação.
- [ ] Agente principal commita o plano no branch F quando o subagente reportar.

## Phase 3: Revisão dos planos (revisor-senior, paralelas)

> **Execução:** não bloqueante — nível 3 do grafo. 6 tarefas, um despacho `revisor-senior` cada, disparadas assim que o plano da respectiva track estiver commitado; a revisão de uma track não espera as outras.

### Task 8: Revisão do plano A — gate APROVADO

**Depends on:** [2]

**Dispatch:** subagente `revisor-senior` (fallback `revisor-pleno`), skill `reviewing-plans`, sobre o worktree A.

**Verificação:** veredito `APROVADO` do `revisor-senior` (ou do `revisor-pleno` no fallback) registrado; plano commitado no branch A; rastreabilidade critério→tarefa/verificação conferida no gate.

- [ ] Passar ao revisor: caminho do plano A, caminho da spec 01 (fonte), worktree A.
- [ ] Exigir do revisor no gate que confira a rastreabilidade de cada critério de aceite da spec 01 para tarefa(s) e verificação(ões) do plano; critério sem tarefa/verificação correspondente → `REJECTED`.
- [ ] `REJECTED` → ciclo de rejeição (abaixo); reenviar ao mesmo revisor após correção.

### Task 9: Revisão do plano B — gate APROVADO

**Depends on:** [3]

**Dispatch:** subagente `revisor-senior` (fallback `revisor-pleno`), skill `reviewing-plans`, sobre o worktree B.

**Verificação:** veredito `APROVADO` registrado; plano commitado no branch B; rastreabilidade conferida.

- [ ] Passar ao revisor: caminho do plano B, caminho da spec 02 (fonte), worktree B; mesma exigência de rastreabilidade critério→tarefa/verificação; `REJECTED` → ciclo de rejeição e reenvio ao mesmo revisor.

### Task 10: Revisão do plano C — gate APROVADO

**Depends on:** [4]

**Dispatch:** subagente `revisor-senior` (fallback `revisor-pleno`), skill `reviewing-plans`, sobre o worktree C.

**Verificação:** veredito `APROVADO` registrado; plano commitado no branch C; rastreabilidade conferida.

- [ ] Passar ao revisor: caminho do plano C, caminho da spec 03 (fonte), worktree C; mesma exigência de rastreabilidade; `REJECTED` → ciclo de rejeição e reenvio ao mesmo revisor.

### Task 11: Revisão do plano D — gate APROVADO

**Depends on:** [5]

**Dispatch:** subagente `revisor-senior` (fallback `revisor-pleno`), skill `reviewing-plans`, sobre o worktree D.

**Verificação:** veredito `APROVADO` registrado; plano commitado no branch D; rastreabilidade conferida.

- [ ] Passar ao revisor: caminho do plano D, caminho da spec 04 (fonte), worktree D; mesma exigência de rastreabilidade; `REJECTED` → ciclo de rejeição e reenvio ao mesmo revisor.

### Task 12: Revisão do plano E — gate APROVADO

**Depends on:** [6]

**Dispatch:** subagente `revisor-senior` (fallback `revisor-pleno`), skill `reviewing-plans`, sobre o worktree E.

**Verificação:** veredito `APROVADO` registrado; plano commitado no branch E; rastreabilidade conferida.

- [ ] Passar ao revisor: caminho do plano E, caminho da spec 05 (fonte), worktree E; mesma exigência de rastreabilidade; `REJECTED` → ciclo de rejeição e reenvio ao mesmo revisor.

### Task 13: Revisão do plano F — gate APROVADO

**Depends on:** [7]

**Dispatch:** subagente `revisor-senior` (fallback `revisor-pleno`), skill `reviewing-plans`, sobre o worktree F.

**Verificação:** veredito `APROVADO` registrado; plano commitado no branch F; rastreabilidade conferida.

- [ ] Passar ao revisor: caminho do plano F, caminho da spec 06 (fonte), worktree F; mesma exigência de rastreabilidade; `REJECTED` → ciclo de rejeição e reenvio ao mesmo revisor.

## Protocolo por worktree (revisão final, publicação e PR de toda track)

1. **Revisão final:** com árvore limpa, executar `git fetch origin` e registrar `$base = git rev-parse origin/main`. Se `git merge-base --is-ancestor $base HEAD` indicar que a base não está incorporada, executar `git rebase $base`. Registrar `$head = git rev-parse HEAD`, rodar a suíte da track e, somente com testes verdes, revisar `git diff "$base...$head"`. Registrar o par de SHAs, resultado dos testes e veredito por track. Não usar a `main` local.
2. **Publicação:** imediatamente antes de cada push, executar `git fetch origin` e comparar `git rev-parse origin/main` e `git rev-parse HEAD` com o par aprovado. Após o push, conferir com `git ls-remote origin` tanto `refs/heads/main` quanto a ref da track contra o mesmo par, imediatamente antes de abrir ou reenviar o PR. Se a base ou o head local mudar, voltar à revisão final da track afetada (rebase na nova base → testes → revisão). Se o head remoto divergir do publicado, parar e reconciliar a divergência antes de repetir os gates, sem sobrescrever trabalho alheio.
3. **Atualização após rebase:** se o push não for fast-forward, só substituir o head anteriormente publicado pela própria track, usando `git push --force-with-lease="refs/heads/${branch}:$ultimoPublicado" origin $branch`, com o nome do branch da track e o último SHA remoto confirmado nessa track antes do rebase. Sem esse registro ou com lease recusada, parar e investigar. Repetir as conferências do passo 2.
4. **PR:** conferir `gh pr view $numeroPR --repo LeonardoDiasRR/linktor --json baseRefName,baseRefOid,headRefName,headRefOid` na abertura e em cada reenvio. Exigir `main`, branch da track e o par de SHAs aprovado. Em caso de mudança durante a publicação, repetir os passos anteriores na track afetada e atualizar o PR existente, sem criar outro. Só então despachar a revisão do PR.

## Phase 4: Execução da track A (fundação — gate das demais tracks)

> **Execução:** não bloqueante — níveis 4–6 do grafo (T14 nível 4, T15 nível 5, T16 nível 6). A track A é o gate das waves 2 e 3: B, C, D e E só executam após o merge de A.

### Task 14: Executar o plano A (agente principal conduz; dev-junior por tarefa)

**Depends on:** [8]

**Dispatch:** agente principal conduz a skill `subagent-driven-development` no worktree A: para cada tarefa do plano A despacha um `dev-junior` (implementação) e um `revisor-pleno` (revisão da tarefa, skill `requesting-code-review`); fallbacks do `AGENTS.md` (escrita de código: `dev-pleno` se `dev-junior` indisponível; revisão: `revisor-senior` se `revisor-pleno` indisponível). O ciclo de rejeição do repositório prevalece sobre o loop padrão da skill.

**Verificação (gate de saída):** todas as tarefas do plano A aprovadas e commitadas; `go test ./internal/api/middleware/... ./internal/infrastructure/database/... ./internal/application/service/...` verde; evidência vermelho→verde dos testes novos; e evidência específica: (a) `super_admin` existe sem tenant (`tenant_id NULL`) e a migration `00023` aplica e reverte; (b) `/observability` exige `super_admin` e usuário de tenant recebe 403; (c) `super_admin` recebe 403 em rotas de tenant e `/me` funciona; (d) seed/bootstrap cria `super_admin` somente via `SEED_SUPER_ADMIN_EMAIL`/`SEED_SUPER_ADMIN_PASSWORD`.

### Task 15: Revisão final de código A + abertura do PR A

**Depends on:** [14]

**Dispatch:** subagente `revisor-pleno` (fallback `revisor-senior`), skill `requesting-code-review`, no worktree A.

**Verificação:** veredito `APPROVED` do `revisor-pleno` (ou do `revisor-senior` no fallback) sobre o SHA do head registrado; PR aberto em `LeonardoDiasRR/linktor` com base `main`, head `feat/issue-13-super-admin-foundation` e `headRefOid` igual ao SHA testado e aprovado; número e URL registrados para a Task 16.

- [ ] Aplicar o passo 1 do protocolo: `git fetch origin`, fixar base e head A pós-rebase, rodar a suíte da track e despachar a revisão do diff entre os SHAs registrados.
- [ ] `REJECTED` → ciclo de rejeição no mesmo branch e repetir a revisão no novo SHA antes de qualquer push.
- [ ] `APPROVED` → aplicar o passo 2 do protocolo (push e conferências) e, somente na abertura, `gh pr create --repo LeonardoDiasRR/linktor --base main --head feat/issue-13-super-admin-foundation` com título no padrão do repositório (ex.: `feat(plataforma): perfil super_admin fora de tenant (#13)`); corpo referencia a issue #13 e a spec 01 sem fechar a issue.

### Task 16: Revisão do PR A (revisor-senior) + merge

**Depends on:** [15]

**Dispatch:** subagente `revisor-senior` (fallback `revisor-pleno`), skill `code-review`, sobre o PR A.

**Verificação:** PR A mergeado na `main` do fork após `APPROVED` do `revisor-senior` (ou do `revisor-pleno` no fallback); número, URL e SHA do merge registrados; `code-review-graph update` (ou `build` no fallback) executado na raiz após o merge.

- [ ] Conferir o par da Task 15 no PR A (passo 4 do protocolo). `APPROVED` → aplicar o gate global de merge com `--match-head-commit` no head revisado; registrar número/URL e SHA do merge na `main`; atualizar a `main` local e rodar `code-review-graph update` na raiz; se o graph reportar branch diferente, rodar `code-review-graph build`.
- [ ] `REJECTED` → ciclo de rejeição no mesmo branch. A cada correção, repetir a Task 15 (rebase se necessário, suíte verde e revisão final aprovada no novo SHA), publicação da Task 15 (push e conferências, sem recriar o PR) e esta task com o mesmo revisor.

## Phase 5: Wave 2 — tracks B, C e D (execução paralela após o merge de A)

> **Execução:** não bloqueante — níveis 7–9 do grafo (execuções T17/T20/T23 nível 7, revisões finais T18/T21/T24 nível 8, merges T19/T22/T25 nível 9). As três tracks executam em paralelo (arquivos com sobreposições conhecidas resolvidas no rebase, PRs mergeando um por vez sobre a `main` corrente).

### Task 17: Executar o plano B (agente principal conduz; dev-junior por tarefa)

**Depends on:** [9, 16]

**Dispatch:** agente principal conduz a skill `subagent-driven-development` no worktree B (mesmo padrão da Task 14, com fallbacks do `AGENTS.md`).

**Verificação (gate de saída):** todas as tarefas do plano B aprovadas e commitadas; `go test ./internal/api/handlers/... ./internal/application/service/... ./internal/infrastructure/database/...` verde; evidência vermelho→verde; e evidência específica: (a) `super_admin` cria, lista (paginação, filtro de status, busca por nome/slug), consulta, edita e inativa/reativa tenants; (b) todo tenant criado pela API ou pelo seed nasce com `plan = 'free'`; (c) inativação grava `status = suspended` preservando dados; (d) usuário de tenant recebe 403 em `/admin/tenants`; (e) swagger atualizado.

### Task 18: Revisão final de código B + abertura do PR B

**Depends on:** [17]

**Dispatch:** subagente `revisor-pleno` (fallback `revisor-senior`), skill `requesting-code-review`, no worktree B.

**Verificação:** `APPROVED` sobre o SHA do head registrado; PR aberto com base `main`, head `feat/issue-13-tenant-management-api` e `headRefOid` igual ao SHA aprovado; número e URL registrados.

- [ ] Aplicar o passo 1 do protocolo (base/head pós-rebase, suíte da track, revisão do diff). `REJECTED` → ciclo de rejeição e repetição no novo SHA.
- [ ] `APPROVED` → passo 2 do protocolo e `gh pr create --repo LeonardoDiasRR/linktor --base main --head feat/issue-13-tenant-management-api` (ex.: `feat(admin): API de gestão de tenants (#13)`); corpo referencia a issue #13 e a spec 02.

### Task 19: Revisão do PR B (revisor-senior) + merge

**Depends on:** [18]

**Dispatch:** subagente `revisor-senior` (fallback `revisor-pleno`), skill `code-review`, sobre o PR B.

**Verificação:** PR B mergeado na `main` do fork após `APPROVED`; número/URL/SHA do merge registrados; `code-review-graph update` após o merge.

- [ ] Conferir o par da Task 18 (passo 4); `APPROVED` → gate de merge com `--match-head-commit`; atualizar `main` local; `code-review-graph update`. `REJECTED` → ciclo de rejeição; repetir Tasks 18→19 no mesmo branch até o merge.

### Task 20: Executar o plano C (agente principal conduz; dev-junior por tarefa)

**Depends on:** [10, 16]

**Dispatch:** agente principal conduz a skill `subagent-driven-development` no worktree C (mesmo padrão da Task 14).

**Verificação (gate de saída):** todas as tarefas do plano C aprovadas e commitadas; `go test ./internal/application/service/... ./internal/outbound/... ./internal/api/handlers/... ./internal/api/middleware/...` verde; evidência vermelho→verde; e evidência específica: (a) tenant `suspended` bloqueia login e refresh; (b) webhooks do grupo retornam 403 sem processar (incl. o Teams compartilhado); (c) envios bloqueados na entrada (serviço) e no worker (mensagem `failed`, ack, sender não chamado); (d) reativação restaura tudo; (e) `super_admin` não é afetado.

### Task 21: Revisão final de código C + abertura do PR C

**Depends on:** [20]

**Dispatch:** subagente `revisor-pleno` (fallback `revisor-senior`), skill `requesting-code-review`, no worktree C.

**Verificação:** `APPROVED` sobre o SHA do head registrado; PR aberto com base `main`, head `feat/issue-13-tenant-inactive-enforcement` e `headRefOid` igual ao SHA aprovado; número e URL registrados.

- [ ] Aplicar o passo 1 do protocolo. `REJECTED` → ciclo de rejeição e repetição no novo SHA.
- [ ] `APPROVED` → passo 2 do protocolo e `gh pr create --repo LeonardoDiasRR/linktor --base main --head feat/issue-13-tenant-inactive-enforcement` (ex.: `feat(tenant): bloqueio de login, webhooks e envios com tenant inativo (#13)`); corpo referencia a issue #13 e a spec 03.

### Task 22: Revisão do PR C (revisor-senior) + merge

**Depends on:** [21]

**Dispatch:** subagente `revisor-senior` (fallback `revisor-pleno`), skill `code-review`, sobre o PR C.

**Verificação:** PR C mergeado na `main` do fork após `APPROVED`; número/URL/SHA registrados; `code-review-graph update` após o merge.

- [ ] Conferir o par da Task 21 (passo 4); `APPROVED` → gate de merge com `--match-head-commit`; atualizar `main` local; `code-review-graph update`. `REJECTED` → ciclo de rejeição; repetir Tasks 21→22.

### Task 23: Executar o plano D (agente principal conduz; dev-junior por tarefa)

**Depends on:** [11, 16]

**Dispatch:** agente principal conduz a skill `subagent-driven-development` no worktree D (mesmo padrão da Task 14).

**Verificação (gate de saída):** todas as tarefas do plano D aprovadas e commitadas; `go test ./internal/api/handlers/... ./internal/application/service/...` verde; evidência vermelho→verde; e evidência específica: (a) `owner` cria `admin`, `supervisor` e `agent` do seu tenant; (b) `admin` não cria, edita, desativa nem altera o papel do `owner` (403); (c) ninguém cria ou promove `owner`/`super_admin` via `/users` (400); (d) e-mail já usado em qualquer tenant retorna 409 na criação.

### Task 24: Revisão final de código D + abertura do PR D

**Depends on:** [23]

**Dispatch:** subagente `revisor-pleno` (fallback `revisor-senior`), skill `requesting-code-review`, no worktree D.

**Verificação:** `APPROVED` sobre o SHA do head registrado; PR aberto com base `main`, head `feat/issue-13-tenant-role-guards` e `headRefOid` igual ao SHA aprovado; número e URL registrados.

- [ ] Aplicar o passo 1 do protocolo. `REJECTED` → ciclo de rejeição e repetição no novo SHA.
- [ ] `APPROVED` → passo 2 do protocolo e `gh pr create --repo LeonardoDiasRR/linktor --base main --head feat/issue-13-tenant-role-guards` (ex.: `feat(users): regras de papéis e proteção do owner no tenant (#13)`); corpo referencia a issue #13 e a spec 04.

### Task 25: Revisão do PR D (revisor-senior) + merge

**Depends on:** [24]

**Dispatch:** subagente `revisor-senior` (fallback `revisor-pleno`), skill `code-review`, sobre o PR D.

**Verificação:** PR D mergeado na `main` do fork após `APPROVED`; número/URL/SHA registrados; `code-review-graph update` após o merge.

- [ ] Conferir o par da Task 24 (passo 4); `APPROVED` → gate de merge com `--match-head-commit`; atualizar `main` local; `code-review-graph update`. `REJECTED` → ciclo de rejeição; repetir Tasks 24→25.

## Phase 6: Wave 3 — track E (owner de plataforma; após o merge de D)

> **Execução:** não bloqueante — níveis 10–12 do grafo (T26 nível 10, T27 nível 11, T28 nível 12). A track E consome o helper de e-mail único e as guardas de owner da track D; por isso executa apenas após o merge de D (e, claro, de A).

### Task 26: Executar o plano E (agente principal conduz; dev-junior por tarefa)

**Depends on:** [12, 25]

**Dispatch:** agente principal conduz a skill `subagent-driven-development` no worktree E (mesmo padrão da Task 14). Antes de executar, o branch E é rebasado na `main` corrente (incluindo A e D mergeadas) para consumir o helper de e-mail único da D.

**Verificação (gate de saída):** todas as tarefas do plano E aprovadas e commitadas; `go test ./internal/api/handlers/... ./internal/application/service/... ./internal/infrastructure/database/...` verde; evidência vermelho→verde; e evidência específica: (a) `super_admin` cria o `owner` de um tenant com senha inicial (mín. 8) e e-mail único global; (b) existe no máximo um owner por tenant (índice parcial da migration `00024`); (c) `super_admin` redefine senha e desativa/reativa o owner; (d) usuário de tenant recebe 403 nas rotas de owner; (e) admin do tenant não toca no owner via `/users` (403, herdado da D).

### Task 27: Revisão final de código E + abertura do PR E

**Depends on:** [26]

**Dispatch:** subagente `revisor-pleno` (fallback `revisor-senior`), skill `requesting-code-review`, no worktree E.

**Verificação:** `APPROVED` sobre o SHA do head registrado; PR aberto com base `main`, head `feat/issue-13-owner-provisioning` e `headRefOid` igual ao SHA aprovado; número e URL registrados.

- [ ] Aplicar o passo 1 do protocolo (base/head pós-rebase com D na `main`, suíte da track, revisão do diff). `REJECTED` → ciclo de rejeição e repetição no novo SHA.
- [ ] `APPROVED` → passo 2 do protocolo e `gh pr create --repo LeonardoDiasRR/linktor --base main --head feat/issue-13-owner-provisioning` (ex.: `feat(admin): provisionamento e gestão do owner do tenant (#13)`); corpo referencia a issue #13 e a spec 05.

### Task 28: Revisão do PR E (revisor-senior) + merge

**Depends on:** [27]

**Dispatch:** subagente `revisor-senior` (fallback `revisor-pleno`), skill `code-review`, sobre o PR E.

**Verificação:** PR E mergeado na `main` do fork após `APPROVED`; número/URL/SHA registrados; `code-review-graph update` após o merge.

- [ ] Conferir o par da Task 27 (passo 4); `APPROVED` → gate de merge com `--match-head-commit`; atualizar `main` local; `code-review-graph update`. `REJECTED` → ciclo de rejeição; repetir Tasks 27→28.

## Phase 7: Track F (UI admin; execução em paralelo, merge após B e E)

> **Execução:** níveis 4 e 13–14 do grafo. A Task 29 é nível 4: o plano F é despachado assim que a Task 13 aprovar, em paralelo com as Phases 4–6 (arquivos disjuntos em `web/admin`, e2e com API mockada conforme a spec 06). O merge da F (Task 31) só ocorre depois de B e E na `main`, para a UI não estrear chamando APIs inexistentes.

### Task 29: Executar o plano F (agente principal conduz; dev-junior por tarefa)

**Depends on:** [13]

**Dispatch:** agente principal conduz a skill `subagent-driven-development` no worktree F (mesmo padrão da Task 14; ferramenta admin: Node 24/npm 11, `npx tsc --noEmit`, Playwright com `setupAuth` e locale fixado conforme o padrão do repositório).

**Verificação (gate de saída):** todas as tarefas do plano F aprovadas e commitadas; `node node_modules/typescript/bin/tsc --noEmit` verde e e2e novos verdes; e evidência específica: (a) menu e rotas `/tenants` e `/observability` acessíveis somente por `super_admin`; usuários de tenant veem acesso negado/sem menu; (b) listar (paginação, filtro de status, busca nome/slug), criar, editar e inativar/reativar tenants; (c) criar e gerenciar o owner do tenant (criar, redefinir senha, desativar/reativar); (d) textos nos três locales (`pt-BR`, `en`, `es`).

### Task 30: Revisão final de código F + abertura do PR F

**Depends on:** [29, 19, 28]

**Dispatch:** subagente `revisor-pleno` (fallback `revisor-senior`), skill `requesting-code-review`, no worktree F.

**Verificação:** branch F rebasado na `main` com B e E mergeadas; `tsc --noEmit` e e2e verdes nesse head; `APPROVED` sobre o SHA do head registrado; PR aberto com base `main`, head `feat/issue-13-admin-ui-tenants` e `headRefOid` igual ao SHA aprovado; número e URL registrados.

- [ ] Confirmar que B (Task 19) e E (Task 28) estão mergeadas na `main`; aplicar o passo 1 do protocolo (rebase na `main` corrente, rerodar `tsc` e e2e, revisar o diff). `REJECTED` → ciclo de rejeição e repetição no novo SHA.
- [ ] `APPROVED` → passo 2 do protocolo e `gh pr create --repo LeonardoDiasRR/linktor --base main --head feat/issue-13-admin-ui-tenants` (ex.: `feat(admin): telas de tenants e owner para super_admin (#13)`); corpo referencia a issue #13 e a spec 06.

### Task 31: Revisão do PR F (revisor-senior) + merge

**Depends on:** [30]

**Dispatch:** subagente `revisor-senior` (fallback `revisor-pleno`), skill `code-review`, sobre o PR F.

**Verificação:** PR F mergeado na `main` do fork após `APPROVED`; número/URL/SHA registrados; `code-review-graph update` após o merge.

- [ ] Conferir o par da Task 30 (passo 4); `APPROVED` → gate de merge com `--match-head-commit`; atualizar `main` local; `code-review-graph update`. `REJECTED` → ciclo de rejeição; repetir Tasks 30→31.

## Phase 8: Fechamento

> **Execução:** nível 15 do grafo. O agente principal fecha a issue assim que as seis tracks confirmarem os merges.

### Task 32: Fechar a issue #13 (única tarefa que aguarda as seis tracks)

**Depends on:** [16, 19, 22, 25, 28, 31]

**Verificação:** gates gerais do repositório verdes na `main` final (`go vet ./...`, `go build ./...`, `make test`, e `npx tsc --noEmit` em `web/admin`); `gh issue view 13 --repo LeonardoDiasRR/linktor --json state,comments` mostra `"state": "CLOSED"` e comentário contendo os números e URLs reais dos seis PRs mergeados.

- [ ] Atualizar a `main` local para o commit do merge da F e rodar os gates gerais uma única vez nesta task (as suítes por track já foram verdes em cada revisão final).
- [ ] Conferir os seis PRs: para cada track, `gh pr view $numero --repo LeonardoDiasRR/linktor --json number,url,state,baseRefName,mergedAt` exigindo `MERGED` na `main` com número/URL reais conferidos contra os registros das Tasks 16, 19, 22, 25, 28 e 31.
- [ ] `gh issue close 13 --repo LeonardoDiasRR/linktor --comment "Entregue pelos PRs #<A>, #<B>, #<C>, #<D>, #<E> e #<F> (URLs reais). Specs, plano orquestrador e planos de implementação em docs/superpowers/2026-12-19-224547-super-admin-tenants/."`

---

## Ciclo de rejeição (qualquer gate de revisão)

Contar `REJEITADO`/`REJECTED` consecutivos por gate e artefato, inclusive entre SHAs do mesmo PR. Uma aprovação intermediária de código não zera a contagem do PR. O agente principal commita as correções no mesmo branch e reenvia ao mesmo revisor após repetir os gates aplicáveis: T1 para docs; para cada track, revisão final → publicação → revisão do PR. Nunca reutilizar testes ou aprovações de outro head. Tracks não afetadas continuam sem bloqueio.

1. Primeira rejeição → despachar `dev-pleno` para corrigir o artefato (plano ou código).
2. Segunda rejeição consecutiva → despachar `dev-senior` (fallback `dev-pleno`) para as mesmas correções.
3. Terceira rejeição consecutiva → despachar `dev-senior` (fallback `dev-pleno`) para reescrever o plano afetado, dividindo a tarefa em subtarefas menores de responsabilidade única (passo 4 do `AGENTS.md`), e recomeçar o ciclo pela revisão do plano (Tasks 8–13 conforme a track). Para o orquestrador ou seu PR de docs (T1), realinhar **este plano** às 6 specs, repetir `reviewing-plans` até `APROVADO` e retomar a T1, sem despachar as Tasks 2–7.

Correção de código rejeitado nunca usa `dev-junior`: o primeiro corretor é `dev-pleno` e o segundo é `dev-senior`; `dev-junior` só escreve código novo nas execuções (Tasks 14, 17, 20, 23, 26, 29) e, como fallback, plano quando `dev-senior` estiver indisponível.

## Fallbacks de despacho (`AGENTS.md`)

| Ausente | Substituto | Aplica-se em |
|---|---|---|
| `revisor-pleno` | `revisor-senior` | Revisão de cada tarefa de implementação (Tasks 14, 17, 20, 23, 26, 29) e revisões finais de código (Tasks 15, 18, 21, 24, 27, 30) |
| `revisor-senior` | `revisor-pleno` | Revisões de plano (Tasks 8–13) e revisões de PR / gate de merge (Tasks 1, 16, 19, 22, 25, 28, 31) |
| `dev-senior` | `dev-pleno` | Escrita de planos (Tasks 2–7) e correções/reescritas de plano no ciclo de rejeição |
| `dev-junior` | `dev-pleno` | Escrita de código nas execuções das tracks |

## Critérios de conclusão do plano

- Planos A–F aprovados (`APROVADO` do `revisor-senior`; ou do `revisor-pleno` quando indisponível) com rastreabilidade critério→tarefa/verificação conferida no gate.
- Evidências específicas de execução registradas por track (listadas nas Tasks 14, 17, 20, 23, 26 e 29) e evidência vermelho→verde dos testes novos.
- Seis PRs (docs + A–F) mergeados na `main` do fork com `APPROVED` do `revisor-senior` (fallback `revisor-pleno`) no head efetivamente submetido ao merge. Para cada track de código: base remota e head registrados, testes verdes e revisão final de código aprovada nesse par; o head remoto confere com o SHA aprovado.
- Gates gerais verdes na `main` final na Task 32: `go vet ./...`, `go build ./...`, `make test` e `npx tsc --noEmit` (web/admin).
- `code-review-graph` atualizado após cada merge (Tasks 1, 16, 19, 22, 25, 28, 31), com `code-review-graph build` quando o graph estiver em branch diferente.
- Issue #13 fechada com comentário contendo os números e URLs reais dos seis PRs de código mergeados e o caminho da pasta de specs/planos.
