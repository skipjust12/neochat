// Package db owns the two real backing connections (Postgres, Redis) that
// replace the InMemory* stand-ins across limits/conversation/moderation/
// idempotency/costlog -- see README's "Current task: local dev
// infrastructure" section. Nothing here knows about any of those
// packages' interfaces; cmd/server/main.go wires the concrete stores on
// top of the *sql.DB / *redis.Client this package returns.
package db

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"net/url"
	"os"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/redis/go-redis/v9"
)

// Connect opens a Postgres connection pool from POSTGRES_* env vars
// (POSTGRES_USER/POSTGRES_PASSWORD/POSTGRES_DB required; POSTGRES_HOST/
// POSTGRES_PORT default to the docker-compose published address), pings
// it, and applies every pending embedded migration (see migrate.go)
// before returning -- callers never need a separate migration step.
func Connect(ctx context.Context) (*sql.DB, error) {
	if dsn := getenvDefault("DATABASE_URL", os.Getenv("NEON_DATABASE_URL")); dsn != "" {
		return openPostgres(ctx, dsn)
	}
	user, err := requireGetenv("POSTGRES_USER")
	if err != nil {
		return nil, err
	}
	password, err := requireGetenv("POSTGRES_PASSWORD")
	if err != nil {
		return nil, err
	}
	dbname, err := requireGetenv("POSTGRES_DB")
	if err != nil {
		return nil, err
	}
	host := getenvDefault("POSTGRES_HOST", "127.0.0.1")
	port := getenvDefault("POSTGRES_PORT", "5432")

	// POSTGRES_SSLMODE defaults to disable because the docker-compose
	// Postgres (docs/running-locally.md) serves no TLS at all, so anything
	// stricter breaks the default local setup. It is a variable rather
	// than a hardcoded string so that moving Postgres off the local box --
	// where "disable" would silently put credentials and every stored
	// conversation on the wire in cleartext -- is a config change and not
	// a code change nobody remembers to make. Set require (or stronger)
	// for any non-local database.
	sslmode := getenvDefault("POSTGRES_SSLMODE", "disable")

	return openPostgres(ctx, postgresDSN(user, password, host, port, dbname, sslmode))
}
func openPostgres(ctx context.Context, dsn string) (*sql.DB, error) {
	pgDB, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, fmt.Errorf("db: open postgres: %w", err)
	}
	// Kept comfortably under docker-compose.yml's postgres max_connections=20
	// -- this is the only process talking to it on a dev box.
	pgDB.SetMaxOpenConns(10)
	if os.Getenv("VERCEL") == "1" {
		pgDB.SetMaxOpenConns(4)
		pgDB.SetConnMaxIdleTime(time.Minute)
	}

	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := pgDB.PingContext(pingCtx); err != nil {
		pgDB.Close()
		return nil, fmt.Errorf("db: ping postgres: %w", err)
	}

	if err := Migrate(ctx, pgDB); err != nil {
		pgDB.Close()
		return nil, err
	}

	return pgDB, nil
}

// ConnectRedis opens a Redis client from REDIS_* env vars
// (REDIS_PASSWORD required; REDIS_HOST/REDIS_PORT default to the
// docker-compose published address) and confirms it's reachable with a
// PING before returning.
func ConnectRedis(ctx context.Context) (*redis.Client, error) {
	// Managed Redis disallows CONFIG. Use its TLS endpoint and configure
	// persistence and no eviction in the provider dashboard.
	if raw := os.Getenv("REDIS_URL"); raw != "" {
		opts, err := redis.ParseURL(raw)
		if err != nil || opts.TLSConfig == nil && os.Getenv("VERCEL") == "1" {
			return nil, fmt.Errorf("db: use a valid rediss:// URL on Vercel")
		}
		opts.PoolSize = 4
		client := redis.NewClient(opts)
		ping, cancel := context.WithTimeout(ctx, 6*time.Second)
		defer cancel()
		if err := client.Ping(ping).Err(); err != nil {
			client.Close()
			return nil, fmt.Errorf("db: ping managed Redis: %w", err)
		}
		return client, nil
	}
	password, err := requireGetenv("REDIS_PASSWORD")
	if err != nil {
		return nil, err
	}
	host := getenvDefault("REDIS_HOST", "127.0.0.1")
	port := getenvDefault("REDIS_PORT", "6379")

	rdb := redis.NewClient(&redis.Options{
		// JoinHostPort rather than "%s:%s" so an IPv6 literal host gets
		// its required brackets instead of producing an unparseable
		// address.
		Addr:     net.JoinHostPort(host, port),
		Password: password,
	})

	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := rdb.Ping(pingCtx).Err(); err != nil {
		rdb.Close()
		return nil, fmt.Errorf("db: ping redis: %w", err)
	}

	for name, want := range map[string]string{"maxmemory-policy": "noeviction", "appendonly": "yes", "appendfsync": "always"} {
		settings, err := rdb.ConfigGet(pingCtx, name).Result()
		if err != nil {
			rdb.Close()
			return nil, fmt.Errorf("db: verify Redis durability: %w", err)
		}
		if settings[name] != want {
			rdb.Close()
			return nil, fmt.Errorf("db: Redis requires %s=%s for budget safety", name, want)
		}
	}

	return rdb, nil
}

// postgresDSN builds the connection URL Connect hands to sql.Open.
//
// Built through net/url rather than fmt.Sprintf so credentials are
// percent-encoded: a password containing @ or / (entirely legal, and what
// a password generator will eventually produce) silently reparses an
// interpolated DSN -- "p@ss/word" makes everything after the first @ look
// like the host -- so the connection either fails obscurely or is aimed
// somewhere it shouldn't be. Split out from Connect so exactly that
// property can be tested without a live database.
func postgresDSN(user, password, host, port, dbname, sslmode string) string {
	dsn := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(user, password),
		Host:     net.JoinHostPort(host, port),
		Path:     "/" + dbname,
		RawQuery: url.Values{"sslmode": []string{sslmode}}.Encode(),
	}
	return dsn.String()
}

func requireGetenv(key string) (string, error) {
	v := os.Getenv(key)
	if v == "" {
		return "", fmt.Errorf("db: %s is required (see .env.example)", key)
	}
	return v, nil
}

func getenvDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
