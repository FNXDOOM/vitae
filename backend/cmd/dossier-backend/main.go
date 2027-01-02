package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/ai"
	"github.com/FNXDOOM/vitae/backend/internal/api"
	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/config"
	"github.com/FNXDOOM/vitae/backend/internal/jobs"
	"github.com/FNXDOOM/vitae/backend/internal/jobsearch"
	"github.com/FNXDOOM/vitae/backend/internal/pdf"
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
	if len(os.Args) > 1 {
		if len(os.Args) == 2 && os.Args[1] == "hash-password" {
			return hashPassword()
		}
		if len(os.Args) != 2 || os.Args[1] != "init-db" {
			return errors.New("usage: dossier-backend [init-db|hash-password]")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		db, openErr := store.Open(ctx, os.Getenv("DATABASE_URL"))
		if openErr != nil {
			return openErr
		}
		defer func() { err = errors.Join(err, db.Close()) }()
		if err := db.Bootstrap(ctx, time.Now().UTC()); err != nil {
			return err
		}
		slog.Info("initialized empty Vitae database")
		return nil
	}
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
	if configuration.Standalone {
		if err := database.CheckStandaloneSchema(startupContext); err != nil {
			return err
		}
		if configuration.WebDocumentAI {
			database = database.WithWebDocumentAI(authenticator.Fingerprint())
		}
		if configuration.EmailRefinement {
			database = database.WithEmailRefinement()
		}
		if configuration.EmailWriting {
			database = database.WithEmailWriting()
		}
		if configuration.Requirements && !configuration.IndependentDocumentAI {
			database = database.WithRequirements(nil)
		}
		if configuration.MessageWriting {
			database = database.WithMessageWriting()
		}
		if configuration.InterviewPreparation {
			database = database.WithInterviewPreparation()
		}
		if configuration.DocumentSetRefinement {
			database = database.WithDocumentSetRefinement()
		}
	}
	if err := database.Migrate(startupContext, time.Now().UTC()); err != nil {
		return fmt.Errorf("migrate database: %w", err)
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	// Stop dispatch at the start of shutdown, including while HTTP requests
	// drain. Workers still own their bounded outcome recording and lease release.
	signalContext, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var options []api.Option
	if configuration.NotificationDelivery {
		options = append(options, api.WithNotificationDelivery(signalContext))
	}
	if configuration.PDFChromium != "" {
		renderer, renderErr := pdf.NewChromium(configuration.PDFChromium, 25*time.Second)
		if renderErr != nil {
			return fmt.Errorf("initialize PDF renderer: %w", renderErr)
		}
		options = append(options, api.WithPDFHTMLRenderer(renderer.Render))
	}
	var worker *jobs.UnitWorker
	translate := configuration.IndependentProfileTranslation && configuration.ProfileManagement
	score := configuration.GoScoreWorker && configuration.Positions && configuration.PositionScore
	generationTasks := configuration.DocumentRegeneration || configuration.IndependentDocumentAI || translate
	if configuration.Standalone && (generationTasks || score) {
		factory, factoryErr := ai.NewUnitFactory(database, configuration.Secret, configuration.Version)
		if factoryErr != nil {
			return fmt.Errorf("initialize unit generation: %w", factoryErr)
		}
		concurrency := 3
		if generationTasks {
			provider, providerErr := factory.Ready(startupContext)
			if providerErr != nil {
				return fmt.Errorf("configure unit generation: %w", providerErr)
			}
			if provider.Kind == ai.Local || provider.Kind == ai.LMStudio {
				concurrency = 1
			}
		}
		if score || configuration.Requirements && configuration.IndependentDocumentAI {
			selection, scoreErr := factory.ScoringConfig(startupContext)
			if scoreErr != nil {
				return fmt.Errorf("configure scoring: %w", scoreErr)
			}
			if selection.Scorer != "AI" {
				return fmt.Errorf("independent scoring currently requires the AI scorer")
			}
			if selection.Provider.Kind == ai.Local || selection.Provider.Kind == ai.LMStudio {
				concurrency = 1
			}
		}
		if configuration.Requirements && configuration.IndependentDocumentAI {
			database = database.WithRequirements(factory.RequirementScorerReady)
		}
		worker, err = jobs.NewUnitWorker(database, factory.Generate, concurrency, time.Second)
		if err != nil {
			return fmt.Errorf("initialize shared generation worker: %w", err)
		}
		if configuration.IndependentDocumentAI {
			factory.TargetedRefinement = configuration.TargetedRefinement
			factory.DocumentQuestions = configuration.DocumentQuestions
			if err := worker.EnableDocumentGeneration(factory.GenerateDocument); err != nil {
				return fmt.Errorf("initialize document generation: %w", err)
			}
		}
		if translate {
			if err := worker.EnableProfileTranslation(factory.TranslateProfile); err != nil {
				return fmt.Errorf("initialize profile translation: %w", err)
			}
		}
		if score {
			if err := worker.EnableMobileScoring(factory.ScoreMobilePosition); err != nil {
				return fmt.Errorf("initialize mobile position scoring: %w", err)
			}
		}
		options = append(options, api.WithUnitWorker(signalContext, worker))
		defer func() {
			shutdown, cancel := context.WithTimeout(context.Background(), 16*time.Second)
			defer cancel()
			if stopErr := worker.Stop(shutdown); stopErr != nil {
				err = errors.Join(fmt.Errorf("stop unit worker: %w", stopErr), err)
			}
		}()
	}
	database.ConfigureJobSearch(os.Getenv)
	if configuration.GoPortalWorker && configuration.Positions && configuration.PositionSearch {
		base, baseErr := jobsearch.FreehireBase(os.Getenv)
		if baseErr != nil {
			return fmt.Errorf("configure standalone portal: %w", baseErr)
		}
		client, clientErr := jobsearch.NewFreehire(base)
		if clientErr != nil {
			return fmt.Errorf("configure standalone portal: %w", clientErr)
		}
		portal, portalErr := jobs.NewPortalWorker(database, client)
		if portalErr != nil {
			return fmt.Errorf("initialize standalone portal worker: %w", portalErr)
		}
		options = append(options, api.WithPortalWorker(signalContext, portal))
		defer func() {
			ctx, cancel := context.WithTimeout(context.Background(), 16*time.Second)
			defer cancel()
			if stopErr := portal.Stop(ctx); stopErr != nil {
				err = errors.Join(fmt.Errorf("stop portal worker: %w", stopErr), err)
			}
		}()
	}
	// Validate HTTPS and own the listening socket before starting recovery or
	// dispatch. An invalid certificate or occupied port must leave jobs alone.
	var tlsConfig *tls.Config
	if configuration.TLSCert != "" {
		cert, loadErr := tls.LoadX509KeyPair(configuration.TLSCert, configuration.TLSKey)
		if loadErr != nil {
			return fmt.Errorf("load TLS certificate: %w", loadErr)
		}
		if err := checkCertificateDates(cert, time.Now()); err != nil {
			return err
		}
		tlsConfig = &tls.Config{Certificates: []tls.Certificate{cert}}
	}
	listener, err := net.Listen("tcp", configuration.Addr)
	if err != nil {
		return fmt.Errorf("bind http: %w", err)
	}
	defer listener.Close()
	application, err := api.New(database, authenticator, configuration, logger, options...)
	if err != nil {
		return fmt.Errorf("initialize api: %w", err)
	}
	httpServer := &http.Server{
		Addr:              configuration.Addr,
		TLSConfig:         tlsConfig,
		Handler:           application,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}
	if configuration.NotificationDelivery {
		defer func() {
			shutdown, cancel := context.WithTimeout(context.Background(), 22*time.Second)
			defer cancel()
			if stopErr := application.StopNotificationDelivery(shutdown); stopErr != nil {
				err = errors.Join(err, fmt.Errorf("stop notification delivery: %w", stopErr))
			}
		}()
	}
	if configuration.NotificationReminders {
		stop := startReminders(signalContext, database.QueueDailyReminders, logger, time.Minute, 10*time.Minute)
		defer stop()
	}
	if configuration.NotificationRetention {
		stop := startRetention(signalContext, database.SweepNotificationHistory, "", logger, time.Minute)
		defer stop()
	}
	if configuration.Retention {
		stopRetention := startRetention(signalContext, database.SweepRetention, configuration.RetentionDataDir, logger, 15*time.Minute)
		defer stopRetention()
	}
	serverErrors := make(chan error, 1)
	go func() {
		logger.Info("backend listening", "addr", configuration.Addr)
		if tlsConfig != nil {
			serverErrors <- httpServer.ServeTLS(listener, "", "")
			return
		}
		serverErrors <- httpServer.Serve(listener)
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

func checkCertificateDates(cert tls.Certificate, now time.Time) error {
	if len(cert.Certificate) == 0 {
		return errors.New("empty TLS certificate chain")
	}
	for _, der := range cert.Certificate {
		part, err := x509.ParseCertificate(der)
		if err != nil || now.Before(part.NotBefore) || now.After(part.NotAfter) {
			return errors.New("invalid, expired or not yet valid TLS certificate")
		}
	}
	return nil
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
