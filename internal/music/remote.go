package music

import "strings"

// RemoteTrackPrefix marks a track id that lives on the household music server
// and is streamed through Flo's proxy. Station ids never carry it, so one
// signed-token scheme covers playback without ambiguous resolution.
const RemoteTrackPrefix = "navidrome:"

// RemoteTrackID renders the Flo-facing id of a remote song.
func RemoteTrackID(songID string) string {
	return RemoteTrackPrefix + songID
}

// ParseRemoteTrackID splits a Flo-facing remote id. ok is false for ids that do not name a remote track.
func ParseRemoteTrackID(trackID string) (string, bool) {
	if !strings.HasPrefix(trackID, RemoteTrackPrefix) {
		return "", false
	}
	songID := strings.TrimSpace(strings.TrimPrefix(trackID, RemoteTrackPrefix))
	if songID == "" {
		return "", false
	}
	return songID, true
}
