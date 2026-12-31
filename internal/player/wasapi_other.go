//go:build !windows && !android && (!darwin || ios || !cgo)

package player

func newAudioSink(deviceID string, enhancements bool) (audioSink, error) {
	return newSpeakerSink(deviceID, enhancements)
}
