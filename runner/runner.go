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

// Gives the skipped track time to shut down before the next one starts.
// Without it, the two overlap and the old track can interfere with the new one.
var timeBetweenSkips = time.Millisecond * 3500

type SubcordantRunner struct {
	subsonicClient interfaces.ISubsonicClient
	discordClient  interfaces.IDiscordClient
	streamer       interfaces.IStreamer
	*playlist.PlaylistService
	playing    bool
	mu         sync.Mutex
	cancelPlay context.CancelFunc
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
	time.Sleep(timeBetweenSkips)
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
	if sr.checkAndSetPlayingMutex() {
		return types.AlreadyPlaying, nil
	}

	sr.cancelIdleDisconnectTimer() // Cancel any previous auto-disconnect timers
	defer sr.startIdleDisconnectTimer(time.Duration(sr.IdleDisconnectTimeout) * time.Minute)

	for {
		select {
		case <-ctx.Done():
			return types.PlaybackComplete, nil
		default:
		}
		sr.mu.Lock()
		// Set the cancel play function after any potential SubcordantRunner Reset functions are called
		// this way it cancels the previous function (ongoing playback) if needed
		// and we avoid overwriting it accidentally with the new value
		sr.cancelPlay = cancel
		if len(sr.PlaylistService.GetPlaylist()) == 0 {
			sr.playing = false
			sr.mu.Unlock()
			return types.PlaybackComplete, nil
		}

		trackId := sr.PlaylistService.GetPlaylist()[0]
		sr.mu.Unlock()
		sr.cancelIdleDisconnectTimer() // cancel after every track plays
		if err := sr.play(ctx, trackId); err != nil {
			sr.PlaylistService.FinishTrack()
			return types.Invalid, fmt.Errorf("playing track %s resulted in: %v", trackId, err)
		}
		sr.mu.Lock()
		sr.PlaylistService.FinishTrack()
		sr.mu.Unlock()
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

func (sr *SubcordantRunner) checkAndSetPlayingMutex() bool {
	sr.mu.Lock()
	defer sr.mu.Unlock()
	if sr.playing {
		return true
	}
	sr.playing = true
	return false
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
