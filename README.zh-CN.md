# boomflow-cadence-mcp

**面向 Cadence OrCAD Capture CIS 与 Allegro PCB Editor 的通用 MCP Server**

[English](README.md) | [简体中文](README.zh-CN.md)

`boomflow-cadence-mcp` 是一个**零外部依赖、单二进制文件**的开源 **Model Context Protocol (MCP)** 服务，让任意 AI 客户端（**Claude Desktop、Claude Code、Cursor、Antigravity、Codex、Windsurf、Cline**）通过统一、安全、通用的本地桥接，直接读取和控制正在运行的 **OrCAD Capture（Tcl/DBO）** 与 **Allegro PCB Editor（SKILL）**。

> **为什么需要通用桥接？**  
> 传统做法往往每加一个功能（查 BOM、批量改引脚、画框图、导网表、改丝印）就要改一次桥接代码、重新加载脚本。`boomflow-cadence-mcp` 将通信层与业务层彻底解耦：OrCAD Capture 与 Allegro 各自只加载一个极简通用桥接脚本，提供统一的检查、执行、备份与保存原语；具体工程任务由 AI 按需生成 Tcl/DBO 或 SKILL 脚本即时完成。

---

## 核心特性

- **零外部运行时依赖**：纯 Go 标准库编译为单个 `boomflow-cadence-mcp.exe`——**不需要安装 Node.js、不需要安装 Python、不需要配环境变量**，下载即用，专为硬件工程师 Windows 工作站设计。
- **OrCAD Capture 纯 Tcl 通用桥接（全面支持 SPB 16.6 – 24.1+）**：同时原生兼容 Capture 16.6（内置零开销 Tcl 8.4 兼容层与纯 Tcl Base64 回退）和 Capture 17.2–24.1+（Tcl 8.6）；支持 UTF-8 Base64 传输、Make Root 工程作用域、O(1) 跨页定位、安全属性/NC/`.olb` 批处理，以及 `SavePage` + `DboSession_SaveDesign` 强校验保存。
- **Allegro PCB 加固 SKILL 桥接 + 内置 Go 中继**：同步 BoomFlow 工业级桥接加固——`500ms` 延迟拉起（避免加载大板阻塞 `cdsServIpc` 握手）、`12s` READY 看门狗、`cdsServIpc` 握手超时自动恢复、指数退避重试、过期 `cid` 隔离、O(1) 有界 `tconc` 队列与 `bfmcp_ensure_loaded` 热重载。
- **SPB 多版本自动发现与多实例连接**：通过 Windows 注册表、环境变量、`PATH` 与 `C:`–`H:` 盘自动探测本机全部 Cadence SPB / OrCAD 版本（`16.6–25.1+`）；同时打开多个 Capture/Allegro 窗口时自动分配本地回环端口（Capture `18330–18349`、Allegro `18350–18369`）。
- **默认安全加固**：
  - 仅监听 `127.0.0.1` 本地回环，绝不暴露到局域网。
  - 每次启动随机生成 256-bit 会话密钥（**无任何硬编码密钥**），采用 Challenge + HMAC-SHA256 双向校验。
  - 支持 `--readonly` 只读审计模式，以及修改前一键时间戳备份 `.DSN` / `.brd`。
- **内置 OTA 版本提醒与多源回退自更新**：后台异步检测新版本（24 小时本地缓存、绕开 GitHub API 限流、离线/内网静默跳过），在 `cadence_list_instances` 与 `doctor` 中同时检测 Capture 与 Allegro 桥接版本漂移；支持通过 `BOOMFLOW_MCP_RELEASE_BASE_URL` 配置镜像并自动回退至 GitHub Releases，运行 `boomflow-cadence-mcp.exe update` 一键完成 **SHA-256 强校验**、Windows 运行中 `.exe` 无锁替换与 Capture 热重载。
- **内置 Cadence 避坑知识库（MCP Resources）**：随二进制内置同步自 BoomFlow 实战经验的 OrCAD Capture DBO 与 Allegro SKILL 工程手册（含 `NULL` 防闪退、`COLOR0` 变粉与默认色 `48`、`RemoveLib` 清缓存、4 参有效属性迭代、`ads_sdart` 防污染、`axlOpenDesignForBatch("wfl")`、`axlPathSegGet` 17.2 缺陷、`axlUIAppMode` 保护等）。

---

## 系统架构

```text
任意 MCP 客户端（Claude / Cursor / Antigravity / Codex / Windsurf）
        │  MCP (JSON-RPC 2.0 over stdio)
        ▼
┌────────────────────────────────────────────────────────────────────┐
│  boomflow-cadence-mcp.exe（单个 Go 静态可执行文件，零依赖）        │
│  • 自动发现本机运行中的 Capture / Allegro 实例                     │
│  • 每次启动随机 256-bit Token + HMAC-SHA256 鉴权                   │
│  • 15 个 MCP 工具 + 3 份内置知识库 + 2 个安全工作流 Prompt         │
│  • 支持 --readonly 只读模式与修改前自动备份                        │
└───────────────┬──────────────────────────────────┬─────────────────┘
                │ 127.0.0.1:18330-18349            │ 127.0.0.1:18350-18369
                ▼                                  ▼
┌──────────────────────────────┐   ┌─────────────────────────────────┐
│ OrCAD Capture CIS            │   │ boomflow-cadence-mcp.exe relay  │
│ bridges/capture_mcp_bridge   │   │  (IPC stdio <-> 本地 TCP 中继)  │
│ .tcl（纯 Tcl，capAutoLoad）  │   └────────────────┬────────────────┘
└──────────────────────────────┘                    │ ipcBeginProcess
                                                    ▼
                                   ┌─────────────────────────────────┐
                                   │ Cadence Allegro PCB Editor      │
                                   │ bridges/allegro_mcp_bridge.il   │
                                   │ （allegro.ilinit 自动加载）     │
                                   └─────────────────────────────────┘
```

---

## 快速开始

### 1. 下载或编译

- **直接下载**：前往 [GitHub Releases](../../releases) 下载 `boomflow-cadence-mcp-windows-amd64.exe`（重命名为 `boomflow-cadence-mcp.exe`）。
- **源码编译**（Go 1.24+，零第三方依赖）：
  ```powershell
  git clone https://github.com/boooomkoko/boomflow-cadence-mcp.git
  cd boomflow-cadence-mcp
  go build -trimpath -ldflags "-s -w" -o bin/boomflow-cadence-mcp.exe ./cmd/boomflow-cadence-mcp
  ```

### 2. 一键安装 Cadence 通用桥接

```powershell
.\bin\boomflow-cadence-mcp.exe install
```

程序会自动：
1. 将可执行文件与内置的 Capture / Allegro 通用桥接脚本安装到 `%LOCALAPPDATA%\boomflow-cadence-mcp\`；
2. 自动扫描本机 `SPB_Data` / `OrCAD_Capture` / `pcbenv` 目录；
3. 写入 Capture 自动加载入口 `bfmcp_autoload.tcl` 并在 `allegro.ilinit` 中幂等追加加载块（随时可通过 `uninstall` 干净移除）；
4. 输出可直接粘贴到 MCP 客户端的 JSON 配置。

如果 Capture 或 Allegro 已经打开、不想重启，可直接在命令行窗口手动加载一次：
- **OrCAD Capture**（`View -> Command Window`）：
  ```tcl
  source {C:/Users/<你的用户名>/AppData/Local/boomflow-cadence-mcp/bridges/capture_mcp_bridge.tcl}
  ```
- **Allegro PCB Editor**（Command Window）：
  ```skill
  skill load("C:/Users/<你的用户名>/AppData/Local/boomflow-cadence-mcp/bridges/allegro_mcp_bridge.il")
  ```

运行健康检查或一键升级到最新版本：
```powershell
%LOCALAPPDATA%\boomflow-cadence-mcp\bin\boomflow-cadence-mcp.exe doctor
%LOCALAPPDATA%\boomflow-cadence-mcp\bin\boomflow-cadence-mcp.exe update --check
%LOCALAPPDATA%\boomflow-cadence-mcp\bin\boomflow-cadence-mcp.exe update
```

> **内网/镜像配置**：
> - 设置环境变量 `BOOMFLOW_MCP_NO_UPDATE_CHECK=1` 可完全关闭自动更新检测。
> - 设置环境变量 `BOOMFLOW_MCP_RELEASE_BASE_URL` 可指定自定义镜像/代理（支持逗号分隔多源），主源异常时自动回退至官方 GitHub Releases（设置 `BOOMFLOW_MCP_FALLBACK_RELEASE_BASE_URL=none` 可关闭回退）。

### 3. 配置 MCP 客户端

将以下配置加入 Claude Desktop / Antigravity / Cursor / Windsurf 的 MCP 配置文件：

```json
{
  "mcpServers": {
    "boomflow-cadence": {
      "command": "C:\\Users\\<你的用户名>\\AppData\\Local\\boomflow-cadence-mcp\\bin\\boomflow-cadence-mcp.exe",
      "args": ["serve"]
    }
  }
}
```

如需**只读模式**（只允许查询和备份，禁止执行写操作脚本与保存），将 `args` 改为 `["serve", "--readonly"]`。

---

## MCP 工具列表（15 个）

| 工具名称 | 适用软件 | 权限 | 说明 |
| :--- | :--- | :--- | :--- |
| `cadence_list_instances` | Capture / Allegro | 只读 | 自动发现本机所有运行中的桥接实例、延迟、双端桥接漂移告警与打开的设计路径 |
| `capture_inspect` | OrCAD Capture | 只读 | 查询打开的设计（含 Make Root）、页列表（`isMetric`/`isRoot`）、页摘要、器件与引脚/网络、选区、有效属性（精确只读标记）、Make Root 跨页审计与结构化 BOM |
| `capture_locate` | OrCAD Capture | 只读 | O(1) 跨页定位并缩放至指定器件（`ref`/`object_id`），或按网络名选中跨页连接符 |
| `capture_batch_edit` | OrCAD Capture | 读写 | 高精度安全批处理：批量修改/删除可编辑属性、NC 空贴标记（修复 `COLOR0` 变粉）、清缓存从 `.olb` 放置器件、切换活动 `.DSN` |
| `capture_eval_tcl` | OrCAD Capture | 读写 | 在 Capture 主线程执行任意 UTF-8 Tcl/DBO 代码并返回结果与完整错误栈 |
| `capture_run_script` | OrCAD Capture | 读写 | 执行本地 `.tcl` 文件（Tcl 8.5+ 强制 UTF-8，SPB 16.6 Tcl 8.4 自动回退） |
| `capture_backup_design` | OrCAD Capture | 只读 | 修改前对磁盘上的 `.DSN` 创建带时间戳的备份 |
| `capture_save_design` | OrCAD Capture | 读写 | 先对修改页执行 `SavePage` 再执行 `DboSession_SaveDesign` 并校验未保存页数为 0 |
| `allegro_inspect` | Allegro PCB | 只读 | 查询板级信息、叠层、器件（含坐标/旋转/镜像）、网络、选区、DRC、完整叠层剖面（`stackup`）、DFM 预检（`dfm`：板框/过期铜皮/飞线/HDI 过孔跨度）、库路径（`paths`）与实时快捷键（`shortcuts`） |
| `allegro_locate` | Allegro PCB | 只读 | Allegro 交叉定位：高亮并缩放至器件（支持逗号分隔多位号）或指定网络，以及清除临时高亮 |
| `allegro_board_ops` | Allegro PCB | 读写 | 高频免弹窗板级操作：`mil`/`mm` 瞬切网格（`quick_grid`）、6 套校准配色主题与还原（`color_preset`）、库路径管理与失效清理（`lib_paths`）、免重启快捷键热生效（`env_shortcuts`）、批量导出 `.dra` 封装（`export_symbols`） |
| `allegro_eval_skill` | Allegro PCB | 读写 | 执行单行或多行 SKILL 代码（自动处理大脚本与多行返回值） |
| `allegro_load_script` | Allegro PCB | 读写 | 加载执行本地 `.il` SKILL 脚本文件 |
| `allegro_backup_board` | Allegro PCB | 只读 | 修改前对磁盘上的 `.brd` 创建带时间戳的备份 |
| `allegro_save_board` | Allegro PCB | 读写 | 调用 `axlSaveDesign` 保存当前 PCB 设计 |

---

## BoomFlow 生态分工

- **`boomflow-cadence-mcp`**（本仓库）：约 5 MB 零依赖独立单文件 MCP 服务，适合希望极简部署、通过 AI 直接读写和控制 OrCAD Capture / Allegro 的工程师。
- **[BoomFlow Desktop](https://github.com/boooomkoko/BoomFlow)**：面向日常可视化操作的 21 项全功能 EDA 桌面工作台（含 Gerber V2 与大厂级制板工艺图 PDF、立创商城一键建库与 STEP 去 Logo、本地封装库工作台、交互式位号图 iBOM、PCB 全层对比、真矢量丝印、类 Excel 属性管理与 `.xlsx` BOM）。两者采用隔离命名空间（`bfmcp_*` vs `boomflow_*`），可同时安装互不冲突。

---

## 典型使用场景

- **按 PDF 数据手册批量更新 BTB / SoC 原理图封装与引脚名**（自动拆分 Design Cache 封装、按字宽拓宽边框、批量重命名数百引脚并逐脚校验）。
- **原理图电源域与复用冲突审查**（例如自动核对 `PMUIO0` / `VCCIO` 引脚电平域一致性）。
- **将 PDF 方框图/架构图矢量重绘为 OrCAD Capture 原生可编辑图形**。
- **Allegro PCB 叠层/器件/DRC 巡检与批量丝印/坐标自动化脚本**。

---

## 开源协议

本项目基于 [MIT License](LICENSE) 开源。
