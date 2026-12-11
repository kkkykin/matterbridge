package qqofficial

import (
	"context"
	"errors"
	"html"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/bridge/helper"
)

var outgoingTokens = regexp.MustCompile(`\[CQ:[^\]]*\]|(?:[a-zA-Z][a-zA-Z0-9+.-]*://|www\.)\S+|<[^>]*>|@\{[^}]*\}|@`)
var explicitOpenID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func escapeMarkdown(text string) string {
	text = html.EscapeString(cleanText(text))
	return strings.NewReplacer("\\", "\\\\", "*", "\\*", "_", "\\_", "[", "\\[", "]", "\\]", "(", "\\(", ")", "\\)", "#", "\\#", "`", "\\`", "!", "\\!", "~", "\\~").Replace(text)
}

func isMarkdownText(text string) bool {
	return strings.Contains(text, "\n")
}

// Platform tags in source text never become executable mentions or commands.
func literalText(text string) string {
	return strings.NewReplacer("<qqbot-", "＜qqbot-", "<@", "＜@").Replace(cleanText(text))
}

func (b *Bridge) allowedMentions() (users, everyone bool) {
	users = true
	if b.IsKeySet("AllowMention") {
		users = false
		for _, permission := range b.GetStringSlice("AllowMention") {
			users = users || permission == "users"
			everyone = everyone || permission == "everyone"
		}
	}
	return users, everyone
}

func (b *Bridge) memberNames(group string) map[string]string {
	b.mu.Lock()
	defer b.mu.Unlock()
	names := make(map[string]string)
	for _, key := range b.names.Keys() {
		if key.group != group {
			continue
		}
		info, ok := b.names.Peek(key)
		if !ok {
			continue
		}
		for _, name := range []string{cleanName(info.Nick), cleanName(info.Name)} {
			if name == "" {
				continue
			}
			if previous, exists := names[name]; exists && previous != info.id() {
				names[name] = ""
			} else {
				names[name] = info.id()
			}
		}
	}
	return names
}

func mentionStart(text string) bool {
	if text == "" {
		return true
	}
	r, _ := utf8.DecodeLastRuneInString(text)
	return unicode.IsSpace(r) || strings.ContainsRune("([{<（【「『“‘，。！？；：、,!?:;", r)
}

func mentionEnd(text string) bool {
	text = strings.TrimLeft(text, ".")
	if text == "" {
		return true
	}
	r, _ := utf8.DecodeRuneInString(text)
	return unicode.IsSpace(r) || strings.ContainsRune(")]}>）】」』”’，。！？；：、,!?:;@", r)
}

func parseMentions(text string, names map[string]string, users, everyone bool) []config.MentionPart {
	var parts []config.MentionPart
	last := 0
	for _, location := range outgoingTokens.FindAllStringIndex(text, -1) {
		start, end := location[0], location[1]
		token := text[start:end]
		if start < last || !strings.HasPrefix(token, "@") || !mentionStart(text[:start]) {
			continue
		}
		length, id := 0, ""
		tail := text[end:]
		if token != "@" {
			// An explicit ID needs no cached identity. "all" remains reserved
			// for the separately permitted everyone mention.
			openid := token[2 : len(token)-1]
			if !users || openid == "all" || !explicitOpenID.MatchString(openid) || !mentionEnd(tail) {
				continue
			}
			id = openid
		}
		for _, name := range []string{"全体成员", "all"} {
			if id == "" && strings.HasPrefix(tail, name) && mentionEnd(tail[len(name):]) {
				length = len(name)
				if everyone {
					id = "all"
				}
			}
		}
		if id == "" && length == 0 && users {
			for name, openid := range names {
				if len(name) > length && strings.HasPrefix(tail, name) && mentionEnd(tail[len(name):]) {
					length, id = len(name), openid
				}
			}
		}
		if id == "" {
			continue
		}
		parts = append(parts, config.MentionPart{Text: text[last:start], Kind: config.MentionText},
			config.MentionPart{Text: text[start : end+length], Kind: config.MentionUser, UserID: id})
		last = end + length
	}
	return append(parts, config.MentionPart{Text: text[last:], Kind: config.MentionText})
}

func (b *Bridge) renderBody(message config.Message) (plain, formatted string, native bool) {
	var original strings.Builder
	for _, part := range message.MentionParts {
		original.WriteString(part.Text)
	}
	parts := message.MentionParts
	if len(parts) == 0 || original.String() != message.Text {
		parts = []config.MentionPart{{Text: message.Text, Kind: config.MentionText}}
	}
	if !b.GetBool("UseMarkdown") {
		b.mu.Lock()
		defer b.mu.Unlock()
		for _, part := range parts {
			text := part.Text
			if (part.Kind == config.MentionUser || part.Kind == config.MentionNative) && part.Account == b.Account && part.Channel == message.Channel {
				if member, ok := b.names.Get(messageKey{message.Channel, part.UserID}); ok && member.name() != "" {
					text = "@" + member.name()
				}
			}
			plain += literalText(text)
		}
		return plain, "", false
	}
	users, everyone := b.allowedMentions()
	names := b.memberNames(message.Channel)
	markdownText := isMarkdownText(message.Text)
	var rendered []config.MentionPart
	for _, part := range parts {
		scoped := part.Account == b.Account && part.Channel == message.Channel
		switch {
		case part.Kind == config.MentionUser || part.Kind == config.MentionNative:
			if scoped && part.UserID != "" && ((part.UserID != "all" && users) || (part.UserID == "all" && everyone)) {
				rendered = append(rendered, part)
			} else {
				part.Kind = config.MentionLiteral
				rendered = append(rendered, part)
			}
		case part.Kind == config.MentionText:
			rendered = append(rendered, parseMentions(part.Text, names, users, everyone)...)
		default:
			rendered = append(rendered, part)
		}
	}
	for _, part := range rendered {
		plain += literalText(part.Text)
		if (part.Kind == config.MentionUser || part.Kind == config.MentionNative) && part.UserID != "" {
			native = true
			if part.UserID == "all" {
				formatted += "<qqbot-at-everyone />"
			} else {
				formatted += `<qqbot-at-user id="` + html.EscapeString(part.UserID) + `" />`
			}
		} else if markdownText && part.Kind == config.MentionText {
			formatted += literalText(part.Text)
		} else {
			formatted += escapeMarkdown(part.Text)
		}
	}
	return plain, formatted, native
}

type pendingFile struct {
	info  mediaInfo
	image bool
}

func (b *Bridge) sendMessage(ctx context.Context, api *apiClient, message config.Message) (string, error) {
	if strings.TrimSpace(message.Text) == "" && len(message.Extra["file"]) == 0 {
		return "", nil
	}
	plain, formatted, native := b.renderBody(message)
	useMarkdown := b.GetBool("UseMarkdown")
	markdownText := useMarkdown && isMarkdownText(message.Text)
	prefix := cleanText(message.Username)
	if message.Event == config.EventUserAction {
		prefix = "* " + prefix
	}
	var reference *messageReference
	if b.GetBool("PreserveThreading") && message.ParentValid() {
		if ref := b.reference(message.Channel, message.ParentID); ref != "" {
			reference = &messageReference{ID: ref}
		}
	}
	if reference == nil || !useMarkdown {
		quote := message.Quote
		if !useMarkdown && message.ParentValid() {
			b.mu.Lock()
			if record, ok := b.records.Get(messageKey{message.Channel, message.ParentID}); ok && record.quote != nil {
				quote = record.quote
			}
			b.mu.Unlock()
		}
		prefix += helper.QuotePrefix(quote)
	}
	if markdownText && prefix != "" {
		formatted = "\n" + formatted
	}
	plain, formatted = literalText(prefix)+plain, escapeMarkdown(prefix)+formatted
	var pending []pendingFile
	var images []string
	var materialIDs []string
	defer func() {
		// Uploaded materials have a 100-image quota. QQ copies them when sending;
		// removing them afterwards preserves sent messages and releases the quota.
		b.mu.Lock()
		root := b.ctx
		b.mu.Unlock()
		if root == nil {
			root = ctx
		}
		cleanup, cancel := context.WithTimeout(root, 5*time.Second)
		defer cancel()
		for _, id := range materialIDs {
			if err := api.request(cleanup, "DELETE", "/v2/media-images/"+urlPath(id)+"/delete", nil, nil); err != nil {
				b.Log.WithError(err).Warn("QQ image material cleanup failed")
			}
		}
	}()
	for i, raw := range message.Extra["file"] {
		file, ok := raw.(config.FileInfo)
		if !ok || file.Avatar {
			continue
		}
		showName := true
		if flags := message.Extra["irc_media_filename"]; i < len(flags) && flags[i] == false {
			showName = false
		}
		uploaded := false
		if file.Data != nil && len(*file.Data) != 0 && ctx.Err() == nil {
			mime := http.DetectContentType(*file.Data)
			isImage := imageExtension(mime) != "" && len(*file.Data) <= 10<<20
			if useMarkdown && isImage {
				id, link, err := uploadImage(ctx, api, *file.Data, file.Name, mime)
				if id != "" {
					materialIDs = append(materialIDs, id)
				}
				if err == nil {
					images = append(images, imageMarkdown(*file.Data, link))
					uploaded = true
				} else {
					b.Log.WithError(err).Warn("QQ image upload failed; preserving attachment link")
				}
			} else {
				fileType := 4
				if isImage {
					fileType = 1
				}
				info, err := uploadMedia(ctx, api, message.Channel, *file.Data, file.Name, fileType)
				if err == nil {
					pending = append(pending, pendingFile{info: mediaInfo{Info: info}, image: isImage})
					uploaded = true
				} else {
					b.Log.WithError(err).Warn("QQ file upload failed; preserving attachment link")
				}
			}
		}
		if file.Comment == message.Text {
			file.Comment = ""
		}
		tail := attachmentDescription(file, showName, !uploaded)
		plain += tail
		formatted += escapeMarkdown(tail)
	}
	if len(images) != 0 {
		formatted += "\n" + strings.Join(images, "\n")
	}
	var first string
	preview := helper.QuotePreview("", message.Username, strings.TrimPrefix(plain, literalText(prefix)))
	plainImage := !useMarkdown && len(pending) != 0 && pending[0].image
	if strings.TrimSpace(plain) != "" || len(images) != 0 || plainImage {
		request := sendRequest{Type: 0, Content: plain, Reference: reference}
		if useMarkdown && (markdownText || native || len(images) != 0) {
			request.Type, request.Content, request.Markdown = 2, "", &markdown{Content: formatted, Verify: len(images) != 0}
		} else if plainImage {
			request.Type, request.Media = 7, &pending[0].info
			pending = pending[1:]
		}
		id, err := b.deliver(ctx, api, message.Channel, message.ParentID, request, preview)
		if len(images) != 0 && mediaRejected(err) {
			fallback := message
			fallback.Text = literalText(prefix) + cleanText(message.Text)
			for i, raw := range message.Extra["file"] {
				if file, ok := raw.(config.FileInfo); ok {
					showName := true
					if flags := message.Extra["irc_media_filename"]; i < len(flags) && flags[i] == false {
						showName = false
					}
					if file.Comment == message.Text {
						file.Comment = ""
					}
					fallback.Text += attachmentDescription(file, showName, true)
				}
			}
			id, err = b.deliver(ctx, api, message.Channel, message.ParentID,
				sendRequest{Type: 0, Content: literalText(fallback.Text), Reference: reference}, preview)
		}
		if err != nil {
			return "", err
		}
		first, reference = id, nil
	}
	for _, file := range pending {
		request := sendRequest{Type: 7, Media: &file.info, Reference: reference}
		id, err := b.deliver(ctx, api, message.Channel, message.ParentID, request, preview)
		if err != nil {
			return first, err
		}
		if first == "" {
			first, reference = id, nil
		}
	}
	return first, nil
}

func attachmentDescription(file config.FileInfo, name, link bool) string {
	var details []string
	if name {
		details = append(details, "[文件 "+cleanName(file.Name)+"]")
	}
	if link {
		if address := webURL(file.URL); address != "" {
			details = append(details, address)
		} else if strings.HasPrefix(file.URL, "media://") {
			//nolint:gosmopolitan // Match the existing Chinese attachment descriptions.
			details = append(details, "[文件上传失败] "+cleanText(file.URL))
		}
	}
	if file.Comment != "" {
		details = append(details, cleanText(file.Comment))
	}
	if len(details) == 0 {
		return ""
	}
	return "\n" + strings.Join(details, " ")
}

func mediaRejected(err error) bool {
	var e *apiError
	if !errors.As(err, &e) {
		return false
	}
	switch e.code {
	case 40034004, 40035009, 40035010, 304010:
		return true
	}
	return false
}
