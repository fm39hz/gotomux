package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"

	"github.com/fm39hz/gotomux/internal/config"
	"github.com/fm39hz/gotomux/internal/model"
	"github.com/fm39hz/gotomux/internal/store/dbgen"
)

type Storer interface {
	RecipeRepository
	BaselineRepository
	Close() error
	Prune()
	Checkpoint()

	Get(name string) (*model.Session, error)
	Save(s *model.Session) error
	Delete(name string) error
	ListNames() ([]string, error)
	ListMeta() ([]PresetMeta, error)
	Touch(name string) error
	RebindName(old, newName string) error

	AllUsage() (map[string]Usage, error)
	RecordOpen(name string) error
	RecordKill(name string) error
	RecordPair(a, b string) error
	RecordPairsWithLive(name string, live []string)
	PairScores(ctx string, now int64) (map[string]int64, error)
	RecordTransition(from, to string) error
	TransitionScores(ctx string, now int64) (map[string]int64, error)

	SaveFreeze(s *model.Session, shapeID, shapeKey, shapeBody string, setSticky bool) (outShapeID string, shapeCreated bool, err error)
	SaveFreezeWithBaseline(s *model.Session, baseline *model.Session, shapeID, shapeKey, shapeBody string, setSticky bool) (outShapeID string, shapeCreated bool, err error)
	StickShape(shapeID, shapeKey, shapeBody string) (outID string, created bool, err error)
	RememberShapeOnly(shapeID, shapeKey, shapeBody string) (outID string, created bool, err error)
	GetShape(id string) (body string, ok bool)
	GetShapeByKey(key string) (id, body string, ok bool)

	SaveBaseline(sess *model.Session) error
	SaveInitialBaseline(sess *model.Session) error
	SaveReplacementBaseline(sess *model.Session, replacedLogicalID string) error
	BindPresetIdentity(sess *model.Session) error
	GetBaseline(name string) (*model.Session, error)
	GetBaselineByLogicalID(id string) (*model.Session, error)
	StartReconcile(journal model.ReconcileJournal) error
	UpdateReconcile(id string, status model.ReconcileJournalStatus, completedStep int, lastError string) error
	GetReconcile(id string) (*model.ReconcileJournal, error)
	GetActiveReconcile(sessionKey string) (*model.ReconcileJournal, error)
	ListActiveReconciles() ([]model.ReconcileJournal, error)
	CommitReconcile(sess *model.Session, journalID string) error
	GetShapeMeta(id string) (ShapeMeta, bool)
	SetShapeMirror(id, path, sig string) error
	UpsertShapeByID(id, key, body string) error
	ListShapes() ([]string, error)
	StickyID() string
	SetSticky(shapeID string) error

	RecordPlacement(shapeID, pattern string) error
	BestPlacement(shapeID string) (pattern string, ok bool)
	RecordFork(key, body string) error
	ForkHits(key string) int64

	LoadZox() (rows []ZoxRow, updated int64, sig string, ok bool)
	SaveZox(rows []ZoxRow, sig string) error

	LoadRootNeg(path string) (checked int64, ok bool)
	SaveRootNeg(path string) error
	ForgetRootNeg(path string) error
}

// BaselineRepository is the typed persistence boundary used by reconciliation.
// The legacy Session DTO methods remain for edit/shape paths during migration.
type BaselineRepository = model.BaselineRepository
type RecipeRevisionRepository = model.RecipeRevisionRepository
type RecipeRepository = model.RecipeRepository

type Store struct {
	db  *sql.DB
	q   *dbgen.Queries
	cfg *config.Config
}

var storeContext = context.Background()

func Open() (*Store, error) { return OpenWithConfig(nil) }

func OpenWithConfig(cfg *config.Config) (*Store, error) {
	var dir string
	if cfg != nil {
		dir = cfg.ResolveDataDir()
	} else {
		var err error
		dir, err = DataDir()
		if err != nil {
			return nil, err
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	unlock, err := acquireMigrationLock(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = unlock() }()
	db, err := sql.Open("sqlite", filepath.Join(dir, "state.db"))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	s := &Store{db: db, q: dbgen.New(db), cfg: cfg}
	if err := s.pragma(); err != nil {
		_ = db.Close()
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), migrationLockTimeout)
	defer cancel()
	if err := migrateDB(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	// Prune is deliberately NOT called here. It issues two DELETEs — a write
	// transaction plus WAL churn — on the cold path of every single CLI
	// invocation, to collect rows that at most trickle in. The daemon runs it
	// periodically instead (see pollLoop).
	return s, nil
}

// pragma: personal-tool hygiene - WAL + reasonable sync + busy wait.
// Checkpoint folds the WAL back into the main DB.
//
// Nothing did this: the daemon holds the connection open for its whole life, so
// SQLite never got the "last connection closed" moment that normally triggers a
// checkpoint, and the WAL grew without bound (observed at 1.3 MB against a 124 KB
// database). Every reader has to walk the WAL index, so this is a read-latency
// problem, not just disk use. PASSIVE never blocks a writer.
func (s *Store) Checkpoint() {
	_, _ = s.db.Exec(`PRAGMA wal_checkpoint(PASSIVE)`)
}

func (s *Store) pragma() error {
	// modernc accepts these; ignore failures on exotic builds
	pragmas := []string{
		`PRAGMA foreign_keys = ON`,
		`PRAGMA journal_mode = WAL`,
		`PRAGMA synchronous = NORMAL`,
		`PRAGMA busy_timeout = 1000`,
		`PRAGMA temp_store = MEMORY`,
	}
	for _, p := range pragmas {
		if _, err := s.db.Exec(p); err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
	}
	return nil
}

func DataDir() (string, error) {
	if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
		return filepath.Join(xdg, "gotomux"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "gotomux"), nil
}

func (s *Store) Close() error { return s.db.Close() }

// Config is the configuration the store was opened with (nil for Open).
func (s *Store) Config() *config.Config { return s.cfg }

// Dir is the data directory holding state.db.
func (s *Store) Dir() string {
	if s.cfg != nil {
		return s.cfg.ResolveDataDir()
	}
	dir, _ := DataDir()
	return dir
}

// Ping checks the DB connection is alive.
func (s *Store) Ping() error {
	if s == nil || s.db == nil {
		return fmt.Errorf("store: nil db")
	}
	return s.db.Ping()
}

const schemaVersion = currentSchemaVersion
