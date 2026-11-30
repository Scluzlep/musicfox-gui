package main

import (
	_ "embed"
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"

	"gioui.org/app"
	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	fontapi "github.com/go-text/typesetting/font"
	ot "github.com/go-text/typesetting/font/opentype"

	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/installer"
)

//go:embed payload.zip
var payloadZip []byte

type cliConfig struct {
	silent        bool
	uninstall     bool
	launch        bool
	installDir    string
	startMenuDir  string
	desktopDir    string
	noRegister    bool
	noShortcuts   bool
	noSilentAdmin bool
	purgeData     bool
}

func stripSurroundingQuotes(s string) string {
	return strings.TrimSpace(strings.Trim(strings.TrimSpace(s), `"`))
}

func parseCLIArgs(args []string, exePath string) cliConfig {
	var cfg cliConfig
	if exePath != "" && strings.EqualFold(filepath.Base(exePath), "Uninstall.exe") {
		cfg.uninstall = true
	}
	for i := 0; i < len(args); i++ {
		a := strings.TrimSpace(args[i])
		if a == "" {
			continue
		}
		lower := strings.ToLower(a)
		switch {
		case lower == "/s" || lower == "--silent" || lower == "-silent":
			cfg.silent = true
		case lower == "--uninstall" || lower == "-uninstall" || lower == "/uninstall":
			cfg.uninstall = true
		case lower == "--launch" || lower == "-launch":
			cfg.launch = true
		case lower == "--no-register" || lower == "-no-register":
			cfg.noRegister = true
		case lower == "--no-shortcuts" || lower == "-no-shortcuts":
			cfg.noShortcuts = true
		case lower == "--no-silent-admin" || lower == "-no-silent-admin":
			cfg.noSilentAdmin = true
		case lower == "--purge-data" || lower == "-purge-data":
			cfg.purgeData = true
		case strings.HasPrefix(lower, "/d="):
			cfg.installDir = stripSurroundingQuotes(a[3:])
		case strings.HasPrefix(lower, "--dir="):
			cfg.installDir = stripSurroundingQuotes(a[6:])
		case strings.HasPrefix(lower, "-dir="):
			cfg.installDir = stripSurroundingQuotes(a[5:])
		case (lower == "--dir" || lower == "-dir") && i+1 < len(args):
			i++
			cfg.installDir = stripSurroundingQuotes(args[i])
		case strings.HasPrefix(lower, "--start-menu-dir="):
			cfg.startMenuDir = stripSurroundingQuotes(a[17:])
		case strings.HasPrefix(lower, "--desktop-dir="):
			cfg.desktopDir = stripSurroundingQuotes(a[14:])
		}
	}
	return cfg
}

func main() {
	debug.SetGCPercent(100)
	debug.SetMemoryLimit(256 << 20)

	installer.EnableDPIAwareness()
	installer.SetAppUserModelID(installer.AppUserModelID)

	exePath, _ := os.Executable()
	cli := parseCLIArgs(os.Args[1:], exePath)

	if cli.uninstall {
		runUninstall(cli, exePath)
		return
	}

	if cli.silent {
		installDir := cli.installDir
		if installDir == "" {
			installDir = installer.PreferredInstallDir()
		}
		err := installer.Install(installer.InstallOptions{
			InstallDir:          installDir,
			SetupExePath:        exePath,
			StartMenuDir:        cli.startMenuDir,
			DesktopDir:          cli.desktopDir,
			PayloadZip:          payloadZip,
			CreateStartMenu:     !cli.noShortcuts,
			CreateDesktop:       !cli.noShortcuts,
			RegisterWindows:     !cli.noRegister,
			RegisterSilentAdmin: !cli.noSilentAdmin,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "install failed: %v\n", err)
			if cli.launch {
				installer.InfoMessageBox("MusicFox 更新失败", fmt.Sprintf("安装更新失败：\n%v", err), true)
			}
			os.Exit(1)
		}
		if cli.launch {
			_ = installer.LaunchApp(filepath.Join(installDir, "MusicFox.exe"))
		}
		os.Exit(0)
	}

	runWizardGUI(cli, exePath)
}

func runUninstall(cli cliConfig, exePath string) {
	if !cli.silent {
		if !installer.ConfirmMessageBox(
			"MusicFox 卸载",
			"确定要卸载 MusicFox 吗？\n\n您的个人设置、登录信息与歌单配置将继续保留在 %APPDATA%\\musicfox-gui。",
		) {
			os.Exit(0)
		}
	}

	absInstallDir, uninstallExe, runningFromUninstaller, resolveErr := installer.ResolveUninstallTarget(cli.installDir, exePath)
	err := installer.Uninstall(installer.UninstallOptions{
		InstallDir:      cli.installDir,
		StartMenuDir:    cli.startMenuDir,
		DesktopDir:      cli.desktopDir,
		RegisterWindows: !cli.noRegister,
		PurgeData:       cli.purgeData,
		DeferSelfDelete: true,
		SelfExePath:     exePath,
	})
	if err != nil {
		if cli.silent {
			fmt.Fprintf(os.Stderr, "uninstall failed: %v\n", err)
		} else {
			installer.InfoMessageBox("MusicFox 卸载失败", fmt.Sprintf("卸载过程中出现错误：\n%v", err), true)
		}
		os.Exit(1)
	}
	if !cli.silent {
		installer.InfoMessageBox("MusicFox 卸载", "MusicFox 已从您的计算机移除。", false)
	}
	if resolveErr == nil && runningFromUninstaller {
		_ = installer.ScheduleSelfDelete(uninstallExe, absInstallDir)
	}
	os.Exit(0)
}

type setupPalette struct {
	Bg       color.NRGBA
	Card     color.NRGBA
	InputBg  color.NRGBA
	Text     color.NRGBA
	Muted    color.NRGBA
	Accent   color.NRGBA
	AccentFg color.NRGBA
	Border   color.NRGBA
	Track    color.NRGBA
	Success  color.NRGBA
	Danger   color.NRGBA
}

func defaultSetupPalette() setupPalette {
	return setupPalette{
		Bg:       color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF},
		Card:     color.NRGBA{R: 0xF5, G: 0xF5, B: 0xF7, A: 0xFF},
		InputBg:  color.NRGBA{R: 0xF2, G: 0xF2, B: 0xF7, A: 0xFF},
		Text:     color.NRGBA{R: 0x1E, G: 0x1E, B: 0x20, A: 0xFF},
		Muted:    color.NRGBA{R: 0x6E, G: 0x6E, B: 0x73, A: 0xFF},
		Accent:   color.NRGBA{R: 0x33, G: 0x5E, B: 0xEA, A: 0xFF},
		AccentFg: color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF},
		Border:   color.NRGBA{R: 0x00, G: 0x00, B: 0x00, A: 28},
		Track:    color.NRGBA{R: 0xE5, G: 0xE7, B: 0xEB, A: 0xFF},
		Success:  color.NRGBA{R: 0x16, G: 0xA3, B: 0x4A, A: 0xFF},
		Danger:   color.NRGBA{R: 0xDC, G: 0x26, B: 0x26, A: 0xFF},
	}
}

type singleFontFace struct {
	ft *fontapi.Font
}

func (s singleFontFace) Face() *fontapi.Face {
	return fontapi.NewFace(s.ft)
}

func loadSingleWindowsFont() (font.Face, *os.File, bool) {
	winDir := os.Getenv("WINDIR")
	if winDir == "" {
		winDir = `C:\Windows`
	}
	candidates := []string{
		filepath.Join(winDir, "Fonts", "msyh.ttc"),
		filepath.Join(winDir, "Fonts", "msyhl.ttc"),
		filepath.Join(winDir, "Fonts", "simhei.ttf"),
		filepath.Join(winDir, "Fonts", "simsun.ttc"),
	}
	for _, p := range candidates {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		lds, err := ot.NewLoaders(f)
		if err != nil || len(lds) == 0 {
			_ = f.Close()
			continue
		}
		ft, err := fontapi.NewFont(lds[0])
		if err != nil || ft == nil {
			_ = f.Close()
			continue
		}
		// Keep f open for the process lifetime so lazy OpenType table reads never fail.
		return singleFontFace{ft: ft}, f, true
	}
	return nil, nil, false
}

func newSetupTheme() (*material.Theme, *os.File) {
	th := material.NewTheme()
	pal := defaultSetupPalette()
	th.Palette = material.Palette{
		Bg:         pal.Bg,
		Fg:         pal.Text,
		ContrastBg: pal.Accent,
		ContrastFg: pal.AccentFg,
	}
	th.TextSize = 14

	if face, fontFile, ok := loadSingleWindowsFont(); ok {
		var coll []font.FontFace
		for _, w := range []font.Weight{font.Normal, font.Medium, font.SemiBold, font.Bold} {
			coll = append(coll, font.FontFace{
				Font: font.Font{Typeface: "MusicFoxSetup", Weight: w},
				Face: face,
			})
		}
		th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(coll))
		th.Face = "MusicFoxSetup"
		runtime.GC()
		debug.FreeOSMemory()
		return th, fontFile
	}

	th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	th.Face = "Go"
	return th, nil
}

type wizardApp struct {
	win        *app.Window
	th         *material.Theme
	pal        setupPalette
	exePath    string
	noRegister bool

	dirEditor    widget.Editor
	btnBrowse    widget.Clickable
	btnCancel    widget.Clickable
	btnAction    widget.Clickable
	chkStartMenu   widget.Bool
	chkDesktop     widget.Bool
	chkSilentAdmin widget.Bool
	chkLaunch      widget.Bool

	browsing atomic.Bool

	mu           sync.Mutex
	pendingDir   string
	installing   bool
	done         bool
	installedDir string
	progressPct  int
	statusMsg    string
	errMsg       string
}

func runWizardGUI(cli cliConfig, exePath string) {
	th, fontFile := newSetupTheme()
	pal := defaultSetupPalette()

	initDir := cli.installDir
	if initDir == "" {
		initDir = installer.PreferredInstallDir()
	}

	go func() {
		w := new(app.Window)
		w.Option(
			app.Title("MusicFox 安装程序"),
			app.Size(unit.Dp(520), unit.Dp(416)),
			app.MinSize(unit.Dp(520), unit.Dp(416)),
			app.MaxSize(unit.Dp(520), unit.Dp(416)),
		)

		wa := &wizardApp{
			win:        w,
			th:         th,
			pal:        pal,
			exePath:    exePath,
			noRegister: cli.noRegister,
			statusMsg:  "选择安装目录后点击「立即安装」开始部署",
		}
		wa.dirEditor.SingleLine = true
		wa.dirEditor.SetText(initDir)
		wa.chkStartMenu.Value = true
		wa.chkDesktop.Value = true
		wa.chkSilentAdmin.Value = !cli.noSilentAdmin
		wa.chkLaunch.Value = true

		var ops op.Ops
		for {
			switch e := w.Event().(type) {
			case app.DestroyEvent:
				if fontFile != nil {
					_ = fontFile.Close()
				}
				os.Exit(0)
			case app.FrameEvent:
				gtx := app.NewContext(&ops, e)
				wa.layout(gtx)
				e.Frame(gtx.Ops)
			}
		}
	}()

	app.Main()
}

func (w *wizardApp) layout(gtx layout.Context) layout.Dimensions {
	w.mu.Lock()
	if w.pendingDir != "" {
		w.dirEditor.SetText(w.pendingDir)
		w.pendingDir = ""
	}
	installing := w.installing
	done := w.done
	installedDir := w.installedDir
	pct := w.progressPct
	statusMsg := w.statusMsg
	errMsg := w.errMsg
	w.mu.Unlock()

	if !installing && !done && w.btnBrowse.Clicked(gtx) {
		w.startBrowseFolder()
	}
	if !installing && !done && w.btnCancel.Clicked(gtx) {
		os.Exit(0)
	}
	if w.btnAction.Clicked(gtx) {
		if done {
			if w.chkLaunch.Value && installedDir != "" {
				_ = installer.LaunchApp(filepath.Join(installedDir, "MusicFox.exe"))
			}
			os.Exit(0)
		} else if !installing {
			w.startInstall()
		}
	}

	paint.FillShape(gtx.Ops, w.pal.Bg, clip.Rect{Max: gtx.Constraints.Max}.Op())

	return layout.UniformInset(unit.Dp(22)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return w.layoutHeader(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				cfgGtx := gtx
				if installing || done {
					cfgGtx = gtx.Disabled()
				}
				return w.layoutPathRow(cfgGtx)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(14)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				optGtx := gtx
				if installing || done {
					optGtx = gtx.Disabled()
				}
				return w.layoutOptions(optGtx)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Dimensions{Size: gtx.Constraints.Min}
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return w.layoutProgress(gtx, pct, statusMsg, errMsg, done)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(14)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return w.layoutFooter(gtx, installing, done)
			}),
		)
	})
}

func (w *wizardApp) layoutHeader(gtx layout.Context) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := material.Label(w.th, unit.Sp(18), "安装 MusicFox v"+strings.TrimLeft(config.AppVersion, "vV"))
			lbl.Font.Weight = font.Bold
			lbl.Color = w.pal.Text
			return lbl.Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := material.Label(w.th, unit.Sp(12.5), "零 WebView2 · 纯 Go 原生架构网易云音乐客户端与桌面歌词")
			lbl.Color = w.pal.Muted
			return lbl.Layout(gtx)
		}),
	)
}

func (w *wizardApp) layoutPathRow(gtx layout.Context) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := material.Label(w.th, unit.Sp(13), "安装位置")
			lbl.Font.Weight = font.SemiBold
			lbl.Color = w.pal.Text
			return lbl.Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return drawBox(gtx, gtx.Dp(6), w.pal.InputBg, w.pal.Border, 1, true, func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							ed := material.Editor(w.th, &w.dirEditor, "请输入安装目录")
							ed.TextSize = unit.Sp(13)
							ed.Color = w.pal.Text
							ed.HintColor = w.pal.Muted
							return ed.Layout(gtx)
						})
					})
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					btn := material.Button(w.th, &w.btnBrowse, "浏览...")
					btn.Background = w.pal.Card
					btn.Color = w.pal.Text
					btn.TextSize = unit.Sp(13)
					btn.CornerRadius = unit.Dp(6)
					btn.Inset = layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(8), Left: unit.Dp(14), Right: unit.Dp(14)}
					return btn.Layout(gtx)
				}),
			)
		}),
	)
}

func (w *wizardApp) layoutOptions(gtx layout.Context) layout.Dimensions {
	items := []struct {
		chk   *widget.Bool
		label string
	}{
		{&w.chkStartMenu, "创建开始菜单快捷方式 (推荐，支持系统媒体控制 SMTC)"},
		{&w.chkDesktop, "创建桌面快捷方式"},
		{&w.chkSilentAdmin, "注册无感提权服务 (推荐，免 UAC 弹窗支持游戏/全局快捷键)"},
		{&w.chkLaunch, "安装完成后立即启动 MusicFox"},
	}
	var children []layout.FlexChild
	for i, it := range items {
		item := it
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			cb := material.CheckBox(w.th, item.chk, item.label)
			cb.TextSize = unit.Sp(13)
			cb.Size = unit.Dp(20)
			cb.Color = w.pal.Text
			cb.IconColor = w.pal.Accent
			return cb.Layout(gtx)
		}))
		if i < len(items)-1 {
			children = append(children, layout.Rigid(layout.Spacer{Height: unit.Dp(2)}.Layout))
		}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

func (w *wizardApp) layoutProgress(gtx layout.Context, pct int, statusMsg, errMsg string, done bool) layout.Dimensions {
	text := statusMsg
	textColor := w.pal.Muted
	barColor := w.pal.Accent
	if errMsg != "" {
		text = "安装失败：" + errMsg
		textColor = w.pal.Danger
		barColor = w.pal.Danger
	} else if done {
		textColor = w.pal.Success
		barColor = w.pal.Success
	} else if pct > 0 {
		text = fmt.Sprintf("%s (%d%%)", statusMsg, pct)
		textColor = w.pal.Text
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := material.Label(w.th, unit.Sp(12.5), text)
			lbl.Color = textColor
			lbl.MaxLines = 2
			return lbl.Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return drawProgressBar(gtx, pct, w.pal.Track, barColor)
		}),
	)
}

func (w *wizardApp) layoutFooter(gtx layout.Context, installing, done bool) layout.Dimensions {
	actionLabel := "立即安装"
	if done {
		actionLabel = "完成"
	} else if installing {
		actionLabel = "正在安装..."
	}

	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Dimensions{Size: image.Point{X: gtx.Constraints.Max.X}}
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if installing || done {
				return layout.Dimensions{}
			}
			btn := material.Button(w.th, &w.btnCancel, "取消")
			btn.Background = w.pal.Card
			btn.Color = w.pal.Text
			btn.TextSize = unit.Sp(13)
			btn.CornerRadius = unit.Dp(6)
			btn.Inset = layout.Inset{Top: unit.Dp(9), Bottom: unit.Dp(9), Left: unit.Dp(18), Right: unit.Dp(18)}
			return layout.Inset{Right: unit.Dp(10)}.Layout(gtx, btn.Layout)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			btnGtx := gtx
			bg := w.pal.Accent
			if installing {
				btnGtx = gtx.Disabled()
				bg = color.NRGBA{R: w.pal.Accent.R, G: w.pal.Accent.G, B: w.pal.Accent.B, A: 140}
			}
			btn := material.Button(w.th, &w.btnAction, actionLabel)
			btn.Background = bg
			btn.Color = w.pal.AccentFg
			btn.TextSize = unit.Sp(13)
			btn.Font.Weight = font.Medium
			btn.CornerRadius = unit.Dp(6)
			btn.Inset = layout.Inset{Top: unit.Dp(9), Bottom: unit.Dp(9), Left: unit.Dp(22), Right: unit.Dp(22)}
			return btn.Layout(btnGtx)
		}),
	)
}

func (w *wizardApp) startBrowseFolder() {
	if !w.browsing.CompareAndSwap(false, true) {
		return
	}
	cur := strings.TrimSpace(w.dirEditor.Text())
	go func() {
		defer w.browsing.Store(false)
		chosen, ok := installer.BrowseInstallDir("选择 MusicFox 安装目录", cur)
		if !ok || chosen == "" {
			return
		}
		w.mu.Lock()
		w.pendingDir = chosen
		w.mu.Unlock()
		w.win.Invalidate()
	}()
}

func (w *wizardApp) startInstall() {
	dir := strings.TrimSpace(w.dirEditor.Text())
	if dir == "" {
		w.mu.Lock()
		w.errMsg = "请先指定有效的安装路径"
		w.mu.Unlock()
		w.win.Invalidate()
		return
	}

	opts := installer.InstallOptions{
		InstallDir:          dir,
		SetupExePath:        w.exePath,
		PayloadZip:          payloadZip,
		CreateStartMenu:     w.chkStartMenu.Value,
		CreateDesktop:       w.chkDesktop.Value,
		RegisterWindows:     !w.noRegister,
		RegisterSilentAdmin: w.chkSilentAdmin.Value,
		OnProgress: func(pct int, msg string) {
			w.mu.Lock()
			w.progressPct = pct
			w.statusMsg = msg
			w.mu.Unlock()
			w.win.Invalidate()
		},
	}

	w.mu.Lock()
	w.installing = true
	w.done = false
	w.errMsg = ""
	w.progressPct = 2
	w.statusMsg = "正在初始化安装..."
	w.mu.Unlock()
	w.win.Invalidate()

	go func() {
		err := installer.Install(opts)
		w.mu.Lock()
		w.installing = false
		if err != nil {
			w.errMsg = err.Error()
		} else {
			w.done = true
			w.installedDir = dir
			w.progressPct = 100
			w.statusMsg = "安装完成！点击「完成」退出安装向导。"
		}
		w.mu.Unlock()
		w.win.Invalidate()
	}()
}

func drawBox(gtx layout.Context, radius int, bg, border color.NRGBA, borderW float32, fullWidth bool, content layout.Widget) layout.Dimensions {
	c := gtx
	c.Constraints.Min = image.Point{}
	if fullWidth {
		c.Constraints.Min.X = gtx.Constraints.Max.X
	}
	macro := op.Record(c.Ops)
	dims := content(c)
	call := macro.Stop()
	if fullWidth && dims.Size.X < gtx.Constraints.Max.X {
		dims.Size.X = gtx.Constraints.Max.X
	}
	if bg.A > 0 {
		fillRoundRect(gtx.Ops, dims.Size, radius, bg)
	}
	if border.A > 0 && borderW > 0 {
		strokeRoundRect(gtx.Ops, dims.Size, radius, borderW, border)
	}
	call.Add(gtx.Ops)
	return dims
}

func drawProgressBar(gtx layout.Context, pct int, track, fill color.NRGBA) layout.Dimensions {
	w := gtx.Constraints.Max.X
	h := gtx.Dp(unit.Dp(8))
	if w <= 0 || h <= 0 {
		return layout.Dimensions{}
	}
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	sz := image.Point{X: w, Y: h}
	fillRoundRect(gtx.Ops, sz, h/2, track)
	if pct > 0 {
		fw := w * pct / 100
		if fw < h {
			fw = h
		}
		fillRoundRect(gtx.Ops, image.Point{X: fw, Y: h}, h/2, fill)
	}
	return layout.Dimensions{Size: sz}
}

func fillRoundRect(ops *op.Ops, sz image.Point, radius int, c color.NRGBA) {
	if sz.X <= 0 || sz.Y <= 0 {
		return
	}
	r := clampRadius(sz, radius)
	rr := clip.UniformRRect(image.Rectangle{Max: sz}, r)
	paint.FillShape(ops, c, rr.Op(ops))
}

func strokeRoundRect(ops *op.Ops, sz image.Point, radius int, width float32, c color.NRGBA) {
	if sz.X <= 0 || sz.Y <= 0 {
		return
	}
	r := clampRadius(sz, radius)
	rr := clip.UniformRRect(image.Rectangle{Max: sz}, r)
	st := clip.Stroke{
		Path:  rr.Path(ops),
		Width: width,
	}
	paint.FillShape(ops, c, st.Op())
}

func clampRadius(sz image.Point, r int) int {
	if r > sz.X/2 {
		r = sz.X / 2
	}
	if r > sz.Y/2 {
		r = sz.Y / 2
	}
	if r < 0 {
		r = 0
	}
	return r
}
