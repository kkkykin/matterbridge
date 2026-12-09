package birc

import (
	"crypto/rand"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/lrstanley/girc"
	"github.com/matterbridge-org/matterbridge/bridge/config"
)

const (
	ircMultilineCap       = "draft/multiline"
	ircMultilineConcatTag = "draft/multiline-concat"
	// Bound incomplete server batches independently of client-to-server limits.
	ircMultilineMaxBytes   = 1 << 20
	ircMultilineMaxLines   = 4096
	ircMultilineMaxPending = 64
)

type ircMultilineLimits struct{ maxBytes, maxLines int }

type ircMultilineBatch struct {
	event   girc.Event
	text    strings.Builder
	lines   int
	invalid bool
}

type ircMultiline struct {
	mu      sync.Mutex
	limits  ircMultilineLimits
	batches map[string]*ircMultilineBatch
}

func newIRCMultiline() *ircMultiline {
	return &ircMultiline{batches: make(map[string]*ircMultilineBatch)}
}

func (m *ircMultiline) sendLimits() ircMultilineLimits {
	if m == nil {
		return ircMultilineLimits{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.limits
}

// Called from ALL_EVENTS in the foreground, so batch boundaries and fragments
// are processed in wire order even though normal message handlers run in the background.
func (b *Birc) handleMultiline(client *girc.Client, event girc.Event) {
	if b.multiline == nil {
		return
	}
	complete := b.multiline.handle(event)
	if complete != nil {
		b.handleReplyEcho(client, *complete)
		b.handlePrivMsg(client, *complete)
	}
}

// ALL_EVENTS has already absorbed multiline fragments before this foreground
// callback runs. Keep unrelated batches and normal messages on the original path.
func (b *Birc) handleIRCMessage(client *girc.Client, event girc.Event) {
	if ref, tagged := event.Tags.Get("batch"); tagged && b.multiline != nil {
		b.multiline.mu.Lock()
		_, multiline := b.multiline.batches[ref]
		b.multiline.mu.Unlock()
		if multiline {
			return
		}
	}
	if event.Command == girc.NOTICE {
		go b.handleNotice(client, event)
	} else {
		go b.handlePrivMsg(client, event)
	}
}

func (m *ircMultiline) handle(event girc.Event) *girc.Event {
	m.mu.Lock()
	defer m.mu.Unlock()

	switch event.Command {
	case girc.INITIALIZED, girc.DISCONNECTED:
		m.limits = ircMultilineLimits{}
		clear(m.batches)
	case girc.CAP:
		if len(event.Params) < 3 {
			return nil
		}
		for _, capability := range strings.Fields(event.Last()) {
			name, value, _ := strings.Cut(capability, "=")
			if name != ircMultilineCap {
				continue
			}
			switch event.Params[1] {
			case girc.CAP_LS, girc.CAP_NEW:
				m.limits = parseMultilineLimits(value)
			case girc.CAP_DEL:
				m.limits = ircMultilineLimits{}
				clear(m.batches)
			}
		}
	case "BATCH":
		if len(event.Params) == 0 || len(event.Params[0]) < 2 {
			return nil
		}
		ref := event.Params[0][1:]
		if event.Params[0][0] == '-' {
			batch := m.batches[ref]
			delete(m.batches, ref)
			if batch != nil && !batch.invalid && batch.lines != 0 && strings.Trim(batch.text.String(), "\n") != "" {
				batch.event.Params[1] = batch.text.String()
				return &batch.event
			}
		} else if event.Params[0][0] == '+' && len(event.Params) >= 3 && event.Params[1] == ircMultilineCap {
			for id, batch := range m.batches {
				if time.Since(batch.event.Timestamp) > time.Minute {
					delete(m.batches, id)
				}
			}
			if _, exists := m.batches[ref]; exists {
				m.batches[ref].invalid = true
				m.batches[ref].text.Reset()
				return nil
			}
			if len(m.batches) >= ircMultilineMaxPending {
				return nil
			}
			start := event.Copy()
			start.Tags.Remove("batch")
			start.Params = []string{event.Params[2], ""}
			start.Command = ""
			m.batches[ref] = &ircMultilineBatch{event: *start}
		}
	case girc.PRIVMSG, girc.NOTICE:
		ref, tagged := event.Tags.Get("batch")
		if !tagged {
			return nil
		}
		batch := m.batches[ref]
		if batch == nil || batch.invalid {
			return nil
		}
		_, concat := event.Tags.Get(ircMultilineConcatTag)
		if len(event.Params) != 2 || event.Source == nil ||
			event.Params[0] != batch.event.Params[0] ||
			(batch.event.Source != nil && event.Source.ID() != batch.event.Source.ID()) ||
			(batch.lines != 0 && event.Command != batch.event.Command) ||
			(concat && event.Last() == "") {
			batch.invalid = true
			batch.text.Reset()
			return nil
		}
		newline := batch.lines != 0 && !concat
		size := batch.text.Len() + len(event.Last())
		if newline {
			size++
		}
		if size > ircMultilineMaxBytes || batch.lines >= ircMultilineMaxLines {
			batch.invalid = true
			batch.text.Reset()
			return nil
		}
		if batch.lines == 0 {
			batch.event.Source = event.Source.Copy()
			batch.event.Command = event.Command
		}
		if newline {
			batch.text.WriteByte('\n')
		}
		batch.text.WriteString(event.Last())
		batch.lines++
	}
	return nil
}

func parseMultilineLimits(value string) (limits ircMultilineLimits) {
	for _, attr := range strings.Split(value, ",") {
		name, raw, ok := strings.Cut(attr, "=")
		if !ok {
			continue
		}
		if name != "max-bytes" && name != "max-lines" {
			continue
		}
		n, err := strconv.Atoi(raw)
		if err != nil || raw == "" || strings.Trim(raw, "0123456789") != "" {
			return ircMultilineLimits{}
		}
		switch name {
		case "max-bytes":
			limits.maxBytes = n
		case "max-lines":
			limits.maxLines = n
		}
	}
	if limits.maxBytes <= 0 || limits.maxLines < 0 {
		return ircMultilineLimits{}
	}
	return limits
}

func (b *Birc) canSendMultiline(message config.Message) bool {
	// Ergo accepts only PRIVMSG/NOTICE within a multiline batch. Keep RELAYMSG
	// and per-line CTCP ACTION framing on their existing send paths.
	return !b.GetBool("UseRelayMsg") && message.Event != config.EventUserAction &&
		b.multiline.sendLimits().maxBytes > 0 && b.i.HasCapability(ircMultilineCap) &&
		b.i.HasCapability("batch") && b.i.HasCapability("message-tags")
}

type ircMultilinePart struct {
	text   string
	concat bool
}

// splitMultiline preserves UTF-8, whitespace and blank lines. max-lines counts
// wire fragments (including concat fragments), as in Ergo's LenLines().
func splitMultiline(text string, budget int, limits ircMultilineLimits) ([][]ircMultilinePart, error) {
	if budget <= 0 || limits.maxBytes <= 0 {
		return nil, errMessagePrefixTooLong
	}
	var batches [][]ircMultilinePart
	var batch []ircMultilinePart
	bytes := 0
	flush := func() {
		if len(batch) > 0 {
			batches = append(batches, batch)
		}
		batch = nil
		bytes = 0
	}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		concat := false
		for {
			separator := 0
			if len(batch) > 0 && !concat {
				separator = 1
			}
			if (limits.maxLines > 0 && len(batch) >= limits.maxLines) || bytes+separator >= limits.maxBytes {
				flush()
				separator = 0
			}
			n := min(len(line), budget, limits.maxBytes-bytes-separator)
			for n > 0 && n < len(line) && !utf8.RuneStart(line[n]) {
				n--
			}
			if n == 0 && len(line) > 0 {
				if len(batch) > 0 {
					flush()
					continue
				}
				return nil, errMessageBudgetTooSmall
			}
			batch = append(batch, ircMultilinePart{text: line[:n], concat: concat && len(batch) > 0})
			bytes += n + separator
			line = line[n:]
			if line == "" {
				break
			}
			concat = true
		}
	}
	flush()
	return batches, nil
}

func (b *Birc) sendMultiline(line string, message config.Message) (bool, error) {
	header, text, ok := strings.Cut(line, " :")
	if !ok || (!strings.HasPrefix(header, "PRIVMSG ") && !strings.HasPrefix(header, "NOTICE ")) {
		return false, nil
	}
	lineLength := b.MessageLength
	if b.maxLen > 0 {
		lineLength = min(lineLength, b.maxLen+defaultMaxPrefix)
	}
	budget := lineLength - b.MessagePrefix - len(header) - len(" :")
	if len(text) <= budget && !strings.ContainsAny(text, "\r\n") {
		return false, nil
	}
	if strings.Trim(text, "\r\n") == "" {
		return true, nil // Ergo rejects batches containing only empty lines.
	}
	batches, err := splitMultiline(text, budget, b.multiline.sendLimits())
	if err != nil {
		return true, err
	}
	for index, parts := range batches {
		// An empty-only batch cannot be represented on IRC.
		nonempty := false
		for _, part := range parts {
			nonempty = nonempty || part.text != ""
		}
		if !nonempty {
			continue
		}
		if index > 0 && b.MessageDelay > 0 {
			time.Sleep(time.Duration(b.MessageDelay) * time.Millisecond)
		}
		ref := "mb-" + rand.Text()
		start := "BATCH +" + ref + " " + ircMultilineCap + " " + message.Channel
		if err := b.sendIRCLine(start, message); err != nil {
			return true, err
		}
		for _, part := range parts {
			tags := girc.Tags{"batch": ref}
			if part.concat {
				tags[ircMultilineConcatTag] = ""
			}
			if err := b.i.Cmd.SendRawNoSplit(string(tags.Bytes()) + " " + header + " :" + part.text); err != nil {
				return true, err
			}
		}
		if err := b.i.Cmd.SendRawNoSplit("BATCH -" + ref); err != nil {
			return true, err
		}
	}
	return true, nil
}
