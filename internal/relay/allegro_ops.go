package relay

import (
	"fmt"
	"path/filepath"
	"strings"
)

func escapeSkillString(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return s
}

func skillBool(b bool) string {
	if b {
		return "t"
	}
	return "nil"
}

// buildAllegroInspectSkill builds read-only Allegro SKILL inspection scripts.
// Supports classic scopes (board, layers, components, nets, selection, drc)
// and BoomFlow-migrated engineering scopes (stackup, dfm, paths, shortcuts).
func buildAllegroInspectSkill(scope string, limit int) (string, error) {
	switch scope {
	case "board":
		return `let((d units ext layers comps nets drcs dirty)
d = axlDBGetDesign()
unless(d error("No design is open in Allegro."))
units = axlDBGetDesignUnits()
ext = axlDBGetExtents(d nil)
layers = car(errset(axlGetParam("paramLayerGroup:ETCH")->groupMembers nil))
comps = d->components
nets = d->nets
drcs = d->drcs
dirty = car(errset(axlDBIsDesignModified() nil))
sprintf(nil "design=%s\npath=%s\nunits=%L\nextents=%L\netchLayers=%d\ncomponents=%d\nnets=%d\ndrcs=%d\nmodified=%L"
    or(axlCurrentDesign() "unnamed.brd")
    or(car(errset(axlGetDrawingName() nil)) "")
    units ext length(layers) length(comps) length(nets) length(drcs) dirty)
)`, nil

	case "layers":
		return `let((layers out)
layers = car(errset(axlGetParam("paramLayerGroup:ETCH")->groupMembers nil))
out = mapcar(lambda((l) sprintf(nil "%s" l)) layers)
buildString(out "\n")
)`, nil

	case "components":
		return fmt.Sprintf(`let((d comps out n)
d = axlDBGetDesign()
unless(d error("No design is open in Allegro."))
comps = d->components
out = nil
n = 0
foreach(c comps
    when(n < %d
        out = cons(sprintf(nil "%%s | pkg=%%s | placed=%%L | xy=%%L | rot=%%L | mirror=%%L"
            or(c->name "") or(c->package "") (c->symbol != nil)
            when(c->symbol c->symbol->xy) when(c->symbol c->symbol->rotation) when(c->symbol c->symbol->isMirrored)) out)
        n = n + 1
    )
)
sprintf(nil "total=%%d shown=%%d\n%%s" length(comps) n buildString(reverse(out) "\n"))
)`, limit), nil

	case "nets":
		return fmt.Sprintf(`let((d nets out n)
d = axlDBGetDesign()
unless(d error("No design is open in Allegro."))
nets = d->nets
out = nil
n = 0
foreach(nt nets
    when(n < %d
        out = cons(sprintf(nil "%%s | branches=%%d" or(nt->name "") length(nt->branches)) out)
        n = n + 1
    )
)
sprintf(nil "total=%%d shown=%%d\n%%s" length(nets) n buildString(reverse(out) "\n"))
)`, limit), nil

	case "selection":
		return `let((sel out)
sel = axlGetSelSet()
out = mapcar(lambda((o) sprintf(nil "type=%s name=%L layer=%L xy=%L" or(o->objType "") o->name o->layer o->xy)) sel)
sprintf(nil "count=%d\n%s" length(sel) buildString(out "\n"))
)`, nil

	case "drc":
		return fmt.Sprintf(`let((d drcs out n)
d = axlDBGetDesign()
unless(d error("No design is open in Allegro."))
drcs = d->drcs
out = nil
n = 0
foreach(e drcs
    when(n < %d
        out = cons(sprintf(nil "%%s | layer=%%L | xy=%%L" or(e->name "") e->layer e->xy) out)
        n = n + 1
    )
)
sprintf(nil "total=%%d shown=%%d\n%%s" length(drcs) n buildString(reverse(out) "\n"))
)`, limit), nil

	case "stackup":
		return `let((d xs rows idx rName rKind rMat rThick rDk rDf rNeg)
d = axlDBGetDesign()
unless(d error("No design is open in Allegro."))
xs = car(errset(axlGetXSection() nil))
rows = nil
idx = 1
foreach(row or(xs nil)
    when(listp(row)
        rName = or(car(row) "")
        rKind = upperCase(or(cadr(row) ""))
        rMat = or(caddr(row) "")
        rThick = or(cadddr(row) "")
        rDk = or(nth(6 row) "")
        rDf = or(nth(9 row) "")
        rNeg = if(rKind == "CONDUCTOR" || rKind == "PLANE" then (car(errset(axlIsLayerNegative(rName) nil)) == t) else nil)
        rows = cons(sprintf(nil "%02d | %-18s | %-11s | mat=%-12s | thick=%-10L | dk=%-6L | df=%-6L | neg=%L"
            idx rName rKind rMat rThick rDk rDf rNeg) rows)
        idx = idx + 1
    )
)
sprintf(nil "design=%s\nlayers=%d\n%s" or(axlCurrentDesign() "unnamed.brd") length(rows) buildString(reverse(rows) "\n"))
)`, nil

	case "dfm":
		return `let((d etchSubs outlineCnt designOutlineCnt cutoutCnt drcCnt unplacedCnt compCnt
     outOfDateCnt seenShapes bndShapes etchShapes ratsCnt
     seenVias viaCnt bbViaCnt thPinCnt spanTbl se sKey spanLines)
d = axlDBGetDesign()
unless(d error("No design is open in Allegro."))
etchSubs = or(car(errset(axlSubclasses("ETCH") nil)) nil)
outlineCnt = length(or(car(errset(axlDBGetShapes("BOARD GEOMETRY/OUTLINE") nil)) nil))
designOutlineCnt = length(or(car(errset(axlDBGetShapes("BOARD GEOMETRY/DESIGN_OUTLINE") nil)) nil))
when(designOutlineCnt == 0 && car(errset(d->designOutline nil)) designOutlineCnt = 1)
cutoutCnt = length(or(car(errset(axlDBGetShapes("BOARD GEOMETRY/CUTOUT") nil)) nil))
drcCnt = length(or(car(errset(d->drcs nil)) nil))
compCnt = length(or(d->components nil))
unplacedCnt = 0
foreach(c or(d->components nil)
    unless(c->symbol unplacedCnt = unplacedCnt + 1)
)
outOfDateCnt = 0
seenShapes = makeTable("bfmcpDfmShape" nil)
foreach(sub etchSubs
    bndShapes = or(car(errset(axlDBGetShapes(strcat("BOUNDARY/" sub)) nil)) nil)
    etchShapes = or(car(errset(axlDBGetShapes(strcat("ETCH/" sub)) nil)) nil)
    foreach(sh append(bndShapes etchShapes)
        when(sh && !seenShapes[sh] && car(errset(sh->isDynamic nil))
            seenShapes[sh] = t
            when(car(errset(sh->outOfDate nil))
                outOfDateCnt = outOfDateCnt + 1
            )
        )
    )
)
ratsCnt = or(car(errset(axlDBGetRatsnestCount() nil)) -1)
thPinCnt = 0
foreach(sym or(d->symbols nil)
    foreach(p or(sym->pins nil)
        when(car(errset(p->isThrough nil))
            thPinCnt = thPinCnt + 1
        )
    )
)
seenVias = makeTable("bfmcpDfmVia" nil)
spanTbl = makeTable("bfmcpDfmSpan" nil)
viaCnt = 0
bbViaCnt = 0
foreach(nt or(d->nets nil)
    foreach(br or(nt->branches nil)
        foreach(ch or(br->children nil)
            when(ch && !seenVias[ch] && car(errset(ch->objType nil)) == "via"
                seenVias[ch] = t
                viaCnt = viaCnt + 1
                se = car(errset(ch->startEnd nil))
                when(listp(se) && length(se) >= 2
                    sKey = sprintf(nil "%s->%s" car(se) cadr(se))
                    spanTbl[sKey] = or(spanTbl[sKey] 0) + 1
                    unless(car(errset(ch->isThrough nil))
                        bbViaCnt = bbViaCnt + 1
                    )
                )
            )
        )
    )
)
spanLines = nil
foreach(k spanTbl
    spanLines = cons(sprintf(nil "  span %s: %d" k spanTbl[k]) spanLines)
)
sprintf(nil "design=%s\netchLayers=%d\ndesignOutlineShapes=%d\noutlineShapes=%d\ncutoutShapes=%d\nrecommendedOutline=%s\ndrcs=%d\noutOfDateDynamicShapes=%d\nratsnestCount=%d\ncomponents=%d\nunplacedComponents=%d\nthroughHolePins=%d\nnetVias=%d\nblindBuriedVias=%d\nviaSpans:\n%s"
    or(axlCurrentDesign() "unnamed.brd")
    length(etchSubs) designOutlineCnt outlineCnt cutoutCnt
    if(designOutlineCnt > 0 then "DESIGN_OUTLINE" else "OUTLINE")
    drcCnt outOfDateCnt ratsCnt compCnt unplacedCnt thPinCnt viaCnt bbViaCnt
    if(spanLines then buildString(sort(spanLines 'alphalessp) "\n") else "  (none)"))
)`, nil

	case "paths":
		return `let((vars out localEnv envFile items line)
localEnv = or(car(errset(axlGetVariable("localenv") nil)) "")
envFile = if(stringp(localEnv) && localEnv != "" then strcat(axlOSSlash(localEnv) "/env") else "")
vars = list("psmpath" "padpath" "steppath" "devpath")
out = list(sprintf(nil "localenv=%s\nenvFile=%s" or(localEnv "") envFile))
foreach(v vars
    items = car(errset(axlGetVariableList(v) nil))
    out = cons(sprintf(nil "[%s] (%d):" v length(items)) out)
    foreach(p items
        when(stringp(p) && p != ""
            line = sprintf(nil "  %s | exists=%L" p or(rexMatchp("^\\$" p) isDir(p) == t))
            out = cons(line out)
        )
    )
)
buildString(reverse(out) "\n")
)`, nil

	case "shortcuts":
		return fmt.Sprintf(`let((localEnv envFile telEnv fkTable fkNames aliasNames out n val prot)
localEnv = or(car(errset(axlGetVariable("localenv") nil)) "")
envFile = if(stringp(localEnv) && localEnv != "" then strcat(axlOSSlash(localEnv) "/env") else "")
telEnv = or(car(errset(axlGetVariable("TELENV") nil)) "")
out = list(sprintf(nil "localenv=%%s\nenvFile=%%s\ntelenv=%%s" or(localEnv "") envFile or(telEnv "")))
fkTable = makeTable("bfmcpFk" nil)
fkNames = if(getd('axlGetFunckey) then car(errset(axlGetFunckey(nil) nil)) else nil)
out = cons(sprintf(nil "\n[funckeys] (total=%%d):" length(fkNames)) out)
n = 0
foreach(k fkNames
    when(stringp(k) && k != ""
        fkTable[k] = t
        when(n < %d
            val = car(errset(axlGetFunckey(k) nil))
            when(stringp(val)
                out = cons(sprintf(nil "  funckey %%L -> %%s" k val) out)
                n = n + 1
            )
        )
    )
)
aliasNames = if(getd('axlGetAlias) then car(errset(axlGetAlias(nil) nil)) else nil)
out = cons(sprintf(nil "\n[aliases] (total=%%d):" length(aliasNames)) out)
n = 0
foreach(k aliasNames
    when(stringp(k) && k != "" && !fkTable[k] && n < %d
        val = car(errset(axlGetAlias(k) nil))
        prot = if(getd('axlIsProtectAlias) then (car(errset(axlIsProtectAlias(k) nil)) != nil) else nil)
        when(stringp(val)
            out = cons(sprintf(nil "  alias %%L -> %%s%%s" k val if(prot then " [protected]" else "")) out)
            n = n + 1
        )
    )
)
buildString(reverse(out) "\n")
)`, limit, limit), nil

	default:
		return "", fmt.Errorf("unknown allegro inspect scope %q (supported: board, layers, components, nets, selection, drc, stackup, dfm, paths, shortcuts)", scope)
	}
}

// buildAllegroLocateSkill builds cross-probe highlight & zoom SKILL (migrated from BoomFlow ibom_export.il).
func buildAllegroLocateSkill(action, refdes, netName string, zoom bool) (string, error) {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "clear":
		return `progn(
when(boundp('bfmcp_last_hl) && bfmcp_last_hl
    errset(axlDehighlightObject(bfmcp_last_hl t) nil)
    bfmcp_last_hl = nil
)
"cleared=t"
)`, nil

	case "refdes":
		if strings.TrimSpace(refdes) == "" {
			return "", fmt.Errorf("parameter 'refdes' is required for action 'refdes'")
		}
		esc := escapeSkillString(refdes)
		return fmt.Sprintf(`let((refs dbids found missing minX minY maxX maxY bb dx dy padX padY)
unless(axlDBGetDesign() error("No design is open in Allegro."))
when(boundp('bfmcp_last_hl) && bfmcp_last_hl
    errset(axlDehighlightObject(bfmcp_last_hl t) nil)
    bfmcp_last_hl = nil
)
refs = parseString("%s" ",; \t")
dbids = nil
missing = nil
foreach(r refs
    when(strlen(r) > 0
        found = car(errset(axlDBFindByName('refdes r) nil))
        if(found then
            when(found->symbol found = found->symbol)
            dbids = cons(found dbids)
        else
            missing = cons(r missing)
        )
    )
)
if(!dbids then
    sprintf(nil "located=0 missing=%%s" buildString(reverse(missing) ","))
else
    bfmcp_last_hl = dbids
    errset(axlClearDynamics() nil)
    errset(axlHighlightObject(dbids nil) nil)
    when(%s
        if(length(dbids) == 1 then
            errset(axlZoomToDbid(car(dbids) t) nil)
        else
            minX = nil
            foreach(d dbids
                bb = or(d->bBox car(errset(axlDBGetExtents(d nil) nil)))
                when(bb
                    if(!minX then
                        minX = float(caar(bb))
                        minY = float(cadar(bb))
                        maxX = float(caadr(bb))
                        maxY = float(cadadr(bb))
                    else
                        when(float(caar(bb)) < minX minX = float(caar(bb)))
                        when(float(cadar(bb)) < minY minY = float(cadar(bb)))
                        when(float(caadr(bb)) > maxX maxX = float(caadr(bb)))
                        when(float(cadadr(bb)) > maxY maxY = float(cadadr(bb)))
                    )
                )
            )
            when(minX
                dx = max(maxX - minX 1.0)
                dy = max(maxY - minY 1.0)
                padX = dx * 0.35
                padY = dy * 0.35
                errset(axlWindowBoxSet(list(list(minX - padX minY - padY) list(maxX + padX maxY + padY))) nil)
            )
        )
    )
    sprintf(nil "located=%%d missing=%%s" length(dbids) buildString(reverse(missing) ","))
)
)`, esc, skillBool(zoom)), nil

	case "net":
		if strings.TrimSpace(netName) == "" {
			return "", fmt.Errorf("parameter 'net' is required for action 'net'")
		}
		esc := escapeSkillString(netName)
		return fmt.Sprintf(`let((net)
unless(axlDBGetDesign() error("No design is open in Allegro."))
when(boundp('bfmcp_last_hl) && bfmcp_last_hl
    errset(axlDehighlightObject(bfmcp_last_hl t) nil)
    bfmcp_last_hl = nil
)
net = car(errset(axlDBFindByName('net "%s") nil))
if(!net then
    "located=0 error=NET_NOT_FOUND"
else
    bfmcp_last_hl = net
    errset(axlHighlightObject(net nil) nil)
    when(%s
        errset(axlZoomToDbid(net t) nil)
    )
    sprintf(nil "located=1 net=%%s branches=%%d" or(net->name "") length(net->branches))
)
)`, esc, skillBool(zoom)), nil

	default:
		return "", fmt.Errorf("unknown allegro locate action %q (supported: refdes, net, clear)", action)
	}
}

// AllegroBoardOpParams carries validated parameters for allegro_board_ops.
type AllegroBoardOpParams struct {
	Action string `json:"action"`

	// quick_grid
	GridValue float64 `json:"grid_value"`
	GridUnit  string  `json:"grid_unit"`

	// color_preset
	Preset       string `json:"preset"`
	HighlightGnd *bool  `json:"highlight_gnd"`
	GlobalAlpha  *int   `json:"global_alpha"`
	ShapeAlpha   *int   `json:"shape_alpha"`
	Restore      bool   `json:"restore"`

	// lib_paths
	PathAction string   `json:"path_action"` // add, set, clean_missing, restore
	PathVar    string   `json:"path_var"`    // psmpath, padpath, steppath, devpath
	PathVars   []string `json:"path_vars"`
	Paths      []string `json:"paths"`
	Position   string   `json:"position"` // prepend, append
	PersistEnv bool     `json:"persist_env"`

	// env_shortcuts
	ShortcutAction string `json:"shortcut_action"` // set_funckey, set_alias, unset_funckey, unset_alias
	ShortcutKey    string `json:"shortcut_key"`
	ShortcutCmd    string `json:"shortcut_cmd"`

	// export_symbols
	Symbols   []string `json:"symbols"`
	OutputDir string   `json:"output_dir"`
}

func buildAllegroBoardOpSkill(p AllegroBoardOpParams) (string, error) {
	switch strings.ToLower(strings.TrimSpace(p.Action)) {
	case "quick_grid":
		if p.GridValue <= 0 {
			return "", fmt.Errorf("grid_value must be > 0")
		}
		unit := strings.ToLower(strings.TrimSpace(p.GridUnit))
		if unit == "" {
			unit = "mil"
		}
		if unit != "mil" && unit != "mm" {
			return "", fmt.Errorf("unsupported grid_unit %q (use 'mil' or 'mm')", unit)
		}
		return fmt.Sprintf(`let((gridValue normalizedUnit curUnit setgrid grid)
unless(axlDBGetDesign() error("No design is open in Allegro."))
gridValue = float(%g)
normalizedUnit = "%s"
curUnit = axlGetParam("paramDesign")->units
unless(curUnit error("Unable to read current design unit."))
setgrid = gridValue
if(normalizedUnit == "mil" then
    case(curUnit
        ("mils"        setgrid = gridValue)
        ("millimeters" setgrid = gridValue / 39.37)
        ("inches"      setgrid = gridValue / 1000.0)
        ("centimeters" setgrid = gridValue / 393.7)
        ("microns"     setgrid = gridValue * 25.4)
        (t             setgrid = gridValue)
    )
else
    case(curUnit
        ("mils"        setgrid = gridValue * 39.37)
        ("millimeters" setgrid = gridValue)
        ("inches"      setgrid = gridValue * 0.03937)
        ("centimeters" setgrid = gridValue / 10.0)
        ("microns"     setgrid = gridValue * 1000.0)
        (t             setgrid = gridValue)
    )
)
grid = axlDBGridGet("TOP")
unless(grid error("Unable to read TOP grid."))
grid->name = 'all
grid->xGrids = setgrid
grid->yGrids = setgrid
axlDBGridSet(grid)
sprintf(nil "ok=t requested=%%g%%s applied=%%g%%s" gridValue normalizedUnit setgrid curUnit)
)`, p.GridValue, unit), nil

	case "color_preset":
		if p.Restore {
			return `let((design restored param)
design = axlDBGetDesign()
unless(design error("No design is open in Allegro."))
unless(boundp('bfmcp_cp_backup_layers) && bfmcp_cp_backup_layers
    error("No color preset backup snapshot exists in this Allegro session.")
)
restored = 0
foreach(entry bfmcp_cp_backup_layers
    param = car(errset(axlLayerGet(car(entry)) nil))
    when(param
        param->color = cadr(entry)
        errset(axlLayerSet(param) nil)
        restored = restored + 1
    )
)
when(boundp('bfmcp_cp_backup_display)
    foreach(dc bfmcp_cp_backup_display
        when(cadr(dc) != nil
            errset(axlDBDisplayControl(car(dc) cadr(dc)) nil)
        )
    )
)
errset(axlVisibleUpdate(t) nil)
errset(axlFlushDisplay() nil)
sprintf(nil "ok=t restoredLayers=%d" restored)
)`, nil
		}
		preset := normalizeColorPresetName(p.Preset)
		palette, ok := colorPresetPalettes[preset]
		if !ok {
			return "", fmt.Errorf("unknown color preset %q (supported: altium, kicad, easyeda, pads_green, pads_darkred, allegro_eyecare)", p.Preset)
		}
		hlGnd := true
		if p.HighlightGnd != nil {
			hlGnd = *p.HighlightGnd
		}
		gAlpha := 179
		if p.GlobalAlpha != nil {
			gAlpha = clampInt(*p.GlobalAlpha, 0, 255)
		}
		sAlpha := 77 // 30% default copper transparency (BoomFlow v0.3.4+)
		if p.ShapeAlpha != nil {
			sAlpha = clampInt(*p.ShapeAlpha, 0, 255)
		}
		return buildColorPresetApplySkill(preset, palette, hlGnd, gAlpha, sAlpha), nil

	case "lib_paths":
		return buildLibPathsOpSkill(p)

	case "env_shortcuts":
		return buildEnvShortcutOpSkill(p)

	case "export_symbols":
		if strings.TrimSpace(p.OutputDir) == "" {
			return "", fmt.Errorf("output_dir is required for action 'export_symbols'")
		}
		outDir := escapeSkillString(filepath.ToSlash(p.OutputDir))
		var syms []string
		for _, s := range p.Symbols {
			s = strings.TrimSpace(s)
			if s != "" {
				syms = append(syms, fmt.Sprintf("%q", escapeSkillString(s)))
			}
		}
		symListExpr := "nil"
		if len(syms) > 0 {
			symListExpr = "list(" + strings.Join(syms, " ") + ")"
		}
		return fmt.Sprintf(`let((d outDir reqSyms targetSyms seen exported failed ok)
d = axlDBGetDesign()
unless(d error("No design is open in Allegro."))
outDir = "%s"
unless(isDir(outDir)
    createDirHier(outDir)
)
unless(isDir(outDir)
    error(strcat("Output directory does not exist: " outDir))
)
reqSyms = %s
seen = makeTable("bfmcpExpSym" nil)
targetSyms = nil
if(reqSyms then
    foreach(s reqSyms
        unless(seen[s]
            seen[s] = t
            targetSyms = cons(s targetSyms)
        )
    )
else
    foreach(sym or(d->symbols nil)
        when(sym->name && !seen[sym->name]
            seen[sym->name] = t
            targetSyms = cons(sym->name targetSyms)
        )
    )
)
targetSyms = reverse(targetSyms)
exported = 0
failed = nil
foreach(s targetSyms
    ok = car(errset(axlDBExportSymbol(s strcat(outDir "/" s ".dra")) nil))
    if(ok then
        exported = exported + 1
    else
        failed = cons(s failed)
    )
)
sprintf(nil "ok=t outputDir=%%s requested=%%d exported=%%d failed=%%s"
    outDir length(targetSyms) exported buildString(reverse(failed) ","))
)`, outDir, symListExpr), nil

	default:
		return "", fmt.Errorf("unknown allegro_board_ops action %q (supported: quick_grid, color_preset, lib_paths, env_shortcuts, export_symbols)", p.Action)
	}
}

func clampInt(v, minV, maxV int) int {
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

func normalizeColorPresetName(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "ad", "altium", "altium_classic":
		return "altium"
	case "kicad", "kicad_modern":
		return "kicad"
	case "lceda", "easyeda", "jlc", "jlceda":
		return "easyeda"
	case "pads-green", "pads_green", "padsgreen":
		return "pads_green"
	case "pads-red", "pads_red", "pads_darkred", "pads-darkred":
		return "pads_darkred"
	case "allegro-soft", "allegro_soft", "allegro_eyecare", "eyecare":
		return "allegro_eyecare"
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}

// Calibrated 87-entry Allegro 192-color palettes migrated directly from BoomFlow color_preset.il.
var colorPresetPalettes = map[string]string{
	"altium":          "28 21 22 25 47 43 39 46 36 40 48 60 23 30 53 42 50 34 31 30 50 34 31 30 38 50 34 17 22 50 34 50 50 34 62 75 17 22 82 50 34 31 30 50 50 22 65 34 34 50 34 34 33 33 57 57 57 57 39 39 33 34 34 34 34 34 34 34 21 28 65 48 34 34 34 34 34 34 34 65 65 50 31 30 82 17 50",
	"kicad":           "44 37 25 38 46 27 48 39 60 42 53 62 23 19 64 50 80 77 46 27 80 77 46 27 38 50 34 71 62 50 34 50 50 34 64 75 71 62 50 80 77 46 27 50 50 62 55 34 34 50 34 34 1 1 38 38 38 38 48 48 1 34 34 34 34 34 34 34 37 44 48 64 34 34 34 34 34 34 34 39 55 50 46 27 82 55 50",
	"easyeda":         "44 1 42 38 46 59 48 40 36 60 53 62 39 26 64 54 50 34 46 27 50 34 46 27 38 50 34 55 26 50 34 50 50 34 62 75 55 26 82 50 34 46 27 50 50 26 47 34 34 50 34 34 17 17 38 38 38 38 48 48 17 34 34 34 34 34 34 34 1 44 47 64 34 34 34 34 34 34 34 47 47 50 46 27 82 55 50",
	"pads_green":      "21 41 43 38 46 45 53 40 60 54 62 27 36 23 64 50 50 34 15 31 50 34 15 31 22 50 34 82 75 50 34 50 50 34 40 36 82 75 66 50 34 15 31 50 50 75 66 34 34 50 34 34 17 17 38 38 38 38 48 48 17 34 34 34 34 34 34 34 41 21 43 62 34 34 34 34 34 34 34 39 66 50 15 31 82 82 50",
	"pads_darkred":    "41 21 43 36 46 45 53 40 60 54 62 27 38 23 64 50 50 34 15 31 50 34 15 31 22 50 34 82 54 50 34 50 50 34 36 40 82 54 66 50 34 15 31 50 50 54 39 34 34 50 34 34 17 17 38 38 38 38 48 48 17 34 34 34 34 34 34 34 21 41 43 62 34 34 34 34 34 34 34 39 39 50 15 31 82 82 50",
	"allegro_eyecare": "60 58 53 54 62 56 75 71 64 77 73 70 80 74 68 50 66 34 78 75 66 34 78 75 54 66 34 82 67 66 34 50 66 34 74 76 82 67 66 66 34 78 75 50 50 67 71 34 34 50 34 34 37 37 54 54 54 54 64 64 37 34 34 34 34 34 34 34 58 60 71 64 34 34 34 34 34 34 34 71 71 66 78 75 82 71 50",
}

func buildColorPresetApplySkill(preset, palette string, hlGnd bool, gAlpha, sAlpha int) string {
	return fmt.Sprintf(`let((design colList groups backupEntries subs path param raw inner etchOrdered idx updated cVal gndNets gndColored pinCnt setClr)
design = axlDBGetDesign()
unless(design error("No design is open in Allegro."))
colList = list(%s)
groups = list("ETCH" "PIN" "VIA CLASS" "ANTI ETCH" "DRC ERROR CLASS" "REF DES"
    "PACKAGE GEOMETRY" "BOARD GEOMETRY" "CONSTRAINT REGION" "ROUTE KEEPOUT"
    "VIA KEEPOUT" "PACKAGE KEEPOUT" "ROUTE KEEPIN" "PACKAGE KEEPIN"
    "MANUFACTURING" "DRAWING FORMAT" "BOUNDARY")
backupEntries = nil
foreach(grp groups
    foreach(sub or(car(errset(axlSubclasses(grp) nil)) nil)
        path = strcat(grp "/" sub)
        param = car(errset(axlLayerGet(path) nil))
        when(param && fixp(param->color)
            backupEntries = cons(list(path param->color) backupEntries)
        )
    )
)
bfmcp_cp_backup_layers = backupEntries
bfmcp_cp_backup_display = list(
    list('tempColor car(errset(axlDBDisplayControl('tempColor) nil)))
    list('gridColor car(errset(axlDBDisplayControl('gridColor) nil)))
    list('ratsnestTTColor car(errset(axlDBDisplayControl('ratsnestTTColor) nil)))
    list('ratsnestBBColor car(errset(axlDBDisplayControl('ratsnestBBColor) nil)))
    list('ratsnestColor car(errset(axlDBDisplayControl('ratsnestColor) nil)))
    list('waiveDRCColor car(errset(axlDBDisplayControl('waiveDRCColor) nil)))
    list('holeColor car(errset(axlDBDisplayControl('holeColor) nil)))
    list('transparencyGlobal car(errset(axlDBDisplayControl('transparencyGlobal) nil)))
    list('transparencyShape car(errset(axlDBDisplayControl('transparencyShape) nil)))
)
errset(axlDBDisplayControl('tempColor 17) nil)
errset(axlDBDisplayControl('gridColor 34) nil)
errset(axlDBDisplayControl('ratsnestTTColor 9) nil)
errset(axlDBDisplayControl('ratsnestBBColor 9) nil)
errset(axlDBDisplayControl('ratsnestColor 9) nil)
errset(axlDBDisplayControl('waiveDRCColor 8) nil)
errset(axlDBDisplayControl('holeColor 34) nil)
errset(axlDBDisplayControl('backdrillHoleColor 34) nil)
errset(axlDBDisplayControl('transparencyGlobal %d) nil)
errset(axlDBDisplayControl('transparencyShape %d) nil)
errset(axlDBControl('fixedPattern 9) nil)

gndColored = 0
when(%s
    gndNets = nil
    foreach(nt or(design->nets nil)
        when(nt && stringp(nt->name) && rexMatchp("GND" upperCase(nt->name))
            pinCnt = 0
            foreach(br or(nt->branches nil)
                foreach(ch or(br->children nil)
                    when(ch && ch->objType == "pin" pinCnt = pinCnt + 1)
                )
            )
            when(pinCnt > 2 gndNets = cons(nt gndNets))
        )
    )
    when(gndNets
        errset(axlCustomColorObject(gndNets 34) nil)
        gndColored = length(gndNets)
    )
)

setClr = lambda((lp ci)
    let((p)
        p = car(errset(axlLayerGet(lp) nil))
        when(p && fixp(ci) && ci > 0
            p->color = ci
            errset(axlLayerSet(p) nil)
            t
        )
    )
)

raw = or(car(errset(axlSubclasses("ETCH") nil)) nil)
inner = nil
foreach(sub raw
    unless(upperCase(sub) == "BOTTOM" || upperCase(sub) == "TOP"
        inner = cons(sub inner)
    )
)
etchOrdered = nil
when(member("BOTTOM" raw) etchOrdered = cons("BOTTOM" etchOrdered))
when(member("TOP" raw) etchOrdered = cons("TOP" etchOrdered))
etchOrdered = append(reverse(etchOrdered) reverse(inner))
unless(etchOrdered etchOrdered = raw)

updated = 0
idx = 0
foreach(sub etchOrdered
    cVal = nth(mod(idx 16) colList)
    when(funcall(setClr strcat("ETCH/" sub) cVal) updated = updated + 1)
    when(funcall(setClr strcat("PIN/" sub) cVal) updated = updated + 1)
    when(funcall(setClr strcat("VIA CLASS/" sub) cVal) updated = updated + 1)
    when(funcall(setClr strcat("ANTI ETCH/" sub) cVal) updated = updated + 1)
    when(funcall(setClr strcat("BOUNDARY/" sub) 33) updated = updated + 1)
    idx = idx + 1
)
foreach(sub or(car(errset(axlSubclasses("PIN") nil)) nil)
    cVal = cond(
        (rexMatchp("PASTEMASK_TOP" sub) nth(16 colList))
        (rexMatchp("PASTEMASK_BOTTOM" sub) nth(17 colList))
        (rexMatchp("SOLDERMASK_TOP" sub) nth(18 colList))
        (rexMatchp("SOLDERMASK_BOTTOM" sub) nth(19 colList))
        (t nil)
    )
    when(cVal && funcall(setClr strcat("PIN/" sub) cVal) updated = updated + 1)
)
foreach(sub or(car(errset(axlSubclasses("VIA CLASS") nil)) nil)
    cVal = cond(
        (rexMatchp("PASTEMASK_TOP" sub) nth(20 colList))
        (rexMatchp("PASTEMASK_BOTTOM" sub) nth(21 colList))
        (rexMatchp("SOLDERMASK_TOP" sub) nth(22 colList))
        (rexMatchp("SOLDERMASK_BOTTOM" sub) nth(23 colList))
        (t nil)
    )
    when(cVal && funcall(setClr strcat("VIA CLASS/" sub) cVal) updated = updated + 1)
)
when(funcall(setClr "ANTI ETCH/ALL" nth(24 colList)) updated = updated + 1)
foreach(sub or(car(errset(axlSubclasses("REF DES") nil)) nil)
    cVal = cond(
        (rexMatchp("ASSEMBLY_TOP" sub) nth(25 colList))
        (rexMatchp("ASSEMBLY_BOTTOM" sub) nth(26 colList))
        (rexMatchp("SILKSCREEN_TOP" sub) nth(27 colList))
        (rexMatchp("SILKSCREEN_BOTTOM" sub) nth(28 colList))
        (t nth(31 colList))
    )
    when(funcall(setClr strcat("REF DES/" sub) cVal) updated = updated + 1)
)
foreach(sub or(car(errset(axlSubclasses("PACKAGE GEOMETRY") nil)) nil)
    cVal = cond(
        (rexMatchp("ASSEMBLY_TOP" sub) nth(32 colList))
        (rexMatchp("ASSEMBLY_BOTTOM" sub) nth(33 colList))
        (rexMatchp("PLACE_BOUND_TOP" sub) nth(34 colList))
        (rexMatchp("PLACE_BOUND_BOTTOM" sub) nth(35 colList))
        (rexMatchp("SILKSCREEN_TOP" sub) nth(36 colList))
        (rexMatchp("SILKSCREEN_BOTTOM" sub) nth(37 colList))
        (rexMatchp("PIN_NUMBER" sub) nth(38 colList))
        (rexMatchp("PASTEMASK_TOP" sub) nth(39 colList))
        (rexMatchp("PASTEMASK_BOTTOM" sub) nth(40 colList))
        (rexMatchp("SOLDERMASK_TOP" sub) nth(41 colList))
        (rexMatchp("SOLDERMASK_BOTTOM" sub) nth(42 colList))
        (t nil)
    )
    when(cVal && funcall(setClr strcat("PACKAGE GEOMETRY/" sub) cVal) updated = updated + 1)
)
foreach(sub or(car(errset(axlSubclasses("BOARD GEOMETRY") nil)) nil)
    cVal = cond(
        (rexMatchp("ASSEMBLY_NOTES" sub) nth(44 colList))
        (rexMatchp("SILKSCREEN_TOP" sub) nth(27 colList))
        (rexMatchp("SILKSCREEN_BOTTOM" sub) nth(45 colList))
        (rexMatchp("SOLDERMASK_TOP" sub) nth(82 colList))
        (rexMatchp("SOLDERMASK_BOTTOM" sub) nth(83 colList))
        (rexMatchp("OUTLINE" sub) nth(46 colList))
        (rexMatchp("CUTOUT" sub) nth(46 colList))
        (t nil)
    )
    when(cVal && funcall(setClr strcat("BOARD GEOMETRY/" sub) cVal) updated = updated + 1)
)
foreach(sub or(car(errset(axlSubclasses("DRC ERROR CLASS") nil)) nil)
    cVal = cond(
        (rexMatchp("TOP" sub) nth(52 colList))
        (rexMatchp("BOTTOM" sub) nth(53 colList))
        (t nth(60 colList))
    )
    when(funcall(setClr strcat("DRC ERROR CLASS/" sub) cVal) updated = updated + 1)
)
when(funcall(setClr "PACKAGE KEEPIN/ALL" nth(79 colList)) updated = updated + 1)
when(funcall(setClr "ROUTE KEEPIN/ALL" nth(80 colList)) updated = updated + 1)
when(funcall(setClr "MANUFACTURING/PHOTOPLOT_OUTLINE" nth(81 colList)) updated = updated + 1)
when(funcall(setClr "DRAWING FORMAT/DRAWING_ORIGIN" nth(85 colList)) updated = updated + 1)
errset(axlVisibleUpdate(t) nil)
errset(axlFlushDisplay() nil)
sprintf(nil "ok=t preset=%s layersUpdated=%%d gndNetsColored=%%d hasBackup=t" updated gndColored)
)`, palette, gAlpha, sAlpha, skillBool(hlGnd), escapeSkillString(preset))
}

func isValidLibPathVar(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "psmpath", "padpath", "steppath", "devpath":
		return true
	default:
		return false
	}
}

func buildLibPathsOpSkill(p AllegroBoardOpParams) (string, error) {
	act := strings.ToLower(strings.TrimSpace(p.PathAction))
	if act == "" {
		act = "add"
	}
	persist := skillBool(p.PersistEnv)

	applyHelper := `
applyVar = lambda((vName pathList doPersist)
    let((seen key deduped parts formatted)
        seen = makeTable("bfmcpLpSeen" nil)
        deduped = nil
        foreach(item pathList
            when(stringp(item) && item != ""
                item = axlOSSlash(item)
                key = lowerCase(item)
                when(strlen(key) > 3 && substring(key strlen(key) 1) == "/"
                    key = substring(key 1 strlen(key) - 1)
                )
                unless(seen[key]
                    seen[key] = t
                    deduped = cons(item deduped)
                )
            )
        )
        deduped = reverse(deduped)
        if(deduped then
            errset(axlSetVariable(vName deduped) nil)
        else
            errset(axlUnsetVariable(vName) nil)
        )
        when(doPersist
            parts = nil
            foreach(item deduped
                if(nindex(item " ") then
                    parts = cons(sprintf(nil "\"%s\"" item) parts)
                else
                    parts = cons(item parts)
                )
            )
            formatted = buildString(reverse(parts) " ")
            if(deduped then
                errset(axlSetVariableFile(vName formatted) nil)
            else
                if(getd('axlUnsetVariableFile) then
                    errset(axlUnsetVariableFile(vName) nil)
                else
                    errset(axlSetVariableFile(vName "") nil)
                )
            )
        )
        length(deduped)
    )
)
saveBackup = lambda(()
    bfmcp_lp_backup = list(
        list("psmpath" or(car(errset(axlGetVariableList("psmpath") nil)) nil))
        list("padpath" or(car(errset(axlGetVariableList("padpath") nil)) nil))
        list("steppath" or(car(errset(axlGetVariableList("steppath") nil)) nil))
        list("devpath" or(car(errset(axlGetVariableList("devpath") nil)) nil))
    )
)
`

	switch act {
	case "restore":
		return fmt.Sprintf(`let((applyVar saveBackup restored)
%s
unless(boundp('bfmcp_lp_backup) && bfmcp_lp_backup
    error("No library path backup snapshot exists in this session.")
)
restored = 0
foreach(pair bfmcp_lp_backup
    funcall(applyVar car(pair) cadr(pair) %s)
    restored = restored + 1
)
sprintf(nil "ok=t restoredVars=%%d persistEnv=%s" restored)
)`, applyHelper, persist, persist), nil

	case "set":
		v := strings.ToLower(strings.TrimSpace(p.PathVar))
		if !isValidLibPathVar(v) {
			return "", fmt.Errorf("invalid path_var %q (use psmpath, padpath, steppath, devpath)", p.PathVar)
		}
		var quoted []string
		for _, item := range p.Paths {
			item = strings.TrimSpace(item)
			if item != "" {
				quoted = append(quoted, fmt.Sprintf("%q", escapeSkillString(filepath.ToSlash(item))))
			}
		}
		listExpr := "nil"
		if len(quoted) > 0 {
			listExpr = "list(" + strings.Join(quoted, " ") + ")"
		}
		return fmt.Sprintf(`let((applyVar saveBackup cnt)
%s
funcall(saveBackup)
cnt = funcall(applyVar "%s" %s %s)
sprintf(nil "ok=t var=%s count=%%d persistEnv=%s" cnt)
)`, applyHelper, v, listExpr, persist, v, persist), nil

	case "add":
		if len(p.Paths) == 0 {
			return "", fmt.Errorf("paths is required for path_action 'add'")
		}
		vars := p.PathVars
		if len(vars) == 0 && p.PathVar != "" {
			vars = []string{p.PathVar}
		}
		if len(vars) == 0 {
			vars = []string{"psmpath", "padpath"}
		}
		var validVars []string
		for _, v := range vars {
			lv := strings.ToLower(strings.TrimSpace(v))
			if !isValidLibPathVar(lv) {
				return "", fmt.Errorf("invalid path variable %q", v)
			}
			validVars = append(validVars, fmt.Sprintf("%q", lv))
		}
		var addItems []string
		for _, item := range p.Paths {
			item = strings.TrimSpace(item)
			if item != "" {
				addItems = append(addItems, fmt.Sprintf("%q", escapeSkillString(filepath.ToSlash(item))))
			}
		}
		isAppend := strings.EqualFold(strings.TrimSpace(p.Position), "append")
		return fmt.Sprintf(`let((applyVar saveBackup targetVars addList curList nextList summary)
%s
funcall(saveBackup)
targetVars = list(%s)
addList = list(%s)
summary = nil
foreach(v targetVars
    curList = or(car(errset(axlGetVariableList(v) nil)) nil)
    nextList = if(%s then append(curList addList) else append(addList curList))
    summary = cons(sprintf(nil "%%s=%%d" v funcall(applyVar v nextList %s)) summary)
)
sprintf(nil "ok=t persistEnv=%s updated=%%s" buildString(reverse(summary) ","))
)`, applyHelper, strings.Join(validVars, " "), strings.Join(addItems, " "), skillBool(isAppend), persist, persist), nil

	case "clean_missing":
		vars := p.PathVars
		if len(vars) == 0 && p.PathVar != "" {
			vars = []string{p.PathVar}
		}
		if len(vars) == 0 {
			vars = []string{"psmpath", "padpath", "steppath", "devpath"}
		}
		var validVars []string
		for _, v := range vars {
			lv := strings.ToLower(strings.TrimSpace(v))
			if !isValidLibPathVar(lv) {
				return "", fmt.Errorf("invalid path variable %q", v)
			}
			validVars = append(validVars, fmt.Sprintf("%q", lv))
		}
		return fmt.Sprintf(`let((applyVar saveBackup targetVars curList kept removedCnt isAbs summary)
%s
funcall(saveBackup)
targetVars = list(%s)
removedCnt = 0
summary = nil
foreach(v targetVars
    curList = or(car(errset(axlGetVariableList(v) nil)) nil)
    kept = nil
    foreach(item curList
        isAbs = or(rexMatchp("^[a-zA-Z]:[/\\\\]" item) rexMatchp("^[/\\\\]" item))
        if(!isAbs || rexMatchp("^\\$" item) || isDir(item) == t then
            kept = cons(item kept)
        else
            removedCnt = removedCnt + 1
        )
    )
    summary = cons(sprintf(nil "%%s=%%d" v funcall(applyVar v reverse(kept) %s)) summary)
)
sprintf(nil "ok=t removed=%%d persistEnv=%s remaining=%%s" removedCnt buildString(reverse(summary) ","))
)`, applyHelper, strings.Join(validVars, " "), persist, persist), nil

	default:
		return "", fmt.Errorf("unknown path_action %q (supported: add, set, clean_missing, restore)", p.PathAction)
	}
}

func buildEnvShortcutOpSkill(p AllegroBoardOpParams) (string, error) {
	act := strings.ToLower(strings.TrimSpace(p.ShortcutAction))
	key := p.ShortcutKey
	if key == "" {
		return "", fmt.Errorf("shortcut_key is required for env_shortcuts")
	}
	escKey := escapeSkillString(key)
	escCmd := escapeSkillString(p.ShortcutCmd)

	switch act {
	case "set_funckey":
		if strings.TrimSpace(p.ShortcutCmd) == "" {
			return "", fmt.Errorf("shortcut_cmd is required for set_funckey")
		}
		return fmt.Sprintf(`let((k cmd ok isFk)
k = "%s"
cmd = "%s"
isFk = if(getd('axlGetFunckey) then stringp(car(errset(axlGetFunckey(k) nil))) else nil)
when(!isFk && getd('axlIsProtectAlias) && car(errset(axlIsProtectAlias(k) nil))
    error(sprintf(nil "Key '%%s' is protected in Allegro." k))
)
when(!isFk && getd('axlSetAlias) errset(axlSetAlias(k nil) nil))
unless(getd('axlSetFunckey) error("axlSetFunckey is unavailable."))
ok = car(errset(axlSetFunckey(k cmd) nil))
unless(ok error(sprintf(nil "Failed to set funckey '%%s'." k)))
sprintf(nil "ok=t action=set_funckey key=%%L cmd=%%s" k cmd)
)`, escKey, escCmd), nil

	case "set_alias":
		if strings.TrimSpace(p.ShortcutCmd) == "" {
			return "", fmt.Errorf("shortcut_cmd is required for set_alias")
		}
		return fmt.Sprintf(`let((k cmd ok isFk)
k = "%s"
cmd = "%s"
isFk = if(getd('axlGetFunckey) then stringp(car(errset(axlGetFunckey(k) nil))) else nil)
when(!isFk && getd('axlIsProtectAlias) && car(errset(axlIsProtectAlias(k) nil))
    error(sprintf(nil "Key '%%s' is protected in Allegro." k))
)
when(isFk && getd('axlSetFunckey) errset(axlSetFunckey(k nil) nil))
unless(getd('axlSetAlias) error("axlSetAlias is unavailable."))
ok = car(errset(axlSetAlias(k cmd) nil))
unless(ok error(sprintf(nil "Failed to set alias '%%s'." k)))
sprintf(nil "ok=t action=set_alias key=%%L cmd=%%s" k cmd)
)`, escKey, escCmd), nil

	case "unset_funckey", "unset_alias":
		return fmt.Sprintf(`let((k isFk)
k = "%s"
isFk = if(getd('axlGetFunckey) then stringp(car(errset(axlGetFunckey(k) nil))) else nil)
when(!isFk && getd('axlIsProtectAlias) && car(errset(axlIsProtectAlias(k) nil))
    error(sprintf(nil "Key '%%s' is protected in Allegro." k))
)
if(isFk then
    when(getd('axlSetFunckey) errset(axlSetFunckey(k nil) nil))
else
    when(getd('axlSetAlias) errset(axlSetAlias(k nil) nil))
)
sprintf(nil "ok=t action=%s key=%%L" k)
)`, escKey, act), nil

	default:
		return "", fmt.Errorf("unknown shortcut_action %q (supported: set_funckey, set_alias, unset_funckey, unset_alias)", p.ShortcutAction)
	}
}
