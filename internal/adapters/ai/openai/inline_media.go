package openai

import (
	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
)

// Delegation points to mediamap's inline helpers (input-permissive MIME
// resolver and canonical encoders).
func resolveInlineMIME(att service.MediaAttachment, data []byte) string {
	return mediamap.ResolveInlineMIME(att, data)
}

func inlineDataURL(mimeType string, data []byte) string {
	return mediamap.InlineDataURL(mimeType, data)
}

func inlineAudioFormat(mimeType string) string {
	return mediamap.InlineAudioFormat(mimeType)
}

func inlineFilename(att service.MediaAttachment, mimeType string) string {
	return mediamap.InlineFilename(att, mimeType)
}
