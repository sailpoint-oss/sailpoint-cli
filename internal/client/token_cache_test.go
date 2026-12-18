// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package client

import (
	"context"
	"encoding/base64"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeJWT returns an unsigned token whose payload has the given exp. exp 0 leaves it out.
func fakeJWT(exp int64) string {
	payload := `{"user_name":"u"}`
	if exp != 0 {
		payload = fmt.Sprintf(`{"user_name":"u","exp":%d}`, exp)
	}
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"alg":"none"}`)) + "." + enc([]byte(payload)) + ".sig"
}

func TestTokenExpiry(t *testing.T) {
	if got, ok := tokenExpiry(fakeJWT(1_900_000_000)); !ok || got.Unix() != 1_900_000_000 {
		t.Fatalf("tokenExpiry = %v, %v", got, ok)
	}
	for _, bad := range []string{"", "not-a-jwt", "a.b.c", fakeJWT(0)} {
		if _, ok := tokenExpiry(bad); ok {
			t.Errorf("tokenExpiry(%q) reported an expiry", bad)
		}
	}
}

func TestEnsureAccessTokenReusesUntilShortlyBeforeExpiry(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	var fetches int
	c := &SpClient{
		now: func() time.Time { return now },
		fetchToken: func() (string, error) {
			fetches++
			return fakeJWT(now.Add(10 * time.Minute).Unix()), nil
		},
	}
	for i := 0; i < 20; i++ {
		if _, err := c.ensureAccessToken(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if fetches != 1 {
		t.Fatalf("fetches = %d, want 1", fetches)
	}

	now = now.Add(10*time.Minute - tokenRefreshMargin - time.Second)
	_, _ = c.ensureAccessToken(context.Background())
	if fetches != 1 {
		t.Fatalf("fetched again %v before the refresh margin", tokenRefreshMargin)
	}
	now = now.Add(2 * time.Second)
	_, _ = c.ensureAccessToken(context.Background())
	if fetches != 2 {
		t.Fatalf("fetches = %d, want 2 inside the refresh margin", fetches)
	}
}

func TestEnsureAccessTokenWithoutExpiryUsesFallback(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	var fetches int
	c := &SpClient{
		now:        func() time.Time { return now },
		fetchToken: func() (string, error) { fetches++; return "opaque-token", nil },
	}
	_, _ = c.ensureAccessToken(context.Background())
	now = now.Add(tokenCacheFallback - time.Second)
	_, _ = c.ensureAccessToken(context.Background())
	if fetches != 1 {
		t.Fatalf("fetches = %d before the fallback ends, want 1", fetches)
	}
	now = now.Add(2 * time.Second)
	_, _ = c.ensureAccessToken(context.Background())
	if fetches != 2 {
		t.Fatalf("fetches = %d after the fallback ends, want 2", fetches)
	}
}

func TestEnsureAccessTokenErrorIsNotCached(t *testing.T) {
	calls := 0
	c := &SpClient{fetchToken: func() (string, error) {
		calls++
		if calls == 1 {
			return "", fmt.Errorf("keyring locked")
		}
		return fakeJWT(time.Now().Add(time.Hour).Unix()), nil
	}}
	if _, err := c.ensureAccessToken(context.Background()); err == nil {
		t.Fatal("want the first error")
	}
	if _, err := c.ensureAccessToken(context.Background()); err != nil {
		t.Fatalf("second call: %v", err)
	}
}

func TestEnsureAccessTokenConcurrentCallersFetchOnce(t *testing.T) {
	var fetches atomic.Int32
	c := &SpClient{fetchToken: func() (string, error) {
		fetches.Add(1)
		time.Sleep(20 * time.Millisecond) // a slow keyring read
		return fakeJWT(time.Now().Add(time.Hour).Unix()), nil
	}}
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.ensureAccessToken(context.Background()); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if n := fetches.Load(); n != 1 {
		t.Fatalf("fetches = %d, want 1", n)
	}
}
