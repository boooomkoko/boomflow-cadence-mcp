package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/boooomkoko/boomflow-cadence-mcp/internal/protocol"
	"github.com/boooomkoko/boomflow-cadence-mcp/internal/updater"
)

type ToolDef struct {
	Name        string
	Description string
	ReadOnly    bool
	InputSchema map[string]any
	Handler     func(ctx context.Context, args map[string]any) (any, error)
}

func (s *Server) buildTools() []ToolDef {
	return []ToolDef{
		{
			Name:        "cadence_list_instances",
			Description: "Discover all running OrCAD Capture and Allegro PCB Editor bridge instances on this machine, verify live connectivity, detect bridge version drift, and return open designs, ports, PIDs, and versions.",
			ReadOnly:    true,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"app": map[string]any{
						"type":        "string",
						"enum":        []string{"", "capture", "allegro"},
						"description": "Optional filter: 'capture', 'allegro', or empty for all.",
					},
				},
			},
			Handler: s.toolListInstances,
		},
		{
			Name:        "capture_inspect",
			Description: "Read-only inspection of an open OrCAD Capture design: open designs (with Make Root schematic), pages (with isMetric & isRoot), page summary, placed parts (with optional DboSchematicNet pin tables), current UI selection, effective part properties (with editable vs read-only flags via 4-arg DboEffectivePropsIter), Make Root off-page engineering audit (missing/orphan cross-page nets excluding globals), or structured BOM.",
			ReadOnly:    true,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"scope": map[string]any{
						"type":        "string",
						"enum":        []string{"designs", "pages", "page_summary", "parts", "selection", "properties", "offpage_audit", "bom"},
						"description": "What to inspect. Defaults to 'designs'.",
					},
					"instance_id": map[string]any{
						"type":        "string",
						"description": "Optional Capture instanceId, port, or PID (from cadence_list_instances).",
					},
					"design": map[string]any{
						"type":        "string",
						"description": "Optional DSN filename or path substring (required when multiple designs are open).",
					},
					"schematic": map[string]any{
						"type":        "string",
						"description": "Optional schematic folder name filter (defaults to Make Root schematic for properties/offpage_audit/bom).",
					},
					"page": map[string]any{
						"type":        "string",
						"description": "Target schematic page name (required for 'page_summary' and 'parts'; optional filter for 'properties', 'offpage_audit', and 'bom').",
					},
					"ref_filter": map[string]any{
						"type":        "string",
						"description": "Optional glob pattern on Reference Designator (e.g. 'J*', 'U1*').",
					},
					"include_pins": map[string]any{
						"type":        "boolean",
						"description": "Include full pin number, pin name, and connected net for each matched part (default false).",
					},
					"exclude_nc": map[string]any{
						"type":        "boolean",
						"description": "For scope='bom': exclude parts whose Value starts with NC/ or *** (default false).",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Maximum number of items returned for properties/bom scopes (default 300).",
					},
				},
			},
			Handler: s.toolCaptureInspect,
		},
		{
			Name:        "capture_locate",
			Description: "Read-only navigation in OrCAD Capture: jump to a schematic page and select/zoom to a component (by ref or object_id, O(1) fast path when schematic+page+object_id are provided) or select off-page connectors matching a net name.",
			ReadOnly:    true,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"mode": map[string]any{
						"type":        "string",
						"enum":        []string{"part", "offpage_net"},
						"description": "Locate a component ('part', default) or off-page connectors by net ('offpage_net').",
					},
					"ref": map[string]any{
						"type":        "string",
						"description": "Reference Designator to locate (e.g. 'U12').",
					},
					"object_id": map[string]any{
						"type":        "string",
						"description": "Optional DBO objectId (enables O(1) direct SelectObjectById).",
					},
					"net": map[string]any{
						"type":        "string",
						"description": "Net name to locate when mode='offpage_net'.",
					},
					"design": map[string]any{
						"type":        "string",
						"description": "Optional DSN filename or path substring.",
					},
					"schematic": map[string]any{
						"type":        "string",
						"description": "Optional schematic folder name.",
					},
					"page": map[string]any{
						"type":        "string",
						"description": "Optional schematic page name.",
					},
					"zoom": map[string]any{
						"type":        "boolean",
						"description": "Zoom canvas to the selected object (default true).",
					},
					"zoom_out_steps": map[string]any{
						"type":        "integer",
						"description": "Zoom-out steps after Zoom Selection for surrounding context (0-4, default 1).",
					},
					"instance_id": map[string]any{
						"type":        "string",
						"description": "Optional Capture instanceId, port, or PID.",
					},
				},
			},
			Handler: s.toolCaptureLocate,
		},
		{
			Name:        "capture_batch_edit",
			Description: "Safe high-precision OrCAD Capture operations: batch update/delete editable part properties (with read-only property guard & EvalPage/ZoomRedraw), mark/toggle/clear NC/DNP parts (with COLOR0-pink bug fix using default color 48), place a part from an .olb library (evicting stale DboSession lib cache with SPB 16.6-24.1 compatibility), or switch the active open design.",
			ReadOnly:    false,
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"action"},
				"properties": map[string]any{
					"action": map[string]any{
						"type":        "string",
						"enum":        []string{"update_properties", "nc_mark", "place_from_library", "set_active_design"},
						"description": "Operation to execute.",
					},
					"design": map[string]any{
						"type":        "string",
						"description": "Optional DSN filename or path substring (required for set_active_design).",
					},
					"schematic": map[string]any{
						"type":        "string",
						"description": "Optional schematic folder name filter.",
					},
					"page": map[string]any{
						"type":        "string",
						"description": "Optional target page name filter.",
					},
					"ref": map[string]any{
						"type":        "string",
						"description": "Target Reference Designator or glob (e.g. 'R10', 'R1*').",
					},
					"object_id": map[string]any{
						"type":        "string",
						"description": "Optional target DBO objectId.",
					},
					"set_props": map[string]any{
						"type":                 "object",
						"additionalProperties": map[string]any{"type": "string"},
						"description":          "For action='update_properties': map of property name -> value to set.",
					},
					"delete_props": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "For action='update_properties': list of user property names to delete.",
					},
					"nc_mode": map[string]any{
						"type":        "string",
						"enum":        []string{"mark", "clear", "toggle"},
						"description": "For action='nc_mark': mark, clear, or toggle NC prefix & color (default 'toggle'). If ref/object_id/page are omitted, operates on current UI selection.",
					},
					"nc_prefix": map[string]any{
						"type":        "string",
						"description": "For action='nc_mark': Value prefix (default 'NC/', e.g. '***').",
					},
					"grey_part": map[string]any{
						"type":        "boolean",
						"description": "For action='nc_mark': grey out part & labels on mark (default true).",
					},
					"olb_path": map[string]any{
						"type":        "string",
						"description": "For action='place_from_library': absolute path to .olb library file.",
					},
					"part_name": map[string]any{
						"type":        "string",
						"description": "For action='place_from_library': part/symbol name inside the .olb file.",
					},
					"x": map[string]any{
						"type":        "string",
						"description": "Optional X page coordinate for non-interactive PlacePart (omit for interactive PlaceNew).",
					},
					"y": map[string]any{
						"type":        "string",
						"description": "Optional Y page coordinate for non-interactive PlacePart (omit for interactive PlaceNew).",
					},
					"instance_id": map[string]any{
						"type":        "string",
						"description": "Optional Capture instanceId, port, or PID.",
					},
				},
			},
			Handler: s.toolCaptureBatchEdit,
		},
		{
			Name:        "capture_eval_tcl",
			Description: "Execute arbitrary Tcl/DBO code inside the running OrCAD Capture main thread (UTF-8 safe, SPB 16.6-24.1+). Returns the evaluated result (including top-level return), ::BoomFlowMCP::emit output, and full ::errorInfo on error. Back up the .DSN before mutating, wrap multi-step code in a proc, guard all DBO handles against \"NULL\" (prevents C++ crash), and check cadence://docs/capture-dbo-guide.",
			ReadOnly:    false,
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"code"},
				"properties": map[string]any{
					"code": map[string]any{
						"type":        "string",
						"description": "Tcl/DBO script source code to evaluate in OrCAD Capture.",
					},
					"instance_id": map[string]any{
						"type":        "string",
						"description": "Optional Capture instanceId, port, or PID.",
					},
					"timeout_ms": map[string]any{
						"type":        "integer",
						"description": "Execution timeout in milliseconds (default 60000).",
					},
				},
			},
			Handler: s.toolCaptureEvalTcl,
		},
		{
			Name:        "capture_run_script",
			Description: "Run a local .tcl script file inside OrCAD Capture using forced UTF-8 encoding (`source -encoding utf-8` on Tcl 8.5+, safe fallback on SPB 16.6 Tcl 8.4). Ideal for large multi-step DBO edits.",
			ReadOnly:    false,
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"path"},
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "Absolute path to the .tcl file on disk.",
					},
					"instance_id": map[string]any{
						"type":        "string",
						"description": "Optional Capture instanceId, port, or PID.",
					},
					"timeout_ms": map[string]any{
						"type":        "integer",
						"description": "Execution timeout in milliseconds (default 120000).",
					},
				},
			},
			Handler: s.toolCaptureRunScript,
		},
		{
			Name:        "capture_backup_design",
			Description: "Create a timestamped disk backup of the open OrCAD Capture .DSN file before performing schematic modifications.",
			ReadOnly:    true,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"design_path": map[string]any{
						"type":        "string",
						"description": "Optional explicit path to .DSN file. If omitted, resolves the currently open design from Capture.",
					},
					"backup_dir": map[string]any{
						"type":        "string",
						"description": "Optional backup destination folder. Defaults to %LOCALAPPDATA%/boomflow-cadence-mcp/backups.",
					},
					"instance_id": map[string]any{
						"type":        "string",
						"description": "Optional Capture instanceId, port, or PID.",
					},
				},
			},
			Handler: s.toolCaptureBackupDesign,
		},
		{
			Name:        "capture_save_design",
			Description: "Safely save modified page(s) via SavePage and then DboSession_SaveDesign, verifying pageOK, designOK, and remainingModifiedPages == 0.",
			ReadOnly:    false,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"design": map[string]any{
						"type":        "string",
						"description": "Optional DSN filename or path substring.",
					},
					"page": map[string]any{
						"type":        "string",
						"description": "Optional specific page name to SavePage; if omitted, saves all modified pages in the design.",
					},
					"instance_id": map[string]any{
						"type":        "string",
						"description": "Optional Capture instanceId, port, or PID.",
					},
				},
			},
			Handler: s.toolCaptureSaveDesign,
		},
		{
			Name:        "allegro_inspect",
			Description: "Read-only inspection of an open Cadence Allegro PCB Editor design: board metadata, etch layers, components (with xy/rotation/mirror), nets, selection, DRC markers, full stackup cross-section (axlGetXSection), DFM preflight (outline, out-of-date dynamic shapes, ratsnest, unplaced parts, HDI via spans), library paths (psmpath/padpath/steppath/devpath), or live ENV shortcuts (funckey/alias).",
			ReadOnly:    true,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"scope": map[string]any{
						"type":        "string",
						"enum":        []string{"board", "layers", "components", "nets", "selection", "drc", "stackup", "dfm", "paths", "shortcuts"},
						"description": "What to inspect. Defaults to 'board'.",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Maximum number of items returned for list scopes (default 200).",
					},
					"instance_id": map[string]any{
						"type":        "string",
						"description": "Optional Allegro instanceId, port, or PID.",
					},
				},
			},
			Handler: s.toolAllegroInspect,
		},
		{
			Name:        "allegro_locate",
			Description: "Read-only cross-probing in Cadence Allegro PCB Editor: highlight & zoom to one or more components (comma-separated refdes), highlight & zoom to a net, or clear temporary highlights.",
			ReadOnly:    true,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action": map[string]any{
						"type":        "string",
						"enum":        []string{"refdes", "net", "clear"},
						"description": "Cross-probe action: 'refdes', 'net', or 'clear'.",
					},
					"refdes": map[string]any{
						"type":        "string",
						"description": "Reference Designator(s) to highlight & zoom (e.g. 'U1' or 'U1,C12,R5').",
					},
					"net": map[string]any{
						"type":        "string",
						"description": "Net name to highlight & zoom (e.g. 'SPI0_CLK').",
					},
					"zoom": map[string]any{
						"type":        "boolean",
						"description": "Zoom viewport to highlighted object(s) (default true).",
					},
					"instance_id": map[string]any{
						"type":        "string",
						"description": "Optional Allegro instanceId, port, or PID.",
					},
				},
			},
			Handler: s.toolAllegroLocate,
		},
		{
			Name:        "allegro_board_ops",
			Description: "High-frequency zero-dialog Cadence Allegro board operations migrated from BoomFlow: instant mil/mm grid switching (quick_grid), 6 calibrated 192-color themes with session backup/restore (color_preset), psmpath/padpath/steppath/devpath management with space quoting & broken-path cleanup (lib_paths), live funckey/alias hot-apply without restart (env_shortcuts), and batch .dra symbol export (export_symbols).",
			ReadOnly:    false,
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"action"},
				"properties": map[string]any{
					"action": map[string]any{
						"type":        "string",
						"enum":        []string{"quick_grid", "color_preset", "lib_paths", "env_shortcuts", "export_symbols"},
						"description": "Operation to perform in Allegro.",
					},
					"grid_value": map[string]any{
						"type":        "number",
						"description": "For quick_grid: grid spacing (> 0).",
					},
					"grid_unit": map[string]any{
						"type":        "string",
						"enum":        []string{"mil", "mm"},
						"description": "For quick_grid: unit ('mil' or 'mm', auto-converted to current board units).",
					},
					"preset": map[string]any{
						"type":        "string",
						"enum":        []string{"altium", "kicad", "easyeda", "pads_green", "pads_darkred", "allegro_eyecare"},
						"description": "For color_preset: calibrated 192-color theme name.",
					},
					"highlight_gnd": map[string]any{
						"type":        "boolean",
						"description": "For color_preset: custom-color multi-pin GND* nets (default true).",
					},
					"global_alpha": map[string]any{
						"type":        "integer",
						"description": "For color_preset: global transparency 0-255 (default 179).",
					},
					"shape_alpha": map[string]any{
						"type":        "integer",
						"description": "For color_preset: copper shape transparency 0-255 (default 77, ~30%).",
					},
					"restore": map[string]any{
						"type":        "boolean",
						"description": "For color_preset: restore previous session color backup instead of applying a preset.",
					},
					"path_action": map[string]any{
						"type":        "string",
						"enum":        []string{"add", "set", "clean_missing", "restore"},
						"description": "For lib_paths: add paths, replace one var, remove non-existent absolute paths, or restore backup.",
					},
					"path_var": map[string]any{
						"type":        "string",
						"enum":        []string{"psmpath", "padpath", "steppath", "devpath"},
						"description": "For lib_paths: target variable name.",
					},
					"path_vars": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "For lib_paths (add/clean_missing): multiple variable names.",
					},
					"paths": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "For lib_paths (add/set): directory paths.",
					},
					"position": map[string]any{
						"type":        "string",
						"enum":        []string{"prepend", "append"},
						"description": "For lib_paths (add): prepend (default, highest priority) or append.",
					},
					"persist_env": map[string]any{
						"type":        "boolean",
						"description": "For lib_paths: persist changes to pcbenv/env via axlSetVariableFile (default false = current session only).",
					},
					"shortcut_action": map[string]any{
						"type":        "string",
						"enum":        []string{"set_funckey", "set_alias", "unset_funckey", "unset_alias"},
						"description": "For env_shortcuts: live shortcut operation (takes effect immediately without restart).",
					},
					"shortcut_key": map[string]any{
						"type":        "string",
						"description": "For env_shortcuts: exact key binding (e.g. 'w', 'F2', '~a').",
					},
					"shortcut_cmd": map[string]any{
						"type":        "string",
						"description": "For env_shortcuts: Allegro command string (e.g. 'add connect').",
					},
					"symbols": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "For export_symbols: symbol names to export (omit to export all symbols in the board).",
					},
					"output_dir": map[string]any{
						"type":        "string",
						"description": "For export_symbols: destination directory for exported .dra files.",
					},
					"instance_id": map[string]any{
						"type":        "string",
						"description": "Optional Allegro instanceId, port, or PID.",
					},
				},
			},
			Handler: s.toolAllegroBoardOps,
		},
		{
			Name:        "allegro_eval_skill",
			Description: "Execute arbitrary SKILL code inside the running Cadence Allegro PCB Editor. Automatically handles single-line expressions and large multi-line scripts safely.",
			ReadOnly:    false,
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"code"},
				"properties": map[string]any{
					"code": map[string]any{
						"type":        "string",
						"description": "Cadence SKILL expression or multi-line script to evaluate.",
					},
					"instance_id": map[string]any{
						"type":        "string",
						"description": "Optional Allegro instanceId, port, or PID.",
					},
					"timeout_ms": map[string]any{
						"type":        "integer",
						"description": "Execution timeout in milliseconds (default 60000).",
					},
				},
			},
			Handler: s.toolAllegroEvalSkill,
		},
		{
			Name:        "allegro_load_script",
			Description: "Load and execute a local .il SKILL file inside Cadence Allegro PCB Editor.",
			ReadOnly:    false,
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"path"},
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "Absolute path to the .il SKILL file on disk.",
					},
					"instance_id": map[string]any{
						"type":        "string",
						"description": "Optional Allegro instanceId, port, or PID.",
					},
					"timeout_ms": map[string]any{
						"type":        "integer",
						"description": "Execution timeout in milliseconds (default 120000).",
					},
				},
			},
			Handler: s.toolAllegroLoadScript,
		},
		{
			Name:        "allegro_backup_board",
			Description: "Create a timestamped disk backup of the open Allegro .brd file before making PCB edits.",
			ReadOnly:    true,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"board_path": map[string]any{
						"type":        "string",
						"description": "Optional explicit path to .brd file. If omitted, resolves from the running Allegro instance.",
					},
					"backup_dir": map[string]any{
						"type":        "string",
						"description": "Optional backup destination folder.",
					},
					"instance_id": map[string]any{
						"type":        "string",
						"description": "Optional Allegro instanceId, port, or PID.",
					},
				},
			},
			Handler: s.toolAllegroBackupBoard,
		},
		{
			Name:        "allegro_save_board",
			Description: "Save the active Allegro PCB design via axlSaveDesign.",
			ReadOnly:    false,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"instance_id": map[string]any{
						"type":        "string",
						"description": "Optional Allegro instanceId, port, or PID.",
					},
				},
			},
			Handler: s.toolAllegroSaveBoard,
		},
	}
}

func (s *Server) callTool(ctx context.Context, name string, args map[string]any) map[string]any {
	if args == nil {
		args = map[string]any{}
	}
	for _, t := range s.tools {
		if t.Name == name {
			if s.opts.ReadOnly && !t.ReadOnly {
				return toolErrorResult(fmt.Sprintf("Tool %q is disabled because boomflow-cadence-mcp was started with --readonly", name))
			}
			val, err := t.Handler(ctx, args)
			if err != nil {
				return toolErrorResult(err.Error())
			}
			text, _ := json.MarshalIndent(val, "", "  ")
			return map[string]any{
				"content": []map[string]any{
					{"type": "text", "text": string(text)},
				},
				"isError": false,
			}
		}
	}
	return toolErrorResult(fmt.Sprintf("Unknown tool: %s", name))
}

func toolErrorResult(msg string) map[string]any {
	return map[string]any{
		"content": []map[string]any{
			{"type": "text", "text": msg},
		},
		"isError": true,
	}
}

func strArg(args map[string]any, key string) string {
	if v, ok := args[key]; ok && v != nil {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

func boolArg(args map[string]any, key string) bool {
	if v, ok := args[key]; ok && v != nil {
		if b, ok := v.(bool); ok {
			return b
		}
	}
	return false
}

func boolArgDefault(args map[string]any, key string, def bool) bool {
	if v, ok := args[key]; ok && v != nil {
		if b, ok := v.(bool); ok {
			return b
		}
	}
	return def
}

func intArg(args map[string]any, key string, def int) int {
	if v, ok := args[key]; ok && v != nil {
		switch n := v.(type) {
		case float64:
			return int(n)
		case int:
			return n
		}
	}
	return def
}

func strSliceArg(args map[string]any, key string) []string {
	v, ok := args[key]
	if !ok || v == nil {
		return nil
	}
	switch arr := v.(type) {
	case []string:
		return arr
	case []any:
		out := make([]string, 0, len(arr))
		for _, item := range arr {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func (s *Server) toolListInstances(ctx context.Context, args map[string]any) (any, error) {
	app := strings.ToLower(strings.TrimSpace(strArg(args, "app")))
	instances, err := protocol.ListInstances(ctx, app, true, true)
	if err != nil {
		return nil, err
	}
	out := make([]protocol.PublicInstance, 0, len(instances))
	var warnings []string
	for _, inst := range instances {
		out = append(out, inst.Public())
		if inst.BridgeVersion != "" && updater.CompareVersions(protocol.Version, inst.BridgeVersion) > 0 {
			if strings.EqualFold(inst.App, "capture") {
				warnings = append(warnings, fmt.Sprintf(
					"Capture bridge on 127.0.0.1:%d is v%s (< MCP server v%s). Run 'boomflow-cadence-mcp install' and re-source capture_mcp_bridge.tcl to hot-reload.",
					inst.Port, inst.BridgeVersion, protocol.Version,
				))
			} else if strings.EqualFold(inst.App, "allegro") {
				warnings = append(warnings, fmt.Sprintf(
					"Allegro bridge on 127.0.0.1:%d is v%s (< MCP server v%s). Run 'boomflow-cadence-mcp install' and reload allegro_mcp_bridge.il (or restart Allegro).",
					inst.Port, inst.BridgeVersion, protocol.Version,
				))
			}
		}
	}
	res := map[string]any{
		"serverVersion": protocol.Version,
		"count":         len(out),
		"instances":     out,
		"readOnly":      s.opts.ReadOnly,
	}
	if len(warnings) > 0 {
		res["warnings"] = warnings
	}
	if !s.opts.DisableUpdateCheck && !updater.IsDisabled() {
		if chk := updater.ReadCachedCheck(updater.CacheTTL); chk != nil && chk.UpdateAvailable {
			res["updateAvailable"] = chk
		}
	}
	return res, nil
}

func (s *Server) toolCaptureInspect(ctx context.Context, args map[string]any) (any, error) {
	inst, err := protocol.ResolveInstance(ctx, "capture", strArg(args, "instance_id"))
	if err != nil {
		return nil, err
	}
	scope := strArg(args, "scope")
	if scope == "" {
		scope = "designs"
	}
	params := map[string]any{
		"scope":          scope,
		"design_b64":     protocol.EncodeB64(strArg(args, "design")),
		"schematic_b64":  protocol.EncodeB64(strArg(args, "schematic")),
		"page_b64":       protocol.EncodeB64(strArg(args, "page")),
		"ref_filter_b64": protocol.EncodeB64(strArg(args, "ref_filter")),
		"include_pins":   boolArg(args, "include_pins"),
		"exclude_nc":     boolArg(args, "exclude_nc"),
		"limit":          intArg(args, "limit", 300),
	}
	resp, err := protocol.Call(ctx, inst, "inspect", params, 60*time.Second)
	if err != nil {
		return nil, err
	}
	return decodeBridgeResponse(resp)
}

func (s *Server) toolCaptureLocate(ctx context.Context, args map[string]any) (any, error) {
	inst, err := protocol.ResolveInstance(ctx, "capture", strArg(args, "instance_id"))
	if err != nil {
		return nil, err
	}
	mode := strings.ToLower(strings.TrimSpace(strArg(args, "mode")))
	if mode == "" {
		if strArg(args, "net") != "" {
			mode = "offpage_net"
		} else {
			mode = "part"
		}
	}
	params := map[string]any{
		"mode":           mode,
		"design_b64":     protocol.EncodeB64(strArg(args, "design")),
		"schematic_b64":  protocol.EncodeB64(strArg(args, "schematic")),
		"page_b64":       protocol.EncodeB64(strArg(args, "page")),
		"ref_b64":        protocol.EncodeB64(strArg(args, "ref")),
		"object_id_b64":  protocol.EncodeB64(strArg(args, "object_id")),
		"net_b64":        protocol.EncodeB64(strArg(args, "net")),
		"zoom":           boolArgDefault(args, "zoom", true),
		"zoom_out_steps": intArg(args, "zoom_out_steps", 1),
	}
	resp, err := protocol.Call(ctx, inst, "locate", params, 30*time.Second)
	if err != nil {
		return nil, err
	}
	return decodeBridgeResponse(resp)
}

func (s *Server) toolCaptureBatchEdit(ctx context.Context, args map[string]any) (any, error) {
	action := strings.ToLower(strings.TrimSpace(strArg(args, "action")))
	if action == "" {
		return nil, fmt.Errorf("parameter 'action' is required")
	}
	inst, err := protocol.ResolveInstance(ctx, "capture", strArg(args, "instance_id"))
	if err != nil {
		return nil, err
	}

	params := map[string]any{
		"action":        action,
		"design_b64":    protocol.EncodeB64(strArg(args, "design")),
		"schematic_b64": protocol.EncodeB64(strArg(args, "schematic")),
		"page_b64":      protocol.EncodeB64(strArg(args, "page")),
		"ref_b64":       protocol.EncodeB64(strArg(args, "ref")),
		"object_id_b64": protocol.EncodeB64(strArg(args, "object_id")),
	}

	switch action {
	case "update_properties":
		var lines []string
		if rawSet, ok := args["set_props"].(map[string]any); ok {
			keys := make([]string, 0, len(rawSet))
			for k := range rawSet {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				cleanKey := strings.NewReplacer("\r", "", "\n", "", "\t", " ").Replace(strings.TrimSpace(k))
				if cleanKey == "" {
					continue
				}
				valStr := fmt.Sprintf("%v", rawSet[k])
				valStr = strings.NewReplacer("\r", "", "\n", " ").Replace(valStr)
				lines = append(lines, "SET\t"+cleanKey+"\t"+valStr)
			}
		}
		for _, delKey := range strSliceArg(args, "delete_props") {
			cleanKey := strings.NewReplacer("\r", "", "\n", "", "\t", " ").Replace(strings.TrimSpace(delKey))
			if cleanKey != "" {
				lines = append(lines, "DEL\t"+cleanKey)
			}
		}
		if len(lines) == 0 {
			return nil, fmt.Errorf("update_properties requires non-empty 'set_props' or 'delete_props'")
		}
		params["ops_b64"] = protocol.EncodeB64(strings.Join(lines, "\n"))

	case "nc_mark":
		ncMode := strArg(args, "nc_mode")
		if ncMode == "" {
			ncMode = "toggle"
		}
		params["nc_mode"] = ncMode
		params["nc_prefix_b64"] = protocol.EncodeB64(strArg(args, "nc_prefix"))
		params["grey_part"] = boolArgDefault(args, "grey_part", true)

	case "place_from_library":
		olb := strArg(args, "olb_path")
		part := strArg(args, "part_name")
		if strings.TrimSpace(olb) == "" || strings.TrimSpace(part) == "" {
			return nil, fmt.Errorf("place_from_library requires 'olb_path' and 'part_name'")
		}
		params["olb_path_b64"] = protocol.EncodeB64(olb)
		params["part_name_b64"] = protocol.EncodeB64(part)
		if x := strArg(args, "x"); x != "" {
			params["x"] = x
		}
		if y := strArg(args, "y"); y != "" {
			params["y"] = y
		}

	case "set_active_design":
		if strings.TrimSpace(strArg(args, "design")) == "" {
			return nil, fmt.Errorf("set_active_design requires 'design'")
		}

	default:
		return nil, fmt.Errorf("unknown capture_batch_edit action %q", action)
	}

	resp, err := protocol.Call(ctx, inst, "batch_edit", params, 60*time.Second)
	if err != nil {
		return nil, err
	}
	return decodeBridgeResponse(resp)
}

func (s *Server) toolCaptureEvalTcl(ctx context.Context, args map[string]any) (any, error) {
	code := strArg(args, "code")
	if strings.TrimSpace(code) == "" {
		return nil, fmt.Errorf("parameter 'code' is required")
	}
	inst, err := protocol.ResolveInstance(ctx, "capture", strArg(args, "instance_id"))
	if err != nil {
		return nil, err
	}
	timeout := time.Duration(intArg(args, "timeout_ms", 60000)) * time.Millisecond
	resp, err := protocol.Call(ctx, inst, "eval_tcl", map[string]any{
		"code_b64": protocol.EncodeB64(code),
	}, timeout)
	if err != nil {
		return nil, err
	}
	return decodeEvalPayload(resp)
}

func (s *Server) toolCaptureRunScript(ctx context.Context, args map[string]any) (any, error) {
	p := strArg(args, "path")
	if strings.TrimSpace(p) == "" {
		return nil, fmt.Errorf("parameter 'path' is required")
	}
	inst, err := protocol.ResolveInstance(ctx, "capture", strArg(args, "instance_id"))
	if err != nil {
		return nil, err
	}
	timeout := time.Duration(intArg(args, "timeout_ms", 120000)) * time.Millisecond
	resp, err := protocol.Call(ctx, inst, "run_file", map[string]any{
		"path_b64": protocol.EncodeB64(p),
	}, timeout)
	if err != nil {
		return nil, err
	}
	return decodeEvalPayload(resp)
}

func (s *Server) toolCaptureBackupDesign(ctx context.Context, args map[string]any) (any, error) {
	designPath := strings.TrimSpace(strArg(args, "design_path"))
	if designPath == "" {
		inst, err := protocol.ResolveInstance(ctx, "capture", strArg(args, "instance_id"))
		if err != nil {
			return nil, err
		}
		if len(inst.Designs) == 0 {
			return nil, fmt.Errorf("no open design reported by Capture instance %s", inst.InstanceID)
		}
		designPath = inst.Designs[0]
	}
	backupPath, n, err := protocol.BackupFile(designPath, strArg(args, "backup_dir"))
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"sourcePath": designPath,
		"backupPath": backupPath,
		"bytes":      n,
	}, nil
}

func (s *Server) toolCaptureSaveDesign(ctx context.Context, args map[string]any) (any, error) {
	inst, err := protocol.ResolveInstance(ctx, "capture", strArg(args, "instance_id"))
	if err != nil {
		return nil, err
	}
	resp, err := protocol.Call(ctx, inst, "save", map[string]any{
		"design_b64": protocol.EncodeB64(strArg(args, "design")),
		"page_b64":   protocol.EncodeB64(strArg(args, "page")),
	}, 60*time.Second)
	if err != nil {
		return nil, err
	}
	return decodeBridgeResponse(resp)
}

func (s *Server) toolAllegroInspect(ctx context.Context, args map[string]any) (any, error) {
	inst, err := protocol.ResolveInstance(ctx, "allegro", strArg(args, "instance_id"))
	if err != nil {
		return nil, err
	}
	scope := strArg(args, "scope")
	if scope == "" {
		scope = "board"
	}
	resp, err := protocol.Call(ctx, inst, "inspect", map[string]any{
		"scope": scope,
		"limit": intArg(args, "limit", 200),
	}, 60*time.Second)
	if err != nil {
		return nil, err
	}
	return decodeEvalPayload(resp)
}

func (s *Server) toolAllegroLocate(ctx context.Context, args map[string]any) (any, error) {
	inst, err := protocol.ResolveInstance(ctx, "allegro", strArg(args, "instance_id"))
	if err != nil {
		return nil, err
	}
	action := strings.ToLower(strings.TrimSpace(strArg(args, "action")))
	if action == "" {
		if strArg(args, "net") != "" {
			action = "net"
		} else if strArg(args, "refdes") != "" {
			action = "refdes"
		} else {
			action = "clear"
		}
	}
	resp, err := protocol.Call(ctx, inst, "locate", map[string]any{
		"action": action,
		"refdes": strArg(args, "refdes"),
		"net":    strArg(args, "net"),
		"zoom":   boolArgDefault(args, "zoom", true),
	}, 30*time.Second)
	if err != nil {
		return nil, err
	}
	return decodeEvalPayload(resp)
}

func (s *Server) toolAllegroBoardOps(ctx context.Context, args map[string]any) (any, error) {
	action := strings.ToLower(strings.TrimSpace(strArg(args, "action")))
	if action == "" {
		return nil, fmt.Errorf("parameter 'action' is required")
	}
	inst, err := protocol.ResolveInstance(ctx, "allegro", strArg(args, "instance_id"))
	if err != nil {
		return nil, err
	}
	forward := map[string]any{}
	for k, v := range args {
		if k != "instance_id" {
			forward[k] = v
		}
	}
	resp, err := protocol.Call(ctx, inst, "board_ops", forward, 60*time.Second)
	if err != nil {
		return nil, err
	}
	return decodeEvalPayload(resp)
}

func (s *Server) toolAllegroEvalSkill(ctx context.Context, args map[string]any) (any, error) {
	code := strArg(args, "code")
	if strings.TrimSpace(code) == "" {
		return nil, fmt.Errorf("parameter 'code' is required")
	}
	inst, err := protocol.ResolveInstance(ctx, "allegro", strArg(args, "instance_id"))
	if err != nil {
		return nil, err
	}
	timeout := time.Duration(intArg(args, "timeout_ms", 60000)) * time.Millisecond
	resp, err := protocol.Call(ctx, inst, "eval_skill", map[string]any{
		"code_b64": protocol.EncodeB64(code),
	}, timeout)
	if err != nil {
		return nil, err
	}
	return decodeEvalPayload(resp)
}

func (s *Server) toolAllegroLoadScript(ctx context.Context, args map[string]any) (any, error) {
	p := strArg(args, "path")
	if strings.TrimSpace(p) == "" {
		return nil, fmt.Errorf("parameter 'path' is required")
	}
	inst, err := protocol.ResolveInstance(ctx, "allegro", strArg(args, "instance_id"))
	if err != nil {
		return nil, err
	}
	timeout := time.Duration(intArg(args, "timeout_ms", 120000)) * time.Millisecond
	resp, err := protocol.Call(ctx, inst, "load_file", map[string]any{
		"path_b64": protocol.EncodeB64(p),
	}, timeout)
	if err != nil {
		return nil, err
	}
	return decodeEvalPayload(resp)
}

func (s *Server) toolAllegroBackupBoard(ctx context.Context, args map[string]any) (any, error) {
	boardPath := strings.TrimSpace(strArg(args, "board_path"))
	if boardPath == "" {
		inst, err := protocol.ResolveInstance(ctx, "allegro", strArg(args, "instance_id"))
		if err != nil {
			return nil, err
		}
		if len(inst.Designs) == 0 {
			return nil, fmt.Errorf("no open board reported by Allegro instance %s", inst.InstanceID)
		}
		boardPath = inst.Designs[0]
	}
	backupPath, n, err := protocol.BackupFile(boardPath, strArg(args, "backup_dir"))
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"sourcePath": boardPath,
		"backupPath": backupPath,
		"bytes":      n,
	}, nil
}

func (s *Server) toolAllegroSaveBoard(ctx context.Context, args map[string]any) (any, error) {
	inst, err := protocol.ResolveInstance(ctx, "allegro", strArg(args, "instance_id"))
	if err != nil {
		return nil, err
	}
	resp, err := protocol.Call(ctx, inst, "save", nil, 60*time.Second)
	if err != nil {
		return nil, err
	}
	return decodeEvalPayload(resp)
}

func decodeBridgeResponse(resp protocol.Response) (any, error) {
	if resp.Status != "OK" {
		detail, _ := protocol.DecodeB64(resp.DetailB64)
		if detail != "" {
			return nil, fmt.Errorf("[%s] %s\n%s", resp.Error, resp.Message, detail)
		}
		return nil, fmt.Errorf("[%s] %s", resp.Error, resp.Message)
	}
	var out any
	if err := json.Unmarshal(resp.Result, &out); err != nil {
		return string(resp.Result), nil
	}
	return out, nil
}

func decodeEvalPayload(resp protocol.Response) (any, error) {
	if resp.Status != "OK" {
		detail, _ := protocol.DecodeB64(resp.DetailB64)
		if detail != "" {
			return nil, fmt.Errorf("[%s] %s\n%s", resp.Error, resp.Message, detail)
		}
		return nil, fmt.Errorf("[%s] %s", resp.Error, resp.Message)
	}
	var raw struct {
		OK           bool   `json:"ok"`
		Path         string `json:"path,omitempty"`
		ResultB64    string `json:"result_b64,omitempty"`
		OutputB64    string `json:"output_b64,omitempty"`
		ErrorB64     string `json:"error_b64,omitempty"`
		ErrorInfoB64 string `json:"errorInfo_b64,omitempty"`
	}
	if err := json.Unmarshal(resp.Result, &raw); err != nil {
		return string(resp.Result), nil
	}
	resText, _ := protocol.DecodeB64(raw.ResultB64)
	outText, _ := protocol.DecodeB64(raw.OutputB64)
	errText, _ := protocol.DecodeB64(raw.ErrorB64)
	errInfo, _ := protocol.DecodeB64(raw.ErrorInfoB64)

	if !raw.OK {
		if errInfo != "" {
			return nil, fmt.Errorf("script error: %s\n%s", errText, errInfo)
		}
		return nil, fmt.Errorf("script error: %s", errText)
	}
	out := map[string]any{
		"ok":     true,
		"result": resText,
	}
	if outText != "" {
		out["output"] = outText
	}
	if raw.Path != "" {
		out["path"] = raw.Path
	}
	return out, nil
}
