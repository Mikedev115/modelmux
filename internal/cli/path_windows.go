//go:build windows

package cli

import (
	"syscall"
	"unsafe"
)

// The user's PATH lives in HKCU\Environment as an unexpanded REG_EXPAND_SZ
// string. Reading it raw (not through os.Getenv, which expands %VARS% and
// would write the expansion back) keeps a %USERPROFILE% entry intact, and
// writing the whole value in one SetValueEx call never hits NSIS's 1024
// character string limit.
const (
	hkeyCurrentUser        = 0x80000001
	keyQueryValue          = 0x0001
	keySetValue            = 0x0002
	regExpandSZ            = 2
	errorFileNotFound      = 2
	wmSettingChange        = 0x001A
	hwndBroadcast          = 0xFFFF
	smtoAbortIfHung        = 0x0002
	broadcastTimeoutMS     = 5000
	environmentValueName   = "Path"
	environmentRegistryKey = "Environment"
)

var (
	advapi32                = syscall.NewLazyDLL("advapi32.dll")
	procRegOpenKeyExW       = advapi32.NewProc("RegOpenKeyExW")
	procRegQueryValueExW    = advapi32.NewProc("RegQueryValueExW")
	procRegSetValueExW      = advapi32.NewProc("RegSetValueExW")
	procRegCloseKey         = advapi32.NewProc("RegCloseKey")
	user32                  = syscall.NewLazyDLL("user32.dll")
	procSendMessageTimeoutW = user32.NewProc("SendMessageTimeoutW")
)

// editUserPath rewrites HKCU\Environment\Path through the registry API and
// tells the running programs. changed is false when PATH already had the
// folder (add) or never had it (remove).
func platformEditUserPath(dir string, add bool) (changed bool, err error) {
	subkey, err := syscall.UTF16PtrFromString(environmentRegistryKey)
	if err != nil {
		return false, err
	}
	var hkey syscall.Handle
	if r, _, _ := procRegOpenKeyExW.Call(
		uintptr(hkeyCurrentUser), uintptr(unsafe.Pointer(subkey)), 0,
		uintptr(keyQueryValue|keySetValue), uintptr(unsafe.Pointer(&hkey)),
	); r != 0 {
		return false, syscall.Errno(r)
	}
	defer procRegCloseKey.Call(uintptr(hkey))

	name, err := syscall.UTF16PtrFromString(environmentValueName)
	if err != nil {
		return false, err
	}
	var typ uint32
	var size uint32
	r, _, _ := procRegQueryValueExW.Call(
		uintptr(hkey), uintptr(unsafe.Pointer(name)), 0,
		uintptr(unsafe.Pointer(&typ)), 0, uintptr(unsafe.Pointer(&size)),
	)
	var raw string
	switch {
	case r == 0 && size > 0:
		buf := make([]uint16, (size+1)/2)
		if r, _, _ = procRegQueryValueExW.Call(
			uintptr(hkey), uintptr(unsafe.Pointer(name)), 0,
			uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)),
		); r != 0 {
			return false, syscall.Errno(r)
		}
		raw = syscall.UTF16ToString(buf)
	case r == errorFileNotFound || r == 0:
		raw = ""
	default:
		return false, syscall.Errno(r)
	}

	next := pathWith(raw, dir, add)
	if next == raw {
		return false, nil
	}
	data, err := syscall.UTF16FromString(next)
	if err != nil {
		return false, err
	}
	if r, _, _ = procRegSetValueExW.Call(
		uintptr(hkey), uintptr(unsafe.Pointer(name)), 0, regExpandSZ,
		uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)*2),
	); r != 0 {
		return false, syscall.Errno(r)
	}
	broadcastEnvironment()
	return true, nil
}

// broadcastEnvironment sends WM_SETTINGCHANGE "Environment" so Explorer —
// and a terminal opened from it afterwards — reads the new PATH without a
// sign-out. A window that does not answer in five seconds is skipped.
func broadcastEnvironment() {
	env, err := syscall.UTF16PtrFromString(environmentRegistryKey)
	if err != nil {
		return
	}
	var result uintptr
	procSendMessageTimeoutW.Call(
		hwndBroadcast, wmSettingChange, 0, uintptr(unsafe.Pointer(env)),
		smtoAbortIfHung, broadcastTimeoutMS, uintptr(unsafe.Pointer(&result)),
	)
}
