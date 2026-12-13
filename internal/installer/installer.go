package installer

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	assets "github.com/boooomkoko/boomflow-cadence-mcp"
	"github.com/boooomkoko/boomflow-cadence-mcp/internal/protocol"
	"github.com/boooomkoko/boomflow-cadence-mcp/internal/updater"
)

const (
	ilinitBeginMarker = "; === BEGIN boomflow-cadence-mcp ==="
	ilinitEndMarker   = "; === END boomflow-cadence-mcp ==="
	captureStubName   = "bfmcp_autoload.tcl"
)

var spbVersionRe = regexp.MustCompile(`(?i)(?:SPB|OrCAD)[_-]?(\d+)(?:\.(\d+))?`)

// CadenceInstallation represents a discovered Cadence SPB / OrCAD installation root (16.6 - 25.1+).
type CadenceInstallation struct {
	Version         string `json:"version"`
	Root            string `json:"root"`
	AllegroExe      string `json:"allegroExe,omitempty"`
	CaptureExe      string `json:"captureExe,omitempty"`
	IsSystemDefault bool   `json:"isSystemDefault,omitempty"`
	IsLegacy166     bool   `json:"isLegacy166,omitempty"`
}

// DetectedEnv lists discovered Cadence SPB installations and autoload/pcbenv paths on this machine.
type DetectedEnv struct {
	Installations           []CadenceInstallation `json:"installations,omitempty"`
	CaptureUserAutoLoadDirs []string              `json:"captureUserAutoLoadDirs"`
	CaptureSysAutoLoadDirs  []string              `json:"captureSysAutoLoadDirs"`
	AllegroPcbEnvDirs       []string              `json:"allegroPcbEnvDirs"`
	AllegroSysIlInitPaths   []string              `json:"allegroSysIlInitPaths,omitempty"`
}

// InstallStatus reports whether managed hooks are currently active in detected Cadence folders.
type InstallStatus struct {
	CaptureConfigured []string `json:"captureConfigured"`
	CaptureMissing    []string `json:"captureMissing"`
	AllegroConfigured []string `json:"allegroConfigured"`
	AllegroMissing    []string `json:"allegroMissing"`
}

// InstallResult summarizes all paths written during installation.
type InstallResult struct {
	BinaryPath       string                `json:"binaryPath"`
	CaptureBridge    string                `json:"captureBridge"`
	AllegroBridge    string                `json:"allegroBridge"`
	Installations    []CadenceInstallation `json:"installations,omitempty"`
	CaptureAutoLoads []string              `json:"captureAutoLoads"`
	AllegroIlInits   []string              `json:"allegroIlInits"`
	Warnings         []string              `json:"warnings,omitempty"`
}

// normalizeWinPath trims quotes, strips Windows extended-length prefixes (\\?\ or //?/),
// and normalizes separators.
func normalizeWinPath(raw string) string {
	s := strings.TrimSpace(strings.Trim(strings.TrimSpace(raw), `"`))
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, `\\?\`) || strings.HasPrefix(s, `//?/`) {
		s = s[4:]
	}
	cleaned := filepath.Clean(s)
	if cleaned == "." {
		return ""
	}
	if len(cleaned) >= 2 && cleaned[1] == ':' && cleaned[0] >= 'a' && cleaned[0] <= 'z' {
		cleaned = strings.ToUpper(cleaned[:1]) + cleaned[1:]
	}
	return cleaned
}

// versionScoreFromPath parses SPB_xx.x / OrCAD_xx.x version numbers into a sortable score (e.g. 17.2 -> 1702, 16.6 -> 1606).
func versionScoreFromPath(p string) int {
	m := spbVersionRe.FindStringSubmatch(p)
	if len(m) < 2 {
		return 0
	}
	maj, err := strconv.Atoi(m[1])
	if err != nil {
		return 0
	}
	min := 0
	if len(m) >= 3 && m[2] != "" {
		min, _ = strconv.Atoi(m[2])
	}
	return maj*100 + min
}

// cadenceVersionFromPath extracts the segment matching SPB_xx.x or OrCAD_xx.x (e.g. "SPB_17.2", "OrCAD_16.6_Lite").
func cadenceVersionFromPath(p string) string {
	slash := strings.ReplaceAll(p, `\`, `/`)
	for _, seg := range strings.Split(slash, "/") {
		if versionScoreFromPath(seg) > 0 {
			return seg
		}
	}
	return ""
}

// cadenceInstallRootFromPath extracts the ancestor directory matching SPB_xx.x / OrCAD_xx.x if it exists.
func cadenceInstallRootFromPath(p string) string {
	norm := normalizeWinPath(p)
	if norm == "" {
		return ""
	}
	slash := strings.ReplaceAll(norm, `\`, `/`)
	parts := strings.Split(slash, "/")
	var prefix []string
	for _, seg := range parts {
		prefix = append(prefix, seg)
		if versionScoreFromPath(seg) > 0 {
			cand := filepath.FromSlash(strings.Join(prefix, "/"))
			if isDir(cand) {
				return normalizeWinPath(cand)
			}
		}
	}
	return ""
}

func firstExistingRelativeFile(root string, rels [][]string) string {
	for _, rel := range rels {
		parts := append([]string{root}, rel...)
		cand := filepath.Join(parts...)
		if isFile(cand) {
			return normalizeWinPath(cand)
		}
	}
	return ""
}

func buildCadenceInstallation(root string, sysDefaultRoot string) (CadenceInstallation, bool) {
	norm := normalizeWinPath(root)
	if norm == "" || !isDir(norm) {
		return CadenceInstallation{}, false
	}
	ver := cadenceVersionFromPath(norm)
	if ver == "" {
		ver = filepath.Base(norm)
	}
	allegroExe := firstExistingRelativeFile(norm, [][]string{
		{"tools", "bin", "allegro.exe"},
		{"allegro.exe"},
	})
	captureExe := firstExistingRelativeFile(norm, [][]string{
		{"tools", "capture", "capture.exe"},
		{"tools", "bin", "capture.exe"},
		{"capture.exe"},
	})
	if allegroExe == "" && captureExe == "" {
		return CadenceInstallation{}, false
	}
	score := versionScoreFromPath(ver)
	return CadenceInstallation{
		Version:         ver,
		Root:            norm,
		AllegroExe:      allegroExe,
		CaptureExe:      captureExe,
		IsSystemDefault: sysDefaultRoot != "" && strings.EqualFold(norm, sysDefaultRoot),
		IsLegacy166:     score > 0 && score <= 1606,
	}, true
}

func collectEnvCadenceRoots() []string {
	seen := map[string]bool{}
	var out []string
	add := func(raw string) {
		p := normalizeWinPath(raw)
		if p == "" {
			return
		}
		k := strings.ToLower(p)
		if !seen[k] {
			seen[k] = true
			out = append(out, p)
		}
	}
	for _, ev := range []string{
		"CDSROOT", "CDSHOME", "CAPTURE_ROOT", "CONCEPT_INST_DIR",
		"CHDL_LIB_INST_DIR", "SIGRITY_EDA_DIR", "CDS_INST_DIR", "ALLEGRO_ROOT",
	} {
		if v := strings.TrimSpace(os.Getenv(ev)); v != "" {
			add(v)
		}
	}
	if pathVar := os.Getenv("PATH"); pathVar != "" {
		for _, seg := range filepath.SplitList(pathVar) {
			norm := normalizeWinPath(seg)
			if norm == "" {
				continue
			}
			lower := strings.ToLower(norm)
			if versionScoreFromPath(norm) > 0 || strings.Contains(lower, "cadence") || strings.Contains(lower, "orcad") {
				add(norm)
			}
		}
	}
	return out
}

func collectCommonCadenceRoots() []string {
	drives := []string{"C", "D", "E", "F", "G", "H"}
	versions := []string{"16.6", "17.2", "17.4", "22.1", "23.1", "24.1", "25.1"}
	var out []string
	for _, d := range drives {
		candidates := []string{
			d + `:\Cadence`,
			d + `:\OrCAD`,
			d + `:\SPB_Data`,
			d + `:\OrCAD\OrCAD_16.6`,
			d + `:\OrCAD\OrCAD_16.6_Lite`,
		}
		for _, ver := range versions {
			candidates = append(candidates, d+`:\Cadence\SPB_`+ver)
		}
		for _, cand := range candidates {
			if isDir(cand) {
				out = append(out, cand)
			}
		}
	}
	return out
}

// discoverInstallationsFromRoots builds sorted CadenceInstallation descriptors from candidate root directories.
func discoverInstallationsFromRoots(candidateRoots []string, sysDefaultRoot string) []CadenceInstallation {
	rootMap := map[string]string{}
	addRoot := func(r string) {
		norm := normalizeWinPath(r)
		if norm == "" || !isDir(norm) {
			return
		}
		rootMap[strings.ToLower(norm)] = norm
	}

	for _, raw := range candidateRoots {
		norm := normalizeWinPath(raw)
		if norm == "" {
			continue
		}
		if anc := cadenceInstallRootFromPath(norm); anc != "" {
			addRoot(anc)
		}
		if !isDir(norm) {
			continue
		}
		addRoot(norm)
		entries, err := os.ReadDir(norm)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			lower := strings.ToLower(e.Name())
			if strings.HasPrefix(lower, "spb") || strings.HasPrefix(lower, "orcad") {
				addRoot(filepath.Join(norm, e.Name()))
			}
		}
	}

	var installs []CadenceInstallation
	for _, r := range rootMap {
		if inst, ok := buildCadenceInstallation(r, sysDefaultRoot); ok {
			installs = append(installs, inst)
		}
	}
	sort.Slice(installs, func(i, j int) bool {
		si := versionScoreFromPath(installs[i].Version)
		sj := versionScoreFromPath(installs[j].Version)
		if si != sj {
			return si > sj
		}
		return strings.ToLower(installs[i].Root) < strings.ToLower(installs[j].Root)
	})
	return installs
}

// Detect searches Windows Registry, environment variables, PATH, and drive roots (C:-H:)
// for Cadence SPB 16.6-25.1+ installations, Capture capAutoLoad directories, and Allegro pcbenv directories.
func Detect() DetectedEnv {
	var env DetectedEnv
	seenCapUser := map[string]bool{}
	seenCapSys := map[string]bool{}
	seenPcbEnv := map[string]bool{}
	seenSysIlInit := map[string]bool{}

	addCapUser := func(p string) {
		p = normalizeWinPath(p)
		if p == "" {
			return
		}
		k := strings.ToLower(p)
		if !seenCapUser[k] {
			seenCapUser[k] = true
			env.CaptureUserAutoLoadDirs = append(env.CaptureUserAutoLoadDirs, p)
		}
	}
	addCapSys := func(p string) {
		p = normalizeWinPath(p)
		if p == "" {
			return
		}
		k := strings.ToLower(p)
		if !seenCapSys[k] {
			seenCapSys[k] = true
			env.CaptureSysAutoLoadDirs = append(env.CaptureSysAutoLoadDirs, p)
		}
	}
	addPcbEnv := func(p string) {
		p = normalizeWinPath(p)
		if p == "" {
			return
		}
		k := strings.ToLower(p)
		if !seenPcbEnv[k] {
			seenPcbEnv[k] = true
			env.AllegroPcbEnvDirs = append(env.AllegroPcbEnvDirs, p)
		}
	}
	addSysIlInit := func(p string) {
		p = normalizeWinPath(p)
		if p == "" {
			return
		}
		k := strings.ToLower(p)
		if !seenSysIlInit[k] {
			seenSysIlInit[k] = true
			env.AllegroSysIlInitPaths = append(env.AllegroSysIlInitPaths, p)
		}
	}

	// 1. Discover all Cadence SPB installations across Env, PATH, Common Roots (C:-H:), and Registry
	sysDefaultRoot := ""
	if cds := normalizeWinPath(os.Getenv("CDSROOT")); cds != "" {
		if anc := cadenceInstallRootFromPath(cds); anc != "" {
			sysDefaultRoot = anc
		} else if isDir(cds) {
			sysDefaultRoot = cds
		}
	}

	var candidateRoots []string
	candidateRoots = append(candidateRoots, collectEnvCadenceRoots()...)
	candidateRoots = append(candidateRoots, collectCommonCadenceRoots()...)
	candidateRoots = append(candidateRoots, queryCadenceRegistryRoots()...)
	env.Installations = discoverInstallationsFromRoots(candidateRoots, sysDefaultRoot)

	// 2. Collect Capture system capAutoLoad & Allegro SPB_Data/pcbenv from discovered installations
	for _, inst := range env.Installations {
		for _, rel := range []string{
			filepath.Join("tools", "capture", "tclscripts", "capAutoLoad"),
			filepath.Join("tclscripts", "capAutoLoad"),
		} {
			cand := filepath.Join(inst.Root, rel)
			if isDir(cand) {
				addCapSys(cand)
			}
		}
		if isDir(filepath.Join(inst.Root, "pcbenv")) {
			addPcbEnv(filepath.Join(inst.Root, "pcbenv"))
		}
		parentSpbData := filepath.Join(filepath.Dir(inst.Root), "SPB_Data")
		if isDir(filepath.Join(parentSpbData, "pcbenv")) {
			addPcbEnv(filepath.Join(parentSpbData, "pcbenv"))
		}
		scanOrCADUserDir(filepath.Join(parentSpbData, "cdssetup", "OrCAD_Capture"), addCapUser)

		for _, rel := range [][]string{
			{"share", "local", "pcb", "skill", "allegro.ilinit"},
			{"share", "pcb", "skill", "allegro.ilinit"},
			{"share", "local", "pcb", "text", "allegro.ilinit"},
			{"share", "pcb", "text", "allegro.ilinit"},
		} {
			ilCand := filepath.Join(append([]string{inst.Root}, rel...)...)
			if isFile(ilCand) {
				addSysIlInit(ilCand)
			}
		}
	}

	// 3. Environment variables for user pcbenv and OrCAD_Capture cdssetup
	for _, ev := range []string{"HOME", "USERPROFILE", "CDSHOME", "CDSROOT", "CDS_SITE", "ALLEGRO_SITE"} {
		if v := normalizeWinPath(os.Getenv(ev)); v != "" {
			if strings.EqualFold(filepath.Base(v), "pcbenv") && isDir(v) {
				addPcbEnv(v)
			} else if isDir(filepath.Join(v, "pcbenv")) {
				addPcbEnv(filepath.Join(v, "pcbenv"))
			}
			scanOrCADUserDir(filepath.Join(v, "cdssetup", "OrCAD_Capture"), addCapUser)
		}
	}
	if v := normalizeWinPath(os.Getenv("ALLEGRO_PCBENV")); v != "" && isDir(v) {
		addPcbEnv(v)
	}

	// 4. Common Windows Cadence & SPB_Data directories across C:-H:
	for _, root := range collectCommonCadenceRoots() {
		if isDir(filepath.Join(root, "pcbenv")) {
			addPcbEnv(filepath.Join(root, "pcbenv"))
		}
		scanOrCADUserDir(filepath.Join(root, "cdssetup", "OrCAD_Capture"), addCapUser)
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			sub := filepath.Join(root, e.Name())
			if isDir(filepath.Join(sub, "pcbenv")) {
				addPcbEnv(filepath.Join(sub, "pcbenv"))
			}
			scanOrCADUserDir(filepath.Join(sub, "cdssetup", "OrCAD_Capture"), addCapUser)
			capSys := filepath.Join(sub, "tools", "capture", "tclscripts", "capAutoLoad")
			if isDir(capSys) {
				addCapSys(capSys)
			}
		}
	}

	sort.Strings(env.CaptureUserAutoLoadDirs)
	sort.Strings(env.CaptureSysAutoLoadDirs)
	sort.Strings(env.AllegroPcbEnvDirs)
	sort.Strings(env.AllegroSysIlInitPaths)
	return env
}

// CheckStatus inspects detected Cadence directories to report which hooks are installed vs missing.
func CheckStatus(env DetectedEnv) InstallStatus {
	var st InstallStatus
	allCap := append(append([]string{}, env.CaptureUserAutoLoadDirs...), env.CaptureSysAutoLoadDirs...)
	for _, dir := range allCap {
		stub := filepath.Join(dir, captureStubName)
		if isFile(stub) {
			st.CaptureConfigured = append(st.CaptureConfigured, stub)
		} else {
			st.CaptureMissing = append(st.CaptureMissing, dir)
		}
	}
	for _, pcbEnv := range env.AllegroPcbEnvDirs {
		ilinit := filepath.Join(pcbEnv, "allegro.ilinit")
		if HasManagedIlInitBlock(ilinit) {
			st.AllegroConfigured = append(st.AllegroConfigured, ilinit)
		} else {
			st.AllegroMissing = append(st.AllegroMissing, ilinit)
		}
	}
	return st
}

// HasManagedIlInitBlock reports whether ilinitPath contains the boomflow-cadence-mcp loader block.
func HasManagedIlInitBlock(ilinitPath string) bool {
	raw, err := os.ReadFile(ilinitPath)
	if err != nil {
		return false
	}
	s := string(raw)
	return strings.Contains(s, ilinitBeginMarker) && strings.Contains(s, ilinitEndMarker)
}

func scanOrCADUserDir(orcadRoot string, add func(string)) {
	if !isDir(orcadRoot) {
		return
	}
	entries, err := os.ReadDir(orcadRoot)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() {
			// e.g. SPB_Data/cdssetup/OrCAD_Capture/17.2.0/tclscripts/capAutoLoad
			add(filepath.Join(orcadRoot, e.Name(), "tclscripts", "capAutoLoad"))
		}
	}
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

func isFile(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}

// Install extracts embedded bridge scripts, copies the executable into the managed bin dir,
// and wires up Capture capAutoLoad + Allegro allegro.ilinit cleanly across SPB 16.6-25.1+.
func Install(includeSystemCaptureDir bool) (InstallResult, error) {
	var res InstallResult

	binDir := protocol.BinDir()
	bridgesDir := protocol.BridgesDir()
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return res, err
	}
	if err := os.MkdirAll(bridgesDir, 0o755); err != nil {
		return res, err
	}

	// 1. Copy current executable into managed bin dir (unless already running from there).
	// Uses .old rename fallback so upgrading succeeds even while an MCP client holds the old .exe open on Windows.
	exePath, err := os.Executable()
	if err != nil {
		return res, err
	}
	exePath, _ = filepath.Abs(exePath)
	managedBin := filepath.Join(binDir, filepath.Base(exePath))
	if !strings.EqualFold(filepath.Clean(exePath), filepath.Clean(managedBin)) {
		if err := updater.ReplaceExecutable(managedBin, exePath); err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("could not copy binary to %s (using current path): %v", managedBin, err))
			managedBin = exePath
		}
	}
	res.BinaryPath = managedBin

	// 2. Write embedded universal bridge scripts
	capBridgePath := filepath.Join(bridgesDir, "capture_mcp_bridge.tcl")
	if err := os.WriteFile(capBridgePath, []byte(assets.CaptureBridgeTCL), 0o644); err != nil {
		return res, err
	}
	res.CaptureBridge = capBridgePath

	algBridgePath := filepath.Join(bridgesDir, "allegro_mcp_bridge.il")
	if err := os.WriteFile(algBridgePath, []byte(assets.AllegroBridgeSKILL), 0o644); err != nil {
		return res, err
	}
	res.AllegroBridge = algBridgePath

	// 3. Auto-detect Cadence folders (SPB 16.6 - 25.1+) and install autoload stubs
	env := Detect()
	res.Installations = env.Installations

	// Pure ASCII stub compatible with both Tcl 8.4 (SPB 16.6) and Tcl 8.6 (SPB 17.2+)
	stubContent := fmt.Sprintf("# Auto-generated by boomflow-cadence-mcp install\nif {[file exists {%s}]} {\n    source {%s}\n}\n",
		filepath.ToSlash(capBridgePath), filepath.ToSlash(capBridgePath))

	targetCapDirs := append([]string{}, env.CaptureUserAutoLoadDirs...)
	hasLegacy166 := false
	for _, inst := range env.Installations {
		if inst.IsLegacy166 {
			hasLegacy166 = true
			break
		}
	}
	// SPB 16.6 typically loads from <root>/tools/capture/tclscripts/capAutoLoad directly,
	// so include system capAutoLoad when requested, when no user dir exists, or for 16.6 installs.
	if includeSystemCaptureDir || len(targetCapDirs) == 0 {
		targetCapDirs = append(targetCapDirs, env.CaptureSysAutoLoadDirs...)
	} else if hasLegacy166 {
		for _, d := range env.CaptureSysAutoLoadDirs {
			if score := versionScoreFromPath(d); score > 0 && score <= 1606 {
				targetCapDirs = append(targetCapDirs, d)
			}
		}
	}

	seenTarget := map[string]bool{}
	for _, dir := range targetCapDirs {
		k := strings.ToLower(dir)
		if seenTarget[k] {
			continue
		}
		seenTarget[k] = true
		if err := os.MkdirAll(dir, 0o755); err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("skip Capture autoload %s: %v", dir, err))
			continue
		}
		stubFile := filepath.Join(dir, captureStubName)
		if err := os.WriteFile(stubFile, []byte(stubContent), 0o644); err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("skip Capture autoload %s: %v", stubFile, err))
			continue
		}
		res.CaptureAutoLoads = append(res.CaptureAutoLoads, stubFile)
	}

	targetIlInits := make([]string, 0, len(env.AllegroPcbEnvDirs))
	for _, pcbEnv := range env.AllegroPcbEnvDirs {
		targetIlInits = append(targetIlInits, filepath.Join(pcbEnv, "allegro.ilinit"))
	}
	if len(targetIlInits) == 0 && len(env.AllegroSysIlInitPaths) > 0 {
		targetIlInits = append(targetIlInits, env.AllegroSysIlInitPaths...)
	}
	for _, ilinit := range targetIlInits {
		if err := PatchAllegroIlInit(ilinit, managedBin, algBridgePath); err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("skip Allegro ilinit %s: %v", ilinit, err))
			continue
		}
		res.AllegroIlInits = append(res.AllegroIlInits, ilinit)
	}

	return res, nil
}

// Uninstall removes installed Capture autoload stubs and the marked block in allegro.ilinit.
func Uninstall() ([]string, []string) {
	var removed []string
	var warnings []string
	env := Detect()

	allCapDirs := append(append([]string{}, env.CaptureUserAutoLoadDirs...), env.CaptureSysAutoLoadDirs...)
	for _, dir := range allCapDirs {
		stub := filepath.Join(dir, captureStubName)
		if _, err := os.Stat(stub); err == nil {
			if err := os.Remove(stub); err != nil {
				warnings = append(warnings, fmt.Sprintf("failed to remove %s: %v", stub, err))
			} else {
				removed = append(removed, stub)
			}
		}
	}

	ilInitCandidates := make([]string, 0, len(env.AllegroPcbEnvDirs)+len(env.AllegroSysIlInitPaths))
	for _, pcbEnv := range env.AllegroPcbEnvDirs {
		ilInitCandidates = append(ilInitCandidates, filepath.Join(pcbEnv, "allegro.ilinit"))
	}
	ilInitCandidates = append(ilInitCandidates, env.AllegroSysIlInitPaths...)

	seenIl := map[string]bool{}
	for _, ilinit := range ilInitCandidates {
		k := strings.ToLower(ilinit)
		if seenIl[k] {
			continue
		}
		seenIl[k] = true
		changed, err := UnpatchAllegroIlInit(ilinit)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("failed to unpatch %s: %v", ilinit, err))
		} else if changed {
			removed = append(removed, ilinit+" (removed boomflow-cadence-mcp block)")
		}
	}

	return removed, warnings
}

// PatchAllegroIlInit idempotently inserts or updates the boomflow-cadence-mcp loader block.
func PatchAllegroIlInit(ilinitPath, binPath, bridgeSkillPath string) error {
	existing := ""
	if raw, err := os.ReadFile(ilinitPath); err == nil {
		existing = string(raw)
	}

	cleaned := stripMarkedBlock(existing)
	block := fmt.Sprintf("%s\nbfmcp_binary_path = %q\nwhen(isFile(%q) load(%q))\n%s\n",
		ilinitBeginMarker,
		filepath.ToSlash(binPath),
		filepath.ToSlash(bridgeSkillPath),
		filepath.ToSlash(bridgeSkillPath),
		ilinitEndMarker,
	)

	var next string
	if strings.TrimSpace(cleaned) == "" {
		next = block
	} else {
		next = strings.TrimRight(cleaned, "\r\n") + "\n\n" + block
	}
	if err := os.MkdirAll(filepath.Dir(ilinitPath), 0o755); err != nil {
		return err
	}
	return os.WriteFile(ilinitPath, []byte(next), 0o644)
}

// UnpatchAllegroIlInit removes the boomflow-cadence-mcp loader block if present.
func UnpatchAllegroIlInit(ilinitPath string) (bool, error) {
	raw, err := os.ReadFile(ilinitPath)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	orig := string(raw)
	cleaned := stripMarkedBlock(orig)
	if cleaned == orig {
		return false, nil
	}
	return true, os.WriteFile(ilinitPath, []byte(cleaned), 0o644)
}

func stripMarkedBlock(content string) string {
	start := strings.Index(content, ilinitBeginMarker)
	if start < 0 {
		return content
	}
	end := strings.Index(content[start:], ilinitEndMarker)
	if end < 0 {
		return content
	}
	afterIdx := start + end + len(ilinitEndMarker)
	for afterIdx < len(content) && (content[afterIdx] == '\r' || content[afterIdx] == '\n') {
		afterIdx++
	}
	before := strings.TrimRight(content[:start], "\r\n")
	after := content[afterIdx:]
	if before == "" {
		return after
	}
	if after == "" {
		return before + "\n"
	}
	return before + "\n\n" + after
}

// ClientConfigJSON renders a ready-to-paste MCP server entry for Claude Desktop / Cursor / Antigravity / Codex.
func ClientConfigJSON(binaryPath string) string {
	escaped := strings.ReplaceAll(binaryPath, `\`, `\\`)
	return fmt.Sprintf(`{
  "mcpServers": {
    "boomflow-cadence": {
      "command": "%s",
      "args": ["serve"]
    }
  }
}`, escaped)
}
