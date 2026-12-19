package controlapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const (
	mihomoRecoveryMaxAttempts = 3
	mihomoRecoveryBudgetFile  = "mihomo-recovery-budget.json"
)

type mihomoRecoveryBudget struct {
	RuntimeStartedAt time.Time `json:"runtime_started_at"`
	Attempts         int       `json:"attempts"`
	// RetryAfter is zero while the attempt is running. A restarted service
	// that finds this reservation starts the cooldown when it resumes.
	RetryAfter time.Time `json:"retry_after"`
}

func (b mihomoRecoveryBudget) validate() error {
	if b.RuntimeStartedAt.IsZero() || b.Attempts < 1 || b.Attempts > mihomoRecoveryMaxAttempts {
		return fmt.Errorf("invalid Mihomo recovery budget: runtime start %v, attempts %d", b.RuntimeStartedAt, b.Attempts)
	}
	return nil
}

func (s *Store) loadMihomoRecoveryBudget() (mihomoRecoveryBudget, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var b mihomoRecoveryBudget
	err := readJSON(filepath.Join(s.dir, mihomoRecoveryBudgetFile), &b)
	if errors.Is(err, os.ErrNotExist) {
		return mihomoRecoveryBudget{}, nil
	}
	if err != nil {
		return mihomoRecoveryBudget{}, err
	}
	if err := b.validate(); err != nil {
		return mihomoRecoveryBudget{}, err
	}
	return b, nil
}

func (s *Store) saveMihomoRecoveryBudget(b mihomoRecoveryBudget) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	path := filepath.Join(s.dir, mihomoRecoveryBudgetFile)
	if b == (mihomoRecoveryBudget{}) {
		err := os.Remove(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := b.validate(); err != nil {
		return err
	}
	data, err := json.Marshal(b)
	if err != nil {
		return err
	}
	return writeAtomic(path, append(data, '\n'), 0o600)
}
