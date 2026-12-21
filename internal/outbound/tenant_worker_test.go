package outbound

import (
	"context"
	"errors"
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/require"
)

type tenantProbe struct {
	active bool
	err    error
}

func (p *tenantProbe) IsTenantActive(_ context.Context, id string) (bool, error) {
	if id != "tenant-1" {
		return false, errors.New("wrong tenant")
	}
	return p.active, p.err
}

func TestTenantWorker(t *testing.T) {
	ctx := t.Context()
	pub, sender, logs := &flakyStatusPublisher{}, &countingSender{}, &captureLogger{}
	campaigns := testutil.NewMockCampaignRepository()
	campaigns.Recipients["r"] = &entity.CampaignRecipient{}
	w := workerForTest(t, "whatsapp", sender, pub, campaigns)
	w.SetChannelLogger(logs)
	raw := attachmentRaw("whatsapp")
	probe := &tenantProbe{err: errors.New("db")}
	w.SetTenantChecker(probe)
	require.ErrorIs(t, w.handle(ctx, raw), probe.err)
	require.Empty(t, pub.updates)
	require.Empty(t, logs.entries)
	require.Zero(t, sender.calls)
	probe.err = nil
	require.NoError(t, w.handle(ctx, raw))
	require.Len(t, logs.entries, 1)
	require.Equal(t, "tenant_inactive", logs.entries[0].metadata["blocked_by"])
	require.Len(t, pub.updates, 1)
	require.Equal(t, "failed", pub.updates[0].Status)
	require.Equal(t, "tenant_inactive", pub.updates[0].BlockedReason)
	require.Equal(t, raw.ID, pub.updates[0].MessageID)
	old := logs.entries[0]
	raw.ID = "retry"
	pub.failNext = true
	require.Error(t, w.handle(ctx, raw))
	require.NoError(t, w.handle(ctx, raw))
	raw.ID = "campaign"
	raw.Metadata["campaign_recipient_id"] = "r"
	require.NoError(t, w.handle(ctx, raw))
	require.Equal(t, entity.RecipientFailed, campaigns.Recipients["r"].Status)
	require.Len(t, pub.updates, 3)
	require.Equal(t, "failed", pub.updates[2].Status)
	require.Zero(t, sender.calls)
	delete(raw.Metadata, "campaign_recipient_id")
	raw.ID = "active"
	probe.active = true
	require.NoError(t, w.handle(ctx, raw))
	require.Equal(t, 1, sender.calls)
	require.Equal(t, "sent", pub.updates[3].Status)
	raw.ID = "legacy"
	w.SetTenantChecker(nil)
	require.NoError(t, w.handle(ctx, raw))
	require.Equal(t, 2, sender.calls)
	require.Equal(t, old, logs.entries[0])
}
