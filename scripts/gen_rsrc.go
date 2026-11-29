package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/tc-hib/winres"
	"github.com/tc-hib/winres/version"
)

const (
	cloudMusicEXE = `D:\Program Files\Netease\CloudMusic\cloudmusic.exe`
	cloudMusicICO = `D:\Program Files\Netease\CloudMusic\resource\format.ico`
	outIconPath   = `assets/musicfox.ico`
)

type targetSpec struct {
	sysoPath     string
	execLevel    winres.ExecutionLevel
	description  string
	origFilename string
	internalName string
}

func main() {
	icon, err := loadOrExtractIcon()
	if err != nil {
		fmt.Fprintf(os.Stderr, "load icon: %v\n", err)
		os.Exit(1)
	}

	targets := []targetSpec{
		{
			sysoPath:     filepath.Join("cmd", "musicfox", "rsrc_windows_amd64.syso"),
			execLevel:    winres.RequireAdministrator,
			description:  "MusicFox",
			origFilename: "MusicFox.exe",
			internalName: "MusicFox",
		},
		{
			sysoPath:     filepath.Join("cmd", "musicfox-core", "rsrc_windows_amd64.syso"),
			execLevel:    winres.AsInvoker,
			description:  "MusicFox",
			origFilename: "musicfox-core.exe",
			internalName: "musicfox-core",
		},
		{
			sysoPath:     filepath.Join("cmd", "musicfox-ui", "rsrc_windows_amd64.syso"),
			execLevel:    winres.AsInvoker,
			description:  "MusicFox",
			origFilename: "musicfox-ui.exe",
			internalName: "musicfox-ui",
		},
		{
			sysoPath:     filepath.Join("cmd", "musicfox-setup", "rsrc_windows_amd64.syso"),
			execLevel:    winres.AsInvoker,
			description:  "MusicFox Setup",
			origFilename: "MusicFox-Setup.exe",
			internalName: "musicfox-setup",
		},
	}

	for _, t := range targets {
		if err := writeSyso(t, icon); err != nil {
			fmt.Fprintf(os.Stderr, "write %s: %v\n", t.sysoPath, err)
			os.Exit(1)
		}
		fmt.Printf("generated %s\n", t.sysoPath)
	}
}

func loadOrExtractIcon() (*winres.Icon, error) {
	if icon, err := loadICOFile(outIconPath); err == nil {
		fmt.Printf("loaded existing icon from %s\n", outIconPath)
		return icon, nil
	}

	if icon, err := extractFromEXE(cloudMusicEXE); err == nil {
		if saveErr := saveICO(outIconPath, icon); saveErr != nil {
			return nil, saveErr
		}
		fmt.Printf("extracted icon from %s -> %s\n", cloudMusicEXE, outIconPath)
		return icon, nil
	}

	if icon, err := loadICOFile(cloudMusicICO); err == nil {
		if saveErr := saveICO(outIconPath, icon); saveErr != nil {
			return nil, saveErr
		}
		fmt.Printf("copied icon from %s -> %s\n", cloudMusicICO, outIconPath)
		return icon, nil
	}

	return nil, fmt.Errorf("no icon source available (%s / %s / %s)", outIconPath, cloudMusicEXE, cloudMusicICO)
}

func extractFromEXE(exePath string) (*winres.Icon, error) {
	f, err := os.Open(exePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	rs, err := winres.LoadFromEXE(f)
	if err != nil {
		return nil, err
	}

	var firstID winres.Identifier
	var firstLang uint16
	var found bool
	rs.WalkType(winres.RT_GROUP_ICON, func(resID winres.Identifier, langID uint16, _ []byte) bool {
		firstID = resID
		firstLang = langID
		found = true
		return false
	})
	if !found {
		return nil, fmt.Errorf("no RT_GROUP_ICON in %s", exePath)
	}

	return rs.GetIconTranslation(firstID, firstLang)
}

func loadICOFile(path string) (*winres.Icon, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return winres.LoadICO(f)
}

func saveICO(path string, icon *winres.Icon) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return icon.SaveICO(f)
}

func writeSyso(t targetSpec, icon *winres.Icon) error {
	if err := os.MkdirAll(filepath.Dir(t.sysoPath), 0o755); err != nil {
		return err
	}

	rs := &winres.ResourceSet{}
	if err := rs.SetIcon(winres.ID(1), icon); err != nil {
		return err
	}

	rs.SetManifest(winres.AppManifest{
		Description:         t.description,
		Compatibility:       winres.Win7AndAbove,
		ExecutionLevel:      t.execLevel,
		DPIAwareness:        winres.DPIPerMonitorV2,
		UseCommonControlsV6: true,
	})

	vi := version.Info{
		FileVersion:    [4]uint16{2, 0, 0, 0},
		ProductVersion: [4]uint16{2, 0, 0, 0},
		Type:           version.App,
	}
	_ = vi.Set(version.LangDefault, version.ProductName, "MusicFox")
	_ = vi.Set(version.LangDefault, version.FileDescription, t.description)
	_ = vi.Set(version.LangDefault, version.FileVersion, "2.0.0.0")
	_ = vi.Set(version.LangDefault, version.ProductVersion, "2.0.0.0")
	_ = vi.Set(version.LangDefault, version.OriginalFilename, t.origFilename)
	_ = vi.Set(version.LangDefault, version.InternalName, t.internalName)
	rs.SetVersionInfo(vi)

	f, err := os.Create(t.sysoPath)
	if err != nil {
		return err
	}
	defer f.Close()

	return rs.WriteObject(f, winres.ArchAMD64)
}
