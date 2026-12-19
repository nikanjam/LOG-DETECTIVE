package identity

import (
	"os"
	"path/filepath"

	"github.com/google/uuid"
	"github.com/nikanjam/LOG-DETECTIVE/internal/state"
)

func LoadOrCreate(dataDir string, store *state.Store) (string, error) {
	if existing, err := store.Meta("agent_id"); err != nil {
		return "", err
	} else if existing != "" {
		return existing, nil
	}
	id := uuid.NewString()
	dir := filepath.Join(dataDir, "identity")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "agent.id")
	if err := os.WriteFile(path, []byte(id+"\n"), 0o600); err != nil {
		return "", err
	}
	if err := store.SetMeta("agent_id", id); err != nil {
		return "", err
	}
	return id, nil
}
