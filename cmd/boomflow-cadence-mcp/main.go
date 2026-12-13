package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/boooomkoko/boomflow-cadence-mcp/internal/installer"
	"github.com/boooomkoko/boomflow-cadence-mcp/internal/mcp"
	"github.com/boooomkoko/boomflow-cadence-mcp/internal/protocol"
	"github.com/boooomkoko/boomflow-cadence-mcp/internal/relay"
	"github.com/boooomkoko/boomflow-cadence-mcp/internal/updater"
)

func main() {
	updater.CleanupOldBinaries()

	args := os.Args[1:]
	cmd := "serve"
	subArgs := args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd = strings.ToLower(args[0])
		subArgs = args[1:]
	}

	switch cmd {
	case "serve":
		runServe(subArgs)
	case "relay":
		runRelay(subArgs)
	case "install":
		runInstall(subArgs)
	case "uninstall":
		runUninstall()
	case "update", "upgrade":
		runUpdate(subArgs)
	case "list":
		runList(subArgs)
	case "doctor":
		runDoctor()
	case "version", "-v", "--version":
		runVersion()
	case "help", "-h", "--help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "Unknown subcommand: %s\n\n", cmd)
		printUsage()
		os.Exit(2)
	}
}

func printUsage() {
	fmt.Fprintf(os.Stderr, `boomflow-cadence-mcp %s — Universal MCP Server for Cadence OrCAD Capture & Allegro PCB

Usage:
  boomflow-cadence-mcp [serve] [--readonly]     Run the MCP stdio server (default)
  boomflow-cadence-mcp install [--system]       Auto-install Capture & Allegro universal bridges
  boomflow-cadence-mcp update [--check|--force] Check or self-update binary & Cadence bridges (SHA-256 verified)
  boomflow-cadence-mcp uninstall                Remove installed Cadence autoload hooks
  boomflow-cadence-mcp list [--json]            List running OrCAD Capture / Allegro instances
  boomflow-cadence-mcp doctor                   Check Cadence environment, bridges, updates & MCP config
  boomflow-cadence-mcp relay [flags]            Internal IPC<->TCP relay spawned by Allegro SKILL
  boomflow-cadence-mcp version                  Print version information
`, protocol.Version)
}

func runServe(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	readOnly := fs.Bool("readonly", false, "Disable mutating tools (eval, run_script, save); allow inspect & backup only")
	_ = fs.Parse(args)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := mcp.NewServer(mcp.Options{
		ReadOnly: *readOnly,
		In:       os.Stdin,
		Out:      os.Stdout,
		ErrOut:   os.Stderr,
	})
	if err := srv.ServeStdio(ctx); err != nil && ctx.Err() == nil {
		fmt.Fprintf(os.Stderr, "boomflow-cadence-mcp serve error: %v\n", err)
		os.Exit(1)
	}
}

func runRelay(args []string) {
	fs := flag.NewFlagSet("relay", flag.ExitOnError)
	app := fs.String("app", "allegro", "EDA application name")
	design := fs.String("design", "unnamed.brd", "Initial open design path")
	cadVer := fs.String("cadence-version", "", "Cadence version string")
	bridgeVer := fs.String("bridge-version", protocol.Version, "Allegro SKILL bridge script version")
	portStart := fs.Int("port-start", 18350, "Start of local loopback port pool")
	portEnd := fs.Int("port-end", 18369, "End of local loopback port pool")
	_ = fs.Parse(args)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	r := relay.New(relay.Options{
		App:            *app,
		DesignPath:     *design,
		CadenceVersion: *cadVer,
		BridgeVersion:  *bridgeVer,
		PortStart:      *portStart,
		PortEnd:        *portEnd,
		In:             os.Stdin,
		Out:            os.Stdout,
		ErrOut:         os.Stderr,
	})
	if err := r.Run(ctx); err != nil && ctx.Err() == nil {
		fmt.Fprintf(os.Stderr, "boomflow-cadence-mcp relay error: %v\n", err)
		os.Exit(1)
	}
}

func runInstall(args []string) {
	fs := flag.NewFlagSet("install", flag.ExitOnError)
	includeSys := fs.Bool("system", false, "Also write autoload stub into Cadence SPB installation capAutoLoad directories")
	_ = fs.Parse(args)

	res, err := installer.Install(*includeSys)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Install failed: %v\n", err)
		os.Exit(1)
	}

	fmt.Println("boomflow-cadence-mcp installed successfully!")
	fmt.Printf("  Binary        : %s\n", res.BinaryPath)
	fmt.Printf("  Capture bridge: %s\n", res.CaptureBridge)
	fmt.Printf("  Allegro bridge: %s\n", res.AllegroBridge)

	if len(res.Installations) > 0 {
		fmt.Println("\nDetected Cadence SPB / OrCAD installation(s):")
		for _, inst := range res.Installations {
			tags := ""
			if inst.IsSystemDefault {
				tags += " [CDSROOT]"
			}
			if inst.IsLegacy166 {
				tags += " [SPB 16.6 / Tcl 8.4]"
			}
			fmt.Printf("  - %s: %s%s\n", inst.Version, inst.Root, tags)
		}
	}

	if len(res.CaptureAutoLoads) > 0 {
		fmt.Println("\nInstalled OrCAD Capture autoload hook(s):")
		for _, p := range res.CaptureAutoLoads {
			fmt.Printf("  - %s\n", p)
		}
	} else {
		fmt.Println("\nNo OrCAD Capture capAutoLoad folder detected automatically.")
		fmt.Printf("  Manual load in Capture Command Window: source {%s}\n", filepath.ToSlash(res.CaptureBridge))
	}

	if len(res.AllegroIlInits) > 0 {
		fmt.Println("\nUpdated Allegro allegro.ilinit file(s):")
		for _, p := range res.AllegroIlInits {
			fmt.Printf("  - %s\n", p)
		}
	} else {
		fmt.Println("\nNo Allegro pcbenv folder detected automatically.")
		fmt.Printf("  Manual load in Allegro Command Window: load(\"%s\")\n", filepath.ToSlash(res.AllegroBridge))
	}

	if len(res.Warnings) > 0 {
		fmt.Println("\nWarnings:")
		for _, w := range res.Warnings {
			fmt.Printf("  ! %s\n", w)
		}
	}

	fmt.Println("\nAdd this to your MCP client config (Claude Desktop / Cursor / Antigravity / Windsurf / Codex):")
	fmt.Println(installer.ClientConfigJSON(res.BinaryPath))
}

func runUninstall() {
	removed, warnings := installer.Uninstall()
	if len(removed) == 0 {
		fmt.Println("No installed boomflow-cadence-mcp autoload hooks were found.")
	} else {
		fmt.Println("Removed boomflow-cadence-mcp hooks:")
		for _, r := range removed {
			fmt.Printf("  - %s\n", r)
		}
	}
	for _, w := range warnings {
		fmt.Printf("  ! %s\n", w)
	}
}

func runList(args []string) {
	fs := flag.NewFlagSet("list", flag.ExitOnError)
	asJSON := fs.Bool("json", false, "Output JSON")
	app := fs.String("app", "", "Filter by app: capture or allegro")
	_ = fs.Parse(args)

	instances, err := protocol.ListInstances(context.Background(), *app, true, true)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error listing instances: %v\n", err)
		os.Exit(1)
	}

	pub := make([]protocol.PublicInstance, 0, len(instances))
	for _, inst := range instances {
		pub = append(pub, inst.Public())
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(pub)
		return
	}

	if len(pub) == 0 {
		fmt.Println("No live OrCAD Capture or Allegro PCB bridge instances found.")
		fmt.Printf("Registry directory: %s\n", protocol.InstancesDir())
		return
	}
	for _, inst := range pub {
		fmt.Printf("[%s] id=%s addr=%s:%d pid=%d auth=%s latency=%dms designs=%v\n",
			inst.App, inst.InstanceID, inst.Host, inst.Port, inst.PID, inst.Auth, inst.LatencyMs, inst.Designs)
	}
}

func runDoctor() {
	fmt.Printf("boomflow-cadence-mcp %s (protocol v%s)\n", protocol.Version, protocol.ProtocolVersion)
	fmt.Printf("Home dir     : %s\n", protocol.HomeDir())
	fmt.Printf("Instances dir: %s\n", protocol.InstancesDir())
	fmt.Printf("Bridges dir  : %s\n", protocol.BridgesDir())

	env := installer.Detect()
	fmt.Println("\nDetected Cadence SPB / OrCAD installations:")
	if len(env.Installations) == 0 {
		fmt.Println("  (none detected via Registry / Env / PATH / C:-H:)")
	}
	for _, inst := range env.Installations {
		tags := ""
		if inst.IsSystemDefault {
			tags += " [CDSROOT]"
		}
		if inst.IsLegacy166 {
			tags += " [16.6 / Tcl 8.4]"
		}
		fmt.Printf("  - %s: %s (allegro=%v, capture=%v)%s\n",
			inst.Version, inst.Root, inst.AllegroExe != "", inst.CaptureExe != "", tags)
	}
	fmt.Println("\nDetected Cadence directories:")
	fmt.Printf("  Capture user capAutoLoad : %v\n", env.CaptureUserAutoLoadDirs)
	fmt.Printf("  Capture SPB capAutoLoad  : %v\n", env.CaptureSysAutoLoadDirs)
	fmt.Printf("  Allegro pcbenv           : %v\n", env.AllegroPcbEnvDirs)
	if len(env.AllegroSysIlInitPaths) > 0 {
		fmt.Printf("  Allegro system ilinit    : %v\n", env.AllegroSysIlInitPaths)
	}

	hookStatus := installer.CheckStatus(env)
	fmt.Printf("\nBridge hook status: Capture configured=%d, Allegro configured=%d\n",
		len(hookStatus.CaptureConfigured), len(hookStatus.AllegroConfigured))

	instances, _ := protocol.ListInstances(context.Background(), "", true, false)
	fmt.Printf("\nLive bridge instances: %d\n", len(instances))
	for _, inst := range instances {
		fmt.Printf("  - [%s] %s:%d pid=%d bridge=v%s latency=%dms designs=%v\n",
			inst.App, inst.Host, inst.Port, inst.PID, inst.BridgeVersion, inst.LatencyMs, inst.Designs)
		if inst.BridgeVersion != "" && updater.CompareVersions(protocol.Version, inst.BridgeVersion) > 0 {
			if strings.EqualFold(inst.App, "capture") {
				fmt.Printf("    ! Capture bridge v%s is older than binary v%s -- run 'boomflow-cadence-mcp install' and re-source capture_mcp_bridge.tcl\n",
					inst.BridgeVersion, protocol.Version)
			} else if strings.EqualFold(inst.App, "allegro") {
				fmt.Printf("    ! Allegro bridge v%s is older than binary v%s -- run 'boomflow-cadence-mcp install' and run 'bfmcp_restart' (or reload allegro_mcp_bridge.il)\n",
					inst.BridgeVersion, protocol.Version)
			}
		}
	}

	if !updater.IsDisabled() {
		chkCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		chk, err := updater.CheckForUpdate(chkCtx, "", false, &http.Client{Timeout: 3 * time.Second})
		cancel()
		if err == nil && chk != nil {
			if chk.UpdateAvailable {
				fmt.Printf("\nUpdate available: v%s -> v%s\n", chk.CurrentVersion, chk.LatestVersion)
				fmt.Printf("  Release notes : %s\n", chk.ReleaseURL)
				fmt.Println("  Upgrade       : boomflow-cadence-mcp update")
			} else {
				fmt.Printf("\nVersion check: up to date (v%s)\n", chk.CurrentVersion)
			}
		}
	}

	exePath, _ := os.Executable()
	fmt.Println("\nSample MCP client config:")
	fmt.Println(installer.ClientConfigJSON(exePath))
}

func runVersion() {
	fmt.Printf("boomflow-cadence-mcp %s (protocol v%s)\n", protocol.Version, protocol.ProtocolVersion)
	if !updater.IsDisabled() {
		if chk := updater.ReadCachedCheck(updater.CacheTTL); chk != nil && chk.UpdateAvailable {
			fmt.Printf("Update available: v%s -> v%s (run 'boomflow-cadence-mcp update')\n", chk.CurrentVersion, chk.LatestVersion)
		}
	}
}

func runUpdate(args []string) {
	fs := flag.NewFlagSet("update", flag.ExitOnError)
	checkOnly := fs.Bool("check", false, "Only check for updates without downloading or modifying files")
	force := fs.Bool("force", false, "Re-download and reinstall even if already on the latest version")
	targetVer := fs.String("version", "", "Install a specific release tag (e.g. v0.2.0)")
	noReload := fs.Bool("no-reload", false, "Skip auto-reloading running OrCAD Capture bridge instances")
	asJSON := fs.Bool("json", false, "Output result as JSON")
	_ = fs.Parse(args)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if *checkOnly && strings.TrimSpace(*targetVer) == "" {
		chkCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		chk, err := updater.CheckForUpdate(chkCtx, "", true, &http.Client{Timeout: 15 * time.Second})
		if err != nil {
			fmt.Fprintf(os.Stderr, "Update check failed: %v\n", err)
			os.Exit(1)
		}
		if *asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(chk)
			return
		}
		if chk.UpdateAvailable {
			fmt.Printf("Update available: v%s -> v%s\n", chk.CurrentVersion, chk.LatestVersion)
			fmt.Printf("  Release : %s\n", chk.ReleaseURL)
			fmt.Println("  Upgrade : boomflow-cadence-mcp update")
		} else {
			fmt.Printf("Already up to date (v%s; latest is v%s).\n", chk.CurrentVersion, chk.LatestVersion)
		}
		return
	}

	progressOut := os.Stdout
	if *asJSON {
		progressOut = os.Stderr
	}
	res, err := updater.SelfUpdate(ctx, updater.UpdateOptions{
		TargetVersion: *targetVer,
		Force:         *force,
		DryRun:        *checkOnly,
		SkipHotReload: *noReload,
		Out:           progressOut,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Update failed: %v\n", err)
		os.Exit(1)
	}
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(res)
		return
	}
	if !res.Updated {
		if *checkOnly {
			fmt.Printf("Dry-run: update available v%s -> v%s (%s)\n", res.PreviousVersion, res.NewVersion, res.ReleaseURL)
		} else {
			fmt.Printf("Already up to date (v%s; latest is v%s). Pass --force to reinstall.\n", res.PreviousVersion, res.NewVersion)
		}
		return
	}

	fmt.Printf("\nUpdated boomflow-cadence-mcp: v%s -> v%s\n", res.PreviousVersion, res.NewVersion)
	fmt.Printf("  Release : %s\n", res.ReleaseURL)
	fmt.Printf("  SHA-256 : %s\n", res.SHA256)
	for _, p := range res.ReplacedPaths {
		fmt.Printf("  Binary  : %s\n", p)
	}
	if len(res.HotReloaded) > 0 {
		fmt.Println("  Hot-reloaded running Capture bridge(s):")
		for _, h := range res.HotReloaded {
			fmt.Printf("    - %s\n", h)
		}
	}
	for _, w := range res.Warnings {
		fmt.Printf("  ! %s\n", w)
	}
	fmt.Println("\nRestart/reload your MCP client (Claude / Cursor / Antigravity / Windsurf) to activate the new MCP server binary.")
}
