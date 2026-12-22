package openai

import (
	"context"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/egress"
)

// mapChatAttachment maps one input attachment onto its Chat Completions part
// (R4) through mediamap.BuildChatAttachment, with the endpoint egress policy.
// It returns the part, the bytes debited (the real downloaded size) and the
// closed degradation reason (empty on success). The URL, declared size and
// egress checks live in mediamap.FetchWithBudget, so a failed fetch debits
// nothing and remains a closed reason; no log is emitted here: the caller logs
// ai_attachment_degraded once per refusal (R9).
func (p *Provider) mapChatAttachment(ctx context.Context, req *service.CompletionRequest, att service.MediaAttachment, remaining int) (any, int, string) {
	part, cost, reason := mediamap.BuildChatAttachment(ctx, att, remaining, egress.Policy{AllowLocal: p.client.allowLocal})
	if reason != "" {
		return nil, 0, reason
	}
	return part, cost, ""
}
