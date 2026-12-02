//go:build !windows && !android

package player

func newAudioSink(deviceID string, enhancements bool) (audioSink, error) {
	return newSpeakerSink(deviceID, enhancements)
}
