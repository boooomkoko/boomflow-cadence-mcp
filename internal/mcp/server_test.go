package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	assets "github.com/boooomkoko/boomflow-cadence-mcp"
	"github.com/boooomkoko/boomflow-cadence-mcp/internal/protocol"
	"github.com/boooomkoko/boomflow-cadence-mcp/internal/updater"
)

func TestMCPServerInitializeToolsResourcesAndReadOnlyGuard(t *testing.T) {
	home := t.TempDir()
	t.Setenv("BOOMFLOW_CADENCE_MCP_HOME", home)

	// Start a mock Capture bridge
	token, _ := protocol.RandomHex(32)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				ch := "abcdef0123456789abcdef0123456789"
				_, _ = c.Write([]byte(`{"challenge":"` + ch + `","auth":"hmac-sha256","app":"capture","protocol":"1"}` + "\n"))
				r := bufio.NewReader(c)
				line, err := r.ReadString('\n')
				if err != nil {
					return
				}
				var req struct {
					ID      string `json:"id"`
					Command string `json:"command"`
					HMAC    string `json:"hmac"`
				}
				_ = json.Unmarshal([]byte(line), &req)
				if req.HMAC != protocol.ComputeHMAC(token, ch) {
					_, _ = c.Write([]byte(`{"id":"` + req.ID + `","status":"ERROR","error":"AUTH_FAILED","message":"denied"}` + "\n"))
					return
				}
				switch req.Command {
				case "ping":
					_, _ = c.Write([]byte(`{"id":"` + req.ID + `","status":"OK","result":{"pong":true,"bridgeVersion":"0.1.0","designs":["D:\\Mock\\DEMO.DSN"]}}` + "\n"))
				case "inspect":
					_, _ = c.Write([]byte(`{"id":"` + req.ID + `","status":"OK","result":{"scope":"designs","designs":[{"name":"D:\\Mock\\DEMO.DSN","isModified":false,"rootSchematic":"SCHEMATIC1"}]}}` + "\n"))
				case "locate":
					_, _ = c.Write([]byte(`{"id":"` + req.ID + `","status":"OK","result":{"located":true,"mode":"part","ref":"U1","page":"PAGE1"}}` + "\n"))
				}
			}(conn)
		}
	}()

	_, err = protocol.WriteInstanceFile(protocol.InstanceInfo{
		App:        "capture",
		PID:        9999,
		Port:       port,
		Host:       "127.0.0.1",
		InstanceID: "capture-9999-mock",
		Token:      token,
		Auth:       "hmac-sha256",
		UpdatedAt:  time.Now().Unix(),
	})
	if err != nil {
		t.Fatal(err)
	}

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"resources/read","params":{"uri":"cadence://docs/capture-dbo-guide"}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"cadence_list_instances","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"capture_eval_tcl","arguments":{"code":"puts hi"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"capture_inspect","arguments":{"scope":"designs"}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"capture_locate","arguments":{"ref":"U1"}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"capture_batch_edit","arguments":{"action":"nc_mark"}}}`,
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"allegro_board_ops","arguments":{"action":"quick_grid","grid_value":5,"grid_unit":"mil"}}}`,
	}, "\n") + "\n"

	// Seed a fresh update cache so cadence_list_instances surfaces updateAvailable without hitting the internet
	t.Setenv(updater.EnvNoUpdateCheck, "")
	cacheData, _ := json.Marshal(updater.CheckResult{
		CurrentVersion:  "0.1.0",
		LatestVersion:   "9.9.9",
		UpdateAvailable: true,
		ReleaseURL:      "https://github.com/boooomkoko/boomflow-cadence-mcp/releases/tag/v9.9.9",
		CheckedAt:       time.Now().Unix(),
	})
	if err := os.WriteFile(updater.CacheFilePath(), cacheData, 0o644); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	srv := NewServer(Options{
		ReadOnly: true,
		In:       strings.NewReader(input),
		Out:      &out,
		ErrOut:   &bytes.Buffer{},
	})
	if err := srv.ServeStdio(context.Background()); err != nil {
		t.Fatalf("ServeStdio failed: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 9 {
		t.Fatalf("expected 9 JSON-RPC responses (notification produces none), got %d:\n%s", len(lines), out.String())
	}

	// Verify initialize
	if !strings.Contains(lines[0], `"boomflow-cadence-mcp"`) {
		t.Fatalf("unexpected initialize response: %s", lines[0])
	}
	// Verify tools/list has all 15 tools
	var toolsResp struct {
		Result struct {
			Tools []any `json:"tools"`
		} `json:"result"`
	}
	_ = json.Unmarshal([]byte(lines[1]), &toolsResp)
	if len(toolsResp.Result.Tools) != 15 {
		t.Fatalf("expected 15 tools, got %d", len(toolsResp.Result.Tools))
	}
	// Verify embedded DBO resource returned
	if !strings.Contains(lines[2], "SavePage") {
		t.Fatalf("expected embedded Capture DBO guide content: %s", lines[2])
	}
	// Verify list_instances redacted token and found mock capture
	if strings.Contains(lines[3], token) {
		t.Fatalf("SECURITY BUG: session token leaked in cadence_list_instances output!")
	}
	if !strings.Contains(lines[3], "capture-9999-mock") {
		t.Fatalf("expected mock capture instance in response: %s", lines[3])
	}
	// Verify updateAvailable and outdated bridge version drift warning are both surfaced
	if !strings.Contains(lines[3], `updateAvailable`) || !strings.Contains(lines[3], "9.9.9") {
		t.Fatalf("expected updateAvailable notification in cadence_list_instances: %s", lines[3])
	}
	if !strings.Contains(lines[3], "Capture bridge") || !strings.Contains(lines[3], "0.1.0") {
		t.Fatalf("expected outdated bridge warning in cadence_list_instances: %s", lines[3])
	}
	// Verify --readonly blocked mutating tools
	for _, idx := range []int{4, 7, 8} {
		if !strings.Contains(lines[idx], `"isError":true`) || !strings.Contains(lines[idx], "--readonly") {
			t.Fatalf("expected readonly rejection on line %d, got: %s", idx, lines[idx])
		}
	}
	// Verify read-only capture_inspect and capture_locate succeeded
	if !strings.Contains(lines[5], "DEMO.DSN") || strings.Contains(lines[5], `"isError":true`) {
		t.Fatalf("expected capture_inspect success, got: %s", lines[5])
	}
	if !strings.Contains(lines[6], `"located": true`) && !strings.Contains(lines[6], `\"located\": true`) {
		t.Fatalf("expected capture_locate success, got: %s", lines[6])
	}
}

func TestVersionSyncAndEmbeddedKnowledgeAndBridgeSafety(t *testing.T) {
	if ServerVersion != protocol.Version {
		t.Fatalf("version mismatch: ServerVersion=%q protocol.Version=%q", ServerVersion, protocol.Version)
	}
	if !strings.Contains(assets.CaptureBridgeTCL, `variable version "`+protocol.Version+`"`) {
		t.Fatalf("CaptureBridgeTCL version is not synced to %s", protocol.Version)
	}
	if !strings.Contains(assets.AllegroBridgeSKILL, `defvar(bfmcp_bridge_version "`+protocol.Version+`")`) {
		t.Fatalf("AllegroBridgeSKILL version is not synced to %s", protocol.Version)
	}

	// Verify both embedded bridge scripts are 100% pure ASCII (required for SPB 16.6 Tcl 8.4 & SKILL on Chinese Windows)
	for name, content := range map[string]string{
		"capture_mcp_bridge.tcl": assets.CaptureBridgeTCL,
		"allegro_mcp_bridge.il":  assets.AllegroBridgeSKILL,
	} {
		for i := 0; i < len(content); i++ {
			if content[i] > 127 {
				t.Fatalf("%s contains non-ASCII byte 0x%02x at offset %d", name, content[i], i)
			}
		}
	}

	// Verify Capture bridge runtime fixes & Tcl 8.4 (SPB 16.6) compatibility
	for _, want := range []string{
		`if {$rc != 0 && $rc != 2}`,
		`NewNetsIter`,
		`pinNetById`,
		`\"isMetric\":%d`,
		`proc ::BoomFlowMCP::lassign`,
		`proc ::BoomFlowMCP::dict`,
		`proc ::BoomFlowMCP::b64EncodePure`,
		`DboValue_DEFAULT_OBJECT_COLOR`,
		`NewEffectivePropsIter`,
		`RemoveLib`,
		`offpage_audit`,
		`proc ::BoomFlowMCP::makeUntrackedCString`,
		`proc ::BoomFlowMCP::deleteUntrackedCString`,
		`proc ::BoomFlowMCP::makeUntrackedInt`,
		`proc ::BoomFlowMCP::makeUntrackedDboValueType`,
	} {
		if !strings.Contains(assets.CaptureBridgeTCL, want) {
			t.Fatalf("CaptureBridgeTCL missing expected feature/fix %q", want)
		}
	}
	if strings.Count(assets.CaptureBridgeTCL, `\"isMetric\":%d`) < 2 {
		t.Fatalf("expected isMetric in both pages and page_summary/parts inspect scopes")
	}

	// Verify Allegro bridge hardening features
	for _, want := range []string{
		`bfmcp_deferred_init_ms`,
		`bfmcp_ready_timeout_ms`,
		`bfmcp_arm_ready_watchdog`,
		`bfmcp_is_ipc_connect_timeout`,
		`bfmcp_backoff_ms`,
		`bfmcp_is_stale_cid`,
		`bfmcp_ensure_loaded`,
		`tconc(`,
		`SHUTDOWN\n`,
		`--bridge-version`,
		`bfmcp_register_design_triggers`,
		`axlTriggerClear('open 'bfmcp_open_trigger)`,
		`axlTriggerClear('save 'bfmcp_save_trigger)`,
		`axlTriggerSet('open 'bfmcp_open_trigger)`,
		`axlTriggerSet('save 'bfmcp_save_trigger)`,
	} {
		if !strings.Contains(assets.AllegroBridgeSKILL, want) {
			t.Fatalf("AllegroBridgeSKILL missing expected hardening %q", want)
		}
	}
	if count := strings.Count(assets.AllegroBridgeSKILL, `bfmcp_register_design_triggers()`); count != 2 {
		t.Fatalf("expected bfmcp_register_design_triggers() once in procedure header and once at load lifecycle (count=2), got %d", count)
	}
	if strings.Contains(assets.AllegroBridgeSKILL, `axlUIWTimerAdd(nil 3000 nil`) {
		t.Fatalf("AllegroBridgeSKILL must not register a repeating 3s design polling timer (invalidates interactive form DBIDs)")
	}

	// Verify embedded Capture DBO engineering guide contains key crash-prevention & BoomFlow lessons
	for _, want := range []string{
		"GetOffPageSymbol",
		"DboNetSymbolToDboOffPageSymbol",
		"PlaceOffPage",
		"GetIsMetric",
		"0.254",
		"OFFPAGELEFT-L",
		"OFFPAGELEFT-R",
		"DboGraphicInstanceToDboGraphicBoxInst",
		"DboGraphicBoxInst_sGetLineStyle",
		"NewCommentGraphicsIter",
		"NewNetsIter",
		"DboValue_DEFAULT_OBJECT_COLOR",
		"RemoveLib",
		"NewEffectivePropsIter",
		"GetRootSchematic",
	} {
		if !strings.Contains(assets.CaptureDBOGuide, want) {
			t.Fatalf("CaptureDBOGuide missing expected guidance %q", want)
		}
	}

	// Verify embedded Allegro SKILL engineering guide contains key BoomFlow lessons
	for _, want := range []string{
		"ads_sdart",
		"axlOpenDesignForBatch",
		"axlLoadSymbol",
		"axlPathSegGet",
		"axlUIAppMode",
		"axlRunBatchDBProgram",
		"axlStepSet",
		"axlDBCloak",
		"bfmcp_ensure_loaded",
	} {
		if !strings.Contains(assets.AllegroSKILLGuide, want) {
			t.Fatalf("AllegroSKILLGuide missing expected guidance %q", want)
		}
	}
}
