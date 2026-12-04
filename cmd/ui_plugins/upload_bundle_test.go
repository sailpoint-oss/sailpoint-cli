package ui_plugins

import (
	"bytes"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cloudflareBlockBody is a trimmed Cloudflare WAF block page, matching the
// shape captured from the reproducing tenant.
const cloudflareBlockBody = `<!DOCTYPE html>
<html class="no-js" lang="en-US">
<head><title>Attention Required! | Cloudflare</title></head>
<body>
<h1 data-translate="block_headline">Sorry, you have been blocked</h1>
<span class="cf-footer-item sm:block sm:mb-1">Cloudflare Ray ID: <strong class="font-semibold">a634905bcae8aa16</strong></span>
</body>
</html>`

// newOutDir creates a temporary directory populated with the given
// forward-slash-relative files and returns its path.
func newOutDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for rel, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", p, err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}
	return dir
}

func TestCollectUploadFiles(t *testing.T) {
	t.Run("missing directory", func(t *testing.T) {
		_, err := collectUploadFiles(filepath.Join(t.TempDir(), "nope"))
		if err == nil || !strings.Contains(err.Error(), "does not exist") {
			t.Fatalf("expected does-not-exist error, got: %v", err)
		}
	})

	t.Run("path is not a directory", func(t *testing.T) {
		dir := newOutDir(t, map[string]string{"index.html": "x"})
		_, err := collectUploadFiles(filepath.Join(dir, "index.html"))
		if err == nil || !strings.Contains(err.Error(), "is not a directory") {
			t.Fatalf("expected not-a-directory error, got: %v", err)
		}
	})

	t.Run("empty directory", func(t *testing.T) {
		_, err := collectUploadFiles(t.TempDir())
		if err == nil || !strings.Contains(err.Error(), "no files to upload") {
			t.Fatalf("expected empty-directory error, got: %v", err)
		}
	})

	t.Run("only dotfiles", func(t *testing.T) {
		dir := newOutDir(t, map[string]string{".DS_Store": "junk"})
		_, err := collectUploadFiles(dir)
		if err == nil || !strings.Contains(err.Error(), "no files to upload") {
			t.Fatalf("expected empty-after-dotfile-skip error, got: %v", err)
		}
	})

	t.Run("collects nested files and skips dotfiles", func(t *testing.T) {
		dir := newOutDir(t, map[string]string{
			"index.html":          "<html>",
			"assets/app.js":       "console.log(1)",
			"assets/img/logo.png": "PNG",
			".DS_Store":           "junk",
			"assets/.hidden":      "secret",
		})

		files, err := collectUploadFiles(dir)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		got := map[string]bool{}
		for _, f := range files {
			got[f.relPath] = true
		}
		want := []string{"index.html", "assets/app.js", "assets/img/logo.png"}
		if len(got) != len(want) {
			t.Fatalf("expected %d files, got %d: %v", len(want), len(got), got)
		}
		for _, w := range want {
			if !got[w] {
				t.Fatalf("expected %q among collected files, got: %v", w, got)
			}
		}
		if got[".DS_Store"] || got["assets/.hidden"] {
			t.Fatalf("dotfiles should be skipped, got: %v", got)
		}
	})
}

func TestContentTypeForPath(t *testing.T) {
	tests := []struct {
		path string
		want string
	}{
		{"index.html", "text/html"},
		{"main.js", "text/javascript"},
		{"styles.css", "text/css"},
		{"data.json", "application/json"},
		{"main.js.map", "application/json"},
		{"logo.PNG", "image/png"},
		{"font.woff2", "font/woff2"},
		{"favicon.ico", "image/x-icon"},
		{"archive.zip", "application/octet-stream"},
		{"noext", "application/octet-stream"},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			if got := contentTypeForPath(tt.path); got != tt.want {
				t.Fatalf("contentTypeForPath(%q) = %q, want %q", tt.path, got, tt.want)
			}
		})
	}
}

func TestBuildAssetBundleBody(t *testing.T) {
	dir := newOutDir(t, map[string]string{
		"index.html":    "<html></html>",
		"assets/app.js": "console.log(1)",
	})
	files := []uploadFile{
		{relPath: "index.html", absPath: filepath.Join(dir, "index.html")},
		{relPath: "assets/app.js", absPath: filepath.Join(dir, "assets", "app.js")},
	}

	body, contentType, err := buildAssetBundleBody(files)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.HasPrefix(contentType, "multipart/form-data; boundary=") {
		t.Fatalf("unexpected content type: %s", contentType)
	}

	_, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		t.Fatalf("failed to parse content type: %v", err)
	}

	mr := multipart.NewReader(body, params["boundary"])
	foundIndex, foundApp := false, false
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("reading part: %v", err)
		}

		disposition := p.Header.Get("Content-Disposition")
		if !strings.Contains(disposition, `name="file"`) {
			t.Fatalf("expected form field name 'file', got disposition %q", disposition)
		}
		data, _ := io.ReadAll(p)

		switch {
		// The subdirectory is preserved on the wire (the backend uses
		// preservePath); Go's Part.FileName would strip it, so assert the raw
		// Content-Disposition instead.
		case strings.Contains(disposition, `filename="index.html"`):
			foundIndex = true
			if ct := p.Header.Get("Content-Type"); ct != "text/html" {
				t.Fatalf("index.html content type = %q, want text/html", ct)
			}
			if string(data) != "<html></html>" {
				t.Fatalf("index.html content = %q", data)
			}
		case strings.Contains(disposition, `filename="assets/app.js"`):
			foundApp = true
			if ct := p.Header.Get("Content-Type"); ct != "text/javascript" {
				t.Fatalf("app.js content type = %q, want text/javascript", ct)
			}
			if string(data) != "console.log(1)" {
				t.Fatalf("app.js content = %q", data)
			}
		default:
			t.Fatalf("unexpected part disposition: %q", disposition)
		}
	}

	if !foundIndex || !foundApp {
		t.Fatalf("missing expected parts: index=%v app=%v", foundIndex, foundApp)
	}
}

func TestBuildAssetBundleBody_ReadError(t *testing.T) {
	files := []uploadFile{{relPath: "missing.js", absPath: filepath.Join(t.TempDir(), "missing.js")}}

	_, _, err := buildAssetBundleBody(files)
	if err == nil || !strings.Contains(err.Error(), "failed to read") {
		t.Fatalf("expected a read error, got: %v", err)
	}
}

func TestRenderUploadSuccess(t *testing.T) {
	t.Run("with bundle id and asset count", func(t *testing.T) {
		var out bytes.Buffer
		_ = renderUploadSuccess(&out, []byte(`{"assetBundleId":"ab-9","assets":[{"path":"index.html"},{"path":"app.js"}]}`), "my-plugin", "")
		got := out.String()
		for _, want := range []string{"ab-9", "my-plugin", "2 asset"} {
			if !strings.Contains(got, want) {
				t.Fatalf("expected %q in output, got: %s", want, got)
			}
		}
	})

	t.Run("without bundle id uses fallback line", func(t *testing.T) {
		var out bytes.Buffer
		_ = renderUploadSuccess(&out, []byte(`{}`), "my-plugin", "")
		got := out.String()
		if !strings.Contains(got, "Uploaded assets to plugin") || !strings.Contains(got, "my-plugin") {
			t.Fatalf("expected fallback summary, got: %s", got)
		}
	})
}

func TestMapUMSUploadError(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{name: "bad request", status: 400, body: `{"message":"Bundle must include index.html at the root"}`, want: "invalid asset bundle"},
		{name: "forbidden", status: 403, body: `{"message":"Forbidden"}`, want: "not authorized"},
		{name: "not found", status: 404, body: `{"message":"Not Found"}`, want: "not found"},
		{name: "payload too large", status: 413, body: `{"message":"too big"}`, want: "exceeds the maximum allowed size"},
		{name: "server error", status: 500, body: `{"message":"boom"}`, want: "status 500"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := mapUMSUploadError(tt.status, []byte(tt.body), "my-plugin")
			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("expected error to contain %q, got: %v", tt.want, err)
			}
		})
	}
}

func TestIsCloudflareWAFBlock(t *testing.T) {
	tests := []struct {
		name   string
		status int
		header http.Header
		body   string
		want   bool
	}{
		{
			name:   "waf block with all markers",
			status: 403,
			header: http.Header{"Content-Type": {"text/html; charset=UTF-8"}, "Server": {"cloudflare"}, "Cf-Ray": {"a634a5962ea94f01-DFW"}},
			body:   cloudflareBlockBody,
			want:   true,
		},
		{
			name:   "detect via cf-ray only",
			status: 403,
			header: http.Header{"Content-Type": {"text/html"}, "Cf-Ray": {"a634a5962ea94f01-DFW"}},
			body:   "<html></html>",
			want:   true,
		},
		{
			name:   "detect via body marker only",
			status: 403,
			header: http.Header{"Content-Type": {"text/html"}},
			body:   cloudflareBlockBody,
			want:   true,
		},
		{
			name:   "json 403 from ums",
			status: 403,
			header: http.Header{"Content-Type": {"application/json; charset=utf-8"}},
			body:   `{"statusCode":403,"message":"Forbidden"}`,
			want:   false,
		},
		{
			name:   "html 403 without cloudflare markers",
			status: 403,
			header: http.Header{"Content-Type": {"text/html"}},
			body:   "<html><body>nope</body></html>",
			want:   false,
		},
		{
			name:   "non-403 html from cloudflare",
			status: 500,
			header: http.Header{"Content-Type": {"text/html"}, "Server": {"cloudflare"}, "Cf-Ray": {"a634a5962ea94f01-DFW"}},
			body:   cloudflareBlockBody,
			want:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isCloudflareWAFBlock(tt.status, tt.header, []byte(tt.body)); got != tt.want {
				t.Fatalf("isCloudflareWAFBlock(%d, ...) = %v, want %v", tt.status, got, tt.want)
			}
		})
	}
}

func TestCloudflareRayID(t *testing.T) {
	tests := []struct {
		name   string
		header http.Header
		body   string
		want   string
	}{
		{
			name:   "from header strips datacenter suffix",
			header: http.Header{"Cf-Ray": {"a634a5962ea94f01-DFW"}},
			body:   cloudflareBlockBody,
			want:   "a634a5962ea94f01",
		},
		{
			name:   "header wins over body",
			header: http.Header{"Cf-Ray": {"a634a5962ea94f01-DFW"}},
			body:   "Cloudflare Ray ID: <strong>deadbeefdeadbeef</strong>",
			want:   "a634a5962ea94f01",
		},
		{
			name:   "falls back to body when header absent",
			header: http.Header{},
			body:   cloudflareBlockBody,
			want:   "a634905bcae8aa16",
		},
		{
			name:   "both absent returns empty",
			header: http.Header{},
			body:   "<html><body>nope</body></html>",
			want:   "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cloudflareRayID(tt.header, []byte(tt.body)); got != tt.want {
				t.Fatalf("cloudflareRayID() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCloudflareWAFError(t *testing.T) {
	t.Run("includes ray id and omits html", func(t *testing.T) {
		header := http.Header{"Cf-Ray": {"a634a5962ea94f01-DFW"}}
		err := cloudflareWAFError(header, []byte(cloudflareBlockBody))
		if err == nil {
			t.Fatal("expected an error")
		}
		msg := err.Error()
		for _, want := range []string{"Your plugin upload was blocked by a SailPoint security firewall", "Cloudflare Ray ID to SailPoint support: a634a5962ea94f01"} {
			if !strings.Contains(msg, want) {
				t.Fatalf("expected %q in error, got: %s", want, msg)
			}
		}
		if strings.Contains(msg, "<!DOCTYPE html") || strings.Contains(msg, "<html") {
			t.Fatalf("error must not contain the HTML block page, got: %s", msg)
		}
	})

	t.Run("no ray id drops the clause", func(t *testing.T) {
		err := cloudflareWAFError(http.Header{}, []byte("<html><body>blocked</body></html>"))
		if err == nil {
			t.Fatal("expected an error")
		}
		msg := err.Error()
		if !strings.Contains(msg, "Your plugin upload was blocked by a SailPoint security firewall") {
			t.Fatalf("expected WAF message, got: %s", msg)
		}
		if strings.Contains(msg, "Ray ID") {
			t.Fatalf("expected no Ray ID clause when id is absent, got: %s", msg)
		}
	})
}
