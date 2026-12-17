//go:build integration

package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"neochat/internal/dbtest"
)

func TestPostgresStore_IssueThenAuthenticateResolvesIdentity(t *testing.T) {
	pgDB := dbtest.Postgres(t)
	dbtest.TruncateTables(t, pgDB, "api_keys")
	store := NewPostgresStore(pgDB)
	ctx := context.Background()

	token, err := store.IssueKey(ctx, "u1", "pro")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	identity, err := store.Authenticate(ctx, token)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if identity != (Identity{UserID: "u1", PlanID: "pro"}) {
		t.Errorf("Authenticate() = %+v, want {u1 pro}", identity)
	}
}

func TestPostgresStore_AuthenticateUnknownTokenFails(t *testing.T) {
	pgDB := dbtest.Postgres(t)
	dbtest.TruncateTables(t, pgDB, "api_keys")
	store := NewPostgresStore(pgDB)
	ctx := context.Background()

	if _, err := store.Authenticate(ctx, "nc_never-issued"); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("Authenticate() error = %v, want ErrInvalidToken", err)
	}
}

// TestPostgresStore_RawTokenNeverStored guards the whole point of hashing
// before persisting: even with direct table access, the raw token issued
// to the caller must not appear anywhere in api_keys.
func TestPostgresStore_RawTokenNeverStored(t *testing.T) {
	pgDB := dbtest.Postgres(t)
	dbtest.TruncateTables(t, pgDB, "api_keys")
	store := NewPostgresStore(pgDB)
	ctx := context.Background()

	token, err := store.IssueKey(ctx, "u1", "pro")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var count int
	if err := pgDB.QueryRowContext(ctx, `SELECT count(*) FROM api_keys WHERE token_hash = $1`, token).Scan(&count); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if count != 0 {
		t.Error("raw token found stored verbatim in api_keys.token_hash -- should only ever hold hashToken's output")
	}
}

func TestPostgresStore_Sessions(t *testing.T) {
	pgDB := dbtest.Postgres(t)
	dbtest.TruncateTables(t, pgDB, "api_keys", "web_sessions")
	store := NewPostgresStore(pgDB)
	testSessionStore(t, sessionStoreUnderTest{
		store:  store,
		setNow: func(now time.Time) { store.now = func() time.Time { return now } },
		revokeKey: func(token string) {
			if _, err := pgDB.Exec(`DELETE FROM api_keys WHERE token_hash = $1`, hashToken(token)); err != nil {
				t.Fatal(err)
			}
		},
	})
}

func TestOwnerKeyRotation(t *testing.T) {
	db := dbtest.Postgres(t)
	ctx := context.Background()
	a, b := NewPostgresStore(db), NewPostgresStore(db)
	first, _ := generateToken()
	next, _ := generateToken()
	if err := a.RestrictOwner(ctx, first); err != nil {
		t.Fatal(err)
	}
	token, session, err := a.CreateSession(ctx, first)
	if err != nil || session.UserID != "owner" {
		t.Fatal(err)
	}
	if err := b.RestrictOwner(ctx, next); err != nil {
		t.Fatal(err)
	}
	if _, err = b.ResumeSession(ctx, token); !errors.Is(err, ErrInvalidToken) {
		t.Error("old cookie accepted")
	}
	if _, err = b.Authenticate(ctx, first); !errors.Is(err, ErrInvalidToken) {
		t.Error("old bearer accepted")
	}
	if _, _, err = b.CreateSession(ctx, first); !errors.Is(err, ErrInvalidToken) {
		t.Error("old key accepted")
	}
}
