//go:build (!darwin || ios || !cgo) && (!linux || !cgo) && (!windows || !amd64)

package player

type stubBassAPI struct{}

func newNativeBassAPI() bassAPI { return stubBassAPI{} }

func (stubBassAPI) Load() error                                  { return errBassUnavailable }
func (stubBassAPI) Available() bool                              { return false }
func (stubBassAPI) HasFLACPlugin() bool                          { return false }
func (stubBassAPI) Close()                                       {}
func (stubBassAPI) InitDevice(int, uint32) (int, error)          { return 0, errBassUnavailable }
func (stubBassAPI) FreeDevice(int)                               {}
func (stubBassAPI) SetDevice(int) error                          { return errBassUnavailable }
func (stubBassAPI) GetDeviceInfo(uint32) (bassDeviceInfo, bool)  { return bassDeviceInfo{}, false }
func (stubBassAPI) CreateFileStream(int, string, uint64, uint64, uint32) (uint32, error) {
	return 0, errBassUnavailable
}
func (stubBassAPI) CreateProgressiveStream(int, *progressiveFile, uint64, uint32) (uint32, func(), func(), error) {
	return 0, nil, nil, errBassUnavailable
}
func (stubBassAPI) StreamFree(uint32)                                 {}
func (stubBassAPI) ChannelPlay(uint32, bool) error                    { return errBassUnavailable }
func (stubBassAPI) ChannelPause(uint32) error                         { return errBassUnavailable }
func (stubBassAPI) ChannelStop(uint32) error                          { return errBassUnavailable }
func (stubBassAPI) ChannelIsActive(uint32) uint32                     { return bassActiveStopped }
func (stubBassAPI) ChannelGetInfo(uint32) (bassChannelInfo, error)    { return bassChannelInfo{}, errBassUnavailable }
func (stubBassAPI) ChannelGetLength(uint32) (uint64, error)           { return 0, errBassUnavailable }
func (stubBassAPI) ChannelGetPosition(uint32) (uint64, error)         { return 0, errBassUnavailable }
func (stubBassAPI) ChannelSetPosition(uint32, uint64, uint32) error   { return errBassUnavailable }
func (stubBassAPI) ChannelBytes2Seconds(uint32, uint64) float64       { return -1 }
func (stubBassAPI) ChannelSeconds2Bytes(uint32, float64) uint64       { return ^uint64(0) }
func (stubBassAPI) ChannelSetAttribute(uint32, uint32, float32) error { return errBassUnavailable }
func (stubBassAPI) ChannelGetAttribute(uint32, uint32) (float32, error) {
	return 0, errBassUnavailable
}
func (stubBassAPI) ChannelSetDevice(uint32, uint32) error             { return errBassUnavailable }
func (stubBassAPI) ChannelGetData(uint32, []byte) (int, error)        { return 0, errBassUnavailable }
func (stubBassAPI) AttachLoudness(uint32, bool, float64) (func(bool, float64), func()) {
	return func(bool, float64) {}, func() {}
}
func (stubBassAPI) SetSyncCallbacks(uint32, func(), func()) func() { return func() {} }
