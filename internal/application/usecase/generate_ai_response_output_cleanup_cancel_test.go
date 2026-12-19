package usecase_test

import (
	"context"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Caller cancellation after the first output upload succeeded but before the
// audit: the audit cannot persist the result, so the already stored object is
// not referenced and must be removed.
func TestGenerateAIResponse_OutputCleanupCancelAfterFirstUpload(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	store := newMMStore()
	store.waitUploadAt = 2 // segundo upload bloqueia até o ctx da geração cancelar
	p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
		{Type: "image", MimeType: "image/png", Filename: "first.png", Data: png, SizeBytes: int64(len(png))},
		{Type: "image", MimeType: "image/png", Filename: "second.png", Data: png, SizeBytes: int64(len(png))},
	}}}
	uc, audit := mmSetup(t, "webchat", mmLinkedRepo(), p, store, nil)
	in := mmInput()
	in.Bot = mmBot(entity.AIProviderCustom)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := uc.Execute(ctx, in); done <- err }()

	require.Eventually(t, func() bool {
		return store.snap().uploads == 2
	}, 2*time.Second, 5*time.Millisecond, "first upload must complete before the second starts")
	s := store.snap()
	require.Len(t, s.objects, 1)
	var uploadedKey string
	for k := range s.objects {
		uploadedKey = k
	}

	cancel()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("Execute blocked after caller cancellation")
	}
	assert.Nil(t, audit.last, "canceled context must not persist the audit")
	require.Eventually(t, func() bool {
		s := store.snap()
		if len(s.objects) != 0 {
			return false
		}
		for _, key := range s.deleted {
			if key == uploadedKey {
				return true
			}
		}
		return false
	}, 2*time.Second, 10*time.Millisecond, "uploaded object must be removed when the audit cannot reference it")
}
