# Cadence Allegro PCB Editor SKILL Engineering Guide (for AI Agents)

Battle-tested SKILL patterns & pitfalls verified on Cadence Allegro PCB Editor (**SPB 16.6 / 17.2 / 17.4 / 22.1 / 23.1 / 24.1+**), including engineering lessons shared with BoomFlow Desktop.

## 1. Standard Safe Edit Workflow

1. Call `cadence_list_instances(app="allegro")` to verify the running Allegro instance and open `.brd`.
2. Call `allegro_inspect` (`scope="board"`, `"layers"`, `"components"`, `"nets"`, `"selection"`, `"drc"`, `"stackup"`, `"dfm"`, `"paths"`, `"shortcuts"`).
3. Use `allegro_locate` for cross-probing components/nets and `allegro_board_ops` for standard grid/color/path/shortcut/symbol-export tasks.
4. Call `allegro_backup_board` to create a timestamped `.brd` backup before modifying the layout.
5. Execute custom SKILL automation via `allegro_eval_skill` or `allegro_load_script`.
6. Re-inspect to verify edits, then call `allegro_save_board`.

## 2. How Multi-line SKILL & Return Values Work in `boomflow-cadence-mcp`

- Single-line expressions (`axlVersion('version)`) are evaluated directly via `evalstring`.
- Multi-line scripts are automatically wrapped in `bfmcp_eval_result = progn( ... )` and executed via a temporary `.il` file, so you can freely use `let`, `foreach`, `sprintf`, comments, and multi-line logic without escaping issues.
- Large or multi-line return values are automatically transferred via a temporary response file (`RESPONSE_FILE:`, zero IPC truncation).
- The value of the last expression inside your script is formatted via `sprintf(nil "%L" result)` and returned to the MCP tool caller.
- Use `bfmcp_ensure_loaded("C:/path/to/helper.il" 'my_entry_fn)` inside SKILL scripts to hot-reload local `.il` helper files automatically whenever `mtime:size` changes.

## 3. Common Read-Only Inspection Snippets

### Board Metadata, Stackup & Units
```skill
let((d)
    d = axlDBGetDesign()
    sprintf(nil "design=%s units=%L extents=%L xsection=%d"
        axlCurrentDesign()
        axlDBGetDesignUnits()
        axlDBGetExtents(d nil)
        length(car(errset(axlGetXSection() nil))))
)
```

### Find Components by RefDes Pattern
```skill
let((d hits)
    d = axlDBGetDesign()
    hits = nil
    foreach(c d->components
        when(rexMatchp("^J[0-9]+" or(c->name ""))
            hits = cons(sprintf(nil "%s pkg=%s xy=%L rot=%L mirror=%L"
                c->name or(c->package "") c->symbol->xy c->symbol->rotation c->symbol->isMirrored) hits)
        )
    )
    buildString(reverse(hits) "\n")
)
```

### Inspect Selected Objects
```skill
let((sel)
    sel = axlGetSelSet()
    buildString(
        mapcar(lambda((o) sprintf(nil "type=%s name=%L layer=%L xy=%L" o->objType o->name o->layer o->xy)) sel)
        "\n"
    )
)
```

## 4. Battle-Tested Allegro SKILL Pitfalls (SPB 16.6 – 24.1+)

| Pitfall | Correct Pattern |
| :--- | :--- |
| **`ads_sdart` env reload pollutes Gerber/drill output directories** | External batch tools (`artwork.exe`, `nctape.exe`) reload `pcbenv/env` on launch and override in-session `axlSetVariable("ads_sdart" ...)`. Locate the user's `env` via `localenv` / `$HOME/pcbenv/env` (skip system `share/pcb/text/env`), clear/pin `ads_sdart` cleanly, and isolate temporary `nc_param.txt`. |
| **`axlRunBatchDBProgram` pops blocking log windows or freezes bridge** | Always pass `?noLogview t ?silent t` (e.g. `axlRunBatchDBProgram("artwork" cmd ?noLogview t ?silent t)`). Note that force-closing a synchronous batch progress dialog triggers a non-local unwind that bypasses `errset`; run `bfmcp_restart` if a batch dialog was aborted manually. |
| **`axlOpenDesignForBatch` fails with `"r"` on SPB 17.2** | Read-only mode `"r"` is unsupported in SPB 17.2. Use `"wfl"` (lockless, silent-discard fallback `"wf"`) for batch inspection. |
| **`axlLoadSymbol("package" stem)` returns stale definitions or mutates board** | Only works in `LAYOUT` domain (`.brd`/`.mcm`/`.mdd`), not `.dra` symbol editor. If `symdef` already exists in the open DB it returns the in-DB copy rather than disk `.psm`. Wrap inspection loads in `axlDBTransactionStart` / `axlDBTransactionRollback` so the user's board stays untouched. |
| **`pad->figure` coordinate frame & `axlPathSegGet` bug in SPB 17.2** | `pad->figure` from `.psm` `symdef->pins` is pin-local, whereas from `.dra` `design->pins` it is world-absolute (subtract `pin->xy`). `pad->figureName` can report `"OBLONG_X"` for vertical oblongs. Traverse `r_path` segments using `axlPathSegGetEndPoint`, `axlPathSegGetArcCenter`, `axlPathSegGetArcClockwise`, and `axlPathSegGetWidth` — **never** `axlPathSegGet` (returns `nil` in 17.2). |
| **Headless `.dra` editing pitfalls** | `design->shapes` only returns ETCH shapes (to find PlaceBound/Silkscreen shapes use `axlVisibleDesign(t)` + `axlSetFindFilter` + `axlAddSelectAll()`). Direct `pin->number = "..."` silently fails in 17.2 (delete & recreate with `axlDBCreatePin` + `make_axlPinText`). `axlDBChangeDesignOrigin` shifts by delta `list(-ox -oy)` + `axlDBRefreshId(nil)`. Always call `axlKillDesign()` before `exit`. |
| **Interactive commands reset Application Mode** | Calling `axlEnterPoint()` or interactive pickers can reset Allegro's Application Mode to `None`. Save with `axlUIAppMode('mode)`, switch to `'none` while active, and restore with `axlUIAppMode('set savedMode)`. |
| **`axlStepSet` unit scaling bug (17.2) & SPB 16.6 3D STEP** | On SPB 17.2, `axlStepSet` can mis-convert MILS/MM offsets; immediately call `axlStepGet` after `axlStepSet` to measure the applied delta and self-calibrate. SPB 16.6 lacks `axlStepSet`/`axlStepGet` and requires driving `step pkg map` (`FORM pkgmap3d`) via `.scr`. |
| **Headless `allegro.exe -nographic` corrupts Qt dock layout** | On SPB 17.2, exiting `allegro.exe -nographic` modifies `HKCU\Software\Cadence Design Systems\17.2\{adlayout,symbol}` dock flags and hides GUI sidebars on next launch. Snapshot & restore those registry keys whenever running headless batch Allegro. |
| **Spaces in `psmpath`/`padpath` break `parseString`** | Always read library path variables with `axlGetVariableList("psmpath")` instead of `parseString(axlGetVariable(...) " ")`, and wrap space-containing paths in quotes when persisting via `axlSetVariableFile`. |
| **SPB 16.6 long symbol name limit (`31` chars)** | When running under `-safe` (which skips user `pcbenv/env`), SPB 16.6 defaults to a 31-character symbol name limit. Call `axlDBControl('maxNameLength 255)` or `set allegro_long_name_size = 255`. |

## 5. Safe Mutation & Performance Guidelines

- **Always wrap batch edits cleanly**: use `axlDBCloak('( ... ) '(shape))` to suppress per-object redraws and dynamic-shape recomputation until the batch completes, then refresh with `axlVisibleUpdate(t)` / `axlFlushDisplay()` / `axlDBRefreshId(nil)`.
- **Use transactions for reversible edits**: wrap multi-object mutations in `mark = axlDBTransactionStart()` with `axlDBTransactionRollback(mark)` on error and `axlDBTransactionCommit(mark)` on success.
- **Avoid triggering modal UI dialogs**: blocking modal forms freeze the UI thread until manually dismissed.
- **Always check `axlDBGetDesignUnits()`** before computing coordinates (`mils` vs `millimeters` vs `inches` vs `microns`).
- **Clear selections cleanly**: call `axlClearSelSet()` before programmatic selection changes.
- **Bridge commands in Allegro Command Window**:
  - `bfmcp_status` — show bridge version, bound port, alive state, failure count, and active board
  - `bfmcp_restart` — stop cleanly (`SHUTDOWN`), reset backoff counter, and restart the Go relay
  - `bfmcp_stop` — gracefully shut down the relay and clean up all UI timers
