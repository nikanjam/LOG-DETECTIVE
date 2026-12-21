package state

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

const schemaVersion = 2

type Store struct {
	db *sql.DB
}

type Source struct {
	ID               string
	SourceType       string
	Service          string
	Path             string
	JournalMatch     string
	DetectionMethod  string
	ParserHint       string
	CollectionStatus string
	AccessStatus     string
	LastSuccessAt    time.Time
	Detail           string
}

type Checkpoint struct {
	SourceID      string
	Generation    int64
	Path          string
	Device        uint64
	Inode         uint64
	Fingerprint   string
	Offset        int64
	PartialBytes  int
	JournalCursor string
	Bootstrap     string
	State         string
	UpdatedAt     time.Time
}

type Segment struct {
	ID        int64
	Path      string
	MinSeq    uint64
	MaxSeq    uint64
	Bytes     int64
	State     string
	CreatedAt time.Time
	UpdatedAt time.Time
}

type Batch struct {
	ID        string
	FirstSeq  uint64
	LastSeq   uint64
	Status    string
	CreatedAt time.Time
	UpdatedAt time.Time
}

func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)&_pragma=synchronous(FULL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	_, _ = s.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	return s.db.Close()
}

func (s *Store) migrate() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS meta (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS sources (
  id TEXT PRIMARY KEY,
  source_type TEXT NOT NULL,
  service TEXT NOT NULL,
  path TEXT NOT NULL DEFAULT '',
  journal_match TEXT NOT NULL DEFAULT '',
  detection_method TEXT NOT NULL,
  parser_hint TEXT NOT NULL DEFAULT '',
  collection_status TEXT NOT NULL,
  access_status TEXT NOT NULL,
  last_success_at TEXT NOT NULL DEFAULT '',
  detail TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS checkpoints (
  source_id TEXT PRIMARY KEY,
  generation INTEGER NOT NULL,
  path TEXT NOT NULL DEFAULT '',
  device INTEGER NOT NULL DEFAULT 0,
  inode INTEGER NOT NULL DEFAULT 0,
  fingerprint TEXT NOT NULL DEFAULT '',
  offset INTEGER NOT NULL DEFAULT 0,
  partial_bytes INTEGER NOT NULL DEFAULT 0,
  journal_cursor TEXT NOT NULL DEFAULT '',
  bootstrap TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS segments (
  id INTEGER PRIMARY KEY,
  path TEXT NOT NULL,
  min_seq INTEGER NOT NULL DEFAULT 0,
  max_seq INTEGER NOT NULL DEFAULT 0,
  bytes INTEGER NOT NULL DEFAULT 0,
  state TEXT NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS generation_checkpoints (
  source_id TEXT NOT NULL,
  generation INTEGER NOT NULL,
  path TEXT NOT NULL DEFAULT '',
  device INTEGER NOT NULL DEFAULT 0,
  inode INTEGER NOT NULL DEFAULT 0,
  fingerprint TEXT NOT NULL DEFAULT '',
  offset INTEGER NOT NULL DEFAULT 0,
  partial_bytes INTEGER NOT NULL DEFAULT 0,
  bootstrap TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  PRIMARY KEY (source_id, generation)
);
CREATE TABLE IF NOT EXISTS batches (
  id TEXT PRIMARY KEY,
  first_seq INTEGER NOT NULL,
  last_seq INTEGER NOT NULL,
  status TEXT NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
`)
	if err != nil {
		return err
	}
	return s.SetMeta("schema_version", fmt.Sprintf("%d", schemaVersion))
}

func (s *Store) SetMeta(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO meta(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}

func (s *Store) Meta(key string) (string, error) {
	var value string
	err := s.db.QueryRow(`SELECT value FROM meta WHERE key=?`, key).Scan(&value)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return value, err
}

func (s *Store) UpsertSource(src Source) error {
	last := ""
	if !src.LastSuccessAt.IsZero() {
		last = src.LastSuccessAt.UTC().Format(time.RFC3339Nano)
	}
	_, err := s.db.Exec(`
INSERT INTO sources(id, source_type, service, path, journal_match, detection_method, parser_hint, collection_status, access_status, last_success_at, detail)
VALUES(?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET
  source_type=excluded.source_type,
  service=excluded.service,
  path=excluded.path,
  journal_match=excluded.journal_match,
  detection_method=excluded.detection_method,
  parser_hint=excluded.parser_hint,
  collection_status=excluded.collection_status,
  access_status=excluded.access_status,
  last_success_at=excluded.last_success_at,
  detail=excluded.detail
`, src.ID, src.SourceType, src.Service, src.Path, src.JournalMatch, src.DetectionMethod, src.ParserHint, src.CollectionStatus, src.AccessStatus, last, src.Detail)
	return err
}

func (s *Store) ListSources() ([]Source, error) {
	rows, err := s.db.Query(`SELECT id, source_type, service, path, journal_match, detection_method, parser_hint, collection_status, access_status, last_success_at, detail FROM sources ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Source
	for rows.Next() {
		var src Source
		var last string
		if err := rows.Scan(&src.ID, &src.SourceType, &src.Service, &src.Path, &src.JournalMatch, &src.DetectionMethod, &src.ParserHint, &src.CollectionStatus, &src.AccessStatus, &last, &src.Detail); err != nil {
			return nil, err
		}
		if last != "" {
			src.LastSuccessAt, _ = time.Parse(time.RFC3339Nano, last)
		}
		out = append(out, src)
	}
	return out, rows.Err()
}

func (s *Store) SaveCheckpoint(cp Checkpoint) error {
	cp.UpdatedAt = time.Now().UTC()
	_, err := s.db.Exec(`
INSERT INTO checkpoints(source_id, generation, path, device, inode, fingerprint, offset, partial_bytes, journal_cursor, bootstrap, updated_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(source_id) DO UPDATE SET
  generation=excluded.generation,
  path=excluded.path,
  device=excluded.device,
  inode=excluded.inode,
  fingerprint=excluded.fingerprint,
  offset=excluded.offset,
  partial_bytes=excluded.partial_bytes,
  journal_cursor=excluded.journal_cursor,
  bootstrap=excluded.bootstrap,
  updated_at=excluded.updated_at
`, cp.SourceID, cp.Generation, cp.Path, cp.Device, cp.Inode, cp.Fingerprint, cp.Offset, cp.PartialBytes, cp.JournalCursor, cp.Bootstrap, cp.UpdatedAt.Format(time.RFC3339Nano))
	return err
}

func (s *Store) Checkpoint(sourceID string) (Checkpoint, bool, error) {
	var cp Checkpoint
	var updated string
	err := s.db.QueryRow(`SELECT source_id, generation, path, device, inode, fingerprint, offset, partial_bytes, journal_cursor, bootstrap, updated_at FROM checkpoints WHERE source_id=?`, sourceID).
		Scan(&cp.SourceID, &cp.Generation, &cp.Path, &cp.Device, &cp.Inode, &cp.Fingerprint, &cp.Offset, &cp.PartialBytes, &cp.JournalCursor, &cp.Bootstrap, &updated)
	if err == sql.ErrNoRows {
		return Checkpoint{}, false, nil
	}
	if err != nil {
		return Checkpoint{}, false, err
	}
	cp.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return cp, true, nil
}

func (s *Store) SaveGeneration(cp Checkpoint) error {
	cp.UpdatedAt = time.Now().UTC()
	if cp.State == "" {
		cp.State = "active"
	}
	_, err := s.db.Exec(`
INSERT INTO generation_checkpoints(source_id, generation, path, device, inode, fingerprint, offset, partial_bytes, bootstrap, state, updated_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(source_id, generation) DO UPDATE SET
  path=excluded.path,
  device=excluded.device,
  inode=excluded.inode,
  fingerprint=excluded.fingerprint,
  offset=excluded.offset,
  partial_bytes=excluded.partial_bytes,
  bootstrap=excluded.bootstrap,
  state=excluded.state,
  updated_at=excluded.updated_at
`, cp.SourceID, cp.Generation, cp.Path, cp.Device, cp.Inode, cp.Fingerprint, cp.Offset, cp.PartialBytes, cp.Bootstrap, cp.State, cp.UpdatedAt.Format(time.RFC3339Nano))
	return err
}

func (s *Store) ListGenerations(sourceID string) ([]Checkpoint, error) {
	rows, err := s.db.Query(`SELECT source_id, generation, path, device, inode, fingerprint, offset, partial_bytes, bootstrap, state, updated_at FROM generation_checkpoints WHERE source_id=? ORDER BY generation`, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Checkpoint
	for rows.Next() {
		var cp Checkpoint
		var updated string
		if err := rows.Scan(&cp.SourceID, &cp.Generation, &cp.Path, &cp.Device, &cp.Inode, &cp.Fingerprint, &cp.Offset, &cp.PartialBytes, &cp.Bootstrap, &cp.State, &updated); err != nil {
			return nil, err
		}
		cp.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
		out = append(out, cp)
	}
	return out, rows.Err()
}

func (s *Store) DeleteGeneration(sourceID string, generation int64) error {
	_, err := s.db.Exec(`DELETE FROM generation_checkpoints WHERE source_id=? AND generation=?`, sourceID, generation)
	return err
}

func (s *Store) UpsertSegment(seg Segment) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if seg.CreatedAt.IsZero() {
		seg.CreatedAt = time.Now().UTC()
	}
	_, err := s.db.Exec(`
INSERT INTO segments(id, path, min_seq, max_seq, bytes, state, created_at, updated_at)
VALUES(?,?,?,?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET
  path=excluded.path,
  min_seq=excluded.min_seq,
  max_seq=excluded.max_seq,
  bytes=excluded.bytes,
  state=excluded.state,
  updated_at=excluded.updated_at
`, seg.ID, seg.Path, seg.MinSeq, seg.MaxSeq, seg.Bytes, seg.State, seg.CreatedAt.UTC().Format(time.RFC3339Nano), now)
	return err
}

func (s *Store) ListSegments() ([]Segment, error) {
	rows, err := s.db.Query(`SELECT id, path, min_seq, max_seq, bytes, state, created_at, updated_at FROM segments ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Segment
	for rows.Next() {
		var seg Segment
		var created, updated string
		if err := rows.Scan(&seg.ID, &seg.Path, &seg.MinSeq, &seg.MaxSeq, &seg.Bytes, &seg.State, &created, &updated); err != nil {
			return nil, err
		}
		seg.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		seg.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
		out = append(out, seg)
	}
	return out, rows.Err()
}

func (s *Store) DeleteSegment(id int64) error {
	_, err := s.db.Exec(`DELETE FROM segments WHERE id=?`, id)
	return err
}

func (s *Store) SaveBatch(b Batch) error {
	now := time.Now().UTC()
	if b.CreatedAt.IsZero() {
		b.CreatedAt = now
	}
	b.UpdatedAt = now
	_, err := s.db.Exec(`
INSERT INTO batches(id, first_seq, last_seq, status, created_at, updated_at)
VALUES(?,?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET status=excluded.status, updated_at=excluded.updated_at
`, b.ID, b.FirstSeq, b.LastSeq, b.Status, b.CreatedAt.Format(time.RFC3339Nano), b.UpdatedAt.Format(time.RFC3339Nano))
	return err
}

func (s *Store) InflightBatch() (Batch, bool, error) {
	var b Batch
	var created, updated string
	err := s.db.QueryRow(`SELECT id, first_seq, last_seq, status, created_at, updated_at FROM batches WHERE status IN ('pending','inflight') ORDER BY first_seq LIMIT 1`).
		Scan(&b.ID, &b.FirstSeq, &b.LastSeq, &b.Status, &created, &updated)
	if err == sql.ErrNoRows {
		return Batch{}, false, nil
	}
	if err != nil {
		return Batch{}, false, err
	}
	b.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	b.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return b, true, nil
}

func (s *Store) DeliveredThrough() (uint64, error) {
	v, err := s.Meta("delivered_through")
	if err != nil || v == "" {
		return 0, err
	}
	var seq uint64
	_, err = fmt.Sscanf(v, "%d", &seq)
	return seq, err
}

func (s *Store) SetDeliveredThrough(seq uint64) error {
	return s.SetMeta("delivered_through", fmt.Sprintf("%d", seq))
}
