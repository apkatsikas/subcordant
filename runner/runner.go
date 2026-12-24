package runner

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/apkatsikas/subcordant/interfaces"
	"github.com/apkatsikas/subcordant/playlist"
	"github.com/apkatsikas/subcordant/subsonic"
	"github.com/apkatsikas/subcordant/types"
	flagutil "github.com/apkatsikas/subcordant/util/flag"
	"github.com/disgoorg/snowflake/v2"
)

const defaultIdleTimeout = 5

type SubcordantRunner struct {
	subsonicClient interfaces.ISubsonicClient
	discordClient  interfaces.IDiscordClient
	streamer       interfaces.IStreamer
	*playlist.PlaylistService
	playing    bool
	mu         sync.Mutex
	cancelPlay context.CancelFunc
	loopDone   chan struct{} // closed when the most recent play loop has fully exited
	flagutil.StreamFrom
	flagutil.IdleDisconnectTimeout
	idleDisconnectCancel context.CancelFunc
}

func (sr *SubcordantRunner) Init(
	subsonicClient interfaces.ISubsonicClient, discordClient interfaces.IDiscordClient,
	streamer interfaces.IStreamer, streamFrom flagutil.StreamFrom,
	idleDisconnectTimeout flagutil.IdleDisconnectTimeout) error {
	sr.PlaylistService = &playlist.PlaylistService{}
	sr.subsonicClient = subsonicClient
	sr.discordClient = discordClient
	sr.streamer = streamer
	sr.StreamFrom = streamFrom

	sr.IdleDisconnectTimeout = defaultIdleTimeout
	if idleDisconnectTimeout > 0 {
		sr.IdleDisconnectTimeout = idleDisconnectTimeout
	}

	if err := sr.subsonicClient.Init(); err != nil {
		return err
	}

	if err := sr.discordClient.Init(sr); err != nil {
		return err
	}
	return nil
}

func (sr *SubcordantRunner) queue(subsonicId string) error {
	tracks, err := sr.subsonicClient.GetTracks(subsonicId)
	if err != nil {
		sr.discordClient.SendMessage(err.Error())
		return err
	}

	message := fmt.Sprintf("Queued tracks: %v", tracks.Name)
	sr.discordClient.SendMessage(message)

	for _, song := range tracks.Tracks {
		sr.PlaylistService.Add(subsonic.ToTrack(song))
	}
	return nil
}

func (sr *SubcordantRunner) queueAlbumFromQuery(query string) error {
	albumID, err := sr.subsonicClient.GetAlbumByName(query)
	if err != nil {
		sr.discordClient.SendMessage(err.Error())
		return err
	}

	return sr.queue(albumID.ID)
}

func (sr *SubcordantRunner) queueTrackFromAlbum(subsonicId string, trackNumber int) error {
	track, err := sr.subsonicClient.GetTrackFromAlbum(subsonicId, trackNumber)
	if err != nil {
		sr.discordClient.SendMessage(err.Error())
		return err
	}

	message := fmt.Sprintf("Queued track: %v", track.Title)
	sr.discordClient.SendMessage(message)

	sr.PlaylistService.Add(subsonic.ToTrack(track))
	return nil
}

func (sr *SubcordantRunner) queueTrackByName(query string) error {
	track, err := sr.subsonicClient.GetTrackByName(query)
	if err != nil {
		sr.discordClient.SendMessage(err.Error())
		return err
	}

	message := fmt.Sprintf("Queued track: %v", track.Title)
	sr.discordClient.SendMessage(message)

	sr.PlaylistService.Add(subsonic.ToTrack(track))
	return nil
}

func (sr *SubcordantRunner) Reset() {
	sr.mu.Lock()
	defer sr.mu.Unlock()
	sr.PlaylistService.Clear()
	if sr.cancelPlay != nil {
		sr.cancelPlay()
	}
	sr.playing = false
	if sr.idleDisconnectCancel != nil {
		sr.idleDisconnectCancel()
		sr.idleDisconnectCancel = nil
	}
}

func (sr *SubcordantRunner) Skip() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sr.mu.Lock()
	sr.FinishTrack()
	remaining := sr.GetPlaylist()
	sr.Clear()
	if sr.cancelPlay != nil {
		sr.cancelPlay()
	}
	sr.playing = false
	sr.mu.Unlock()
	for _, track := range remaining {
		sr.Add(track)
	}
	_, err := sr.playLooper(ctx, cancel)
	if err != nil {
		sr.discordClient.SendMessage(fmt.Sprintf("Got an error trying to play after skip %v", err))
	}
}

func (sr *SubcordantRunner) Disconnect() {
	sr.Reset()
	sr.discordClient.LeaveVoiceSession()
}

func (sr *SubcordantRunner) Shutdown() {
	sr.Disconnect()
	sr.discordClient.Shutdown()
}

func (sr *SubcordantRunner) playWithQueue(
	switchToChannel snowflake.ID,
	queueFn func() error,
) (types.PlaybackState, error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	switchToChannel, err := sr.discordClient.JoinVoiceChat(switchToChannel)
	if err != nil {
		sr.Reset()
		sr.discordClient.SendMessage(fmt.Sprintf("Could not join voice, error is %v", err))
		return types.Invalid, err
	}

	wantToSwitchChannels := switchToChannel != 0
	if wantToSwitchChannels {
		sr.Reset()
		if err := sr.discordClient.SwitchVoiceChannel(switchToChannel); err != nil {
			sr.Reset()
			sr.discordClient.SendMessage(fmt.Sprintf("Failed to switch channels, error is %v", err))
			return types.Invalid, err
		}
	}

	if err := queueFn(); err != nil {
		return types.Invalid, err
	}

	return sr.playLooper(ctx, cancel)
}

func (sr *SubcordantRunner) Play(subsonicId string, switchToChannel snowflake.ID) (types.PlaybackState, error) {
	return sr.playWithQueue(switchToChannel, func() error {
		return sr.queue(subsonicId)
	})
}

func (sr *SubcordantRunner) PlayTrackFromAlbum(subsonicId string, trackNumber int, switchToChannel snowflake.ID) (types.PlaybackState, error) {
	return sr.playWithQueue(switchToChannel, func() error {
		return sr.queueTrackFromAlbum(subsonicId, trackNumber)
	})
}

func (sr *SubcordantRunner) PlayAlbumByName(query string, switchToChannel snowflake.ID) (types.PlaybackState, error) {
	return sr.playWithQueue(switchToChannel, func() error {
		return sr.queueAlbumFromQuery(query)
	})
}

func (sr *SubcordantRunner) PlayTrackByName(query string, switchToChannel snowflake.ID) (types.PlaybackState, error) {
	return sr.playWithQueue(switchToChannel, func() error {
		return sr.queueTrackByName(query)
	})
}

func (sr *SubcordantRunner) playLooper(ctx context.Context, cancel context.CancelFunc) (types.PlaybackState, error) {
	previousDone, done, started := sr.startLoop(cancel)
	if !started {
		return types.AlreadyPlaying, nil
	}
	defer close(done)

	// A cancelled loop may still be cleaning up its track, let it finish first
	if previousDone != nil {
		<-previousDone
	}

	sr.cancelIdleDisconnectTimer() // Cancel any previous auto-disconnect timers
	defer sr.startIdleDisconnectTimer(time.Duration(sr.IdleDisconnectTimeout) * time.Minute)

	for {
		sr.mu.Lock()
		if ctx.Err() != nil {
			sr.mu.Unlock()
			return types.PlaybackComplete, nil
		}
		if len(sr.PlaylistService.GetPlaylist()) == 0 {
			sr.playing = false
			sr.mu.Unlock()
			return types.PlaybackComplete, nil
		}

		trackId := sr.PlaylistService.GetPlaylist()[0]
		sr.mu.Unlock()
		sr.cancelIdleDisconnectTimer() // cancel after every track plays
		err := sr.play(ctx, trackId)

		sr.mu.Lock()
		if ctx.Err() != nil {
			// Whoever cancelled us has already updated the playlist, so leave it alone
			sr.mu.Unlock()
			return types.PlaybackComplete, nil
		}
		sr.PlaylistService.FinishTrack()
		sr.mu.Unlock()
		if err != nil {
			return types.Invalid, fmt.Errorf("playing track %s resulted in: %v", trackId, err)
		}
	}
}

func (sr *SubcordantRunner) startIdleDisconnectTimer(duration time.Duration) {
	ctx, cancel := context.WithCancel(context.Background())

	sr.mu.Lock()
	if sr.idleDisconnectCancel != nil {
		sr.idleDisconnectCancel() // Cancel any previous timer
	}
	sr.idleDisconnectCancel = cancel
	sr.mu.Unlock()

	go func() {
		select {
		case <-ctx.Done():
			return // Timer canceled
		case <-time.After(duration):
			sr.Disconnect()
		}
	}()
}

func (sr *SubcordantRunner) cancelIdleDisconnectTimer() {
	sr.mu.Lock()
	if sr.idleDisconnectCancel != nil {
		sr.idleDisconnectCancel()
		sr.idleDisconnectCancel = nil
	}
	sr.mu.Unlock()
}

// startLoop claims playback for a new play loop, returning started=false if one is already active.
// cancelPlay is set here, after any Reset or Skip has cancelled the previous loop,
// so that a loop can be cancelled even while it waits for the previous one to exit.
func (sr *SubcordantRunner) startLoop(cancel context.CancelFunc) (previousDone, done chan struct{}, started bool) {
	sr.mu.Lock()
	defer sr.mu.Unlock()
	if sr.playing {
		return nil, nil, false
	}
	sr.playing = true
	sr.cancelPlay = cancel
	previousDone = sr.loopDone
	done = make(chan struct{})
	sr.loopDone = done
	return previousDone, done, true
}

func (sr *SubcordantRunner) play(context context.Context, track types.Track) error {
	if sr.StreamFrom == flagutil.StreamFromFile {
		if err := sr.streamer.PrepStreamFromFile(track.Path); err != nil {
			return err
		}
		return sr.streamer.Stream(context, sr.discordClient.SetFrameProvider)
	}

	streamUrl, err := sr.subsonicClient.StreamUrl(track.ID)
	if err != nil {
		return err
	}

	if err := sr.streamer.PrepStreamFromStream(streamUrl); err != nil {
		return err
	}
	return sr.streamer.Stream(context, sr.discordClient.SetFrameProvider)
}
