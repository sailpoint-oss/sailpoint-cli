// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"fmt"
	"strings"
)

const marketplaceProduct = "marketplace"

// srnSingularType is the sourceSrn type segment. Folders stay plural; the lock uses singular names.
var srnSingularType = map[string]string{
	"TRANSFORM":          "transform",
	"WORKFLOW":           "workflow",
	"FORM_DEFINITION":    "form",
	"RULE":               "rule",
	"POLICY":             "policy",
	"WIDGET":             "widget",
	"UI_PLUGIN":          "ui-plugin",
	"EXTENSION_FUNCTION": "extension-function",
	"SOURCE":             "source",
}

func singularSRNType(marketplaceType string) (string, error) {
	segment, ok := srnSingularType[strings.TrimSpace(marketplaceType)]
	if !ok {
		fallback := strings.ToLower(strings.ReplaceAll(marketplaceType, "_", "-"))
		if fallback == "" {
			return "", fmt.Errorf("marketplace type is empty, so a sourceSrn cannot be built")
		}
		return fallback, nil
	}
	return segment, nil
}

func buildSourceSRN(tenantID, marketplaceType, identifier string) (string, error) {
	tenantID = strings.TrimSpace(tenantID)
	identifier = strings.TrimSpace(identifier)
	if tenantID == "" {
		return "", fmt.Errorf("publisher tenant id is empty")
	}
	if strings.Contains(identifier, ":") || identifier == "" {
		return "", fmt.Errorf("sourceSrn identifier %q must be non-empty and contain no colon", identifier)
	}
	segment, err := singularSRNType(marketplaceType)
	if err != nil {
		return "", err
	}
	return strings.Join([]string{"srn", tenantID, marketplaceProduct, segment, identifier}, ":"), nil
}

func parseSourceSRN(srn string) (tenantID, product, singularType, identifier string, err error) {
	parts := strings.Split(srn, ":")
	if len(parts) != 5 || parts[0] != "srn" {
		return "", "", "", "", fmt.Errorf("sourceSrn %q must have five colon-separated parts (srn:{tenantId}:marketplace:{type}:{identifier})", srn)
	}
	if parts[2] != marketplaceProduct {
		return "", "", "", "", fmt.Errorf("sourceSrn %q product must be %s", srn, marketplaceProduct)
	}
	if parts[1] == "" || parts[3] == "" || parts[4] == "" {
		return "", "", "", "", fmt.Errorf("sourceSrn %q is missing a tenant, type, or identifier", srn)
	}
	return parts[1], parts[2], parts[3], parts[4], nil
}

func identifierFromSourceSRN(srn string) string {
	_, _, _, id, err := parseSourceSRN(srn)
	if err != nil {
		return ""
	}
	return id
}

// srnIDKind is which field is written as the last sourceSrn segment. UI plugins always use alias.
type srnIDKind string

const (
	srnIDByObjectID   srnIDKind = "id"
	srnIDByObjectName srnIDKind = "name"
)

// srnIDKindCurrent is id. Tests cover both kinds.
const srnIDKindCurrent = srnIDByObjectID

func assetIdentifier(a ManifestAsset) string {
	id, _ := sourceSrnIdentifierFor(a, srnIDKindCurrent)
	return id
}

func sourceSrnIdentifier(a ManifestAsset) (string, error) {
	return sourceSrnIdentifierFor(a, srnIDKindCurrent)
}

// sourceSrnIdentifierFor returns the last sourceSrn segment: alias for UI plugins, otherwise id or name per kind.
func sourceSrnIdentifierFor(a ManifestAsset, kind srnIDKind) (string, error) {
	if alias := strings.TrimSpace(a.Alias); alias != "" {
		return sanitizeSRNIdentifier(alias)
	}
	switch kind {
	case srnIDByObjectName:
		if name := strings.TrimSpace(a.Name); name != "" {
			return sanitizeSRNIdentifier(name)
		}
	default:
		if id := strings.TrimSpace(a.ID); id != "" {
			return sanitizeSRNIdentifier(id)
		}
	}
	if id := identifierFromSourceSRN(a.SourceSRN); id != "" {
		return sanitizeSRNIdentifier(id)
	}
	if kind != srnIDByObjectName {
		if name := strings.TrimSpace(a.Name); name != "" {
			return sanitizeSRNIdentifier(name)
		}
	}
	if id := strings.TrimSpace(a.ID); id != "" {
		return sanitizeSRNIdentifier(id)
	}
	return "", fmt.Errorf("asset %q has no colon-free identifier for sourceSrn", strings.TrimSpace(a.Name))
}

func sanitizeSRNIdentifier(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" || strings.Contains(value, ":") {
		return "", fmt.Errorf("sourceSrn identifier %q must be non-empty and contain no colon", value)
	}
	return value, nil
}

func validateSourceSRN(srn, tenantID, marketplaceType, identifier string) error {
	gotTenant, _, gotType, gotID, err := parseSourceSRN(srn)
	if err != nil {
		return err
	}
	if tenantID != "" && gotTenant != tenantID {
		return fmt.Errorf("sourceSrn tenant %q does not match publisherTenantId %q", gotTenant, tenantID)
	}
	wantType, err := singularSRNType(marketplaceType)
	if err != nil {
		return err
	}
	if gotType != wantType {
		return fmt.Errorf("sourceSrn type %q does not match marketplace type %s (expected %q)", gotType, marketplaceType, wantType)
	}
	if identifier != "" && gotID != identifier {
		return fmt.Errorf("sourceSrn identifier %q does not match asset %q", gotID, identifier)
	}
	return nil
}
