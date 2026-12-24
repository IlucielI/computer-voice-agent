// Package memory provides local SQLite-backed episodic and vector memory recall.
package memory

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite" // Register pure-Go SQLite database/sql driver.

	"github.com/IlucielI/computer-voice-agent/internal/llm"
	"github.com/IlucielI/computer-voice-agent/internal/shell"
)

const sqliteDriverName = "sqlite"

const schemaSQL = `
PRAGMA journal_mode = WAL;
PRAGMA foreign_keys = ON;
PRAGMA busy_timeout = 5000;

CREATE TABLE IF NOT EXISTS sessions (
	id TEXT PRIMARY KEY,
	created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS turns (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	session_id TEXT NOT NULL,
	role TEXT NOT NULL,
	content TEXT NOT NULL,
	created_at DATETIME NOT NULL,
	FOREIGN KEY(session_id) REFERENCES sessions(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS episodic_memories (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	summary TEXT NOT NULL,
	tags TEXT NOT NULL,
	embedding BLOB NOT NULL,
	created_at DATETIME NOT NULL
);
`

// EpisodicMemory represents a stored episodic summary and its cosine distance to a search query.
type EpisodicMemory struct {
	ID        int64
	Summary   string
	Tags      []string
	Distance  float64
	CreatedAt time.Time
}

// Store defines the persistent vector memory interface used by the orchestrator and CLI.
type Store interface {
	SaveEpisodic(ctx context.Context, summary string, tags []string) error
	Search(ctx context.Context, query string, topK int, maxDistance float64) ([]EpisodicMemory, error)
	Clear(ctx context.Context) error
	Close() error
}

// SQLiteStore implements Store using pure-Go SQLite (modernc.org/sqlite) and in-process cosine distance.
type SQLiteStore struct {
	db       *sql.DB
	embedder llm.Embedder
}

// NewSQLiteStore opens (or creates) the SQLite database at dbPath and initializes tables.
// embedder may be nil when opening the store solely for maintenance operations such as Clear.
func NewSQLiteStore(dbPath string, embedder llm.Embedder) (*SQLiteStore, error) {
	resolved := expandHomePath(dbPath)
	if resolved == "" {
		return nil, fmt.Errorf("empty memory db path")
	}
	if resolved != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(resolved), 0o750); err != nil {
			return nil, fmt.Errorf("create memory db directory: %w", err)
		}
	}

	db, err := sql.Open(sqliteDriverName, resolved)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", resolved, err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schemaSQL); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("initialize memory schema: %w", err)
	}

	return &SQLiteStore{
		db:       db,
		embedder: embedder,
	}, nil
}

// SaveEpisodic scrubs secrets from summary and tags, embeds the summary, and persists it to SQLite.
func (s *SQLiteStore) SaveEpisodic(ctx context.Context, summary string, tags []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.embedder == nil {
		return fmt.Errorf("embedder not configured")
	}

	cleanSummary := strings.TrimSpace(shell.MaskSecrets(summary))
	if cleanSummary == "" {
		return nil
	}
	cleanTags := scrubTags(tags)

	vecs, err := s.embedder.CreateEmbeddings(ctx, []string{cleanSummary})
	if err != nil {
		return fmt.Errorf("embed episodic summary: %w", err)
	}
	if len(vecs) == 0 || len(vecs[0]) == 0 {
		return fmt.Errorf("empty embedding returned for episodic summary")
	}

	tagsJSON, err := json.Marshal(cleanTags)
	if err != nil {
		return fmt.Errorf("marshal tags: %w", err)
	}

	blob := encodeFloat32Slice(vecs[0])
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = s.db.ExecContext(
		ctx,
		`INSERT INTO episodic_memories (summary, tags, embedding, created_at) VALUES (?, ?, ?, ?)`,
		cleanSummary,
		string(tagsJSON),
		blob,
		now,
	)
	if err != nil {
		return fmt.Errorf("insert episodic memory: %w", err)
	}
	return nil
}

// Search embeds query and returns up to topK episodic memories within maxDistance (1 - cosine_similarity).
func (s *SQLiteStore) Search(ctx context.Context, query string, topK int, maxDistance float64) ([]EpisodicMemory, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.embedder == nil {
		return nil, fmt.Errorf("embedder not configured")
	}

	cleanQuery := strings.TrimSpace(shell.MaskSecrets(query))
	if cleanQuery == "" {
		return nil, nil
	}

	vecs, err := s.embedder.CreateEmbeddings(ctx, []string{cleanQuery})
	if err != nil {
		return nil, fmt.Errorf("embed search query: %w", err)
	}
	if len(vecs) == 0 || len(vecs[0]) == 0 {
		return nil, fmt.Errorf("empty embedding returned for search query")
	}
	queryVec := vecs[0]

	rows, err := s.db.QueryContext(
		ctx,
		`SELECT id, summary, tags, embedding, created_at FROM episodic_memories`,
	)
	if err != nil {
		return nil, fmt.Errorf("query episodic memories: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var matches []EpisodicMemory
	for rows.Next() {
		mem, ok, scanErr := scanMemoryRow(rows, queryVec, maxDistance)
		if scanErr != nil {
			return nil, scanErr
		}
		if ok {
			matches = append(matches, mem)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate episodic memories: %w", err)
	}

	sort.Slice(matches, func(i, j int) bool {
		if matches[i].Distance != matches[j].Distance {
			return matches[i].Distance < matches[j].Distance
		}
		return matches[i].ID > matches[j].ID
	})

	if topK > 0 && len(matches) > topK {
		matches = matches[:topK]
	}
	return matches, nil
}

// Clear removes all sessions, turns, and episodic memories from the local SQLite database.
func (s *SQLiteStore) Clear(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin clear tx: %w", err)
	}

	for _, stmt := range []string{
		`DELETE FROM episodic_memories`,
		`DELETE FROM turns`,
		`DELETE FROM sessions`,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("clear memory table: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit clear tx: %w", err)
	}
	return nil
}

// Close closes the underlying SQLite database connection.
func (s *SQLiteStore) Close() error {
	if s.db == nil {
		return nil
	}
	return s.db.Close()
}

func scanMemoryRow(rows *sql.Rows, queryVec []float32, maxDistance float64) (EpisodicMemory, bool, error) {
	var (
		id        int64
		summary   string
		tagsRaw   string
		blob      []byte
		createdAt string
	)
	if err := rows.Scan(&id, &summary, &tagsRaw, &blob, &createdAt); err != nil {
		return EpisodicMemory{}, false, fmt.Errorf("scan episodic memory: %w", err)
	}

	vec, err := decodeFloat32Slice(blob)
	if err != nil {
		return EpisodicMemory{}, false, err
	}
	dist, valid := cosineDistance(queryVec, vec)
	if !valid {
		return EpisodicMemory{}, false, nil
	}
	if maxDistance > 0 && dist > maxDistance {
		return EpisodicMemory{}, false, nil
	}

	var tags []string
	if tagsRaw != "" {
		_ = json.Unmarshal([]byte(tagsRaw), &tags)
	}
	parsedTime, _ := time.Parse(time.RFC3339Nano, createdAt)

	return EpisodicMemory{
		ID:        id,
		Summary:   summary,
		Tags:      tags,
		Distance:  dist,
		CreatedAt: parsedTime,
	}, true, nil
}

func cosineDistance(a, b []float32) (float64, bool) {
	if len(a) == 0 || len(a) != len(b) {
		return 0, false
	}

	var dot, normA, normB float64
	for i := range a {
		fa := float64(a[i])
		fb := float64(b[i])
		dot += fa * fb
		normA += fa * fa
		normB += fb * fb
	}
	if normA == 0 || normB == 0 {
		return 0, false
	}

	sim := dot / (math.Sqrt(normA) * math.Sqrt(normB))
	if sim > 1 {
		sim = 1
	} else if sim < -1 {
		sim = -1
	}
	return 1.0 - sim, true
}

func encodeFloat32Slice(vec []float32) []byte {
	buf := make([]byte, len(vec)*4)
	for i, v := range vec {
		binary.LittleEndian.PutUint32(buf[i*4:(i+1)*4], math.Float32bits(v))
	}
	return buf
}

func decodeFloat32Slice(blob []byte) ([]float32, error) {
	if len(blob)%4 != 0 {
		return nil, fmt.Errorf("invalid embedding blob length %d", len(blob))
	}
	vec := make([]float32, len(blob)/4)
	for i := range vec {
		bits := binary.LittleEndian.Uint32(blob[i*4 : (i+1)*4])
		vec[i] = math.Float32frombits(bits)
	}
	return vec, nil
}

func scrubTags(tags []string) []string {
	if len(tags) == 0 {
		return nil
	}
	out := make([]string, 0, len(tags))
	for _, tag := range tags {
		if clean := strings.TrimSpace(shell.MaskSecrets(tag)); clean != "" {
			out = append(out, clean)
		}
	}
	return out
}

func expandHomePath(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" || trimmed == ":memory:" {
		return trimmed
	}
	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return trimmed
		}
		if trimmed == "~" {
			return home
		}
		return filepath.Join(home, trimmed[2:])
	}
	return trimmed
}
