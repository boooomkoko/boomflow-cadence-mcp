# Changelog

All notable changes to `boomflow-cadence-mcp` are documented in this file.

## [v0.3.3] - 2026-12-24

### Allegro Bridge Trigger Registration Fix

- **Allegro SKILL Bridge (`bridges/allegro_mcp_bridge.il`) — Eliminate Duplicate `open` / `save` Trigger Warnings**:
  - Removed the redundant `bfmcp_register_design_triggers()` call inside the `READY:` handshake handler of `bfmcp_handle_stdout_line`, keeping a single load-time lifecycle registration.
  - Updated `bfmcp_register_design_triggers()` to call `axlTriggerClear('open 'bfmcp_open_trigger)` and `axlTriggerClear('save 'bfmcp_save_trigger)` prior to `axlTriggerSet`, ensuring hot-reloads and multi-`ilinit` environments remain statelessly idempotent without `*WARNING* Function bfmcp_open_trigger / bfmcp_save_trigger already registered` spam in Allegro's Command window.
  - Added regression assertions in `internal/mcp/server_test.go` verifying `axlTriggerClear` usage and single lifecycle registration.

### 中文更新说明

- **消除 Allegro 桥接启动及热重载时 `bfmcp_open_trigger` / `bfmcp_save_trigger` 重复注册警告**：
  - 移除 `bridges/allegro_mcp_bridge.il` 中 `READY:` 握手回调里多余的 `bfmcp_register_design_triggers()` 调用，仅保留脚本加载期的单次生命周期注册。
  - 在 `bfmcp_register_design_triggers()` 中调用 `axlTriggerSet` 前先执行 `axlTriggerClear`，确保脚本热重载或多份 `allegro.ilinit` 环境下完全幂等、不再在 Allegro Command 窗口刷出 `*WARNING* Function bfmcp_open_trigger / bfmcp_save_trigger already registered`。
  - 在 `internal/mcp/server_test.go` 补充回归断言约束。

### Upgrade Notes / 升级提示

- **Upgrading from `v0.3.2`**: Run `boomflow-cadence-mcp.exe update` (or `install`) to update the binary and refresh `allegro_mcp_bridge.il`, then reload the bridge or restart Allegro.
- **从 `v0.3.2` 升级**：运行 `boomflow-cadence-mcp.exe update`（或 `install`）自动更新二进制并刷新内置 `allegro_mcp_bridge.il`，随后重新加载脚本或重启 Allegro 即可消除警告。

## [v0.3.2] - 2026-12-23

### OrCAD Capture Bridge Stability Fix

- **OrCAD Capture Tcl Bridge (`bridges/capture_mcp_bridge.tcl`) — Fix Double-Free Crash on Edit Part Window Close**:
  - Added untracked handle helpers (`makeUntrackedCString`/`deleteUntrackedCString`, `makeUntrackedInt`/`deleteUntrackedInt`, and `makeUntrackedDboValueType`/`deleteUntrackedDboValueType`) using `bAddToReleaseList = 0` or `*AppOwned` so manually deleted DBO helper handles are never left inside Cadence's global `DboTclHelper_sReleaseAllCreatedPtrs` tracking set.
  - Updated `getCString` and `getPartEffectiveProps` (also explicitly deleting temporary `$retSt` and `$iterObj` handles) to prevent C++ heap double-free crashes when OrCAD Capture closes an Edit Part window (e.g. `capCheckPackageOnPartWindowClose`) or runs `DboTclHelper_sReleaseAllCreatedPtrs`.
  - Added regression assertions in `internal/mcp/server_test.go` enforcing presence of the untracked handle helpers in the embedded Capture bridge.

### 中文更新说明

- **修复 OrCAD Capture 编辑器件关闭窗口时因 DBO 句柄双释放（Double-Free）导致的闪退问题**：
  - 在 `bridges/capture_mcp_bridge.tcl` 中新增 `makeUntrackedCString`/`deleteUntrackedCString`、`makeUntrackedInt`/`deleteUntrackedInt` 与 `makeUntrackedDboValueType`/`deleteUntrackedDboValueType` 未跟踪分配/释放辅助函数（优先传 `bAddToReleaseList = 0` 或调用 `*AppOwned`），避免手动释放后句柄仍残留在 Cadence 全局 `DboTclHelper_sReleaseAllCreatedPtrs` 集合中。
  - 同步改造 `getCString` 与 `getPartEffectiveProps`（并补充释放临时 `$retSt` 与 `$iterObj`），根治在 Capture 中执行属性读取后关闭 Edit Part 窗口触发 C++ 堆双释放崩溃的问题；在 `internal/mcp/server_test.go` 补充回归断言。

### Upgrade Notes / 升级提示

- **Upgrading from `v0.3.1`**: Run `boomflow-cadence-mcp.exe update` to update the binary, refresh the embedded bridge scripts, and hot-reload running OrCAD Capture sessions automatically.
- **从 `v0.3.1` 升级**：运行 `boomflow-cadence-mcp.exe update` 即可自动更新二进制、刷新内置桥接脚本并对已运行的 OrCAD Capture 会话完成热重载。

## [v0.3.1] - 2026-12-18

### Cadence SPB 25.1 Compatibility & Allegro Bridge Fixes

- **Allegro SKILL Bridge (`bridges/allegro_mcp_bridge.il`) — Fix `Identify DC Nets` DBID Invalidation (`dbid:removed`)**:
  - Removed the repeating 3-second `axlUIWTimerAdd(nil 3000 nil 'bfmcp_push_design_cb)` design-polling timer (`DesignTimerId`). In Allegro SKILL, returning from a top-level timer callback invalidates cached database IDs held by open interactive SKILL forms (such as `Logic -> Identify DC Nets`'s `_idnForm->_Nets`, causing `Invalid database id argument - dbid:removed` when selecting nets or editing voltage).
  - Replaced polling with native single-argument `axlTriggerSet('open 'bfmcp_open_trigger)` and `axlTriggerSet('save 'bfmcp_save_trigger)` triggers (scheduling a one-shot 200ms post-save refresh only on `Save As` rename), plus legacy timer cleanup on hot-reload/reconnect and opportunistic design-path refresh on incoming requests.
- **Allegro Shortcut Tools (`internal/relay/allegro_ops.go`) — Fix SPB 25.1 `funckey` False Read-Only Protection**:
  - In Cadence SPB 25.1, `axlIsProtectAlias(key)` returns `t` for all `funckey` bindings (internal guard against alias overwrite), even though `axlSetFunckey` modifies them normally.
  - Updated `allegro_inspect` (`scope="shortcuts"`) to skip `axlIsProtectAlias` for `funckey` entries and only check read-only protection on true aliases.
  - Updated `allegro_board_ops` (`action="env_shortcuts"`: `set_funckey` / `set_alias` / `unset_funckey` / `unset_alias`) to detect active funckeys via `axlGetFunckey`, avoiding false read-only rejection (including `funckey -> alias` switching) and suppressing spurious read-only alias warnings on `axlSetAlias(k nil)`.

### 中文更新说明

- **修复 Allegro 3 秒定时轮询导致 `Identify DC Nets` 弹窗 DBID 失效（`dbid:removed`）**：
  - 移除 `bridges/allegro_mcp_bridge.il` 中每 3 秒重复触发的 `DesignTimerId` 定时器，避免顶层回调返回时清空 `Logic -> Identify DC Nets` 等交互式 SKILL 表单缓存的 DBID（导致点击网络/修改电压报 `Invalid database id argument - dbid:removed`）。
  - 改用单参数 `axlTriggerSet('open / 'save)` 原生事件触发器推送设计路径变更（`Save As` 改名时通过一次性 200ms 延迟在落盘后复核），热重载/重连时自动回收旧版残留定时器，并在处理请求时顺带兜底刷新。
- **修复 Cadence SPB 25.1 下快捷键工具将所有 `funckey` 误判为只读保护的问题**：
  - 修复 `allegro_inspect`（`shortcuts`）对所有 `funckey` 误标 `[protected]` 的问题；
  - 修复 `allegro_board_ops`（`env_shortcuts`）因 `axlIsProtectAlias` 在 SPB 25.1 对所有 `funckey` 返回 `t` 导致的设置/解绑/类型切换失败，改为通过 `axlGetFunckey` 区分运行时 `funckey` 与 `alias`，仅对非 `funckey` 执行只读预检与前置 `axlSetAlias(k nil)` 清理。

### Upgrade Notes / 升级提示

- **Upgrading from `v0.3.0`**: Run `boomflow-cadence-mcp.exe update` to update the binary and refresh the embedded bridge scripts, then reload `allegro_mcp_bridge.il` (or restart Allegro) to clear the legacy 3s repeating timer in any already-open Allegro session.
- **从 `v0.3.0` 升级**：运行 `boomflow-cadence-mcp.exe update` 自动更新二进制并刷新内置桥接脚本；对于已打开的 Allegro 窗口，重新 `load` 一次 `allegro_mcp_bridge.il` 或重启 Allegro 即可立即清理旧版 3 秒定时器。

## [v0.3.0] - 2026-12-13

### Major Engineering Migration from Sibling Project BoomFlow (`v0.2.0` → `v0.3.10`)

- **Cadence SPB 16.6 – 24.1+ Full Compatibility & Multi-Version Discovery**:
  - **OrCAD Capture 16.6 (Tcl 8.4) zero-overhead support**: Added guarded `::BoomFlowMCP::lassign`, `::BoomFlowMCP::dict`, `nowMillis`, pure-Tcl RFC 4648 Base64 encoder/decoder fallback, and Tcl 8.4-safe `source` fallback in `capture_mcp_bridge.tcl` (zero overhead on Tcl 8.6; 100% pure ASCII).
  - **Windows Registry & Multi-Drive SPB Discovery (`internal/installer`)**: Zero-dependency `syscall` registry lookup across `HKLM`/`WOW6432Node`/`HKCU` (`Cadence Design Systems`, `Cadence Switch Release`, `Uninstall`), expanded environment variables (`CDSROOT`/`CDSHOME`/`CONCEPT_INST_DIR`/`CHDL_LIB_INST_DIR`/`SIGRITY_EDA_DIR`/`CDS_INST_DIR`/`ALLEGRO_ROOT`/`PATH`), and drives `C:`–`H:` (`SPB_16.6`–`SPB_25.1`, `OrCAD_16.6*`).
  - Enhanced `boomflow-cadence-mcp doctor` and `install` with full detected installation listings, hook configuration status, and bridge drift checks for **both** Capture and Allegro.
- **Allegro Bridge & Relay Reliability Hardening (`allegro_mcp_bridge.il`, `internal/relay`)**:
  - Deferred `500ms` startup via `axlUIWTimerAdd` so loading large `.brd` designs never starves `cdsServIpc` handshakes.
  - Added `12s` READY watchdog, `cdsServIpc` stderr timeout detection (`connection timeout`/`rendezvous timeout`/`cannot launch server`), exponential backoff (`500ms` → `8000ms`, max 5 pre-ready retries), stale `cid` callback filtering, explicit `axlUIWTimerRemove` timer cleanup, bounded O(1) `tconc` queue (`max 64`), graceful `SHUTDOWN` handshake, `EVENT:` stdin tolerance, duplicate request ID guard, `--bridge-version` reporting, and `bfmcp_ensure_loaded` `mtime:size` script hot-reload.
- **Expanded MCP Toolset (11 → 15 Tools) & High-Value Inspection Scopes**:
  - **`capture_inspect`** upgraded with Make Root (`rootSchematic`/`isRoot`) metadata plus 3 new read-only scopes: `properties` (official 4-arg `DboEffectivePropsIter` with exact `editable`/`readOnly` flags), `offpage_audit` (Make Root scoped missing/orphan cross-page audit excluding Power/Ground globals), and `bom`.
  - **`capture_locate`** *(new, read-only)*: O(1) `OPage` + `SelectObjectById` + Zoom navigation for parts and off-page nets.
  - **`capture_batch_edit`** *(new, write-guarded)*: batch `update_properties` (with read-only protection & `DboTclHelper_sEvalPage`/`ZoomRedraw`), `nc_mark` (with the `COLOR0`-pink bug fix using `DboValue_DEFAULT_OBJECT_COLOR = 48`), `place_from_library` (evicting stale `.olb` cache via `DboSession::RemoveLib` with SPB 16.6–24.1 `PlaceNew`/`PlacePart` compatibility), and `set_active_design`.
  - **`allegro_inspect`** upgraded with 4 new read-only scopes: `stackup` (`axlGetXSection`), `dfm` (outline, DRC, out-of-date dynamic shapes, ratsnest, unplaced parts, HDI via spans), `paths` (`axlGetVariableList`), and `shortcuts` (`axlGetFunckey`/`axlGetAlias`).
  - **`allegro_locate`** *(new, read-only)*: cross-probe highlight & zoom to component(s) or nets, plus highlight clearing.
  - **`allegro_board_ops`** *(new, write-guarded)*: zero-dialog `quick_grid` (`mil`/`mm` unit-aware), 6 calibrated 192-color `color_preset` themes + session restore, `lib_paths` (space auto-quoting, broken-path cleanup, session/ENV toggle), live `env_shortcuts` hot-apply, and batch `export_symbols`.
- **Upgraded Embedded Cadence Engineering Guides (`cadence://docs/*`)**:
  - Synced Capture DBO & Allegro SKILL guides with battle-tested pitfalls from BoomFlow (`COLOR0=Pink`/`48=Default`, `RemoveLib`, 4-arg `DboEffectivePropsIter`, Make Root, `ads_sdart` reload trap, `axlOpenDesignForBatch("wfl")`, `axlLoadSymbol`, `pad->figure` & `axlPathSegGet` 17.2 bug, `axlUIAppMode`, `axlStepSet` calibration, Qt `-nographic` dock corruption, `axlDBCloak`).
- **Repository Migration & Multi-Source OTA Fallback**:
  - Migrated module path, release base URL, and documentation from `HappyZK/boomflow-cadence-mcp` to `boooomkoko/boomflow-cadence-mcp`.
  - Added multi-source mirror/fallback OTA support (`BOOMFLOW_MCP_RELEASE_BASE_URL` comma-separated list & `BOOMFLOW_MCP_FALLBACK_RELEASE_BASE_URL`, defaulting fallback to official GitHub Releases).

### 中文更新说明

- **全面兼容 Cadence SPB 16.6 – 24.1+ 与多版本智能发现**：
  - **OrCAD Capture 16.6（Tcl 8.4）零开销兼容**：在 `capture_mcp_bridge.tcl` 中按需注入 `lassign`、`dict`、`nowMillis`、纯 Tcl Base64 回退与 Tcl 8.4 兼容 `source`（Tcl 8.6 零开销，全文件纯 ASCII）。
  - **Windows 注册表 + 多盘符 SPB 多版本自动发现**：通过零外部依赖 `syscall` 扫描注册表（`Cadence Design Systems` / `Cadence Switch Release` / `Uninstall`）、全量环境变量、`PATH` 及 `C:`–`H:` 盘，自动识别 `SPB_16.6`–`SPB_25.1` 与 `OrCAD_16.6*`；`doctor` 与 `cadence_list_instances` 同时支持 Capture 与 Allegro 双端桥接版本漂移告警。
- **Allegro 桥接与中继工业级可靠性加固**：
  - 迁移 BoomFlow v0.3.10 抗阻塞启动方案：`500ms` 延迟拉起、`12s` READY 看门狗、`cdsServIpc` 握手超时 stderr 主动恢复、指数退避重试（`500ms→8000ms` 最多 5 次）、过期 `cid` 回调过滤、定时器显式释放、O(1) 有界 `tconc` 队列、优雅 `SHUTDOWN` 退出与 `bfmcp_ensure_loaded`（`mtime:size` 热重载）。
- **MCP 工具链升级（11 → 15 个工具）与高价值查询扩展**：
  - `capture_inspect` 补齐 Make Root 标识，新增 `properties`（官方 4 参精确只读属性）、`offpage_audit`（Make Root 跨页缺失/孤立审计，自动排除电源地全局符号）与 `bom`；新增 `capture_locate`（O(1) 跨页定位缩放）与 `capture_batch_edit`（属性批改、NC 标记修复变粉 Bug、清缓存 `.olb` 放置、切活动设计）。
  - `allegro_inspect` 新增 `stackup`、`dfm`（板框/过期铜皮/飞线/HDI 钻孔跨度）、`paths` 与 `shortcuts`；新增 `allegro_locate`（器件/网络交叉定位高亮）与 `allegro_board_ops`（快速网格、6 套校准配色主题与还原、库路径管理、免重启快捷键热生效、批量导出封装）。
- **内置工程避坑手册升级与仓库/OTA 迁移**：
  - 全量沉淀 BoomFlow 实战避坑经验至 `capture-dbo-guide.md` 与 `allegro-skill-guide.md`；仓库地址与模块路径迁移至 `boooomkoko/boomflow-cadence-mcp`，OTA 升级支持自定义镜像与 GitHub Releases 自动回退。

### Upgrade Notes / 升级提示

- **Upgrading from `v0.2.0`**: Run `boomflow-cadence-mcp.exe update` (GitHub automatically redirects the legacy `HappyZK/boomflow-cadence-mcp` URL to `boooomkoko/boomflow-cadence-mcp`) to verify SHA-256, swap the binary, refresh embedded Capture/Allegro bridges, and hot-reload running OrCAD Capture instances. For already-open Allegro sessions, reload `allegro_mcp_bridge.il` (or restart Allegro) to activate the `v0.3.0` watchdog & deferred-startup bridge.
- **从 `v0.2.0` 升级**：直接运行 `boomflow-cadence-mcp.exe update` 即可自动校验 SHA-256、替换二进制、刷新双端桥接脚本并热重载已运行的 OrCAD Capture（GitHub 会自动将旧仓地址重定向至 `boooomkoko/boomflow-cadence-mcp`）。已打开的 Allegro 窗口建议重新加载一次 `allegro_mcp_bridge.il` 或重启 Allegro，以启用 `v0.3.0` 的延迟启动与看门狗加固桥接。

## [v0.2.0] - 2026-12-02

### OTA Update Detection & Secure Self-Update (`boomflow-cadence-mcp update`)

- **Zero-rate-limit automatic update checks (24h cached, offline-friendly)**:
  - Discovers the latest GitHub Release via `HEAD /releases/latest` redirect (completely avoiding unauthenticated GitHub REST API 60 req/hr rate limits).
  - Caches check results in `%LOCALAPPDATA%\boomflow-cadence-mcp\update_check.json` for 24 hours, runs asynchronously with a 3-second timeout, silently skips in offline/air-gapped environments, and supports opt-out via `BOOMFLOW_MCP_NO_UPDATE_CHECK=1` as well as custom mirror/proxy URLs via `BOOMFLOW_MCP_RELEASE_BASE_URL`.
- **Automatic update & bridge-drift notifications across MCP & CLI**:
  - `cadence_list_instances` now includes `serverVersion`, surfaces `updateAvailable` (from local cache without blocking) when a newer release exists, and emits **offline bridge version drift warnings** whenever a live OrCAD Capture instance is running an older `capture_mcp_bridge.tcl` than the MCP server binary.
  - `boomflow-cadence-mcp doctor` and `version` report available updates and bridge version mismatches.
- **One-command SHA-256 verified self-update (`boomflow-cadence-mcp update`)**:
  - Downloads `SHA256SUMS.txt` and `boomflow-cadence-mcp-windows-amd64.exe`, strictly verifies SHA-256 integrity before touching any local file, and rejects corrupted/tampered downloads.
  - **Windows locked-binary safe swap**: Atomically renames running/locked `.exe` files aside to `*.old` before moving the new binary into place (with automatic `.old` cleanup on next launch) — also applied to `boomflow-cadence-mcp install`.
  - **Automatic bridge refresh & live Capture hot-reload**: Invokes the newly installed binary's `install` command to extract updated Capture/Allegro bridge scripts, then automatically hot-reloads any running OrCAD Capture bridge instances (`v0.1.1+`) without restarting Capture.
  - Supports `--check`, `--force`, `--version <tag>`, `--no-reload`, and `--json`.
- **Release checksums**: GitHub Actions release pipeline now generates and publishes `SHA256SUMS.txt` alongside every release binary and zip archive.

### 中文更新说明

- **轻量级自动更新检测（24 小时缓存、离线友好、不触发 GitHub API 限流）**：
  - 通过 `HEAD /releases/latest` 跳转头获取最新版本号，彻底绕开 GitHub 未认证 API 60 次/小时限流。
  - 结果缓存至 `%LOCALAPPDATA%\boomflow-cadence-mcp\update_check.json`（24 小时有效），后台异步检查（3 秒超时），断网或企业内网环境静默跳过；支持通过 `BOOMFLOW_MCP_NO_UPDATE_CHECK=1` 关闭检查，或通过 `BOOMFLOW_MCP_RELEASE_BASE_URL` 配置国内镜像/代理地址。
- **MCP 与 CLI 多处主动提醒（含离线桥接版本漂移检测）**：
  - `cadence_list_instances` 新增返回 `serverVersion`、无阻塞的 `updateAvailable` 新版本提醒，以及**离线桥接版本漂移告警**（当运行中的 Capture 桥接版本低于 MCP 主程序时立即提醒升级热重载）。
  - `boomflow-cadence-mcp doctor` 与 `version` 同步展示更新状态与桥接版本差异。
- **一键安全自更新命令 `boomflow-cadence-mcp update`**：
  - 每次 GitHub Release 自动生成并附带 `SHA256SUMS.txt`；`update` 下载新版二进制后**强制校验 SHA-256**，校验不通过立即中止。
  - **Windows 运行中文件锁无痛替换**：采用 `.old` 重命名原子替换策略（并同步增强 `install`），即使 MCP 客户端正占用旧版 `.exe` 也可安全替换，并在下次启动时自动清理 `.old`。
  - **自动刷新桥接并热重载运行中的 Capture**：替换完成后自动调用新版执行 `install` 释放最新 Tcl/SKILL 桥接脚本，并对已运行的 OrCAD Capture 实例自动热重载，**无需重启 Capture**（仅需重启/重载 MCP 客户端激活新版服务）。
  - 支持 `--check`（仅检查）、`--force`（强制重装）、`--version vX.Y.Z`（指定版本）、`--no-reload` 与 `--json`。

### Upgrade Notes / 升级提示

- **First-time upgrade from v0.1.0 / v0.1.1 to v0.2.0**: Download `boomflow-cadence-mcp-windows-amd64.exe` from this release and run `boomflow-cadence-mcp.exe install` once (earlier releases did not yet include `SHA256SUMS.txt` or the `update` subcommand).
- **All future releases (v0.2.0+)**: Simply run `boomflow-cadence-mcp.exe update` to check, verify SHA-256, update the binary, refresh bridges, and hot-reload Capture in one command.

- **从 v0.1.0 / v0.1.1 升级到 v0.2.0**：请先手动下载本版本 `boomflow-cadence-mcp-windows-amd64.exe` 并运行一次 `boomflow-cadence-mcp.exe install`（旧版本尚无 `update` 命令与 `SHA256SUMS.txt`）。
- **从 v0.2.0 起的所有后续版本**：直接运行 `boomflow-cadence-mcp.exe update` 即可一键完成 SHA-256 校验、二进制替换、桥接更新与 Capture 热重载。

## [v0.1.1] - 2026-12-02

### OrCAD Capture Bridge Fixes (`capture_mcp_bridge.tcl`)

- **Fixed `capture_eval_tcl` / `capture_run_script` handling of top-level `return`**: Treat Tcl `TCL_RETURN` (`rc == 2`) as success alongside `TCL_OK` (`rc == 0`), and reset `::errorInfo` before each invocation so `return $val` no longer triggers a false `script error` or leaks stale error traces.
- **Fixed `capture_inspect` pin-to-net reporting (`include_pins=true`)**: Added an authoritative `DboSchematic::NewNetsIter` -> `NewPortInstsIter` lookup fallback (by port ID and `RefDes|PinNumber`) so multi-part IC pins (where `DboPortInst::GetNet -> GetName` often returns `""` on SPB 17.2+) accurately report their connected schematic net names.
- **Added `isMetric` flag to `page_summary` / `parts` inspect responses**: Exposes `[$page GetIsMetric]` (`0` = imperial inches, `1` = metric mm) directly alongside page dimensions so agents convert DBO coordinates accurately before UI placement.
- **Fixed in-place bridge hot-reload on re-`source`**: Preserves existing `started` / `serverSock` / `port` / `sessionToken` state when re-sourcing `capture_mcp_bridge.tcl` inside an already-open Capture session instead of resetting state and binding an extra port.

### OrCAD Capture Crash Prevention & Engineering Knowledge Base (`docs/capture-dbo-guide.md`, MCP Instructions)

- **NULL-handle C++ crash prevention**: Documented why passing `"NULL"` into SWIG DBO constructors (notably `[$design GetOffPageSymbol ...]` returning `"NULL"` for Design Cache symbols and crashing Capture inside `NewOffPageConnector`) causes an uncatchable native access violation, along with mandatory non-NULL guard patterns and the verified `DboNetSymbolToDboOffPageSymbol [DboSymbolToDboNetSymbol [$op GetSymbol $st]]` cast chain.
- **Native UI wiring & off-page placement guide**: Documented why raw DBO `NewWireScalar` / `NewOffPageConnector` leave `GetNet == NULL` and misaligned text, and added complete, verified patterns using `OPage`, `PlaceWire`, `PlaceOffPage`, `PlaceRectangle`, `SelectObject`, `SelectObjectById`, `UnSelectAll`, and `Delete`.
- **Metric vs. Imperial UI coordinate conversion**: Documented exact conversion formulas (`imperial: dbo / 100.0` in; `metric: dbo * 0.254` mm) and `PlaceOffPage` top-left origin vs. electrical hotspot offsets (`OFFPAGELEFT-L`: `(x, y - 10)`; `OFFPAGELEFT-R`: `(x - 10, y - 10)`).
- **Review styling & highlight boxes**: Added ID-snapshot diffing (`GetId $st`), `SetColor $::DboValue_COLOR8`, `$pg NewCommentGraphicsIter $st`, exact SWIG cast `DboGraphicInstanceToDboGraphicBoxInst`, dashed hollow box styling, and static getter `DboGraphicBoxInst_sGetLineStyle`.
- **Reliable connectivity verification & Tcl hygiene**: Added `DboSchematic::NewNetsIter` verification patterns, `GetWireCount` undo-deleted caveats, `proc`-wrapping isolation for `uplevel #0`, and Tcl array quoting rules.
- **Upgraded MCP server instructions, tool descriptions, and workflow prompt**: Surfaced critical Capture NULL-guard and UI-placement coordinate rules immediately during MCP `initialize` and tool discovery.

### 中文更新说明

- **修复 `capture_eval_tcl` / `capture_run_script` 顶层 `return` 误报错问题**：兼容 Tcl `TCL_RETURN`（`rc == 2`）返回码，并在每次执行前清空 `::errorInfo`，避免顶层 `return $val` 被误判为脚本错误或残留历史堆栈。
- **修复 `capture_inspect`（`include_pins=true`）多单元器件引脚网络为空的问题**：当 `DboPortInst::GetNet -> GetName` 返回空串时，自动回退使用 `DboSchematic::NewNetsIter` -> `NewPortInstsIter` 构建权威引脚网络映射；同时在 `page_summary` / `parts` 响应中补充 `isMetric`（英制/公制页标志）。
- **修复重新 `source` 桥接脚本时的热重载状态保留**：保留既有 `started` / `serverSock` / `port` / `sessionToken`，避免在已打开的 Capture 窗口中升级热加载时重复占用新端口。
- **补全 OrCAD Capture 防闪退与实战工程知识库（内置 `cadence://docs/capture-dbo-guide` 与 MCP 指令）**：
  - **C++ 空指针闪退防护**：明确指出 `GetOffPageSymbol` / `GetSymbol` 对 Design Cache 符号返回 `"NULL"` 时直接传入 `NewOffPageConnector` 会触发 C++ 崩溃且无法被 Tcl `catch` 捕获，给出强校验与 Design Cache 符号转换链。
  - **原生 UI 连线与 Off-Page 放置规范**：对比底层 DBO 构造函数的断网/错位问题，给出 `OPage` / `PlaceWire` / `PlaceOffPage` / `PlaceRectangle` 的完整模板，包含**公制（`dbo * 0.254` mm）与英制（`dbo / 100.0` in）坐标换算**及 `OFFPAGELEFT-L` / `OFFPAGELEFT-R` 锚点偏移公式。
  - **高亮标红与虚线审阅框**：补充 `GetId` 增量识别、`COLOR8` 标红、`NewCommentGraphicsIter`、`DboGraphicInstanceToDboGraphicBoxInst` 精确转换、虚线空心框设置及静态读取函数。
  - **可靠电气连通性校验与 Tcl 执行规范**：补充 `DboSchematic::NewNetsIter` 校验、`GetWireCount` 撤销残留说明、`proc` 隔离与数组键引号避坑指南。

### Upgrade Notes / 升级提示

After downloading the new binary, run `boomflow-cadence-mcp.exe install` (or re-source `%LOCALAPPDATA%\boomflow-cadence-mcp\bridges\capture_mcp_bridge.tcl` in an already-open OrCAD Capture Command Window) to update the Capture bridge script to `v0.1.1`.

下载新版二进制后，请运行一次 `boomflow-cadence-mcp.exe install`（若 OrCAD Capture 已打开，可在 Command Window 中重新 `source` 一次 `capture_mcp_bridge.tcl`）以将 Capture 桥接脚本同步升级到 `v0.1.1`。

## [v0.1.0] - 2026-12-01

- Initial release of `boomflow-cadence-mcp`: zero-dependency single Go binary MCP server for Cadence OrCAD Capture CIS (pure Tcl bridge) and Allegro PCB Editor (SKILL bridge + built-in Go IPC/TCP relay), with automatic multi-instance discovery, loopback-only Challenge + HMAC-SHA256 authentication, 11 MCP tools, 3 embedded engineering guides, and 2 safe workflow prompts.
