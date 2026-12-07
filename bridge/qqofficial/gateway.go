package qqofficial

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/sirupsen/logrus"
)

type eventGateway struct {
	api      *apiClient
	url      string
	log      *logrus.Entry
	dispatch func(payload) bool
	backoff  []time.Duration
	mu       sync.Mutex
	ready    bool
	fatal    error
	changed  chan struct{}
	// Session state belongs only to run/serve, and survives a dropped connection.
	session string
	seq     *int64
}

func newGateway(api *apiClient, address string, log *logrus.Entry, dispatch func(payload) bool) *eventGateway {
	return &eventGateway{api: api, url: address, log: log, dispatch: dispatch, changed: make(chan struct{}),
		backoff: []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second, 30 * time.Second, time.Minute}}
}

func (g *eventGateway) state(ready bool, fatal error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ready, g.fatal = ready, fatal
	close(g.changed)
	g.changed = make(chan struct{})
}

func (g *eventGateway) waitReady(ctx context.Context) error {
	for {
		g.mu.Lock()
		ready, fatal, changed := g.ready, g.fatal, g.changed
		g.mu.Unlock()
		if fatal != nil {
			return fatal
		}
		if ready {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-changed:
		}
	}
}

func (g *eventGateway) run(ctx context.Context) {
	defer func() {
		if ctx.Err() != nil {
			g.state(false, ctx.Err())
		}
	}()
	attempt := 0
	for ctx.Err() == nil {
		started := time.Now()
		err := g.connect(ctx)
		if ctx.Err() != nil {
			return
		}
		if credentialError(err) || fatalClose(err) {
			g.state(false, err)
			g.log.WithError(err).Error("QQ gateway stopped; check credentials and application permissions")
			return
		}
		g.state(false, nil)
		var closed *websocket.CloseError
		if errors.As(err, &closed) {
			if closed.Code == 4006 || closed.Code == 4007 || (closed.Code >= 4900 && closed.Code <= 4913) {
				g.session, g.seq = "", nil
			}
			if closed.Code == 4004 {
				g.api.invalidate("")
			}
		}
		if time.Since(started) > 30*time.Second {
			attempt = 0
		}
		delay := g.backoff[min(attempt, len(g.backoff)-1)]
		if closed != nil && closed.Code == 4008 {
			delay = max(delay, 10*time.Second)
		}
		attempt++
		g.log.WithField("retry_in", delay).Warn("QQ gateway disconnected; reconnecting")
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func fatalClose(err error) bool {
	var closed *websocket.CloseError
	if !errors.As(err, &closed) {
		return false
	}
	switch closed.Code {
	case 4001, 4002, 4010, 4011, 4012, 4013, 4014, 4914, 4915:
		return true
	}
	return false
}

func (g *eventGateway) connect(ctx context.Context) error {
	address := g.url
	if address == "" {
		var reply struct {
			URL string `json:"url"`
		}
		lookup, cancel := context.WithTimeout(ctx, 15*time.Second)
		err := g.api.request(lookup, "GET", "/gateway", nil, &reply)
		cancel()
		if err != nil {
			return err
		}
		address = reply.URL
		if target, err := url.Parse(address); err == nil && strings.HasSuffix(target.Hostname(), ".qq.com") {
			base, _ := url.Parse(g.api.base)
			target.Host = base.Host
			address = target.String()
		}
	}
	if _, err := validURL(address, "ws", "wss"); err != nil {
		return errors.New("QQ gateway returned an invalid WebSocket URL")
	}
	dialer := *websocket.DefaultDialer
	dialer.HandshakeTimeout = 10 * time.Second
	if transport, ok := g.api.http.Transport.(*http.Transport); ok {
		dialer.Proxy = transport.Proxy
		dialer.NetDialContext = transport.DialContext
		dialer.TLSClientConfig = transport.TLSClientConfig
	}
	conn, response, err := dialer.DialContext(ctx, address, nil)
	if response != nil && response.Body != nil {
		response.Body.Close()
	}
	if err != nil {
		return err
	}
	return g.serve(ctx, conn)
}

func (g *eventGateway) serve(ctx context.Context, conn *websocket.Conn) error {
	ctx, cancel := context.WithCancel(ctx)
	conn.SetReadLimit(4 << 20)
	type packet struct {
		data []byte
		err  error
	}
	packets, done := make(chan packet, 1), make(chan struct{})
	go func() {
		defer close(done)
		for {
			_, data, err := conn.ReadMessage()
			select {
			case packets <- packet{data, err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	defer func() { cancel(); conn.Close(); <-done }()
	write := func(value any) error {
		if err := conn.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
			return err
		}
		return conn.WriteJSON(value)
	}
	helloTimeout := time.NewTimer(15 * time.Second)
	defer helloTimeout.Stop()
	var ticks <-chan time.Time
	var ticker *time.Ticker
	defer func() {
		if ticker != nil {
			ticker.Stop()
		}
	}()
	acked := true
	heartbeat := func() error {
		acked = false
		return write(map[string]any{"op": 1, "d": g.seq})
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-helloTimeout.C:
			return errors.New("QQ gateway did not send Hello")
		case <-ticks:
			if !acked {
				return errors.New("QQ gateway heartbeat acknowledgement timed out")
			}
			if err := heartbeat(); err != nil {
				return err
			}
		case packet := <-packets:
			if packet.err != nil {
				return packet.err
			}
			var event payload
			if json.Unmarshal(packet.data, &event) != nil {
				return errors.New("invalid QQ gateway payload")
			}
			switch event.Op {
			case 10:
				var hello struct {
					Interval int `json:"heartbeat_interval"`
				}
				if ticker != nil || json.Unmarshal(event.D, &hello) != nil || hello.Interval <= 0 || hello.Interval > 300000 {
					return errors.New("invalid QQ gateway heartbeat interval")
				}
				helloTimeout.Stop()
				token, err := g.api.accessToken(ctx)
				if err != nil {
					return err
				}
				d := map[string]any{"token": "QQBot " + token}
				op := 2
				if g.session != "" {
					op = 6
					d["session_id"], d["seq"] = g.session, g.seq
				} else {
					d["intents"], d["shard"] = 1<<25, []int{0, 1}
				}
				if err := write(map[string]any{"op": op, "d": d}); err != nil {
					return err
				}
				ticker = time.NewTicker(time.Duration(hello.Interval) * time.Millisecond)
				ticks = ticker.C
			case 11:
				acked = true
			case 1:
				if err := heartbeat(); err != nil {
					return err
				}
			case 7:
				return errors.New("QQ gateway requested reconnect")
			case 9:
				g.session, g.seq = "", nil
				return errors.New("QQ gateway session invalidated")
			case 0:
				if event.T == "READY" {
					var ready struct {
						Session string `json:"session_id"`
					}
					if json.Unmarshal(event.D, &ready) != nil || ready.Session == "" {
						return errors.New("QQ gateway returned invalid READY")
					}
					g.session = ready.Session
				}
				// Hand off in order before advancing Resume's sequence. A full queue reconnects
				// from the last accepted event instead of silently discarding messages.
				if !g.dispatch(event) {
					return errors.New("QQ event queue full")
				}
				if event.S != nil {
					g.seq = event.S
				}
				if event.T == "READY" || event.T == "RESUMED" {
					g.state(true, nil)
					g.log.Info("QQ official gateway online")
				}
			default:
				return fmt.Errorf("unsupported QQ gateway opcode %d", event.Op)
			}
		}
	}
}
