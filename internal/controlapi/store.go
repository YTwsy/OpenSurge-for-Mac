package controlapi

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type Store struct {
	dir string
	mu  sync.Mutex
}

func NewStore(dir string) *Store { return &Store{dir: dir} }

func (s *Store) Dir() string { return s.dir }

func (s *Store) Ensure() error {
	for _, dir := range []string{s.dir, filepath.Join(s.dir, "sources"), filepath.Join(s.dir, "operations"), filepath.Join(s.dir, "exports")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) Token() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	path := filepath.Join(s.dir, "control-token")
	data, err := os.ReadFile(path)
	if err == nil {
		return string(data), nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	token := hex.EncodeToString(buf)
	if err := writeAtomic(path, []byte(token), 0o600); err != nil {
		return "", err
	}
	return token, nil
}

func defaultUIPreferences() UIPreferences {
	return UIPreferences{SchemaVersion: SchemaVersion, Language: UILanguageSystem}
}

func validUILanguage(language string) bool {
	switch language {
	case UILanguageSystem, UILanguageZHCHS, UILanguageEN:
		return true
	default:
		return false
	}
}

func (s *Store) UIPreferences() (UIPreferences, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	preferences := defaultUIPreferences()
	err := readJSON(filepath.Join(s.dir, "preferences.json"), &preferences)
	if errors.Is(err, os.ErrNotExist) {
		return defaultUIPreferences(), nil
	}
	if err != nil {
		return UIPreferences{}, err
	}
	if !validUILanguage(preferences.Language) {
		return UIPreferences{}, fmt.Errorf("unsupported UI language %q", preferences.Language)
	}
	preferences.SchemaVersion = SchemaVersion
	return preferences, nil
}

func (s *Store) SaveUIPreferences(preferences UIPreferences) error {
	if !validUILanguage(preferences.Language) {
		return fmt.Errorf("unsupported UI language %q", preferences.Language)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	preferences.SchemaVersion = SchemaVersion
	data, err := json.MarshalIndent(preferences, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(s.dir, "preferences.json"), append(data, '\n'), 0o600)
}

type tailscaleDiscoveryCache struct {
	SavedAt   time.Time                  `json:"saved_at"`
	Discovery TailscaleDiscoveryResponse `json:"discovery"`
}

func (s *Store) TailscaleDiscovery() (TailscaleDiscoveryResponse, time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var cache tailscaleDiscoveryCache
	if err := readJSON(filepath.Join(s.dir, "tailscale-discovery.json"), &cache); err != nil {
		return TailscaleDiscoveryResponse{}, time.Time{}, err
	}
	return cache.Discovery, cache.SavedAt, nil
}

func (s *Store) SaveTailscaleDiscovery(discovery TailscaleDiscoveryResponse, savedAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	discovery.SchemaVersion = SchemaVersion
	discovery.Cached = false
	discovery.CachedAt = nil
	discovery.Error = ""
	discovery.SubnetRouteConflicts = []TailscaleSubnetRouteConflict{}
	cache := tailscaleDiscoveryCache{SavedAt: savedAt.UTC(), Discovery: discovery}
	data, err := json.MarshalIndent(cache, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(s.dir, "tailscale-discovery.json"), append(data, '\n'), 0o600)
}

func (s *Store) Recovery() (RecoveryState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var state RecoveryState
	err := readJSON(filepath.Join(s.dir, "recovery.json"), &state)
	if errors.Is(err, os.ErrNotExist) {
		return RecoveryState{SchemaVersion: SchemaVersion, Stage: RecoveryIdle}, nil
	}
	if err != nil {
		// Never act on the partially decoded fields of a damaged journal.
		return RecoveryState{}, err
	}
	// Older versions could have already changed the Mac while still reporting
	// prepared. Retain their bytes and require retry or explicit review.
	if state.Stage == RecoveryPrepared && !state.StaticIntentTracked {
		state.Stage, state.Required = RecoveryApplyingStatic, true
	}
	return state, nil
}

func (s *Store) SaveRecovery(state RecoveryState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveRecoveryLocked(state)
}

func (s *Store) saveRecoveryLocked(state RecoveryState) error {
	state.SchemaVersion = SchemaVersion
	state.UpdatedAt = time.Now().UTC()
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(s.dir, "recovery.json"), append(data, '\n'), 0o600)
}

func (s *Store) SaveRecoveryCard(state RecoveryState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if state.NetworkSnapshot == nil {
		return fmt.Errorf("recovery card requires a network snapshot")
	}
	snapshot := state.NetworkSnapshot
	card := fmt.Sprintf(`OpenSurge for Mac - 同一 LAN DHCP 恢复卡

创建时间：%s
网络服务：%s
接口：%s
原始 IPv4：%s
子网掩码：%s
原始路由器：%s
原始 DNS：%s

推荐恢复顺序：
1. 在浏览器打开原始路由器地址，登录路由器管理后台。
2. 进入 LAN / 网络设置 / DHCP 服务器，重新开启路由器 DHCP 并保存；保留路由器 LAN IP 不变。
3. 确认另一台设备能够从路由器自动获得 IPv4、网关和 DNS。
4. 回到 OpenSurge 执行 OFFER 探测，再将 Mac 网络服务恢复为自动 DHCP；也可在终端运行：
   networksetup -setdhcp %q
   networksetup -setdnsservers %q Empty
5. 让客户端重新连接该 LAN（Wi-Fi 设备重连 Wi-Fi；有线设备重新获取地址），确认自动获取地址并能访问互联网。

重要：恢复自动获取的路径必须先确认路由器 DHCP 已恢复并通过 OFFER 探测，再把 Mac 切回自动 DHCP。
如果主动 OFFER 探测不可用，只能在人工确认路由器 DHCP 已恢复后，使用 Web GUI 中明确标注的
“跳过 OFFER 探测并恢复 Mac 自动 DHCP”兜底；该动作仍会真实恢复 Mac DHCP，不会只改状态标记。

如果你明确要让 Mac 长期保持当前静态 IPv4，可在 OpenSurge 网关停止后使用 Web GUI 的
“保留静态 IP 并结束”跳过路由器 DHCP 探测和 Mac 自动 DHCP 恢复。此选择不会验证或恢复
其他客户端的自动获取能力；其他设备必须使用有效静态配置，或由另一个 DHCP 服务器提供地址。
`, time.Now().UTC().Format(time.RFC3339), snapshot.NetworkService, snapshot.Interface, snapshot.IPv4, snapshot.SubnetMask, snapshot.Router, strings.Join(snapshot.DNS, ", "), snapshot.NetworkService, snapshot.NetworkService)
	return writeAtomic(filepath.Join(s.dir, "WIFI-DHCP-RECOVERY-CARD.txt"), []byte(card), 0o600)
}

func (s *Store) RecoveryCard() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return os.ReadFile(filepath.Join(s.dir, "WIFI-DHCP-RECOVERY-CARD.txt"))
}

func (s *Store) DiscardPreparedRecovery(topology string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	var current RecoveryState
	if err := readJSON(filepath.Join(s.dir, "recovery.json"), &current); err != nil {
		return err
	}
	if current.Stage != RecoveryPrepared || !current.StaticIntentTracked {
		return fmt.Errorf("only prepared recovery data can be discarded")
	}
	if err := s.saveRecoveryLocked(RecoveryState{SchemaVersion: SchemaVersion, Stage: RecoveryIdle, Topology: topology}); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(s.dir, "WIFI-DHCP-RECOVERY-CARD.txt")); err != nil && !errors.Is(err, os.ErrNotExist) {
		_ = s.saveRecoveryLocked(current)
		return err
	}
	return nil
}

func (s *Store) SaveOperation(op Operation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveOperationLocked(op)
}

func (s *Store) CreateOperation(op Operation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !validOperationID(op.ID) {
		return fmt.Errorf("invalid operation id")
	}
	if _, err := os.Stat(filepath.Join(s.dir, "operations", op.ID+".json")); err == nil {
		return errOperationExists
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return s.saveOperationLocked(op)
}

func (s *Store) saveOperationLocked(op Operation) error {
	if !validOperationID(op.ID) {
		return fmt.Errorf("invalid operation id")
	}
	data, err := json.MarshalIndent(op, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(s.dir, "operations", op.ID+".json"), append(data, '\n'), 0o600)
}

func (s *Store) Operation(id string) (Operation, error) {
	var op Operation
	if !validOperationID(id) {
		return op, fmt.Errorf("invalid operation id")
	}
	err := readJSON(filepath.Join(s.dir, "operations", id+".json"), &op)
	return op, err
}

func (s *Store) Operations(limit int) ([]Operation, error) {
	entries, err := os.ReadDir(filepath.Join(s.dir, "operations"))
	if err != nil {
		return nil, err
	}
	operations := make([]Operation, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		var operation Operation
		if err := readJSON(filepath.Join(s.dir, "operations", entry.Name()), &operation); err == nil {
			operations = append(operations, operation)
		}
	}
	sort.Slice(operations, func(i, j int) bool { return operations[i].UpdatedAt.After(operations[j].UpdatedAt) })
	if limit > 0 && len(operations) > limit {
		operations = operations[:limit]
	}
	return operations, nil
}

func (s *Store) Sources() ([]Source, error) {
	var sources []Source
	err := readJSON(filepath.Join(s.dir, "sources.json"), &sources)
	if errors.Is(err, os.ErrNotExist) {
		return []Source{}, nil
	}
	return sources, err
}

func (s *Store) SaveSources(sources []Source) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := json.MarshalIndent(sources, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(s.dir, "sources.json"), append(data, '\n'), 0o600)
}

func (s *Store) ProfileOverlay() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return os.ReadFile(filepath.Join(s.dir, "global-profile-overlay.yaml"))
}

func (s *Store) SaveProfileOverlay(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return writeAtomic(filepath.Join(s.dir, "global-profile-overlay.yaml"), data, 0o600)
}

func readJSON(path string, value any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, value)
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".opensurge-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpPath, mode); err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}
