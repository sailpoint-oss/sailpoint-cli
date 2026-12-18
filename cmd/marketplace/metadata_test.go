// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestNewDefaultMetadata(t *testing.T) {
	meta := newDefaultMetadata(packageInit{
		Name:       "employee-lifecycle-1.2.0",
		Version:    "1.2.0",
		Publisher:  "acmetest",
		CLIVersion: "2.2.12",
	})

	if meta.Publisher != "acmetest" {
		t.Errorf("expected publisher acmetest, got %q", meta.Publisher)
	}
	if meta.Version != "1.2.0" {
		t.Errorf("expected version 1.2.0, got %q", meta.Version)
	}
	if meta.Description != "employee-lifecycle-1.2.0" {
		t.Errorf("expected description to default to the package name, got %q", meta.Description)
	}
	if meta.Integrity.Digest != placeholderDigest {
		t.Errorf("expected digest %q, got %q", placeholderDigest, meta.Integrity.Digest)
	}
	if meta.Integrity.SignedBy != "sp-cli/2.2.12" {
		t.Errorf("expected signedBy sp-cli/2.2.12, got %q", meta.Integrity.SignedBy)
	}
	if len(meta.Compatibility.SupportedObjectTypes) != 0 {
		t.Errorf("expected no supported object types until add records one, got %v", meta.Compatibility.SupportedObjectTypes)
	}
	if !meta.Visibility.Hidden {
		t.Error("expected visibility.hidden to default to true")
	}
}

// A metadata.json written before the name moved to the catalogue still loads, and the
// name is dropped the next time the file is saved.
func TestLegacyMetadataNameDroppedOnSave(t *testing.T) {
	dir := t.TempDir()
	legacy := `{"packageId":"pkg-1","name":"old-name","publisher":"acme","version":"1.0.0","description":"d"}`
	if err := os.WriteFile(filepath.Join(dir, metadataJsonName), []byte(legacy), 0o644); err != nil {
		t.Fatalf("write metadata.json: %v", err)
	}

	meta, err := loadMetadata(dir)
	if err != nil {
		t.Fatalf("loadMetadata: %v", err)
	}
	if meta.PackageID != "pkg-1" || meta.Version != "1.0.0" {
		t.Fatalf("unexpected metadata: %+v", meta)
	}
	if err := saveMetadata(dir, meta); err != nil {
		t.Fatalf("saveMetadata: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(dir, metadataJsonName))
	if err != nil {
		t.Fatalf("read metadata.json: %v", err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("parse metadata.json: %v", err)
	}
	if _, found := raw["name"]; found {
		t.Errorf("expected saved metadata.json to have no name, got %s", data)
	}
}

func TestPublisherFromBaseURL(t *testing.T) {
	tests := []struct {
		name    string
		baseURL string
		want    string
		wantErr bool
	}{
		{
			name:    "https tenant url",
			baseURL: "https://acmetest.api.cloud.sailpoint.com",
			want:    "acmetest",
		},
		{
			name:    "http tenant url",
			baseURL: "http://acmetest.api.cloud.sailpoint.com",
			want:    "acmetest",
		},
		{
			name:    "url with trailing path",
			baseURL: "https://acmetest.api.cloud.sailpoint.com/v1",
			want:    "acmetest",
		},
		{
			name:    "empty url",
			baseURL: "",
			wantErr: true,
		},
		{
			name:    "invalid url",
			baseURL: "https://",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := publisherFromBaseURL(tc.baseURL)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Errorf("expected publisher %q, got %q", tc.want, got)
			}
		})
	}
}
