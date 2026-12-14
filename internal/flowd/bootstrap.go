package flowd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/qoqiflow/qoqi/internal/sqldb"
)

// Serialize schema creation and the initial deployment across application
// processes. PostgreSQL CREATE TABLE IF NOT EXISTS alone can still race
// on pg_type. Server locks belong to a dedicated session, released by
// closing it on success, on error, or when the application dies.
func lockBootstrap(address string) (func(), error) {
	kind := sqldb.KindOf(address)
	if kind == sqldb.SQLite {
		path := strings.TrimPrefix(address, "sqlite:")
		if path == "" || strings.Contains(path, "://") || strings.Contains(path, "?") || path == ":memory:" || strings.HasPrefix(path, "file:") {
			return nil, errors.New("expected a SQLite file, postgres:// or mysql:// address")
		}
		// Use a separate inode. On macOS an exclusive flock on the
		// database can block SQLite's own byte-range locks.
		f, err := os.OpenFile(path+".qoqi-lock", os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			return nil, err
		}
		if err := lockSQLiteInit(f); err != nil {
			f.Close()
			return nil, err
		}
		db, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			f.Close()
			return nil, err
		}
		if err := db.Close(); err != nil {
			f.Close()
			return nil, err
		}
		return func() { f.Close() }, nil
	}
	db, _, err := sqldb.Open(address)
	if err != nil {
		return nil, unavailable(kind)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, err := db.Conn(ctx)
	if err != nil {
		db.Close()
		return nil, unavailable(kind)
	}
	release := func() { conn.Close(); db.Close() }
	switch kind {
	case sqldb.Postgres:
		_, err = conn.ExecContext(ctx, "SELECT pg_advisory_lock(hashtext('qoqi'), hashtext(current_database()))")
	case sqldb.MySQL:
		var held int
		err = conn.QueryRowContext(ctx, "SELECT GET_LOCK(CONCAT('qoqi:', MD5(DATABASE())), 15)").Scan(&held)
		if err == nil && held != 1 {
			err = errors.New("timeout waiting for the store")
		}
	}
	if err != nil {
		release()
		return nil, fmt.Errorf("cannot lock %s flow store for startup: %w", kind, err)
	}
	return release, nil
}

func unavailable(kind sqldb.Kind) error {
	return fmt.Errorf("cannot open %s flow store; check the address, credentials and schema permissions", kind)
}
