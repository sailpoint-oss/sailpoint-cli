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

//go:embed submit.md
var submitHelp string

const submitEndpoint = "/marketplace/v1/packages/%s/submit"

type submitRequest struct {
	Integrity Integrity `json:"integrity"`
	Hidden    bool      `json:"hidden"`
}

// submitVersionDetails mirrors the versionDetails block of the submit response.
type submitVersionDetails struct {
	ID              string `json:"id"`
	PackageID       string `json:"packageId"`
	Version         string `json:"version"`
	Status          string `json:"status"`
	IntegrityDigest string `json:"integrityDigest"`
	ArtifactS3Key   string `json:"artifactS3Key"`
}

// uploadURL is the presigned S3 target the artifact must be PUT to after submit.
type uploadURL struct {
	URL              string `json:"url"`
	Method           string `json:"method"`
	ExpiresInSeconds int    `json:"expiresInSeconds"`
}

// UnmarshalJSON accepts either the object form ({"url":...,"method":...}) or a bare URL
// string, which some backend versions return for uploadUrl.
func (u *uploadURL) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) > 0 && trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		u.URL = s
		return nil
	}

	type alias uploadURL
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*u = uploadURL(a)
	return nil
}

type submitResponse struct {
	ID             string                `json:"id"`
	Name           string                `json:"name"`
	LatestVersion  string                `json:"latestVersion"`
	VersionDetails *submitVersionDetails `json:"versionDetails"`
	UploadURL      *uploadURL            `json:"uploadUrl"`
}

// version returns the submitted version, preferring the versionDetails block and
// falling back to the package's latestVersion.
func (r submitResponse) version() string {
	if r.VersionDetails != nil && r.VersionDetails.Version != "" {
		return r.VersionDetails.Version
	}
	return r.LatestVersion
}

// status returns the version status (e.g. UPLOADING) if present.
func (r submitResponse) status() string {
	if r.VersionDetails != nil {
		return r.VersionDetails.Status
	}
	return ""
}

func newPublishCommand() *cobra.Command {
	help := util.ParseHelp(submitHelp)
	public := false

	cmd := &cobra.Command{
		Use:     namePublish + " [package-dir]",
		Short:   "Publish a package for SailPoint review",
		Long:    help.Long,
		Example: help.Example,
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			packageDir := "."
			if len(args) > 0 {
				packageDir = args[0]
			}

			if public {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Warning: public functionality still under active development and won't work as intended")
			}

			if err := config.InitConfig(); err != nil {
				return err
			}
			cfg, err := config.GetConfig()
			if err != nil {
				return err
			}

			spClient := client.NewSpClient(cfg)
			if _, err := runPublishReview(cmd.Context(), spClient, packageDir, !public, cmd.OutOrStdout()); err != nil {
				return err
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&public, "public", false, "Set metadata.visibility.hidden to false before review. Public functionality is still under active development and will not work as intended")

	return cmd
}

func newSubmitCommand() *cobra.Command {
	cmd := newPublishCommand()
	cmd.Use = nameSubmit + " [package-dir]"
	cmd.Hidden = true
	cmd.Deprecated = "use '" + cmdPublish + "' instead"
	return cmd
}

var (
	errMissingPackageID = fmt.Errorf("%s has no packageId yet. Run '%s' first.", metadataJsonName, cmdPush)
	errUnbuiltDigest    = fmt.Errorf("package integrity digest is not set. Run '%s' first.", cmdBuild)
)

func runPublishReview(ctx context.Context, c client.Client, packageDir string, hidden bool, out io.Writer) (submitResponse, error) {
	packageDir = filepath.Clean(packageDir)
	debugStage(namePublish, "publishing package", "dir", packageDir)
	if err := validateInitializedPackage(packageDir); err != nil {
		return submitResponse{}, err
	}
	meta, err := loadMetadata(packageDir)
	if err != nil {
		return submitResponse{}, err
	}
	if strings.TrimSpace(meta.PackageID) == "" {
		return submitResponse{}, errMissingPackageID
	}
	if _, err := runPushWithHidden(ctx, c, packageDir, "", hidden, out); err != nil {
		return submitResponse{}, err
	}
	return runSubmit(ctx, c, packageDir, out)
}

// runSubmit accepts the package version for review and uploads only when the backend reports
// that the current digest was not already uploaded by push.
func runSubmit(ctx context.Context, c client.Client, packageDir string, out io.Writer) (submitResponse, error) {
	packageDir = filepath.Clean(packageDir)
	if err := validateInitializedPackage(packageDir); err != nil {
		return submitResponse{}, err
	}

	meta, err := loadMetadata(packageDir)
	if err != nil {
		return submitResponse{}, err
	}

	packageID := strings.TrimSpace(meta.PackageID)
	if packageID == "" {
		return submitResponse{}, errMissingPackageID
	}
	debugStage(namePublish, "submitting package for review", "packageId", packageID)

	if err := verifyArtifactDigest(packageDir, meta); err != nil {
		return submitResponse{}, err
	}

	req, err := buildSubmitRequest(meta)
	if err != nil {
		return submitResponse{}, err
	}

	resp, err := submitPackage(ctx, c, packageID, req)
	if err != nil {
		return submitResponse{}, err
	}

	_, _ = fmt.Fprintf(out, "Published package %s for review (version %s, status %s)\n",
		resp.ID, resp.version(), resp.status())

	// A nil URL means push already uploaded this exact digest.
	if err := uploadPackageArtifact(ctx, packageDir, meta, resp, out, cmdPublish); err != nil {
		return submitResponse{}, err
	}

	return resp, nil
}

// verifyArtifactDigest requires a built zip whose SHA-256 matches metadata.integrity.digest.
func verifyArtifactDigest(packageDir string, meta Metadata) error {
	digest := strings.TrimSpace(meta.Integrity.Digest)
	if digest == "" || digest == placeholderDigest {
		return errUnbuiltDigest
	}

	artifactPath := filepath.Join(packageDir, artifactFileName)
	if !fileExists(artifactPath) {
		return fmt.Errorf("package artifact %s is missing. Run '%s' first.", artifactFileName, cmdBuild)
	}

	got, err := sha256File(artifactPath)
	if err != nil {
		return fmt.Errorf("hash %s: %w", artifactFileName, err)
	}
	if got != digest {
		return fmt.Errorf("package artifact SHA-256 does not match %s integrity.digest; run '%s' before submitting", metadataJsonName, cmdBuild)
	}
	return nil
}

func buildSubmitRequest(meta Metadata) (submitRequest, error) {
	digest := strings.TrimSpace(meta.Integrity.Digest)
	if digest == "" || digest == placeholderDigest {
		return submitRequest{}, errUnbuiltDigest
	}

	signedBy := strings.TrimSpace(meta.Integrity.SignedBy)
	if signedBy == "" {
		return submitRequest{}, fmt.Errorf("package integrity signedBy is not set in %s", metadataJsonName)
	}

	algorithm := strings.TrimSpace(meta.Integrity.Algorithm)
	if algorithm == "" {
		algorithm = "SHA-256"
	}

	return submitRequest{
		Integrity: Integrity{
			Algorithm: algorithm,
			Digest:    digest,
			SignedBy:  signedBy,
		},
		Hidden: meta.Visibility.Hidden,
	}, nil
}

func submitPackage(ctx context.Context, c client.Client, packageID string, req submitRequest) (submitResponse, error) {
	reqBody, err := json.Marshal(req)
	if err != nil {
		return submitResponse{}, fmt.Errorf("encoding submit request: %w", err)
	}

	headers := map[string]string{
		"Accept":                   "application/json",
		"X-SailPoint-Experimental": "true",
	}
	resp, err := c.Post(ctx, fmt.Sprintf(submitEndpoint, packageID), "application/json", bytes.NewReader(reqBody), headers)
	if err != nil {
		return submitResponse{}, unreachableErrorf("submit the package", cmdPublish, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return submitResponse{}, fmt.Errorf("reading submit response: %w", err)
	}

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return submitResponse{}, apiErrorf(opSubmit, resp, body)
	}

	var out submitResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return submitResponse{}, fmt.Errorf("parsing submit response: %w", err)
	}
	return out, nil
}
