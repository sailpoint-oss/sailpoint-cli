// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/sailpoint-oss/sailpoint-cli/internal/client"
	"github.com/sailpoint-oss/sailpoint-cli/internal/config"
	"github.com/sailpoint-oss/sailpoint-cli/internal/util"
	"github.com/spf13/cobra"
)

//go:embed publish.md
var publishHelp string

const publishEndpoint = "/marketplace/v1/packages"

type publishRequest struct {
	ID          string     `json:"id,omitempty"`
	Name        string     `json:"name,omitempty"`
	Description string     `json:"description,omitempty"`
	Integrity   *Integrity `json:"integrity,omitempty"`
	Hidden      bool       `json:"hidden"`
}

type versionDetails struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Status  string `json:"status"`
}

type publishResponse struct {
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	LatestVersion  string          `json:"latestVersion"`
	VersionDetails *versionDetails `json:"versionDetails"`
	UploadURL      *uploadURL      `json:"uploadUrl"`
	PublisherRef   *publisherRef   `json:"publisherRef,omitempty"`
}

type publishResult struct {
	response     publishResponse
	artifactPath string
}

func newPushCommand() *cobra.Command {
	help := util.ParseHelp(publishHelp)
	private := true
	name := ""

	cmd := &cobra.Command{
		Use:     namePush + " [package-dir]",
		Short:   "Push private marketplace package changes",
		Long:    help.Long,
		Example: help.Example,
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			packageDir := "."
			if len(args) > 0 {
				packageDir = args[0]
			}

			if err := config.InitConfig(); err != nil {
				return err
			}
			cfg, err := config.GetConfig()
			if err != nil {
				return err
			}

			spClient := client.NewSpClient(cfg)
			if !private {
				return fmt.Errorf("push always keeps the package hidden from other tenants; use '%s --public' to request a public listing", cmdPublish)
			}
			result, err := runPushWithHidden(cmd.Context(), spClient, packageDir, name, true, cmd.OutOrStdout())
			if err != nil {
				return err
			}

			status := ""
			if result.response.VersionDetails != nil {
				status = result.response.VersionDetails.Status
			}

			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Pushed package %s (version %s, status %s)\n",
				result.response.ID, result.response.LatestVersion, status)
			return nil
		},
	}
	cmd.Flags().BoolVar(&private, "private", true, "Keep the pushed package hidden from other tenants")
	cmd.Flags().StringVar(&name, "name", "", "Listing name for the first push (default: the package directory name)")

	return cmd
}

// runPush builds the local package, upserts its listing/DRAFT, and uploads only when the
// backend reports that the content-addressed artifact is absent.
func runPush(ctx context.Context, c client.Client, packageDir string, out io.Writer) (publishResult, error) {
	return runPushWithHidden(ctx, c, packageDir, "", true, out)
}

// runPushWithHidden pushes local contents. createName is sent when packageId is absent. The
// catalogue owns the listing name, so metadata.json does not store it.
func runPushWithHidden(ctx context.Context, c client.Client, packageDir, createName string, hidden bool, out io.Writer) (publishResult, error) {
	packageDir = filepath.Clean(packageDir)
	debugStage(namePush, "pushing package", "dir", packageDir)
	if err := validateInitializedPackage(packageDir); err != nil {
		return publishResult{}, err
	}

	meta, err := loadMetadata(packageDir)
	if err != nil {
		return publishResult{}, err
	}
	meta.Visibility.Hidden = hidden
	firstPush := strings.TrimSpace(meta.PackageID) == ""
	// Saving drops a legacy name from metadata.json, so on first push the save waits until the
	// listing exists. A failed create then leaves the name on disk for the next attempt.
	if !firstPush {
		if err := saveMetadata(packageDir, meta); err != nil {
			return publishResult{}, err
		}
	}
	if err := validatePackageAssetLock(packageDir); err != nil {
		return publishResult{}, err
	}

	// The package id is part of the archive manifest. Create the catalog listing first so
	// the only artifact we negotiate and upload already contains its final attribution.
	if firstPush {
		debugStage(namePush, "creating package listing")
		name, err := packageCreateName(packageDir, createName)
		if err != nil {
			return publishResult{}, err
		}
		createReq, err := buildCreatePackageRequest(meta, name)
		if err != nil {
			return publishResult{}, err
		}
		created, err := publishPackage(ctx, c, createReq)
		if err != nil {
			return publishResult{}, err
		}
		meta.PackageID = created.ID
		if version := assignedVersion(created); version != "" {
			meta.Version = version
		}
		if err := saveMetadata(packageDir, meta); err != nil {
			return publishResult{}, err
		}
	}

	declared, err := buildAndDeclare(ctx, c, packageDir)
	if err != nil {
		return publishResult{}, err
	}

	// The catalogue owns the version, and the archive records that version inside metadata.json
	// and manifest.lock.json. Pushing a package whose newest version is already published
	// opens a DRAFT on the next minor, so the archive is packaged again under the assigned
	// version and declared a second time. Uploading the first archive instead would fail
	// publish validation on the METADATA step, because the version inside the zip is still the
	// one that was published. The second declaration reuses the DRAFT the first one opened, so
	// the version no longer moves.
	if assigned := assignedVersion(declared.response); assigned != "" && assigned != declared.packaged.Version {
		debugStage(namePush, "repackaging under the catalogue version", "from", declared.packaged.Version, "to", assigned)
		bumped := declared.packaged
		bumped.Version = assigned
		if err := saveMetadata(packageDir, bumped); err != nil {
			return publishResult{}, err
		}
		declared, err = buildAndDeclare(ctx, c, packageDir)
		if err != nil {
			return publishResult{}, err
		}
		if confirmed := assignedVersion(declared.response); confirmed != "" && confirmed != declared.packaged.Version {
			return publishResult{}, fmt.Errorf("the catalogue moved this package to version %s after it was packaged as %s, run '%s' again",
				confirmed, declared.packaged.Version, cmdPush)
		}
	}

	resp := declared.response
	artifactPath := declared.path

	meta = declared.packaged
	meta.PackageID = resp.ID
	if version := assignedVersion(resp); version != "" {
		meta.Version = version
	}
	if err := saveMetadata(packageDir, meta); err != nil {
		return publishResult{}, err
	}
	if resp.UploadURL != nil {
		if err := uploadArtifact(ctx, artifactPath, resp.UploadURL, cmdPush); err != nil {
			return publishResult{}, err
		}
		_, _ = fmt.Fprintf(out, "Uploaded artifact %s\n", filepath.Base(artifactPath))
	} else {
		debugStage(namePush, "artifact is already in S3")
		_, _ = fmt.Fprintln(out, "Artifact is already up to date")
	}

	return publishResult{
		response:     *resp,
		artifactPath: artifactPath,
	}, nil
}

// declaredArtifact is one build of the package plus the catalogue response for it. packaged is
// the metadata the archive was written from, so its version is the one inside the zip.
type declaredArtifact struct {
	path     string
	packaged Metadata
	response *publishResponse
}

// buildAndDeclare packages the directory and tells the catalogue the file name and digest of the
// archive. The build always runs, because deterministic archives make the SHA-256 the local
// change detector.
func buildAndDeclare(ctx context.Context, c client.Client, packageDir string) (declaredArtifact, error) {
	debugStage(namePush, "building package", "dir", packageDir)
	built, err := runBuild(packageDir, "")
	if err != nil {
		return declaredArtifact{}, err
	}
	meta, err := loadMetadata(packageDir)
	if err != nil {
		return declaredArtifact{}, err
	}
	req, err := buildPublishRequest(meta)
	if err != nil {
		return declaredArtifact{}, err
	}
	debugStage(namePush, "declaring package artifact", "packageId", meta.PackageID, "version", meta.Version)
	resp, err := publishPackage(ctx, c, req)
	if err != nil {
		return declaredArtifact{}, err
	}
	return declaredArtifact{path: built.artifactPath, packaged: meta, response: resp}, nil
}

// assignedVersion is the version the catalogue recorded for this push. versionDetails is the
// DRAFT recorded for this push, and latestVersion is the fallback for responses that omit it.
func assignedVersion(resp *publishResponse) string {
	if resp == nil {
		return ""
	}
	if resp.VersionDetails != nil {
		if version := strings.TrimSpace(resp.VersionDetails.Version); version != "" {
			return version
		}
	}
	return strings.TrimSpace(resp.LatestVersion)
}

// packageCreateName returns the listing name for the first push. It checks the --name flag,
// metadata from an older CLI, then the directory name.
func packageCreateName(packageDir, flag string) (string, error) {
	if name := strings.TrimSpace(flag); name != "" {
		return name, nil
	}
	if name, err := legacyMetadataName(packageDir); err != nil {
		return "", err
	} else if name != "" {
		return name, nil
	}
	abs, err := filepath.Abs(packageDir)
	if err != nil {
		return "", fmt.Errorf("resolve package directory: %w", err)
	}
	name := strings.TrimSpace(filepath.Base(abs))
	if name == "" || name == "." || name == string(filepath.Separator) {
		return "", fmt.Errorf("could not determine a package name from %q. Pass --name", packageDir)
	}
	return name, nil
}

func buildCreatePackageRequest(meta Metadata, name string) (publishRequest, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return publishRequest{}, fmt.Errorf("a package name is required for first push")
	}
	description := strings.TrimSpace(meta.Description)
	if description == "" {
		return publishRequest{}, fmt.Errorf("metadata description must be set before first push (edit metadata.json)")
	}
	return publishRequest{Name: name, Description: description, Hidden: meta.Visibility.Hidden}, nil
}

// runPublish is retained for compatibility with callers while the public command moves to push.
func runPublish(ctx context.Context, c client.Client, packageDir string, out io.Writer) (publishResult, error) {
	return runPush(ctx, c, packageDir, out)
}

// buildPublishRequest returns the built artifact for an existing listing. The first push creates
// the listing through buildCreatePackageRequest before building.
func buildPublishRequest(meta Metadata) (publishRequest, error) {
	if strings.TrimSpace(meta.PackageID) == "" {
		return publishRequest{}, errMissingPackageID
	}
	artifact, err := buildSubmitRequest(meta)
	if err != nil {
		return publishRequest{}, err
	}
	return publishRequest{
		ID:        meta.PackageID,
		Integrity: &artifact.Integrity,
		Hidden:    meta.Visibility.Hidden,
	}, nil
}

func publishPackage(ctx context.Context, c client.Client, req publishRequest) (*publishResponse, error) {
	reqBody, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}

	headers := map[string]string{
		"Accept":                   "application/json",
		"X-SailPoint-Experimental": "true",
	}
	resp, err := c.Post(ctx, publishEndpoint, "application/json", bytes.NewReader(reqBody), headers)
	if err != nil {
		return nil, unreachableErrorf("push the package", cmdPush, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading push response: %w", err)
	}

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, apiErrorf(opPush, resp, body)
	}

	var out publishResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("parsing push response: %w", err)
	}
	if strings.TrimSpace(out.ID) == "" {
		return nil, fmt.Errorf("push response missing package id")
	}

	return &out, nil
}
