package updater

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/boooomkoko/boomflow-cadence-mcp/internal/protocol"
)

const (
	DefaultBaseURL     = "https://github.com/boooomkoko/boomflow-cadence-mcp"
	EnvBaseURL         = "BOOMFLOW_MCP_RELEASE_BASE_URL"
	EnvFallbackBaseURL = "BOOMFLOW_MCP_FALLBACK_RELEASE_BASE_URL"
	EnvNoUpdateCheck   = "BOOMFLOW_MCP_NO_UPDATE_CHECK"
	CacheTTL           = 24 * time.Hour
	AssetName          = "boomflow-cadence-mcp-windows-amd64.exe"
	ChecksumsName      = "SHA256SUMS.txt"
)

// CheckResult holds the result of checking for a newer GitHub Release.
type CheckResult struct {
	CurrentVersion  string `json:"currentVersion"`
	LatestVersion   string `json:"latestVersion"`
	UpdateAvailable bool   `json:"updateAvailable"`
	ReleaseURL      string `json:"releaseUrl,omitempty"`
	UpgradeCommand  string `json:"upgradeCommand,omitempty"`
	CheckedAt       int64  `json:"checkedAt"`
	FromCache       bool   `json:"fromCache,omitempty"`
}

// UpdateOptions configures SelfUpdate behavior.
type UpdateOptions struct {
	BaseURL       string
	TargetVersion string
	Force         bool
	DryRun        bool
	SkipHotReload bool
	SkipPostInstall bool
	BinaryPaths   []string
	HTTPClient    *http.Client
	Out           io.Writer
}

// UpdateResult summarizes an executed or dry-run self-update.
type UpdateResult struct {
	PreviousVersion string   `json:"previousVersion"`
	NewVersion      string   `json:"newVersion"`
	Updated         bool     `json:"updated"`
	SHA256          string   `json:"sha256,omitempty"`
	ReplacedPaths   []string `json:"replacedPaths,omitempty"`
	HotReloaded     []string `json:"hotReloaded,omitempty"`
	Warnings        []string `json:"warnings,omitempty"`
	ReleaseURL      string   `json:"releaseUrl,omitempty"`
}

// ResolveBaseURLs returns the ordered list of release base URLs to try (primary + fallbacks).
// Supports comma-separated mirrors in override / BOOMFLOW_MCP_RELEASE_BASE_URL and
// optional BOOMFLOW_MCP_FALLBACK_RELEASE_BASE_URL ("none"/"off" disables fallback).
func ResolveBaseURLs(override string) []string {
	var rawList []string
	appendSplit := func(v string) {
		for _, part := range strings.Split(v, ",") {
			u := strings.TrimRight(strings.TrimSpace(part), "/")
			if u == "" {
				continue
			}
			lower := strings.ToLower(u)
			if lower == "none" || lower == "off" || lower == "false" || lower == "disabled" {
				continue
			}
			rawList = append(rawList, u)
		}
	}

	if strings.TrimSpace(override) != "" {
		appendSplit(override)
	} else {
		envPrimary := strings.TrimSpace(os.Getenv(EnvBaseURL))
		if envPrimary != "" {
			appendSplit(envPrimary)
		}
		envFallback := strings.TrimSpace(os.Getenv(EnvFallbackBaseURL))
		if envFallback != "" {
			lower := strings.ToLower(envFallback)
			if lower != "none" && lower != "off" && lower != "false" && lower != "disabled" {
				appendSplit(envFallback)
			}
		} else if envPrimary != "" {
			// When a custom mirror is configured without disabling fallback, fall back to official GitHub Releases.
			rawList = append(rawList, DefaultBaseURL)
		}
	}

	if len(rawList) == 0 {
		return []string{DefaultBaseURL}
	}
	seen := make(map[string]bool, len(rawList))
	out := make([]string, 0, len(rawList))
	for _, u := range rawList {
		k := strings.ToLower(u)
		if !seen[k] {
			seen[k] = true
			out = append(out, u)
		}
	}
	return out
}

// BaseURL resolves the primary release base URL (supports custom mirrors via BOOMFLOW_MCP_RELEASE_BASE_URL).
func BaseURL(override string) string {
	urls := ResolveBaseURLs(override)
	return urls[0]
}

// IsDisabled returns true when automatic update checks are opted out via environment variable.
func IsDisabled() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(EnvNoUpdateCheck)))
	return v == "1" || v == "true" || v == "yes" || v == "on"
}

// CacheFilePath returns the path to the local 24h update check cache file.
func CacheFilePath() string {
	return filepath.Join(protocol.HomeDir(), "update_check.json")
}

// NormalizeVersion strips any leading "v"/"V" and whitespace.
func NormalizeVersion(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	return v
}

// FormatTag ensures a version string starts with a single lowercase "v".
func FormatTag(v string) string {
	n := NormalizeVersion(v)
	if n == "" {
		return ""
	}
	return "v" + n
}

type semver struct {
	major int
	minor int
	patch int
	pre   string
	valid bool
}

func parseSemver(v string) semver {
	s := NormalizeVersion(v)
	if s == "" {
		return semver{}
	}
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	pre := ""
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		pre = s[idx+1:]
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return semver{}
	}
	maj, err1 := strconv.Atoi(parts[0])
	min, err2 := strconv.Atoi(parts[1])
	pat := 0
	var err3 error
	if len(parts) == 3 {
		pat, err3 = strconv.Atoi(parts[2])
	}
	if err1 != nil || err2 != nil || err3 != nil || maj < 0 || min < 0 || pat < 0 {
		return semver{}
	}
	return semver{major: maj, minor: min, patch: pat, pre: pre, valid: true}
}

// CompareVersions returns >0 if a > b, <0 if a < b, and 0 if equal.
func CompareVersions(a, b string) int {
	sa := parseSemver(a)
	sb := parseSemver(b)
	if !sa.valid || !sb.valid {
		na, nb := NormalizeVersion(a), NormalizeVersion(b)
		if na == nb {
			return 0
		}
		if na > nb {
			return 1
		}
		return -1
	}
	if sa.major != sb.major {
		return sa.major - sb.major
	}
	if sa.minor != sb.minor {
		return sa.minor - sb.minor
	}
	if sa.patch != sb.patch {
		return sa.patch - sb.patch
	}
	// Release version > prerelease of same core version
	if sa.pre == "" && sb.pre != "" {
		return 1
	}
	if sa.pre != "" && sb.pre == "" {
		return -1
	}
	if sa.pre == sb.pre {
		return 0
	}
	if sa.pre > sb.pre {
		return 1
	}
	return -1
}

// ReadCachedCheck reads the local update check cache without performing any network I/O.
// Returns nil if missing, unreadable, or stale beyond maxAge (if maxAge > 0).
func ReadCachedCheck(maxAge time.Duration) *CheckResult {
	raw, err := os.ReadFile(CacheFilePath())
	if err != nil {
		return nil
	}
	var cached CheckResult
	if err := json.Unmarshal(raw, &cached); err != nil || cached.LatestVersion == "" {
		return nil
	}
	if maxAge > 0 && time.Since(time.Unix(cached.CheckedAt, 0)) > maxAge {
		return nil
	}
	// Always recompute against the currently running binary's version.
	cached.CurrentVersion = protocol.Version
	cached.UpdateAvailable = CompareVersions(cached.LatestVersion, protocol.Version) > 0
	cached.FromCache = true
	if cached.UpdateAvailable {
		cached.UpgradeCommand = "boomflow-cadence-mcp update"
	} else {
		cached.UpgradeCommand = ""
	}
	return &cached
}

func writeCachedCheck(res CheckResult) {
	p := CacheFilePath()
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	res.FromCache = false
	data, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return
	}
	data = append(data, '\n')
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
	}
}

// FetchLatestTag discovers the latest release tag via GitHub's /releases/latest redirect,
// completely avoiding unauthenticated GitHub REST API rate limits (60 req/hr).
func FetchLatestTag(ctx context.Context, baseURL string, client *http.Client) (string, error) {
	base := BaseURL(baseURL)
	latestURL := base + "/releases/latest"

	noRedirectClient := cloneNoRedirectClient(client)
	tag, err := fetchTagViaMethod(ctx, noRedirectClient, http.MethodHead, latestURL)
	if err != nil {
		// Some mirrors/proxies reject HEAD; retry with GET without reading body.
		tag, err = fetchTagViaMethod(ctx, noRedirectClient, http.MethodGet, latestURL)
		if err != nil {
			return "", err
		}
	}
	return tag, nil
}

func cloneNoRedirectClient(client *http.Client) *http.Client {
	c := &http.Client{Timeout: 10 * time.Second}
	if client != nil {
		*c = *client
	}
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return c
}

func fetchTagViaMethod(ctx context.Context, client *http.Client, method, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "boomflow-cadence-mcp/"+protocol.Version)

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		loc := strings.TrimSpace(resp.Header.Get("Location"))
		tag := extractTagFromURL(loc)
		if tag != "" {
			return tag, nil
		}
		return "", fmt.Errorf("unexpected redirect Location without release tag: %q", loc)
	}
	return "", fmt.Errorf("unexpected HTTP %d from %s", resp.StatusCode, url)
}

func extractTagFromURL(loc string) string {
	const marker = "/releases/tag/"
	idx := strings.Index(loc, marker)
	if idx < 0 {
		return ""
	}
	tag := loc[idx+len(marker):]
	if q := strings.IndexAny(tag, "?#/"); q >= 0 {
		tag = tag[:q]
	}
	tag = strings.TrimSpace(tag)
	if !parseSemver(tag).valid {
		return ""
	}
	return tag
}

// CheckForUpdate checks GitHub Releases (and optional mirrors/fallbacks) for a newer version
// (using 24h cache unless forceRefresh).
func CheckForUpdate(ctx context.Context, baseURL string, forceRefresh bool, client *http.Client) (*CheckResult, error) {
	if !forceRefresh {
		if IsDisabled() {
			return nil, nil
		}
		if cached := ReadCachedCheck(CacheTTL); cached != nil {
			return cached, nil
		}
	}

	candidates := ResolveBaseURLs(baseURL)
	var tag string
	var chosenBase string
	var lastErr error
	for _, cand := range candidates {
		t, err := FetchLatestTag(ctx, cand, client)
		if err == nil && t != "" {
			tag = t
			chosenBase = cand
			break
		}
		lastErr = err
	}
	if tag == "" {
		return nil, lastErr
	}
	latestNorm := NormalizeVersion(tag)
	avail := CompareVersions(latestNorm, protocol.Version) > 0
	res := CheckResult{
		CurrentVersion:  protocol.Version,
		LatestVersion:   latestNorm,
		UpdateAvailable: avail,
		ReleaseURL:      chosenBase + "/releases/tag/" + FormatTag(tag),
		CheckedAt:       time.Now().Unix(),
	}
	if avail {
		res.UpgradeCommand = "boomflow-cadence-mcp update"
	}
	writeCachedCheck(res)
	return &res, nil
}

// RefreshCacheAsync kicks off a non-blocking background update check if cache is missing/stale.
// Safe for offline / air-gapped environments (short timeout, ignores all errors).
func RefreshCacheAsync(baseURL string) {
	if IsDisabled() {
		return
	}
	if ReadCachedCheck(CacheTTL) != nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _ = CheckForUpdate(ctx, baseURL, true, &http.Client{Timeout: 3 * time.Second})
	}()
}

// ParseChecksums parses standard `sha256sum` output ("<hex>  <filename>" or "<hex> *<filename>").
func ParseChecksums(r io.Reader) map[string]string {
	out := map[string]string{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		sum := strings.ToLower(strings.TrimSpace(fields[0]))
		if len(sum) != 64 {
			continue
		}
		if _, err := hex.DecodeString(sum); err != nil {
			continue
		}
		name := strings.TrimPrefix(strings.TrimSpace(fields[1]), "*")
		name = filepath.Base(name)
		out[strings.ToLower(name)] = sum
	}
	return out
}

// FileSHA256 computes the lowercase hex SHA-256 digest of a file on disk.
func FileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ReplaceExecutable atomically replaces targetPath with stagedPath.
// On Windows, running executables cannot be overwritten directly, so the existing file
// is first renamed to <targetPath>.old (which Windows allows), then stagedPath is moved
// into place. Any remaining .old file is swept on the next binary invocation.
func ReplaceExecutable(targetPath, stagedPath string) error {
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		return err
	}
	if _, err := os.Stat(targetPath); errors.Is(err, os.ErrNotExist) {
		return copyFileDirect(stagedPath, targetPath)
	}

	// Stage a sibling temp copy in the exact same directory so os.Rename is atomic & same-volume.
	siblingTmp := fmt.Sprintf("%s.new.%d", targetPath, time.Now().UnixNano())
	if err := copyFileDirect(stagedPath, siblingTmp); err != nil {
		return fmt.Errorf("stage binary copy: %w", err)
	}

	oldPath := targetPath + ".old"
	if err := os.Remove(oldPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		// Previous .old may still be locked by an older process; pick a unique backup name.
		oldPath = fmt.Sprintf("%s.old.%d", targetPath, time.Now().UnixNano())
	}

	if err := os.Rename(targetPath, oldPath); err != nil {
		_ = os.Remove(siblingTmp)
		return fmt.Errorf("move current binary aside (%s -> %s): %w", targetPath, oldPath, err)
	}
	if err := os.Rename(siblingTmp, targetPath); err != nil {
		// Roll back best-effort
		_ = os.Rename(oldPath, targetPath)
		_ = os.Remove(siblingTmp)
		return fmt.Errorf("move new binary into place (%s): %w", targetPath, err)
	}
	// Best-effort immediate cleanup of .old (succeeds if unlocked; otherwise cleaned on next launch).
	_ = os.Remove(oldPath)
	return nil
}

func copyFileDirect(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	mode := os.FileMode(0o755)
	if fi, err := in.Stat(); err == nil {
		mode = fi.Mode()
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dst)
		return err
	}
	return nil
}

// CleanupOldBinaries silently removes leftover *.old* files created during Windows self-updates.
func CleanupOldBinaries() {
	dirs := map[string]bool{}
	if exe, err := os.Executable(); err == nil {
		dirs[filepath.Clean(filepath.Dir(exe))] = true
	}
	dirs[filepath.Clean(protocol.BinDir())] = true

	for dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			lower := strings.ToLower(e.Name())
			if strings.Contains(lower, ".exe.old") || strings.HasSuffix(lower, ".old") {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
}

// SelfUpdate downloads the latest (or requested) Windows release binary, verifies its SHA-256
// against SHA256SUMS.txt, atomically replaces installed binary path(s), runs `<newExe> install`
// to refresh embedded bridges, and hot-reloads any running OrCAD Capture bridges.
func SelfUpdate(ctx context.Context, opts UpdateOptions) (*UpdateResult, error) {
	if runtime.GOOS != "windows" && len(opts.BinaryPaths) == 0 {
		return nil, fmt.Errorf("self-update prebuilt binaries currently target Windows amd64 (detected %s/%s); build from source with 'go build'", runtime.GOOS, runtime.GOARCH)
	}

	out := opts.Out
	if out == nil {
		out = io.Discard
	}
	candidates := ResolveBaseURLs(opts.BaseURL)
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 2 * time.Minute}
	}

	chosenBase := candidates[0]
	tag := FormatTag(opts.TargetVersion)
	if tag == "" {
		var lastErr error
		for _, cand := range candidates {
			fmt.Fprintf(out, "Checking latest release from %s ...\n", cand)
			t, err := FetchLatestTag(ctx, cand, client)
			if err == nil && t != "" {
				tag = FormatTag(t)
				chosenBase = cand
				break
			}
			lastErr = err
			if len(candidates) > 1 {
				fmt.Fprintf(out, "Source %s check failed (%v), trying next source...\n", cand, err)
			}
		}
		if tag == "" {
			return nil, fmt.Errorf("check latest release: %w", lastErr)
		}
	}

	targetVer := NormalizeVersion(tag)
	res := &UpdateResult{
		PreviousVersion: protocol.Version,
		NewVersion:      targetVer,
		ReleaseURL:      chosenBase + "/releases/tag/" + tag,
	}

	if !opts.Force && CompareVersions(targetVer, protocol.Version) <= 0 {
		writeCachedCheck(CheckResult{
			CurrentVersion:  protocol.Version,
			LatestVersion:   targetVer,
			UpdateAvailable: false,
			ReleaseURL:      res.ReleaseURL,
			CheckedAt:       time.Now().Unix(),
		})
		return res, nil
	}

	if opts.DryRun {
		res.Updated = false
		return res, nil
	}

	// Build download order starting from chosenBase, then remaining fallback URLs.
	downloadBases := make([]string, 0, len(candidates))
	downloadBases = append(downloadBases, chosenBase)
	for _, c := range candidates {
		if !strings.EqualFold(c, chosenBase) {
			downloadBases = append(downloadBases, c)
		}
	}

	tmpDir, err := os.MkdirTemp("", "bfmcp-update-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)
	stagedBin := filepath.Join(tmpDir, "boomflow-cadence-mcp.exe")

	// 1-3. Download SHA256SUMS.txt + binary with automatic mirror fallback and strict SHA-256 verification.
	var actualSum string
	var downloadErr error
	for i, base := range downloadBases {
		sumsURL := fmt.Sprintf("%s/releases/download/%s/%s", base, tag, ChecksumsName)
		fmt.Fprintf(out, "Downloading %s from %s ...\n", ChecksumsName, base)
		sumsBody, err := httpGetBytes(ctx, client, sumsURL)
		if err != nil {
			downloadErr = fmt.Errorf("download %s (required for SHA-256 verification): %w", ChecksumsName, err)
			if i+1 < len(downloadBases) {
				fmt.Fprintf(out, "Primary download failed (%v), falling back...\n", err)
			}
			continue
		}
		checksums := ParseChecksums(strings.NewReader(string(sumsBody)))
		expectedSum, ok := checksums[strings.ToLower(AssetName)]
		if !ok {
			downloadErr = fmt.Errorf("%s does not contain a checksum for %s", ChecksumsName, AssetName)
			continue
		}

		assetURL := fmt.Sprintf("%s/releases/download/%s/%s", base, tag, AssetName)
		fmt.Fprintf(out, "Downloading %s (%s) ...\n", AssetName, tag)
		if err := httpDownloadToFile(ctx, client, assetURL, stagedBin); err != nil {
			downloadErr = fmt.Errorf("download %s: %w", AssetName, err)
			if i+1 < len(downloadBases) {
				fmt.Fprintf(out, "Binary download failed (%v), falling back...\n", err)
			}
			continue
		}

		sum, err := FileSHA256(stagedBin)
		if err != nil {
			downloadErr = fmt.Errorf("hash downloaded binary: %w", err)
			continue
		}
		if !strings.EqualFold(sum, expectedSum) {
			_ = os.Remove(stagedBin)
			return nil, fmt.Errorf("SHA-256 mismatch for %s: expected %s, got %s", AssetName, expectedSum, sum)
		}
		actualSum = sum
		res.ReleaseURL = base + "/releases/tag/" + tag
		downloadErr = nil
		break
	}
	if downloadErr != nil {
		return nil, downloadErr
	}
	res.SHA256 = actualSum
	fmt.Fprintf(out, "SHA-256 verified: %s\n", actualSum)

	// 4. Determine target executable paths to replace
	targets := opts.BinaryPaths
	if len(targets) == 0 {
		targets = resolveDefaultTargetPaths()
	}
	if len(targets) == 0 {
		return nil, errors.New("could not determine executable path to update")
	}

	for _, target := range targets {
		if err := ReplaceExecutable(target, stagedBin); err != nil {
			return nil, fmt.Errorf("replace %s: %w", target, err)
		}
		res.ReplacedPaths = append(res.ReplacedPaths, target)
	}
	res.Updated = true

	// Update local check cache so future notices reflect the upgraded state immediately
	writeCachedCheck(CheckResult{
		CurrentVersion:  targetVer,
		LatestVersion:   targetVer,
		UpdateAvailable: false,
		ReleaseURL:      res.ReleaseURL,
		CheckedAt:       time.Now().Unix(),
	})

	// 5. Run the NEW binary's `install` command so embedded Capture & Allegro bridges are refreshed
	if !opts.SkipPostInstall && len(res.ReplacedPaths) > 0 {
		primaryExe := res.ReplacedPaths[0]
		fmt.Fprintf(out, "Refreshing embedded Cadence bridges via new binary ...\n")
		cmd := exec.CommandContext(ctx, primaryExe, "install")
		if outBytes, err := cmd.CombinedOutput(); err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("post-update install warning: %v (%s)", err, strings.TrimSpace(string(outBytes))))
		}
	}

	// 6. Hot-reload any currently running OrCAD Capture bridge instances (v0.1.1+ preserves port/token)
	if !opts.SkipHotReload {
		capBridge := filepath.Join(protocol.BridgesDir(), "capture_mcp_bridge.tcl")
		if _, err := os.Stat(capBridge); err == nil {
			instances, err := protocol.ListInstances(ctx, "capture", true, false)
			if err == nil {
				for _, inst := range instances {
					reloadCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
					resp, callErr := protocol.Call(reloadCtx, inst, "run_file", map[string]any{
						"path_b64": protocol.EncodeB64(filepath.ToSlash(capBridge)),
					}, 15*time.Second)
					cancel()
					if callErr != nil || resp.Status != "OK" {
						res.Warnings = append(res.Warnings, fmt.Sprintf("hot-reload Capture %s failed: err=%v status=%s", inst.InstanceID, callErr, resp.Status))
					} else {
						res.HotReloaded = append(res.HotReloaded, fmt.Sprintf("%s (127.0.0.1:%d)", inst.InstanceID, inst.Port))
					}
				}
			}
		}
	}

	return res, nil
}

func resolveDefaultTargetPaths() []string {
	var paths []string
	seen := map[string]bool{}
	add := func(p string) {
		if p == "" {
			return
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			abs = filepath.Clean(p)
		}
		key := strings.ToLower(abs)
		if !seen[key] {
			seen[key] = true
			paths = append(paths, abs)
		}
	}

	managed := filepath.Join(protocol.BinDir(), "boomflow-cadence-mcp.exe")
	if _, err := os.Stat(managed); err == nil {
		add(managed)
	}
	if exe, err := os.Executable(); err == nil {
		add(exe)
	}
	return paths
}

func httpGetBytes(ctx context.Context, client *http.Client, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "boomflow-cadence-mcp/"+protocol.Version)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d from %s", resp.StatusCode, url)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
}

func httpDownloadToFile(ctx context.Context, client *http.Client, url, dstPath string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "boomflow-cadence-mcp/"+protocol.Version)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d from %s", resp.StatusCode, url)
	}
	f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		_ = f.Close()
		_ = os.Remove(dstPath)
		return err
	}
	return f.Close()
}
