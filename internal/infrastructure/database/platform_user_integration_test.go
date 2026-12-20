//go:build integration

package database

import (
	"testing"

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
