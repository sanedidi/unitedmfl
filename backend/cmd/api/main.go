// Command api runs the United MFL backend.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/sanedidi/unitedmfl/backend/internal/api"
	"github.com/sanedidi/unitedmfl/backend/internal/config"
	"github.com/sanedidi/unitedmfl/backend/internal/db"
	"github.com/sanedidi/unitedmfl/backend/internal/tgbot"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))
	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	conn, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := db.Migrate(ctx, conn); err != nil {
		return err
	}
	if err := api.EnsureAdmin(ctx, conn, cfg.AdminName, cfg.AdminEmail, cfg.AdminPassword); err != nil {
		return err
	}

	server := api.New(conn, cfg)
	server.ResetStaleAIJobs(ctx)
	// dresses players in their team kit (AI service), two at a time
	server.StartKitWorker(ctx)
	// league kit: teams without a kit of their own get the league master (no-op while it is off)
	go server.LeagueKitSync()
	// copy hero images from the old site into /uploads (no-op once done), then
	// turn images uploaded before WebP conversion into WebP (no-op once done)
	go func() {
		server.MirrorRemoteImages(ctx)
		server.ConvertLegacyImages(ctx)
	}()
	// Telegram stickers from team logos (no-op until connected in the admin)
	server.StartStickerWorker(ctx)
	// Wildberries: cards, photos, prices out; prices and WB-warehouse stocks back (no-op until connected)
	server.StartWBWorker(ctx)
	server.StartTicketWorker(ctx)
	// Instagram feed for /media (no-op until a token is connected in the admin)
	go server.RunInstagramSync(ctx)
	// site visitors: forget quiet tabs, daily totals, raw hits kept 90 days
	go server.RunVisitStats(ctx)
	// dashboard «Server holati»: CPU load, folder sizes, daily disk sample, SSL expiry
	go server.RunSystemSampler(ctx)

	handler := server.Routes()
	// Telegram Live-pult: runs inside the API and calls the same handlers in-process
	if cfg.TelegramToken != "" {
		bot := tgbot.New(tgbot.Options{Token: cfg.TelegramToken, APIURL: cfg.TelegramAPIURL, DB: conn, Tokens: server.Tokens, Roles: server.Roles, API: handler})
		// Secret cards and the red ball: the bot tells operators what to do
		server.OnSignal = func(sig api.MatchSignal) { bot.Notify(ctx, sig.MatchID, sig.Half, sig.Kind) }
		server.SetBot("live", bot)
		server.StaffNotice = bot.NotifyStaff
		go bot.Run(ctx)
	} else {
		slog.Info("telegram bot disabled: TELEGRAM_BOT_TOKEN is empty")
	}
	// match rules: the clock stops at the Secret card minute, Live-pult signals
	// (started after OnSignal is set)
	go server.RunMatchRules(ctx)
	// Media reja: a separate bot for team managers and moderators
	if cfg.MediaBotToken != "" {
		if cfg.MediaBotToken == cfg.TelegramToken {
			slog.Error("media bot disabled: TELEGRAM_MEDIA_BOT_TOKEN must be another bot than TELEGRAM_BOT_TOKEN")
		} else {
			mbot := tgbot.New(tgbot.Options{Mode: tgbot.ModeMedia, Token: cfg.MediaBotToken, APIURL: cfg.TelegramAPIURL, DB: conn, Tokens: server.Tokens, Roles: server.Roles, API: handler,
				ImagesDir: filepath.Join(cfg.UploadDir, "images"), PublicBaseURL: cfg.PublicBaseURL})
			server.SetBot("media", mbot)
			go mbot.Run(ctx)
		}
	} else {
		slog.Info("media bot disabled: TELEGRAM_MEDIA_BOT_TOKEN is empty")
	}

	// Ijtimoiy tarmoqlar: scheduled posts to Instagram, YouTube, TikTok (no-op until accounts are connected)
	// started after StaffNotice is set
	server.StartSocialWorker(ctx)

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		IdleTimeout:       120 * time.Second,
		// no WriteTimeout: Server-Sent Events keep connections open
	}
	errCh := make(chan error, 1)
	go func() {
		slog.Info("listening", "addr", cfg.Addr, "env", cfg.Env)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()
	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	slog.Info("shutting down")
	return srv.Shutdown(shutdownCtx)
}
