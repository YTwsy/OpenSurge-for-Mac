package controlapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"

	"open-mihomo-gateway/internal/config"
	"open-mihomo-gateway/internal/gateway"
	"open-mihomo-gateway/internal/runtime"
)

// A stop outside the Control Service (including preinstall) cannot write the
// user's journal. Only advance a real takeover, never a repeated stop.
func activeTakeover(stage string) bool {
	switch stage {
	case RecoveryGatewayActive, RecoveryClientValidated, RecoveryClientValidationSkipped:
		return true
	}
	return false
}

func (s *Server) recordGatewayTransition(action, topology string) error {
	if topology != config.GatewayModeSameWiFiDHCP || (action != "start" && action != "stop") {
		return nil
	}
	state, err := s.store.Recovery()
	if err != nil {
		// Never replace a damaged journal with a synthetic snapshot on stop.
		var readErr *os.PathError
		if action == "stop" && !errors.As(err, &readErr) {
			return nil
		}
		return err
	}
	if action == "stop" {
		if !activeTakeover(state.Stage) || state.NetworkSnapshot == nil || state.SchemaVersion > SchemaVersion || (state.Topology != "" && state.Topology != topology) {
			return nil
		}
		state.Stage = RecoveryGatewayStopped
	} else {
		state.Stage = RecoveryGatewayActive
		state.ClientValidationSkipped = false
	}
	state.Topology = topology
	state.Required = true
	return s.store.SaveRecovery(state)
}

func (s *Server) confirmedStopped(ctx context.Context, cfg config.Config) bool {
	if busy, err := gateway.LifecycleOperationInProgress(cfg); err != nil || busy {
		return false
	}
	if _, exists, err := runtime.LoadState(runtime.NewPaths(cfg).StateFile); err != nil || exists {
		return false
	}
	status, err := s.gatewayStatus(ctx, cfg)
	if err != nil || status.Gateway != "stopped" || status.RuntimeState != "none" {
		return false
	}
	busy, err := gateway.LifecycleOperationInProgress(cfg)
	return err == nil && !busy
}

// Do this once when the service starts, never while polling an overview.
// No DHCP or other network setting is changed by this reconciliation.
func (s *Server) resumeStoppedTakeover(ctx context.Context) error {
	state, err := s.store.Recovery()
	if err != nil || !activeTakeover(state.Stage) {
		return nil
	}
	cfg, err := config.LoadRecovery(s.configPath)
	if err != nil || !activeTakeover(s.recoveryView(cfg).Stage) || !s.confirmedStopped(ctx, cfg) {
		return nil
	}
	return s.recordGatewayTransition("stop", cfg.Gateway.Mode)
}

func recoveryTerminal(stage string) bool {
	return stage == RecoveryIdle || stage == RecoveryComplete || stage == RecoveryCompleteStatic
}

// review_required is a presentation state only. Preserve the original bytes
// until an operator has checked the network and explicitly archives the record.
func (s *Server) recoveryView(cfg config.Config) RecoveryState {
	state, err := s.store.Recovery()
	return recoveryForConfig(cfg, state, err)
}

func recoveryForConfig(cfg config.Config, state RecoveryState, err error) RecoveryState {
	if err == nil && state.SchemaVersion >= 0 && state.SchemaVersion <= SchemaVersion {
		if recoveryTerminal(state.Stage) && !state.Required {
			return state
		}
		switch state.Stage {
		case RecoveryPrepared, RecoveryApplyingStatic, RecoveryMacStatic, RecoveryRouterDHCPDisabledConfirmed,
			RecoveryGatewayActive, RecoveryClientValidated, RecoveryClientValidationSkipped, RecoveryGatewayStopped, RecoveryRouterDHCPRestored:
			snap := state.NetworkSnapshot
			if cfg.Gateway.Mode == config.GatewayModeSameWiFiDHCP && (state.Topology == "" || state.Topology == cfg.Gateway.Mode) &&
				snap != nil && snap.NetworkService != "" && snap.Interface != "" && snap.Interface == cfg.Gateway.Interface {
				state.Required = true
				return state
			}
		}
	}
	return RecoveryState{SchemaVersion: SchemaVersion, Stage: RecoveryReview, Required: true}
}

// Serialize the read, network action and durable transition with gateway
// operations. The store's individual file mutex cannot cover this interval.
func (s *Server) recoveryMutation(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.lifecycleMu.TryLock() {
			writeError(w, http.StatusConflict, "operation_in_progress", "another gateway or network operation is running")
			return
		}
		defer s.lifecycleMu.Unlock()
		next(w, r)
	}
}

// An old journal alone does not authorize changing network settings. A
// previous process may have stopped after starting DHCP but before saving
// gateway_active. Keep stop available and require it before continuing.
func (s *Server) stoppedRecoveryMutation(next http.HandlerFunc) http.HandlerFunc {
	return s.recoveryMutation(func(w http.ResponseWriter, r *http.Request) {
		cfg, err := config.LoadRecovery(s.configPath)
		if err != nil || !s.confirmedStopped(r.Context(), cfg) {
			writeError(w, http.StatusConflict, "gateway_not_stopped", "confirm the gateway is stopped before continuing network recovery")
			return
		}
		if s.recoveryView(cfg).Stage == RecoveryReview {
			writeError(w, http.StatusConflict, "recovery_precondition", "review the incomplete recovery record on this Mac")
			return
		}
		next(w, r)
	})
}

func (s *Server) handleArchiveRecovery(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Confirmed bool `json:"confirmed"`
	}
	if err := decodeJSON(r, &request, 64<<10); err != nil || !request.Confirmed {
		writeError(w, http.StatusUnprocessableEntity, "manual_confirmation_required", "check router DHCP and the Mac network configuration before archiving")
		return
	}
	cfg, err := config.LoadRecovery(s.configPath)
	if err != nil || !s.confirmedStopped(r.Context(), cfg) {
		writeError(w, http.StatusConflict, "gateway_not_stopped", "confirm the gateway is stopped before archiving")
		return
	}
	view := s.recoveryView(cfg)
	if view.Stage != RecoveryReview && view.Stage != RecoveryApplyingStatic {
		writeError(w, http.StatusConflict, "recovery_precondition", "use the available recovery steps for this record")
		return
	}
	if err := s.store.archiveRecovery(cfg.Gateway.Mode); err != nil {
		writeError(w, http.StatusInternalServerError, "recovery_archive_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.recoveryView(cfg))
}

func (s *Store) archiveRecovery(topology string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	dir, err := os.MkdirTemp(s.dir, "recovery-archive-")
	if err != nil {
		return err
	}
	for _, name := range []string{"recovery.json", "WIFI-DHCP-RECOVERY-CARD.txt"} {
		data, err := os.ReadFile(filepath.Join(s.dir, name))
		if name != "recovery.json" && errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if err := writeAtomic(filepath.Join(dir, name), data, 0600); err != nil {
			return err
		}
	}
	return s.saveRecoveryLocked(RecoveryState{Stage: RecoveryIdle, Topology: topology,
		RecoveryNotes: fmt.Sprintf("Operator reviewed network settings. Original data archived in %s. No network changes or DHCP verification performed.", filepath.Base(dir))})
}
