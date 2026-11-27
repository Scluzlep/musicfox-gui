package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Scluzlep/musicfox-gui/internal/protocol"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		return
	}

	client, err := protocol.NewClientFromDaemonFile()
	if err != nil {
		fmt.Fprintf(os.Stderr, "未找到运行中的 musicfox-core 后台进程 (%v)\n", err)
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := client.Ping(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "无法连接 musicfox-core (%v)\n", err)
		os.Exit(1)
	}

	cmd := strings.ToLower(os.Args[1])
	switch cmd {
	case "play", "pause", "toggle", "next", "prev", "like", "quit":
		must(client.Control(ctx, protocol.ControlRequest{Action: cmd}))
	case "lock":
		v := true
		must(client.Control(ctx, protocol.ControlRequest{Action: "lyric_lock", Locked: &v}))
	case "unlock":
		v := false
		must(client.Control(ctx, protocol.ControlRequest{Action: "lyric_lock", Locked: &v}))
	case "line-mode":
		must(client.Control(ctx, protocol.ControlRequest{Action: "lyric_double_line"}))
	case "triple-click":
		must(client.Control(ctx, protocol.ControlRequest{Action: "lyric_triple_click"}))
	case "reset-top":
		must(client.Control(ctx, protocol.ControlRequest{Action: "lyric_reset_top"}))
	case "open-ui":
		must(client.Control(ctx, protocol.ControlRequest{Action: "open_ui"}))
	case "show":
		v := true
		must(client.Control(ctx, protocol.ControlRequest{Action: "lyric_enabled", Enabled: &v}))
	case "hide":
		v := false
		must(client.Control(ctx, protocol.ControlRequest{Action: "lyric_enabled", Enabled: &v}))
	case "theme":
		if len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "用法: musicfox-ctl theme <light|dark>")
			os.Exit(1)
		}
		must(client.Control(ctx, protocol.ControlRequest{Action: "set_theme", Theme: strings.ToLower(os.Args[2])}))
	case "proxy":
		if len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "用法: musicfox-ctl proxy <direct|system>")
			os.Exit(1)
		}
		must(client.Control(ctx, protocol.ControlRequest{Action: "set_proxy_mode", ProxyMode: strings.ToLower(os.Args[2])}))
	case "clear-queue":
		must(client.Control(ctx, protocol.ControlRequest{Action: "clear_queue"}))
	case "recommend":
		tracks, err := client.RecommendSongs(ctx)
		must(err)
		for i, t := range tracks {
			fmt.Printf("%2d. [%d] %s - %s (%s)\n", i+1, t.ID, t.Name, t.Artist, t.Album)
		}
	case "fm":
		tracks, err := client.PersonalFM(ctx)
		must(err)
		for i, t := range tracks {
			fmt.Printf("%2d. [%d] %s - %s\n", i+1, t.ID, t.Name, t.Artist)
		}
	case "offset":
		if len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "用法: musicfox-ctl offset <毫秒，例如 -500 或 500>")
			os.Exit(1)
		}
		delta, err := strconv.ParseInt(os.Args[2], 10, 64)
		must(err)
		must(client.Control(ctx, protocol.ControlRequest{Action: "lyric_offset", DeltaMs: delta}))
	case "status":
		st, err := client.State(ctx)
		must(err)
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		must(enc.Encode(st))
	case "playlists":
		pls, err := client.Playlists(ctx)
		must(err)
		for _, p := range pls {
			fmt.Printf("[%d] %s (%d 首)\n", p.ID, p.Name, p.TrackCount)
		}
	case "cloud":
		res, err := client.Cloud(ctx, 100, 0)
		must(err)
		fmt.Printf("云盘共 %d 首 (显示前 %d 首):\n", res.Total, len(res.Tracks))
		for i, t := range res.Tracks {
			fmt.Printf("%3d. [%d] %s - %s\n", i+1, t.ID, t.Name, t.Artist)
		}
	case "play-cloud":
		res, err := client.Cloud(ctx, 200, 0)
		must(err)
		if len(res.Tracks) == 0 {
			fmt.Fprintln(os.Stderr, "云盘为空")
			os.Exit(1)
		}
		idx := 0
		if len(os.Args) >= 3 {
			if n, err := strconv.Atoi(os.Args[2]); err == nil && n > 0 && n <= len(res.Tracks) {
				idx = n - 1
			}
		}
		must(client.Control(ctx, protocol.ControlRequest{
			Action: "play_queue",
			Queue:  res.Tracks,
			Index:  idx,
		}))
	case "search":
		if len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "用法: musicfox-ctl search <关键词>")
			os.Exit(1)
		}
		q := strings.Join(os.Args[2:], " ")
		res, err := client.Search(ctx, q, 1, 20, 0)
		must(err)
		for i, t := range res.Songs {
			fmt.Printf("%2d. [%d] %s - %s (%s)\n", i+1, t.ID, t.Name, t.Artist, t.Album)
		}
	default:
		printUsage()
		os.Exit(1)
	}
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println(`musicfox-ctl - Musicfox GUI CLI 控制端
用法:
  musicfox-ctl toggle | play | pause | next | prev | like | quit
  musicfox-ctl show | hide | lock | unlock | reset-top | line-mode | triple-click | open-ui
  musicfox-ctl offset <delta_ms>
  musicfox-ctl theme <light|dark> | proxy <direct|system> | clear-queue
  musicfox-ctl status | playlists | recommend | fm | cloud | play-cloud [序号]
  musicfox-ctl search <关键词>`)
}
