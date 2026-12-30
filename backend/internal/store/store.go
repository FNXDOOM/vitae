package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Dialect identifies the SQL syntax used by an existing Vitae database.
type Dialect int

const (
	DialectUnknown Dialect = iota
	DialectPostgres
	DialectSQLite
)

var (
	ErrNotFound       = errors.New("not found")
	ErrConflict       = errors.New("conflict")
	ErrValidation     = errors.New("validation failed")
	ErrUnauthorized   = errors.New("unauthorized")
	ErrPairingPending = errors.New("pairing is still pending")
	ErrPairingExpired = errors.New("pairing expired")
	ErrInvalidPairing = errors.New("invalid pairing credentials")
)

// Store owns a bounded connection pool and its SQL dialect.
type Store struct {
	db                     *sql.DB
	dialect                Dialect
	searchEnvironment      func(string) string
	webDocumentFingerprint string
	emailRefinement        bool
	emailWriting           bool
	documentSetRefinement  bool
	interviewPreparation   bool
	messageWriting         bool
	requirements           bool
	requirementScorerReady func(map[string]string) bool
}

// Open opens and pings an existing PostgreSQL or SQLite Vitae database.
// Driver registration is intentionally performed by main and integration tests.
func Open(ctx context.Context, databaseURL string) (*Store, error) {
	driverName, dataSourceName, dialect, err := dataSource(databaseURL)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open(driverName, dataSourceName)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	if dialect == DialectSQLite {
		// The existing Prisma adapter also serializes SQLite work through one connection.
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)
	} else {
		db.SetMaxOpenConns(8)
		db.SetMaxIdleConns(2)
		db.SetConnMaxLifetime(30 * time.Minute)
	}
	store := &Store{db: db, dialect: dialect}
	if err := db.PingContext(ctx); err != nil {
		closeErr := db.Close()
		return nil, errors.Join(fmt.Errorf("ping database: %w", err), closeErr)
	}
	return store, nil
}

func dataSource(databaseURL string) (string, string, Dialect, error) {
	if strings.HasPrefix(databaseURL, "file:") {
		dsn, err := sqliteDataSource(databaseURL)
		if err != nil {
			return "", "", DialectUnknown, err
		}
		return "sqlite", dsn, DialectSQLite, nil
	}
	if strings.HasPrefix(databaseURL, "postgres://") || strings.HasPrefix(databaseURL, "postgresql://") {
		return "pgx", databaseURL, DialectPostgres, nil
	}
	return "", "", DialectUnknown, fmt.Errorf("DATABASE_URL must use file:, postgres:// or postgresql://")
}

func sqliteDataSource(databaseURL string) (string, error) {
	parsed, err := url.Parse(databaseURL)
	if err != nil {
		return "", fmt.Errorf("parse SQLite URL: %w", err)
	}
	query := parsed.Query()
	if query.Has("_pragma") {
		return "", fmt.Errorf("SQLite _pragma DSN parameters are not accepted")
	}
	query.Set("_foreign_keys", "1")
	query.Set("_busy_timeout", "5000")
	query.Set("_journal_mode", "WAL")
	query.Set("_time_format", "sqlite")
	query.Set("_timezone", "UTC")
	query.Set("_texttotime", "1")
	query.Set("_txlock", "immediate")
	query.Set("_dqs", "0")
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

// Close releases the connection pool.
func (s *Store) Close() error {
	return s.db.Close()
}

// Ping checks database availability within the caller's deadline.
func (s *Store) Ping(ctx context.Context) error {
	if err := s.db.PingContext(ctx); err != nil {
		return fmt.Errorf("ping database: %w", err)
	}
	return nil
}

func (s *Store) rebind(query string) string {
	if s.dialect != DialectPostgres {
		return query
	}
	var rebound strings.Builder
	placeholder := 1
	for _, character := range query {
		if character != '?' {
			rebound.WriteRune(character)
			continue
		}
		rebound.WriteString("$")
		rebound.WriteString(strconv.Itoa(placeholder))
		placeholder++
	}
	return rebound.String()
}

func (s *Store) inTransaction(ctx context.Context, operation func(*sql.Tx) error) error {
	return s.runTransaction(ctx, nil, nil, operation)
}

// A send assembles one frozen copy across many queries. On PostgreSQL an
// advisory lock can wait past the transaction's snapshot, so restart only
// transactions known to have aborted, never an uncertain commit.
func (s *Store) inApplicationTransaction(ctx context.Context, operation func(*sql.Tx) error) error {
	return s.applicationTransactionWithLocks(ctx, nil, operation)
}

type transactionLocks func(context.Context, *sql.Tx) error

func (s *Store) applicationTransactionWithLocks(ctx context.Context, locks transactionLocks, operation func(*sql.Tx) error) error {
	if s.dialect != DialectPostgres {
		return s.runTransaction(ctx, nil, locks, operation)
	}
	options := &sql.TxOptions{Isolation: sql.LevelRepeatableRead}
	for attempt := 1; ; attempt++ {
		err := s.runTransaction(ctx, options, locks, operation)
		var state interface{ SQLState() string }
		if !errors.As(err, &state) || state.SQLState() != "40001" {
			return err
		}
		if attempt == 3 {
			return fmt.Errorf("%w: concurrent application update", ErrConflict)
		}
	}
}

func (s *Store) runTransaction(ctx context.Context, options *sql.TxOptions, locks transactionLocks, operation func(*sql.Tx) error) (err error) {
	transaction, err := s.db.BeginTx(ctx, options)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	completed := false
	defer func() {
		if completed {
			return
		}
		rollbackErr := transaction.Rollback()
		if rollbackErr == nil || errors.Is(rollbackErr, sql.ErrTxDone) {
			return
		}
		wrapped := fmt.Errorf("roll back transaction: %w", rollbackErr)
		if err == nil {
			err = wrapped
			return
		}
		err = errors.Join(err, wrapped)
	}()
	// Only acquire table locks here. The lease query establishes the
	// PostgreSQL repeatable-read snapshot, so later locks would be too late.
	if locks != nil {
		if err := locks(ctx, transaction); err != nil {
			return err
		}
	}
	if lease, ok := ctx.Value(workerLeaseKey{}).(workerLease); ok {
		if err := s.checkWorkerLease(ctx, transaction, lease); err != nil {
			return err
		}
	}
	if err := operation(transaction); err != nil {
		return err
	}
	if err := transaction.Commit(); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	completed = true
	return nil
}

func notFoundOrWrap(resource string, err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return fmt.Errorf("load %s: %w", resource, err)
}
