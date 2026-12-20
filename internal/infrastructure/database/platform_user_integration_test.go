//go:build integration

package database

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/domain/entity"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestPlatformUserRepository(t *testing.T) {
	ctx, db := t.Context(), platformDB(t, 23)
	a, b := seedBareTenant(t, ctx, db), seedBareTenant(t, ctx, db)
	r := NewUserRepository(db)
	p := entity.NewUser("", "root@test.org", "hash", "Root", entity.UserRoleSuperAdmin)
	u := entity.NewUser(b, "member@test.org", "hash", "Member", entity.UserRoleAgent)
	for _, x := range []*entity.User{p, u} {
		x.ID = uuid.NewString()
		require.NoError(t, r.Create(ctx, x))
	}
	var isNull bool
	require.NoError(t, db.Pool.QueryRow(ctx, `SELECT tenant_id IS NULL FROM users WHERE id=$1`, p.ID).Scan(&isNull))
	require.True(t, isNull)
	t.Log("platform tenant_id IS NULL")
	byEmail, err := r.FindByEmail(ctx, p.Email)
	require.NoError(t, err)
	require.Equal(t, p.ID, byEmail.ID)
	require.Empty(t, byEmail.TenantID)
	for _, tc := range []struct {
		target *entity.User
		scope  string
	}{
		{p, a}, {u, a}, {u, ""},
	} {
		forged := *tc.target
		forged.TenantID, forged.Name = tc.scope, "changed"
		for _, err := range []error{r.Update(ctx, &forged), r.Delete(ctx, forged.ID, tc.scope)} {
			var app *apperrors.AppError
			require.ErrorAs(t, err, &app)
			require.Equal(t, apperrors.ErrCodeUserNotFound, app.Code)
		}
		got, err := r.FindByID(ctx, forged.ID)
		require.NoError(t, err)
		require.Equal(t, tc.target.Name, got.Name)
		require.Equal(t, tc.target.TenantID, got.TenantID)
	}
	for _, dup := range []*entity.User{
		entity.NewUser(a, p.Email, "hash", "Dup", entity.UserRoleAgent),
		entity.NewUser("", u.Email, "hash", "Dup", entity.UserRoleSuperAdmin),
	} {
		dup.ID = uuid.NewString()
		err := r.Create(ctx, dup)
		var app *apperrors.AppError
		require.ErrorAs(t, err, &app)
		require.Equal(t, apperrors.ErrCodeConflict, app.Code)
		_, err = r.FindByID(ctx, dup.ID)
		require.Error(t, err)
	}
	_, err = db.Pool.Exec(ctx, `INSERT INTO users(tenant_id,email,password_hash,name,role)
		VALUES ($1,$2,'h','Legacy','agent')`, a, p.Email)
	require.NoError(t, err)
	legacy, err := r.FindByEmail(ctx, p.Email)
	require.NoError(t, err)
	require.Equal(t, p.ID, legacy.ID)
	require.Empty(t, legacy.TenantID)
	p.Name = "Updated"
	require.NoError(t, r.Update(ctx, p))
	got, err := r.FindByID(ctx, p.ID)
	require.NoError(t, err)
	require.Equal(t, "Updated", got.Name)
	require.Empty(t, got.TenantID)
	members, n, err := r.FindByTenant(ctx, b, NewListParams())
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
	require.Len(t, members, 1)
	require.Equal(t, u.ID, members[0].ID)
	require.NoError(t, r.Delete(ctx, p.ID, ""))
	_, err = r.FindByID(ctx, p.ID)
	require.Error(t, err)
}

// TestPlatformUserRepository_ConcurrentCreatesAcrossTenants races several
// tenants creating the same email (in mixed case). The per-email advisory lock
// serializes them, so exactly one insert wins and all others conflict.
func TestPlatformUserRepository_ConcurrentCreatesAcrossTenants(t *testing.T) {
	ctx, db := t.Context(), platformDB(t, 23)
	r := NewUserRepository(db)
	email := "race@test.org"
	variants := []string{email, "Race@Test.Org", "RACE@TEST.ORG"}
	const n = 8

	start := make(chan struct{})
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		tenantID := seedBareTenant(t, ctx, db)
		u := entity.NewUser(tenantID, variants[i%len(variants)], "hash", "Racer "+uuid.NewString(), entity.UserRoleAgent)
		u.ID = uuid.NewString()
		go func() {
			<-start
			errs <- r.Create(ctx, u)
		}()
	}
	close(start)

	successes, conflicts := 0, 0
	for i := 0; i < n; i++ {
		err := <-errs
		if err == nil {
			successes++
			continue
		}
		var app *apperrors.AppError
		require.ErrorAs(t, err, &app)
		require.Equal(t, apperrors.ErrCodeConflict, app.Code)
		conflicts++
	}
	require.Equal(t, 1, successes)
	require.Equal(t, n-1, conflicts)

	var rows int
	require.NoError(t, db.Pool.QueryRow(ctx, `SELECT count(*) FROM users WHERE LOWER(email)=$1`, email).Scan(&rows))
	require.Equal(t, 1, rows)
	var storedEmail string
	require.NoError(t, db.Pool.QueryRow(ctx, `SELECT email FROM users WHERE LOWER(email)=$1`, email).Scan(&storedEmail))
	require.Contains(t, variants, storedEmail, "persisted email must keep the caller's value")
}

// TestPlatformUserRepository_EmailUniqueness covers the global case-insensitive
// email contract in both directions: persisted emails keep the caller's value,
// while collision checks ignore case and whitespace on the comparison key.
func TestPlatformUserRepository_EmailUniqueness(t *testing.T) {
	ctx, db := t.Context(), platformDB(t, 23)
	r := NewUserRepository(db)
	a, b, c := seedBareTenant(t, ctx, db), seedBareTenant(t, ctx, db), seedBareTenant(t, ctx, db)

	platform := entity.NewUser("", "Root@Test.Org", "hash", "Root", entity.UserRoleSuperAdmin)
	platform.ID = uuid.NewString()
	require.NoError(t, r.Create(ctx, platform))
	got, err := r.FindByID(ctx, platform.ID)
	require.NoError(t, err)
	require.Equal(t, "Root@Test.Org", got.Email)

	tenantUser := entity.NewUser(a, "Member@Test.Org", "hash", "Member", entity.UserRoleAgent)
	tenantUser.ID = uuid.NewString()
	require.NoError(t, r.Create(ctx, tenantUser))
	got, err = r.FindByID(ctx, tenantUser.ID)
	require.NoError(t, err)
	require.Equal(t, "Member@Test.Org", got.Email)

	lowerUser := entity.NewUser(a, "lower@test.org", "hash", "Lower", entity.UserRoleAgent)
	lowerUser.ID = uuid.NewString()
	require.NoError(t, r.Create(ctx, lowerUser))

	for _, tc := range []struct{ tenantID, email string }{
		{b, " root@test.org "},
		{b, "ROOT@TEST.ORG"},
		{"", "member@test.org"},
		{c, "  MEMBER@test.ORG"},
		{b, "LOWER@TEST.ORG"},
		{c, "Lower@Test.Org"},
	} {
		dup := entity.NewUser(tc.tenantID, tc.email, "hash", "Dup", entity.UserRoleAgent)
		dup.ID = uuid.NewString()
		err := r.Create(ctx, dup)
		var app *apperrors.AppError
		require.ErrorAs(t, err, &app, tc.email)
		require.Equal(t, apperrors.ErrCodeConflict, app.Code, tc.email)
		_, err = r.FindByID(ctx, dup.ID)
		require.Error(t, err, "conflicting create must insert nothing")

		var n int
		require.NoError(t, db.Pool.QueryRow(ctx,
			`SELECT count(*) FROM users WHERE LOWER(email)=$1`,
			strings.ToLower(strings.TrimSpace(tc.email))).Scan(&n))
		require.Equal(t, 1, n, tc.email)
	}
}

// TestPlatformUserRepository_CreateWaitsForEmailLock holds the per-email
// advisory lock on a separate transaction and proves Create blocks before its
// collision check: a conflicting row committed while it waits turns the
// blocked Create into a CONFLICT instead of a second insert.
func TestPlatformUserRepository_CreateWaitsForEmailLock(t *testing.T) {
	ctx, db := t.Context(), platformDB(t, 23)
	r := NewUserRepository(db)
	tenantID := seedBareTenant(t, ctx, db)
	email := "held@test.org"

	tx, err := db.Pool.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(ctx)
	key, err := lockEmail(ctx, tx, "  HELD@TEST.ORG ")
	require.NoError(t, err)
	require.Equal(t, email, key)

	u := entity.NewUser(tenantID, email, "hash", "Racer", entity.UserRoleAgent)
	u.ID = uuid.NewString()
	errCh := make(chan error, 1)
	go func() { errCh <- r.Create(ctx, u) }()

	require.Eventually(t, func() bool {
		var waiting int
		if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM pg_locks
			WHERE locktype='advisory' AND NOT granted`).Scan(&waiting); err != nil {
			return false
		}
		return waiting > 0
	}, 5*time.Second, 10*time.Millisecond, "Create must wait on the per-email advisory lock")

	other := uuid.NewString()
	_, err = db.Pool.Exec(ctx, `INSERT INTO users(id,tenant_id,email,password_hash,name,role)
		VALUES ($1,$2,$3,'hash','Winner','agent')`, other, tenantID, strings.ToUpper(email))
	require.NoError(t, err)
	require.NoError(t, tx.Commit(ctx))

	err = <-errCh
	var app *apperrors.AppError
	require.ErrorAs(t, err, &app)
	require.Equal(t, apperrors.ErrCodeConflict, app.Code)

	var n int
	require.NoError(t, db.Pool.QueryRow(ctx, `SELECT count(*) FROM users WHERE LOWER(email)=$1`, email).Scan(&n))
	require.Equal(t, 1, n)
	_, err = r.FindByID(ctx, u.ID)
	require.Error(t, err)
}

// TestPlatformUserRepository_FieldSpecificUpdates verifies the four write
// methods only touch their own columns, keep the tenant predicate, and that a
// stale snapshot write cannot restore credentials, email or status.
func TestPlatformUserRepository_FieldSpecificUpdates(t *testing.T) {
	ctx, db := t.Context(), platformDB(t, 23)
	r := NewUserRepository(db)
	a, b := seedBareTenant(t, ctx, db), seedBareTenant(t, ctx, db)
	originalHash := "original-hash"
	u := entity.NewUser(a, "writes@test.org", originalHash, "Original", entity.UserRoleAgent)
	u.ID = uuid.NewString()
	require.NoError(t, r.Create(ctx, u))
	p := entity.NewUser("", "root-writes@test.org", originalHash, "Root", entity.UserRoleSuperAdmin)
	p.ID = uuid.NewString()
	require.NoError(t, r.Create(ctx, p))

	stale, err := r.FindByID(ctx, u.ID)
	require.NoError(t, err)

	newHash := "new-hash"
	require.NoError(t, r.UpdatePassword(ctx, u.ID, a, newHash))
	require.NoError(t, r.UpdateStatus(ctx, u.ID, a, entity.UserStatusInactive))

	name, avatar := "Renamed", "https://example.com/a.png"
	require.NoError(t, r.UpdateProfile(ctx, stale.ID, stale.TenantID, &name, nil, &avatar))
	require.NoError(t, r.UpdateLastLogin(ctx, stale.ID, time.Now()))

	got, err := r.FindByID(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, newHash, got.PasswordHash)
	require.Equal(t, entity.UserStatusInactive, got.Status)
	require.Equal(t, "writes@test.org", got.Email)
	require.Equal(t, "Renamed", got.Name)
	require.Equal(t, entity.UserRoleAgent, got.Role)
	require.NotNil(t, got.AvatarURL)
	require.Equal(t, avatar, *got.AvatarURL)
	require.NotNil(t, got.LastLoginAt)

	role := entity.UserRoleSupervisor
	require.NoError(t, r.UpdateProfile(ctx, u.ID, a, nil, &role, nil))
	got, err = r.FindByID(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, entity.UserRoleSupervisor, got.Role)
	require.Equal(t, newHash, got.PasswordHash)
	require.Equal(t, entity.UserStatusInactive, got.Status)
	require.Equal(t, "Renamed", got.Name)

	require.NoError(t, r.UpdatePassword(ctx, p.ID, "", "platform-new-hash"))
	require.NoError(t, r.UpdateStatus(ctx, p.ID, "", entity.UserStatusInactive))
	platformName := "Root Renamed"
	require.NoError(t, r.UpdateProfile(ctx, p.ID, "", &platformName, nil, nil))
	pgot, err := r.FindByID(ctx, p.ID)
	require.NoError(t, err)
	require.Equal(t, "platform-new-hash", pgot.PasswordHash)
	require.Equal(t, entity.UserStatusInactive, pgot.Status)
	require.Equal(t, "Root Renamed", pgot.Name)

	for _, tc := range []struct {
		name string
		err  error
	}{
		{"profile wrong tenant", r.UpdateProfile(ctx, u.ID, b, &name, nil, nil)},
		{"password wrong tenant", r.UpdatePassword(ctx, u.ID, b, "hijack")},
		{"status wrong tenant", r.UpdateStatus(ctx, u.ID, b, entity.UserStatusActive)},
		{"platform password wrong tenant", r.UpdatePassword(ctx, p.ID, a, "hijack")},
		{"platform status wrong tenant", r.UpdateStatus(ctx, p.ID, a, entity.UserStatusActive)},
		{"platform profile wrong tenant", r.UpdateProfile(ctx, p.ID, a, &platformName, nil, nil)},
		{"last login missing id", r.UpdateLastLogin(ctx, uuid.NewString(), time.Now())},
	} {
		var app *apperrors.AppError
		require.ErrorAs(t, tc.err, &app, tc.name)
		require.Equal(t, apperrors.ErrCodeUserNotFound, app.Code, tc.name)
	}

	got, err = r.FindByID(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, entity.UserRoleSupervisor, got.Role)
	require.Equal(t, newHash, got.PasswordHash)
	require.Equal(t, entity.UserStatusInactive, got.Status)

	legacy := *stale
	legacy.TenantID = b
	legacy.Name, legacy.PasswordHash = "Hijack", "hijack"
	legacy.Status, legacy.Email = entity.UserStatusActive, "hijack@test.org"
	err = r.Update(ctx, &legacy)
	var app *apperrors.AppError
	require.ErrorAs(t, err, &app)
	require.Equal(t, apperrors.ErrCodeUserNotFound, app.Code)

	legacy = *stale
	legacy.Name, legacy.Role = "Compat Rename", entity.UserRoleAdmin
	legacy.PasswordHash, legacy.Status = "hijack", entity.UserStatusActive
	legacy.Email, legacy.LastLoginAt = "hijack@test.org", nil
	require.NoError(t, r.Update(ctx, &legacy))

	got, err = r.FindByID(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, "Compat Rename", got.Name)
	require.Equal(t, entity.UserRoleAdmin, got.Role)
	require.Equal(t, newHash, got.PasswordHash)
	require.Equal(t, entity.UserStatusInactive, got.Status)
	require.Equal(t, "writes@test.org", got.Email)
	require.NotNil(t, got.LastLoginAt)
}
