//nolint:goconst,gosmopolitan // Keep cases self-contained and exercise Unicode filenames.
package birc

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lrstanley/girc"
	"github.com/matterbridge-org/matterbridge/bridge/config"
)

func localMediaTestBridge(t *testing.T) (*Birc, string) {
	t.Helper()
	b := mediaTestBridge(t, nil)
	dir := t.TempDir()

	b.Config.Config.SetVal("irc.test.MediaLinkToken", "")
	b.Config.Config.SetVal("irc.test.MediaLinkHostRegex", "")
	b.Config.Config.SetVal("irc.test.MediaUploadPath", dir)

	err := b.validateMediaLinkConfig()
	if err != nil {
		t.Fatal(err)
	}

	return b, dir
}

func writeLocalMedia(t *testing.T, dir, relative, data string) {
	t.Helper()

	filename := filepath.Join(dir, filepath.FromSlash(relative))

	err := os.MkdirAll(filepath.Dir(filename), 0o700)
	if err != nil {
		t.Fatal(err)
	}

	err = os.WriteFile(filename, []byte(data), 0o600)
	if err != nil {
		t.Fatal(err)
	}
}

func TestIRCLocalMediaAttachment(t *testing.T) {
	b, dir := localMediaTestBridge(t)
	for _, scenario := range []struct{ relative, reference, label, name string }{
		{"xxxx/1.png", "xxxx/1.png", "", "1.png"},
		{"xxxx/1.png", "xxxx/1.png", ":../猫.png", "猫.png"},
		{"目录/猫 (1).png", "%E7%9B%AE%E5%BD%95/%E7%8C%AB%20(1).png", "", "猫 (1).png"},
		{"xxxx/a?#.txt", "xxxx/a%3F%23.txt", "", "a?#.txt"},
		{"xxxx/%2e%2e.txt", "xxxx/%252e%252e.txt", "", "%2e%2e.txt"},
	} {
		writeLocalMedia(t, dir, scenario.relative, "hello")
		address := "media://" + scenario.reference
		b.handlePrivMsg(b.i, mediaEvent("前 ["+scenario.label+"]("+address+") 后"))

		message := <-b.Remote
		if message.Text != "前  后" || message.ID != "uploaded" || len(message.Extra["file"]) != 1 {
			t.Fatalf("bad local attachment message: %+v", message)
		}

		file, ok := message.Extra["file"][0].(config.FileInfo)
		if !ok || file.Name != scenario.name || file.Data == nil || string(*file.Data) != "hello" || file.Size != 5 || file.URL != address {
			t.Fatalf("bad local attachment: %+v", file)
		}

		if hints := message.Extra["irc_media_filename"]; len(hints) != 1 || hints[0] != strings.Contains(scenario.label, ":") {
			t.Fatalf("bad filename hints: %+v", hints)
		}
	}
}

func TestIRCLocalMediaFailuresKeepReference(t *testing.T) {
	b, dir := localMediaTestBridge(t)
	writeLocalMedia(t, dir, "xxxx/1.png", "hello")
	writeLocalMedia(t, dir, "large.png", "123456789")
	outside := t.TempDir()
	writeLocalMedia(t, outside, "private.png", "secret")

	for _, link := range []struct{ target, name string }{
		{filepath.Join(outside, "private.png"), "escape.png"},
		{outside, "escape-dir"},
		{"../" + filepath.Base(outside) + "/private.png", "relative-escape.png"},
	} {
		err := os.Symlink(link.target, filepath.Join(dir, link.name))
		if err != nil {
			t.Fatal(err)
		}
	}

	for _, reference := range []string{
		"missing.png", "xxxx", "large.png", "../private.png", "xxxx/../../private.png",
		"%2e%2e/private.png", "xxxx/%2e%2e/1.png", "/etc/passwd", "%2Fetc/passwd",
		"xxxx\\1.png", "xxxx%5C1.png", "xxxx/1.png?query=1", "xxxx/1.png#fragment",
		"xxxx/%00.png", "xxxx/%0a.png", "xxxx/%zz.png", "",
		"escape.png", "escape-dir/private.png", "relative-escape.png",
	} {
		t.Run(reference, func(t *testing.T) {
			address := "media://" + reference
			message := config.Message{Channel: "#files", Text: "[](" + address + ")"}
			b.handleMediaLink(mediaEvent(message.Text), &message)

			if message.Text != address || len(message.Extra["file"]) != 0 || message.Event != "" {
				t.Fatalf("unsafe local fallback: %+v", message)
			}
		})
	}

	b.Config.Config.SetVal("irc.test.MediaDownloadBlacklist", []string{`\.png$`})

	message := config.Message{Channel: "#files", Text: "[](media://xxxx/1.png)"}
	b.handleMediaLink(mediaEvent(message.Text), &message)

	if message.Text != "media://xxxx/1.png" || len(message.Extra["file"]) != 0 {
		t.Fatalf("blacklisted local file uploaded: %+v", message)
	}
}

func TestIRCLocalMediaSourcesAndDisabledModes(t *testing.T) {
	for _, scenario := range []struct {
		name, text, account, event string
		configure                  func(*Birc)
	}{
		{name: "wrong label", text: "[other](media://1.png)"},
		{name: "unregistered sender", configure: func(b *Birc) { b.Config.Config.SetVal("irc.test.MediaLinkAccounts", []string{"alice"}) }},
		{name: "untrusted account", account: "bob", configure: func(b *Birc) { b.Config.Config.SetVal("irc.test.MediaLinkAccounts", []string{"alice"}) }},
		{name: "unconfigured channel", configure: func(b *Birc) { b.channels = map[string]bool{} }},
		{name: "action", event: config.EventUserAction},
		{name: "bare reference", text: "media://1.png"},
		{name: "HTTP disabled", text: "[test-token](https://example.org/a.png)"},
		{name: "empty HTTP label", text: "[](https://example.org/a.png)", configure: func(b *Birc) { b.Config.Config.SetVal("irc.test.MediaLinkToken", "test-token") }},
		{name: "both disabled", configure: func(b *Birc) { b.Config.Config.SetVal("irc.test.MediaUploadPath", "") }},
		{name: "local disabled", configure: func(b *Birc) {
			b.Config.Config.SetVal("irc.test.MediaUploadPath", "")
			b.Config.Config.SetVal("irc.test.MediaLinkToken", "test-token")
		}},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			b, dir := localMediaTestBridge(t)
			writeLocalMedia(t, dir, "1.png", "hello")

			if scenario.configure != nil {
				scenario.configure(b)
			}

			text := scenario.text
			if text == "" {
				text = "[](media://1.png)"
			}

			event := mediaEvent(text)
			if scenario.account != "" {
				event.Tags = girc.ParseTags("account=" + scenario.account)
			}

			message := config.Message{Channel: "#files", Text: text, Event: scenario.event}
			b.handleMediaLink(event, &message)

			if len(message.Extra["file"]) != 0 {
				t.Fatalf("disallowed local attachment: %+v", message)
			}

			want := "media://1.png"
			if strings.Contains(scenario.name, "disabled") || scenario.name == "empty HTTP label" {
				want = text
			}

			if message.Text != want {
				t.Fatalf("text = %q, want %q", message.Text, want)
			}
		})
	}
}

func TestIRCLocalMediaTrustedAccountAndNotice(t *testing.T) {
	b, dir := localMediaTestBridge(t)
	writeLocalMedia(t, dir, "1.png", "hello")
	b.Config.Config.SetVal("irc.test.MediaLinkAccounts", []string{"Alice"})

	event := mediaEvent("[](media://1.png)")
	event.Tags = girc.ParseTags("account=alice")
	b.handlePrivMsg(b.i, event)

	if message := <-b.Remote; len(message.Extra["file"]) != 1 {
		t.Fatalf("trusted account rejected: %+v", message)
	}

	event.Command = girc.NOTICE
	message := config.Message{Channel: "#files", Text: "[](media://1.png)"}
	b.handleMediaLink(event, &message)

	if message.Text != "media://1.png" || len(message.Extra["file"]) != 0 {
		t.Fatalf("NOTICE uploaded local file: %+v", message)
	}
}

func TestIRCLocalAndHTTPMediaOrderAndReply(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "remote")
	}))
	defer server.Close()

	b := mediaTestBridge(t, server)
	dir := t.TempDir()
	b.Config.Config.SetVal("irc.test.MediaUploadPath", dir)
	writeLocalMedia(t, dir, "xxxx/1.png", "local")

	err := os.Symlink("xxxx/1.png", filepath.Join(dir, "alias.png"))
	if err != nil {
		t.Fatal(err)
	}

	text := "前 [](media://xxxx/1.png)[test-token:2.png](" + server.URL + "/2.png)[](media://missing.png)[test-token:3.png](media://alias.png) 后"
	b.handlePrivMsg(b.i, mediaEvent(text))

	message := <-b.Remote
	if message.Text != "前 media://missing.png 后" || len(message.Extra["file"]) != 3 {
		t.Fatalf("bad mixed media message: %+v", message)
	}

	for i, want := range []struct{ name, data string }{{"1.png", "local"}, {"2.png", "remote"}, {"3.png", "local"}} {
		file, ok := message.Extra["file"][i].(config.FileInfo)
		if !ok || file.Name != want.name || file.Data == nil || string(*file.Data) != want.data {
			t.Fatalf("mixed attachment %d changed order: %+v", i, file)
		}
	}

	if hints := message.Extra["irc_media_filename"]; len(hints) != 3 || hints[0] != false || hints[1] != true || hints[2] != true {
		t.Fatalf("mixed filename hints changed order: %+v", hints)
	}

	event := mediaEvent("reply")
	event.Tags = girc.ParseTags("msgid=child;+reply=uploaded")
	b.handlePrivMsg(b.i, event)

	if child := <-b.Remote; child.Quote == nil || child.Quote.Text != message.Text {
		t.Fatalf("local media quote lost fallback text: %+v", child)
	}
}

func TestIRCLocalMediaConfigurationAndCancellation(t *testing.T) {
	for _, scenario := range []struct {
		key   string
		value any
	}{
		{"MediaLinkTimeout", -1}, {"MediaDownloadSize", -1}, {"MediaDownloadBlacklist", []string{"["}},
		{"MediaUploadPath", "missing-media-upload-directory"},
	} {
		t.Run(scenario.key, func(t *testing.T) {
			b, _ := localMediaTestBridge(t)
			b.Config.Config.SetVal("irc.test."+scenario.key, scenario.value)

			if b.validateMediaLinkConfig() == nil {
				t.Fatalf("accepted invalid %s", scenario.key)
			}
		})
	}

	b, dir := localMediaTestBridge(t)
	writeLocalMedia(t, dir, "1.png", "hello")
	b.Config.Config.SetVal("irc.test.MediaUploadPath", filepath.Join(dir, "1.png"))

	if b.validateMediaLinkConfig() == nil {
		t.Fatal("accepted file as MediaUploadPath")
	}

	b.Config.Config.SetVal("irc.test.MediaUploadPath", dir)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	file, err := b.readLocalMedia(ctx, "media://1.png", "")
	if err == nil || file.Data != nil {
		t.Fatalf("cancelled read returned data: %+v %v", file, err)
	}
}
