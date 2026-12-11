//nolint:goconst,gosmopolitan // Keep fixture strings self-contained and verify Chinese failure descriptions.
package qqofficial

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"net/http"
	"strings"
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge/config"
)

func TestLocalMediaUploadAndFailure(t *testing.T) {
	for _, scenario := range []struct {
		name, options string
		fail          bool
	}{
		{"native image", "", false},
		{"Markdown image", "UseMarkdown=true", false},
		{"native upload failure", "", true},
		{"Markdown upload failure", "UseMarkdown=true", true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			q := newMockQQ(t)
			b := newTestBridge(t, q, scenario.options)

			var buffer bytes.Buffer

			err := png.Encode(&buffer, image.NewRGBA(image.Rect(0, 0, 2, 3)))
			if err != nil {
				t.Fatal(err)
			}

			data := buffer.Bytes()

			if scenario.fail {
				q.setHook(func(call apiCall) (int, any) {
					if call.Path == "/v2/media-images/prepare" || strings.HasSuffix(call.Path, "/files") {
						return http.StatusBadRequest, map[string]any{"code": 400, "message": "upload rejected"}
					}

					return 0, nil
				})
			}

			id, err := b.Send(config.Message{Channel: "G1", Text: "caption", Extra: map[string][]any{
				"file":               {config.FileInfo{Name: "1.png", Data: &data, Size: int64(len(data)), URL: "media://xxxx/1.png"}},
				"irc_media_filename": {false},
			}})
			if err != nil || id == "" {
				t.Fatalf("local media send failed: id=%s err=%v", id, err)
			}

			checkLocalMediaMessage(t, q, scenario.options != "", scenario.fail)
			checkLocalMediaUpload(t, q, data)
		})
	}
}

func checkLocalMediaMessage(t *testing.T, q *mockQQ, markdown, fail bool) {
	t.Helper()

	messages := q.messages()
	if len(messages) != 1 {
		t.Fatalf("unexpected local media messages: %+v", messages)
	}

	body := messages[0].Body

	switch {
	case fail:
		if body["msg_type"] != float64(0) || body["content"] != "caption\n[文件上传失败] media://xxxx/1.png" {
			t.Fatalf("local upload failure lost reference: %+v", body)
		}
	case markdown:
		md, ok := body["markdown"].(map[string]any)

		content, _ := md["content"].(string)
		if !ok || body["msg_type"] != float64(2) || !strings.Contains(content, "qqbot-media://") || strings.Contains(content, "media://xxxx") {
			t.Fatalf("local image did not use Markdown media: %+v", body)
		}
	default:
		media, ok := body["media"].(map[string]any)
		if !ok || body["msg_type"] != float64(7) || body["content"] != "caption" || media["file_info"] != "uploaded-file" {
			t.Fatalf("local image did not use native media: %+v", body)
		}
	}
}

func checkLocalMediaUpload(t *testing.T, q *mockQQ, data []byte) {
	t.Helper()
	q.mu.Lock()
	defer q.mu.Unlock()

	attempts := 0

	for _, call := range q.calls {
		if call.Path == "/v2/media-images/prepare" || strings.HasSuffix(call.Path, "/files") {
			attempts++
		}

		if strings.HasSuffix(call.Path, "/files") && call.Body["file_data"] != base64.StdEncoding.EncodeToString(data) {
			t.Fatalf("local image bytes changed: %+v", call.Body)
		}

		if call.Method == http.MethodPut && !bytes.Equal(call.Raw, data) {
			t.Fatal("local Markdown image bytes changed")
		}
	}

	if attempts != 1 {
		t.Fatalf("local attachment uploaded %d times", attempts)
	}
}
