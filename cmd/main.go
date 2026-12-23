package main

import (
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/apkatsikas/subcordant/discord"
	"github.com/apkatsikas/subcordant/runner"
	"github.com/apkatsikas/subcordant/streamer"
	"github.com/apkatsikas/subcordant/subsonic"
	flagutil "github.com/apkatsikas/subcordant/util/flag"
	"github.com/joho/godotenv"
)

func main() {
	godotenv.Load() // ignore errors if file does not exist

	fu := flagutil.Get()
	fu.Setup()
	if fu.Debug {
		slog.SetLogLoggerLevel(slog.LevelDebug)
	}

	runner := runner.SubcordantRunner{}
	err := runner.Init(&subsonic.SubsonicClient{}, &discord.DiscordClient{}, &streamer.Streamer{},
		fu.StreamFrom, fu.IdleDisconnectTimeout)
	if err != nil {
		slog.Error("failed to init runner", "error", err)
		os.Exit(1)
	}
	slog.Info("lets rock baby <3")
	s := make(chan os.Signal, 1)
	signal.Notify(s, syscall.SIGINT, syscall.SIGTERM, os.Interrupt)
	<-s
	runner.Shutdown()
	slog.Info("ty for jammin w/ me <3")
}
