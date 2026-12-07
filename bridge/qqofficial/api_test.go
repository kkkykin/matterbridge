package qqofficial

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
)

func TestTokenRefreshAndBusinessErrors(t *testing.T) {
	var tokens, sends atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			tokens.Add(1)
			json.NewEncoder(w).Encode(map[string]any{"access_token": "token", "expires_in": "7200"})
			return
		}
		if r.Header.Get("Authorization") != "QQBot token" {
			t.Error("missing API authorization")
		}
		if sends.Add(1) == 1 {
			w.WriteHeader(401)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"err_code": 40034105, "trace_id": "trace"})
	}))
	defer server.Close()
	api := &apiClient{base: server.URL, tokenURL: server.URL + "/token", http: server.Client()}
	err := api.request(context.Background(), "POST", "/send", map[string]string{"content": "hello"}, nil)
	var result *apiError
	if !errors.As(err, &result) || result.code != 40034105 || result.trace != "trace" || tokens.Load() != 2 || sends.Load() != 2 {
		t.Fatalf("refresh/business error handling: error=%v tokens=%d sends=%d", err, tokens.Load(), sends.Load())
	}
}

func TestConcurrentTokenAcquisitionAndCredentialFailure(t *testing.T) {
	for _, invalid := range []bool{false, true} {
		t.Run(map[bool]string{false: "valid", true: "invalid"}[invalid], func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if invalid {
					json.NewEncoder(w).Encode(map[string]int{"code": 100016})
				} else {
					json.NewEncoder(w).Encode(map[string]any{"access_token": "token", "expires_in": 7200})
				}
			}))
			defer server.Close()
			api := &apiClient{tokenURL: server.URL, http: server.Client()}
			var workers sync.WaitGroup
			for range 20 {
				workers.Go(func() {
					_, err := api.accessToken(context.Background())
					if invalid != credentialError(err) {
						t.Errorf("unexpected credential result: %v", err)
					}
				})
			}
			workers.Wait()
			if calls.Load() != 1 {
				t.Fatalf("token endpoint called %d times", calls.Load())
			}
		})
	}
}

func TestSendWithLostReceiptIsNotRetried(t *testing.T) {
	var sends atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			json.NewEncoder(w).Encode(map[string]any{"access_token": "token", "expires_in": 7200})
			return
		}
		sends.Add(1)
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		conn.Close()
	}))
	defer server.Close()
	api := &apiClient{base: server.URL, tokenURL: server.URL + "/token", http: server.Client()}
	if err := api.request(context.Background(), "POST", "/send", map[string]string{"content": "hello"}, nil); err == nil {
		t.Fatal("lost receipt reported as success")
	}
	if sends.Load() != 1 {
		t.Fatalf("non-idempotent send retried %d times", sends.Load())
	}
}
