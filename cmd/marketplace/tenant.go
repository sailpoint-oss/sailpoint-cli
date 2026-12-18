// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/sailpoint-oss/sailpoint-cli/internal/config"
	"gopkg.in/square/go-jose.v2/jwt"
)

// publisherTenantIDForTest overrides tenant resolution in tests.
var publisherTenantIDForTest string

// authToken returns the access token of the active environment. Tests replace it so that
// exported SAIL_* credentials or a cached login cannot reach a real tenant.
var authToken = config.GetAuthToken

var uuidRE = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func resolvePublisherTenantID(existing string) (string, error) {
	if id := strings.TrimSpace(publisherTenantIDForTest); id != "" {
		return id, nil
	}
	if id := strings.TrimSpace(existing); id != "" {
		return id, nil
	}
	return publisherTenantIDFromAuth()
}

func publisherTenantIDFromAuth() (string, error) {
	token, err := authToken()
	if err != nil || strings.TrimSpace(token) == "" {
		return "", fmt.Errorf("publisher tenant id is required to write sourceSrn in %s; log in with '%s env' and try again", manifestLockJsonName, cliName)
	}
	id, err := tenantIDFromJWT(token)
	if err != nil {
		return "", err
	}
	return id, nil
}

func tenantIDFromJWT(token string) (string, error) {
	parsed, err := jwt.ParseSigned(token)
	if err != nil {
		return "", fmt.Errorf("parse access token for publisher tenant id: %w", err)
	}
	claims := map[string]any{}
	if err := parsed.UnsafeClaimsWithoutVerification(&claims); err != nil {
		return "", fmt.Errorf("read access token claims for publisher tenant id: %w", err)
	}
	for _, key := range []string{"tenant_id", "tenantId"} {
		if v, ok := claims[key].(string); ok {
			id := strings.TrimSpace(v)
			if uuidRE.MatchString(id) {
				return id, nil
			}
		}
	}
	return "", fmt.Errorf("access token has no tenant_id UUID, so %s cannot write sourceSrn; log in with '%s env' and try again", manifestLockJsonName, cliName)
}
