package runner

import (
	"testing"
	"time"

	"github.com/apkatsikas/subcordant/interfaces"
	"github.com/apkatsikas/subcordant/playlist"
)

type leaveRecorder struct {
	interfaces.IDiscordClient
	left chan struct{}
}

func (l leaveRecorder) LeaveVoiceSession() { l.left <- struct{}{} }

// A timer left running after Reset can no longer be cancelled by new playback,
// so it would disconnect the bot in the middle of a track.
func TestResetStopsIdleDisconnectTimer(t *testing.T) {
	discord := leaveRecorder{left: make(chan struct{}, 1)}
	sr := &SubcordantRunner{
		discordClient:   discord,
		PlaylistService: &playlist.PlaylistService{},
	}

	sr.startIdleDisconnectTimer(50 * time.Millisecond)
	sr.Reset()

	select {
	case <-discord.left:
		t.Fatal("idle timer disconnected the bot after Reset")
	case <-time.After(250 * time.Millisecond):
	}
}

func TestIdleDisconnectTimerDisconnects(t *testing.T) {
	discord := leaveRecorder{left: make(chan struct{}, 1)}
	sr := &SubcordantRunner{
		discordClient:   discord,
		PlaylistService: &playlist.PlaylistService{},
	}

	sr.startIdleDisconnectTimer(10 * time.Millisecond)

	select {
	case <-discord.left:
	case <-time.After(2 * time.Second):
		t.Fatal("idle timer did not disconnect the bot")
	}
}
