// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPutInstallationAnswersFileSendsBodyUnchanged(t *testing.T) {
	raw := []byte("{\n  \"answers\": [{\"id\":\"q1\",\"version\":0,\"inputType\":\"STRING\",\"valueKind\":\"LITERAL\",\"value\":\"prod\"}]\n}\n")
	filename := filepath.Join(t.TempDir(), "answers.json")
	if err := os.WriteFile(filename, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	client := &fakeClient{putFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{"remaining":0}`), nil
	}}

	result, err := putInstallationAnswersFile(t.Context(), client, "inst-1", filename)
	if err != nil {
		t.Fatal(err)
	}
	if result.Remaining != 0 {
		t.Fatalf("remaining = %d", result.Remaining)
	}
	if !bytes.Equal(client.putBody, raw) {
		t.Fatalf("PUT body changed:\n%s\nwant:\n%s", client.putBody, raw)
	}
}

func TestPutInstallationAnswersFileRejectsInvalidJSONLocally(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "answers.json")
	if err := os.WriteFile(filename, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	client := &fakeClient{putFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		t.Fatal("invalid JSON must not be sent")
		return nil, nil
	}}

	_, err := putInstallationAnswersFile(t.Context(), client, "inst-1", filename)
	if err == nil || !strings.Contains(err.Error(), "not valid JSON") {
		t.Fatalf("error = %v", err)
	}
}

func TestRunAnswersFilePrintsRemainingAndWaitCommand(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "answers.json")
	if err := os.WriteFile(filename, []byte(`{"answers":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	client := &fakeClient{putFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{"remaining":1}`), nil
	}}
	var out bytes.Buffer

	if err := runAnswersCommand(t.Context(), client, "inst-1", filename, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Remaining required answers: 1", waitStatusCommand("inst-1")} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output %q does not contain %q", out.String(), want)
		}
	}
}
