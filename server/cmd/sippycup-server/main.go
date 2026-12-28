package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/joho/godotenv"

	"main/api"
	"main/config"
	"main/database"
	"main/media"
	"main/media/turnserver"
	"main/version"
	"main/voip"
	"main/voipms"
)

func main() {
	// .env is optional: local dev only; systemd sets the real environment.
	_ = godotenv.Load()
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: logLevel()}))

	db, err := database.Connect(cfg.DBPath)
	if err != nil {
		log.Fatalf("connect db: %v", err)
	}

	// One SIP registration per number.
	var sips []*voip.Line
	var lines []*api.PhoneLine
	for _, lc := range cfg.Lines {
		s := voip.New(lc, logger.With("line", lc.DID))
		sips = append(sips, s)
		lines = append(lines, &api.PhoneLine{ID: lc.DID, Name: lc.Name, SIP: s})
	}
	a := api.New(db, cfg, lines, logger)
	for i, s := range sips {
		pl := lines[i]
		s.OnText = func(from, body, callID string) { a.TextReceived(pl.ID, from, body, callID) }
		s.OnCall = func(c *voip.Call) bool { return a.CallRinging(pl, c) }
	}
	a.Media, err = media.NewEngine(media.Config{
		RTPMin: cfg.Media.RTPMin, RTPMax: cfg.Media.RTPMax,
		WebRTCPort: cfg.Media.WebRTCPort,
		STUN:       cfg.Media.STUN, PublicIP: cfg.Media.PublicIP,
		RTPPublicPort: cfg.Media.RTPPublicPort, WebRTCPublicPort: cfg.Media.WebRTCPublicPort,
	}, logger)
	if err != nil {
		log.Fatalf("media: %v", err)
	}
	if p := cfg.Media.RTPPublicPort; p > 0 {
		logger.Info("call audio from VoIP.ms through a Super Matrix bridge", "public", fmt.Sprintf("%s:%d-%d", cfg.Media.PublicIP, p, p+cfg.Media.RTPMax-cfg.Media.RTPMin), "local", fmt.Sprintf("127.0.0.1:%d-%d", cfg.Media.RTPMin, cfg.Media.RTPMax))
	}
	if t := cfg.Media.TURN; t.On() {
		// Our own TURN relay, for apps whose network blocks UDP: plain TCP
		// behind the TLS bridge, relaying only to our audio port (loopback).
		ts, err := turnserver.Start(turnserver.Config{TCPAddr: t.Listen, PublicIP: cfg.Media.PublicIP, LocalIP: "127.0.0.1", Secret: t.Secret,
			PublicPort: cfg.Media.WebRTCPublicPort, LocalPort: a.Media.WebRTCPort()})
		if err != nil {
			log.Fatalf("turn: %v", err)
		}
		defer ts.Close()
		logger.Info("turn relay listening", "listen", t.Listen, "apps dial", fmt.Sprintf("turns:%s:%d", t.Host, t.Port))
	} else {
		logger.Info("no TURN relay (set SIPPYCUP_TURN_HOST): apps on networks that block UDP won't get call audio")
	}
	if cfg.VoIPms.APIOn() {
		client := voipms.New(cfg.VoIPms.APIUser, cfg.VoIPms.APIPassword)
		a.MMS, a.Voicemail = client, client
	} else {
		logger.Info("picture messages can't be sent, and no voicemail (set SIPPYCUP_API_USER and SIPPYCUP_API_PASSWORD)")
	}
	if !cfg.VoIPms.WebhookOn() {
		logger.Info("picture messages can't be received (set SIPPYCUP_WEBHOOK_SECRET and the DID's webhook)")
	}
	a.AdoptOldRows()
	a.EndStaleCalls()
	a.FinishRecordings()
	for _, s := range sips {
		s.OnState = func(voip.State) { a.LineStateChanged() }
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var sipWG sync.WaitGroup
	for i, s := range sips {
		sipWG.Add(1)
		go func() {
			defer sipWG.Done()
			if err := s.Run(ctx); err != nil {
				logger.Error("sip line stopped", "line", lines[i].ID, "error", err)
			}
		}()
	}
	if len(sips) == 0 {
		logger.Warn("no lines (set SIPPYCUP_SIP_USER, SIPPYCUP_SIP_PASSWORD and SIPPYCUP_DID; more numbers with SIPPYCUP_LINE2_…)")
	} else {
		logger.Info("lines", "count", len(sips))
	}

	go a.RunVoicemail(ctx)

	srv := &http.Server{Addr: cfg.HTTPAddr, Handler: a.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		logger.Info("sippy-cup listening", "addr", cfg.HTTPAddr, "version", version.Version)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()

	<-ctx.Done()
	a.HangupAll()
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdown)
	sipWG.Wait()
}

func logLevel() slog.Level {
	var l slog.Level
	if err := l.UnmarshalText([]byte(os.Getenv("SIPPYCUP_LOG_LEVEL"))); err != nil {
		return slog.LevelInfo
	}
	return l
}
