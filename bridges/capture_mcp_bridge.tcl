# ==============================================================================
# boomflow-cadence-mcp -- Universal OrCAD Capture Bridge (Pure Tcl, Zero Deps)
# ==============================================================================
# Version: 0.3.2
# Compatible with OrCAD Capture CIS SPB 16.6 (Tcl 8.4) through 24.1+ (Tcl 8.6).
#
# Drop into OrCAD Capture's capAutoLoad folder, or load manually in Capture's
# View -> Command Window:
#   source {C:/path/to/capture_mcp_bridge.tcl}
#
# Architecture & Enhancements (synced with BoomFlow v0.3.10):
#   - Binds strictly to 127.0.0.1 on the first free port in [18330..18349].
#   - Random per-session 256-bit secret token stored in
#     %LOCALAPPDATA%/boomflow-cadence-mcp/instances/capture-<pid>.json
#   - Challenge + HMAC-SHA256 authentication (with strict per-session token
#     fallback if Tcllib sha256 is absent).
#   - Zero-overhead Tcl 8.4 compatibility layer (SPB 16.6): guarded lassign,
#     dict, nowMillis, pure-Tcl Base64 fallback, and safe source encoding.
#   - Universal primitives: ping, status, inspect (designs/pages/page_summary/
#     parts/selection/properties/offpage_audit/bom), locate (part/offpage_net),
#     batch_edit (update_properties/nc_mark/place_from_library/set_active_design),
#     eval_tcl, run_file, save.
#   - Built-in ::BoomFlowMCP:: helpers (emit, ensureLoaded, evictLibCache,
#     refreshPage, getRootSchematic) reusable from eval_tcl / run_file scripts.
# ==============================================================================

namespace eval ::BoomFlowMCP {
    variable version "0.3.2"
    variable protocolVersion "1"

    # Tcl 8.4 compatibility layer (OrCAD Capture 16.6 embeds tcl84.dll).
    # Zero overhead on Tcl 8.5/8.6: only defined when built-in commands are absent.
    if {[llength [info commands ::lassign]] == 0} {
        proc ::BoomFlowMCP::lassign {listVal args} {
            set listLen [llength $listVal]
            set idx 0
            foreach varName $args {
                if {$idx < $listLen} {
                    uplevel 1 [list set $varName [lindex $listVal $idx]]
                } else {
                    uplevel 1 [list set $varName ""]
                }
                incr idx
            }
            if {$idx < $listLen} {
                return [lrange $listVal $idx end]
            }
            return ""
        }
    }

    if {[llength [info commands ::dict]] == 0} {
        catch {package require dict}
    }
    if {[llength [info commands ::dict]] == 0} {
        proc ::BoomFlowMCP::_dictValidate {dictVal} {
            if {[catch {llength $dictVal} len] != 0 || ($len % 2) != 0} {
                return -code error "missing value to go with key"
            }
        }
        proc ::BoomFlowMCP::dict {subcmd args} {
            set argc [llength $args]
            switch -exact -- $subcmd {
                "create" {
                    if {($argc % 2) != 0} {
                        return -code error "wrong # args: dict create ?key value ...?"
                    }
                    array set _m $args
                    return [array get _m]
                }
                "get" {
                    set d [lindex $args 0]
                    ::BoomFlowMCP::_dictValidate $d
                    if {$argc == 1} {
                        array set _m $d
                        return [array get _m]
                    }
                    foreach k [lrange $args 1 end] {
                        ::BoomFlowMCP::_dictValidate $d
                        array unset _m
                        array set _m $d
                        if {![info exists _m($k)]} {
                            return -code error "key \"$k\" not known in dictionary"
                        }
                        set d $_m($k)
                    }
                    return $d
                }
                "exists" {
                    set d [lindex $args 0]
                    ::BoomFlowMCP::_dictValidate $d
                    foreach k [lrange $args 1 end] {
                        if {[catch {llength $d} len] != 0 || ($len % 2) != 0} { return 0 }
                        array unset _m
                        array set _m $d
                        if {![info exists _m($k)]} { return 0 }
                        set d $_m($k)
                    }
                    return 1
                }
                "set" {
                    set varName [lindex $args 0]
                    set keys [lrange $args 1 end-1]
                    set val [lindex $args end]
                    upvar 1 $varName _target
                    if {![info exists _target]} { set _target {} }
                    ::BoomFlowMCP::_dictValidate $_target
                    array set _m $_target
                    if {[llength $keys] == 1} {
                        set _m([lindex $keys 0]) $val
                    } else {
                        set k0 [lindex $keys 0]
                        set sub {}
                        if {[info exists _m($k0)]} { set sub $_m($k0) }
                        array set _sm $sub
                        set _sm([lindex $keys 1]) $val
                        set _m($k0) [array get _sm]
                    }
                    set _target [array get _m]
                    return $_target
                }
                "unset" {
                    set varName [lindex $args 0]
                    set key [lindex $args 1]
                    upvar 1 $varName _target
                    if {![info exists _target]} { set _target {} }
                    ::BoomFlowMCP::_dictValidate $_target
                    array set _m $_target
                    if {[info exists _m($key)]} { unset _m($key) }
                    set _target [array get _m]
                    return $_target
                }
                "size" {
                    set d [lindex $args 0]
                    ::BoomFlowMCP::_dictValidate $d
                    array set _m $d
                    return [array size _m]
                }
                "keys" {
                    set d [lindex $args 0]
                    ::BoomFlowMCP::_dictValidate $d
                    array set _m $d
                    return [array names _m]
                }
                "for" {
                    set vars [lindex $args 0]
                    set d [lindex $args 1]
                    set body [lindex $args 2]
                    ::BoomFlowMCP::_dictValidate $d
                    array set _m $d
                    set flat [array get _m]
                    set kVar [lindex $vars 0]
                    set vVar [lindex $vars 1]
                    set code [catch {uplevel 1 [list foreach [list $kVar $vVar] $flat $body]} result]
                    if {$code == 0} {
                        return ""
                    } elseif {$code == 2} {
                        return -code return $result
                    } elseif {$code == 1} {
                        return -code error -errorinfo $::errorInfo -errorcode $::errorCode $result
                    } else {
                        return -code $code $result
                    }
                }
                default {
                    return -code error "unsupported dict subcommand in Tcl 8.4 shim: $subcmd"
                }
            }
        }
    }

    if {![info exists started]} { variable started 0 }
    if {![info exists serverSock]} { variable serverSock "" }
    if {![info exists port]} { variable port 0 }
    if {![info exists instanceId]} { variable instanceId "" }
    if {![info exists registryFile]} { variable registryFile "" }
    if {![info exists sessionToken]} { variable sessionToken "" }
    if {![info exists authMode]} { variable authMode "token" }
    variable clientAuth
    if {![info exists clientAuth]} { set clientAuth [dict create] }
    variable outputBuffer {}
    variable fileSigs
    if {[info exists fileSigs] && ![array exists fileSigs]} { unset fileSigs }
    if {![array exists fileSigs]} { array set fileSigs {} }

    # Detect native Tcl 8.6 binary encode/decode base64 once
    variable hasNativeBase64 0
    if {[catch {binary encode base64 "ok"}] == 0 && [catch {binary decode base64 "b2s="}] == 0} {
        set hasNativeBase64 1
    }
    variable _b64Alphabet "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
    variable _b64Map
    if {[info exists _b64Map] && ![array exists _b64Map]} { unset _b64Map }
    if {![array exists _b64Map]} {
        array set _b64Map {}
        for {set _bi 0} {$_bi < 64} {incr _bi} {
            set _b64Map([string index $_b64Alphabet $_bi]) $_bi
        }
    }

    variable portStart 18330
    variable portEnd 18349
    if {[info exists ::env(BOOMFLOW_MCP_CAPTURE_PORT_START)] && [string is integer -strict $::env(BOOMFLOW_MCP_CAPTURE_PORT_START)]} {
        set portStart $::env(BOOMFLOW_MCP_CAPTURE_PORT_START)
    }
    if {[info exists ::env(BOOMFLOW_MCP_CAPTURE_PORT_END)] && [string is integer -strict $::env(BOOMFLOW_MCP_CAPTURE_PORT_END)]} {
        set portEnd $::env(BOOMFLOW_MCP_CAPTURE_PORT_END)
    }
}

proc ::BoomFlowMCP::log {msg} {
    puts "BoomFlow Cadence MCP: $msg"
}

proc ::BoomFlowMCP::emit {msg} {
    variable outputBuffer
    lappend outputBuffer $msg
}

proc ::BoomFlowMCP::nowMillis {} {
    if {[catch {clock milliseconds} ms] == 0} {
        return $ms
    }
    if {[catch {clock clicks -milliseconds} clicks] == 0} {
        set mask32 [expr {(wide(65536) * 65536) - 1}]
        return [expr {wide($clicks) & $mask32}]
    }
    return [expr {wide([clock seconds]) * 1000}]
}

proc ::BoomFlowMCP::stripExtendedPrefix {p} {
    set head [string range $p 0 3]
    if {$head eq "//?/" || $head eq "\\\\?\\"} {
        return [string range $p 4 end]
    }
    return $p
}

proc ::BoomFlowMCP::normalizePath {p} {
    set clean [::BoomFlowMCP::stripExtendedPrefix $p]
    set clean [string map {"\\" "/"} $clean]
    if {[string match "//*" $clean]} {
        set rest [string range $clean 2 end]
        regsub -all {//+} $rest "/" rest
        return "//$rest"
    }
    regsub -all {//+} $clean "/" clean
    return $clean
}

proc ::BoomFlowMCP::jsonEscape {val} {
    set s [string map [list "\\" "\\\\" "\"" "\\\"" "\n" "\\n" "\r" "\\r" "\t" "\\t"] $val]
    regsub -all {[\x00-\x08\x0b\x0c\x0e-\x1f]} $s "" s
    return $s
}

proc ::BoomFlowMCP::jsonStr {val} {
    return "\"[::BoomFlowMCP::jsonEscape $val]\""
}

proc ::BoomFlowMCP::b64EncodePure {raw} {
    variable _b64Alphabet
    if {[string length $raw] == 0} { return "" }
    binary scan $raw c* signedBytes
    set len [llength $signedBytes]
    set out ""
    for {set i 0} {$i < $len} {incr i 3} {
        set b0 [expr {[lindex $signedBytes $i] & 0xff}]
        set has1 [expr {($i + 1) < $len}]
        set has2 [expr {($i + 2) < $len}]
        set b1 [expr {$has1 ? ([lindex $signedBytes [expr {$i + 1}]] & 0xff) : 0}]
        set b2 [expr {$has2 ? ([lindex $signedBytes [expr {$i + 2}]] & 0xff) : 0}]
        set n [expr {($b0 << 16) | ($b1 << 8) | $b2}]
        append out [string index $_b64Alphabet [expr {($n >> 18) & 63}]]
        append out [string index $_b64Alphabet [expr {($n >> 12) & 63}]]
        if {$has1} {
            append out [string index $_b64Alphabet [expr {($n >> 6) & 63}]]
        } else {
            append out "="
        }
        if {$has2} {
            append out [string index $_b64Alphabet [expr {$n & 63}]]
        } else {
            append out "="
        }
    }
    return $out
}

proc ::BoomFlowMCP::b64DecodePure {clean} {
    variable _b64Map
    set len [string length $clean]
    if {$len == 0} { return "" }
    set outBytes {}
    for {set i 0} {$i < $len} {incr i 4} {
        set c0 [string index $clean $i]
        set c1 [string index $clean [expr {$i + 1}]]
        set c2 [string index $clean [expr {$i + 2}]]
        set c3 [string index $clean [expr {$i + 3}]]
        if {![info exists _b64Map($c0)] || ![info exists _b64Map($c1)]} { break }
        set v0 $_b64Map($c0)
        set v1 $_b64Map($c1)
        set v2 0
        set v3 0
        set pad2 [expr {$c2 eq "=" || $c2 eq ""}]
        set pad3 [expr {$c3 eq "=" || $c3 eq ""}]
        if {!$pad2 && [info exists _b64Map($c2)]} { set v2 $_b64Map($c2) }
        if {!$pad3 && [info exists _b64Map($c3)]} { set v3 $_b64Map($c3) }
        set n [expr {($v0 << 18) | ($v1 << 12) | ($v2 << 6) | $v3}]
        lappend outBytes [expr {($n >> 16) & 0xff}]
        if {!$pad2} {
            lappend outBytes [expr {($n >> 8) & 0xff}]
        }
        if {!$pad3} {
            lappend outBytes [expr {$n & 0xff}]
        }
    }
    return [binary format c* $outBytes]
}

proc ::BoomFlowMCP::b64EncodeUtf8 {text} {
    variable hasNativeBase64
    set raw [encoding convertto utf-8 $text]
    if {$hasNativeBase64} {
        set encoded [binary encode base64 $raw]
        return [string map [list "\n" "" "\r" ""] $encoded]
    }
    return [::BoomFlowMCP::b64EncodePure $raw]
}

proc ::BoomFlowMCP::b64DecodeUtf8 {b64} {
    variable hasNativeBase64
    set clean [string map [list "\n" "" "\r" "" " " "" "\t" ""] $b64]
    if {$clean eq ""} { return "" }
    if {$hasNativeBase64} {
        set raw [binary decode base64 $clean]
    } else {
        set raw [::BoomFlowMCP::b64DecodePure $clean]
    }
    return [encoding convertfrom utf-8 $raw]
}

proc ::BoomFlowMCP::randomHex {bytes} {
    set ms [::BoomFlowMCP::nowMillis]
    set seed [expr {([clock clicks] ^ int($ms & 0x7fffffff) ^ ([pid] * 2654435761)) & 0x7fffffff}]
    expr {srand($seed)}
    set hex ""
    for {set i 0} {$i < $bytes} {incr i} {
        set r1 [expr {int(rand() * 256)}]
        set r2 [expr {([clock clicks] + $i * 131) & 0xff}]
        append hex [format "%02x" [expr {($r1 ^ $r2) & 0xff}]]
    }
    return $hex
}

proc ::BoomFlowMCP::sourceUtf8 {filePath} {
    set norm [::BoomFlowMCP::normalizePath $filePath]
    if {[catch {package vsatisfies [info tclversion] 8.5} isModern] == 0 && $isModern} {
        return [uplevel #0 [list source -encoding utf-8 $norm]]
    }
    return [uplevel #0 [list source $norm]]
}

# Hot-reload helper: sources filePath on first load and reloads whenever mtime:size changes.
proc ::BoomFlowMCP::ensureLoaded {filePath {force 0}} {
    variable fileSigs
    set norm [::BoomFlowMCP::normalizePath $filePath]
    if {$norm eq "" || ![file exists $norm]} {
        error "Script file not found: $filePath"
    }
    set sig "[file mtime $norm]:[file size $norm]"
    if {!$force && [info exists fileSigs($norm)] && $fileSigs($norm) eq $sig} {
        return 0
    }
    ::BoomFlowMCP::sourceUtf8 $norm
    set fileSigs($norm) $sig
    return 1
}

proc ::BoomFlowMCP::detectAuthMode {} {
    variable authMode
    if {[catch {package require sha256}] == 0 && [llength [info commands ::sha2::hmac]] > 0} {
        set authMode "hmac-sha256"
    } elseif {[llength [info commands ::sha2::hmac]] > 0} {
        set authMode "hmac-sha256"
    } else {
        set authMode "token"
    }
    return $authMode
}

proc ::BoomFlowMCP::computeHmac {key challenge} {
    if {[llength [info commands ::sha2::hmac]] > 0} {
        return [string tolower [::sha2::hmac -hex -key $key $challenge]]
    }
    return ""
}

proc ::BoomFlowMCP::getInstancesDir {} {
    if {[info exists ::env(BOOMFLOW_CADENCE_MCP_HOME)] && $::env(BOOMFLOW_CADENCE_MCP_HOME) ne ""} {
        set root $::env(BOOMFLOW_CADENCE_MCP_HOME)
    } elseif {[info exists ::env(LOCALAPPDATA)] && $::env(LOCALAPPDATA) ne ""} {
        set root [file join $::env(LOCALAPPDATA) "boomflow-cadence-mcp"]
    } elseif {[info exists ::env(HOME)] && $::env(HOME) ne ""} {
        set root [file join $::env(HOME) ".boomflow-cadence-mcp"]
    } else {
        set root [file join [::BoomFlowMCP::getTempDir] "boomflow-cadence-mcp"]
    }
    set dir [file join $root "instances"]
    catch {file mkdir $dir}
    return [string map {"\\" "/"} $dir]
}

proc ::BoomFlowMCP::getTempDir {} {
    if {[info exists ::env(TEMP)] && $::env(TEMP) ne ""} { return $::env(TEMP) }
    if {[info exists ::env(TMP)] && $::env(TMP) ne ""} { return $::env(TMP) }
    return "/tmp"
}

proc ::BoomFlowMCP::isNull {obj} {
    return [expr {$obj eq "" || $obj eq "NULL" || $obj eq "0x0" || $obj eq "0"}]
}

proc ::BoomFlowMCP::makeUntrackedCString {text} {
    if {[llength [info commands DboTclHelper_sMakeCString]] > 0} {
        if {[catch {set cs [DboTclHelper_sMakeCString $text 0]}] == 0} {
            return [list $cs 1]
        }
    }
    if {[llength [info commands DboTclHelper_sMakeCStringAppOwned]] > 0} {
        if {[catch {set cs [DboTclHelper_sMakeCStringAppOwned]}] == 0} {
            if {$text eq ""} {
                return [list $cs 1]
            }
            if {[llength [info commands DboTclHelper_sSetCString]] > 0} {
                if {[catch {DboTclHelper_sSetCString $cs $text}] == 0} {
                    return [list $cs 1]
                }
            }
            if {[llength [info commands DboTclHelper_sDeleteCString]] > 0} {
                catch {DboTclHelper_sDeleteCString $cs}
            }
        }
    }
    if {[llength [info commands DboTclHelper_sMakeCString]] > 0} {
        if {[catch {set cs [DboTclHelper_sMakeCString $text]}] == 0} {
            return [list $cs 0]
        }
    }
    return [list $text 0]
}

proc ::BoomFlowMCP::deleteUntrackedCString {handle manualFree} {
    if {!$manualFree || $handle eq ""} { return }
    if {[llength [info commands DboTclHelper_sDeleteCString]] > 0} {
        catch {DboTclHelper_sDeleteCString $handle}
    }
}

proc ::BoomFlowMCP::makeUntrackedInt {{initialValue 0}} {
    if {[llength [info commands DboTclHelper_sMakeInt]] > 0} {
        if {[catch {set ptr [DboTclHelper_sMakeInt $initialValue 0]}] == 0 && $ptr ne ""} {
            return [list $ptr 1]
        }
    }
    if {$initialValue == 0 && [llength [info commands DboTclHelper_sMakeIntAppOwned]] > 0} {
        if {[catch {set ptr [DboTclHelper_sMakeIntAppOwned]}] == 0 && $ptr ne ""} {
            return [list $ptr 1]
        }
    }
    if {[llength [info commands DboTclHelper_sMakeInt]] > 0} {
        if {[catch {set ptr [DboTclHelper_sMakeInt]}] == 0 && $ptr ne ""} {
            return [list $ptr 0]
        }
    }
    return [list "" 0]
}

proc ::BoomFlowMCP::deleteUntrackedInt {handle manualFree} {
    if {!$manualFree || $handle eq ""} { return }
    if {[llength [info commands DboTclHelper_sDeleteInt]] > 0} {
        catch {DboTclHelper_sDeleteInt $handle}
    }
}

proc ::BoomFlowMCP::makeUntrackedDboValueType {} {
    if {[llength [info commands DboTclHelper_sMakeDboValueType]] > 0} {
        if {[catch {set ptr [DboTclHelper_sMakeDboValueType 0]}] == 0 && $ptr ne ""} {
            return [list $ptr 1]
        }
        if {[catch {set ptr [DboTclHelper_sMakeDboValueType]}] == 0 && $ptr ne ""} {
            return [list $ptr 0]
        }
    }
    return [list "" 0]
}

proc ::BoomFlowMCP::deleteUntrackedDboValueType {handle manualFree} {
    if {!$manualFree || $handle eq ""} { return }
    if {[llength [info commands DboTclHelper_sDeleteDboValueType]] > 0} {
        catch {DboTclHelper_sDeleteDboValueType $handle}
    }
}

proc ::BoomFlowMCP::getCString {obj method} {
    if {[::BoomFlowMCP::isNull $obj]} { return "" }
    lassign [::BoomFlowMCP::makeUntrackedCString ""] cs owned
    set val ""
    if {[catch {$obj $method $cs}] == 0} {
        catch {set val [DboTclHelper_sGetConstCharPtr $cs]}
    }
    ::BoomFlowMCP::deleteUntrackedCString $cs $owned
    return $val
}

proc ::BoomFlowMCP::getObjId {obj st} {
    if {[::BoomFlowMCP::isNull $obj]} { return "" }
    set oid ""
    if {[catch {set oid [$obj GetId $st]}] != 0} {
        catch {set oid [$obj GetId]}
    }
    if {[::BoomFlowMCP::isNull $oid]} { return "" }
    return [string trim "$oid"]
}

proc ::BoomFlowMCP::getDefaultObjectColor {} {
    if {[info exists ::DboValue_DEFAULT_OBJECT_COLOR]} {
        return $::DboValue_DEFAULT_OBJECT_COLOR
    }
    return 48
}

proc ::BoomFlowMCP::getGreyObjectColor {} {
    if {[info exists ::DboValue_COLOR45]} {
        return $::DboValue_COLOR45
    }
    return 45
}

proc ::BoomFlowMCP::getCaptureVersion {} {
    set ver ""
    catch {set ver [GetVersion]}
    if {$ver eq ""} {
        catch {set ver [file tail [file dirname [file dirname [file dirname [info nameofexecutable]]]]]}
    }
    return $ver
}

proc ::BoomFlowMCP::getRootSchematic {dObj st} {
    if {[::BoomFlowMCP::isNull $dObj]} { return "NULL" }
    foreach method {GetRootSchematic GetRootView} {
        foreach args [list [list $st] [list]] {
            if {[catch {set res [eval [concat [list $dObj $method] $args]]}] == 0 && ![::BoomFlowMCP::isNull $res]} {
                set sch $res
                catch {set sch [DboViewToDboSchematic $res]}
                if {![::BoomFlowMCP::isNull $sch]} { return $sch }
                return $res
            }
        }
    }
    return "NULL"
}

proc ::BoomFlowMCP::getRootSchematicName {dObj st} {
    set sch [::BoomFlowMCP::getRootSchematic $dObj $st]
    if {[::BoomFlowMCP::isNull $sch]} { return "" }
    return [::BoomFlowMCP::getCString $sch GetName]
}

proc ::BoomFlowMCP::evictLibCache {olbPath} {
    set norm [::BoomFlowMCP::normalizePath $olbPath]
    if {$norm eq "" || ![info exists ::DboSession_s_pDboSession]} { return 0 }
    set sess $::DboSession_s_pDboSession
    if {[::BoomFlowMCP::isNull $sess]} { return 0 }
    set removed 0
    catch {
        DboSession -this $sess
        set st [DboState]
        set cs [DboTclHelper_sMakeCString $norm]
        set existingLib [$sess GetLib $cs $st]
        if {![::BoomFlowMCP::isNull $existingLib]} {
            $sess RemoveLib $existingLib
            set removed 1
        }
    }
    return $removed
}

proc ::BoomFlowMCP::refreshPage {pageObj} {
    if {![::BoomFlowMCP::isNull $pageObj]} {
        catch {$pageObj MarkModified [DboState]}
        catch {$pageObj MarkModified}
        catch {DboTclHelper_sEvalPage $pageObj}
    }
    if {[llength [info commands ZoomRedraw]] > 0} {
        catch {ZoomRedraw}
    } elseif {[llength [info commands Menu]] > 0} {
        catch {Menu "View::Zoom::Redraw"}
    }
    return 1
}

proc ::BoomFlowMCP::getOpenDesignList {} {
    set result {}
    if {![info exists ::DboSession_s_pDboSession]} { return $result }
    set st [DboState]
    set sess $::DboSession_s_pDboSession
    DboSession -this $sess
    if {[catch {set iter [$sess NewDesignsIter $st]}]} { return $result }
    while {1} {
        set d [$iter NextDesign $st]
        if {[::BoomFlowMCP::isNull $d]} { break }
        set name [::BoomFlowMCP::getCString $d GetName]
        set mod 0
        catch {set mod [$d IsModified]}
        lappend result [list $name $mod $d]
    }
    catch {delete_DboSessionDesignsIter $iter}
    return $result
}

proc ::BoomFlowMCP::findDesign {designQuery} {
    set designs [::BoomFlowMCP::getOpenDesignList]
    if {[llength $designs] == 0} {
        error "No open design found in OrCAD Capture"
    }
    if {$designQuery eq ""} {
        if {[llength $designs] == 1} {
            return [lindex $designs 0]
        }
        set activeName ""
        catch {
            set sess $::DboSession_s_pDboSession
            DboSession -this $sess
            set ad [$sess GetActiveDesign]
            if {![::BoomFlowMCP::isNull $ad]} {
                set activeName [::BoomFlowMCP::getCString $ad GetName]
            }
        }
        if {$activeName ne ""} {
            foreach item $designs {
                if {[string equal -nocase [lindex $item 0] $activeName]} {
                    return $item
                }
            }
        }
        return [lindex $designs 0]
    }
    set normQ [string map {"\\" "/"} [string tolower $designQuery]]
    foreach item $designs {
        set dName [lindex $item 0]
        set normD [string map {"\\" "/"} [string tolower $dName]]
        if {$normD eq $normQ || [file tail $normD] eq $normQ || [string match "*$normQ*" $normD]} {
            return $item
        }
    }
    error "Open design not found matching: $designQuery"
}

proc ::BoomFlowMCP::writeRegistry {} {
    variable registryFile
    variable instanceId
    variable port
    variable sessionToken
    variable authMode
    variable version
    variable protocolVersion

    set dir [::BoomFlowMCP::getInstancesDir]
    set myPid [pid]
    set registryFile [file join $dir "capture-$myPid.json"]
    set designsJson {}
    foreach item [::BoomFlowMCP::getOpenDesignList] {
        lappend designsJson [::BoomFlowMCP::jsonStr [lindex $item 0]]
    }
    set nowSec [clock seconds]
    set json [format "{\"app\":\"capture\",\"pid\":%d,\"port\":%d,\"host\":\"127.0.0.1\",\"instanceId\":%s,\"token\":%s,\"auth\":%s,\"bridgeVersion\":%s,\"protocolVersion\":%s,\"cadenceVersion\":%s,\"designs\":\[%s\],\"updatedAt\":%d}\n" \
        $myPid $port \
        [::BoomFlowMCP::jsonStr $instanceId] \
        [::BoomFlowMCP::jsonStr $sessionToken] \
        [::BoomFlowMCP::jsonStr $authMode] \
        [::BoomFlowMCP::jsonStr $version] \
        [::BoomFlowMCP::jsonStr $protocolVersion] \
        [::BoomFlowMCP::jsonStr [::BoomFlowMCP::getCaptureVersion]] \
        [join $designsJson ","] \
        $nowSec]

    set tmpFile "${registryFile}.tmp"
    if {![catch {
        set fh [open $tmpFile w]
        fconfigure $fh -encoding utf-8 -translation lf
        puts -nonewline $fh $json
        close $fh
        file rename -force $tmpFile $registryFile
    } err]} {
        return 1
    }
    ::BoomFlowMCP::log "warning: failed to write registry $registryFile: $err"
    return 0
}

proc ::BoomFlowMCP::jsonGetString {json key {default ""}} {
    set pat "\"$key\"\[ \\t\\r\\n\]*:\[ \\t\\r\\n\]*\"((?:\[^\"\\\\\]|\\\\.)*)\""
    if {[regexp $pat $json _ raw]} {
        set unesc [string map [list "\\\"" "\"" "\\\\" "\\" "\\n" "\n" "\\r" "\r" "\\t" "\t" "\\/" "/"] $raw]
        return $unesc
    }
    return $default
}

proc ::BoomFlowMCP::jsonGetInt {json key {default 0}} {
    set pat "\"$key\"\[ \\t\\r\\n\]*:\[ \\t\\r\\n\]*(-?\[0-9\]+)"
    if {[regexp $pat $json _ val]} {
        return $val
    }
    return $default
}

proc ::BoomFlowMCP::jsonGetBool {json key {default 0}} {
    set pat "\"$key\"\[ \\t\\r\\n\]*:\[ \\t\\r\\n\]*(true|false|1|0)"
    if {[regexp $pat $json _ val]} {
        if {$val eq "true" || $val eq "1"} { return 1 }
        return 0
    }
    return $default
}

proc ::BoomFlowMCP::buildOk {id resultJson} {
    return "{\"id\":[::BoomFlowMCP::jsonStr $id],\"status\":\"OK\",\"result\":$resultJson}"
}

proc ::BoomFlowMCP::buildErr {id code message {detail ""}} {
    if {$detail ne ""} {
        return "{\"id\":[::BoomFlowMCP::jsonStr $id],\"status\":\"ERROR\",\"error\":[::BoomFlowMCP::jsonStr $code],\"message\":[::BoomFlowMCP::jsonStr $message],\"detail_b64\":[::BoomFlowMCP::jsonStr [::BoomFlowMCP::b64EncodeUtf8 $detail]]}"
    }
    return "{\"id\":[::BoomFlowMCP::jsonStr $id],\"status\":\"ERROR\",\"error\":[::BoomFlowMCP::jsonStr $code],\"message\":[::BoomFlowMCP::jsonStr $message]}"
}

proc ::BoomFlowMCP::isKnownReadOnlyProp {propName} {
    set low [string tolower [string trim $propName]]
    return [expr {[lsearch -exact [list \
        "source library" "source package" "source part" "primitive" \
        "graphic" "occurrence" "split part" "implementation path" "id"] $low] >= 0}]
}

# Official 4-arg DboEffectivePropsIter (migrated from BoomFlow property_manager.tcl)
proc ::BoomFlowMCP::getPartEffectiveProps {partObj st} {
    set props [dict create]
    set roList {}
    if {[::BoomFlowMCP::isNull $partObj]} {
        return [list $props $roList]
    }
    set usedEff 0
    if {[llength [info commands DboTclHelper_sMakeDboValueType]] > 0 && [llength [info commands DboTclHelper_sMakeInt]] > 0} {
        set iterObj ""
        if {[catch {set iterObj [$partObj NewEffectivePropsIter $st]}] != 0 || [::BoomFlowMCP::isNull $iterObj]} {
            catch {set iterObj [$partObj NewEffectivePropsIter]}
        }
        if {![::BoomFlowMCP::isNull $iterObj]} {
            lassign [::BoomFlowMCP::makeUntrackedCString ""] nameCs nameOwned
            lassign [::BoomFlowMCP::makeUntrackedCString ""] valCs valOwned
            lassign [::BoomFlowMCP::makeUntrackedDboValueType] pType pTypeOwned
            lassign [::BoomFlowMCP::makeUntrackedInt 0] edPtr edOwned
            if {$pType ne "" && $edPtr ne ""} {
                set guard 0
                while {$guard < 300} {
                    incr guard
                    if {[catch {set retSt [$iterObj NextEffectiveProp $nameCs $valCs $pType $edPtr]}] != 0 || [::BoomFlowMCP::isNull $retSt]} {
                        break
                    }
                    set isOk 0
                    catch {if {[$retSt OK] == 1} { set isOk 1 }}
                    catch {$retSt -delete}
                    if {!$isOk} { break }
                    set usedEff 1
                    set pName [string trim [DboTclHelper_sGetConstCharPtr $nameCs]]
                    set pVal [DboTclHelper_sGetConstCharPtr $valCs]
                    if {$pName eq ""} { continue }
                    dict set props $pName $pVal
                    set isEd 1
                    if {[llength [info commands DboTclHelper_sGetInt]] > 0} {
                        if {[catch {set ev [DboTclHelper_sGetInt $edPtr]}] == 0 && [string is integer -strict $ev]} {
                            set isEd [expr {$ev != 0}]
                        }
                    } elseif {[::BoomFlowMCP::isKnownReadOnlyProp $pName]} {
                        set isEd 0
                    }
                    if {!$isEd && [lsearch -exact $roList $pName] < 0} {
                        lappend roList $pName
                    }
                }
            }
            catch {delete_DboEffectivePropsIter $iterObj}
            catch {$iterObj -delete}
            ::BoomFlowMCP::deleteUntrackedCString $nameCs $nameOwned
            ::BoomFlowMCP::deleteUntrackedCString $valCs $valOwned
            ::BoomFlowMCP::deleteUntrackedInt $edPtr $edOwned
            ::BoomFlowMCP::deleteUntrackedDboValueType $pType $pTypeOwned
        }
    }
    if {!$usedEff} {
        foreach {cMethod nMethod dCmd} {NewUserPropsIter NextUserProp delete_DboUserPropsIter NewDisplayPropsIter NextDisplayProp delete_DboDisplayPropsIter} {
            if {[catch {set it [$partObj $cMethod $st]}] == 0 && ![::BoomFlowMCP::isNull $it]} {
                set guard 0
                while {$guard < 250} {
                    incr guard
                    if {[catch {set po [$it $nMethod $st]}] != 0 || [::BoomFlowMCP::isNull $po]} { break }
                    set pn [::BoomFlowMCP::getCString $po GetName]
                    if {$pn eq ""} { continue }
                    set pv [::BoomFlowMCP::getCString $po GetStringValue]
                    if {$pv eq ""} { set pv [::BoomFlowMCP::getCString $po GetEffectiveStringValue] }
                    if {![dict exists $props $pn]} { dict set props $pn $pv }
                    if {[::BoomFlowMCP::isKnownReadOnlyProp $pn] && [lsearch -exact $roList $pn] < 0} {
                        lappend roList $pn
                    }
                }
                catch {$dCmd $it}
            }
        }
    }
    return [list $props $roList]
}

proc ::BoomFlowMCP::setPartPropSafe {partObj propName propVal st} {
    set nameCs [DboTclHelper_sMakeCString $propName]
    set valCs [DboTclHelper_sMakeCString $propVal]
    set ok 0
    if {[catch {set rs [$partObj SetEffectivePropStringValue $nameCs $valCs]}] == 0} {
        set ok 1
        catch {if {![$rs OK]} { set ok 0 }}
    }
    if {!$ok} {
        if {[catch {set rs [$partObj SetUserPropStringValue $nameCs $valCs]}] == 0} {
            set ok 1
            catch {if {![$rs OK]} { set ok 0 }}
        }
    }
    if {$ok} {
        catch {$partObj MarkModified $st}
        catch {$partObj MarkModified}
    }
    return $ok
}

proc ::BoomFlowMCP::deletePartPropSafe {partObj propName st} {
    set nameCs [DboTclHelper_sMakeCString $propName]
    set ok 0
    foreach method {DeleteUserProp DeleteEffectiveProp} {
        if {[catch {set rs [$partObj $method $nameCs]}] == 0} {
            set ok 1
            catch {if {![$rs OK]} { set ok 0 }}
            if {$ok} { break }
        }
    }
    if {$ok} {
        catch {$partObj MarkModified $st}
        catch {$partObj MarkModified}
    }
    return $ok
}

proc ::BoomFlowMCP::setObjColorSafe {obj color} {
    if {[::BoomFlowMCP::isNull $obj]} { return 0 }
    if {[catch {$obj SetColor $color}] == 0} {
        catch {$obj MarkModified}
        return 1
    }
    return 0
}

proc ::BoomFlowMCP::getPartDisplayProp {partObj targetName st} {
    if {[::BoomFlowMCP::isNull $partObj]} { return "NULL" }
    if {[catch {set it [$partObj NewDisplayPropsIter $st]}] != 0 || [::BoomFlowMCP::isNull $it]} {
        return "NULL"
    }
    set found "NULL"
    while {1} {
        if {[catch {set dp [$it NextDisplayProp $st]}] != 0 || [::BoomFlowMCP::isNull $dp]} { break }
        set dn [::BoomFlowMCP::getCString $dp GetName]
        if {[string equal -nocase $dn $targetName]} {
            set found $dp
            break
        }
    }
    catch {delete_DboPartInstDisplayPropsIter $it}
    catch {delete_DboDisplayPropsIter $it}
    return $found
}

proc ::BoomFlowMCP::handlePing {id} {
    variable version
    variable protocolVersion
    variable port
    variable instanceId
    ::BoomFlowMCP::writeRegistry
    set designItems {}
    foreach item [::BoomFlowMCP::getOpenDesignList] {
        lappend designItems [::BoomFlowMCP::jsonStr [lindex $item 0]]
    }
    set res [format "{\"pong\":true,\"app\":\"capture\",\"bridgeVersion\":%s,\"protocolVersion\":%s,\"cadenceVersion\":%s,\"tclVersion\":%s,\"pid\":%d,\"port\":%d,\"instanceId\":%s,\"designs\":\[%s\]}" \
        [::BoomFlowMCP::jsonStr $version] \
        [::BoomFlowMCP::jsonStr $protocolVersion] \
        [::BoomFlowMCP::jsonStr [::BoomFlowMCP::getCaptureVersion]] \
        [::BoomFlowMCP::jsonStr [info tclversion]] \
        [pid] $port [::BoomFlowMCP::jsonStr $instanceId] \
        [join $designItems ","]]
    return [::BoomFlowMCP::buildOk $id $res]
}

proc ::BoomFlowMCP::resolveSchematics {dObj schQ st {rootOnly 0}} {
    set rootName [::BoomFlowMCP::getRootSchematicName $dObj $st]
    set schList {}
    set sIter [$dObj NewViewsIter $st $::IterDefs_SCHEMATICS]
    while {1} {
        set v [$sIter NextView $st]
        if {[::BoomFlowMCP::isNull $v]} { break }
        set sch [DboViewToDboSchematic $v]
        set sName [::BoomFlowMCP::getCString $sch GetName]
        set isRoot [expr {$rootName ne "" && [string equal -nocase $sName $rootName]}]
        if {$schQ ne ""} {
            if {[string equal -nocase $sName $schQ]} {
                lappend schList [list $sName $sch $isRoot]
            }
        } elseif {$rootOnly && $rootName ne ""} {
            if {$isRoot} {
                lappend schList [list $sName $sch 1]
            }
        } else {
            lappend schList [list $sName $sch $isRoot]
        }
    }
    catch {delete_DboLibViewsIter $sIter}
    if {[llength $schList] == 0 && $rootOnly && $schQ eq ""} {
        return [::BoomFlowMCP::resolveSchematics $dObj "" $st 0]
    }
    return $schList
}

proc ::BoomFlowMCP::handleInspect {id line} {
    set scope [::BoomFlowMCP::jsonGetString $line "scope" "designs"]
    set designQ [::BoomFlowMCP::b64DecodeUtf8 [::BoomFlowMCP::jsonGetString $line "design_b64" ""]]
    set schQ [::BoomFlowMCP::b64DecodeUtf8 [::BoomFlowMCP::jsonGetString $line "schematic_b64" ""]]
    set pageQ [::BoomFlowMCP::b64DecodeUtf8 [::BoomFlowMCP::jsonGetString $line "page_b64" ""]]
    set refFilter [::BoomFlowMCP::b64DecodeUtf8 [::BoomFlowMCP::jsonGetString $line "ref_filter_b64" ""]]
    set includePins [::BoomFlowMCP::jsonGetBool $line "include_pins" 0]
    set excludeNc [::BoomFlowMCP::jsonGetBool $line "exclude_nc" 0]
    set limit [::BoomFlowMCP::jsonGetInt $line "limit" 300]
    if {$limit <= 0} { set limit 300 }

    set st [DboState]
    set sess $::DboSession_s_pDboSession
    DboSession -this $sess

    if {$scope eq "designs"} {
        set items {}
        foreach dItem [::BoomFlowMCP::getOpenDesignList] {
            lassign $dItem dName dMod dObj
            set rootName [::BoomFlowMCP::getRootSchematicName $dObj $st]
            set schNames {}
            if {![catch {set sIter [$dObj NewViewsIter $st $::IterDefs_SCHEMATICS]}]} {
                while {1} {
                    set v [$sIter NextView $st]
                    if {[::BoomFlowMCP::isNull $v]} { break }
                    set sch [DboViewToDboSchematic $v]
                    lappend schNames [::BoomFlowMCP::jsonStr [::BoomFlowMCP::getCString $sch GetName]]
                }
                catch {delete_DboLibViewsIter $sIter}
            }
            lappend items [format "{\"name\":%s,\"isModified\":%s,\"rootSchematic\":%s,\"schematics\":\[%s\]}" \
                [::BoomFlowMCP::jsonStr $dName] \
                [expr {$dMod ? "true" : "false"}] \
                [::BoomFlowMCP::jsonStr $rootName] \
                [join $schNames ","]]
        }
        return [::BoomFlowMCP::buildOk $id [format "{\"scope\":\"designs\",\"designs\":\[%s\]}" [join $items ","]]]
    }

    if {$scope eq "selection"} {
        set selItems {}
        set sel {}
        catch {set sel [GetSelectedObjects]}
        foreach obj $sel {
            set oId [::BoomFlowMCP::getObjId $obj $st]
            set oType "" ; catch {set oType [$obj GetObjectType]}
            set oName [::BoomFlowMCP::getCString $obj GetName]
            set oRef [::BoomFlowMCP::getCString $obj GetReferenceDesignator]
            set oVal [::BoomFlowMCP::getCString $obj GetPartValue]
            lappend selItems [format "{\"handle\":%s,\"objectId\":%s,\"type\":%s,\"name\":%s,\"ref\":%s,\"value\":%s}" \
                [::BoomFlowMCP::jsonStr $obj] \
                [::BoomFlowMCP::jsonStr $oId] \
                [::BoomFlowMCP::jsonStr $oType] \
                [::BoomFlowMCP::jsonStr $oName] \
                [::BoomFlowMCP::jsonStr $oRef] \
                [::BoomFlowMCP::jsonStr $oVal]]
        }
        return [::BoomFlowMCP::buildOk $id [format "{\"scope\":\"selection\",\"count\":%d,\"objects\":\[%s\]}" [llength $selItems] [join $selItems ","]]]
    }

    lassign [::BoomFlowMCP::findDesign $designQ] dName dMod dObj
    set rootOnly [expr {$scope eq "offpage_audit" || $scope eq "bom"}]
    set schList [::BoomFlowMCP::resolveSchematics $dObj $schQ $st $rootOnly]
    if {[llength $schList] == 0} {
        error "Schematic not found: $schQ"
    }

    if {$scope eq "pages"} {
        set pageItems {}
        foreach sItem $schList {
            lassign $sItem sName sch isRoot
            set pIter [$sch NewPagesIter $st]
            while {1} {
                set pg [$pIter NextPage $st]
                if {[::BoomFlowMCP::isNull $pg]} { break }
                set pName [::BoomFlowMCP::getCString $pg GetName]
                set pMod 0 ; catch {set pMod [$pg IsModified $st]}
                set pW 0 ; catch {set pW [$pg GetPageWidth]}
                set pH 0 ; catch {set pH [$pg GetPageHeight]}
                set pMetric 0 ; catch {set pMetric [$pg GetIsMetric]}
                set pParts 0 ; catch {set pParts [$pg GetPartInstCount $st]}
                set pWires 0 ; catch {set pWires [$pg GetWireCount $st]}
                lappend pageItems [format "{\"schematic\":%s,\"isRoot\":%s,\"page\":%s,\"isModified\":%s,\"width\":%d,\"height\":%d,\"isMetric\":%d,\"partCount\":%d,\"wireCount\":%d}" \
                    [::BoomFlowMCP::jsonStr $sName] [expr {$isRoot ? "true" : "false"}] [::BoomFlowMCP::jsonStr $pName] \
                    [expr {$pMod ? "true" : "false"}] $pW $pH $pMetric $pParts $pWires]
            }
            catch {delete_DboSchematicPagesIter $pIter}
        }
        return [::BoomFlowMCP::buildOk $id [format "{\"scope\":\"pages\",\"design\":%s,\"rootSchematic\":%s,\"count\":%d,\"pages\":\[%s\]}" \
            [::BoomFlowMCP::jsonStr $dName] [::BoomFlowMCP::jsonStr [::BoomFlowMCP::getRootSchematicName $dObj $st]] \
            [llength $pageItems] [join $pageItems ","]]]
    }

    if {$scope eq "properties"} {
        set rows {}
        set totalScanned 0
        foreach sItem $schList {
            lassign $sItem sName sch isRoot
            if {$schQ eq "" && !$isRoot && [::BoomFlowMCP::getRootSchematicName $dObj $st] ne ""} { continue }
            set pIter [$sch NewPagesIter $st]
            while {1} {
                set pg [$pIter NextPage $st]
                if {[::BoomFlowMCP::isNull $pg]} { break }
                set pName [::BoomFlowMCP::getCString $pg GetName]
                if {$pageQ ne "" && ![string equal -nocase $pName $pageQ] && ![string match -nocase "*$pageQ*" $pName]} {
                    continue
                }
                set piIter [$pg NewPartInstsIter $st]
                while {1} {
                    set pi [$piIter NextPartInst $st]
                    if {[::BoomFlowMCP::isNull $pi]} { break }
                    set ref [::BoomFlowMCP::getCString $pi GetReferenceDesignator]
                    if {$refFilter ne "" && ![string match -nocase $refFilter $ref]} { continue }
                    incr totalScanned
                    if {[llength $rows] >= $limit} { continue }
                    set oid [::BoomFlowMCP::getObjId $pi $st]
                    set val [::BoomFlowMCP::getCString $pi GetPartValue]
                    lassign [::BoomFlowMCP::getPartEffectiveProps $pi $st] pDict roList
                    set propPairs {}
                    dict for {pk pv} $pDict {
                        lappend propPairs [format "%s:%s" [::BoomFlowMCP::jsonStr $pk] [::BoomFlowMCP::jsonStr $pv]]
                    }
                    set roJson {}
                    foreach rk $roList { lappend roJson [::BoomFlowMCP::jsonStr $rk] }
                    lappend rows [format "{\"objectId\":%s,\"ref\":%s,\"value\":%s,\"schematic\":%s,\"page\":%s,\"props\":{%s},\"readOnlyProps\":\[%s\]}" \
                        [::BoomFlowMCP::jsonStr $oid] [::BoomFlowMCP::jsonStr $ref] [::BoomFlowMCP::jsonStr $val] \
                        [::BoomFlowMCP::jsonStr $sName] [::BoomFlowMCP::jsonStr $pName] \
                        [join $propPairs ","] [join $roJson ","]]
                }
                catch {delete_DboPagePartInstsIter $piIter}
            }
            catch {delete_DboSchematicPagesIter $pIter}
        }
        return [::BoomFlowMCP::buildOk $id [format "{\"scope\":\"properties\",\"design\":%s,\"total\":%d,\"shown\":%d,\"parts\":\[%s\]}" \
            [::BoomFlowMCP::jsonStr $dName] $totalScanned [llength $rows] [join $rows ","]]]
    }

    if {$scope eq "bom"} {
        set rows {}
        set totalScanned 0
        set ncSkipped 0
        foreach sItem $schList {
            lassign $sItem sName sch isRoot
            set pIter [$sch NewPagesIter $st]
            while {1} {
                set pg [$pIter NextPage $st]
                if {[::BoomFlowMCP::isNull $pg]} { break }
                set pName [::BoomFlowMCP::getCString $pg GetName]
                if {$pageQ ne "" && ![string equal -nocase $pName $pageQ] && ![string match -nocase "*$pageQ*" $pName]} {
                    continue
                }
                set piIter [$pg NewPartInstsIter $st]
                while {1} {
                    set pi [$piIter NextPartInst $st]
                    if {[::BoomFlowMCP::isNull $pi]} { break }
                    set ref [::BoomFlowMCP::getCString $pi GetReferenceDesignator]
                    if {$refFilter ne "" && ![string match -nocase $refFilter $ref]} { continue }
                    set val [::BoomFlowMCP::getCString $pi GetPartValue]
                    set isNc 0
                    if {[string match -nocase "NC/*" $val] || [string match "***/*" $val] || [string match "***" $val]} {
                        set isNc 1
                    }
                    if {$excludeNc && $isNc} {
                        incr ncSkipped
                        continue
                    }
                    incr totalScanned
                    if {[llength $rows] >= $limit} { continue }
                    set oid [::BoomFlowMCP::getObjId $pi $st]
                    set fp "" ; set srcPkg ""
                    set cs [DboTclHelper_sMakeCString]
                    if {![catch {set epSt [$pi GetEffectivePropStringValue [DboTclHelper_sMakeCString "PCB Footprint"] $cs]}] && [$epSt OK]} {
                        set fp [DboTclHelper_sGetConstCharPtr $cs]
                    }
                    set cs2 [DboTclHelper_sMakeCString]
                    if {![catch {set epSt2 [$pi GetEffectivePropStringValue [DboTclHelper_sMakeCString "Source Package"] $cs2]}] && [$epSt2 OK]} {
                        set srcPkg [DboTclHelper_sGetConstCharPtr $cs2]
                    }
                    lappend rows [format "{\"objectId\":%s,\"ref\":%s,\"value\":%s,\"pcbFootprint\":%s,\"sourcePackage\":%s,\"schematic\":%s,\"page\":%s,\"isNc\":%s}" \
                        [::BoomFlowMCP::jsonStr $oid] [::BoomFlowMCP::jsonStr $ref] [::BoomFlowMCP::jsonStr $val] \
                        [::BoomFlowMCP::jsonStr $fp] [::BoomFlowMCP::jsonStr $srcPkg] \
                        [::BoomFlowMCP::jsonStr $sName] [::BoomFlowMCP::jsonStr $pName] [expr {$isNc ? "true" : "false"}]]
                }
                catch {delete_DboPagePartInstsIter $piIter}
            }
            catch {delete_DboSchematicPagesIter $pIter}
        }
        return [::BoomFlowMCP::buildOk $id [format "{\"scope\":\"bom\",\"design\":%s,\"rootSchematic\":%s,\"total\":%d,\"shown\":%d,\"ncExcluded\":%d,\"items\":\[%s\]}" \
            [::BoomFlowMCP::jsonStr $dName] [::BoomFlowMCP::jsonStr [::BoomFlowMCP::getRootSchematicName $dObj $st]] \
            $totalScanned [llength $rows] $ncSkipped [join $rows ","]]]
    }

    if {$scope eq "offpage_audit"} {
        # Make Root scoped engineering audit (migrated from BoomFlow offpage_audit.tcl)
        array unset globalNets
        array set globalNets {}
        array unset netPages
        array set netPages {}
        set pageRecords {}
        set totalOffpages 0

        foreach sItem $schList {
            lassign $sItem sName sch isRoot
            set pIter [$sch NewPagesIter $st]
            while {1} {
                set pg [$pIter NextPage $st]
                if {[::BoomFlowMCP::isNull $pg]} { break }
                set pName [::BoomFlowMCP::getCString $pg GetName]
                set fullPName "${sName}/${pName}"

                # Globals (Power / Ground symbols) excluded from missing off-page warnings
                if {![catch {set gIter [$pg NewGlobalsIter $st]}]} {
                    while {1} {
                        set gObj [$gIter NextGlobal $st]
                        if {[::BoomFlowMCP::isNull $gObj]} { break }
                        set gName [::BoomFlowMCP::getCString $gObj GetName]
                        if {$gName ne ""} { set globalNets([string toupper $gName]) 1 }
                    }
                    catch {delete_DboPageGlobalsIter $gIter}
                }

                # Off-pages on this page
                set pageOffNames {}
                if {![catch {set opIter [$pg NewOffPageConnectorsIter $st]}]} {
                    while {1} {
                        set op [$opIter NextOffPageConnector $st]
                        if {[::BoomFlowMCP::isNull $op]} { break }
                        set opName [::BoomFlowMCP::getCString $op GetName]
                        if {$opName eq ""} { continue }
                        incr totalOffpages
                        set uk [string toupper $opName]
                        if {[lsearch -exact $pageOffNames $uk] < 0} { lappend pageOffNames $uk }
                        if {![info exists netPages($uk)]} { set netPages($uk) {} }
                        if {[lsearch -exact $netPages($uk) $fullPName] < 0} { lappend netPages($uk) $fullPName }
                    }
                    catch {delete_DboPageOffPageConnectorsIter $opIter}
                }

                # Wire aliases on this page
                set pageWireNets {}
                if {![catch {set wIter [$pg NewWiresIter $st]}]} {
                    while {1} {
                        set w [$wIter NextWire $st]
                        if {[::BoomFlowMCP::isNull $w]} { break }
                        if {![catch {set aIter [$w NewAliasesIter $st]}]} {
                            while {1} {
                                set al [$aIter NextAlias $st]
                                if {[::BoomFlowMCP::isNull $al]} { break }
                                set aName [::BoomFlowMCP::getCString $al GetName]
                                if {$aName eq ""} { continue }
                                set uk [string toupper $aName]
                                if {[lsearch -exact $pageWireNets $uk] < 0} { lappend pageWireNets $uk }
                                if {![info exists netPages($uk)]} { set netPages($uk) {} }
                                if {[lsearch -exact $netPages($uk) $fullPName] < 0} { lappend netPages($uk) $fullPName }
                            }
                            catch {delete_DboWireAliasesIter $aIter}
                        }
                    }
                    catch {delete_DboPageWiresIter $wIter}
                }

                lappend pageRecords [list $sName $pName $fullPName $pageOffNames $pageWireNets]
            }
            catch {delete_DboSchematicPagesIter $pIter}
        }

        array unset connectedSet
        array set connectedSet {}
        set orphanItems {}
        set missingItems {}
        set scannedPages 0

        foreach rec $pageRecords {
            lassign $rec sName pName fullPName pageOffNames pageWireNets
            if {$pageQ ne "" && ![string equal -nocase $pName $pageQ] && ![string match -nocase "*$pageQ*" $pName]} {
                continue
            }
            incr scannedPages
            foreach uk $pageOffNames {
                set others {}
                foreach pn $netPages($uk) {
                    if {$pn ne $fullPName} { lappend others $pn }
                }
                if {[llength $others] > 0} {
                    set connectedSet($uk) 1
                } else {
                    lappend orphanItems [format "{\"net\":%s,\"schematic\":%s,\"page\":%s}" \
                        [::BoomFlowMCP::jsonStr $uk] [::BoomFlowMCP::jsonStr $sName] [::BoomFlowMCP::jsonStr $pName]]
                }
            }
            foreach uk $pageWireNets {
                if {[lsearch -exact $pageOffNames $uk] >= 0} { continue }
                if {[info exists globalNets($uk)]} { continue }
                set others {}
                foreach pn $netPages($uk) {
                    if {$pn ne $fullPName} { lappend others [::BoomFlowMCP::jsonStr $pn] }
                }
                if {[llength $others] > 0} {
                    lappend missingItems [format "{\"net\":%s,\"schematic\":%s,\"page\":%s,\"otherPages\":\[%s\]}" \
                        [::BoomFlowMCP::jsonStr $uk] [::BoomFlowMCP::jsonStr $sName] [::BoomFlowMCP::jsonStr $pName] \
                        [join $others ","]]
                }
            }
        }

        return [::BoomFlowMCP::buildOk $id [format "{\"scope\":\"offpage_audit\",\"design\":%s,\"rootSchematic\":%s,\"scannedPages\":%d,\"totalOffpages\":%d,\"connectedCount\":%d,\"missingCount\":%d,\"orphanCount\":%d,\"missingItems\":\[%s\],\"orphanItems\":\[%s\]}" \
            [::BoomFlowMCP::jsonStr $dName] [::BoomFlowMCP::jsonStr [::BoomFlowMCP::getRootSchematicName $dObj $st]] \
            $scannedPages $totalOffpages [array size connectedSet] [llength $missingItems] [llength $orphanItems] \
            [join $missingItems ","] [join $orphanItems ","]]]
    }

    if {$scope eq "page_summary" || $scope eq "parts"} {
        if {$pageQ eq ""} {
            error "Parameter 'page' is required for scope '$scope'"
        }
        set targetSch "" ; set targetSchName "" ; set targetPage "NULL" ; set targetPageName ""
        foreach sItem $schList {
            lassign $sItem sName sch isRoot
            set pIter [$sch NewPagesIter $st]
            while {1} {
                set pg [$pIter NextPage $st]
                if {[::BoomFlowMCP::isNull $pg]} { break }
                set pName [::BoomFlowMCP::getCString $pg GetName]
                if {[string equal -nocase $pName $pageQ] || [string match -nocase "*$pageQ*" $pName]} {
                    set targetSch $sch
                    set targetSchName $sName
                    set targetPage $pg
                    set targetPageName $pName
                    break
                }
            }
            catch {delete_DboSchematicPagesIter $pIter}
            if {![::BoomFlowMCP::isNull $targetPage]} { break }
        }
        if {[::BoomFlowMCP::isNull $targetPage]} {
            error "Page not found: $pageQ"
        }

        # Build authoritative schematic-level pin->net lookup when include_pins is requested.
        array unset pinNetById
        array unset pinNetByRefPin
        if {$includePins} {
            if {![catch {set nIter [$targetSch NewNetsIter $st]}]} {
                while {1} {
                    set sNet [$nIter NextNet $st]
                    if {[::BoomFlowMCP::isNull $sNet]} { break }
                    set sNetName [::BoomFlowMCP::getCString $sNet GetName]
                    if {$sNetName eq ""} { continue }
                    if {![catch {set npIter [$sNet NewPortInstsIter $st]}]} {
                        while {1} {
                            set nPort [$npIter NextPortInst $st]
                            if {[::BoomFlowMCP::isNull $nPort]} { break }
                            set nPortId [::BoomFlowMCP::getObjId $nPort $st]
                            if {$nPortId ne ""} {
                                set pinNetById($nPortId) $sNetName
                            }
                            set nOwner ""
                            catch {set nOwner [$nPort GetOwner]}
                            if {![::BoomFlowMCP::isNull $nOwner]} {
                                set oRef [::BoomFlowMCP::getCString $nOwner GetReferenceDesignator]
                                set oPin [::BoomFlowMCP::getCString $nPort GetPinNumber]
                                if {$oRef ne "" && $oPin ne ""} {
                                    set pinNetByRefPin(${oRef}|${oPin}) $sNetName
                                }
                            }
                        }
                        catch {delete_DboSchematicNetPortInstsIter $npIter}
                    }
                }
                catch {delete_DboSchematicNetsIter $nIter}
            }
        }

        set partItems {}
        set piIter [$targetPage NewPartInstsIter $st]
        while {1} {
            set pi [$piIter NextPartInst $st]
            if {[::BoomFlowMCP::isNull $pi]} { break }
            set ref [::BoomFlowMCP::getCString $pi GetReferenceDesignator]
            if {$refFilter ne "" && ![string match -nocase $refFilter $ref]} { continue }
            set oid [::BoomFlowMCP::getObjId $pi $st]
            set val [::BoomFlowMCP::getCString $pi GetPartValue]
            set pCount 0 ; catch {set pCount [$pi GetPinCount $st]}
            set x 0 ; set y 0
            catch {
                set loc [$pi GetLocation $st]
                set x [DboTclHelper_sGetCPointX $loc]
                set y [DboTclHelper_sGetCPointY $loc]
            }
            set srcPkg "" ; set pcbFp ""
            set cs [DboTclHelper_sMakeCString]
            if {![catch {set epSt [$pi GetEffectivePropStringValue [DboTclHelper_sMakeCString "Source Package"] $cs]}] && [$epSt OK]} {
                set srcPkg [DboTclHelper_sGetConstCharPtr $cs]
            }
            set cs2 [DboTclHelper_sMakeCString]
            if {![catch {set epSt2 [$pi GetEffectivePropStringValue [DboTclHelper_sMakeCString "PCB Footprint"] $cs2]}] && [$epSt2 OK]} {
                set pcbFp [DboTclHelper_sGetConstCharPtr $cs2]
            }
            set pinsJson ""
            if {$includePins} {
                set pList {}
                if {![catch {set pinIter [$pi NewPinsIter $st]}]} {
                    while {1} {
                        set pObj [$pinIter NextPin $st]
                        if {[::BoomFlowMCP::isNull $pObj]} { break }
                        set pNum [::BoomFlowMCP::getCString $pObj GetPinNumber]
                        set pName [::BoomFlowMCP::getCString $pObj GetPinName]
                        set netName ""
                        catch {
                            set netObj [$pObj GetNet $st]
                            if {![::BoomFlowMCP::isNull $netObj]} {
                                set netName [::BoomFlowMCP::getCString $netObj GetName]
                            }
                        }
                        if {$netName eq ""} {
                            set pId [::BoomFlowMCP::getObjId $pObj $st]
                            if {$pId ne "" && [info exists pinNetById($pId)]} {
                                set netName $pinNetById($pId)
                            } elseif {[info exists pinNetByRefPin(${ref}|${pNum})]} {
                                set netName $pinNetByRefPin(${ref}|${pNum})
                            }
                        }
                        lappend pList [format "{\"number\":%s,\"name\":%s,\"net\":%s}" \
                            [::BoomFlowMCP::jsonStr $pNum] [::BoomFlowMCP::jsonStr $pName] [::BoomFlowMCP::jsonStr $netName]]
                    }
                    catch {delete_DboPartInstPinsIter $pinIter}
                }
                set pinsJson ",\"pins\":\[[join $pList ","]\]"
            }
            lappend partItems [format "{\"objectId\":%s,\"ref\":%s,\"value\":%s,\"sourcePackage\":%s,\"pcbFootprint\":%s,\"pinCount\":%d,\"x\":%d,\"y\":%d%s}" \
                [::BoomFlowMCP::jsonStr $oid] [::BoomFlowMCP::jsonStr $ref] [::BoomFlowMCP::jsonStr $val] \
                [::BoomFlowMCP::jsonStr $srcPkg] [::BoomFlowMCP::jsonStr $pcbFp] \
                $pCount $x $y $pinsJson]
        }
        catch {delete_DboPagePartInstsIter $piIter}

        set pW 0 ; catch {set pW [$targetPage GetPageWidth]}
        set pH 0 ; catch {set pH [$targetPage GetPageHeight]}
        set pMetric 0 ; catch {set pMetric [$targetPage GetIsMetric]}
        set pWires 0 ; catch {set pWires [$targetPage GetWireCount $st]}
        set pMod 0 ; catch {set pMod [$targetPage IsModified $st]}
        return [::BoomFlowMCP::buildOk $id [format "{\"scope\":%s,\"design\":%s,\"schematic\":%s,\"page\":%s,\"isModified\":%s,\"width\":%d,\"height\":%d,\"isMetric\":%d,\"wireCount\":%d,\"partCount\":%d,\"parts\":\[%s\]}" \
            [::BoomFlowMCP::jsonStr $scope] [::BoomFlowMCP::jsonStr $dName] \
            [::BoomFlowMCP::jsonStr $targetSchName] [::BoomFlowMCP::jsonStr $targetPageName] \
            [expr {$pMod ? "true" : "false"}] $pW $pH $pMetric $pWires [llength $partItems] [join $partItems ","]]]
    }

    error "Unknown inspect scope: $scope"
}

proc ::BoomFlowMCP::zoomToSelection {{zoomOutSteps 1}} {
    set zoomed 0
    if {[llength [info commands Menu]] > 0} {
        if {[catch {Menu "View::Zoom::Selection"}] == 0} { set zoomed 1 }
    }
    if {!$zoomed && [llength [info commands ZoomSelection]] > 0} {
        if {[catch {ZoomSelection}] == 0} { set zoomed 1 }
    }
    if {$zoomed && $zoomOutSteps > 0} {
        for {set i 0} {$i < $zoomOutSteps} {incr i} {
            if {[catch {Menu "View::Zoom::Out"}] != 0} {
                catch {ZoomOut}
            }
        }
    }
    if {[llength [info commands ZoomRedraw]] > 0} {
        catch {ZoomRedraw}
    } elseif {[llength [info commands Menu]] > 0} {
        catch {Menu "View::Zoom::Redraw"}
    }
    return $zoomed
}

proc ::BoomFlowMCP::handleLocate {id line} {
    set mode [::BoomFlowMCP::jsonGetString $line "mode" "part"]
    set designQ [::BoomFlowMCP::b64DecodeUtf8 [::BoomFlowMCP::jsonGetString $line "design_b64" ""]]
    set schQ [::BoomFlowMCP::b64DecodeUtf8 [::BoomFlowMCP::jsonGetString $line "schematic_b64" ""]]
    set pageQ [::BoomFlowMCP::b64DecodeUtf8 [::BoomFlowMCP::jsonGetString $line "page_b64" ""]]
    set refQ [::BoomFlowMCP::b64DecodeUtf8 [::BoomFlowMCP::jsonGetString $line "ref_b64" ""]]
    set objIdQ [::BoomFlowMCP::b64DecodeUtf8 [::BoomFlowMCP::jsonGetString $line "object_id_b64" ""]]
    set netQ [::BoomFlowMCP::b64DecodeUtf8 [::BoomFlowMCP::jsonGetString $line "net_b64" ""]]
    set shouldZoom [::BoomFlowMCP::jsonGetBool $line "zoom" 1]
    set zoomOutSteps [::BoomFlowMCP::jsonGetInt $line "zoom_out_steps" 1]

    set st [DboState]
    set sess $::DboSession_s_pDboSession
    DboSession -this $sess

    # O(1) fast path when schematic, page, and objectId are all provided
    if {$mode eq "part" && $objIdQ ne "" && $schQ ne "" && $pageQ ne "" && [llength [info commands SelectObjectById]] > 0} {
        catch {OPage $schQ $pageQ}
        catch {UnSelectAll}
        if {[catch {SelectObjectById $objIdQ}] == 0} {
            set zoomed 0
            if {$shouldZoom} { set zoomed [::BoomFlowMCP::zoomToSelection $zoomOutSteps] }
            return [::BoomFlowMCP::buildOk $id [format "{\"located\":true,\"mode\":\"part\",\"objectId\":%s,\"ref\":%s,\"schematic\":%s,\"page\":%s,\"zoomed\":%s}" \
                [::BoomFlowMCP::jsonStr $objIdQ] [::BoomFlowMCP::jsonStr $refQ] \
                [::BoomFlowMCP::jsonStr $schQ] [::BoomFlowMCP::jsonStr $pageQ] [expr {$zoomed ? "true" : "false"}]]]
        }
    }

    lassign [::BoomFlowMCP::findDesign $designQ] dName dMod dObj
    set schList [::BoomFlowMCP::resolveSchematics $dObj $schQ $st 1]

    if {$mode eq "offpage_net"} {
        if {$netQ eq ""} { error "Parameter 'net' is required for mode 'offpage_net'" }
        set matchedIds {}
        set matchedSch "" ; set matchedPage ""
        foreach sItem $schList {
            lassign $sItem sName sch isRoot
            set pIter [$sch NewPagesIter $st]
            while {1} {
                set pg [$pIter NextPage $st]
                if {[::BoomFlowMCP::isNull $pg]} { break }
                set pName [::BoomFlowMCP::getCString $pg GetName]
                if {$pageQ ne "" && ![string equal -nocase $pName $pageQ] && ![string match -nocase "*$pageQ*" $pName]} {
                    continue
                }
                if {![catch {set opIter [$pg NewOffPageConnectorsIter $st]}]} {
                    while {1} {
                        set op [$opIter NextOffPageConnector $st]
                        if {[::BoomFlowMCP::isNull $op]} { break }
                        set opName [::BoomFlowMCP::getCString $op GetName]
                        if {[string equal -nocase $opName $netQ]} {
                            set oid [::BoomFlowMCP::getObjId $op $st]
                            if {$oid ne ""} {
                                lappend matchedIds $oid
                                if {$matchedPage eq ""} {
                                    set matchedSch $sName
                                    set matchedPage $pName
                                }
                            }
                        }
                    }
                    catch {delete_DboPageOffPageConnectorsIter $opIter}
                }
                if {[llength $matchedIds] > 0} { break }
            }
            catch {delete_DboSchematicPagesIter $pIter}
            if {[llength $matchedIds] > 0} { break }
        }
        if {[llength $matchedIds] == 0} {
            return [::BoomFlowMCP::buildOk $id [format "{\"located\":false,\"mode\":\"offpage_net\",\"net\":%s,\"selectedCount\":0}" [::BoomFlowMCP::jsonStr $netQ]]]
        }
        catch {OPage $matchedSch $matchedPage}
        catch {UnSelectAll}
        set selCnt 0
        foreach oid $matchedIds {
            if {[catch {SelectObjectById $oid}] == 0} { incr selCnt }
        }
        set zoomed 0
        if {$shouldZoom && $selCnt > 0} { set zoomed [::BoomFlowMCP::zoomToSelection $zoomOutSteps] }
        return [::BoomFlowMCP::buildOk $id [format "{\"located\":true,\"mode\":\"offpage_net\",\"net\":%s,\"schematic\":%s,\"page\":%s,\"selectedCount\":%d,\"zoomed\":%s}" \
            [::BoomFlowMCP::jsonStr $netQ] [::BoomFlowMCP::jsonStr $matchedSch] [::BoomFlowMCP::jsonStr $matchedPage] \
            $selCnt [expr {$zoomed ? "true" : "false"}]]]
    }

    if {$refQ eq "" && $objIdQ eq ""} {
        error "Either 'ref' or 'object_id' is required for mode 'part'"
    }
    set foundId "" ; set foundRef "" ; set foundSch "" ; set foundPage ""
    foreach sItem $schList {
        lassign $sItem sName sch isRoot
        set pIter [$sch NewPagesIter $st]
        while {1} {
            set pg [$pIter NextPage $st]
            if {[::BoomFlowMCP::isNull $pg]} { break }
            set pName [::BoomFlowMCP::getCString $pg GetName]
            if {$pageQ ne "" && ![string equal -nocase $pName $pageQ] && ![string match -nocase "*$pageQ*" $pName]} {
                continue
            }
            set piIter [$pg NewPartInstsIter $st]
            while {1} {
                set pi [$piIter NextPartInst $st]
                if {[::BoomFlowMCP::isNull $pi]} { break }
                set oid [::BoomFlowMCP::getObjId $pi $st]
                set ref [::BoomFlowMCP::getCString $pi GetReferenceDesignator]
                set hit 0
                if {$objIdQ ne "" && $oid eq $objIdQ} { set hit 1 }
                if {$refQ ne "" && [string equal -nocase $ref $refQ]} { set hit 1 }
                if {$hit} {
                    set foundId $oid
                    set foundRef $ref
                    set foundSch $sName
                    set foundPage $pName
                    break
                }
            }
            catch {delete_DboPagePartInstsIter $piIter}
            if {$foundId ne ""} { break }
        }
        catch {delete_DboSchematicPagesIter $pIter}
        if {$foundId ne ""} { break }
    }
    if {$foundId eq ""} {
        return [::BoomFlowMCP::buildOk $id [format "{\"located\":false,\"mode\":\"part\",\"ref\":%s,\"objectId\":%s}" \
            [::BoomFlowMCP::jsonStr $refQ] [::BoomFlowMCP::jsonStr $objIdQ]]]
    }
    catch {OPage $foundSch $foundPage}
    catch {UnSelectAll}
    set selOk 0
    if {[catch {SelectObjectById $foundId}] == 0} { set selOk 1 }
    set zoomed 0
    if {$shouldZoom && $selOk} { set zoomed [::BoomFlowMCP::zoomToSelection $zoomOutSteps] }
    return [::BoomFlowMCP::buildOk $id [format "{\"located\":true,\"mode\":\"part\",\"objectId\":%s,\"ref\":%s,\"schematic\":%s,\"page\":%s,\"zoomed\":%s}" \
        [::BoomFlowMCP::jsonStr $foundId] [::BoomFlowMCP::jsonStr $foundRef] \
        [::BoomFlowMCP::jsonStr $foundSch] [::BoomFlowMCP::jsonStr $foundPage] [expr {$zoomed ? "true" : "false"}]]]
}

proc ::BoomFlowMCP::handleBatchEdit {id line} {
    set action [::BoomFlowMCP::jsonGetString $line "action" ""]
    set designQ [::BoomFlowMCP::b64DecodeUtf8 [::BoomFlowMCP::jsonGetString $line "design_b64" ""]]
    set schQ [::BoomFlowMCP::b64DecodeUtf8 [::BoomFlowMCP::jsonGetString $line "schematic_b64" ""]]
    set pageQ [::BoomFlowMCP::b64DecodeUtf8 [::BoomFlowMCP::jsonGetString $line "page_b64" ""]]
    set refQ [::BoomFlowMCP::b64DecodeUtf8 [::BoomFlowMCP::jsonGetString $line "ref_b64" ""]]
    set objIdQ [::BoomFlowMCP::b64DecodeUtf8 [::BoomFlowMCP::jsonGetString $line "object_id_b64" ""]]

    set st [DboState]
    set sess $::DboSession_s_pDboSession
    DboSession -this $sess

    if {$action eq "set_active_design"} {
        if {$designQ eq ""} { error "Parameter 'design' is required for set_active_design" }
        lassign [::BoomFlowMCP::findDesign $designQ] dName dMod dObj
        set activated 0
        set pathCs [DboTclHelper_sMakeCString $dName]
        foreach method {SetActiveDesign ActivateDesign} {
            if {[catch {$sess $method $pathCs $st}] == 0 || [catch {$sess $method $pathCs}] == 0} {
                set activated 1
                break
            }
        }
        if {!$activated} {
            foreach appCmd {cpGetApplication GetApplication} {
                if {[llength [info commands $appCmd]] > 0} {
                    if {[catch {set appObj [$appCmd]}] == 0 && ![::BoomFlowMCP::isNull $appObj]} {
                        if {[catch {$appObj ActivateDesign $pathCs}] == 0} {
                            set activated 1
                            break
                        }
                    }
                }
            }
        }
        if {!$activated && [llength [info commands ActivateDesign]] > 0} {
            if {[catch {ActivateDesign $pathCs}] == 0} { set activated 1 }
        }
        ::BoomFlowMCP::writeRegistry
        return [::BoomFlowMCP::buildOk $id [format "{\"ok\":true,\"action\":\"set_active_design\",\"activated\":%s,\"design\":%s}" \
            [expr {$activated ? "true" : "false"}] [::BoomFlowMCP::jsonStr $dName]]]
    }

    if {$action eq "place_from_library"} {
        set olbPath [::BoomFlowMCP::normalizePath [::BoomFlowMCP::b64DecodeUtf8 [::BoomFlowMCP::jsonGetString $line "olb_path_b64" ""]]]
        set partName [::BoomFlowMCP::b64DecodeUtf8 [::BoomFlowMCP::jsonGetString $line "part_name_b64" ""]]
        set placeX [::BoomFlowMCP::jsonGetString $line "x" ""]
        set placeY [::BoomFlowMCP::jsonGetString $line "y" ""]
        if {$olbPath eq "" || $partName eq ""} {
            error "Parameters 'olb_path' and 'part_name' are required for place_from_library"
        }
        if {![file exists $olbPath]} {
            error "OLB file not found: $olbPath"
        }
        set evicted [::BoomFlowMCP::evictLibCache $olbPath]
        set modeUsed ""
        if {$placeX ne "" && $placeY ne "" && [llength [info commands PlacePart]] > 0} {
            set ppRc [catch {PlacePart $placeX $placeY $olbPath $partName "" 0} ppErr]
            if {$ppRc != 0} {
                set ppRc [catch {PlacePart $placeX $placeY $olbPath $partName "" "FALSE"} ppErr]
            }
            if {$ppRc != 0} { error "PlacePart failed: $ppErr" }
            set modeUsed "PlacePart"
        } elseif {[llength [info commands PlaceNew]] > 0} {
            set pnRc [catch {PlaceNew $olbPath $partName} pnErr]
            if {$pnRc != 0 && [regexp -nocase {(wrong|argument|args|overload)} $pnErr]} {
                set pnRc [catch {PlaceNew $olbPath $partName 0} pnErr]
            }
            if {$pnRc != 0} { error "PlaceNew failed: $pnErr" }
            set modeUsed "PlaceNew"
        } else {
            error "Neither PlacePart nor PlaceNew is available in Capture"
        }
        return [::BoomFlowMCP::buildOk $id [format "{\"ok\":true,\"action\":\"place_from_library\",\"mode\":%s,\"cacheEvicted\":%s,\"olbPath\":%s,\"partName\":%s}" \
            [::BoomFlowMCP::jsonStr $modeUsed] [expr {$evicted ? "true" : "false"}] \
            [::BoomFlowMCP::jsonStr $olbPath] [::BoomFlowMCP::jsonStr $partName]]]
    }

    if {$action eq "nc_mark"} {
        set ncMode [string tolower [::BoomFlowMCP::jsonGetString $line "nc_mode" "toggle"]]
        if {[lsearch -exact {mark clear toggle} $ncMode] < 0} { set ncMode "toggle" }
        set prefix [::BoomFlowMCP::b64DecodeUtf8 [::BoomFlowMCP::jsonGetString $line "nc_prefix_b64" ""]]
        if {$prefix eq ""} { set prefix "NC/" }
        set greyPart [::BoomFlowMCP::jsonGetBool $line "grey_part" 1]
        set greyColor [::BoomFlowMCP::getGreyObjectColor]
        set normalColor [::BoomFlowMCP::getDefaultObjectColor]

        set targetParts {}
        set touchedPages {}
        if {$refQ eq "" && $objIdQ eq "" && $pageQ eq ""} {
            catch {
                foreach obj [GetSelectedObjects] {
                    set ot "" ; catch {set ot [$obj GetObjectType]}
                    if {$ot eq "" || $ot == $::DboBaseObject_PLACED_INST || [::BoomFlowMCP::getCString $obj GetReferenceDesignator] ne ""} {
                        lappend targetParts $obj
                    }
                }
            }
        } else {
            lassign [::BoomFlowMCP::findDesign $designQ] dName dMod dObj
            foreach sItem [::BoomFlowMCP::resolveSchematics $dObj $schQ $st 1] {
                lassign $sItem sName sch isRoot
                set pIter [$sch NewPagesIter $st]
                while {1} {
                    set pg [$pIter NextPage $st]
                    if {[::BoomFlowMCP::isNull $pg]} { break }
                    set pName [::BoomFlowMCP::getCString $pg GetName]
                    if {$pageQ ne "" && ![string equal -nocase $pName $pageQ] && ![string match -nocase "*$pageQ*" $pName]} { continue }
                    set piIter [$pg NewPartInstsIter $st]
                    while {1} {
                        set pi [$piIter NextPartInst $st]
                        if {[::BoomFlowMCP::isNull $pi]} { break }
                        set oid [::BoomFlowMCP::getObjId $pi $st]
                        set ref [::BoomFlowMCP::getCString $pi GetReferenceDesignator]
                        set hit 0
                        if {$objIdQ ne "" && $oid eq $objIdQ} { set hit 1 }
                        if {$refQ ne "" && [string match -nocase $refQ $ref]} { set hit 1 }
                        if {$objIdQ eq "" && $refQ eq ""} { set hit 1 }
                        if {$hit} {
                            lappend targetParts $pi
                            if {[lsearch -exact $touchedPages $pg] < 0} { lappend touchedPages $pg }
                        }
                    }
                    catch {delete_DboPagePartInstsIter $piIter}
                }
                catch {delete_DboSchematicPagesIter $pIter}
            }
        }

        set marked 0 ; set cleared 0 ; set failed 0 ; set items {}
        set pLen [string length $prefix]
        foreach partObj $targetParts {
            set ref [::BoomFlowMCP::getCString $partObj GetReferenceDesignator]
            set oldVal [::BoomFlowMCP::getCString $partObj GetPartValue]
            set hasPref [expr {[string length $oldVal] >= $pLen && [string equal -nocase [string range $oldVal 0 [expr {$pLen - 1}]] $prefix]}]
            set eff $ncMode
            if {$eff eq "toggle"} {
                set eff [expr {$hasPref ? "clear" : "mark"}]
            }
            if {$eff eq "clear"} {
                set newVal $oldVal
                set guard 0
                while {$guard < 8 && [string length $newVal] >= $pLen && [string equal -nocase [string range $newVal 0 [expr {$pLen - 1}]] $prefix]} {
                    set newVal [string range $newVal $pLen end]
                    incr guard
                }
                set ok 1
                if {$newVal ne $oldVal} {
                    set ok [::BoomFlowMCP::setPartPropSafe $partObj "Value" $newVal $st]
                }
                # Clean up legacy NCC=NC property if present
                set csNcc [DboTclHelper_sMakeCString]
                if {![catch {set nSt [$partObj GetEffectivePropStringValue [DboTclHelper_sMakeCString "NCC"] $csNcc]}] && [$nSt OK]} {
                    if {[string equal -nocase [DboTclHelper_sGetConstCharPtr $csNcc] "NC"]} {
                        ::BoomFlowMCP::deletePartPropSafe $partObj "NCC" $st
                    }
                }
                # Restore to DboValue_DEFAULT_OBJECT_COLOR (48), NEVER 0 (which is COLOR0 = Pink!)
                ::BoomFlowMCP::setObjColorSafe $partObj $normalColor
                foreach dpName {"Value" "Part Reference" "Reference"} {
                    set dp [::BoomFlowMCP::getPartDisplayProp $partObj $dpName $st]
                    if {![::BoomFlowMCP::isNull $dp]} { ::BoomFlowMCP::setObjColorSafe $dp $normalColor }
                }
                if {$ok} { incr cleared } else { incr failed }
                lappend items [format "{\"ref\":%s,\"action\":\"clear\",\"oldValue\":%s,\"newValue\":%s}" \
                    [::BoomFlowMCP::jsonStr $ref] [::BoomFlowMCP::jsonStr $oldVal] [::BoomFlowMCP::jsonStr $newVal]]
            } else {
                set newVal [expr {$hasPref ? "${prefix}[string range $oldVal $pLen end]" : "${prefix}${oldVal}"}]
                set ok 1
                if {$newVal ne $oldVal} {
                    set ok [::BoomFlowMCP::setPartPropSafe $partObj "Value" $newVal $st]
                }
                if {$greyPart} {
                    ::BoomFlowMCP::setObjColorSafe $partObj $greyColor
                    foreach dpName {"Value" "Part Reference" "Reference"} {
                        set dp [::BoomFlowMCP::getPartDisplayProp $partObj $dpName $st]
                        if {![::BoomFlowMCP::isNull $dp]} { ::BoomFlowMCP::setObjColorSafe $dp $greyColor }
                    }
                }
                if {$ok} { incr marked } else { incr failed }
                lappend items [format "{\"ref\":%s,\"action\":\"mark\",\"oldValue\":%s,\"newValue\":%s}" \
                    [::BoomFlowMCP::jsonStr $ref] [::BoomFlowMCP::jsonStr $oldVal] [::BoomFlowMCP::jsonStr $newVal]]
            }
        }
        foreach pg $touchedPages { ::BoomFlowMCP::refreshPage $pg }
        if {[llength $touchedPages] == 0} {
            set ap "" ; catch {set ap [GetActivePage]}
            ::BoomFlowMCP::refreshPage $ap
        }
        return [::BoomFlowMCP::buildOk $id [format "{\"ok\":true,\"action\":\"nc_mark\",\"processed\":%d,\"marked\":%d,\"cleared\":%d,\"failed\":%d,\"items\":\[%s\]}" \
            [llength $targetParts] $marked $cleared $failed [join $items ","]]]
    }

    if {$action eq "update_properties"} {
        # Edits payload encoded as newline-separated records: SET\t<prop>\t<val> or DEL\t<prop>
        set opsText [::BoomFlowMCP::b64DecodeUtf8 [::BoomFlowMCP::jsonGetString $line "ops_b64" ""]]
        if {[string trim $opsText] eq ""} {
            error "No property edits provided"
        }
        if {$refQ eq "" && $objIdQ eq ""} {
            error "Parameter 'ref' (exact or glob) or 'object_id' is required for update_properties"
        }
        lassign [::BoomFlowMCP::findDesign $designQ] dName dMod dObj
        set updatedParts 0 ; set appliedOps 0 ; set skippedReadOnly {} ; set touchedPages {}
        foreach sItem [::BoomFlowMCP::resolveSchematics $dObj $schQ $st 1] {
            lassign $sItem sName sch isRoot
            set pIter [$sch NewPagesIter $st]
            while {1} {
                set pg [$pIter NextPage $st]
                if {[::BoomFlowMCP::isNull $pg]} { break }
                set pName [::BoomFlowMCP::getCString $pg GetName]
                if {$pageQ ne "" && ![string equal -nocase $pName $pageQ] && ![string match -nocase "*$pageQ*" $pName]} { continue }
                set piIter [$pg NewPartInstsIter $st]
                while {1} {
                    set pi [$piIter NextPartInst $st]
                    if {[::BoomFlowMCP::isNull $pi]} { break }
                    set oid [::BoomFlowMCP::getObjId $pi $st]
                    set ref [::BoomFlowMCP::getCString $pi GetReferenceDesignator]
                    set hit 0
                    if {$objIdQ ne "" && $oid eq $objIdQ} { set hit 1 }
                    if {$refQ ne "" && [string match -nocase $refQ $ref]} { set hit 1 }
                    if {!$hit} { continue }
                    set partChanged 0
                    foreach opLine [split $opsText "\n"] {
                        if {[string trim $opLine] eq ""} { continue }
                        set fields [split $opLine "\t"]
                        set kind [lindex $fields 0]
                        set pKey [lindex $fields 1]
                        set pVal [join [lrange $fields 2 end] "\t"]
                        if {$pKey eq ""} { continue }
                        if {[::BoomFlowMCP::isKnownReadOnlyProp $pKey]} {
                            if {[lsearch -exact $skippedReadOnly $pKey] < 0} { lappend skippedReadOnly $pKey }
                            continue
                        }
                        if {$kind eq "SET"} {
                            if {[::BoomFlowMCP::setPartPropSafe $pi $pKey $pVal $st]} {
                                incr appliedOps
                                set partChanged 1
                            }
                        } elseif {$kind eq "DEL"} {
                            if {[::BoomFlowMCP::deletePartPropSafe $pi $pKey $st]} {
                                incr appliedOps
                                set partChanged 1
                            }
                        }
                    }
                    if {$partChanged} {
                        incr updatedParts
                        if {[lsearch -exact $touchedPages $pg] < 0} { lappend touchedPages $pg }
                    }
                }
                catch {delete_DboPagePartInstsIter $piIter}
            }
            catch {delete_DboSchematicPagesIter $pIter}
        }
        foreach pg $touchedPages { ::BoomFlowMCP::refreshPage $pg }
        set roJson {}
        foreach rk $skippedReadOnly { lappend roJson [::BoomFlowMCP::jsonStr $rk] }
        return [::BoomFlowMCP::buildOk $id [format "{\"ok\":true,\"action\":\"update_properties\",\"updatedParts\":%d,\"appliedOps\":%d,\"skippedReadOnly\":\[%s\]}" \
            $updatedParts $appliedOps [join $roJson ","]]]
    }

    error "Unknown batch_edit action: $action"
}

proc ::BoomFlowMCP::handleEvalTcl {id line} {
    variable outputBuffer
    set codeB64 [::BoomFlowMCP::jsonGetString $line "code_b64" ""]
    if {$codeB64 eq ""} {
        return [::BoomFlowMCP::buildErr $id "INVALID_PARAMS" "Missing code_b64"]
    }
    set code [::BoomFlowMCP::b64DecodeUtf8 $codeB64]
    set outputBuffer {}
    set ::errorInfo ""
    set rc [catch {uplevel #0 $code} value]
    set outText [join $outputBuffer "\n"]
    set outputBuffer {}
    # Treat both TCL_OK (0) and TCL_RETURN (2, from top-level `return $val`) as success
    if {$rc != 0 && $rc != 2} {
        set errInfo ""
        if {[info exists ::errorInfo]} { set errInfo $::errorInfo }
        set res [format "{\"ok\":false,\"error_b64\":%s,\"errorInfo_b64\":%s,\"output_b64\":%s}" \
            [::BoomFlowMCP::jsonStr [::BoomFlowMCP::b64EncodeUtf8 $value]] \
            [::BoomFlowMCP::jsonStr [::BoomFlowMCP::b64EncodeUtf8 $errInfo]] \
            [::BoomFlowMCP::jsonStr [::BoomFlowMCP::b64EncodeUtf8 $outText]]]
        return [::BoomFlowMCP::buildOk $id $res]
    }
    set res [format "{\"ok\":true,\"result_b64\":%s,\"output_b64\":%s}" \
        [::BoomFlowMCP::jsonStr [::BoomFlowMCP::b64EncodeUtf8 $value]] \
        [::BoomFlowMCP::jsonStr [::BoomFlowMCP::b64EncodeUtf8 $outText]]]
    return [::BoomFlowMCP::buildOk $id $res]
}

proc ::BoomFlowMCP::handleRunFile {id line} {
    variable outputBuffer
    set pathB64 [::BoomFlowMCP::jsonGetString $line "path_b64" ""]
    if {$pathB64 eq ""} {
        return [::BoomFlowMCP::buildErr $id "INVALID_PARAMS" "Missing path_b64"]
    }
    set filePath [::BoomFlowMCP::normalizePath [::BoomFlowMCP::b64DecodeUtf8 $pathB64]]
    if {![file exists $filePath]} {
        return [::BoomFlowMCP::buildErr $id "FILE_NOT_FOUND" "Script file not found: $filePath"]
    }
    set outputBuffer {}
    set ::errorInfo ""
    set rc [catch {::BoomFlowMCP::sourceUtf8 $filePath} value]
    set outText [join $outputBuffer "\n"]
    set outputBuffer {}
    if {$rc != 0 && $rc != 2} {
        set errInfo ""
        if {[info exists ::errorInfo]} { set errInfo $::errorInfo }
        set res [format "{\"ok\":false,\"path\":%s,\"error_b64\":%s,\"errorInfo_b64\":%s,\"output_b64\":%s}" \
            [::BoomFlowMCP::jsonStr $filePath] \
            [::BoomFlowMCP::jsonStr [::BoomFlowMCP::b64EncodeUtf8 $value]] \
            [::BoomFlowMCP::jsonStr [::BoomFlowMCP::b64EncodeUtf8 $errInfo]] \
            [::BoomFlowMCP::jsonStr [::BoomFlowMCP::b64EncodeUtf8 $outText]]]
        return [::BoomFlowMCP::buildOk $id $res]
    }
    set res [format "{\"ok\":true,\"path\":%s,\"result_b64\":%s,\"output_b64\":%s}" \
        [::BoomFlowMCP::jsonStr $filePath] \
        [::BoomFlowMCP::jsonStr [::BoomFlowMCP::b64EncodeUtf8 $value]] \
        [::BoomFlowMCP::jsonStr [::BoomFlowMCP::b64EncodeUtf8 $outText]]]
    return [::BoomFlowMCP::buildOk $id $res]
}

proc ::BoomFlowMCP::handleSave {id line} {
    set designQ [::BoomFlowMCP::b64DecodeUtf8 [::BoomFlowMCP::jsonGetString $line "design_b64" ""]]
    set pageQ [::BoomFlowMCP::b64DecodeUtf8 [::BoomFlowMCP::jsonGetString $line "page_b64" ""]]

    set st [DboState]
    set sess $::DboSession_s_pDboSession
    DboSession -this $sess

    lassign [::BoomFlowMCP::findDesign $designQ] dName dMod dObj

    set savedPages {}
    set failedPages {}
    set sIter [$dObj NewViewsIter $st $::IterDefs_SCHEMATICS]
    while {1} {
        set v [$sIter NextView $st]
        if {[::BoomFlowMCP::isNull $v]} { break }
        set sch [DboViewToDboSchematic $v]
        set pIter [$sch NewPagesIter $st]
        while {1} {
            set pg [$pIter NextPage $st]
            if {[::BoomFlowMCP::isNull $pg]} { break }
            set pName [::BoomFlowMCP::getCString $pg GetName]
            set pMod 0 ; catch {set pMod [$pg IsModified $st]}
            set shouldSave 0
            if {$pageQ ne ""} {
                if {[string equal -nocase $pName $pageQ]} { set shouldSave 1 }
            } elseif {$pMod} {
                set shouldSave 1
            }
            if {$shouldSave} {
                set pSt [$sch SavePage $pg]
                if {[$pSt OK]} {
                    lappend savedPages [::BoomFlowMCP::jsonStr $pName]
                } else {
                    lappend failedPages [::BoomFlowMCP::jsonStr $pName]
                }
            }
        }
        catch {delete_DboSchematicPagesIter $pIter}
    }
    catch {delete_DboLibViewsIter $sIter}

    set dSt [DboSession_SaveDesign $sess $dObj]
    set designOK [$dSt OK]

    set remainingMod {}
    set sIter2 [$dObj NewViewsIter $st $::IterDefs_SCHEMATICS]
    while {1} {
        set v [$sIter2 NextView $st]
        if {[::BoomFlowMCP::isNull $v]} { break }
        set sch [DboViewToDboSchematic $v]
        set pIter [$sch NewPagesIter $st]
        while {1} {
            set pg [$pIter NextPage $st]
            if {[::BoomFlowMCP::isNull $pg]} { break }
            if {[$pg IsModified $st]} {
                lappend remainingMod [::BoomFlowMCP::jsonStr [::BoomFlowMCP::getCString $pg GetName]]
            }
        }
        catch {delete_DboSchematicPagesIter $pIter}
    }
    catch {delete_DboLibViewsIter $sIter2}

    set ok [expr {$designOK && [llength $failedPages] == 0}]
    set res [format "{\"ok\":%s,\"design\":%s,\"designOK\":%d,\"savedPages\":\[%s\],\"failedPages\":\[%s\],\"remainingModifiedPages\":\[%s\]}" \
        [expr {$ok ? "true" : "false"}] \
        [::BoomFlowMCP::jsonStr $dName] $designOK \
        [join $savedPages ","] [join $failedPages ","] [join $remainingMod ","]]
    return [::BoomFlowMCP::buildOk $id $res]
}

proc ::BoomFlowMCP::dispatch {id command line} {
    switch -exact -- $command {
        "ping"       { return [::BoomFlowMCP::handlePing $id] }
        "status"     { return [::BoomFlowMCP::handlePing $id] }
        "inspect"    { return [::BoomFlowMCP::handleInspect $id $line] }
        "locate"     { return [::BoomFlowMCP::handleLocate $id $line] }
        "batch_edit" { return [::BoomFlowMCP::handleBatchEdit $id $line] }
        "eval_tcl"   { return [::BoomFlowMCP::handleEvalTcl $id $line] }
        "run_file"   { return [::BoomFlowMCP::handleRunFile $id $line] }
        "save"       { return [::BoomFlowMCP::handleSave $id $line] }
        default      { return [::BoomFlowMCP::buildErr $id "UNKNOWN_COMMAND" "Unknown command: $command"] }
    }
}

proc ::BoomFlowMCP::handleClient {sock} {
    variable clientAuth
    variable sessionToken
    variable authMode

    if {[eof $sock]} {
        catch {dict unset clientAuth $sock}
        catch {close $sock}
        return
    }
    set readLen [gets $sock line]
    if {$readLen < 0} { return }
    set line [string trim $line]
    if {$line eq ""} { return }

    set authenticated 0
    set challenge ""
    if {[dict exists $clientAuth $sock]} {
        set info [dict get $clientAuth $sock]
        set authenticated [dict get $info authenticated]
        set challenge [dict get $info challenge]
    }

    set id [::BoomFlowMCP::jsonGetString $line "id" "unknown"]
    set command [::BoomFlowMCP::jsonGetString $line "command" ""]

    if {!$authenticated} {
        set authOk 0
        if {$authMode eq "hmac-sha256"} {
            set clientMac [string tolower [::BoomFlowMCP::jsonGetString $line "hmac" ""]]
            set expectedMac [::BoomFlowMCP::computeHmac $sessionToken $challenge]
            if {$expectedMac ne "" && $clientMac eq $expectedMac} {
                set authOk 1
            }
        } else {
            set clientTok [::BoomFlowMCP::jsonGetString $line "token" ""]
            if {$clientTok ne "" && $clientTok eq $sessionToken} {
                set authOk 1
            }
        }
        if {!$authOk} {
            set resp [::BoomFlowMCP::buildErr $id "AUTH_FAILED" "Authentication failed"]
            catch {puts $sock $resp; flush $sock}
            catch {dict unset clientAuth $sock}
            catch {close $sock}
            return
        }
        dict set clientAuth $sock [dict create authenticated 1 challenge $challenge]
    }

    if {$command eq ""} {
        set resp [::BoomFlowMCP::buildErr $id "INVALID_REQUEST" "Missing command"]
    } else {
        if {[catch {set resp [::BoomFlowMCP::dispatch $id $command $line]} err]} {
            set errInfo ""
            if {[info exists ::errorInfo]} { set errInfo $::errorInfo }
            set resp [::BoomFlowMCP::buildErr $id "EXECUTION_ERROR" $err $errInfo]
        }
    }

    set resp [string map [list "\n" "" "\r" ""] $resp]
    catch {puts $sock $resp; flush $sock}
}

proc ::BoomFlowMCP::acceptClient {sock addr clientPort} {
    variable clientAuth
    variable authMode
    variable protocolVersion

    fconfigure $sock -buffering line -translation lf -encoding utf-8
    set challenge [::BoomFlowMCP::randomHex 16]
    dict set clientAuth $sock [dict create authenticated 0 challenge $challenge]
    set hello [format "{\"challenge\":%s,\"auth\":%s,\"app\":\"capture\",\"protocol\":%s}" \
        [::BoomFlowMCP::jsonStr $challenge] [::BoomFlowMCP::jsonStr $authMode] [::BoomFlowMCP::jsonStr $protocolVersion]]
    catch {puts $sock $hello; flush $sock}
    fileevent $sock readable [list ::BoomFlowMCP::handleClient $sock]
}

proc ::BoomFlowMCP::start {} {
    variable started
    variable serverSock
    variable port
    variable portStart
    variable portEnd
    variable instanceId
    variable sessionToken
    variable authMode
    variable version

    if {$started} {
        ::BoomFlowMCP::writeRegistry
        ::BoomFlowMCP::log "already running v$version on 127.0.0.1:$port (instance=$instanceId)"
        return $port
    }

    ::BoomFlowMCP::detectAuthMode
    set sessionToken [::BoomFlowMCP::randomHex 32]
    set instanceId "capture-[pid]-[::BoomFlowMCP::nowMillis]"

    set boundPort 0
    for {set p $portStart} {$p <= $portEnd} {incr p} {
        if {[catch {socket -server ::BoomFlowMCP::acceptClient -myaddr 127.0.0.1 $p} sockOrErr] == 0} {
            set serverSock $sockOrErr
            set boundPort $p
            break
        }
    }
    if {$boundPort == 0} {
        error "No free port available in range ${portStart}-${portEnd} on 127.0.0.1"
    }

    set port $boundPort
    set started 1
    ::BoomFlowMCP::writeRegistry
    ::BoomFlowMCP::log "Capture bridge v$version ready on 127.0.0.1:$port (auth=$authMode, tcl=[info tclversion], instance=$instanceId)"
    return $port
}

proc ::BoomFlowMCP::stop {} {
    variable started
    variable serverSock
    variable registryFile
    variable clientAuth

    if {$serverSock ne ""} {
        catch {close $serverSock}
        set serverSock ""
    }
    set clientAuth [dict create]
    if {$registryFile ne "" && [file exists $registryFile]} {
        catch {file delete -force $registryFile}
    }
    set started 0
    ::BoomFlowMCP::log "Capture bridge stopped."
}

# Auto-start when loaded by capAutoLoad or manually sourced (unless suppressed in tests)
if {![info exists ::BOOMFLOW_MCP_NO_AUTOSTART] || !$::BOOMFLOW_MCP_NO_AUTOSTART} {
    if {[catch {::BoomFlowMCP::start} _bfmcpErr]} {
        ::BoomFlowMCP::log "Failed to start Capture bridge: $_bfmcpErr"
    }
}
