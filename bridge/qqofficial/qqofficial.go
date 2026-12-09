// Package qqofficial bridges QQ open-platform groups directly to matterbridge.
package qqofficial

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	lru "github.com/hashicorp/golang-lru/v2"
	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
)

type messageKey struct{ group, id string }

type messageRecord struct {
	at        time.Time
	seq, used int
	exhausted bool
	ref       string
	quote     *config.MessageQuote
	outgoing  bool
}

type groupState struct {
	gate     chan struct{}
	contexts []string
	selfID   string
}

// Bridge implements the normal matterbridge lifecycle for QQ official group bots.
type Bridge struct {
	*bridge.Config
	lifecycle sync.Mutex
	mu        sync.Mutex
	ctx       context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	api       *apiClient
	gateway   *eventGateway
	groups    map[string]*groupState
	records   *lru.Cache[messageKey, *messageRecord]
	refs      *lru.Cache[messageKey, string]
	seen      *lru.Cache[messageKey, time.Time]
	names     *lru.Cache[messageKey, user]
	discovery *lru.Cache[string, bool]
}

// New creates an independent official bridge; no ordinary QQ login is required.
func New(cfg *bridge.Config) bridge.Bridger {
	records, _ := lru.New[messageKey, *messageRecord](4096)
	refs, _ := lru.New[messageKey, string](4096)
	seen, _ := lru.New[messageKey, time.Time](4096)
	names, _ := lru.New[messageKey, user](4096)
	discovery, _ := lru.New[string, bool](1024)
	b := &Bridge{Config: cfg, groups: make(map[string]*groupState), records: records, refs: refs, seen: seen, names: names, discovery: discovery}
	if !b.IsKeySet("PreserveThreading") {
		b.SetBool("PreserveThreading", true)
	}
	return b
}

func (b *Bridge) Connect() error {
	b.lifecycle.Lock()
	defer b.lifecycle.Unlock()
	b.mu.Lock()
	connected := b.cancel != nil
	b.mu.Unlock()
	if connected {
		return errors.New("QQ official bridge already connected")
	}
	appID, secret := strings.TrimSpace(b.GetString("AppID")), b.GetString("AppSecret")
	if appID == "" || secret == "" || strings.ContainsAny(appID+secret, "\r\n\x00") {
		return errors.New("QQ official AppID and AppSecret must be configured")
	}
	limit := b.GetInt("PassiveReplyLimit")
	if b.IsKeySet("PassiveReplyLimit") && limit != 5 && limit != 50 {
		return errors.New("QQ official PassiveReplyLimit must be 5 or 50")
	}
	if copies := b.GetInt("RenderedForwardCopies"); b.IsKeySet("RenderedForwardCopies") && copies != 1 && copies != 2 {
		return errors.New("QQ official RenderedForwardCopies must be 1 or 2")
	}
	base := strings.TrimRight(b.GetString("APIURL"), "/")
	if base == "" {
		base = apiEndpoint
		if b.GetBool("Sandbox") {
			base = "https://sandbox.api.bot.qq.com"
		}
	}
	u, err := validURL(base, "http", "https")
	if err != nil {
		return fmt.Errorf("invalid QQ official APIURL: %w", err)
	}
	if u.RawQuery != "" || u.ForceQuery {
		return errors.New("QQ official APIURL cannot contain query parameters")
	}
	tokenURL := b.GetString("TokenURL")
	if tokenURL == "" {
		tokenURL = apiEndpoint + "/app/getAppAccessToken"
	}
	if _, err := validURL(tokenURL, "http", "https"); err != nil {
		return fmt.Errorf("invalid QQ official TokenURL: %w", err)
	}
	address := b.GetString("GatewayURL")
	if address != "" {
		if _, err := validURL(address, "ws", "wss"); err != nil {
			return fmt.Errorf("invalid QQ official GatewayURL: %w", err)
		}
	}
	httpClient := b.HttpClient
	if httpClient == nil {
		httpClient = &http.Client{}
	}
	// The shared client has a five-second timeout. API requests and uploads use
	// their own context deadlines while retaining its proxy and TLS transport.
	apiHTTP := *httpClient
	apiHTTP.Timeout = 0
	api := &apiClient{base: base, tokenURL: tokenURL, appID: appID, secret: secret, http: &apiHTTP}
	ctx, cancel := context.WithCancel(context.Background())
	if _, err := api.accessToken(ctx); err != nil {
		if credentialError(err) {
			cancel()
			return err
		}
		b.Log.WithError(err).Warn("Initial QQ access token unavailable; gateway will retry")
	}
	queue := make(chan payload, 256)
	gateway := newGateway(api, address, b.Log, func(event payload) bool {
		select {
		case queue <- event:
			return true
		default:
			b.Log.Error("QQ official event queue full; reconnecting to resume events")
			return false
		}
	})
	b.mu.Lock()
	b.ctx, b.cancel, b.api, b.gateway = ctx, cancel, api, gateway
	b.records.Purge()
	b.refs.Purge()
	b.seen.Purge()
	b.names.Purge()
	for _, group := range b.groups {
		group.contexts, group.selfID = nil, ""
	}
	b.mu.Unlock()
	b.wg.Add(3)
	go func() { defer b.wg.Done(); gateway.run(ctx) }()
	go func() { defer b.wg.Done(); api.refresh(ctx, b.Log) }()
	go func() {
		defer b.wg.Done()
		for {
			select {
			case <-ctx.Done():
				return
			case event := <-queue:
				message, ok := b.incoming(event)
				if !ok {
					continue
				}
				select {
				case b.Remote <- message:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return nil
}

func (b *Bridge) Disconnect() error {
	b.lifecycle.Lock()
	defer b.lifecycle.Unlock()
	b.mu.Lock()
	cancel := b.cancel
	b.cancel = nil
	b.mu.Unlock()
	if cancel != nil {
		cancel()
		b.wg.Wait()
	}
	return nil
}

func (b *Bridge) JoinChannel(channel config.ChannelInfo) error {
	if !validGroup(channel.Name) {
		return errors.New("QQ official channel must be a group openid without prefixes or whitespace")
	}
	b.mu.Lock()
	if b.groups[channel.Name] == nil {
		b.groups[channel.Name] = &groupState{gate: make(chan struct{}, 1)}
	}
	ctx, api := b.ctx, b.api
	b.mu.Unlock()
	// Membership is managed in QQ. Introspection requires a separate whitelist.
	if b.GetBool("CheckGroupState") && ctx != nil && api != nil {
		lookup, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		var state struct {
			Self      string `json:"member_openid"`
			Proactive bool   `json:"allow_proactive_msg"`
			Receive   string `json:"recv_msg_setting"`
		}
		if err := api.request(lookup, "GET", groupPath(channel.Name)+"/bot_state", nil, &state); err != nil {
			b.Log.WithError(err).Debug("QQ group state unavailable; continuing without introspection")
		} else {
			b.mu.Lock()
			b.groups[channel.Name].selfID = state.Self
			b.mu.Unlock()
			b.Log.WithField("group", channel.Name).Infof("QQ group receive=%s, proactive=%t", state.Receive, state.Proactive)
		}
	}
	return nil
}

func (b *Bridge) Send(message config.Message) (string, error) {
	if message.Event != "" && message.Event != config.EventUserAction {
		return "", nil
	}
	b.mu.Lock()
	ctx, api, gateway, group := b.ctx, b.api, b.gateway, b.groups[message.Channel]
	if b.cancel == nil || ctx == nil || api == nil || gateway == nil || ctx.Err() != nil {
		b.mu.Unlock()
		return "", errors.New("QQ official bridge is not connected")
	}
	b.wg.Add(1)
	b.mu.Unlock()
	defer b.wg.Done()
	if group == nil {
		return "", errors.New("QQ official group has not been joined")
	}
	seconds := b.GetInt("SendTimeout")
	if seconds <= 0 {
		seconds = 90
	}
	call, cancel := context.WithTimeout(ctx, time.Duration(seconds)*time.Second)
	defer cancel()
	select {
	case group.gate <- struct{}{}:
		defer func() { <-group.gate }()
	case <-call.Done():
		return "", call.Err()
	}
	if err := gateway.waitReady(call); err != nil {
		return "", err
	}
	return b.sendMessage(call, api, message)
}

var groupPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func validGroup(group string) bool { return groupPattern.MatchString(group) }

func validURL(address string, schemes ...string) (*url.URL, error) {
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return nil, errors.New("URL needs a host and cannot contain user information or a fragment")
	}
	for _, scheme := range schemes {
		if u.Scheme == scheme {
			return u, nil
		}
	}
	return nil, errors.New("unsupported URL scheme")
}

func cleanText(text string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || !unicode.IsControl(r) {
			return r
		}
		return -1
	}, strings.ReplaceAll(text, "\r\n", "\n"))
}

func cleanName(name string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, name))
}

func webURL(address string) string {
	if address == "" {
		return ""
	}
	if strings.HasPrefix(address, "//") {
		address = "https:" + address
	} else if !strings.Contains(address, "://") {
		address = "https://" + address
	}
	if _, err := validURL(address, "http", "https"); err != nil {
		return ""
	}
	return address
}

// claim reserves a target-group reply before sending. Failed or unknown requests
// still consume the local reservation, so a retry cannot reuse a sequence.
func (b *Bridge) claim(group, preferred string) (string, int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	state := b.groups[group]
	limit := b.GetInt("PassiveReplyLimit")
	if limit != 50 {
		limit = 5
	}
	usable := func(id string) (*messageRecord, bool) {
		record, ok := b.records.Get(messageKey{group, id})
		return record, ok && !record.outgoing && !record.exhausted && record.used < limit &&
			time.Now().Before(record.at.Add(time.Hour-10*time.Second))
	}
	id := preferred
	record, ok := usable(id)
	if !ok {
		for i := len(state.contexts) - 1; i >= 0; i-- {
			id = state.contexts[i]
			if record, ok = usable(id); ok {
				break
			}
		}
	}
	if !ok {
		return "", 0
	}
	record.seq++
	record.used++
	return id, record.seq
}

func (b *Bridge) reference(group, id string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if record, ok := b.records.Get(messageKey{group, id}); ok && isRef(record.ref) {
		return record.ref
	}
	return ""
}

func (b *Bridge) deliver(ctx context.Context, api *apiClient, group, preferred string, request sendRequest, preview *config.MessageQuote) (string, error) {
	for attempt := 0; attempt < 3; attempt++ {
		request.MessageID, request.Sequence = b.claim(group, preferred)
		reference := ""
		if request.Reference != nil {
			reference = request.Reference.ID
		}
		b.Log.WithField("msg_type", request.Type).WithField("has_markdown", request.Markdown != nil).
			WithField("reference_id", reference).Debug("QQ official outgoing message metadata")
		var reply sendResponse
		err := api.request(ctx, "POST", groupPath(group)+"/messages", request, &reply)
		if err == nil {
			if reply.ID == "" {
				return "", errors.New("QQ send accepted without a message ID; delivery or review remains unconfirmed")
			}
			b.mu.Lock()
			b.records.Add(messageKey{group, reply.ID}, &messageRecord{at: time.Now(), outgoing: true, ref: reply.Ext.Ref, quote: preview})
			if isRef(reply.Ext.Ref) {
				b.refs.Add(messageKey{group, reply.Ext.Ref}, reply.ID)
			}
			b.Log.WithField("group_openid", group).WithField("message_id", reply.ID).
				WithField("message_reference_index", reply.Ext.Ref).
				WithField("reference_cache_entries", b.refs.Len()).
				WithField("message_cache_entries", b.records.Len()).
				Debug("QQ official outgoing message indexed")
			b.mu.Unlock()
			return reply.ID, nil
		}
		var e *apiError
		if request.MessageID == "" || !errors.As(err, &e) {
			return "", err
		}
		if e.code == 40054005 {
			continue
		}
		switch e.code {
		case 304103, 40034005, 40034024, 40034128:
			b.mu.Lock()
			if record, ok := b.records.Get(messageKey{group, request.MessageID}); ok {
				record.exhausted = true
			}
			b.mu.Unlock()
			preferred = ""
		default:
			return "", err
		}
	}
	return "", errors.New("QQ passive reply rejected after bounded retries")
}
