package updater

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.2.0", "0.1.1", 1},
		{"v0.10.0", "v0.2.0", 1},
		{"v0.2.0", "0.2.0", 0},
		{"0.1.0", "0.1.1", -1},
		{"0.2.0", "0.2.0-rc1", 1},
		{"0.2.0-rc1", "0.2.0", -1},
		{"1.0.0", "0.99.99", 1},
	}
	for _, tc := range cases {
		got := CompareVersions(tc.a, tc.b)
		if (tc.want > 0 && got <= 0) || (tc.want < 0 && got >= 0) || (tc.want == 0 && got != 0) {
			t.Fatalf("CompareVersions(%q, %q) = %d, want sign %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestParseChecksums(t *testing.T) {
	sum := strings.Repeat("a", 64)
	sum2 := strings.Repeat("B", 64)
	input := fmt.Sprintf("# comment\n%s  %s\n%s *dist/boomflow-cadence-mcp-v0.2.0-windows-amd64.zip\ninvalid line\n", sum, AssetName, sum2)
	got := ParseChecksums(strings.NewReader(input))
	if got[strings.ToLower(AssetName)] != sum {
		t.Fatalf("missing or wrong exe checksum: %+v", got)
	}
	if got["boomflow-cadence-mcp-v0.2.0-windows-amd64.zip"] != strings.ToLower(sum2) {
		t.Fatalf("missing or wrong zip checksum: %+v", got)
	}
}

func TestCheckForUpdateRedirectAndCache(t *testing.T) {
	home := t.TempDir()
	t.Setenv("BOOMFLOW_CADENCE_MCP_HOME", home)
	t.Setenv(EnvNoUpdateCheck, "")

	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.URL.Path == "/releases/latest" {
			http.Redirect(w, r, "/releases/tag/v9.9.9", http.StatusFound)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	res, err := CheckForUpdate(context.Background(), srv.URL, false, srv.Client())
	if err != nil {
		t.Fatalf("CheckForUpdate failed: %v", err)
	}
	if !res.UpdateAvailable || res.LatestVersion != "9.9.9" || res.FromCache {
		t.Fatalf("unexpected first check result: %+v", res)
	}
	if hits != 1 {
		t.Fatalf("expected 1 HTTP hit, got %d", hits)
	}

	// Second call within 24h must serve from local cache with zero HTTP calls
	res2, err := CheckForUpdate(context.Background(), srv.URL, false, srv.Client())
	if err != nil {
		t.Fatalf("second CheckForUpdate failed: %v", err)
	}
	if !res2.FromCache || !res2.UpdateAvailable || res2.LatestVersion != "9.9.9" {
		t.Fatalf("expected cached update result, got %+v", res2)
	}
	if hits != 1 {
		t.Fatalf("expected cached call not to hit server, got %d hits", hits)
	}

	// Verify opt-out env var suppresses non-forced check
	t.Setenv(EnvNoUpdateCheck, "1")
	res3, err := CheckForUpdate(context.Background(), srv.URL, false, srv.Client())
	if err != nil || res3 != nil {
		t.Fatalf("expected nil result when disabled, got res=%+v err=%v", res3, err)
	}
}

func TestSelfUpdateVerifySHA256AndReplace(t *testing.T) {
	home := t.TempDir()
	t.Setenv("BOOMFLOW_CADENCE_MCP_HOME", home)

	newBinaryBytes := []byte("MOCK-NEW-BOOMFLOW-BINARY-v9.9.9")
	sumBytes := sha256.Sum256(newBinaryBytes)
	goodSum := hex.EncodeToString(sumBytes[:])
	serveCorrupt := false

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			http.Redirect(w, r, "/releases/tag/v9.9.9", http.StatusFound)
		case "/releases/download/v9.9.9/" + ChecksumsName:
			fmt.Fprintf(w, "%s  %s\n", goodSum, AssetName)
		case "/releases/download/v9.9.9/" + AssetName:
			if serveCorrupt {
				_, _ = w.Write([]byte("CORRUPTED-PAYLOAD"))
				return
			}
			_, _ = w.Write(newBinaryBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	targetBin := filepath.Join(t.TempDir(), "boomflow-cadence-mcp.exe")
	if err := os.WriteFile(targetBin, []byte("OLD-BINARY"), 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. Corrupted binary must be rejected and leave original binary untouched
	serveCorrupt = true
	_, err := SelfUpdate(context.Background(), UpdateOptions{
		BaseURL:         srv.URL,
		BinaryPaths:     []string{targetBin},
		SkipPostInstall: true,
		SkipHotReload:   true,
		HTTPClient:      srv.Client(),
		Out:             &bytes.Buffer{},
	})
	if err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("expected SHA-256 mismatch error, got: %v", err)
	}
	stillOld, _ := os.ReadFile(targetBin)
	if string(stillOld) != "OLD-BINARY" {
		t.Fatalf("corrupted update modified target binary: %q", string(stillOld))
	}

	// 2. Valid binary passes SHA-256 and replaces target cleanly
	serveCorrupt = false
	var logBuf bytes.Buffer
	res, err := SelfUpdate(context.Background(), UpdateOptions{
		BaseURL:         srv.URL,
		BinaryPaths:     []string{targetBin},
		SkipPostInstall: true,
		SkipHotReload:   true,
		HTTPClient:      srv.Client(),
		Out:             &logBuf,
	})
	if err != nil {
		t.Fatalf("SelfUpdate failed: %v", err)
	}
	if !res.Updated || res.NewVersion != "9.9.9" || res.SHA256 != goodSum {
		t.Fatalf("unexpected SelfUpdate result: %+v", res)
	}
	gotNew, _ := os.ReadFile(targetBin)
	if !bytes.Equal(gotNew, newBinaryBytes) {
		t.Fatalf("replaced binary content mismatch: %q", string(gotNew))
	}

	// Verify cache updated so stale prompt disappears
	cached := ReadCachedCheck(time.Hour)
	if cached == nil || cached.LatestVersion != "9.9.9" {
		t.Fatalf("expected updated cache after SelfUpdate, got: %+v", cached)
	}
}

func TestUpdaterFallbackBaseURLs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("BOOMFLOW_CADENCE_MCP_HOME", home)
	t.Setenv(EnvNoUpdateCheck, "")

	newBinaryBytes := []byte("MOCK-FALLBACK-BINARY-v9.9.9")
	sumBytes := sha256.Sum256(newBinaryBytes)
	goodSum := hex.EncodeToString(sumBytes[:])

	failingPrimary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "mirror unavailable", http.StatusBadGateway)
	}))
	defer failingPrimary.Close()

	healthyFallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			http.Redirect(w, r, "/releases/tag/v9.9.9", http.StatusFound)
		case "/releases/download/v9.9.9/" + ChecksumsName:
			fmt.Fprintf(w, "%s  %s\n", goodSum, AssetName)
		case "/releases/download/v9.9.9/" + AssetName:
			_, _ = w.Write(newBinaryBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer healthyFallback.Close()

	// Comma-separated override: failing primary falls back cleanly to healthy fallback
	combined := failingPrimary.URL + ", " + healthyFallback.URL
	chk, err := CheckForUpdate(context.Background(), combined, true, healthyFallback.Client())
	if err != nil {
		t.Fatalf("CheckForUpdate fallback failed: %v", err)
	}
	if !chk.UpdateAvailable || chk.LatestVersion != "9.9.9" || !strings.HasPrefix(chk.ReleaseURL, healthyFallback.URL) {
		t.Fatalf("unexpected fallback check result: %+v", chk)
	}

	targetBin := filepath.Join(t.TempDir(), "boomflow-cadence-mcp.exe")
	res, err := SelfUpdate(context.Background(), UpdateOptions{
		BaseURL:         combined,
		BinaryPaths:     []string{targetBin},
		SkipPostInstall: true,
		SkipHotReload:   true,
		HTTPClient:      healthyFallback.Client(),
		Out:             &bytes.Buffer{},
	})
	if err != nil {
		t.Fatalf("SelfUpdate fallback failed: %v", err)
	}
	if !res.Updated || res.SHA256 != goodSum {
		t.Fatalf("unexpected fallback SelfUpdate result: %+v", res)
	}

	// Verify env fallback & opt-out
	t.Setenv(EnvBaseURL, "https://mirror.example.com/repo")
	t.Setenv(EnvFallbackBaseURL, "")
	urls := ResolveBaseURLs("")
	if len(urls) != 2 || urls[0] != "https://mirror.example.com/repo" || urls[1] != DefaultBaseURL {
		t.Fatalf("expected custom mirror + default fallback, got %+v", urls)
	}
	t.Setenv(EnvFallbackBaseURL, "none")
	urlsNoFallback := ResolveBaseURLs("")
	if len(urlsNoFallback) != 1 || urlsNoFallback[0] != "https://mirror.example.com/repo" {
		t.Fatalf("expected fallback disabled with none, got %+v", urlsNoFallback)
	}
}
