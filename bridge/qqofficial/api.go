package qqofficial

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/sirupsen/logrus"
)

const apiEndpoint = "https://api.bot.qq.com"

type apiError struct {
	status, code int
	trace        string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("QQ API failed (HTTP %d, code %d, trace %s)", e.status, e.code, e.trace)
}

func credentialError(err error) bool {
	var e *apiError
	return errors.As(err, &e) && (e.code == 10004 || e.code == 100007 || e.code == 100016)
}

type apiClient struct {
	base, tokenURL, appID, secret string
	http                          *http.Client
	mu                            sync.Mutex
	token                         string
	refreshAt                     time.Time
	fatal                         error
}

// Token acquisition is serialized, including refreshes requested by concurrent sends.
func (a *apiClient) accessToken(ctx context.Context) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.fatal != nil {
		return "", a.fatal
	}
	if a.token != "" && time.Now().Before(a.refreshAt) {
		return a.token, nil
	}
	data, _ := json.Marshal(map[string]string{"appId": a.appID, "clientSecret": a.secret})
	requestCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(requestCtx, http.MethodPost, a.tokenURL, bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := a.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("QQ token request failed: %w", err)
	}
	defer res.Body.Close()
	var reply struct {
		Token   string      `json:"access_token"`
		Expires json.Number `json:"expires_in"`
		Code    int         `json:"code"`
	}
	if err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&reply); err != nil {
		return "", errors.New("QQ token endpoint returned an invalid response")
	}
	seconds, err := reply.Expires.Int64()
	if res.StatusCode != http.StatusOK || reply.Code != 0 || reply.Token == "" || err != nil || seconds <= 0 {
		err = &apiError{status: res.StatusCode, code: reply.Code, trace: res.Header.Get("X-Tps-trace-ID")}
		if credentialError(err) {
			a.fatal = err
		}
		return "", err
	}
	a.token = reply.Token
	// Within the final 60 seconds QQ issues a new token; earlier requests return the old one.
	a.refreshAt = time.Now().Add(time.Duration(max(seconds-50, 1)) * time.Second)
	return a.token, nil
}

func (a *apiClient) invalidate(token string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if token == "" || a.token == token {
		a.token = ""
	}
}

func (a *apiClient) refresh(ctx context.Context, log *logrus.Entry) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := a.accessToken(ctx); err != nil && ctx.Err() == nil {
				log.WithError(err).Warn("QQ access token refresh failed")
				if credentialError(err) {
					return
				}
			}
		}
	}
}

// Only an explicit 401 is retried. A missing receipt never proves that a send failed.
func (a *apiClient) request(ctx context.Context, method, path string, body, out any) error {
	var data []byte
	var err error
	if body != nil {
		data, err = json.Marshal(body)
		if err != nil {
			return err
		}
	}
	for attempt := 0; attempt < 2; attempt++ {
		token, err := a.accessToken(ctx)
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, method, a.base+path, bytes.NewReader(data))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "QQBot "+token)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := a.http.Do(req)
		if err != nil {
			return fmt.Errorf("QQ %s request failed: %w", method, err)
		}
		raw, readErr := io.ReadAll(io.LimitReader(res.Body, (4<<20)+1))
		res.Body.Close()
		if res.StatusCode == http.StatusUnauthorized && attempt == 0 {
			a.invalidate(token)
			continue
		}
		if readErr != nil {
			return readErr
		}
		if len(raw) > 4<<20 {
			return errors.New("QQ API response exceeds 4 MiB")
		}
		var result struct {
			Code    int    `json:"code"`
			ErrCode int    `json:"err_code"`
			Trace   string `json:"trace_id"`
		}
		if len(raw) != 0 && json.Unmarshal(raw, &result) != nil {
			return errors.New("QQ API returned an invalid JSON response")
		}
		if result.ErrCode != 0 {
			result.Code = result.ErrCode
		}
		if res.StatusCode < 200 || res.StatusCode >= 300 || result.Code != 0 {
			trace := res.Header.Get("X-Tps-trace-ID")
			if trace == "" {
				trace = result.Trace
			}
			return &apiError{status: res.StatusCode, code: result.Code, trace: trace}
		}
		if out != nil && len(raw) != 0 {
			if err := json.Unmarshal(raw, out); err != nil {
				return fmt.Errorf("invalid QQ API result: %w", err)
			}
		}
		return nil
	}
	return errors.New("QQ authentication failed after token refresh")
}

func groupPath(group string) string { return "/v2/groups/" + group }

func isRef(ref string) bool {
	return strings.HasPrefix(ref, "REFIDX_") && len(ref) < 512 && !strings.ContainsAny(ref, "\r\n\x00")
}
