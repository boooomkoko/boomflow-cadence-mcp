package installer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPatchAndUnpatchAllegroIlInitIdempotent(t *testing.T) {
	tmp := t.TempDir()
	ilinit := filepath.Join(tmp, "allegro.ilinit")
	initial := "; existing user script\nload(\"C:/mytools/custom.il\")\n"
	if err := os.WriteFile(ilinit, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := PatchAllegroIlInit(ilinit, `C:\Users\demo\boomflow-cadence-mcp.exe`, `C:\Users\demo\allegro_mcp_bridge.il`); err != nil {
		t.Fatal(err)
	}
	if !HasManagedIlInitBlock(ilinit) {
		t.Fatalf("expected HasManagedIlInitBlock to be true after patch")
	}
	// Patch twice to verify idempotency (only one marked block)
	if err := PatchAllegroIlInit(ilinit, `C:\Users\demo\boomflow-cadence-mcp.exe`, `C:\Users\demo\allegro_mcp_bridge.il`); err != nil {
		t.Fatal(err)
	}
	patched, _ := os.ReadFile(ilinit)
	s := string(patched)
	if strings.Count(s, ilinitBeginMarker) != 1 || strings.Count(s, ilinitEndMarker) != 1 {
		t.Fatalf("expected exactly 1 marker block, got:\n%s", s)
	}
	if !strings.Contains(s, `load("C:/mytools/custom.il")`) {
		t.Fatalf("existing user script was lost:\n%s", s)
	}

	changed, err := UnpatchAllegroIlInit(ilinit)
	if err != nil || !changed {
		t.Fatalf("UnpatchAllegroIlInit failed: changed=%v err=%v", changed, err)
	}
	if HasManagedIlInitBlock(ilinit) {
		t.Fatalf("expected HasManagedIlInitBlock to be false after unpatch")
	}
	restored, _ := os.ReadFile(ilinit)
	if strings.Contains(string(restored), ilinitBeginMarker) {
		t.Fatalf("marker block still present:\n%s", string(restored))
	}
	if !strings.Contains(string(restored), `load("C:/mytools/custom.il")`) {
		t.Fatalf("existing user script lost after unpatch:\n%s", string(restored))
	}
}

func TestVersionScoreAndMultiVersionDiscovery(t *testing.T) {
	if got := versionScoreFromPath(`C:\Cadence\SPB_16.6\tools\bin\allegro.exe`); got != 1606 {
		t.Fatalf("SPB_16.6 score = %d, want 1606", got)
	}
	if got := versionScoreFromPath(`D:\OrCAD\OrCAD_16.6_Lite`); got != 1606 {
		t.Fatalf("OrCAD_16.6_Lite score = %d, want 1606", got)
	}
	if got := versionScoreFromPath(`C:\Cadence\SPB_24.1`); got != 2401 {
		t.Fatalf("SPB_24.1 score = %d, want 2401", got)
	}
	if got := normalizeWinPath(`\\?\C:\Cadence\SPB_17.2\`); !strings.HasSuffix(got, `Cadence\SPB_17.2`) && !strings.HasSuffix(got, `Cadence/SPB_17.2`) {
		t.Fatalf("extended path prefix not stripped cleanly: %q", got)
	}

	root := t.TempDir()
	spb166 := filepath.Join(root, "SPB_16.6")
	spb231 := filepath.Join(root, "SPB_23.1")
	_ = os.MkdirAll(filepath.Join(spb166, "tools", "capture"), 0o755)
	_ = os.MkdirAll(filepath.Join(spb166, "tools", "bin"), 0o755)
	_ = os.WriteFile(filepath.Join(spb166, "tools", "capture", "capture.exe"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(spb166, "tools", "bin", "allegro.exe"), []byte("x"), 0o644)

	_ = os.MkdirAll(filepath.Join(spb231, "tools", "bin"), 0o755)
	_ = os.WriteFile(filepath.Join(spb231, "tools", "bin", "allegro.exe"), []byte("x"), 0o644)

	installs := discoverInstallationsFromRoots([]string{root}, spb166)
	if len(installs) != 2 {
		t.Fatalf("expected 2 installations, got %d: %+v", len(installs), installs)
	}
	// Sorted descending by version: 23.1 first, then 16.6
	if installs[0].Version != "SPB_23.1" || installs[0].IsLegacy166 {
		t.Fatalf("unexpected first installation: %+v", installs[0])
	}
	if installs[1].Version != "SPB_16.6" || !installs[1].IsLegacy166 || !installs[1].IsSystemDefault {
		t.Fatalf("unexpected second installation: %+v", installs[1])
	}
}
