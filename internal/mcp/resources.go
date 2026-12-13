package mcp

import (
	"fmt"

	assets "github.com/boooomkoko/boomflow-cadence-mcp"
)

type ResourceDef struct {
	URI         string
	Name        string
	Description string
	MimeType    string
	Text        string
}

type PromptDef struct {
	Name        string
	Description string
	Arguments   []map[string]any
	Render      func(args map[string]string) string
}

func (s *Server) buildResources() []ResourceDef {
	return []ResourceDef{
		{
			URI:         "cadence://docs/capture-dbo-guide",
			Name:        "OrCAD Capture Tcl/DBO Engineering Guide",
			Description: "Battle-tested OrCAD Capture SWIG/DBO & UI Tcl patterns (SPB 16.6-24.1+): NULL-handle crash prevention, COLOR0=Pink vs Default(48) color trap, DboSession::RemoveLib .olb cache eviction, 4-arg DboEffectivePropsIter, Make Root scoping, PlaceWire/PlaceOffPage metric/imperial coords, DboSchematicNet verification, Tcl 8.4 (16.6) rules, and SavePage+SaveDesign.",
			MimeType:    "text/markdown",
			Text:        assets.CaptureDBOGuide,
		},
		{
			URI:         "cadence://docs/allegro-skill-guide",
			Name:        "Cadence Allegro PCB SKILL Engineering Guide",
			Description: "Battle-tested Allegro PCB Editor SKILL patterns (SPB 16.6-24.1+): axlDBGetDesign, stackup/DFM/paths/shortcuts, ads_sdart env reload trap, axlOpenDesignForBatch(\"wfl\"), axlLoadSymbol/pad->figure/axlPathSegGet 17.2 pitfalls, axlUIAppMode restore, axlRunBatchDBProgram safety, axlStepSet calibration, and Qt -nographic dock protection.",
			MimeType:    "text/markdown",
			Text:        assets.AllegroSKILLGuide,
		},
		{
			URI:         "cadence://docs/protocol",
			Name:        "BoomFlow Cadence MCP Bridge Wire Protocol",
			Description: "Open specification of the loopback TCP + Challenge/HMAC-SHA256 + instance registry protocol shared by Capture and Allegro bridges.",
			MimeType:    "text/markdown",
			Text:        assets.ProtocolGuide,
		},
	}
}

func (s *Server) buildPrompts() []PromptDef {
	return []PromptDef{
		{
			Name:        "capture_safe_edit_workflow",
			Description: "Recommended safe end-to-end workflow for editing an open OrCAD Capture .DSN design.",
			Arguments: []map[string]any{
				{"name": "goal", "description": "What schematic change to perform", "required": true},
			},
			Render: func(args map[string]string) string {
				return fmt.Sprintf(`Goal: %s

Follow this safe OrCAD Capture workflow using boomflow-cadence-mcp:
1. Call cadence_list_instances(app="capture") to confirm the target Capture instance and open .DSN path.
2. Read cadence://docs/capture-dbo-guide if writing non-trivial DBO or UI placement Tcl scripts.
3. Call capture_inspect to inspect target schematic pages (note isMetric), parts, and pins before making any edits.
4. Call capture_backup_design to create a timestamped backup of the .DSN on disk.
5. Apply edits cleanly via capture_eval_tcl or capture_run_script (UTF-8 safe): wrap logic in a proc, guard all DBO handles against "NULL", and use native UI placement commands (OPage/PlaceWire/PlaceOffPage/PlaceRectangle) with GetIsMetric-aware coordinates for wiring edits.
6. Call capture_inspect again (or run a read-only DboSchematicNet verification script) to confirm 0 mismatches and zero unintended changes.
7. Call capture_save_design and verify designOK=1 and remainingModifiedPages=[].`, args["goal"])
			},
		},
		{
			Name:        "allegro_safe_edit_workflow",
			Description: "Recommended safe end-to-end workflow for editing an open Cadence Allegro .brd design.",
			Arguments: []map[string]any{
				{"name": "goal", "description": "What PCB edit or audit to perform", "required": true},
			},
			Render: func(args map[string]string) string {
				return fmt.Sprintf(`Goal: %s

Follow this safe Cadence Allegro PCB workflow using boomflow-cadence-mcp:
1. Call cadence_list_instances(app="allegro") to confirm the running Allegro instance and .brd path.
2. Read cadence://docs/allegro-skill-guide for SKILL API conventions.
3. Call allegro_inspect(scope="board") (and relevant scopes: layers, components, nets, drc, selection).
4. Call allegro_backup_board before modifying the board.
5. Run your SKILL automation via allegro_eval_skill or allegro_load_script.
6. Re-inspect to verify results, then call allegro_save_board.`, args["goal"])
			},
		},
	}
}
