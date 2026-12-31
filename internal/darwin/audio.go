//go:build darwin && !ios

package darwin

/*
#include "darwin_bridge.h"
*/
import "C"

import (
	"os/exec"
)

func QueryAudioEnv(_ string) (devices []AudioDeviceInfo, sysVolPct int, sysMuted bool, spatialActive bool) {
	const maxDevs = 32
	var raw [maxDevs]C.mf_audio_dev_t
	var cVol C.int = 100
	var cMuted C.int = 0
	n := int(C.mf_audio_list_devices(&raw[0], maxDevs, &cVol, &cMuted))
	devices = append(devices, AudioDeviceInfo{
		ID:        "default",
		Name:      "CoreAudio: 系统默认输出设备",
		IsDefault: true,
	})
	for i := 0; i < n; i++ {
		id := C.GoString(&raw[i].id[0])
		name := C.GoString(&raw[i].name[0])
		if id == "" || name == "" {
			continue
		}
		devices = append(devices, AudioDeviceInfo{
			ID:        id,
			Name:      name,
			IsDefault: raw[i].is_default != 0,
		})
	}
	volPct := int(cVol)
	if volPct < 0 {
		volPct = 0
	}
	if volPct > 100 {
		volPct = 100
	}
	return devices, volPct, cMuted != 0, false
}

func OpenSoundSettings(_ string) error {
	if err := exec.Command("open", "x-apple.systempreferences:com.apple.Sound-Settings.extension").Start(); err == nil {
		return nil
	}
	return exec.Command("open", "/System/Library/PreferencePanes/Sound.prefPane").Start()
}
