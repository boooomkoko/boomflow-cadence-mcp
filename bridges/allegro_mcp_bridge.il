; ==============================================================================
; boomflow-cadence-mcp -- Universal Allegro PCB Editor SKILL Bridge (v0.3.2)
; ==============================================================================
; Auto-load via allegro.ilinit:
;   load("C:/Users/<user>/AppData/Local/boomflow-cadence-mcp/bridges/allegro_mcp_bridge.il")
;
; Architecture & Reliability Hardening (synced with BoomFlow v0.3.10):
;   - Spawns `boomflow-cadence-mcp.exe relay --app allegro` via ipcBeginProcess.
;   - Deferred startup (500ms UI timer) prevents large .brd loads from starving
;     cdsServIpc handshake during Allegro startup.
;   - 12s READY watchdog + cdsServIpc stderr handshake timeout detection with
;     exponential backoff retry (500ms -> 8000ms, max 5 pre-ready retries).
;   - Stale cid filtering protects callbacks after relay restarts.
;   - O(1) bounded tconc FIFO queue (max 64) + non-local unwind deadlock reset.
;   - Automatic mtime:size SKILL script hot-reload helper (bfmcp_ensure_loaded).
;   - Isolated `bfmcp_*` symbols so it never conflicts with BoomFlow or user SKILL.
; ==============================================================================

defvar(bfmcp_bridge_version "0.3.2")

unless(boundp('bfmcp_state)
    defvar(bfmcp_state ncons(nil))
)
unless(boundp('bfmcp_verbose)
    defvar(bfmcp_verbose nil)
)
unless(boundp('bfmcp_eval_result)
    defvar(bfmcp_eval_result nil)
)
unless(boundp('bfmcp_max_queue)
    defvar(bfmcp_max_queue 64)
)
unless(boundp('bfmcp_deferred_init_ms)
    defvar(bfmcp_deferred_init_ms 500)
)
unless(boundp('bfmcp_ready_timeout_ms)
    defvar(bfmcp_ready_timeout_ms 12000)
)

procedure( bfmcp_log(fmt @optional a b c d)
    when(bfmcp_verbose
        if(a == nil then printf(fmt) else printf(fmt a b c d))
    )
)

procedure( bfmcp_log_always(fmt @optional a b c d)
    if(a == nil then printf(fmt) else printf(fmt a b c d))
)

procedure( bfmcp_fn_defined(sym)
let((fn)
    fn = nil
    when(sym
        fn = getd(sym)
    )
    if(fn then t else nil)
)
)

procedure( bfmcp_norm_path(p)
    if(p && stringp(p) then
        axlOSSlash(p)
    else
        ""
    )
)

procedure( bfmcp_home_dir()
let((h)
    h = getShellEnvVar("BOOMFLOW_CADENCE_MCP_HOME")
    when(!h || h == ""
        h = getShellEnvVar("LOCALAPPDATA")
        when(h && h != ""
            h = strcat(bfmcp_norm_path(h) "/boomflow-cadence-mcp")
        )
    )
    when(!h || h == ""
        h = getShellEnvVar("TEMP")
        when(h && h != ""
            h = strcat(bfmcp_norm_path(h) "/boomflow-cadence-mcp")
        )
    )
    when(!h || h == ""
        h = "/tmp/boomflow-cadence-mcp"
    )
    bfmcp_norm_path(h)
)
)

procedure( bfmcp_tmp_dir()
let((d)
    d = strcat(bfmcp_home_dir() "/tmp")
    unless(isDir(d)
        createDirHier(d)
    )
    d
)
)

procedure( bfmcp_file_signature(filePath)
let((mt sz)
    mt = errset(fileTimeModified(filePath) t)
    sz = errset(fileLength(filePath) t)
    if(mt && sz && car(mt) && car(sz) then
        sprintf(nil "%L:%L" car(mt) car(sz))
    else
        nil
    )
)
)

; Hot-reload helper: loads filePath on first use and reloads automatically whenever mtime or size changes.
procedure( bfmcp_ensure_loaded(filePath @optional guardSym)
prog((sig tbl prev loaded)
    unless(filePath && stringp(filePath) && isFile(filePath)
        return(nil)
    )
    unless(boundp('bfmcp_state)
        defvar(bfmcp_state ncons(nil))
    )
    unless(bfmcp_state->FileSigs
        bfmcp_state->FileSigs = makeTable('bfmcp_file_sigs nil)
    )
    tbl = bfmcp_state->FileSigs
    sig = bfmcp_file_signature(filePath)
    prev = tbl[filePath]
    when(sig && prev && equal(sig prev) && (guardSym == nil || bfmcp_fn_defined(guardSym))
        return(t)
    )
    loaded = load(filePath)
    when(loaded && sig
        tbl[filePath] = sig
        when(prev && !equal(sig prev)
            bfmcp_log(">>BoomFlow Cadence MCP: hot-reloaded %s\n" filePath)
        )
    )
    return(loaded)
)
)

procedure( bfmcp_resolve_binary()
let((cand envBin homeBin)
    cand = nil
    when(boundp('bfmcp_binary_path) && stringp(bfmcp_binary_path) && isFile(bfmcp_binary_path)
        cand = bfmcp_norm_path(bfmcp_binary_path)
    )
    unless(cand
        envBin = getShellEnvVar("BOOMFLOW_CADENCE_MCP_BIN")
        when(envBin && envBin != "" && isFile(envBin)
            cand = bfmcp_norm_path(envBin)
        )
    )
    unless(cand
        homeBin = strcat(bfmcp_home_dir() "/bin/boomflow-cadence-mcp.exe")
        when(isFile(homeBin)
            cand = homeBin
        )
    )
    unless(cand
        cand = "boomflow-cadence-mcp.exe"
    )
    cand
)
)

procedure( bfmcp_current_design_path()
let((name dir full)
    name = nil
    when(bfmcp_fn_defined('axlCurrentDesign)
        errset(name = axlCurrentDesign() nil)
    )
    when((!name || name == "" || name == "nil") && bfmcp_fn_defined('axlDBGetDesign)
        errset(name = axlDBGetDesign()->name nil)
    )
    if(!name || name == "" || name == "nil" then
        "unnamed.brd"
    else
        name = buildString(parseString(name "\r\n") " ")
        dir = nil
        errset(dir = getWorkingDir() nil)
        if(dir && dir != "" && !rexMatchp("[/\\\\:]" name) then
            full = strcat(bfmcp_norm_path(dir) "/" name)
            unless(rexMatchp("\\.[bB][rR][dD]$|\\.[dD][rR][aA]$|\\.[mM][cC][mM]$|\\.[sS][iI][pP]$|\\.[mM][dD][dD]$" full)
                full = strcat(full ".brd")
            )
            full
        else
            bfmcp_norm_path(name)
        )
    )
)
)

procedure( bfmcp_allegro_version()
let((v)
    v = ""
    errset(v = sprintf(nil "%L" axlVersion('version)) nil)
    v
)
)

procedure( bfmcp_is_stale_cid(a)
    and(
        boundp('bfmcp_state)
        a
        !stringp(a)
        a != bfmcp_state->RelayCid
    )
)

procedure( bfmcp_extract_line(a b c)
    cond(
        (stringp(c) c)
        (stringp(b) b)
        (stringp(a) a)
        (t nil)
    )
)

procedure( bfmcp_is_ipc_connect_timeout(line)
let((text)
    text = lowerCase(sprintf(nil "%L" line))
    or(
        rexMatchp("connection timeout" text)
        rexMatchp("rendezvous timeout" text)
        rexMatchp("cannot launch server" text)
        rexMatchp("failed to start on" text)
    )
)
)

procedure( bfmcp_clear_ready_timer()
    when(boundp('bfmcp_state) && bfmcp_state->ReadyTimerId
        when(bfmcp_fn_defined('axlUIWTimerRemove)
            errset(axlUIWTimerRemove(bfmcp_state->ReadyTimerId) nil)
        )
        bfmcp_state->ReadyTimerId = nil
    )
)

procedure( bfmcp_clear_restart_timer()
    when(boundp('bfmcp_state) && bfmcp_state->RestartTimerId
        when(bfmcp_fn_defined('axlUIWTimerRemove)
            errset(axlUIWTimerRemove(bfmcp_state->RestartTimerId) nil)
        )
        bfmcp_state->RestartTimerId = nil
    )
)

procedure( bfmcp_clear_deferred_init_timer()
    when(boundp('bfmcp_state) && bfmcp_state->DeferredInitTimerId
        when(bfmcp_fn_defined('axlUIWTimerRemove)
            errset(axlUIWTimerRemove(bfmcp_state->DeferredInitTimerId) nil)
        )
        bfmcp_state->DeferredInitTimerId = nil
    )
)

procedure( bfmcp_clear_timers()
    when(boundp('bfmcp_state)
        when(bfmcp_state->DesignTimerId
            when(bfmcp_fn_defined('axlUIWTimerRemove)
                errset(axlUIWTimerRemove(bfmcp_state->DesignTimerId) nil)
            )
            bfmcp_state->DesignTimerId = nil
        )
        when(bfmcp_state->DrainTimerId
            when(bfmcp_fn_defined('axlUIWTimerRemove)
                errset(axlUIWTimerRemove(bfmcp_state->DrainTimerId) nil)
            )
            bfmcp_state->DrainTimerId = nil
        )
        bfmcp_clear_ready_timer()
    )
)

; Reset in-flight state on transport exit or restart.
; Prevents permanent lockup if a forced-closed axlRunBatchDBProgram dialog
; triggers a non-local unwind that bypasses errset cleanup.
procedure( bfmcp_reset_state()
    when(boundp('bfmcp_state)
        bfmcp_state->Processing = nil
        bfmcp_state->Pending = nil
        bfmcp_state->Queue = nil
        bfmcp_state->CurrentRequestId = nil
        bfmcp_state->LastNotifiedDesign = nil
    )
)

procedure( bfmcp_enqueue(reqId mode payload)
prog((q len cid)
    unless(boundp('bfmcp_state)
        return(nil)
    )
    q = bfmcp_state->Queue
    len = if(q && car(q) then length(car(q)) else 0)
    when(len >= bfmcp_max_queue
        cid = bfmcp_state->RelayCid
        when(cid
            errset(ipcWriteProcess(cid sprintf(nil "RESPONSE:%s:ERR:QUEUE_FULL\n" reqId)) nil)
        )
        bfmcp_log_always(">>BoomFlow Cadence MCP: queue full (%d), rejected request %s\n" len reqId)
        return(nil)
    )
    bfmcp_state->Queue = tconc(q list(reqId mode payload))
    bfmcp_state->Pending = t
    return(t)
)
)

procedure( bfmcp_dequeue()
let((q head item)
    if(boundp('bfmcp_state) then
        q = bfmcp_state->Queue
        if(q && car(q) then
            head = car(q)
            item = car(head)
            if(cdr(head) then
                rplaca(q cdr(head))
            else
                bfmcp_state->Queue = nil
            )
            item
        else
            nil
        )
    else
        nil
    )
)
)

procedure( bfmcp_emit_event(topic jsonPayload)
let((cid sanitized)
    when(boundp('bfmcp_state)
        cid = bfmcp_state->RelayCid
        when(cid && stringp(topic) && topic != ""
            sanitized = buildString(parseString(or(jsonPayload "{}") "\r\n") " ")
            errset(ipcWriteProcess(cid sprintf(nil "EVENT:%s:%s\n" topic sanitized)) nil)
        )
    )
)
)

procedure( bfmcp_send_response(cid reqId kind payload)
let((clean hasNl respFile fh line)
    clean = if(stringp(payload) then payload else sprintf(nil "%L" payload))
    hasNl = or(rexMatchp("\n" clean) rexMatchp("\r" clean))
    if(hasNl || strlen(clean) > 1500 then
        respFile = strcat(bfmcp_tmp_dir() "/resp-" reqId ".txt")
        fh = outfile(respFile "w")
        if(fh then
            fprintf(fh "%s" clean)
            close(fh)
            line = sprintf(nil "RESPONSE_FILE:%s:%s:%s\n" reqId kind respFile)
        else
            clean = buildString(parseString(clean "\r\n") " ")
            line = sprintf(nil "RESPONSE:%s:%s:%s\n" reqId kind clean)
        )
    else
        line = sprintf(nil "RESPONSE:%s:%s:%s\n" reqId kind clean)
    )
    errset(ipcWriteProcess(cid line) nil)
)
)

procedure( bfmcp_format_errset()
let((e)
    e = errset.errset
    if(e then
        sprintf(nil "%L" e)
    else
        "SKILL evaluation failed"
    )
)
)

procedure( bfmcp_execute_request(req)
let((reqId mode payload cid ret valStr errMsg)
    reqId = car(req)
    mode = cadr(req)
    payload = caddr(req)
    cid = bfmcp_state->RelayCid
    when(cid
        errset(bfmcp_push_design_cb() nil)
        bfmcp_state->CurrentRequestId = reqId
        bfmcp_eval_result = nil
        cond(
            (mode == "EVAL"
                ret = errset(evalstring(payload) t)
                if(ret then
                    valStr = sprintf(nil "%L" car(ret))
                    bfmcp_send_response(cid reqId "OK" valStr)
                else
                    errMsg = bfmcp_format_errset()
                    bfmcp_send_response(cid reqId "ERR" errMsg)
                )
            )
            (mode == "LOAD_EVAL"
                ret = errset(load(payload) t)
                if(ret then
                    valStr = sprintf(nil "%L" bfmcp_eval_result)
                    bfmcp_send_response(cid reqId "OK" valStr)
                else
                    errMsg = bfmcp_format_errset()
                    bfmcp_send_response(cid reqId "ERR" errMsg)
                )
            )
            (mode == "LOAD_FILE"
                if(isFile(payload) then
                    ret = errset(load(payload) t)
                    if(ret then
                        valStr = if(bfmcp_eval_result != nil then
                            sprintf(nil "%L" bfmcp_eval_result)
                        else
                            sprintf(nil "%L" car(ret))
                        )
                        bfmcp_send_response(cid reqId "OK" valStr)
                    else
                        errMsg = bfmcp_format_errset()
                        bfmcp_send_response(cid reqId "ERR" errMsg)
                    )
                else
                    bfmcp_send_response(cid reqId "ERR" strcat("SKILL file not found: " payload))
                )
            )
            (t
                bfmcp_send_response(cid reqId "ERR" strcat("Unknown relay request mode: " mode))
            )
        )
        bfmcp_eval_result = nil
        bfmcp_state->CurrentRequestId = nil
    )
)
)

procedure( bfmcp_drain_queue()
prog((req ret)
    unless(boundp('bfmcp_state) return(nil))
    when(bfmcp_state->Processing
        bfmcp_state->Pending = t
        return(nil)
    )
    bfmcp_state->Processing = t
    bfmcp_state->Pending = nil
    ret = errset(
        while(req = bfmcp_dequeue()
            bfmcp_execute_request(req)
        )
    t)
    unless(ret
        bfmcp_log_always(">>BoomFlow Cadence MCP: drain loop error, resetting queue.\n")
        bfmcp_state->Queue = nil
        bfmcp_state->CurrentRequestId = nil
    )
    bfmcp_state->Processing = nil
    when(bfmcp_state->Pending || (bfmcp_state->Queue && car(bfmcp_state->Queue))
        bfmcp_state->Pending = nil
        bfmcp_schedule_drain()
    )
    t
)
)

procedure( bfmcp_drain_cb(@optional window timerId elapsedTime)
    when(boundp('bfmcp_state)
        bfmcp_state->DrainTimerId = nil
        bfmcp_drain_queue()
    )
)

procedure( bfmcp_schedule_drain()
    when(boundp('bfmcp_state)
        unless(bfmcp_state->DrainTimerId
            bfmcp_state->DrainTimerId = axlUIWTimerAdd(nil 10 t 'bfmcp_drain_cb)
        )
    )
)

procedure( bfmcp_push_design_cb(@optional window timerId elapsedTime)
let((cid designPath prev)
    when(boundp('bfmcp_state)
        cid = bfmcp_state->RelayCid
        when(cid
            designPath = bfmcp_current_design_path()
            prev = bfmcp_state->LastNotifiedDesign
            when(designPath && designPath != "" && designPath != "unnamed.brd" && !equal(designPath prev)
                bfmcp_state->LastNotifiedDesign = designPath
                errset(ipcWriteProcess(cid sprintf(nil "NOTIFY:design:%s\n" designPath)) nil)
            )
        )
    )
)
)

procedure( bfmcp_design_save_check_cb(@optional window timerId elapsedTime)
    when(boundp('bfmcp_state)
        bfmcp_state->DesignTimerId = nil
        bfmcp_push_design_cb()
    )
)

; Cadence axlTriggerSet callbacks must strictly accept a single argument and return non-nil
procedure( bfmcp_open_trigger(t_open)
    errset(bfmcp_push_design_cb() nil)
    t
)

procedure( bfmcp_save_trigger(t_save)
let((oldName newName)
    when(listp(t_save)
        oldName = car(t_save)
        newName = cadr(t_save)
        when(stringp(newName) && newName != "" && !equal(oldName newName)
            when(boundp('bfmcp_state) && bfmcp_fn_defined('axlUIWTimerAdd)
                when(bfmcp_state->DesignTimerId && bfmcp_fn_defined('axlUIWTimerRemove)
                    errset(axlUIWTimerRemove(bfmcp_state->DesignTimerId) nil)
                )
                bfmcp_state->DesignTimerId = car(errset(axlUIWTimerAdd(nil 200 t 'bfmcp_design_save_check_cb) nil))
            )
        )
    )
    t
)
)

procedure( bfmcp_register_design_triggers()
    unless(boundp('bfmcp_state)
        defvar(bfmcp_state ncons(nil))
    )
    ; Remove any legacy 3s repeating timer left over from hot-reload so form DBIDs stay valid
    when(bfmcp_state->DesignTimerId && bfmcp_fn_defined('axlUIWTimerRemove)
        errset(axlUIWTimerRemove(bfmcp_state->DesignTimerId) nil)
        bfmcp_state->DesignTimerId = nil
    )
    when(bfmcp_fn_defined('axlTriggerSet)
        when(bfmcp_fn_defined('axlTriggerClear)
            errset(axlTriggerClear('open 'bfmcp_open_trigger) nil)
            errset(axlTriggerClear('save 'bfmcp_save_trigger) nil)
        )
        errset(axlTriggerSet('open 'bfmcp_open_trigger) nil)
        errset(axlTriggerSet('save 'bfmcp_save_trigger) nil)
        bfmcp_state->DesignTriggersRegistered = t
    )
    t
)

procedure( bfmcp_handle_stdout_line(line)
let((tokens reqId mode payload port prevFailures)
    when(line && line != ""
        cond(
            (rexMatchp("^READY:" line)
                tokens = parseString(line ":")
                when(length(tokens) >= 2
                    port = atoi(cadr(tokens))
                    when(numberp(port) && port > 0
                        prevFailures = or(bfmcp_state->ConsecutiveFailures 0)
                        bfmcp_clear_ready_timer()
                        bfmcp_state->Port = port
                        bfmcp_state->ConsecutiveFailures = 0
                        bfmcp_state->LastStderr = nil
                        if(prevFailures > 0 then
                            bfmcp_log_always(">>BoomFlow Cadence MCP: Allegro bridge recovered on 127.0.0.1:%d (v%s)\n" port bfmcp_bridge_version)
                        else
                            bfmcp_log_always(">>BoomFlow Cadence MCP: Allegro bridge ready on 127.0.0.1:%d (v%s)\n" port bfmcp_bridge_version)
                        )
                        bfmcp_push_design_cb()
                    )
                )
            )
            (rexMatchp("^REQUEST:" line)
                tokens = parseString(line ":")
                when(length(tokens) >= 4
                    reqId = cadr(tokens)
                    mode = caddr(tokens)
                    payload = buildString(cdddr(tokens) ":")
                    when(bfmcp_enqueue(reqId mode payload)
                        bfmcp_log(">>BoomFlow Cadence MCP: queued %s (%s)\n" reqId mode)
                        bfmcp_schedule_drain()
                    )
                )
            )
        )
    )
)
)

procedure( bfmcp_on_stdout(@optional a b c)
prog((raw lines ln)
    when(bfmcp_is_stale_cid(a)
        return(nil)
    )
    raw = bfmcp_extract_line(a b c)
    when(raw && raw != "" && boundp('bfmcp_state)
        bfmcp_state->StdoutBuf = strcat(or(bfmcp_state->StdoutBuf "") raw)
        while(rexMatchp("\n" bfmcp_state->StdoutBuf)
            lines = parseString(bfmcp_state->StdoutBuf "\n")
            if(rexMatchp("\n$" bfmcp_state->StdoutBuf) then
                bfmcp_state->StdoutBuf = ""
                foreach(item lines
                    ln = car(parseString(item "\r"))
                    when(ln && ln != ""
                        bfmcp_handle_stdout_line(ln)
                    )
                )
            else
                bfmcp_state->StdoutBuf = car(last(lines))
                foreach(item reverse(cdr(reverse(lines)))
                    ln = car(parseString(item "\r"))
                    when(ln && ln != ""
                        bfmcp_handle_stdout_line(ln)
                    )
                )
            )
        )
    )
    return(t)
)
)

procedure( bfmcp_backoff_ms(failures)
    cond(
        (failures <= 1 500)
        (failures == 2 1000)
        (failures == 3 2000)
        (failures == 4 4000)
        (t 8000)
    )
)

procedure( bfmcp_schedule_retry(wasReady @optional reason)
prog((failures delayMs lastErr)
    unless(boundp('bfmcp_state) return(nil))
    when(bfmcp_state->Stopping return(nil))
    lastErr = reason
    unless(lastErr && lastErr != ""
        lastErr = bfmcp_state->LastStderr
    )
    failures = if(wasReady then 0 else or(bfmcp_state->ConsecutiveFailures 0) + 1)
    bfmcp_state->ConsecutiveFailures = failures
    if(failures >= 5 then
        if(lastErr && lastErr != "" then
            bfmcp_log_always(">>BoomFlow Cadence MCP: relay failed %d times before ready (%s). Auto-retry paused; run 'bfmcp_restart' after fixing.\n" failures lastErr)
        else
            bfmcp_log_always(">>BoomFlow Cadence MCP: relay failed %d times before ready. Auto-retry paused; run 'bfmcp_restart' after fixing.\n" failures)
        )
        return(nil)
    else
        delayMs = if(wasReady then 500 else bfmcp_backoff_ms(failures))
        when(bfmcp_fn_defined('axlUIWTimerAdd)
            unless(bfmcp_state->RestartTimerId
                bfmcp_state->RestartTimerId = axlUIWTimerAdd(nil delayMs t 'bfmcp_restart_cb)
            )
        )
        if(wasReady then
            bfmcp_log_always(">>BoomFlow Cadence MCP: Allegro relay exited; restarting in %dms.\n" delayMs)
        else
            if(lastErr && lastErr != "" then
                bfmcp_log_always(">>BoomFlow Cadence MCP: relay start failed (%s), retrying in %dms (%d/5).\n" lastErr delayMs failures)
            else
                bfmcp_log_always(">>BoomFlow Cadence MCP: relay start failed, retrying in %dms (%d/5).\n" delayMs failures)
            )
        )
        return(t)
    )
)
)

procedure( bfmcp_handle_startup_failure(reason)
prog((cid)
    unless(boundp('bfmcp_state) return(nil))
    when(bfmcp_state->Stopping || bfmcp_state->Port return(nil))
    cid = bfmcp_state->RelayCid
    bfmcp_state->RelayCid = nil
    bfmcp_state->Port = nil
    bfmcp_state->StdoutBuf = ""
    when(reason && reason != ""
        bfmcp_state->LastStderr = reason
    )
    bfmcp_clear_timers()
    bfmcp_reset_state()
    when(cid && bfmcp_fn_defined('ipcKillProcess)
        errset(ipcKillProcess(cid) nil)
    )
    bfmcp_schedule_retry(nil reason)
    return(t)
)
)

procedure( bfmcp_ready_watchdog_cb(@optional window timerId elapsedTime)
    when(boundp('bfmcp_state)
        bfmcp_state->ReadyTimerId = nil
        unless(bfmcp_state->Stopping || bfmcp_state->Port
            bfmcp_handle_startup_failure("startup READY timeout")
        )
    )
)

procedure( bfmcp_arm_ready_watchdog()
    when(boundp('bfmcp_state)
        bfmcp_clear_ready_timer()
        when(bfmcp_fn_defined('axlUIWTimerAdd)
            bfmcp_state->ReadyTimerId = axlUIWTimerAdd(nil bfmcp_ready_timeout_ms t 'bfmcp_ready_watchdog_cb)
        )
    )
)

procedure( bfmcp_on_stderr(@optional a b c)
prog((raw)
    when(bfmcp_is_stale_cid(a)
        return(nil)
    )
    raw = bfmcp_extract_line(a b c)
    when(raw && raw != ""
        raw = car(parseString(raw "\r\n"))
        when(raw && raw != ""
            when(boundp('bfmcp_state)
                bfmcp_state->LastStderr = raw
            )
            when(bfmcp_verbose || rexMatchp("error|fail|fatal|timeout|exception" lowerCase(raw)) || (boundp('bfmcp_state) && !bfmcp_state->Port)
                bfmcp_log_always(">>BoomFlow Cadence MCP relay: %s\n" raw)
            )
            ; cdsServIpc handshake timeouts do not fire on_exit; recover actively
            when(boundp('bfmcp_state) && !bfmcp_state->Port && !bfmcp_state->Stopping && bfmcp_is_ipc_connect_timeout(raw)
                bfmcp_handle_startup_failure(raw)
            )
        )
    )
    return(t)
)
)

procedure( bfmcp_restart_cb(@optional window timerId elapsedTime)
    when(boundp('bfmcp_state)
        bfmcp_state->RestartTimerId = nil
        unless(bfmcp_state->Stopping
            unless(bfmcp_start()
                bfmcp_schedule_retry(nil "relay process start failed")
            )
        )
    )
)

procedure( bfmcp_on_exit(@optional a b c)
prog((wasReady stopping lastErr)
    when(bfmcp_is_stale_cid(a)
        return(nil)
    )
    stopping = nil
    wasReady = nil
    lastErr = nil
    when(boundp('bfmcp_state)
        stopping = bfmcp_state->Stopping
        wasReady = (bfmcp_state->Port != nil)
        lastErr = bfmcp_state->LastStderr
        bfmcp_state->RelayCid = nil
        bfmcp_state->Port = nil
        bfmcp_state->StdoutBuf = ""
        bfmcp_clear_timers()
        bfmcp_reset_state()
        unless(stopping
            bfmcp_schedule_retry(wasReady lastErr)
        )
    )
    unless(boundp('bfmcp_state)
        bfmcp_log_always(">>BoomFlow Cadence MCP: Allegro relay exited.\n")
    )
    return(t)
)
)

procedure( bfmcp_is_alive()
let((cid alive)
    cid = bfmcp_state->RelayCid
    alive = nil
    when(cid && bfmcp_fn_defined('ipcIsAliveProcess)
        errset(alive = ipcIsAliveProcess(cid) nil)
    )
    alive
)
)

procedure( bfmcp_stop()
let((cid)
    when(boundp('bfmcp_state)
        bfmcp_state->Stopping = t
        cid = bfmcp_state->RelayCid
        bfmcp_state->RelayCid = nil
        bfmcp_state->Port = nil
        bfmcp_state->StdoutBuf = ""
        bfmcp_clear_timers()
        bfmcp_clear_restart_timer()
        bfmcp_clear_deferred_init_timer()
        when(cid
            when(bfmcp_fn_defined('ipcWriteProcess)
                errset(ipcWriteProcess(cid "SHUTDOWN\n") nil)
            )
            when(bfmcp_fn_defined('ipcKillProcess)
                errset(ipcKillProcess(cid) nil)
            )
        )
        bfmcp_reset_state()
        bfmcp_log_always(">>BoomFlow Cadence MCP: Allegro bridge stopped.\n")
    )
    t
)
)

procedure( bfmcp_start()
prog((oldCid binPath designPath ver cmdLine ret cid)
    unless(boundp('bfmcp_state)
        defvar(bfmcp_state ncons(nil))
    )
    when(bfmcp_is_alive() && (bfmcp_state->Port || bfmcp_state->ReadyTimerId)
        return(t)
    )
    oldCid = bfmcp_state->RelayCid
    bfmcp_state->RelayCid = nil
    bfmcp_state->Port = nil
    bfmcp_state->Stopping = nil
    bfmcp_state->StdoutBuf = ""
    bfmcp_state->LastStderr = nil
    bfmcp_clear_timers()
    bfmcp_clear_restart_timer()
    bfmcp_clear_deferred_init_timer()
    when(oldCid && bfmcp_fn_defined('ipcKillProcess)
        errset(ipcKillProcess(oldCid) nil)
    )
    bfmcp_reset_state()

    unless(bfmcp_fn_defined('ipcBeginProcess)
        bfmcp_log_always(">>BoomFlow Cadence MCP: ipcBeginProcess unavailable. Verify cdsServIpc is in PATH.\n")
        return(nil)
    )

    binPath = bfmcp_resolve_binary()
    designPath = bfmcp_current_design_path()
    ver = bfmcp_allegro_version()
    cmdLine = sprintf(nil "\"%s\" relay --app allegro --design \"%s\" --cadence-version \"%s\" --bridge-version \"%s\"" binPath designPath ver bfmcp_bridge_version)

    ret = errset(ipcBeginProcess(cmdLine "" "bfmcp_on_stdout" "bfmcp_on_stderr" "bfmcp_on_exit") t)
    unless(ret
        ret = errset(ipcBeginProcess(cmdLine "" 'bfmcp_on_stdout 'bfmcp_on_stderr 'bfmcp_on_exit) t)
    )
    cid = if(ret then car(ret) else nil)
    bfmcp_state->RelayCid = cid
    if(cid then
        bfmcp_arm_ready_watchdog()
        return(t)
    else
        bfmcp_log_always(">>BoomFlow Cadence MCP: failed to spawn relay: %s\n" cmdLine)
        return(nil)
    )
)
)

procedure( bfmcp_deferred_init_cb(@optional window timerId elapsedTime)
    when(boundp('bfmcp_state)
        bfmcp_state->DeferredInitTimerId = nil
        unless(bfmcp_state->Stopping
            unless(bfmcp_is_alive() && (bfmcp_state->Port || bfmcp_state->ReadyTimerId)
                bfmcp_state->ConsecutiveFailures = 0
                unless(bfmcp_start()
                    bfmcp_schedule_retry(nil bfmcp_state->LastStderr)
                )
            )
        )
    )
)

procedure( bfmcp_schedule_start()
prog(()
    unless(boundp('bfmcp_state)
        defvar(bfmcp_state ncons(nil))
    )
    when(bfmcp_is_alive() && (bfmcp_state->Port || bfmcp_state->ReadyTimerId)
        return(t)
    )
    bfmcp_state->Stopping = nil
    bfmcp_state->ConsecutiveFailures = 0
    if(bfmcp_fn_defined('axlUIWTimerAdd) then
        unless(bfmcp_state->DeferredInitTimerId
            bfmcp_state->DeferredInitTimerId = axlUIWTimerAdd(nil bfmcp_deferred_init_ms t 'bfmcp_deferred_init_cb)
        )
        return(t)
    else
        return(bfmcp_start())
    )
)
)

procedure( bfmcp_status_cmd()
    if(bfmcp_is_alive() && bfmcp_state->Port then
        bfmcp_log_always(">>BoomFlow Cadence MCP v%s: running on 127.0.0.1:%L (design=%s)\n" bfmcp_bridge_version bfmcp_state->Port bfmcp_current_design_path())
    else
        bfmcp_log_always(">>BoomFlow Cadence MCP v%s: NOT running (failures=%L). Run 'bfmcp_restart' to start.\n" bfmcp_bridge_version or(bfmcp_state->ConsecutiveFailures 0))
    )
    t
)

procedure( bfmcp_restart_cmd()
    bfmcp_stop()
    bfmcp_state->ConsecutiveFailures = 0
    bfmcp_start()
)

axlCmdRegister("bfmcp_status" 'bfmcp_status_cmd ?cmdType "general")
axlCmdRegister("bfmcp_restart" 'bfmcp_restart_cmd ?cmdType "general")
axlCmdRegister("bfmcp_stop" 'bfmcp_stop ?cmdType "general")

; Defer cdsServIpc spawn until Allegro finishes loading the board & enters UI loop
bfmcp_register_design_triggers()
bfmcp_schedule_start()
