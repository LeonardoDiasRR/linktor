# Super admin de plataforma — trilha A da issue #13 — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Autenticar um `super_admin` sem tenant e reservar a ele a observabilidade global, isolando as rotas de tenant.

**Architecture:** PostgreSQL guarda `NULL`; o repositório traduz para `TenantID == ""` sem mudar interfaces, login ou JWT. Gin separa perfil comum, plataforma e tenant antes dos handlers. Somente as consultas de observabilidade especificadas tratam escopo vazio como global.

**Tech Stack:** Go 1.26.0, Gin, pgx/v5, Goose v3, PostgreSQL 16 com pgvector, bcrypt, testify, httptest.

## Global Constraints

- Fonte: [spec 01, R1–R4](spec-01-platform-super-admin.md); [orquestrador, Tasks 8 e 14–16](plano-issue-13-orchestrator.md). Apenas `E:\projetos\linktor-13-foundation`, `feat/issue-13-super-admin-foundation`, base `main` em `e57fc38`. Executar somente após `APROVADO` do plano.
- Sem gestão de tenants/owner, suspensão, novas validações do CRUD de usuários, UI, revogação ou reconsulta por request. Não criar `00024`. Sem credenciais padrão de plataforma. Identificadores e comentários em inglês.
- Apenas o controlador despacha (`dev-junior`, revisão por `revisor-pleno`, fallbacks e ciclo do `AGENTS.md`). Um arquivo por tarefa, sem commit pelo implementador. **Commit (controller only):** após o relato, antes da revisão, atualizar o índice com `code-review-graph update` (se outra branch, `code-review-graph build`), commitar serialmente só o arquivo da tarefa. Liberar dependentes apenas após aprovação e commit.
- Em cada tarefa de teste, escrever primeiro o teste indicado; em cada implementação, reproduzir o vermelho antes da edição e repetir **Verify** depois. Rodar `gofmt -w` apenas no arquivo Go da tarefa. Guardar comando, SHA, saída relevante e status nos relatos, nunca senhas, hashes, JWT ou chaves. Uma falha de ambiente, teste ausente ou skip não vale como vermelho/verde. Símbolo novo ausente é vermelho de contrato; exigir também as falhas comportamentais SQL abaixo.
- Blocos Go mostram os corpos a inserir, com imports pelos nomes usados: módulo `github.com/msgfy/linktor`, pacotes locais conforme mapa, `config` em `internal/infrastructure/config`, `apperrors` em `pkg/errors`, `logger` em `pkg/logger`, `github.com/stretchr/testify/require`, `github.com/google/uuid`, `golang.org/x/crypto/bcrypt`, `github.com/gin-gonic/gin`. Testes no pacote do arquivo de produção, sem sufixo `_test` no package. Todos os `*_integration_test.go` iniciam com `//go:build integration` e linha vazia. Sem `t.Parallel()`.

---

## Mapa de arquivos e decisões

| Produção | Teste novo | Responsabilidade |
|---|---|---|
| `internal/domain/entity/user.go` | `internal/domain/entity/platform_user_test.go` | Papel e JSON; `internal/domain/entity/role.go` já exclui nomes desconhecidos, não editar. |
| `internal/infrastructure/database/migrations/00023_super_admin_platform_user.sql` (novo) | `internal/infrastructure/database/migrations_00023_integration_test.go` | Nulabilidade e reversão destrutiva restrita; fixture descartável. |
| `internal/api/middleware/tenant_scope.go` (novo) | `internal/api/middleware/tenant_scope_test.go` | Guardas; `internal/api/middleware/auth.go` já põe as claims inclusive vazias e oferece `RequireRole`/`abortWithError`. |
| `internal/infrastructure/database/user_repo.go` | `internal/infrastructure/database/platform_user_integration_test.go` | Tradução de UUID e INV-001. Interface estável: `pkg/testutil/mock_repos.go` não precisa mudar; o mock real está em `pkg/testutil/mock_user_repo.go`, somente leitura. |
| `internal/infrastructure/database/observability_repo.go` | `internal/infrastructure/database/platform_observability_integration_test.go` | SQL por escopo, mantendo `GetLogsByChannel` restrito. |
| `internal/infrastructure/database/seed.go` | `internal/infrastructure/database/platform_seed_integration_test.go` | Bootstrap independente do seed demo. |
| `cmd/server/main.go` | `cmd/server/platform_integration_test.go` | Startup e grupos de produção; testar via `internal/api/handlers/observability.go` → `internal/application/service/observability.go` → PostgreSQL. Ambos já repassam o tenant sem rejeitar `""`; não duplicar lógica. |

Nenhuma escrita fora do mapa. `internal/api/handlers/user.go` aceita hoje role arbitrária em update: **não** confiar somente no nome do papel para liberar plataforma. Exigir também tenant vazio, sem implementar o CRUD da trilha D. O servidor em `release` pula `db.Seed`: chamar somente o bootstrap nesse ramo, nunca habilitar demo por causa das novas envs.

### Preparação e isolamento (PowerShell na raiz)

Reservar leitura do pacote e suas dependências enquanto roda cada `go test` (inclusive migrations embarcadas); não misturar uma edição concorrente com a coleta de evidência. Usar um PostgreSQL descartável por executor de integração, sem volumes; em uma mesma sessão, serializar os comandos que usam o mesmo banco. Inicializar na sessão de cada executor:

```powershell
if ((git branch --show-current) -ne 'feat/issue-13-super-admin-foundation') { throw 'wrong branch' }
go version
$env:LINKTOR_DATABASE_HOST='127.0.0.1'
$env:LINKTOR_DATABASE_DATABASE='linktor_track_a_test'
$env:LINKTOR_DATABASE_USER='linktor'
$env:LINKTOR_DATABASE_PASSWORD=[guid]::NewGuid().ToString('N')
$pg = docker run --rm -d -p 127.0.0.1::5432 -e "POSTGRES_DB=$env:LINKTOR_DATABASE_DATABASE" -e "POSTGRES_USER=$env:LINKTOR_DATABASE_USER" -e "POSTGRES_PASSWORD=$env:LINKTOR_DATABASE_PASSWORD" pgvector/pgvector:pg16
if ($LASTEXITCODE -ne 0) { throw 'postgres unavailable' }
$env:LINKTOR_DATABASE_PORT=((docker port $pg 5432/tcp) -split ':')[-1]
docker exec $pg pg_isready -h 127.0.0.1 -U linktor -d linktor_track_a_test
```

Só executar com `accepting connections` na instância criada; repetir `pg_isready` se ainda inicializando. As fixtures **apagam o schema public**; nunca apontar para base compartilhada. Ao terminar, inclusive em falha, `docker stop $pg`. Sem Docker, exigir PostgreSQL real equivalente, exclusivo e descartável nas mesmas variáveis; sem banco, bloquear o gate.

## Phase 1: Contratos independentes

> **Execution:** nível 1 sem barreira; 3 tarefas, um subagente independente por tarefa, despacho imediato conforme disponibilidade dos arquivos.

### Task 1: Contrato de identidade e RBAC

**Depends on:** []

**Files:**
- Create: `internal/domain/entity/platform_user_test.go`

**Verify:** `go test -count=1 -v ./internal/domain/entity -run '^TestPlatformRole$'`

**Interfaces:** consome `NewUser`, `SystemRoleNames`, `SystemRolePermissions`, `Role.Has`; produz `TestPlatformRole(t *testing.T)`.

- [ ] Escrever o teste em `package entity`:

```go
func TestPlatformRole(t *testing.T) {
    u := NewUser("", "root@example.test", "hash", "Root", UserRoleSuperAdmin)
    b, err := json.Marshal(u)
    require.NoError(t, err)
    require.Contains(t, string(b), `"role":"super_admin"`)
    require.Contains(t, string(b), `"tenant_id":""`)
    require.NotContains(t, SystemRoleNames(), string(u.Role))
    require.Empty(t, SystemRolePermissions(string(u.Role)))
    require.False(t, u.IsAdmin() || u.CanManageUsers() || u.CanManageChannels())
    owner := Role{Permissions: SystemRolePermissions(SystemRoleOwner)}
    require.Contains(t, owner.Permissions, Permission{Resource:"*", Action:ActionManage})
    require.True(t, owner.Has("any", ActionDelete))
}
```

- [ ] **Done:** registrar `undefined: UserRoleSuperAdmin` em Verify; entregar só o teste.

### Task 2: Provar 22 → 23 → 22 em PostgreSQL

**Depends on:** []

**Files:**
- Create: `internal/infrastructure/database/migrations_00023_integration_test.go`

**Verify:** `go test -tags=integration -count=1 -v ./internal/infrastructure/database -run '^TestMigration00023Platform$'`

**Interfaces:** reusa `testDBConfig(t)`, `newGooseProvider(t, db)` e `seedBareTenant(t, ctx, db)`; produz `platformDB(t *testing.T, version int64) *PostgresDB` e o teste.

- [ ] Criar fixture com guarda antes de qualquer reset, e teste em `package database`:

```go
func platformDB(t *testing.T, version int64) *PostgresDB {
    t.Helper()
    cfg := testDBConfig(t)
    require.Equal(t, "linktor_track_a_test", cfg.Database)
    require.Equal(t, "127.0.0.1", cfg.Host)
    db, err := NewPostgresDB(cfg)
    require.NoError(t, err)
    t.Cleanup(db.Close)
    _, err = db.Pool.Exec(t.Context(), `DROP SCHEMA public CASCADE; CREATE SCHEMA public`)
    require.NoError(t, err)
    _, err = newGooseProvider(t,db).UpTo(t.Context(),version)
    require.NoError(t, err)
    return db
}

func TestMigration00023Platform(t *testing.T) {
    ctx := t.Context()
    db := platformDB(t,22)
    p := newGooseProvider(t,db)
    check := func(version int64, nullable string) {
        v, err := p.GetDBVersion(ctx)
        require.NoError(t,err)
        require.Equal(t,version,v)
        var got string
        require.NoError(t,db.Pool.QueryRow(ctx,`SELECT is_nullable FROM information_schema.columns
            WHERE table_schema='public' AND table_name='users' AND column_name='tenant_id'`).Scan(&got))
        require.Equal(t,nullable,got)
        t.Logf("version=%d nullable=%s",v,got)
    }
    check(22,"NO")
    a := seedBareTenant(t,ctx,db)
    _, err := db.Pool.Exec(ctx,`INSERT INTO users(tenant_id,email,password_hash,name,role)
        VALUES ($1,'member@test.org','h','A','agent'),($1,'legacy@test.org','h','B','super_admin')`,a)
    require.NoError(t,err)
    _, err = p.UpTo(ctx,23)
    require.NoError(t,err)
    check(23,"YES")
    const insert = `INSERT INTO users(tenant_id,email,password_hash,name,role)
        VALUES (NULL,'platform@test.org','h','Root','super_admin')`
    _, err = db.Pool.Exec(ctx,insert)
    require.NoError(t,err)
    _, err = p.DownTo(ctx,22)
    require.NoError(t,err)
    check(22,"NO")
    var total, kept int
    require.NoError(t,db.Pool.QueryRow(ctx,`SELECT count(*),count(*) FILTER (WHERE tenant_id=$1) FROM users`,a).Scan(&total,&kept))
    require.Equal(t,2,total)
    require.Equal(t,2,kept)
    _, err = db.Pool.Exec(ctx,insert)
    var pgErr *pgconn.PgError
    require.ErrorAs(t,err,&pgErr)
    require.Equal(t,"23502",pgErr.Code)
}
```

- [ ] **Done:** importar `github.com/jackc/pgx/v5/pgconn`; registrar versão 22 real e falha ao alcançar 23, não falha de extensão ou conexão.

### Task 3: Matriz das guardas de escopo

**Depends on:** []

**Files:**
- Create: `internal/api/middleware/tenant_scope_test.go`

**Verify:** `go test -count=1 -v ./internal/api/middleware -run '^TestPlatformScopes$'`

**Interfaces:** consome `UserRoleKey`, `TenantIDKey`; especifica `RequireTenantUser() gin.HandlerFunc` e `RequirePlatformScope() gin.HandlerFunc` em composição com `RequireRole`.

- [ ] Escrever a matriz em `package middleware`, sem simular sucesso após abort:

```go
func TestPlatformScopes(t *testing.T) {
    m := NewAuthMiddleware(nil,nil)
    for _, tc := range []struct{ role, tenant string; tenantCode, platformCode int }{
        {"super_admin","",403,204},{"super_admin","A",403,403},{"admin","",403,403},
        {"owner","A",204,403},{"admin","A",204,403},{"agent","A",204,403},
        {"supervisor","A",204,403},{APIKeyRole,"A",204,403},
    } {
        r := gin.New()
        r.Use(func(c *gin.Context){ c.Set(UserRoleKey,tc.role); c.Set(TenantIDKey,tc.tenant); c.Next() })
        called := false
        end := func(c *gin.Context){ called = true; c.Status(204) }
        r.GET("/tenant",RequireTenantUser(),end)
        r.GET("/platform",m.RequireRole("super_admin"),RequirePlatformScope(),end)
        for path, want := range map[string]int{"/tenant":tc.tenantCode,"/platform":tc.platformCode} {
            called = false
            w := httptest.NewRecorder()
            r.ServeHTTP(w,httptest.NewRequest("GET",path,nil))
            require.Equal(t,want,w.Code,"%s %s",tc.role,path)
            require.Equal(t,want==204,called)
            if want==403 { require.Contains(t,w.Body.String(),`"code":"FORBIDDEN"`) }
        }
    }
}
```

- [ ] **Done:** Verify acusa funções de escopo ausentes, sem falha nos imports.

## Phase 2: Papel, schema e escopo

> **Execution:** nível 2 sem barreira; 2 tarefas, um subagente independente por tarefa, despachado assim que suas dependências estiverem aprovadas e commitadas e seu arquivo livre.

### Task 4: Representar o papel sem herdar privilégios de tenant

**Depends on:** [1]

**Files:**
- Modify: `internal/domain/entity/user.go:10-29`

**Verify:** `go test -count=1 -v ./internal/domain/entity -run '^TestPlatformRole$'`

**Interfaces:** consome o contrato de T1; produz `entity.UserRoleSuperAdmin` tipado `UserRole`.

- [ ] Reproduzir o vermelho. No bloco `const` de `UserRole`, inserir a constante; manter a tag do campo e documentar seu valor vazio:

```go
UserRoleSuperAdmin UserRole = "super_admin"
```

```go
TenantID string `json:"tenant_id"` // Empty for platform users.
```

- [ ] **Done:** Verify verde sem alterar helpers de tenant nem o registro de papéis.

### Task 5: Aplicar migration reversível

**Depends on:** [2]

**Files:**
- Create: `internal/infrastructure/database/migrations/00023_super_admin_platform_user.sql`

**Verify:** `go test -tags=integration -count=1 -v ./internal/infrastructure/database -run '^TestMigration00023Platform$'`

**Interfaces:** teste de T2; produz versão Goose 23, mantendo FK e baseline.

- [ ] Confirmar vermelho de T2, criar:

```sql
-- +goose Up
ALTER TABLE users ALTER COLUMN tenant_id DROP NOT NULL;

-- +goose Down
-- Destructive rollback: platform super admins are permanently deleted.
DELETE FROM users WHERE role = 'super_admin' AND tenant_id IS NULL;
ALTER TABLE users ALTER COLUMN tenant_id SET NOT NULL;
```

- [ ] **Done:** Verify exibe `22 NO`, `23 YES`, `22 NO`, preserva os dois registros de tenant e comprova SQLSTATE `23502`. Não apagar outros nulos para forçar o rollback.

## Phase 3: Guardas e contratos SQL

> **Execution:** nível 3 sem barreira; 3 tarefas, um subagente independente por tarefa, despachado ao liberar suas dependências aprovadas e commitadas e seu arquivo.

### Task 6: Abortar escopos incompatíveis

**Depends on:** [3, 4]

**Files:**
- Create: `internal/api/middleware/tenant_scope.go`

**Verify:** `go test -count=1 -v ./internal/api/middleware -run 'TestPlatformScopes|TestAuthenticate'`

**Interfaces:** consome T3, `entity.UserRoleSuperAdmin`, `GetTenantID`, `GetUserRole`, `abortWithError`; produz as duas funções Gin abaixo. `RequirePlatformScope` complementa, não substitui `RequireRole`.

- [ ] Reproduzir vermelho. Em `package middleware`, importar `pkg/errors` como `apperrors`:

```go
func RequireTenantUser() gin.HandlerFunc {
    return func(c *gin.Context) {
        if GetUserRole(c)==string(entity.UserRoleSuperAdmin) || GetTenantID(c)=="" {
            abortWithError(c,apperrors.Forbidden("tenant user required"))
            return
        }
        c.Next()
    }
}

func RequirePlatformScope() gin.HandlerFunc {
    return func(c *gin.Context) {
        if GetTenantID(c)!="" {
            abortWithError(c,apperrors.Forbidden("platform scope required"))
            return
        }
        c.Next()
    }
}
```

- [ ] **Done:** Verify verde, inclusive token de refresh recusado como acesso; não usar `MustGetTenantID`, que geraria 401.

### Task 7: Exercitar UUID nulo e defesa INV-001

**Depends on:** [4, 5]

**Files:**
- Create: `internal/infrastructure/database/platform_user_integration_test.go`

**Verify:** `go test -tags=integration -count=1 -v ./internal/infrastructure/database -run '^TestPlatformUserRepository$'`

**Interfaces:** consome `platformDB(t,23)`, `entity.UserRoleSuperAdmin` e `NewUserRepository`; produz `TestPlatformUserRepository(t *testing.T)`.

- [ ] Escrever em `package database`:

```go
func TestPlatformUserRepository(t *testing.T) {
    ctx, db := t.Context(), platformDB(t,23)
    a,b := seedBareTenant(t,ctx,db),seedBareTenant(t,ctx,db)
    r := NewUserRepository(db)
    p := entity.NewUser("","root@test.org","hash","Root",entity.UserRoleSuperAdmin)
    u := entity.NewUser(b,"member@test.org","hash","Member",entity.UserRoleAgent)
    for _, x := range []*entity.User{p,u} {
        x.ID = uuid.NewString()
        require.NoError(t,r.Create(ctx,x))
    }
    var isNull bool
    require.NoError(t,db.Pool.QueryRow(ctx,`SELECT tenant_id IS NULL FROM users WHERE id=$1`,p.ID).Scan(&isNull))
    require.True(t,isNull)
    t.Log("platform tenant_id IS NULL")
    byEmail,err := r.FindByEmail(ctx,p.Email)
    require.NoError(t,err)
    require.Equal(t,p.ID,byEmail.ID)
    require.Empty(t,byEmail.TenantID)
    for _, tc := range []struct{ target *entity.User; scope string }{{p,a},{u,a},{u,""}} {
        forged := *tc.target
        forged.TenantID,forged.Name = tc.scope,"changed"
        for _, err := range []error{r.Update(ctx,&forged),r.Delete(ctx,forged.ID,tc.scope)} {
            var app *apperrors.AppError
            require.ErrorAs(t,err,&app)
            require.Equal(t,apperrors.ErrCodeUserNotFound,app.Code)
        }
        got,err := r.FindByID(ctx,forged.ID)
        require.NoError(t,err)
        require.Equal(t,tc.target.Name,got.Name)
        require.Equal(t,tc.target.TenantID,got.TenantID)
    }
    p.Name="Updated"
    require.NoError(t,r.Update(ctx,p))
    got,err := r.FindByID(ctx,p.ID)
    require.NoError(t,err)
    require.Equal(t,"Updated",got.Name)
    require.Empty(t,got.TenantID)
    members,n,err := r.FindByTenant(ctx,b,NewListParams())
    require.NoError(t,err)
    require.EqualValues(t,1,n)
    require.Len(t,members,1)
    require.Equal(t,u.ID,members[0].ID)
    require.NoError(t,r.Delete(ctx,p.ID,""))
    _,err = r.FindByID(ctx,p.ID)
    require.Error(t,err)
}
```

- [ ] **Done:** capturar falha ao criar o UUID vazio, não erro de migration.

### Task 8: Fixar resultados de observabilidade em dois tenants

**Depends on:** [5]

**Files:**
- Create: `internal/infrastructure/database/platform_observability_integration_test.go`

**Verify:** `go test -tags=integration -count=1 -v ./internal/infrastructure/database -run '^TestPlatformObservability$'`

**Interfaces:** usa schema 23 de T5, `platformDB`, `seedConversation(t,ctx,db) string` e `NewObservabilityRepository(db)`; produz `TestPlatformObservability(t *testing.T)`.

- [ ] Em `package database`, criar uma conversa por tenant, tempos distintos e um log antigo e recente por tenant:

```go
func TestPlatformObservability(t *testing.T) {
    ctx,db := t.Context(),platformDB(t,23)
    r := NewObservabilityRepository(db)
    exec := func(q string,args ...any) {
        t.Helper()
        _,err := db.Pool.Exec(ctx,q,args...)
        require.NoError(t,err)
    }
    var ids,channels [2]string
    for i := range ids {
        conv := seedConversation(t,ctx,db)
        require.NoError(t,db.Pool.QueryRow(ctx,`UPDATE conversations SET
            first_reply_at=created_at+make_interval(secs=>$2::int)
            WHERE id=$1 RETURNING tenant_id,channel_id`,conv,1+2*i).Scan(&ids[i],&channels[i]))
        exec(`INSERT INTO messages(conversation_id,sender_type,content) VALUES ($1,'contact','ok')`,conv)
        exec(`INSERT INTO message_logs(tenant_id,channel_id,level,source,message,created_at)
            VALUES ($1,$2,'error','system','new',now()-interval '1 minute'),
                   ($1,$2,'info','channel','old',now()-interval '40 days')`,ids[i],channels[i])
    }
    for _, tc := range []struct{ scope string; n,avg int64 }{{"",2,2000},{ids[0],1,1000},{ids[1],1,3000}} {
        t.Run("scope-"+tc.scope,func(t *testing.T) {
            f := entity.MessageLogFilter{TenantID:tc.scope,StartDate:time.Now().Add(-time.Hour),
                EndDate:time.Now().Add(time.Hour),Limit:1}
            logs,err := r.GetLogs(ctx,f)
            require.NoError(t,err)
            require.Equal(t,tc.n,logs.Total)
            require.Len(t,logs.Logs,1)
            require.Equal(t,tc.n>1,logs.HasMore)
            if tc.scope!="" { require.Equal(t,tc.scope,logs.Logs[0].TenantID) }
            f.ChannelID,f.Level,f.Source = channels[0],"error","system"
            filtered,err := r.GetLogs(ctx,f)
            require.NoError(t,err)
            require.Equal(t,tc.scope!=ids[1],filtered.Total==1)
            f.Offset=1
            page,err := r.GetLogs(ctx,f)
            require.NoError(t,err)
            require.Empty(t,page.Logs)
            s,err := r.GetSystemStats(ctx,entity.StatsFilter{TenantID:tc.scope,Period:entity.StatsPeriodHour})
            require.NoError(t,err)
            require.Equal(t,tc.n,s.Messages.Total)
            var hourly int64
            for _,h := range s.Messages.PerHour { hourly+=h.Count }
            require.Equal(t,tc.n,hourly)
            require.Len(t,s.Messages.ByChannel,int(tc.n))
            require.EqualValues(t,tc.n,s.Channels.Total)
            require.Equal(t,tc.n,s.Conversations.Active)
            require.Equal(t,tc.avg,s.ResponseTime.AvgMs)
            require.GreaterOrEqual(t,s.ResponseTime.P95Ms,tc.avg)
            require.GreaterOrEqual(t,s.ResponseTime.P99Ms,s.ResponseTime.P95Ms)
            require.Equal(t,tc.n,s.Errors.LastHour)
            require.Equal(t,tc.n,s.Errors.Last24h)
            require.Equal(t,[]entity.SourceErrorCount{{Source:"system",Count:tc.n}},s.Errors.BySource)
            t.Logf("messages=%d errors=%d avg_ms=%d",s.Messages.Total,s.Errors.LastHour,s.ResponseTime.AvgMs)
        })
    }
    n,err := r.CleanupOldLogs(ctx,ids[0],30)
    require.NoError(t,err)
    require.EqualValues(t,1,n)
    var remaining string
    require.NoError(t,db.Pool.QueryRow(ctx,`SELECT tenant_id FROM message_logs WHERE message='old'`).Scan(&remaining))
    require.Equal(t,ids[1],remaining)
    exec(`INSERT INTO message_logs(tenant_id,level,source,message,created_at)
          VALUES ($1,'info','channel','old',now()-interval '40 days')`,ids[0])
    n,err = r.CleanupOldLogs(ctx,"",30)
    require.NoError(t,err)
    require.EqualValues(t,2,n)
    var recent int
    require.NoError(t,db.Pool.QueryRow(ctx,`SELECT count(DISTINCT tenant_id) FROM message_logs WHERE message='new'`).Scan(&recent))
    require.Equal(t,2,recent)
}
```

- [ ] **Done:** registrar falha de escopo vazio em SQL; guardar também erros de codificação de intervalo revelados por pgx.

## Phase 4: Persistência e agregação

> **Execution:** nível 4 sem barreira; 2 tarefas, um subagente independente por tarefa assim que suas dependências estiverem aprovadas e commitadas e o arquivo livre.

### Task 9: Traduzir tenant vazio somente nas operações globais de usuário

**Depends on:** [7]

**Files:**
- Modify: `internal/infrastructure/database/user_repo.go:25-211`

**Verify:** `go test -tags=integration -count=1 -v ./internal/infrastructure/database -run 'TestPlatformUserRepository|TestUserRepository_TenantIsolation_DefenseInDepth'`

**Interfaces:** consome T7; mantém `Create(ctx,*entity.User) error`, `FindByID`/`FindByEmail(ctx,string) (*entity.User,error)`, `Update(ctx,*entity.User) error`, `Delete(ctx,id,tenantID string) error` (ctx é `context.Context`).

- [ ] Reproduzir T7. Substituir somente `VALUES` de Create, início dos dois SELECT globais e predicados de Update e Delete, respectivamente:

```sql
VALUES ($1, NULLIF($2, '')::uuid, $3, $4, $5, $6, $7, $8, $9, $10, $11)
```

```sql
SELECT id, COALESCE(tenant_id::text, ''), email, password_hash, name, role, avatar_url,
       status, last_login_at, created_at, updated_at
```

```sql
WHERE id = $9 AND tenant_id IS NOT DISTINCT FROM NULLIF($10, '')::uuid
```

```sql
DELETE FROM users WHERE id = $1 AND tenant_id IS NOT DISTINCT FROM NULLIF($2, '')::uuid
```

- [ ] **Done:** Verify verde com `RowsAffected()==0` ainda not-found. Conferir `git diff -- internal/infrastructure/database/user_repo.go`: não alterar `FindByTenantAndEmail`, `FindByTenant`, `CountByTenant`, `FindAvailableAgents` ou scanners.

### Task 10: Remover apenas a restrição de tenant no escopo global

**Depends on:** [8]

**Files:**
- Modify: `internal/infrastructure/database/observability_repo.go:44-411`

**Verify:** `go test -tags=integration -count=1 -v ./internal/infrastructure/database -run '^TestPlatformObservability$'`

**Interfaces:** consome T8; preserva `repository.ObservabilityRepository`, `entity.MessageLogFilter`, `entity.StatsFilter`, retornos e períodos.

- [ ] Confirmar vermelho. Em `GetLogs` substituir a construção inicial até `argIdx := 4` pelo trecho abaixo. Manter os filtros seguintes, count e paginação na mesma base:

```go
baseQuery := ` FROM message_logs ml LEFT JOIN channels ch ON ch.id = ml.channel_id
               WHERE ml.created_at >= $1 AND ml.created_at <= $2`
args := []interface{}{filter.StartDate,filter.EndDate}
if filter.TenantID!="" {
    baseQuery += ` AND ml.tenant_id = $3`
    args = append(args,filter.TenantID)
}
argIdx := len(args)+1
```

- [ ] Nas queries fixas manter `$1` como texto e converter apenas `NULLIF`; usar os predicados entre parênteses abaixo. Não aplicar a `GetLogsByChannel`, `CreateLog` ou a outras tabelas. Não interpolar valores.

```sql
-- GetSystemStats: channelQuery, convQuery, rtQuery
-- GetErrorStats: query, bySourceQuery; CleanupOldLogs: query
WHERE ($1::text = '' OR tenant_id = NULLIF($1::text, '')::uuid)
```

```sql
-- GetMessageStats: totalQuery, perHourQuery
WHERE ($1::text = '' OR c.tenant_id = NULLIF($1::text, '')::uuid)
```

```sql
-- GetMessageStats: byChannelQuery
WHERE ($1::text = '' OR ch.tenant_id = NULLIF($1::text, '')::uuid)
```

- [ ] Preservar os `AND` de datas, nível e first reply. Em `totalQuery` e no `LEFT JOIN` de `byChannelQuery` usar `m.created_at >= NOW() - $2::text::interval` para receber `interval` string; em cleanup usar `AND created_at < NOW() - make_interval(days => $2::int)` para receber `retentionDays` int. Em `rtQuery`, converter os agregados para os `int64` de `ResponseTimeStats` e propagar erro SQL no lugar de ocultá-lo (sem dados já resulta em zero):

```sql
SELECT COALESCE(AVG(EXTRACT(EPOCH FROM (first_reply_at-created_at))*1000),0)::bigint AS avg_ms,
       COALESCE(PERCENTILE_CONT(0.95) WITHIN GROUP (ORDER BY EXTRACT(EPOCH FROM (first_reply_at-created_at))*1000),0)::bigint AS p95_ms,
       COALESCE(PERCENTILE_CONT(0.99) WITHIN GROUP (ORDER BY EXTRACT(EPOCH FROM (first_reply_at-created_at))*1000),0)::bigint AS p99_ms
```

```go
if err := r.db.Pool.QueryRow(ctx,rtQuery,filter.TenantID).Scan(&rtStats.AvgMs,&rtStats.P95Ms,&rtStats.P99Ms); err!=nil {
    return nil,err
}
```

- [ ] **Done:** Verify verde nos três escopos; totais `2/1/1`, médias `2000/1000/3000`, cleanup `1` local e `2` global. Preservar erros de `rows.Err()` e `channelRows.Err()` ao concluir os loops de `GetMessageStats` (`if err := rows.Err(); err != nil { return nil, err }` e `if err := channelRows.Err(); err != nil { return nil, err }`).

## Phase 5: Contrato do bootstrap

> **Execution:** nível 5 sem barreira; 1 tarefa, um subagente independente assim que sua dependência estiver aprovada e commitada e o arquivo livre.

### Task 11: Testar bootstrap com base povoada

**Depends on:** [9]

**Files:**
- Create: `internal/infrastructure/database/platform_seed_integration_test.go`

**Verify:** `go test -tags=integration -count=1 -v ./internal/infrastructure/database -run '^TestPlatformSeed'`

**Interfaces:** usa T9 para criar e reler contas reais, `(*PostgresDB).Seed(context.Context) error`; produz `TestPlatformSeed(t *testing.T)`.

- [ ] Em `package database`, isolar envs com `t.Setenv`; testar ausência, valores parciais, conflito e reconciliação:

```go
func TestPlatformSeed(t *testing.T) {
    ctx, db := t.Context(),platformDB(t,23)
    t.Setenv("SEED_RESET_DESTRUCTIVE","false")
    r := NewUserRepository(db)
    u := entity.NewUser(seedBareTenant(t,ctx,db),"taken@test.org","unchanged","Member",entity.UserRoleAgent)
    u.ID=uuid.NewString()
    require.NoError(t,r.Create(ctx,u))
    const email="root@test.org"
    pass:=uuid.NewString()
    seed := func(e,p string) {
        t.Helper()
        t.Setenv("SEED_SUPER_ADMIN_EMAIL",e)
        t.Setenv("SEED_SUPER_ADMIN_PASSWORD",p)
        require.NoError(t,db.Seed(ctx))
    }
    count := func(want int) {
        t.Helper()
        var n int
        require.NoError(t,db.Pool.QueryRow(ctx,`SELECT count(*) FROM users`).Scan(&n))
        require.Equal(t,want,n)
    }
    for _, pair := range [][2]string{{"",""},{"",pass},{email,""},{u.Email,pass}} {
        seed(pair[0],pair[1])
        count(1)
    }
    original,err:=r.FindByID(ctx,u.ID)
    require.NoError(t,err)
    require.Equal(t,u.PasswordHash,original.PasswordHash)
    require.Equal(t,u.Role,original.Role)
    require.Equal(t,u.TenantID,original.TenantID)
    seed(email,pass)
    count(2)
    root := func(password string) *entity.User {
        t.Helper()
        p,err:=r.FindByEmail(ctx,email)
        require.NoError(t,err)
        require.Empty(t,p.TenantID)
        require.Equal(t,entity.UserRoleSuperAdmin,p.Role)
        require.Equal(t,entity.UserStatusActive,p.Status)
        require.NoError(t,bcrypt.CompareHashAndPassword([]byte(p.PasswordHash),[]byte(password)))
        return p
    }
    p:=root(pass)
    seed(email,pass)
    count(2)
    again:=root(pass)
    require.Equal(t,p.ID,again.ID)
    require.Equal(t,p.PasswordHash,again.PasswordHash)
    p.Status=entity.UserStatusInactive
    require.NoError(t,r.Update(ctx,p))
    next:=uuid.NewString()
    seed(email,next)
    count(2)
    require.Equal(t,p.ID,root(next).ID)
    seed("","")
    count(2)
    require.Equal(t,p.ID,root(next).ID)
}

func TestPlatformSeedReservedDemoEmail(t *testing.T) {
    db:=platformDB(t,23)
    t.Setenv("SEED_RESET_DESTRUCTIVE","false")
    t.Setenv("SEED_SUPER_ADMIN_EMAIL","admin@demo.com")
    t.Setenv("SEED_SUPER_ADMIN_PASSWORD",uuid.NewString())
    require.NoError(t,db.Seed(t.Context()))
    var total,platform int
    require.NoError(t,db.Pool.QueryRow(t.Context(),`SELECT count(*),count(*) FILTER
        (WHERE tenant_id IS NULL AND role='super_admin') FROM users WHERE email='admin@demo.com'`).Scan(&total,&platform))
    require.Equal(t,1,total)
    require.Equal(t,1,platform)
}
```

- [ ] **Done:** Verify falha em `count(2)` porque hoje `users > 0` impede o bootstrap e a conta demo não é de plataforma. O seed demo atual imprime a senha aleatória: excluir essa linha do relato. Conferir no verde também os níveis de log de T12.

## Phase 6: Bootstrap idempotente

> **Execution:** nível 6 sem barreira; 1 tarefa, um subagente independente despachado ao liberar a dependência aprovada e commitada e o arquivo.

### Task 12: Garantir a identidade configurada sem promover outra conta

**Depends on:** [11]

**Files:**
- Modify: `internal/infrastructure/database/seed.go:3-75`

**Verify:** `go test -tags=integration -count=1 -v ./internal/infrastructure/database -run 'TestPlatformSeed|TestSeedResetDestructive|TestGenerateSeedPassword'`

**Interfaces:** consome T11; produz `(*PostgresDB).SeedSuperAdmin(ctx context.Context) error` e preserva `Seed(ctx context.Context) error`.

- [ ] Reproduzir vermelho. A unicidade atual é `(tenant_id,email)`, incapaz de serializar duas inserções com `NULL`. Usar transação curta com lock no bootstrap configurado; não usar `FindByEmail` isoladamente, pois poderia escolher uma conta arbitrária entre duplicatas. Não expor segredo no logger. Inserir o método:

```go
func (db *PostgresDB) SeedSuperAdmin(ctx context.Context) error {
    email:=strings.TrimSpace(os.Getenv("SEED_SUPER_ADMIN_EMAIL"))
    password:=os.Getenv("SEED_SUPER_ADMIN_PASSWORD")
    if email=="" || password=="" {
        logger.Warn("Super admin bootstrap skipped: missing credentials")
        return nil
    }
    tx,err:=db.Pool.Begin(ctx)
    if err!=nil { return err }
    defer tx.Rollback(ctx)
    if _,err=tx.Exec(ctx,`LOCK TABLE users IN SHARE ROW EXCLUSIVE MODE`); err!=nil { return err }
    var count int
    var eligible bool
    var hash,status string
    err=tx.QueryRow(ctx,`SELECT count(*),COALESCE(bool_and(tenant_id IS NULL AND role=$2),false),
        COALESCE(min(password_hash),''),COALESCE(min(status),'') FROM users WHERE email=$1`,
        email,string(entity.UserRoleSuperAdmin)).Scan(&count,&eligible,&hash,&status)
    if err!=nil { return err }
    if count>1 || (count==1 && !eligible) {
        logger.Error("Super admin bootstrap skipped: email already in use")
        return nil
    }
    if count==0 || bcrypt.CompareHashAndPassword([]byte(hash),[]byte(password))!=nil {
        b,err:=bcrypt.GenerateFromPassword([]byte(password),bcrypt.DefaultCost)
        if err!=nil { return err }
        hash=string(b)
    } else if status==string(entity.UserStatusActive) {
        return nil
    }
    if count==0 {
        _,err=tx.Exec(ctx,`INSERT INTO users(tenant_id,email,password_hash,name,role,status)
            VALUES(NULL,$1,$2,'Super Admin',$3,'active')`,email,hash,string(entity.UserRoleSuperAdmin))
    } else {
        _,err=tx.Exec(ctx,`UPDATE users SET password_hash=$2,status='active',updated_at=now()
            WHERE email=$1 AND tenant_id IS NULL AND role=$3`,email,hash,string(entity.UserRoleSuperAdmin))
    }
    if err!=nil { return err }
    return tx.Commit(ctx)
}
```

- [ ] Em `Seed` manter a contagem **anterior** ao bootstrap para não suprimir demo em banco vazio. Mover o bloco existente `if userCount > 0` para depois do reset opt-in e do bootstrap. No reset mudar apenas a condição para `if userCount == 0 && seedResetDestructiveEnabled()`, garantindo que ele nunca apague a conta recém-criada nem dados de base ocupada. Imediatamente após o reset inserir:

```go
if err := db.SeedSuperAdmin(ctx); err != nil { return err }
if userCount > 0 {
    logger.Info("Database already seeded, skipping...")
    return nil
}
email:=strings.TrimSpace(os.Getenv("SEED_SUPER_ADMIN_EMAIL"))
if os.Getenv("SEED_SUPER_ADMIN_PASSWORD")!="" && (email=="admin@demo.com" || email=="agent@demo.com") {
    logger.Warn("Demo seed skipped: reserved platform email")
    return nil
}
```

- [ ] **Done:** Verify verde, saída `WARN` para ausência/parcial e `ERROR` para e-mail ocupado, sem senha de plataforma. Conferir que erro SQL ou bcrypt retorna ao chamador e não vira criação alternativa. Explicitar no relato: com as duas envs persistentes o próximo startup reconcilia senha/status da conta de plataforma configurada, inclusive após mudança via `/me/password`.

## Phase 7: Contrato de borda HTTP

> **Execution:** nível 7 sem barreira; 1 tarefa, um subagente independente assim que as dependências estiverem aprovadas e commitadas e o arquivo livre.

### Task 13: Provar startup, login, refresh, isolamento e observabilidade ponta a ponta

**Depends on:** [6, 10, 12]

**Files:**
- Create: `cmd/server/platform_integration_test.go`

**Verify:** `go test -tags=integration -count=1 -v ./cmd/server -run '^TestPlatformHTTP$'`

**Interfaces:** usa guardas T6 via grupos de produção, SQL T10, bootstrap T12. Especifica `seedStartup(ctx context.Context, db *database.PostgresDB, demo bool) error` e `registerAccessGroups(api *gin.RouterGroup, auth *middleware.AuthMiddleware, limiter *middleware.RateLimiter, profile *handlers.AuthHandler, obs *handlers.ObservabilityHandler) *gin.RouterGroup`. O retorno é o grupo `protected` real; os três handlers de negócio de tenant serão sentinelas. O teste não reconstrói as guardas, `/me` ou o grupo de observabilidade.

- [ ] Em `package main` abrir o PostgreSQL descartável com as mesmas envs (helpers privados de `package database` não são exportados). Exercitar o ramo sem demo primeiro sem envs e depois com credenciais; conectar os handlers reais. Blocos seguintes são sequenciais, no mesmo arquivo:

```go
func TestPlatformHTTP(t *testing.T) {
    ctx:=t.Context()
    require.Equal(t,"127.0.0.1",os.Getenv("LINKTOR_DATABASE_HOST"))
    require.Equal(t,"linktor_track_a_test",os.Getenv("LINKTOR_DATABASE_DATABASE"))
    port,err:=strconv.Atoi(os.Getenv("LINKTOR_DATABASE_PORT"))
    require.NoError(t,err)
    db,err:=database.NewPostgresDB(&config.DatabaseConfig{
        Host:"127.0.0.1",Port:port,Database:"linktor_track_a_test",SSLMode:"disable",
        User:os.Getenv("LINKTOR_DATABASE_USER"),Password:os.Getenv("LINKTOR_DATABASE_PASSWORD"),
        MaxOpenConns:5,MaxIdleConns:1,MaxLifetime:5,
    })
    require.NoError(t,err)
    defer db.Close()
    exec:=func(q string,args ...any) {
        t.Helper()
        _,err:=db.Pool.Exec(ctx,q,args...)
        require.NoError(t,err)
    }
    exec(`DROP SCHEMA public CASCADE; CREATE SCHEMA public`)
    require.NoError(t,db.RunMigrations(ctx))
    t.Setenv("SEED_RESET_DESTRUCTIVE","false")
    t.Setenv("SEED_SUPER_ADMIN_EMAIL","")
    t.Setenv("SEED_SUPER_ADMIN_PASSWORD","")
    require.NoError(t,seedStartup(ctx,db,false))
    var n int
    require.NoError(t,db.Pool.QueryRow(ctx,`SELECT count(*) FROM users`).Scan(&n))
    require.Zero(t,n)
    pass:=uuid.NewString()
    t.Setenv("SEED_SUPER_ADMIN_EMAIL","root@test.org")
    t.Setenv("SEED_SUPER_ADMIN_PASSWORD",pass)
    require.NoError(t,seedStartup(ctx,db,false))
    require.NoError(t,db.Pool.QueryRow(ctx,`SELECT count(*) FROM tenants`).Scan(&n))
    require.Zero(t,n)
    users:=database.NewUserRepository(db)
    auth:=service.NewAuthService(users,&config.JWTConfig{Secret:uuid.NewString(),Issuer:"track-a",AccessTokenTTL:15,RefreshTokenTTL:168})
    keys:=service.NewAPIKeyService(database.NewAPIKeyRepository(db))
    profile:=handlers.NewAuthHandler(auth,service.NewUserService(users,nil),handlers.AuthCookieConfig{})
    obsService:=service.NewObservabilityService(database.NewObservabilityRepository(db),nil)
    obs:=handlers.NewObservabilityHandler(obsService)
    r:=gin.New()
    r.Use(func(c *gin.Context) {
        c.Next()
        if c.FullPath()=="/api/v1/me" && c.Writer.Status()==200 {
            tenant,ok:=c.Get(middleware.TenantIDKey)
            require.True(t,ok)
            require.Equal(t,"",tenant)
            require.Equal(t,"super_admin",middleware.GetUserRole(c))
        }
    })
    api:=r.Group("/api/v1")
    api.POST("/auth/login",profile.Login)
    api.POST("/auth/refresh",profile.RefreshToken)
    protected:=registerAccessGroups(api,middleware.NewAuthMiddleware(auth,keys),nil,profile,obs)
    for _,path:=range []string{"/tenant","/users","/conversations"} {
        protected.GET(path,func(c *gin.Context){ c.Status(204) })
    }
    call:=func(method,path,token string,body any,want int) []byte {
        t.Helper()
        b,err:=json.Marshal(body)
        require.NoError(t,err)
        req:=httptest.NewRequest(method,"/api/v1"+path,bytes.NewReader(b))
        req.Header.Set("Content-Type","application/json")
        if strings.HasPrefix(token,"key:") {
            req.Header.Set(middleware.APIKeyHeader,strings.TrimPrefix(token,"key:"))
        } else if token!="" { req.Header.Set("Authorization","Bearer "+token) }
        w:=httptest.NewRecorder()
        r.ServeHTTP(w,req)
        require.Equal(t,want,w.Code,method,path)
        if want==403 { require.Contains(t,w.Body.String(),`"code":"FORBIDDEN"`) }
        t.Logf("%s %s -> %d",method,path,w.Code)
        return w.Body.Bytes()
    }
    login:=func(email string) handlers.LoginResponse {
        var out struct{ Data handlers.LoginResponse `json:"data"` }
        require.NoError(t,json.Unmarshal(call("POST","/auth/login","",gin.H{"email":email,"password":pass},200),&out))
        require.NotEmpty(t,out.Data.AccessToken)
        require.NotEmpty(t,out.Data.RefreshToken)
        return out.Data
    }
    root:=login("root@test.org")
    var refreshed struct{ Data handlers.RefreshResponse `json:"data"` }
    require.NoError(t,json.Unmarshal(call("POST","/auth/refresh","",gin.H{"refresh_token":root.RefreshToken},200),&refreshed))
    require.NotEmpty(t,refreshed.Data.RefreshToken)
    for _,tok:=range []string{root.AccessToken,refreshed.Data.AccessToken} {
        claims,err:=auth.ValidateAccessToken(tok)
        require.NoError(t,err)
        require.Equal(t,"super_admin",claims.Role)
        require.Empty(t,claims.TenantID)
        require.Equal(t,root.User.ID,claims.UserID)
        me:=call("GET","/me",tok,nil,200)
        require.Contains(t,string(me),`"tenant_id":""`)
        require.Contains(t,string(me),`"role":"super_admin"`)
    }
    token:=refreshed.Data.AccessToken
    call("PUT","/me",token,gin.H{"name":"Updated"},200)
    require.Contains(t,string(call("GET","/me",token,nil,200)),`"name":"Updated"`)
    for _,path:=range []string{"/tenant","/users","/conversations"} { call("GET",path,token,nil,403) }
    for _,bad:=range []string{"","invalid",root.RefreshToken} {
        for _,path:=range []string{"/me","/tenant","/observability/logs"} { call("GET",path,bad,nil,401) }
    }
```

- [ ] Continuar a função com duas organizações, uma mensagem e dois logs por organização. Usar o serviço com tenant preenchido como controle, sem alterar o roteamento de produção:

```go
    ids:=[]string{uuid.NewString(),uuid.NewString()}
    for _,id:=range ids {
        ch,contact,conv:=uuid.NewString(),uuid.NewString(),uuid.NewString()
        exec(`INSERT INTO tenants(id,name,slug) VALUES ($1,'Test',$2)`,id,"t-"+id)
        exec(`INSERT INTO channels(id,tenant_id,name,type) VALUES ($1,$2,'Channel','webchat')`,ch,id)
        exec(`INSERT INTO contacts(id,tenant_id,name) VALUES ($1,$2,'Test')`,contact,id)
        exec(`INSERT INTO conversations(id,tenant_id,channel_id,contact_id) VALUES ($1,$2,$3,$4)`,conv,id,ch,contact)
        exec(`INSERT INTO messages(conversation_id,sender_type,content) VALUES ($1,'contact','text')`,conv)
        exec(`INSERT INTO message_logs(tenant_id,level,source,message,created_at)
              VALUES ($1,'error','system','new',now()-interval '1 minute'),
                     ($1,'info','channel','old',now()-interval '40 days')`,id)
    }
    local,err:=obsService.GetSystemStats(ctx,ids[0],entity.StatsPeriodDay)
    require.NoError(t,err)
    require.EqualValues(t,1,local.Messages.Total)
    localLogs,err:=obsService.GetLogs(ctx,ids[0],"","","",time.Now().Add(-time.Hour),time.Now(),10,0)
    require.NoError(t,err)
    require.Len(t,localLogs.Logs,1)
    require.Equal(t,ids[0],localLogs.Logs[0].TenantID)
    removed,err:=obsService.CleanupOldLogs(ctx,ids[0],30)
    require.NoError(t,err)
    require.EqualValues(t,1,removed)
    require.NoError(t,db.Pool.QueryRow(ctx,`SELECT count(*) FROM message_logs WHERE tenant_id=$1 AND message='old'`,ids[1]).Scan(&n))
    require.Equal(t,1,n)
    exec(`INSERT INTO message_logs(tenant_id,level,source,message,created_at)
          VALUES ($1,'info','channel','old',now()-interval '40 days')`,ids[0])
    key,err:=keys.Create(ctx,&service.CreateAPIKeyInput{TenantID:ids[0],Name:"Test"})
    require.NoError(t,err)
    hash,err:=bcrypt.GenerateFromPassword([]byte(pass),bcrypt.MinCost)
    require.NoError(t,err)
    for _,role:=range []string{"admin","owner","supervisor","agent","api","super_admin"} {
        t.Logf("tenant role=%s",role)
        credential:="key:"+key.Key
        if role!="api" {
            u:=entity.NewUser(ids[0],role+"@test.org",string(hash),"Tenant",entity.UserRole(role))
            u.ID=uuid.NewString()
            require.NoError(t,users.Create(ctx,u))
            credential=login(u.Email).AccessToken
        }
        for _,path:=range []string{"/logs","/stats","/queue","/queue/stream","/whatsapp-version"} {
            call("GET","/observability"+path,credential,nil,403)
        }
        for _,path:=range []string{"/logs/cleanup","/queue/reset-consumer","/whatsapp-version/check"} {
            call("POST","/observability"+path,credential,nil,403)
        }
        if role!="super_admin" { call("GET","/tenant",credential,nil,204) }
    }
```

- [ ] Concluir a função com respostas reais (logs/stats/cleanup **sem** envelope `data`), conferir persistência e senha:

```go
    var logs entity.LogsResponse
    require.NoError(t,json.Unmarshal(call("GET","/observability/logs",token,nil,200),&logs))
    require.EqualValues(t,2,logs.Total)
    require.Len(t,logs.Logs,2)
    require.ElementsMatch(t,ids,[]string{logs.Logs[0].TenantID,logs.Logs[1].TenantID})
    var stats entity.SystemStats
    require.NoError(t,json.Unmarshal(call("GET","/observability/stats",token,nil,200),&stats))
    require.EqualValues(t,2,stats.Messages.Total)
    require.EqualValues(t,2,stats.Errors.Last24h)
    require.Equal(t,2,stats.Channels.Total)
    require.EqualValues(t,2,stats.Conversations.Active)
    result:=call("POST","/observability/logs/cleanup",token,gin.H{"retention_days":30},200)
    require.JSONEq(t,`{"success":true,"deleted_count":2}`,string(result))
    for _,id:=range ids {
        var total,recent int
        require.NoError(t,db.Pool.QueryRow(ctx,`SELECT count(*),count(*) FILTER(WHERE message='new')
            FROM message_logs WHERE tenant_id=$1`,id).Scan(&total,&recent))
        require.Equal(t,1,total)
        require.Equal(t,1,recent)
    }
    t.Logf("tenants=%v logs=%d messages=%d removed=2 retained=2",ids,logs.Total,stats.Messages.Total)
    next:=uuid.NewString()
    call("PUT","/me/password",token,gin.H{"current_password":pass,"new_password":next},200)
    pass=next
    require.Equal(t,root.User.ID,login("root@test.org").User.ID)
}
```

- [ ] **Done:** Verify vermelho pelos dois símbolos de composição ausentes. Não chamar NATS ou WhatsApp externos: para filas e versão, matrizes de negação antes dos handlers; sucesso real de plataforma comprovado em logs/stats/cleanup. O controlador deve confirmar as rotas de tenant no diff da T14, além das sentinelas.

## Phase 8: Integração no servidor

> **Execution:** nível 8 sem barreira; 1 tarefa, um subagente independente ao liberar a dependência aprovada e commitada e o arquivo.

### Task 14: Ligar bootstrap e grupos de acesso na composição de produção

**Depends on:** [13]

**Files:**
- Modify: `cmd/server/main.go:170-177,1318-1329,1581-1593`

**Verify:** `go test -tags=integration -count=1 -v ./cmd/server -run '^TestPlatformHTTP$'`

**Interfaces:** satisfaz ambos os helpers da T13; recebe os objetos já construídos em `main`, entrega `protected *gin.RouterGroup` e mantém o ponto de montagem `platform` para B/E.

- [ ] Confirmar vermelho. Substituir apenas a decisão de seed após `RunMigrations` por:

```go
demo := cfg.Server.Mode != "release" || os.Getenv("LINKTOR_SEED_DEMO") == "true"
if err := seedStartup(context.Background(),db,demo); err!=nil {
    logger.Error("Failed to seed database: "+err.Error())
}
```

- [ ] Fora de `main`, definir os helpers. O limitador existente deve preceder todos os filhos; manter métodos, caminhos e handlers, sem prefixo `/platform` ou `/protected`:

```go
func seedStartup(ctx context.Context,db *database.PostgresDB,demo bool) error {
    if demo { return db.Seed(ctx) }
    logger.Info("Skipping demo database seed in release mode")
    return db.SeedSuperAdmin(ctx)
}

func registerAccessGroups(api *gin.RouterGroup,auth *middleware.AuthMiddleware,limiter *middleware.RateLimiter,
    profile *handlers.AuthHandler,obs *handlers.ObservabilityHandler) *gin.RouterGroup {
    authenticated:=api.Group("",auth.Authenticate())
    if limiter!=nil { authenticated.Use(limiter.Limit()) }
    authenticated.GET("/me",profile.Me)
    authenticated.PUT("/me",profile.UpdateMe)
    authenticated.PUT("/me/password",profile.ChangePassword)

    platform:=authenticated.Group("",auth.RequireRole(string(entity.UserRoleSuperAdmin)),middleware.RequirePlatformScope())
    observability:=platform.Group("/observability")
    observability.GET("/logs",obs.GetLogs)
    observability.POST("/logs/cleanup",obs.CleanupLogs)
    observability.GET("/queue",obs.GetQueueStats)
    observability.GET("/queue/:stream",obs.GetStreamInfo)
    observability.POST("/queue/reset-consumer",obs.ResetConsumer)
    observability.GET("/stats",obs.GetSystemStats)
    observability.GET("/whatsapp-version",handlers.GetWhatsAppClientVersion)
    observability.POST("/whatsapp-version/check",handlers.CheckWhatsAppClientVersion)

    protected:=authenticated.Group("",middleware.RequireTenantUser())
    return protected
}
```

- [ ] Em `main`, substituir a criação de `protected`, `Use` e três rotas de perfil pela linha seguinte, preservando o bloco `{` que começa agora com widget-token. Remover o antigo bloco `// Observability` inteiro, inclusive `RequireRole("admin", "owner")` **somente nele**.

```go
protected := registerAccessGroups(api,authMiddleware,rateLimiter,authHandler,observabilityHandler)
```

- [ ] **Done:** Verify verde; `git diff e57fc38 -- cmd/server/main.go` confirma que todo registro de tenant continua sob `protected`, inclusive `protected.GET("/tenant",...)`, `protected.Group("/conversations")` e `protected.Group("/users")` com seus escopos, papéis e auditoria preservados. Conferir que não há segundo registro de `/me` ou `/observability`, que login/refresh, webhooks, mídia pública e WebSockets não foram movidos. Registrar o diff de grupos e a matriz HTTP.

## Rastreabilidade e gate de saída — controlador, sem nova escrita

| Critério de aceite da spec 01 | Tarefas | Verificação e evidência exigida |
|---|---|---|
| 1. Papel de plataforma sem tenant; migration aplica/reverte | 1, 2, 4, 5, 7, 9, 13, 14 | `TestPlatformRole`, `TestMigration00023Platform`, `TestPlatformUserRepository`, `TestUserRepository_TenantIsolation_DefenseInDepth`: JSON, RBAC sem super, wildcard owner, `22 NO → 23 YES → 22 NO`, NULL real, CRUD/guardas; `TestPlatformHTTP`: login e refresh com claims vazias. |
| 2. Observabilidade exclusiva, tenant 403, logs/stats/cleanup globais | 3, 6, 8, 10, 13, 14 | `TestPlatformScopes`, `TestPlatformObservability`, `TestPlatformHTTP`: negação para os cinco papéis de tenant inclusive API key nos oito caminhos; 200 nos três handlers com SQL real, dois IDs, métricas e logs de ambos, dois antigos apagados e recentes preservados, controle local restrito. |
| 3. Super recebe 403 nas rotas de tenant; `/me` funciona | 3, 6, 13, 14 | `TestPlatformScopes` + `TestPlatformHTTP` + diff de T14: grupo inteiro com guarda, 403 `FORBIDDEN` nos três caminhos, 401 ausente/inválido, GET/PUT de perfil e PUT de senha 200 com releitura e novo login. |
| 4. Bootstrap só com credenciais explícitas | 11, 12, 13, 14 | `TestPlatformSeed` e `TestPlatformHTTP`: ausência/parcial, aviso, conflito com erro sem sobrescrita, bcrypt ativo e idempotência, base povoada, release sem demo. |
| 5. Vet, build e testes da área verdes | 1–14 e comandos abaixo | Saídas por SHA, inclusive compilação dos mocks de handlers/serviços e integração real sem cache. |

- [ ] Com todas as tarefas aprovadas e commitadas, executar na raiz no mesmo SHA, usando a preparação PostgreSQL acima para os comandos `integration`. Interromper em qualquer exit code não zero:

```powershell
git rev-parse HEAD
git status --short
git diff --check e57fc38..HEAD
go vet ./...
go build ./...
go test ./internal/api/middleware/... ./internal/infrastructure/database/... ./internal/application/service/...
go test -count=1 ./internal/domain/entity/... ./internal/api/handlers/... ./cmd/server/... ./pkg/testutil/...
go test -count=1 -v ./internal/domain/entity ./internal/api/middleware -run 'TestPlatformRole|TestPlatformScopes|TestAuthenticate'
go test -tags=integration -count=1 -v ./internal/infrastructure/database -run 'TestMigration00023Platform|TestPlatformUserRepository|TestUserRepository_TenantIsolation_DefenseInDepth|TestPlatformSeed|TestPlatformObservability'
go test -tags=integration -count=1 -v ./cmd/server -run '^TestPlatformHTTP$'
```

- [ ] Anexar ao relato da Task 14 do orquestrador as saídas vermelho → verde de **1→4, 2→5, 3→6, 7→9, 8→10, 11→12, 13→14**, níveis de log, resultado dos cinco critérios e SHA. Repetir gates e revisão após rebase, conforme Tasks 15–16 do orquestrador. Não abrir PR nem liberar as trilhas dependentes com falha, ausência de evidência ou teste pulado.
