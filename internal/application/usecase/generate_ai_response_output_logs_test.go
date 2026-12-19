package usecase_test

import (
	"context"
	"os"
	"os/exec"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/logger"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_OutputLogFields(t *testing.T) {
	if os.Getenv("AI_USECASE_OUTPUT_LOG_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestGenerateAIResponse_OutputLogFields$")
		cmd.Env = append(os.Environ(), "AI_USECASE_OUTPUT_LOG_CHILD=1")
		b, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", b)
		for _, field := range []string{
			`"msg":"ai_output_attachment_rejected"`,
			`"msg":"ai_output_attachment_skipped"`,
			`"message_id":"` + mmValidMessageID + `"`,
			`"conversation_id":"conv-1"`,
			`"channel_type":"webchat"`,
			`"reason":"capability_rejected"`,
			`"reason":"mime_rejected"`,
			`"reason":"invalid_media"`,
			`"type":"audio"`, `"mime_type":"audio/wav"`,
			`"type":"document"`, `"mime_type":"text/html"`,
		} {
			assert.Contains(t, string(b), field)
		}
		assert.NotContains(t, string(b), "x-evil-param")
		assert.NotContains(t, string(b), "sensitive-query-value")
		assert.NotContains(t, string(b), "hostile-reason")
		assert.NotContains(t, string(b), "sensitive-token")
		assert.NotContains(t, string(b), "raw-conversation")
		return
	}
	require.NoError(t, logger.Init("warn", "json"))
	wav := []byte("RIFF\x24\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x40\x1f\x00\x00\x01\x00\x08\x00data")
	p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m",
		AttachmentIssues: []service.OutputAttachmentIssue{{Index: 3, Reason: "hostile-reason?token=sensitive-token"}},
		Attachments: []service.MediaAttachment{
			{Type: "audio", MimeType: "audio/wav", Filename: "no.wav", Data: wav, SizeBytes: int64(len(wav))},
			{Type: "document", MimeType: "text/html; x-evil-param=1", Filename: "evil.html?sig=sensitive-query-value", Data: []byte("<html>evil</html>")},
		}}}
	uc, _ := mmSetup(t, "webchat", &mmMessageRepo{}, p, newMMStore(), nil)
	in := mmInput()
	in.MessageID = mmValidMessageID
	in.ConversationID = "raw-conversation"
	in.Bot = mmBot(entity.AIProviderCustom)
	_, err := uc.Execute(context.Background(), in)
	require.NoError(t, err)
}
