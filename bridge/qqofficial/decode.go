package qqofficial

import (
	"encoding/base64"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/bridge/helper"
)

var incomingTokens = regexp.MustCompile(`<@!?([^>\s]+)>|<qqbot-at-user\s+id="([^"]+)"\s*/>|<qqbot-at-everyone\s*/>|<faceType=\d+,faceId="(\d+)"(?:,ext="([^"]*)")?>`)

func sceneValue(message groupMessage, key string) string {
	for _, value := range message.Scene.Ext {
		if strings.HasPrefix(value, key+"=") {
			return strings.TrimPrefix(value, key+"=")
		}
	}
	return ""
}

func (b *Bridge) incoming(event payload) (config.Message, bool) {
	if event.T != "GROUP_MESSAGE_CREATE" && event.T != "GROUP_AT_MESSAGE_CREATE" {
		if event.T == "GROUP_ADD_ROBOT" {
			var group struct {
				ID string `json:"group_openid"`
			}
			if json.Unmarshal(event.D, &group) == nil && validGroup(group.ID) {
				b.Log.WithField("group_openid", group.ID).Info("QQ official bot added to group")
			}
		}
		return config.Message{}, false
	}
	var incoming groupMessage
	if json.Unmarshal(event.D, &incoming) != nil || incoming.ID == "" || len(incoming.ID) > 1024 {
		return config.Message{}, false
	}
	if incoming.Group == "" {
		incoming.Group = incoming.LegacyGroup
	}
	if !validGroup(incoming.Group) || incoming.Author.id() == "" {
		return config.Message{}, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	state := b.groups[incoming.Group]
	if state == nil {
		if !b.discovery.Contains(incoming.Group) {
			b.discovery.Add(incoming.Group, true)
			b.Log.WithField("group_openid", incoming.Group).Info("QQ official message from unconfigured group")
		}
		return config.Message{}, false
	}
	b.snapshotEvent(event)
	for _, mention := range incoming.Mentions {
		if mention.IsYou {
			state.selfID = mention.id()
		}
		b.rememberName(incoming.Group, mention)
	}
	key := messageKey{incoming.Group, incoming.ID}
	record, _ := b.records.Get(key)
	if record != nil && record.outgoing {
		b.rememberReference(key, record, sceneValue(incoming, "msg_idx"))
		return config.Message{}, false
	}
	if incoming.Author.id() == state.selfID || incoming.Author.Bot {
		// Official IDs can be unavailable before a whitelist-only state lookup.
		// Ignore bot authors to prevent even an early, unconfirmed self echo looping.
		// Keep its index: an own echo can arrive before the REST receipt.
		b.rememberReference(key, record, sceneValue(incoming, "msg_idx"))
		return config.Message{}, false
	}
	if seen, ok := b.seen.Get(key); ok && time.Since(seen) < time.Hour {
		b.rememberReference(key, record, sceneValue(incoming, "msg_idx"))
		b.Log.WithField("has_reference_index", isRef(sceneValue(incoming, "msg_idx"))).
			Debug("QQ official duplicate message indexed")
		return config.Message{}, false
	}
	b.rememberName(incoming.Group, incoming.Author)
	parts := b.decodeContent(incoming)
	if event.T == "GROUP_AT_MESSAGE_CREATE" && (len(parts) == 0 || parts[0].Kind != config.MentionBot) {
		parts = append([]config.MentionPart{{Text: "@机器人 ", Kind: config.MentionBot}}, parts...)
	}
	message := config.Message{Account: b.Account, Protocol: "qqofficial", Channel: incoming.Group,
		ID: incoming.ID, UserID: incoming.Author.id(), Username: incoming.Author.name(), Avatar: webURL(incoming.Author.Avatar),
		MentionParts: parts, Extra: make(map[string][]any)}
	if message.Username == "" {
		if cached, ok := b.names.Get(messageKey{incoming.Group, incoming.Author.id()}); ok {
			message.Username = cached.name()
		}
	}
	if message.Username == "" {
		message.Username = message.UserID
	}
	for _, part := range parts {
		message.Text += part.Text
	}
	if incoming.Type == 101 && strings.TrimSpace(message.Text) == "" {
		parallel := decodeTranscript(incoming.ID, incoming.Elements)
		for _, node := range parallel.Nodes {
			if message.Text != "" {
				message.Text += "\n"
			}
			message.Text += node.Text
		}
		message.MentionParts = []config.MentionPart{{Text: message.Text, Kind: config.MentionLiteral}}
	}
	at, err := time.Parse(time.RFC3339Nano, incoming.Timestamp)
	if err == nil {
		message.Timestamp = at
	}
	ref := sceneValue(incoming, "ref_msg_idx")
	lookup := ""
	if incoming.Type == 103 || ref != "" {
		message.ParentID, lookup = b.parentMessage(incoming.Group, ref)
		b.logReplyReference(incoming, message.ParentID, lookup)
		var text strings.Builder
		for _, element := range incoming.Elements {
			if text.Len() != 0 {
				text.WriteByte('\n')
			}
			text.WriteString(element.Content)
		}
		message.Quote = helper.QuotePreview(message.ParentID, "", cleanText(text.String()))
		if record, ok := b.records.Get(messageKey{incoming.Group, message.ParentID}); ok && record.quote != nil {
			message.Quote = helper.QuotePreview(message.ParentID, record.quote.Username, record.quote.Text)
		}
		if strings.TrimSpace(message.Text) == "" {
			message.Text = "[回复]"
			message.MentionParts = []config.MentionPart{{Text: message.Text, Kind: config.MentionLiteral}}
		}
	}
	if incoming.Type == 102 || containsTranscript(incoming.Elements, 0) {
		transcript := decodeTranscript(incoming.ID, incoming.Elements)
		if len(transcript.Nodes) == 0 && incoming.Type == 102 {
			transcript = renderedTranscript(incoming.ID, incoming.Content, b.GetInt("RenderedForwardCopies"))
		}
		if len(transcript.Nodes) > 0 {
			message.Extra["file"] = []any{transcriptFile(transcript)}
			message.Text = "[聊天记录]"
			message.MentionParts = []config.MentionPart{{Text: message.Text, Kind: config.MentionLiteral}}
		}
	}
	if strings.TrimSpace(message.Text) == "" && incoming.Type == 3 {
		message.Text = "[卡片]"
		message.MentionParts = []config.MentionPart{{Text: message.Text, Kind: config.MentionLiteral}}
	}
	if strings.TrimSpace(message.Text) == "" {
		return config.Message{}, false
	}
	b.seen.Add(key, time.Now())
	record = &messageRecord{at: at, ref: sceneValue(incoming, "msg_idx"), quote: helper.QuotePreview(message.ID, message.Username, message.Text)}
	b.records.Add(key, record)
	b.rememberReference(key, record, record.ref)
	b.Log.WithField("message_id", message.ID).WithField("has_reference_index", isRef(record.ref)).
		WithField("group_openid", incoming.Group).WithField("message_type", incoming.Type).
		WithField("message_reference_index", record.ref).WithField("reply_reference_index", ref).
		WithField("parent_message_id", message.ParentID).
		WithField("reference_lookup", lookup).
		WithField("reference_cache_entries", b.refs.Len()).
		WithField("message_cache_entries", b.records.Len()).
		Debug("QQ official incoming message indexed")
	state.contexts = append(state.contexts, message.ID)
	if len(state.contexts) > 20 {
		state.contexts = state.contexts[len(state.contexts)-20:]
	}
	return message, true
}

// Called with b.mu held. Only names provided by the event are trusted identities.
func (b *Bridge) rememberName(group string, info user) {
	if info.id() == "" || info.name() == "" {
		return
	}
	b.names.Add(messageKey{group, info.id()}, info)
}

func (b *Bridge) decodeContent(message groupMessage) []config.MentionPart {
	var parts []config.MentionPart
	text := cleanText(message.Content)
	last := 0
	for _, location := range incomingTokens.FindAllStringSubmatchIndex(text, -1) {
		if location[0] > last {
			parts = append(parts, config.MentionPart{Text: text[last:location[0]], Kind: config.MentionText})
		}
		last = location[1]
		token := text[location[0]:location[1]]
		part := config.MentionPart{Text: token, Kind: config.MentionLiteral}
		if location[6] >= 0 {
			ext := ""
			if location[8] >= 0 {
				ext = text[location[8]:location[9]]
			}
			part.Text = faceText(text[location[6]:location[7]], ext)
		} else {
			id := "all"
			for _, start := range []int{2, 4} {
				if location[start] >= 0 {
					id = text[location[start]:location[start+1]]
				}
			}
			for _, mention := range message.Mentions {
				if mention.id() != id && !(id == "all" && mention.Scope == "all") {
					continue
				}
				part.Kind, part.UserID, part.Account, part.Channel = config.MentionNative, id, b.Account, message.Group
				switch {
				case mention.IsYou || (b.groups[message.Group].selfID != "" && mention.id() == b.groups[message.Group].selfID):
					part.Kind, part.Text = config.MentionBot, "@机器人"
				case id == "all":
					part.Text = "@全体成员"
				case mention.name() != "":
					part.Text = "@" + mention.name()
				default:
					part.Text = "@" + id
				}
				break
			}
		}
		parts = append(parts, part)
	}
	if last < len(text) {
		parts = append(parts, config.MentionPart{Text: text[last:], Kind: config.MentionText})
	}
	for _, file := range message.Attachments {
		parts = append(parts, config.MentionPart{Text: attachmentText(file), Kind: config.MentionLiteral})
	}
	return parts
}

func faceText(id, ext string) string {
	name := "表情 " + id
	if raw, err := base64.StdEncoding.DecodeString(ext); err == nil {
		var face struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(raw, &face) == nil && face.Text != "" {
			name = strings.Trim(cleanName(face.Text), "[]")
		}
	}
	return "[" + name + "]"
}

func attachmentText(file attachment) string {
	label := "文件"
	switch {
	case strings.HasPrefix(file.Type, "image"):
		label = "图片"
	case strings.HasPrefix(file.Type, "video"):
		label = "视频"
	case file.Type == "voice" || strings.HasPrefix(file.Type, "audio"):
		label = "语音"
		if file.WAV != "" {
			file.URL = file.WAV
		}
	}
	if name := cleanName(file.Name); name != "" {
		label += " " + name
	}
	text := " [" + label + "]"
	if address := webURL(file.URL); address != "" {
		text += " " + address
	}
	return text
}

func containsTranscript(elements []messageElement, depth int) bool {
	if depth > 8 {
		return false
	}
	for _, element := range elements {
		if element.Type == 102 || containsTranscript(element.Elements, depth+1) {
			return true
		}
	}
	return false
}

func decodeTranscript(id string, elements []messageElement) *config.MessageForward {
	forward := &config.MessageForward{ID: id}
	remaining := 128 << 10
	truncated := false
	var walk func([]messageElement, int)
	walk = func(elements []messageElement, depth int) {
		if depth > 8 || remaining <= 0 || len(forward.Nodes) >= 200 {
			truncated = truncated || len(elements) > 0
			return
		}
		for _, element := range elements {
			if remaining <= 0 || len(forward.Nodes) >= 200 {
				truncated = true
				return
			}
			text := cleanText(element.Content)
			for _, file := range element.Attachments {
				if text != "" {
					text += "\n"
				}
				text += transcriptAttachment(file)
			}
			if text != "" {
				clipped := len(text) > remaining
				text = truncateText(text, remaining)
				remaining -= len(text)
				if clipped {
					truncated, remaining = true, 0
				}
				name := element.Author.name()
				if name == "" {
					name = "未知作者"
				}
				forward.Nodes = append(forward.Nodes, config.ForwardNode{Username: name, Text: text})
			}
			walk(element.Elements, depth+1)
		}
	}
	walk(elements, 0)
	if truncated {
		forward.Nodes = append(forward.Nodes, config.ForwardNode{Text: "[聊天记录已截断]"})
	}
	return forward
}

func truncateText(text string, bytes int) string {
	if len(text) <= bytes {
		return text
	}
	for bytes > 0 && text[bytes]&0xc0 == 0x80 {
		bytes--
	}
	return text[:bytes]
}
