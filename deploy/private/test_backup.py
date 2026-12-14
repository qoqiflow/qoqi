from contextlib import closing
from pathlib import Path
import sqlite3
import tempfile
import unittest

from backup import snapshot


class Backup(unittest.TestCase):
    def test_reconcile_offline(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            live, saved, new = root / "live.db", root / "backup.db", root / "flows.db"
            with closing(sqlite3.connect(live)) as db:
                db.executescript("""
                    PRAGMA journal_mode=WAL;
                    CREATE TABLE console_users(name,hash,created,prefs,renew,operator);
                    INSERT INTO console_users VALUES ('a','old',1,'',0,0),('retired','old',1,'',0,0);
                    CREATE TABLE console_sessions(id);
                    INSERT INTO console_sessions VALUES (1);
                    CREATE TABLE work(id);
                    INSERT INTO work VALUES (4);
                """)
                snapshot(live, saved)
                self.assertEqual(db.execute("SELECT * FROM console_sessions").fetchall(), [(1,)])
                db.executescript("""
                    DELETE FROM console_users WHERE name='retired';
                    UPDATE console_users SET hash='new',operator=1;
                    DELETE FROM work;
                """)
                with self.assertRaises(ValueError):
                    snapshot(saved, new, restore=True, accounts_from=live)
                self.assertFalse(new.exists())
                db.execute("INSERT INTO console_users VALUES ('b','current',1,'',0,0)")
                db.commit()
            with self.assertRaises(ValueError):
                snapshot(saved, new)
            with self.assertRaises(ValueError):
                snapshot(saved, new, restore=True, accounts_from=saved)
            snapshot(saved, new, restore=True, accounts_from=live)
            with self.assertRaises(FileExistsError):
                snapshot(saved, new, restore=True, reset_accounts=True)
            self.assertEqual(new.stat().st_mode & 0o777, 0o600)
            with closing(sqlite3.connect(new)) as db:
                self.assertEqual(db.execute("SELECT * FROM console_sessions").fetchall(), [])
                self.assertEqual(db.execute("SELECT * FROM work").fetchall(), [(4,)])
                self.assertEqual(db.execute("SELECT name,hash,operator FROM console_users ORDER BY name").fetchall(),
                                 [('a', 'new', 1), ('b', 'current', 0)])
            empty = root / "empty.db"
            snapshot(saved, empty, restore=True, reset_accounts=True)
            with closing(sqlite3.connect(empty)) as db:
                self.assertEqual(db.execute("SELECT * FROM console_users").fetchall(), [])
