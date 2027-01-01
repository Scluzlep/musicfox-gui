//go:build darwin && !ios

package darwin

type ActionCallbacks struct {
	OnPlay            func()
	OnPause           func()
	OnSeek            func(posMs int64)
	OnToggle          func()
	OnNext            func()
	OnPrev            func()
	OnLike            func()
	OnToggleEnabled   func()
	OnToggleMenuBar   func()
	OnToggleLock      func()
	OnToggleDouble    func()
	OnToggleTriple    func()
	OnResetTopEdge    func()
	OnOpenUI          func()
	OnOpenSettings    func()
	OnQuit            func()
	OnPositionSaved   func(x, y, width int, fontSize float32)
	OnSetVolume       func(float64)
	OnSetPlayMode     func(string)
	OnSetMiniMode     func(bool)
	OnCloseMiniToTray func()
	OnPlayQueueIndex  func(int)
	OnMiniPosSaved    func(x, y int)
}

type OverlayState struct {
	LineStartMs    int64
	LineElapsedMs  int64
	LineDurationMs int64
	Line1          string
	Line2          string
	SweepRatio     float64
	Locked         bool
	DoubleLine     bool
	Playing        bool
}

type MiniTrackItem struct {
	ID     int64
	Name   string
	Artist string
}

type ShellState struct {
	TrackID    int64
	TrackName  string
	Artist     string
	Album      string
	PicURL     string
	Liked      bool
	Playing    bool
	Volume     float64
	PlayMode   string
	MiniMode   bool
	Queue      []MiniTrackItem
	QueueIndex int
	PositionMs int64
	DurationMs int64
}

type AudioDeviceInfo struct {
	ID        string
	Name      string
	IsDefault bool
}
