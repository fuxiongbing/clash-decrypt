package main

import (
	"fmt"
	"syscall"
	"unsafe"
)

const (
	hkeyCurrentUser = 0x80000001
	keyQueryValue   = 0x0001
	keySetValue     = 0x0002
	regSZ           = 1
	runRegPath      = `Software\Microsoft\Windows\CurrentVersion\Run`
	runRegName      = "ClashSubRelay"
)

var (
	advapi32         = syscall.NewLazyDLL("advapi32.dll")
	procRegOpenKeyEx = advapi32.NewProc("RegOpenKeyExW")
	procRegQueryVal  = advapi32.NewProc("RegQueryValueExW")
	procRegSetVal    = advapi32.NewProc("RegSetValueExW")
	procRegDeleteVal = advapi32.NewProc("RegDeleteValueW")
	procRegCloseKey  = advapi32.NewProc("RegCloseKey")
)

func isAutoStartEnabled(exePath string) bool {
	subKey, _ := syscall.UTF16PtrFromString(runRegPath)
	var hKey uintptr
	r, _, _ := procRegOpenKeyEx.Call(
		hkeyCurrentUser,
		uintptr(unsafe.Pointer(subKey)),
		0,
		keyQueryValue,
		uintptr(unsafe.Pointer(&hKey)),
	)
	if r != 0 {
		return false
	}
	defer procRegCloseKey.Call(hKey)

	valName, _ := syscall.UTF16PtrFromString(runRegName)
	var valType uint32
	var bufSize uint32 = 1024
	buf := make([]uint16, bufSize/2)
	r, _, _ = procRegQueryVal.Call(
		hKey,
		uintptr(unsafe.Pointer(valName)),
		0,
		uintptr(unsafe.Pointer(&valType)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&bufSize)),
	)
	if r != 0 || valType != regSZ {
		return false
	}
	got := syscall.UTF16ToString(buf)
	wantWithFlag := fmt.Sprintf(`"%s" -autostart`, exePath)
	wantPlain := fmt.Sprintf(`"%s"`, exePath)
	return got == wantWithFlag || got == wantPlain || got == exePath
}

func setAutoStart(exePath string, enable bool) error {
	subKey, _ := syscall.UTF16PtrFromString(runRegPath)
	var hKey uintptr
	r, _, _ := procRegOpenKeyEx.Call(
		hkeyCurrentUser,
		uintptr(unsafe.Pointer(subKey)),
		0,
		keySetValue,
		uintptr(unsafe.Pointer(&hKey)),
	)
	if r != 0 {
		return fmt.Errorf("打开启动项注册表失败 (code=%d)", r)
	}
	defer procRegCloseKey.Call(hKey)

	valName, _ := syscall.UTF16PtrFromString(runRegName)
	if !enable {
		r, _, _ = procRegDeleteVal.Call(hKey, uintptr(unsafe.Pointer(valName)))
		if r != 0 && r != 2 {
			return fmt.Errorf("删除开机启动项失败 (code=%d)", r)
		}
		return nil
	}

	valData, _ := syscall.UTF16FromString(fmt.Sprintf(`"%s" -autostart`, exePath))
	byteLen := uint32(len(valData) * 2)
	r, _, _ = procRegSetVal.Call(
		hKey,
		uintptr(unsafe.Pointer(valName)),
		0,
		regSZ,
		uintptr(unsafe.Pointer(&valData[0])),
		uintptr(byteLen),
	)
	if r != 0 {
		return fmt.Errorf("写入开机启动项失败 (code=%d)", r)
	}
	return nil
}
