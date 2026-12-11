// Package repository is the PostgreSQL persistence layer. It owns the schema baseline, typed
// queries, ledger append transactions and the projection tables.
package repository

import (
	"context"
	"database/sql"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"
	"github.com/uptrace/bun/driver/pgdriver"
	"github.com/yv1ing/SafeAgent/internal/platform/signing"
)

type Store struct {
	DB *bun.DB
	// EncryptionKey seals channel credentials, decision-model keys and content objects. It is kept
	// in memory only and never written to the database.
	EncryptionKey []byte
	// Signer issues checkpoint and manifest signatures. It is deliberately separate from the
	// encryption key: losing one must not compromise the other.
	Signer *signing.KeySet
}

// Open connects to one database. The encryption key and the signer are supplied by the operator and
// are never derived from each other.
func Open(dsn string, encryptionKey []byte, signer *signing.KeySet) *Store {
	if len(encryptionKey) != 32 {
		panic("repository: the encryption key must be 32 bytes")
	}
	if signer == nil {
		panic("repository: a signing key is required")
	}
	connection := sql.OpenDB(pgdriver.NewConnector(pgdriver.WithDSN(dsn)))
	connection.SetMaxOpenConns(32)
	connection.SetMaxIdleConns(8)
	connection.SetConnMaxLifetime(30 * time.Minute)
	return &Store{DB: bun.NewDB(connection, pgdialect.New()), EncryptionKey: encryptionKey, Signer: signer}
}

func (store *Store) Close() error { return store.DB.Close() }

func (store *Store) Ping(ctx context.Context) error { return store.DB.PingContext(ctx) }
