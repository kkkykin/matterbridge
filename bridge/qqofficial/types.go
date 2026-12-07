package qqofficial

import "encoding/json"

type payload struct {
	Op int             `json:"op"`
	D  json.RawMessage `json:"d"`
	S  *int64          `json:"s,omitempty"`
	T  string          `json:"t,omitempty"`
	ID string          `json:"id,omitempty"`
}

type user struct {
	ID     string `json:"id"`
	OpenID string `json:"member_openid"`
	Name   string `json:"username"`
	Nick   string `json:"member_nickname"`
	Avatar string `json:"avatar"`
	Bot    bool   `json:"bot"`
	IsYou  bool   `json:"is_you"`
	Scope  string `json:"scope"`
	Role   string `json:"member_role"`
}

func (u user) id() string {
	if u.OpenID != "" {
		return u.OpenID
	}
	return u.ID
}

func (u user) name() string {
	if name := cleanName(u.Nick); name != "" {
		return name
	}
	return cleanName(u.Name)
}

type attachment struct {
	URL  string `json:"url"`
	Name string `json:"filename"`
	Type string `json:"content_type"`
	WAV  string `json:"voice_wav_url"`
}

type messageElement struct {
	Index       string           `json:"msg_idx"`
	Author      user             `json:"author"`
	Type        int              `json:"message_type"`
	Content     string           `json:"content"`
	Attachments []attachment     `json:"attachments"`
	Elements    []messageElement `json:"msg_elements"`
}

type groupMessage struct {
	ID          string           `json:"id"`
	Group       string           `json:"group_openid"`
	LegacyGroup string           `json:"group_id"`
	Author      user             `json:"author"`
	Content     string           `json:"content"`
	Timestamp   string           `json:"timestamp"`
	Type        int              `json:"message_type"`
	Mentions    []user           `json:"mentions"`
	Attachments []attachment     `json:"attachments"`
	Elements    []messageElement `json:"msg_elements"`
	Scene       struct {
		Ext []string `json:"ext"`
	} `json:"message_scene"`
}

type sendRequest struct {
	Type      int               `json:"msg_type"`
	Content   string            `json:"content,omitempty"`
	Markdown  *markdown         `json:"markdown,omitempty"`
	Media     *mediaInfo        `json:"media,omitempty"`
	MessageID string            `json:"msg_id,omitempty"`
	EventID   string            `json:"event_id,omitempty"`
	Sequence  int               `json:"msg_seq,omitempty"`
	Reference *messageReference `json:"message_reference,omitempty"`
}

type markdown struct {
	Content string `json:"content"`
	Verify  bool   `json:"force_verify_image_resource,omitempty"`
}

type mediaInfo struct {
	Info string `json:"file_info"`
}

type messageReference struct {
	ID string `json:"message_id"`
}

type sendResponse struct {
	ID    string `json:"id"`
	Audit string `json:"audit_id"`
	Ext   struct {
		Ref string `json:"ref_idx"`
	} `json:"ext_info"`
}
