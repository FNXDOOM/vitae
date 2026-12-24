package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/api"
	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/config"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

func main() {
	if err := run(); err != nil {
		slog.Error("backend stopped", "error", safeErrorMessage(err))
		os.Exit(1)
	}
}

func run() (err error) {
	configuration, err := config.FromEnv()
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}
	authenticator, err := auth.New(configuration.Secret, configuration.PasswordHash)
	if err != nil {
		return fmt.Errorf("initialize authentication: %w", err)
	}
	startupContext, cancelStartup := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancelStartup()
	database, err := store.Open(startupContext, configuration.DatabaseURL)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer func() {
		if closeErr := database.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close database: %w", closeErr))
		}
	}()
	if err := database.Migrate(startupContext, time.Now().UTC()); err != nil {
		return fmt.Errorf("migrate database: %w", err)
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	application, err := api.New(database, authenticator, configuration, logger)
	if err != nil {
		return fmt.Errorf("initialize api: %w", err)
	}
	httpServer := &http.Server{
		Addr:              configuration.Addr,
		Handler:           application,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}
	signalContext, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	serverErrors := make(chan error, 1)
	go func() {
		logger.Info("backend listening", "addr", configuration.Addr)
		serverErrors <- httpServer.ListenAndServe()
	}()
	select {
	case serveErr := <-serverErrors:
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			return fmt.Errorf("serve http: %w", serveErr)
		}
		return nil
	case <-signalContext.Done():
		logger.Info("shutdown started")
		shutdownContext, cancelShutdown := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancelShutdown()
		if shutdownErr := httpServer.Shutdown(shutdownContext); shutdownErr != nil {
			closeErr := httpServer.Close()
			return errors.Join(
				fmt.Errorf("shut down http: %w", shutdownErr),
				closeErr,
			)
		}
		select {
		case serveErr := <-serverErrors:
			if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
				return fmt.Errorf("serve http: %w", serveErr)
			}
			return nil
		case <-shutdownContext.Done():
			return fmt.Errorf("wait for http shutdown: %w", shutdownContext.Err())
		}
	}
}

func safeErrorMessage(err error) string {
	values := []string{
		os.Getenv("DATABASE_URL"),
		os.Getenv("DOSSIER_SECRET"),
		os.Getenv("DOSSIER_PASSWORD"),
	}
	replacements := make([]string, 0, len(values)*4)
	for _, value := range values {
		if len(value) < 3 {
			continue
		}
		replacements = append(
			replacements,
			value,
			"[redacted]",
			url.QueryEscape(value),
			"[redacted]",
		)
	}
	if len(replacements) == 0 {
		return err.Error()
	}
	return strings.NewReplacer(replacements...).Replace(err.Error())
}
