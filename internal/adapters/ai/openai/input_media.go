package openai

import (
	"context"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/egress"
)

// Closed degradation reasons used by the custom path; the vocabulary and its
// rules live in mediamap.
const (
	degradeInvalidURL    = mediamap.ReasonInvalidURL
	degradeTooLarge      = mediamap.ReasonTooLarge
	degradeEmptyDownload = mediamap.ReasonEmptyDownload
)

// The helpers below are the custom path's consumption points into mediamap;
// their rules (fetch, closed vocabulary, notes, log) are implemented once
// there and the custom wire stays byte-identical.
func attachmentNote(att service.MediaAttachment, reason string) string {
	return mediamap.AttachmentNote(att, reason)
}

func degradeReasonDetail(reason string) string {
	return mediamap.DegradeReasonDetail(reason)
}

func combineTextNotes(text string, notes []string) string {
	return mediamap.CombineTextNotes(text, notes)
}

func logAttachmentDegraded(req *service.CompletionRequest, att service.MediaAttachment, reason string) {
	mediamap.LogAttachmentDegraded(req, att, reason)
}

func isClosedDegradeReason(reason string) bool {
	return mediamap.IsClosedDegradeReason(reason)
}

// fetchAttachmentMedia downloads one input attachment through the client
// egress policy (AllowLocal mirrors the endpoint configuration); the second
// return is the closed degradation reason, empty on success.
func (p *Provider) fetchAttachmentMedia(ctx context.Context, att service.MediaAttachment, remaining int) ([]byte, string) {
	return mediamap.FetchWithBudget(ctx, att, remaining, egress.Policy{AllowLocal: p.client.allowLocal})
}
