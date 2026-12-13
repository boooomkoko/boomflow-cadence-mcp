# boomflow-cadence-mcp

**Universal Model Context Protocol (MCP) Server for Cadence OrCAD Capture CIS & Allegro PCB Editor**

[English](README.md) | [简体中文](README.zh-CN.md)

[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.24%2B-00ADD8.svg)](go.mod)
[![MCP](https://img.shields.io/badge/MCP-2024--11--05%20%7C%202025--03--26-purple.svg)](docs/protocol.md)
[![Platform](https://img.shields.io/badge/Platform-Windows%20(Cadence%20SPB)-lightgrey.svg)](#supported-cadence-versions)

`boomflow-cadence-mcp` is a **zero-dependency, single-binary MCP server** that lets AI coding and hardware agents (**Claude Desktop, Claude Code, Cursor, Antigravity, Codex, Windsurf, Cline**) inspect and automate live **Cadence OrCAD Capture** schematics (via Tcl/DBO) and **Cadence Allegro PCB Editor** layouts (via SKILL) over a secure, generic local bridge.

> **Why generic bridges?**  
> Instead of hardcoding a new bridge command every time you need a new schematic or PCB automation feature, `boomflow-cadence-mcp` installs one tiny universal script in OrCAD Capture (`capture_mcp_bridge.tcl`) and one in Allegro (`allegro_mcp_bridge.il`). Your AI assistant gets structured read-only inspection, safe pre-edit backups, arbitrary UTF-8 Tcl/DBO and SKILL execution, verified saves, and built-in Cadence API guides out of the box.

---

## Key Features

- **Zero Runtime Dependencies**: Compiled as a single static Go binary (`boomflow-cadence-mcp.exe`) using the Go standard library only — **no Node.js, no Python, no npm, no MSVC required** on hardware engineers' Windows workstations.
- **OrCAD Capture Universal Bridge (Pure Tcl 8.4 & 8.6 — SPB 16.6–24.1+)**: Works inside both Capture 16.6 (`tcl84.dll`, via zero-overhead Tcl 8.4 compatibility shims + pure-Tcl Base64 fallback) and Capture 17.2–24.1+ (`tcl86`), with UTF-8 Base64 framing, Make Root schematic scoping, O(1) navigation, safe batch property/NC/`.olb` operations, and verified `SavePage` + `DboSession_SaveDesign`.
- **Allegro PCB Universal Bridge (Hardened SKILL + Built-in Go Relay)**: Spawns `boomflow-cadence-mcp.exe relay` via `ipcBeginProcess` with 500ms deferred startup (avoids large-board `cdsServIpc` timeouts), 12s `READY` watchdog, stderr timeout recovery, exponential backoff, stale `cid` filtering, O(1) bounded `tconc` queue, and `mtime:size` script hot-reload (`bfmcp_ensure_loaded`).
- **Multi-Version SPB Discovery & Multi-Instance Auto-Connect**: Discovers all Cadence SPB / OrCAD installations (`16.6–25.1+`) via Windows Registry, environment variables, `PATH`, and drives `C:`–`H:`. Open multiple Capture or Allegro windows simultaneously — each bridge binds the next free loopback port (`18330–18349` for Capture, `18350–18369` for Allegro) and registers under `%LOCALAPPDATA%\boomflow-cadence-mcp\instances\`.
- **Secure by Default**:
  - Binds **strictly to `127.0.0.1`** loopback only.
  - Generates a **random 256-bit per-session secret token** (no hardcoded credentials!) with Challenge + HMAC-SHA256 authentication.
  - Supports `--readonly` mode for safe auditing/review sessions.
  - Built-in `.DSN` and `.brd` timestamped backup tools.
- **Built-in OTA Update Check & Fallback Self-Update**: Automatically notifies about newer releases (24h cached, offline-safe, zero GitHub API rate limit) and bridge version drift for **both Capture & Allegro** in `cadence_list_instances` / `doctor`. Upgrade anytime via `boomflow-cadence-mcp.exe update` with strict `SHA256SUMS.txt` verification, automatic mirror fallback (`BOOMFLOW_MCP_RELEASE_BASE_URL` / `BOOMFLOW_MCP_FALLBACK_RELEASE_BASE_URL`), Windows locked-`.exe` atomic swap, and live Capture hot-reload.
- **Built-in Cadence Engineering Knowledge (MCP Resources)**: Ships battle-tested OrCAD Capture DBO and Allegro SKILL engineering guides (`cadence://docs/capture-dbo-guide`, `cadence://docs/allegro-skill-guide`) synced with BoomFlow's production lessons so AI models avoid common SWIG/DBO and SKILL pitfalls on the first try.

---

## Architecture

```text
Any MCP Client (Claude Desktop / Claude Code / Cursor / Antigravity / Codex / Windsurf)
        │  MCP (JSON-RPC 2.0 over stdio)
        ▼
┌────────────────────────────────────────────────────────────────────┐
│  boomflow-cadence-mcp.exe (Single Go Binary — Zero Dependencies)   │
│  • Auto-discovers running Capture & Allegro instances              │
│  • Per-session random 256-bit token + HMAC-SHA256 auth             │
│  • 15 MCP Tools + 3 Embedded Docs Resources + 2 Workflow Prompts   │
│  • Optional --readonly mode & pre-edit .DSN/.brd backups           │
└───────────────┬──────────────────────────────────┬─────────────────┘
                │ 127.0.0.1:18330-18349            │ 127.0.0.1:18350-18369
                │ (Challenge + HMAC / Token)       │ (Challenge + HMAC-SHA256)
                ▼                                  ▼
┌──────────────────────────────┐   ┌─────────────────────────────────┐
│ OrCAD Capture CIS            │   │ boomflow-cadence-mcp.exe relay  │
│ bridges/capture_mcp_bridge   │   │  (IPC stdio <-> loopback TCP)   │
│ .tcl (Pure Tcl, capAutoLoad) │   └────────────────┬────────────────┘
│ • ping / inspect / save      │                    │ ipcBeginProcess
│ • eval_tcl / run_file (UTF-8)│                    ▼
└──────────────────────────────┘   ┌─────────────────────────────────┐
                                   │ Cadence Allegro PCB Editor      │
                                   │ bridges/allegro_mcp_bridge.il   │
                                   │ (allegro.ilinit, bfmcp_* cmd)   │
                                   │ • EVAL / LOAD_EVAL / LOAD_FILE  │
                                   └─────────────────────────────────┘
```

---

## Supported Cadence Versions

- **Cadence OrCAD Capture / Capture CIS**: SPB **16.6 (Tcl 8.4)**, 17.2, 17.4, 22.1, 23.1, 24.1+ (Windows)
- **Cadence Allegro PCB Editor / OrCAD PCB Designer**: SPB **16.6**, 17.2, 17.4, 22.1, 23.1, 24.1+ (Windows)

---

## Quick Start

### 1. Download or Build

**Option A — Download prebuilt binary** from [GitHub Releases](../../releases):  
Download `boomflow-cadence-mcp-windows-amd64.exe` (rename to `boomflow-cadence-mcp.exe`).

**Option B — Build from source** (Go 1.24+, zero external dependencies):
```powershell
git clone https://github.com/boooomkoko/boomflow-cadence-mcp.git
cd boomflow-cadence-mcp
go build -trimpath -ldflags "-s -w" -o bin/boomflow-cadence-mcp.exe ./cmd/boomflow-cadence-mcp
```

### 2. One-Command Cadence Bridge Installation

Run:
```powershell
.\bin\boomflow-cadence-mcp.exe install
```
This automatically:
1. Copies `boomflow-cadence-mcp.exe` and the embedded universal bridge scripts into `%LOCALAPPDATA%\boomflow-cadence-mcp\`.
2. Detects your Cadence `SPB_Data` / `OrCAD_Capture` and `pcbenv` directories.
3. Installs the Capture autoload hook (`bfmcp_autoload.tcl`) and patches `allegro.ilinit` cleanly (reversible anytime via `boomflow-cadence-mcp.exe uninstall`).
4. Prints the ready-to-paste MCP client JSON configuration.

> **Using an already-open OrCAD Capture or Allegro window without restarting?**  
> - In **OrCAD Capture** (`View -> Command Window`):
>   ```tcl
>   source {C:/Users/<YourUser>/AppData/Local/boomflow-cadence-mcp/bridges/capture_mcp_bridge.tcl}
>   ```
> - In **Allegro PCB Editor** (Command Window):
>   ```skill
>   skill load("C:/Users/<YourUser>/AppData/Local/boomflow-cadence-mcp/bridges/allegro_mcp_bridge.il")
>   ```

Verify live connectivity or upgrade to the latest release at any time:
```powershell
%LOCALAPPDATA%\boomflow-cadence-mcp\bin\boomflow-cadence-mcp.exe doctor
%LOCALAPPDATA%\boomflow-cadence-mcp\bin\boomflow-cadence-mcp.exe list
%LOCALAPPDATA%\boomflow-cadence-mcp\bin\boomflow-cadence-mcp.exe update --check
%LOCALAPPDATA%\boomflow-cadence-mcp\bin\boomflow-cadence-mcp.exe update
```

> **Air-gapped / custom mirror options**:
> - Set `BOOMFLOW_MCP_NO_UPDATE_CHECK=1` to disable automatic background update checks completely.
> - Set `BOOMFLOW_MCP_RELEASE_BASE_URL=https://<your-mirror>/boooomkoko/boomflow-cadence-mcp` (comma-separated list supported) to use a custom mirror or proxy; automatically falls back to GitHub Releases unless `BOOMFLOW_MCP_FALLBACK_RELEASE_BASE_URL=none` is set.

### 3. Configure Your AI / MCP Client

Add `boomflow-cadence` to your MCP client configuration (replace `<YourUser>` with your Windows username):

#### Claude Desktop / Antigravity / Cursor / Windsurf (`mcpServers`)
```json
{
  "mcpServers": {
    "boomflow-cadence": {
      "command": "C:\\Users\\<YourUser>\\AppData\\Local\\boomflow-cadence-mcp\\bin\\boomflow-cadence-mcp.exe",
      "args": ["serve"]
    }
  }
}
```

#### Read-Only Audit Mode (Safe Review Only)
```json
{
  "mcpServers": {
    "boomflow-cadence": {
      "command": "C:\\Users\\<YourUser>\\AppData\\Local\\boomflow-cadence-mcp\\bin\\boomflow-cadence-mcp.exe",
      "args": ["serve", "--readonly"]
    }
  }
}
```

#### Claude Code CLI
```powershell
claude mcp add boomflow-cadence -- "$env:LOCALAPPDATA\boomflow-cadence-mcp\bin\boomflow-cadence-mcp.exe" serve
```

---

## MCP Tools Reference

| Tool | Target | Mode | Description |
| :--- | :--- | :--- | :--- |
| `cadence_list_instances` | Both | Read-only | Discover all running Capture & Allegro bridge instances with live ping latency, bridge drift warnings, and open design paths |
| `capture_inspect` | OrCAD Capture | Read-only | Inspect open designs (`rootSchematic`), pages (`isMetric`, `isRoot`), page summary, parts (with `DboSchematicNet` pin tables), selection, effective properties (`editable`/`readOnly`), Make Root off-page audit, or BOM |
| `capture_locate` | OrCAD Capture | Read-only | Jump to schematic page and select/zoom to a component (`ref`/`object_id`, O(1) fast path) or select off-page connectors by net name |
| `capture_batch_edit` | OrCAD Capture | Read/Write | Safe high-precision edits: batch update/delete editable part properties, NC/DNP marking (with `COLOR0`-pink fix), `.olb` placement (with stale lib cache eviction), or switch active open `.DSN` |
| `capture_eval_tcl` | OrCAD Capture | Read/Write | Execute arbitrary UTF-8 Tcl/DBO code in Capture's main thread and return result + `::BoomFlowMCP::emit` log + full `::errorInfo` |
| `capture_run_script` | OrCAD Capture | Read/Write | Execute a local `.tcl` file via `source -encoding utf-8` (with SPB 16.6 Tcl 8.4 safe fallback) |
| `capture_backup_design` | OrCAD Capture | Read-only | Create a timestamped backup copy of the open `.DSN` file on disk before modifying |
| `capture_save_design` | OrCAD Capture | Read/Write | Explicitly run `SavePage` + `DboSession_SaveDesign` and verify `remainingModifiedPages == 0` |
| `allegro_inspect` | Allegro PCB | Read-only | Inspect board metadata, etch layers, components (with `xy`/`rot`/`mirror`), nets, selection, DRC markers, stackup cross-section (`axlGetXSection`), DFM preflight (outline/dynamic shapes/ratsnest/HDI via spans), library paths, or live ENV shortcuts |
| `allegro_locate` | Allegro PCB | Read-only | Cross-probe in Allegro: highlight & zoom to component(s) (`refdes`), highlight & zoom to a `net`, or `clear` temporary highlights |
| `allegro_board_ops` | Allegro PCB | Read/Write | Zero-dialog board utilities: instant `mil`/`mm` grid switch (`quick_grid`), 6 calibrated 192-color themes + restore (`color_preset`), library path management (`lib_paths`), live `funckey`/`alias` hot-apply (`env_shortcuts`), and batch `.dra` export (`export_symbols`) |
| `allegro_eval_skill` | Allegro PCB | Read/Write | Execute single-line or multi-line SKILL scripts (auto-staged for large code & large return payloads) |
| `allegro_load_script` | Allegro PCB | Read/Write | Load and execute a local `.il` SKILL file |
| `allegro_backup_board` | Allegro PCB | Read-only | Create a timestamped backup copy of the open `.brd` file on disk |
| `allegro_save_board` | Allegro PCB | Read/Write | Save the active Allegro `.brd` design via `axlSaveDesign` |

## Embedded MCP Resources & Prompts

| Resource / Prompt | Description |
| :--- | :--- |
| `cadence://docs/capture-dbo-guide` | OrCAD Capture Tcl/DBO & UI placement cheat sheet (NULL-handle crash prevention, `PlaceWire`/`PlaceOffPage` metric & imperial coordinates, highlight boxes, `DboSchematicNet` verification, Design Cache cloning, `ReplaceInst`, `SavePage`, UTF-8) |
| `cadence://docs/allegro-skill-guide` | Allegro PCB SKILL `axl*` cheat sheet and safe mutation guidelines |
| `cadence://docs/protocol` | Open wire protocol & security specification |
| `capture_safe_edit_workflow` | Prompt template guiding AI through inspect -> backup -> edit -> verify -> save in OrCAD Capture |
| `allegro_safe_edit_workflow` | Prompt template guiding AI through inspect -> backup -> edit -> verify -> save in Allegro PCB |

---

## Real-World AI Workflow Examples

Once connected, you can ask your AI assistant directly:

- **Batch update schematic symbols from a PDF datasheet**:  
  *"Inspect page `90.BTB` in my open OrCAD DSN, back up the DSN, split the two shared 100-pin BTB connectors into separate Design Cache packages, fill all 200 pin names from this datasheet PDF (`PinDef/Ball/Voltage/Pull`), widen the symbol boxes so text doesn't overlap, verify 0 mismatches, and save."*
- **Schematic power-domain & pin-mux audit**:  
  *"Inspect all `GPIO0_*` pins across the open schematic and flag any 1.8V vs 3.3V IO power domain mismatches."*
- **Vector PDF block diagram redraw**:  
  *"Create a new schematic page and draw this datasheet block diagram as native editable OrCAD Capture graphics and labels."*
- **Allegro PCB inspection & automation**:  
  *"Summarize all DRC errors and unplaced components in my open Allegro board, and list every connector's coordinates and rotation."*

---

## Security Model

Because executing Tcl/DBO or SKILL allows full automation inside your CAD session, `boomflow-cadence-mcp` enforces defense-in-depth by default:

1. **Loopback-Only Binding**: Bridges bind exclusively to `127.0.0.1` and the MCP client refuses any non-loopback host.
2. **Per-Session Random Secrets**: Every bridge startup generates a fresh 256-bit random token stored in `%LOCALAPPDATA%\boomflow-cadence-mcp\instances\` (user-private directory) — never hardcoded in source code.
3. **Challenge-Response Auth**: Every TCP connection is authenticated via random challenge + HMAC-SHA256 (with strict per-session token fallback on Capture installs lacking Tcllib `sha256`).
4. **Redacted Discovery**: `cadence_list_instances` never exposes session tokens to the LLM/MCP output.
5. **Read-Only Mode & Pre-Edit Backups**: Pass `--readonly` for review-only agents, and use `capture_backup_design` / `allegro_backup_board` before mutating designs.

---

## Troubleshooting

- **Capture bridge doesn't auto-start on launch**: Run `boomflow-cadence-mcp.exe install --system` to also register in `<CDSROOT>\tools\capture\tclscripts\capAutoLoad`, or run `source {.../capture_mcp_bridge.tcl}` in Capture's `View -> Command Window`.
- **Allegro doesn't start the relay**: Run `bfmcp_status` in Allegro's Command Window, verify `allegro.ilinit` contains the `boomflow-cadence-mcp` block, and confirm `cdsServIpc` is in PATH (standard in Cadence SPB).
- **UI tab still shows `*` after `capture_save_design`**: DBO saved the `.DSN` cleanly to disk (`remainingModifiedPages == []`); press `Ctrl+S` once inside Capture's schematic canvas to refresh the UI tab indicator.

---

## Recommended GitHub Repository Topics

For easy discovery by developers and AI search engines, add these topics to your GitHub repository:

`mcp` `mcp-server` `model-context-protocol` `cadence` `orcad` `orcad-capture` `allegro` `allegro-pcb` `eda` `pcb-design` `schematic` `tcl` `skill` `hardware-engineering` `ai-agent`

---

## BoomFlow Ecosystem

- **`boomflow-cadence-mcp`** *(this repository)*: Ultra-lightweight (~5 MB) zero-dependency standalone MCP server for AI agents working directly inside OrCAD Capture & Allegro PCB Editor.
- **[BoomFlow Desktop](https://github.com/boooomkoko/BoomFlow)**: Full 21-tool desktop EDA workbench (Tauri v2 + Rust) featuring Gerber V2 & Fab Drawing PDF engine, LCSC one-click component library creator + STEP logo cleaner, local Footprint Hub, Interactive HTML BOM (iBOM), PCB Full-Layer Diff, Vector Silkscreen, and Excel-like Capture Property Manager & `.xlsx` BOM. Both tools use isolated namespaces (`bfmcp_*` vs `boomflow_*`) and work side by side without conflicts.

---

## License

[MIT](LICENSE)
