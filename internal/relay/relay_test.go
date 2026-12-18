package relay

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/boooomkoko/boomflow-cadence-mcp/internal/protocol"
)

func TestRelayHandshakeEvalMultiLineAndNotify(t *testing.T) {
	home := t.TempDir()
	t.Setenv("BOOMFLOW_CADENCE_MCP_HOME", home)

	skillToRelayR, skillToRelayW := io.Pipe()
	relayToSkillR, relayToSkillW := io.Pipe()

	r := New(Options{
		App:            "allegro",
		DesignPath:     "unnamed.brd",
		CadenceVersion: "17.2",
		PortStart:      28350,
		PortEnd:        28370,
		In:             skillToRelayR,
		Out:            relayToSkillW,
		ErrOut:         io.Discard,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- r.Run(ctx)
	}()

	// Simulated Allegro SKILL side reading relay stdout
	skillScanner := bufio.NewScanner(relayToSkillR)
	if !skillScanner.Scan() {
		t.Fatalf("expected READY line from relay")
	}
	readyLine := skillScanner.Text()
	if !strings.HasPrefix(readyLine, "READY:") {
		t.Fatalf("unexpected READY line: %q", readyLine)
	}

	// Simulate SKILL responding to REQUEST lines
	go func() {
		for skillScanner.Scan() {
			line := skillScanner.Text()
			if !strings.HasPrefix(line, "REQUEST:") {
				continue
			}
			parts := strings.SplitN(line, ":", 4)
			reqID, mode, payload := parts[1], parts[2], parts[3]
			switch mode {
			case "EVAL":
				_, _ = io.WriteString(skillToRelayW, fmt.Sprintf("RESPONSE:%s:OK:\"echo:%s\"\n", reqID, payload))
			case "LOAD_EVAL":
				raw, err := os.ReadFile(payload)
				if err != nil {
					_, _ = io.WriteString(skillToRelayW, fmt.Sprintf("RESPONSE:%s:ERR:missing file\n", reqID))
					continue
				}
				respFile := filepath.Join(home, "tmp", "resp-"+reqID+".txt")
				_ = os.WriteFile(respFile, []byte("multiline-ok\nlen="+fmt.Sprint(len(raw))), 0o600)
				_, _ = io.WriteString(skillToRelayW, fmt.Sprintf("RESPONSE_FILE:%s:OK:%s\n", reqID, filepath.ToSlash(respFile)))
			}
		}
	}()

	// Notify design update
	_, _ = io.WriteString(skillToRelayW, "NOTIFY:design:D:/Boards/DEMO.brd\n")
	time.Sleep(50 * time.Millisecond)

	inst, err := protocol.ResolveInstance(ctx, "allegro", "")
	if err != nil {
		t.Fatalf("ResolveInstance failed: %v", err)
	}
	if len(inst.Designs) != 1 || inst.Designs[0] != "D:/Boards/DEMO.brd" {
		t.Fatalf("expected updated design path, got %+v", inst.Designs)
	}

	// Single-line EVAL
	resp1, err := protocol.Call(ctx, inst, "eval_skill", map[string]any{
		"code_b64": protocol.EncodeB64(`axlVersion('version)`),
	}, 5*time.Second)
	if err != nil || resp1.Status != "OK" {
		t.Fatalf("single-line eval failed: resp=%+v err=%v", resp1, err)
	}
	var eval1 struct {
		OK        bool   `json:"ok"`
		ResultB64 string `json:"result_b64"`
	}
	_ = json.Unmarshal(resp1.Result, &eval1)
	decoded1, _ := protocol.DecodeB64(eval1.ResultB64)
	if !eval1.OK || !strings.Contains(decoded1, "axlVersion") {
		t.Fatalf("unexpected eval1 result: %+v decoded=%q", eval1, decoded1)
	}

	// Multi-line LOAD_EVAL + RESPONSE_FILE
	resp2, err := protocol.Call(ctx, inst, "eval_skill", map[string]any{
		"code_b64": protocol.EncodeB64("let((x)\n  x = 42\n  x\n)"),
	}, 5*time.Second)
	if err != nil || resp2.Status != "OK" {
		t.Fatalf("multi-line eval failed: resp=%+v err=%v", resp2, err)
	}
	var eval2 struct {
		OK        bool   `json:"ok"`
		ResultB64 string `json:"result_b64"`
	}
	_ = json.Unmarshal(resp2.Result, &eval2)
	decoded2, _ := protocol.DecodeB64(eval2.ResultB64)
	if !eval2.OK || !strings.HasPrefix(decoded2, "multiline-ok\n") {
		t.Fatalf("unexpected eval2 result: %q", decoded2)
	}

	// Closing SKILL stdin cleanly shuts down relay and deletes registry file
	_ = skillToRelayW.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("relay exited with error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("relay did not exit on stdin EOF")
	}
}

func TestRelayShutdownEventAndOpsSkillBuilders(t *testing.T) {
	home := t.TempDir()
	t.Setenv("BOOMFLOW_CADENCE_MCP_HOME", home)

	// Verify all new inspect scopes generate valid non-empty SKILL
	for _, scope := range []string{"board", "layers", "components", "nets", "selection", "drc", "stackup", "dfm", "paths", "shortcuts"} {
		code, err := buildAllegroInspectSkill(scope, 50)
		if err != nil || strings.TrimSpace(code) == "" {
			t.Fatalf("buildAllegroInspectSkill(%q) failed: err=%v", scope, err)
		}
	}
	if _, err := buildAllegroInspectSkill("invalid_scope", 50); err == nil {
		t.Fatalf("expected error for invalid inspect scope")
	}

	// Verify locate SKILL builders
	for _, tc := range []struct {
		action, ref, net string
		wantSub          string
	}{
		{"refdes", "U1,R2", "", `axlDBFindByName('refdes`},
		{"net", "", "GND", `axlDBFindByName('net "GND")`},
		{"clear", "", "", `axlDehighlightObject`},
	} {
		code, err := buildAllegroLocateSkill(tc.action, tc.ref, tc.net, true)
		if err != nil || !strings.Contains(code, tc.wantSub) {
			t.Fatalf("buildAllegroLocateSkill(%q) unexpected: err=%v code=%s", tc.action, err, code)
		}
	}

	// Verify board_ops SKILL builders
	if code, err := buildAllegroBoardOpSkill(AllegroBoardOpParams{Action: "quick_grid", GridValue: 5, GridUnit: "mil"}); err != nil || !strings.Contains(code, "axlDBGridSet") {
		t.Fatalf("quick_grid builder failed: err=%v", err)
	}
	if code, err := buildAllegroBoardOpSkill(AllegroBoardOpParams{Action: "color_preset", Preset: "altium"}); err != nil || !strings.Contains(code, "axlVisibleUpdate") {
		t.Fatalf("color_preset builder failed: err=%v", err)
	}
	if code, err := buildAllegroBoardOpSkill(AllegroBoardOpParams{Action: "lib_paths", PathAction: "add", Paths: []string{`D:\My Lib\psm`}, PersistEnv: true}); err != nil || !strings.Contains(code, "axlSetVariableFile") {
		t.Fatalf("lib_paths builder failed: err=%v", err)
	}
	if code, err := buildAllegroBoardOpSkill(AllegroBoardOpParams{Action: "env_shortcuts", ShortcutAction: "set_funckey", ShortcutKey: "w", ShortcutCmd: "add connect"}); err != nil || !strings.Contains(code, "axlSetFunckey") || !strings.Contains(code, "isFk = if(getd('axlGetFunckey)") {
		t.Fatalf("env_shortcuts set_funckey builder failed: err=%v", err)
	}
	if code, err := buildAllegroBoardOpSkill(AllegroBoardOpParams{Action: "env_shortcuts", ShortcutAction: "set_alias", ShortcutKey: "w", ShortcutCmd: "add connect"}); err != nil || !strings.Contains(code, "when(!isFk && getd('axlIsProtectAlias)") {
		t.Fatalf("env_shortcuts set_alias builder failed: err=%v", err)
	}
	if code, err := buildAllegroBoardOpSkill(AllegroBoardOpParams{Action: "env_shortcuts", ShortcutAction: "unset_funckey", ShortcutKey: "w"}); err != nil || !strings.Contains(code, "if(isFk then") {
		t.Fatalf("env_shortcuts unset_funckey builder failed: err=%v", err)
	}
	if code, err := buildAllegroBoardOpSkill(AllegroBoardOpParams{Action: "export_symbols", OutputDir: `D:\out\syms`}); err != nil || !strings.Contains(code, "axlDBExportSymbol") {
		t.Fatalf("export_symbols builder failed: err=%v", err)
	}

	// Verify explicit SHUTDOWN & EVENT: handling and custom BridgeVersion
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	r := New(Options{
		App:            "allegro",
		DesignPath:     "TEST.brd",
		CadenceVersion: "17.4",
		BridgeVersion:  "0.2.9",
		PortStart:      28380,
		PortEnd:        28395,
		In:             inR,
		Out:            outW,
		ErrOut:         io.Discard,
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()

	sc := bufio.NewScanner(outR)
	if !sc.Scan() || !strings.HasPrefix(sc.Text(), "READY:") {
		t.Fatalf("expected READY line")
	}
	// Send EVENT: line and verify bridge remains alive with reported BridgeVersion
	_, _ = io.WriteString(inW, "EVENT:design.changed:{\"design\":\"TEST.brd\"}\n")
	inst, err := protocol.ResolveInstance(ctx, "allegro", "")
	if err != nil {
		t.Fatalf("ResolveInstance failed: %v", err)
	}
	if inst.BridgeVersion != "0.2.9" {
		t.Fatalf("expected BridgeVersion 0.2.9, got %q", inst.BridgeVersion)
	}

	// Send SHUTDOWN and expect clean exit even while stdin remains open
	_, _ = io.WriteString(inW, "SHUTDOWN\n")
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("relay exited with error on SHUTDOWN: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("relay did not exit on SHUTDOWN")
	}
	_ = inW.Close()
}
