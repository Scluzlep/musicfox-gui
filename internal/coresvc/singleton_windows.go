//go:build windows

package coresvc

import (
	"errors"
	"fmt"
	"hash/fnv"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func singletonMutexName(dataDir string) string {
	norm := strings.ToLower(filepath.Clean(strings.TrimSpace(dataDir)))
	h := fnv.New64a()
	_, _ = h.Write([]byte(norm))
	return fmt.Sprintf(`Local\MusicFoxCoreSingleton_%016x`, h.Sum64())
}

func acquireCoreSingletonMutex(dataDir string) (release func(), alreadyExists bool, err error) {
	name := singletonMutexName(dataDir)
	namePtr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, false, err
	}
	h, err := windows.CreateMutex(nil, false, namePtr)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) || errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		if h != 0 {
			_ = windows.CloseHandle(h)
		}
		return nil, true, nil
	}
	if err != nil {
		if h != 0 {
			_ = windows.CloseHandle(h)
		}
		return nil, false, err
	}
	return func() {
		if h != 0 {
			_ = windows.CloseHandle(h)
		}
	}, false, nil
}
