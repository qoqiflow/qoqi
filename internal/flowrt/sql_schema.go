package flowrt

import (
	"regexp"
	"strings"

	"github.com/qoqiflow/qoqi/internal/sqldb"
)

// The tables of a store, as each kind of database writes them. The
// queries name them as SQLite does; dialect rewrites what differs.
//
// On Postgres, names and keys compare as their bytes (COLLATE "C"), as
// SQLite's do: a step's results are found by the keys between a prefix
// and the greatest text that starts with it. On MySQL, every text does
// (utf8mb4_bin), and what is looked up by is a VARCHAR, since a TEXT
// cannot be a key there: a name of an instance is at most 255
// characters, a key of a step 760.

const sqliteSchema = `
CREATE TABLE IF NOT EXISTS instances (
    id      TEXT PRIMARY KEY,
    flow    TEXT NOT NULL,
    status  TEXT NOT NULL,
    wake_at INTEGER NOT NULL,
    row     TEXT NOT NULL,
    cancel  TEXT NOT NULL DEFAULT '',
    awaits  TEXT NOT NULL DEFAULT '',
    held_by    TEXT NOT NULL DEFAULT '',
    held_until INTEGER NOT NULL DEFAULT 0,
    held_as    TEXT NOT NULL DEFAULT '',
    changed    BIGINT NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS instances_due ON instances(status, wake_at);
CREATE TABLE IF NOT EXISTS versions (
    fingerprint TEXT PRIMARY KEY,
    bytecode    BLOB NOT NULL
);
CREATE TABLE IF NOT EXISTS messages (
    seq      INTEGER PRIMARY KEY AUTOINCREMENT,
    instance TEXT NOT NULL,
    inbox    TEXT NOT NULL,
    key      TEXT NOT NULL,
    data     TEXT NOT NULL,
    taken    INTEGER NOT NULL DEFAULT 0,
    pass     INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS messages_waiting ON messages(instance, inbox, taken);
CREATE TABLE IF NOT EXISTS hooks (
    token    TEXT PRIMARY KEY,
    instance TEXT NOT NULL,
    inbox    TEXT NOT NULL,
    calls    INTEGER NOT NULL,
    ends     INTEGER NOT NULL,
    came     INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS hooks_of_inboxes ON hooks(instance, inbox);
CREATE TABLE IF NOT EXISTS steps (
    key    TEXT PRIMARY KEY,
    result TEXT NOT NULL,
    undo   TEXT NOT NULL DEFAULT '',
    asked  TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS attempts (
    key      TEXT NOT NULL,
    attempt  INTEGER NOT NULL,
    instance TEXT NOT NULL,
    step     TEXT NOT NULL,
    token    TEXT NOT NULL,
    until    INTEGER NOT NULL,
    state    TEXT NOT NULL,
    settled  INTEGER NOT NULL DEFAULT 0,
    undo     TEXT NOT NULL DEFAULT '',
    answer   TEXT NOT NULL DEFAULT '',
    late     TEXT NOT NULL DEFAULT '',
    queue    TEXT NOT NULL DEFAULT '',
    said     TEXT NOT NULL DEFAULT '',
    shape    TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (key, attempt)
);
CREATE TABLE IF NOT EXISTS deploys (
    seq      INTEGER PRIMARY KEY AUTOINCREMENT,
    name     TEXT NOT NULL,
    version  TEXT NOT NULL,
    at       INTEGER NOT NULL,
    package  BLOB NOT NULL,
    lock     TEXT NOT NULL,
    report   TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS deploys_by_name ON deploys(name, seq);
`

// Columns a file made before them has not: added, once. An index on an
// added column is made here, after it, never in the schema: the schema
// runs first, on a table that may not have the column yet.
var added = []string{
	`ALTER TABLE instances ADD COLUMN cancel TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE steps ADD COLUMN undo TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE instances ADD COLUMN awaits TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE steps ADD COLUMN asked TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE attempts ADD COLUMN queue TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE attempts ADD COLUMN said TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE attempts ADD COLUMN shape TEXT NOT NULL DEFAULT ''`,
	`CREATE INDEX IF NOT EXISTS attempts_under_way ON attempts(queue, state)`,
	`ALTER TABLE instances ADD COLUMN held_by TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE instances ADD COLUMN held_until INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE instances ADD COLUMN held_as TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE instances ADD COLUMN changed INTEGER NOT NULL DEFAULT 0`,
	`CREATE INDEX IF NOT EXISTS instances_changed ON instances(changed)`,
}

// Columns a server's tables made before them have not: added, once.
var addedOnServers = map[sqldb.Kind][]string{
	sqldb.Postgres: {
		`ALTER TABLE instances ADD COLUMN IF NOT EXISTS held_by TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE instances ADD COLUMN IF NOT EXISTS held_until BIGINT NOT NULL DEFAULT 0`,
		`ALTER TABLE instances ADD COLUMN IF NOT EXISTS held_as TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE instances ADD COLUMN IF NOT EXISTS changed BIGINT NOT NULL DEFAULT 0`,
		`CREATE INDEX IF NOT EXISTS instances_changed ON instances(changed)`,
	},
	sqldb.MySQL: {
		`ALTER TABLE instances ADD COLUMN held_by VARCHAR(255) NOT NULL DEFAULT ''`,
		`ALTER TABLE instances ADD COLUMN held_until BIGINT NOT NULL DEFAULT 0`,
		`ALTER TABLE instances ADD COLUMN held_as VARCHAR(64) NOT NULL DEFAULT ''`,
		`ALTER TABLE instances ADD COLUMN changed BIGINT NOT NULL DEFAULT 0`,
		`CREATE INDEX instances_changed ON instances(changed)`,
	},
}

const postgresSchema = `
CREATE TABLE IF NOT EXISTS instances (
    id      TEXT COLLATE "C" PRIMARY KEY,
    flow    TEXT NOT NULL,
    status  TEXT NOT NULL,
    wake_at BIGINT NOT NULL,
    row     TEXT NOT NULL,
    cancel  TEXT NOT NULL DEFAULT '',
    awaits  TEXT NOT NULL DEFAULT '',
    held_by    TEXT NOT NULL DEFAULT '',
    held_until BIGINT NOT NULL DEFAULT 0,
    held_as    TEXT NOT NULL DEFAULT '',
    changed    BIGINT NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS instances_due ON instances(status, wake_at);
CREATE TABLE IF NOT EXISTS versions (
    fingerprint TEXT PRIMARY KEY,
    bytecode    BYTEA NOT NULL
);
CREATE TABLE IF NOT EXISTS messages (
    seq      BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY,
    instance TEXT NOT NULL,
    inbox    TEXT NOT NULL,
    key      TEXT NOT NULL,
    data     TEXT NOT NULL,
    taken    INTEGER NOT NULL DEFAULT 0,
    pass     INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS messages_waiting ON messages(instance, inbox, taken);
CREATE TABLE IF NOT EXISTS hooks (
    token    TEXT COLLATE "C" PRIMARY KEY,
    instance TEXT COLLATE "C" NOT NULL,
    inbox    TEXT COLLATE "C" NOT NULL,
    calls    INTEGER NOT NULL,
    ends     BIGINT NOT NULL,
    came     INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS hooks_of_inboxes ON hooks(instance, inbox);
CREATE TABLE IF NOT EXISTS steps (
    key    TEXT COLLATE "C" PRIMARY KEY,
    result TEXT NOT NULL,
    undo   TEXT NOT NULL DEFAULT '',
    asked  TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS attempts (
    key      TEXT COLLATE "C" NOT NULL,
    attempt  INTEGER NOT NULL,
    instance TEXT NOT NULL,
    step     TEXT NOT NULL,
    token    TEXT NOT NULL,
    until    BIGINT NOT NULL,
    state    TEXT NOT NULL,
    settled  BOOLEAN NOT NULL DEFAULT FALSE,
    undo     TEXT NOT NULL DEFAULT '',
    answer   TEXT NOT NULL DEFAULT '',
    late     TEXT NOT NULL DEFAULT '',
    queue    TEXT NOT NULL DEFAULT '',
    said     TEXT NOT NULL DEFAULT '',
    shape    TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (key, attempt)
);
CREATE INDEX IF NOT EXISTS attempts_under_way ON attempts(queue, state);
CREATE TABLE IF NOT EXISTS deploys (
    seq      BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY,
    name     TEXT COLLATE "C" NOT NULL,
    version  TEXT NOT NULL,
    at       BIGINT NOT NULL,
    package  BYTEA NOT NULL,
    lock     TEXT NOT NULL,
    report   TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS deploys_by_name ON deploys(name, seq);
`

const mysqlTable = ` ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`

const mysqlSchema = `
CREATE TABLE IF NOT EXISTS instances (
    id      VARCHAR(255) PRIMARY KEY,
    flow    VARCHAR(255) NOT NULL,
    status  VARCHAR(16) NOT NULL,
    wake_at BIGINT NOT NULL,
    row     LONGTEXT NOT NULL,
    cancel  TEXT NOT NULL DEFAULT (''),
    awaits  MEDIUMTEXT NOT NULL DEFAULT (''),
    held_by    VARCHAR(255) NOT NULL DEFAULT '',
    held_until BIGINT NOT NULL DEFAULT 0,
    held_as    VARCHAR(64) NOT NULL DEFAULT '',
    changed    BIGINT NOT NULL DEFAULT 0,
    INDEX instances_due (status, wake_at),
    INDEX instances_changed (changed)
)` + mysqlTable + `;
CREATE TABLE IF NOT EXISTS versions (
    fingerprint VARCHAR(255) PRIMARY KEY,
    bytecode    LONGBLOB NOT NULL
)` + mysqlTable + `;
CREATE TABLE IF NOT EXISTS messages (
    seq      BIGINT AUTO_INCREMENT PRIMARY KEY,
    instance VARCHAR(255) NOT NULL,
    inbox    VARCHAR(255) NOT NULL,
    key      VARCHAR(255) NOT NULL,
    data     LONGTEXT NOT NULL,
    taken    INTEGER NOT NULL DEFAULT 0,
    pass     INTEGER NOT NULL DEFAULT 0,
    INDEX messages_waiting (instance, inbox, taken)
)` + mysqlTable + `;
CREATE TABLE IF NOT EXISTS hooks (
    token    VARCHAR(64) PRIMARY KEY,
    instance VARCHAR(255) NOT NULL,
    inbox    VARCHAR(255) NOT NULL,
    calls    INTEGER NOT NULL,
    ends     BIGINT NOT NULL,
    came     INTEGER NOT NULL DEFAULT 0,
    UNIQUE INDEX hooks_of_inboxes (instance, inbox)
)` + mysqlTable + `;
CREATE TABLE IF NOT EXISTS steps (
    key    VARCHAR(760) PRIMARY KEY,
    result LONGTEXT NOT NULL,
    undo   LONGTEXT NOT NULL DEFAULT (''),
    asked  LONGTEXT NOT NULL DEFAULT ('')
)` + mysqlTable + `;
CREATE TABLE IF NOT EXISTS attempts (
    key      VARCHAR(760) NOT NULL,
    attempt  INTEGER NOT NULL,
    instance VARCHAR(255) NOT NULL,
    step     VARCHAR(255) NOT NULL,
    token    VARCHAR(255) NOT NULL,
    until    BIGINT NOT NULL,
    state    VARCHAR(16) NOT NULL,
    settled  BOOLEAN NOT NULL DEFAULT FALSE,
    undo     TEXT NOT NULL DEFAULT (''),
    answer   LONGTEXT NOT NULL DEFAULT (''),
    late     LONGTEXT NOT NULL DEFAULT (''),
    queue    VARCHAR(255) NOT NULL DEFAULT '',
    said     TEXT NOT NULL DEFAULT (''),
    shape    VARCHAR(255) NOT NULL DEFAULT '',
    PRIMARY KEY (key, attempt),
    INDEX attempts_under_way (queue, state)
)` + mysqlTable + `;
CREATE TABLE IF NOT EXISTS deploys (
    seq      BIGINT AUTO_INCREMENT PRIMARY KEY,
    name     VARCHAR(255) NOT NULL,
    version  VARCHAR(255) NOT NULL,
    at       BIGINT NOT NULL,
    package  LONGBLOB NOT NULL,
    lock     LONGTEXT NOT NULL,
    report   LONGTEXT NOT NULL DEFAULT (''),
    INDEX deploys_by_name (name, seq)
)` + mysqlTable + `;
`

func schemaOf(kind sqldb.Kind) []string {
	text := sqliteSchema
	switch kind {
	case sqldb.Postgres:
		text = postgresSchema
	case sqldb.MySQL:
		text = mysqlSchema
	}
	var out []string
	for _, statement := range strings.Split(text, ";") {
		if strings.TrimSpace(statement) != "" {
			out = append(out, statement)
		}
	}
	return out
}

// tables are the names of the tables, and of the indexes, of a program's
// store: the ones a prefix goes before.
var tables = regexp.MustCompile(`\b(instances_due|instances_changed|instances|steps|versions|messages_waiting|messages|attempts_under_way|attempts|hooks_of_inboxes|hooks)\b`)

var (
	// Words MySQL keeps for itself that are columns here: quoted there
	mysqlReserved = regexp.MustCompile(`\b(row|key|until|lock|undo)\b`)
	// An insert that leaves a row there as it is: the first column of
	// the key is set to itself, which changes nothing and counts no row
	doNothing = regexp.MustCompile(`ON CONFLICT\s*\(\s*(\w+)[^)]*\)\s*DO NOTHING`)
	doUpdate  = regexp.MustCompile(`ON CONFLICT\s*\([^)]*\)\s*DO UPDATE SET`)
	excluded  = regexp.MustCompile(`\bexcluded\.(\w+)`)
)

// dialect writes a query, written as SQLite takes it, as the kind of
// database does: an upsert as MySQL writes it, instr as Postgres does,
// and the parameters of Postgres numbered.
func dialect(kind sqldb.Kind, query string) string {
	switch kind {
	case sqldb.Postgres:
		query = strings.ReplaceAll(query, "instr(", "strpos(")
		query = strings.ReplaceAll(query, "x''", "''::bytea")
	case sqldb.MySQL:
		query = doNothing.ReplaceAllString(query, "ON DUPLICATE KEY UPDATE $1 = $1")
		query = doUpdate.ReplaceAllString(query, "ON DUPLICATE KEY UPDATE")
		query = excluded.ReplaceAllString(query, "VALUES($1)")
		query = mysqlReserved.ReplaceAllString(query, "`$1`")
	}
	return kind.Rebind(query)
}
