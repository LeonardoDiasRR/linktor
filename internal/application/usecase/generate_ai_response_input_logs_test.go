package usecase_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/msgfy/linktor/pkg/logger"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_MultimodalInput_Logs(t *testing.T) {
	if os.Getenv("AI_USECASE_INPUT_LOG_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestGenerateAIResponse_MultimodalInput_Logs$")
		cmd.Env = append(os.Environ(), "AI_USECASE_INPUT_LOG_CHILD=1")
		b, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", b)
		for _, want := range []string{
			`"msg":"ai_attachment_message_lookup_failed"`,
			`"msg":"ai_attachment_message_missing"`,
			`"msg":"ai_attachment_message_unlinked"`,
			`"msg":"ai_attachment_degraded"`,
			`"reason":"media_out_of_scope"`,
			`"reason":"link_lookup_failed"`,
			`"msg":"ai_attachment_not_forwarded_non_custom"`,
			`"provider":"openai"`,
		} {
			assert.Contains(t, string(b), want)
		}
		assert.NotContains(t, string(b), "db-secret")
		assert.NotContains(t, string(b), "db-link-secret")
		assert.NotContains(t, string(b), "https://api.test/api/v1/media/attachments/other/x.png")
		return
	}
	require.NoError(t, logger.Init("warn", "json"))

	// Operational FindByID error after a valid link propagates and logs lookup_failed.
	p1 := &mmProvider{out: &service.CompletionResponse{Content: "ok"}}
	linkedFailure := &mmMessageRepo{lookupErr: errors.New("db-secret"), msgs: map[string]*entity.Message{"msg-1": {ID: "msg-1", ConversationID: "conv-1"}}}
	uc1, _ := mmSetup(t, "webchat", linkedFailure, p1, newMMStore(), nil)
	in1 := mmInput()
	in1.Bot = mmBot(entity.AIProviderCustom)
	_, err := uc1.Execute(context.Background(), in1)
	require.Error(t, err)
	require.Equal(t, []string{"link", "message"}, linkedFailure.order)

	// Absent message (MESSAGE_NOT_FOUND) degrades with its own log.
	p2 := &mmProvider{out: &service.CompletionResponse{Content: "ok"}}
	uc2, _ := mmSetup(t, "webchat", &mmMessageRepo{}, p2, newMMStore(), nil)
	in2 := mmInput()
	in2.Bot = mmBot(entity.AIProviderCustom)
	_, err = uc2.Execute(context.Background(), in2)
	require.NoError(t, err)

	// Message from another conversation: unlinked log + visible note.
	p3 := &mmProvider{out: &service.CompletionResponse{Content: "ok"}}
	foreign := &mmMessageRepo{msgs: map[string]*entity.Message{"msg-1": {ID: "msg-1", ConversationID: "other-conv", Attachments: []*entity.MessageAttachment{{ID: "att-1", Type: "image", URL: "https://api.test/api/v1/media/attachments/tenant-1/f.png"}}}}}
	uc3, _ := mmSetup(t, "webchat", foreign, p3, newMMStore(), nil)
	in3 := mmInput()
	in3.Bot = mmBot(entity.AIProviderCustom)
	_, err = uc3.Execute(context.Background(), in3)
	require.NoError(t, err)

	// Out-of-scope media URL degrades with a sanitized log (no URL in logs).
	p4 := &mmProvider{out: &service.CompletionResponse{Content: "ok"}}
	outOfScope := &mmMessageRepo{msgs: map[string]*entity.Message{"msg-1": {ID: "msg-1", ConversationID: "conv-1", Attachments: []*entity.MessageAttachment{{ID: "att-2", Type: "image", URL: "https://api.test/api/v1/media/attachments/other/x.png"}}}}}
	uc4, _ := mmSetup(t, "webchat", outOfScope, p4, newMMStore(), storage.NewMediaSigner("secret", "https://api.test", time.Hour))
	in4 := mmInput()
	in4.Bot = mmBot(entity.AIProviderCustom)
	_, err = uc4.Execute(context.Background(), in4)
	require.NoError(t, err)

	// Non-custom provider with attachments logs not_forwarded and stays text-only.
	p5 := &mmProvider{name: entity.AIProviderOpenAI, out: &service.CompletionResponse{Content: "ok", Model: "m"}}
	nc := &mmMessageRepo{msgs: map[string]*entity.Message{"msg-1": {ID: "msg-1", ConversationID: "conv-1", Attachments: []*entity.MessageAttachment{{ID: "att-3", Type: "image", MimeType: "image/png", Filename: "a.png", URL: "https://api.test/a.png"}}}}}
	uc5, _ := mmSetup(t, "webchat", nc, p5, newMMStore(), nil)
	in5 := mmInput()
	in5.Bot = mmBot(entity.AIProviderOpenAI)
	_, err = uc5.Execute(context.Background(), in5)
	require.NoError(t, err)

	// Link lookup failure propagates without loading attachments.
	p6 := &mmProvider{out: &service.CompletionResponse{Content: "ok"}}
	linkFail := &mmMessageRepo{linkErr: errors.New("db-link-secret"), msgs: map[string]*entity.Message{"msg-1": {ID: "msg-1", ConversationID: "conv-1", Attachments: []*entity.MessageAttachment{{ID: "att-4", Type: "image", URL: "https://api.test/api/v1/media/attachments/tenant-1/x.png"}}}}}
	uc6, _ := mmSetup(t, "webchat", linkFail, p6, newMMStore(), nil)
	in6 := mmInput()
	in6.Bot = mmBot(entity.AIProviderCustom)
	_, err = uc6.Execute(context.Background(), in6)
	require.ErrorContains(t, err, "failed to load inference message")
	require.Nil(t, p6.lastReq)
	require.Equal(t, []string{"link"}, linkFail.order)
}
