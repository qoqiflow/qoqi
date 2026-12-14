"""Snapshot live Qoqi data or restore offline to a new file."""
import argparse
from contextlib import closing
import os
from pathlib import Path
import sqlite3
import tempfile


def readonly(path):
    return sqlite3.connect(path.resolve(strict=True).as_uri() + "?mode=ro", uri=True)


def snapshot(source, destination, *, restore=False, accounts_from=None, reset_accounts=False):
    if restore:
        if (accounts_from is not None) == reset_accounts:
            raise ValueError("restore requires either --accounts-from or --reset-accounts")
        if accounts_from is not None and source.samefile(accounts_from):
            raise ValueError("use a separate trusted source for current accounts")
    elif accounts_from is not None or reset_accounts or destination.name == "flows.db":
        raise ValueError("use --restore and an explicit account policy for recovery")

    # The online backup includes committed WAL pages. All changes happen on
    # the private copy before it becomes visible at the requested path.
    with tempfile.TemporaryDirectory(dir=destination.parent) as directory:
        copy = Path(directory) / "snapshot.db"
        copy.touch(mode=0o600)
        with closing(readonly(source)) as src, closing(sqlite3.connect(copy)) as dst:
            src.backup(dst)
            if dst.execute("PRAGMA journal_mode=DELETE").fetchone() != ("delete",):
                raise ValueError("could not make a standalone database")
            dst.execute("PRAGMA trusted_schema=OFF")
            dst.execute("PRAGMA secure_delete=ON")
            dst.execute("SELECT name FROM console_users LIMIT 0")
            with dst:
                dst.execute("DELETE FROM console_sessions")
                if restore:
                    dst.execute("DELETE FROM console_users")
                    if accounts_from is not None:
                        columns = "name, hash, created, prefs, renew, operator"
                        with closing(readonly(accounts_from)) as current:
                            users = current.execute(f"SELECT {columns} FROM console_users").fetchall()
                        if not any(row[-1] == 0 for row in users):
                            raise ValueError("no current administrator")
                        dst.executemany(f"INSERT INTO console_users ({columns}) VALUES (?,?,?,?,?,?)", users)
                        for name, *_, operator in users:
                            print(f"{name!r}  {'operator' if operator else 'admin'}")
                    else:
                        dst.execute("CREATE TABLE IF NOT EXISTS console_require_bootstrap (id INTEGER PRIMARY KEY)")
                        print("No accounts restored. Provision a fresh initial password before starting.")
            if dst.execute("PRAGMA integrity_check").fetchall() != [("ok",)]:
                raise ValueError("SQLite integrity check failed")
        for suffix in ("-wal", "-shm", "-journal"):
            if os.path.lexists(str(destination) + suffix):
                raise FileExistsError(str(destination) + suffix)
        os.link(copy, destination)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source", type=Path)
    parser.add_argument("destination", type=Path)
    parser.add_argument("--restore", action="store_true")
    policy = parser.add_mutually_exclusive_group()
    policy.add_argument("--accounts-from", type=Path, help="trusted current database, service stopped")
    policy.add_argument("--reset-accounts", action="store_true", help="require fresh private bootstrap")
    args = parser.parse_args()
    try:
        snapshot(**vars(args))
    except (OSError, ValueError, sqlite3.Error) as error:
        parser.exit(1, f"snapshot failed: {error}\n")
