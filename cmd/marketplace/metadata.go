// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"fmt"
)

const sailBaseURLEnvVar = "SAIL_BASE_URL"

type Metadata struct {
	PackageID     string        `json:"packageId,omitempty"`
	Publisher     string        `json:"publisher"`
	Version       string        `json:"version"`
	Description   string        `json:"description"`
	Compatibility Compatibility `json:"compatibility"`
	Integrity     Integrity     `json:"integrity"`
	Visibility    Visibility    `json:"visibility"`
}

type Compatibility struct {
	SupportedObjectTypes []string `json:"supportedObjectTypes"`
}

type Integrity struct {
	Algorithm string `json:"algorithm"`
	Digest    string `json:"digest"`
	SignedBy  string `json:"signedBy"`
}

type Visibility struct {
	Hidden bool `json:"hidden"`
}

type packageTemplateData struct {
	PackageName string
	Publisher   string
	Version     string
}

// packageInit holds the inputs needed to scaffold a marketplace package.
type packageInit struct {
	// Dir is the directory that receives the scaffold files.
	Dir string
	// Name is written into metadata.json and the README/CHANGELOG templates.
	Name       string
	Version    string
	Publisher  string
	CLIVersion string
}

func newDefaultMetadata(p packageInit) Metadata {
	return Metadata{
		Publisher:   p.Publisher,
		Version:     p.Version,
		Description: p.Name,
		Compatibility: Compatibility{
			// Empty until the add command appends the object types it writes into assets/.
			SupportedObjectTypes: []string{},
		},
		Integrity: Integrity{
			Algorithm: "SHA-256",
			Digest:    placeholderDigest,
			SignedBy:  fmt.Sprintf("sp-cli/%s", p.CLIVersion),
		},
		Visibility: Visibility{
			Hidden: true,
		},
	}
}
