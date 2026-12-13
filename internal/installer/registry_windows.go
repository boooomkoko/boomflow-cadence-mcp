//go:build windows

package installer

import (
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var (
	modAdvapi32     = syscall.NewLazyDLL("advapi32.dll")
	procRegEnumKeyW = modAdvapi32.NewProc("RegEnumKeyExW")
)

var regRootValueNames = []string{
	"ROOT",
	"Root",
	"InstallPath",
	"InstallLocation",
	"Path",
	"CDSROOT",
	"Targetdir",
	"TargetDir",
	"TARGETDIR",
	"Workingdir",
	"WorkingDir",
	"Home",
}

// queryCadenceRegistryRoots inspects standard Windows Registry locations for
// installed Cadence SPB / OrCAD versions (16.6 through 25.1+), mirroring BoomFlow.
func queryCadenceRegistryRoots() []string {
	seen := map[string]bool{}
	var out []string
	add := func(raw string) {
		p := normalizeWinPath(raw)
		if p == "" {
			return
		}
		k := strings.ToLower(p)
		if !seen[k] {
			seen[k] = true
			out = append(out, p)
		}
	}

	cadenceKeys := []struct {
		root syscall.Handle
		path string
	}{
		{syscall.HKEY_LOCAL_MACHINE, `SOFTWARE\Cadence Design Systems`},
		{syscall.HKEY_LOCAL_MACHINE, `SOFTWARE\WOW6432Node\Cadence Design Systems`},
		{syscall.HKEY_CURRENT_USER, `Software\Cadence Design Systems\Cadence Switch Release`},
	}
	for _, entry := range cadenceKeys {
		collectRegistryRoots(entry.root, entry.path, 2, add)
	}

	uninstallKeys := []struct {
		root syscall.Handle
		path string
	}{
		{syscall.HKEY_LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`},
		{syscall.HKEY_LOCAL_MACHINE, `SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall`},
		{syscall.HKEY_CURRENT_USER, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`},
	}
	for _, entry := range uninstallKeys {
		collectUninstallRoots(entry.root, entry.path, add)
	}

	return out
}

func openRegKeyRead(root syscall.Handle, subkey string) (syscall.Handle, error) {
	subPtr, err := syscall.UTF16PtrFromString(subkey)
	if err != nil {
		return 0, err
	}
	var h syscall.Handle
	if err := syscall.RegOpenKeyEx(root, subPtr, 0, syscall.KEY_READ, &h); err != nil {
		return 0, err
	}
	return h, nil
}

func readRegString(h syscall.Handle, name string) (string, bool) {
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return "", false
	}
	var valType uint32
	var bufLen uint32
	if err := syscall.RegQueryValueEx(h, namePtr, nil, &valType, nil, &bufLen); err != nil || bufLen == 0 {
		return "", false
	}
	if valType != syscall.REG_SZ && valType != syscall.REG_EXPAND_SZ {
		return "", false
	}
	buf := make([]uint16, bufLen/2+1)
	if err := syscall.RegQueryValueEx(h, namePtr, nil, &valType, (*byte)(unsafe.Pointer(&buf[0])), &bufLen); err != nil {
		return "", false
	}
	return strings.TrimSpace(syscall.UTF16ToString(buf)), true
}

func enumRegSubkeys(h syscall.Handle) []string {
	var names []string
	buf := make([]uint16, 256)
	for idx := uint32(0); ; idx++ {
		n := uint32(len(buf))
		r0, _, _ := procRegEnumKeyW.Call(
			uintptr(h),
			uintptr(idx),
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(unsafe.Pointer(&n)),
			0,
			0,
			0,
			0,
		)
		if r0 != 0 {
			break
		}
		names = append(names, syscall.UTF16ToString(buf[:n]))
	}
	return names
}

func collectRegistryRoots(root syscall.Handle, path string, depth int, add func(string)) {
	h, err := openRegKeyRead(root, path)
	if err != nil {
		return
	}
	defer syscall.RegCloseKey(h)

	for _, name := range regRootValueNames {
		if v, ok := readRegString(h, name); ok && v != "" {
			add(v)
		}
	}
	if depth <= 0 {
		return
	}
	for _, sub := range enumRegSubkeys(h) {
		collectRegistryRoots(h, sub, depth-1, add)
	}
}

func collectUninstallRoots(root syscall.Handle, path string, add func(string)) {
	h, err := openRegKeyRead(root, path)
	if err != nil {
		return
	}
	defer syscall.RegCloseKey(h)

	for _, sub := range enumRegSubkeys(h) {
		sh, err := openRegKeyRead(h, sub)
		if err != nil {
			continue
		}
		displayName, _ := readRegString(sh, "DisplayName")
		lower := strings.ToLower(displayName)
		if strings.Contains(lower, "cadence") || strings.Contains(lower, "orcad") ||
			strings.Contains(lower, "allegro") || strings.Contains(lower, "spb") {
			if loc, ok := readRegString(sh, "InstallLocation"); ok && loc != "" {
				add(loc)
			}
			if icon, ok := readRegString(sh, "DisplayIcon"); ok && icon != "" {
				cleanIcon := strings.Trim(strings.TrimSpace(icon), `"`)
				if comma := strings.IndexByte(cleanIcon, ','); comma > 0 {
					cleanIcon = cleanIcon[:comma]
				}
				if parent := filepath.Dir(cleanIcon); parent != "" && parent != "." {
					add(parent)
				}
			}
		}
		_ = syscall.RegCloseKey(sh)
	}
}
