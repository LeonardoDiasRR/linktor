package mediamap

import (
	"os"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/pkg/logger"
)

func TestDegradeVocabulary(t *testing.T) {
	for _, reason := range []string{
		ReasonInvalidURL, ReasonTooLarge, ReasonEmptyDownload,
		ReasonFetchFailed, ReasonProviderRejected, ReasonUnsupportedMedia,
	} {
		assert.True(t, IsClosedDegradeReason(reason), "motivo deve estar no vocabulário fechado: %q", reason)
	}
	for _, reason := range []string{"", "unsupported_type", "unsupported_mime", "v6im_hostile_reason"} {
		assert.False(t, IsClosedDegradeReason(reason), "motivo fora do vocabulário: %q", reason)
		assert.Equal(t, "anexo não suportado", DegradeReasonDetail(reason), "detalhe genérico: %q", reason)
	}
	assert.Equal(t, "URL inválida", DegradeReasonDetail(ReasonInvalidURL))
	assert.Equal(t, "tamanho acima do limite", DegradeReasonDetail(ReasonTooLarge))
	assert.Equal(t, "arquivo vazio", DegradeReasonDetail(ReasonEmptyDownload))
	assert.Equal(t, "falha ao obter o arquivo", DegradeReasonDetail(ReasonFetchFailed))
	assert.Equal(t, "o provedor rejeitou a solicitação com mídia", DegradeReasonDetail(ReasonProviderRejected))
	assert.Equal(t, "tipo não suportado pelo provedor", DegradeReasonDetail(ReasonUnsupportedMedia))
}

func TestInputKind(t *testing.T) {
	cases := []struct{ name, typ, mime, want string }{
		{"image", "image", "", "image"},
		{"audio", "audio", "", "audio"},
		{"video", "video", "", "video"},
		{"document", "document", "", "document"},
		{"caixa_espacos", " Image ", "", "image"},
		{"vazio_mime_imagem", "", "image/png", "image"},
		{"vazio_mime_pdf", "", "application/pdf", "document"},
		{"vazio_mime_audio", "", "audio/wav", "audio"},
		{"vazio_mime_video", "", "video/mp4", "video"},
		{"tipo_desconhecido_fica_vazio", "sticker", "image/png", ""},
		{"vazio_sem_mime", "", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			att := service.MediaAttachment{Type: tc.typ, MimeType: tc.mime}
			assert.Equal(t, tc.want, InputKind(att))
		})
	}
}

func TestAttachmentNote(t *testing.T) {
	att := service.MediaAttachment{
		Type:      "document",
		MimeType:  "application/pdf",
		Filename:  "a/b.pdf",
		URL:       "https://cdn.v6im.example/a/b.pdf?sig=v6im_signed_query",
		SizeBytes: 987654321,
	}
	note := AttachmentNote(att, ReasonTooLarge)
	require.NotEmpty(t, note)
	assert.Contains(t, note, "a_b.pdf")
	assert.NotContains(t, note, "a/b.pdf")
	for _, forbidden := range []string{"v6im_signed_query", "cdn.v6im.example", "https://", "987654321"} {
		assert.NotContains(t, note, forbidden)
	}
	assert.NotEqual(t, note, AttachmentNote(att, ReasonFetchFailed), "a nota depende do motivo fechado")

	hostile := service.MediaAttachment{
		Type:     "v6im_hostile_type",
		MimeType: "text/html; x_v6im_evil=1",
		Filename: "evil.html",
		URL:      "https://cdn.v6im.example/e.html?sig=v6im_signed_query",
	}
	note = AttachmentNote(hostile, ReasonTooLarge)
	assert.Contains(t, note, "desconhecido")
	assert.Contains(t, note, "tamanho acima do limite")
	assert.NotContains(t, note, "v6im_hostile_type")
	assert.NotContains(t, note, "x_v6im_evil")
	assert.NotContains(t, note, "v6im_signed_query")
}

func TestCombineTextNotes(t *testing.T) {
	assert.Equal(t, "n1\nn2", CombineTextNotes("", []string{"n1", "n2"}), "sem linha inicial vazia")
	assert.Equal(t, "  texto  \nn1", CombineTextNotes("  texto  ", []string{"n1"}), "conteúdo preservado sem trim")
	assert.Equal(t, "texto\nn1", CombineTextNotes("texto", []string{"", "n1"}), "nota vazia ignorada")
	assert.Equal(t, "texto", CombineTextNotes("texto", nil))
	assert.Equal(t, "", CombineTextNotes("", nil))
}

func TestLogAttachmentDegraded(t *testing.T) {
	if os.Getenv("MEDIAMAP_DEGRADE_LOG_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestLogAttachmentDegraded$")
		cmd.Env = append(os.Environ(), "MEDIAMAP_DEGRADE_LOG_CHILD=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		text := string(out)
		for _, field := range []string{
			`"msg":"ai_attachment_degraded"`,
			`"type":"image"`,
			`"reason":"unsupported_media"`,
			`"message_id":"3f2504e0-4f89-11d3-9a0c-0305e82c3828"`,
		} {
			assert.Contains(t, text, field)
		}
		for _, forbidden := range []string{
			"conversation_id", "attachment_id", "3f2504e0-4f89-11d3-9a0c-0305e82c3829",
			"3f2504e0-4f89-11d3-9a0c-0305e82c3830", "hostile", "https://", "cdn.v6im.example",
		} {
			assert.NotContains(t, text, forbidden)
		}
		return
	}

	require.NoError(t, logger.Init("warn", "json"))
	req := &service.CompletionRequest{
		MessageID:      "3f2504e0-4f89-11d3-9a0c-0305e82c3828",
		ConversationID: "3f2504e0-4f89-11d3-9a0c-0305e82c3829",
	}
	att := service.MediaAttachment{
		ID:       "3f2504e0-4f89-11d3-9a0c-0305e82c3830",
		Type:     "image",
		MimeType: "image/png",
		Filename: "foto.png",
		URL:      "https://cdn.v6im.example/foto.png?sig=v6im_signed_query",
	}
	LogAttachmentDegraded(req, att, ReasonUnsupportedMedia)
	req.MessageID = "https://cdn.v6im.example/?sig=hostile"
	LogAttachmentDegraded(req, att, "hostile_reason")
}
