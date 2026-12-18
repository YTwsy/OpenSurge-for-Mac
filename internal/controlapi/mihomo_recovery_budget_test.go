package controlapi

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMihomoRecoveryBudgetSurvivesReopenAndClears(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	start := time.Now().UTC()
	saved := mihomoRecoveryBudget{RuntimeStartedAt: start, Attempts: 1}
	for _, deadline := range []time.Time{{}, start.Add(10 * time.Second)} {
		saved.RetryAfter = deadline
		if err := store.saveMihomoRecoveryBudget(saved); err != nil {
			t.Fatal(err)
		}
		got, err := NewStore(dir).loadMihomoRecoveryBudget()
		if err != nil || got != saved {
			t.Fatalf("reopened budget = %+v, %v; want %+v", got, err, saved)
		}
	}
	invalid := saved
	invalid.Attempts = mihomoRecoveryMaxAttempts + 1
	if err := store.saveMihomoRecoveryBudget(invalid); err == nil {
		t.Fatal("accepted an invalid attempt count")
	}
	if got, err := store.loadMihomoRecoveryBudget(); err != nil || got != saved {
		t.Fatalf("previous budget lost after invalid write: %+v, %v", got, err)
	}
	for i := 0; i < 2; i++ {
		if err := store.saveMihomoRecoveryBudget(mihomoRecoveryBudget{}); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := NewStore(dir).loadMihomoRecoveryBudget(); err != nil || got != (mihomoRecoveryBudget{}) {
		t.Fatalf("cleared budget = %+v, %v", got, err)
	}
}

func TestMihomoRecoveryBudgetRejectsDamagedRecord(t *testing.T) {
	store := NewStore(t.TempDir())
	for _, record := range []string{
		`{`, `{}`, `null`, `{"attempts":1}`,
		`{"runtime_started_at":"2026-12-01T12:00:00Z","attempts":0}`,
		`{"runtime_started_at":"2026-12-01T12:00:00Z","attempts":4}`,
		`{"runtime_started_at":"2026-12-01T12:00:00Z","attempts":2,"retry_after":"bad"}`,
	} {
		if err := os.WriteFile(filepath.Join(store.Dir(), mihomoRecoveryBudgetFile), []byte(record), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := store.loadMihomoRecoveryBudget(); err == nil {
			t.Errorf("accepted damaged budget %q", record)
		}
	}
}
