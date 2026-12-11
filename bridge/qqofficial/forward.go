package qqofficial

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/matterbridge-org/matterbridge/bridge/config"
)

var recordTitle = regexp.MustCompile(`^\[[^\r\n]+的聊天记录\](?:\r?\n|$)`)
var recordHeading = regexp.MustCompile(`(?m)^===\s*消息\s+\d+\s*===\s*$`)
var recordAttachment = regexp.MustCompile(`^\[附件\d+\]`)
var recordURL = regexp.MustCompile(`https?://[^\s)]+`)

// Some official type-102 events contain only a platform-rendered transcript in
// content, with no msg_elements. Parse that representation without treating its
// authors or mentions as live group identities.
func renderedTranscript(id, text string, copies int) *config.MessageForward {
	forward := &config.MessageForward{ID: id}
	text = cleanText(text)
	if !recordTitle.MatchString(strings.TrimSpace(text)) {
		return forward
	}
	positions := recordHeading.FindAllStringIndex(text, 401)
	if len(positions) == 0 {
		return forward
	}
	var nodes []config.ForwardNode
	for i, heading := range positions {
		if i >= 400 {
			break
		}
		end := len(text)
		if i+1 < len(positions) {
			end = positions[i+1][0]
		}
		name := "未知作者"
		var lines []string
		for _, line := range strings.Split(text[heading[1]:end], "\n") {
			switch {
			case strings.HasPrefix(line, "[发送者]"):
				if author := cleanName(strings.TrimPrefix(line, "[发送者]")); author != "" {
					name = author
				}
			case strings.HasPrefix(line, "[消息内容]"):
				lines = append(lines, strings.TrimPrefix(strings.TrimPrefix(line, "[消息内容]"), " "))
			case recordAttachment.MatchString(line):
				lines = append(lines, renderedAttachment(line))
			default:
				lines = append(lines, line)
			}
		}
		body := strings.TrimSpace(strings.Join(lines, "\n"))
		body = incomingTokens.ReplaceAllStringFunc(body, func(token string) string {
			match := incomingTokens.FindStringSubmatch(token)
			if match[3] != "" {
				return faceText(match[3], match[4])
			}
			return token
		})
		if strings.Contains(body, "合并转发消息") && strings.Contains(body, "[聊天记录]") {
			body += "\n[嵌套转发：平台仅下发摘要，未提供内部记录]"
		}
		nodes = append(nodes, config.ForwardNode{Username: name, Text: body})
	}
	// This workaround is opt-in: genuine repeated messages remain intact by
	// default. Collapse a confirmed number of copies only if the entire sequence
	// matches, ignoring the volatile rkey of the same attachment resource.
	if copies == 2 && len(positions) <= 400 && len(nodes)%2 == 0 {
		half, equal := len(nodes)/2, true
		for i := 0; i < half; i++ {
			if nodes[i].Username != nodes[i+half].Username || canonicalRecord(nodes[i].Text) != canonicalRecord(nodes[i+half].Text) {
				equal = false
				break
			}
		}
		if equal {
			nodes = nodes[:half]
		}
	}
	remaining := 128 << 10
	truncated := len(positions) > 400
	for _, node := range nodes {
		if len(forward.Nodes) >= 200 || remaining <= 0 {
			truncated = true
			break
		}
		clipped := len(node.Text) > remaining
		node.Text = truncateText(node.Text, remaining)
		remaining -= len(node.Text)
		forward.Nodes = append(forward.Nodes, node)
		if clipped {
			truncated = true
			break
		}
	}
	if truncated {
		forward.Nodes = append(forward.Nodes, config.ForwardNode{Text: "[聊天记录已截断]"})
	}
	return forward
}

func renderedAttachment(line string) string {
	position := strings.Index(line, "URL:")
	if position < 0 {
		return line
	}
	address := webURL(strings.TrimSpace(line[position+4:]))
	if address == "" {
		return line
	}
	name := ""
	if start := strings.Index(line[:position], "文件名:"); start >= 0 {
		name = line[start+len("文件名:") : position]
		for _, field := range []string{" 尺寸:", " 大小:"} {
			if end := strings.Index(name, field); end >= 0 {
				name = name[:end]
			}
		}
	}
	kind := "file"
	switch {
	case strings.Contains(line[:position], "类型:图片"), strings.Contains(line[:position], "类型:动图"):
		kind = "image"
	case strings.Contains(line[:position], "类型:语音"):
		kind = "voice"
	case strings.Contains(line[:position], "类型:视频"):
		kind = "video"
	}
	return transcriptAttachment(attachment{URL: address, Name: strings.TrimSpace(name), Type: kind})
}

func transcriptAttachment(file attachment) string {
	if (file.Type == "voice" || strings.HasPrefix(file.Type, "audio")) && file.WAV != "" {
		file.URL = file.WAV
	}
	address := webURL(file.URL)
	if address == "" {
		return strings.TrimSpace(attachmentText(file))
	}
	name := cleanName(file.Name)
	if name == "" {
		name = "附件"
	}
	prefix := ""
	if strings.HasPrefix(file.Type, "image") {
		prefix = "!"
	}
	address = strings.NewReplacer("(", "%28", ")", "%29", "<", "%3C", ">", "%3E").Replace(address)
	return prefix + "[" + escapeMarkdown(name) + "](" + address + ")"
}

func transcriptFile(forward *config.MessageForward) config.FileInfo {
	var text strings.Builder
	for i, node := range forward.Nodes {
		if i > 0 {
			text.WriteByte('\n')
		}
		if node.Username != "" {
			text.WriteString("# " + escapeMarkdown(cleanName(node.Username)) + "\n")
		}
		text.WriteString(strings.TrimSpace(node.Text))
		text.WriteByte('\n')
	}
	data := []byte(text.String())
	return config.FileInfo{Name: "qq_forward.md", Data: &data, Size: int64(len(data))}
}

func canonicalRecord(text string) string {
	return recordURL.ReplaceAllStringFunc(strings.TrimSpace(text), func(address string) string {
		u, err := url.Parse(address)
		if err != nil {
			return address
		}
		// Other hosts' query parameters may identify different resources.
		if u.Hostname() != "multimedia.nt.qq.com.cn" {
			return address
		}
		query := u.Query()
		query.Del("rkey")
		u.RawQuery = query.Encode()
		return u.String()
	})
}
