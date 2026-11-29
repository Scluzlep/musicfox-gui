package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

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
	verFlag := flag.String("version", "2.0.5", "application version (major.minor.patch)")
	flag.Parse()

	verNums, verStr, err := parsePEVersion(*verFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "invalid -version %q: %v\n", *verFlag, err)
		os.Exit(1)
	}

	icon, err := loadOrExtractIcon()
	if err != nil {
		fmt.Fprintf(os.Stderr, "load icon: %v\n", err)
		os.Exit(1)
	}

	targets := []targetSpec{
		{
			sysoPath:     filepath.Join("cmd", "musicfox", "rsrc_windows_amd64.syso"),
			execLevel:    winres.AsInvoker,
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
		if err := writeSyso(t, icon, verNums, verStr); err != nil {
			fmt.Fprintf(os.Stderr, "write %s: %v\n", t.sysoPath, err)
			os.Exit(1)
		}
		fmt.Printf("generated %s\n", t.sysoPath)
	}
}

func parsePEVersion(raw string) ([4]uint16, string, error) {
	v := strings.TrimSpace(raw)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	if idx := strings.IndexAny(v, "+-"); idx >= 0 {
		v = v[:idx]
	}
	v = strings.TrimSpace(v)
	if v == "" {
		return [4]uint16{}, "", fmt.Errorf("empty version string")
	}
	parts := strings.Split(v, ".")
	if len(parts) < 2 || len(parts) > 4 {
		return [4]uint16{}, "", fmt.Errorf("expected major.minor.patch, got %q", raw)
	}
	var nums [3]uint16
	for i := 0; i < 3 && i < len(parts); i++ {
		n, err := strconv.ParseUint(strings.TrimSpace(parts[i]), 10, 16)
		if err != nil {
			return [4]uint16{}, "", fmt.Errorf("invalid version component %q: %w", parts[i], err)
		}
		nums[i] = uint16(n)
	}
	peNums := [4]uint16{nums[0], nums[1], nums[2], 0}
	peStr := fmt.Sprintf("%d.%d.%d.0", nums[0], nums[1], nums[2])
	return peNums, peStr, nil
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

func writeSyso(t targetSpec, icon *winres.Icon, verNums [4]uint16, verStr string) error {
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
		FileVersion:    verNums,
		ProductVersion: verNums,
		Type:           version.App,
	}
	_ = vi.Set(version.LangDefault, version.ProductName, "MusicFox")
	_ = vi.Set(version.LangDefault, version.FileDescription, t.description)
	_ = vi.Set(version.LangDefault, version.FileVersion, verStr)
	_ = vi.Set(version.LangDefault, version.ProductVersion, verStr)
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
