// @vitest-environment jsdom
import { selectOption } from './test/select'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ControlConfig, CustomDNSDraft, GatewayPlan, Overview, ProfileOverlay, Source } from './types'

vi.mock('./api', () => ({
  authenticationRequiredEvent: 'opensurge:authentication-required',
  RequestError: class RequestError extends Error {
    constructor(public status: number, public code: string, message: string) { super(message) }
  },
  waitForOperation: vi.fn(async () => ({ id: 'gateway-operation', kind: 'start', state: 'succeeded' })),
  watchOperations: vi.fn(() => () => {}),
  api: {
    overview: vi.fn(),
    config: vi.fn(async () => ({
      schema_version: 1, revision: 'config-revision',
      gateway: { mode: 'same_wifi_dhcp', interface: 'en0', lan_ip: '192.168.1.20', lan_prefix_len: 24, upstream_interface: 'en0' },
      dhcp: { enabled: true, range_start: '192.168.1.120', range_end: '192.168.1.199', lease_time: '12h', domain: 'lan', bypass_gateway: '192.168.1.1', bypass_dns: ['192.168.1.1'] },
      dns: { listen: '192.168.1.20', upstream: '1.1.1.1', ipv6: false }, mihomo: { store_fake_ip: true, sniffer_enabled: false }, transparent: { mode: 'tun', strict_route: false, tun_ipv6: 'off' }, local_system_proxy: { enabled: false },
      device_policy: { enabled: false, protected_ipv4: [] },
    })),
    networkInterfaces: vi.fn(async () => ({
      schema_version: 1,
      interfaces: [
        { interface: 'en0', network_service: 'Wi-Fi', ipv6_link_local: 'fe80::100' },
        { interface: 'en7', network_service: 'USB LAN', ipv6_link_local: 'fe80::700' },
      ],
    })),
    networkDefaults: vi.fn(),
    saveConfig: vi.fn(),
    gateway: vi.fn(),
    setSleepPrevention: vi.fn(),
    setUIPreferences: vi.fn(async (preferences: { language: 'system' | 'zh-Hans' | 'en' }) => ({ schema_version: 1, ...preferences })),
    operation: vi.fn(),
    gatewayPlan: vi.fn(async () => ({
      schema_version: 1,
      revision: 'config-revision',
      topology: 'same_wifi_dhcp',
      snapshot: {
        network_service: 'Wi-Fi', interface: 'en0', ipv4: '192.168.1.20',
        subnet_mask: '255.255.255.0', router: '192.168.1.1', dns: ['192.168.1.1'], ipv6_default: false,
      },
      protected_ipv4: ['192.168.1.1', '192.168.1.20'],
      dhcp_servers: [], warnings: [], blockers: [],
    })),
    recovery: vi.fn(),
    prepareRecovery: vi.fn(),
    archiveRecovery: vi.fn(),
    discardRecovery: vi.fn(),
    abandonTakeover: vi.fn(),
    applyStatic: vi.fn(),
    probeDHCP: vi.fn(),
    confirmRouterRestored: vi.fn(),
    finishRecoveryManually: vi.fn(),
    finishRecoveryKeepingStatic: vi.fn(),
    restoreMacDHCP: vi.fn(),
    validateClient: vi.fn(),
    skipClientValidation: vi.fn(),
    sources: vi.fn(async () => ({ revision: 'config-revision', sources: [] })),
	tailscale: vi.fn(async () => ({
      schema_version: 1,
      revision: 'config-revision',
      settings: {
        enabled: false,
        display_name: 'Tailnet',
        hostname: 'opensurge-mac',
        control_url: 'https://controlplane.tailscale.com',
        accept_routes: false,
        magic_dns_suffixes: [],
        peer_cidrs: [],
        subnet_routes: [],
        allow_mac: true,
        allow_all_devices: false,
        allowed_devices: [],
        exit_node: '',
        exit_node_allow_lan_access: false,
      },
      auth_key_present: false,
      identity_present: false,
      gateway_active: false,
      runtime_state: 'disabled',
      selectable_exit: false,
		warnings: [],
	})),
	tailscaleDiscovery: vi.fn(async () => ({ schema_version: 1, available: false, magic_dns: false, peers: [] })),
	saveTailscale: vi.fn(),
	forgetTailscaleIdentity: vi.fn(),
	customDNS: vi.fn(async () => ({ schema_version: 1, revision: 'dns-revision', document: { schema_version: 1, enabled: false, yaml: 'hosts: {}\ndns: {}\n' }, desired: true, applied: false, hosts: 0, policies: 0 })),
    saveCustomDNS: vi.fn(),
    previewCustomDNS: vi.fn(),
    profileOverlay: vi.fn(async () => ({
      schema_version: 1,
      revision: 'overlay-revision',
      yaml: 'schema-version: 1\nenabled: false\n',
      document: {
        schema_version: 1,
        enabled: false,
        rules: { prepend: [], append_before_match: [] },
        proxies: { add: [], replace: [] },
        proxy_providers: { add: {}, replace: {} },
        proxy_groups: { add: [], replace: [], patch: [] },
        rule_providers: { add: {}, replace: {} },
        dns: { merge: {}, append: {} },
      },
      desired: true,
      applied: false,
      validation: '附加配置未启用',
    })),
	saveProfileOverlayDocument: vi.fn(),
	saveProfileOverlayYAML: vi.fn(),
	sourcePreview: vi.fn(),
    importURL: vi.fn(),
    importFile: vi.fn(),
    deleteSource: vi.fn(),
    refreshSource: vi.fn(),
    applySource: vi.fn(),
    sourceSnapshotLocation: vi.fn(),
    revealSourceSnapshot: vi.fn(),
    exportSourceSnapshot: vi.fn(),
    devices: vi.fn(async () => ({ devices: [], leases: [], drift: false, applied: false })),
    connections: vi.fn(),
    deviceTraffic: vi.fn(async () => ({ schema_version: 1, revision: 'r', sampled_at: '2026-07-13T00:00:00Z', scope: 'active_sessions', gateway_local: { ip: '192.168.1.20', mac: '', online: false, active_connections: 0, upload: 0, download: 0, upload_rate: 0, download_rate: 0, identity_source: 'gateway_local', transport: 'tun' }, devices: [], totals: { devices: 0, active_connections: 0, upload: 0, download: 0, upload_rate: 0, download_rate: 0 }, gateway_rates: { upload: 0, download: 0 }, unidentified_device_connections: 0, unclassified_connections: 0, unmatched_connections: 0 })),
    policies: vi.fn(async () => ({ groups: [] })),
    policyWorkspace: vi.fn(async () => ({ schema_version: 1, mode: 'prepared', revision: 'workspace-1', groups: [], health: { schema_version: 1, test_url: 'https://www.gstatic.com/generate_204', proxies: [] } })),
    selectPolicy: vi.fn(),
    localRouting: vi.fn(async () => ({ schema_version: 1, mode: 'rule', available_modes: ['rule', 'direct'], udp_behavior: 'rules', transports: ['tun', 'loopback_explicit_proxy'], new_connections_only: true, consistent: true })),
    setLocalRouting: vi.fn(),
    devicePolicy: vi.fn(async () => null),
    saveDevicePolicy: vi.fn(),
    selectDevicePolicy: vi.fn(),
    proxyHealth: vi.fn(async () => ({ schema_version: 1, test_url: 'https://www.gstatic.com/generate_204', proxies: [] })),
    testProxyHealth: vi.fn(async () => ({ schema_version: 1, test_url: 'https://www.gstatic.com/generate_204', results: [] })),
    connectivity: vi.fn(async () => ({ schema_version: 1, source: 'gateway_mihomo', scope: 'local_mac_runtime', rounds: 3, targets: [], results: [] })),
    testConnectivity: vi.fn(async () => ({ schema_version: 1, source: 'gateway_mihomo', scope: 'local_mac_runtime', rounds: 3, targets: [], results: [] })),
    refreshProvider: vi.fn(),
    doctorStatus: vi.fn(async () => ({ schema_version: 1, state: 'idle', current: true, checks: [], healthy: false })),
    runDoctor: vi.fn(),
    diagnostics: vi.fn(async () => ({ revision: 'r', connections: { upload_total: 0, download_total: 0, connections: [] }, logs: {}, operations: [], recovery: { stage: 'idle', required: false } })),
  },
}))

import { api, RequestError, waitForOperation } from './api'
import { App } from './App'
import { clearOperations, recordOperation } from './operations'
import { setBrowserSession } from './lanAccess'

const overview: Overview = {
  schema_version: 1,
  revision: 'config-revision',
  topology: 'same_wifi_dhcp',
  drift: false,
  warnings: [],
  status: {
    gateway: 'stopped', interface: 'en0', lan_ip: '192.168.1.20', dhcp: 'stopped',
    dhcp_enabled: true, mihomo: 'stopped', pf_anchor: 'unloaded', forwarding: 'disabled', ipv4_takeover: 'stopped', ipv6_takeover: 'disabled',
    dns_ipv6: false, tun_ipv6_requested: 'off', ipv6_packet: 'disabled', native_ipv6_available: false, client_count: 0,
  },
  doctor: [], doctor_healthy: true, leases: [], policies: [],
  providers: { proxy_providers: [], rule_providers: [] },
  recovery: {
    stage: 'prepared', topology: 'same_wifi_dhcp', required: true,
    network_snapshot: {
      network_service: 'Wi-Fi', interface: 'en0', ipv4: '192.168.1.10', subnet_mask: '255.255.255.0',
      router: '192.168.1.1', dns: ['192.168.1.1', '1.1.1.1'], ipv6_default: false,
    },
  },
  sleep_prevention: { enabled: false, active: false },
}

function overlayForApp(overrides: Partial<ProfileOverlay> = {}): ProfileOverlay {
  return {
    schema_version: 1,
    revision: 'overlay-revision',
    yaml: 'schema-version: 1\nenabled: false\n',
    document: {
      schema_version: 1,
      enabled: false,
      rules: { prepend: [], append_before_match: [] },
      proxies: { add: [], replace: [] },
      proxy_providers: { add: {}, replace: {} },
      proxy_groups: { add: [], replace: [], patch: [] },
      rule_providers: { add: {}, replace: {} },
      dns: { merge: {}, append: {} },
    },
    desired: true,
    applied: false,
    validation: '附加配置结构有效',
    ...overrides,
  }
}

function configFor(mode: ControlConfig['gateway']['mode']): ControlConfig {
  return {
    schema_version: 1, revision: 'config-revision',
    gateway: { mode, interface: 'en0', lan_ip: '192.168.1.20', lan_prefix_len: 24, upstream_interface: 'en0' },
    dhcp: { enabled: mode !== 'same_lan', range_start: '192.168.1.120', range_end: '192.168.1.199', lease_time: '12h', domain: 'lan', bypass_gateway: mode === 'same_wifi_dhcp' ? '192.168.1.1' : '', bypass_dns: mode === 'same_wifi_dhcp' ? ['192.168.1.1'] : [] },
    dns: { listen: '192.168.1.20', upstream: '1.1.1.1', ipv6: false }, mihomo: { store_fake_ip: true, sniffer_enabled: false }, transparent: { mode: 'tun', strict_route: false, tun_ipv6: 'off' }, local_system_proxy: { enabled: false },
    device_policy: { enabled: false, protected_ipv4: [] },
  }
}

function installerSeedConfig(): ControlConfig {
  return {
    schema_version: 1, revision: 'installer-seed-revision',
    gateway: { mode: 'isolated_lan', interface: 'en0', lan_ip: '192.168.50.1', lan_prefix_len: 24, upstream_interface: 'en0' },
    dhcp: { enabled: true, range_start: '192.168.50.100', range_end: '192.168.50.200', lease_time: '12h', domain: 'lan', bypass_gateway: '', bypass_dns: [] },
    dns: { listen: '192.168.50.1', upstream: '127.0.0.1#1053', ipv6: false }, mihomo: { store_fake_ip: true, sniffer_enabled: false }, transparent: { mode: 'off', strict_route: false, tun_ipv6: 'off' }, local_system_proxy: { enabled: false },
    device_policy: { enabled: false, protected_ipv4: [] },
  }
}

function overviewFor(mode: ControlConfig['gateway']['mode'], gateway: string): Overview {
  return {
    ...overview,
    topology: mode,
    status: { ...overview.status, gateway, dhcp_enabled: mode !== 'same_lan' },
    recovery: { stage: 'idle', topology: mode, required: false },
  }
}

function gatewayPlanForTest(): GatewayPlan {
  return {
    schema_version: 1,
    revision: 'config-revision',
    topology: 'same_wifi_dhcp',
    snapshot: {
      network_service: 'Wi-Fi', interface: 'en0', ipv4: '192.168.1.20',
      subnet_mask: '255.255.255.0', router: '192.168.1.1', dns: ['192.168.1.1'], ipv6_default: false,
    },
    protected_ipv4: ['192.168.1.1', '192.168.1.20'],
    dhcp_servers: [], warnings: [], blockers: [],
  }
}

function dnsForApp(overrides: Partial<CustomDNSDraft> = {}): CustomDNSDraft {
  return { schema_version: 1, revision: 'dns-revision', document: { schema_version: 1, enabled: false, yaml: 'hosts: {}\ndns: {}\n' }, desired: true, applied: false, hosts: 0, policies: 0, ...overrides }
}

function sourceForDNS(): Source {
  return {
    id: 'home', name: 'Home', kind: 'mihomo_profile', origin: 'file:home.yaml', digest: 'current', size: 100,
    valid: true, validation: 'valid', desired: true, applied: true, versions: [], imported_at: '2026-10-18T00:00:00Z',
    diff: { proxies_added: [], proxies_removed: [], groups_added: [], groups_removed: [], proxy_providers_added: [], proxy_providers_removed: [], rule_providers_added: [], rule_providers_removed: [], rule_count_delta: 0 },
    inventory: { proxies: [], proxy_providers: [], proxy_groups: [], rule_providers: [], rule_count: 1, terminal_match: true, warnings: [] },
    overlay_compatible: true,
  }
}

describe('OpenSurge app shell', () => {
  const scrollIntoView = vi.fn()
  const scrollTo = vi.fn()
  const originalShowModal = Object.getOwnPropertyDescriptor(HTMLDialogElement.prototype, 'showModal')
  const originalClose = Object.getOwnPropertyDescriptor(HTMLDialogElement.prototype, 'close')

  beforeEach(() => {
    setBrowserSession({ mode: 'local' })
    clearOperations()
    window.history.replaceState({}, '', '/dashboard')
    window.localStorage.clear()
    delete document.documentElement.dataset.theme
    Object.defineProperty(HTMLElement.prototype, 'scrollIntoView', { configurable: true, value: scrollIntoView })
    Object.defineProperty(window, 'scrollTo', { configurable: true, value: scrollTo })
    Object.defineProperty(HTMLDialogElement.prototype, 'showModal', { configurable: true, value: function(this: HTMLDialogElement) { this.open = true } })
    Object.defineProperty(HTMLDialogElement.prototype, 'close', { configurable: true, value: function(this: HTMLDialogElement) { this.open = false } })
    Object.defineProperty(document.documentElement, 'scrollHeight', { configurable: true, value: 2400 })
    scrollIntoView.mockReset()
    scrollTo.mockReset()
    vi.mocked(api.overview).mockResolvedValue(overview)
    vi.mocked(api.gatewayPlan).mockResolvedValue(gatewayPlanForTest())
    vi.mocked(api.config).mockResolvedValue(configFor('same_wifi_dhcp'))
    vi.mocked(api.sources).mockResolvedValue({ revision: 'config-revision', sources: [] })
    vi.mocked(api.profileOverlay).mockResolvedValue(overlayForApp())
    vi.mocked(api.customDNS).mockResolvedValue(dnsForApp())
    vi.mocked(api.deviceTraffic).mockResolvedValue({ schema_version: 1, revision: 'r', sampled_at: '2026-07-13T00:00:00Z', scope: 'active_sessions', gateway_local: { ip: '192.168.1.20', mac: '', online: false, active_connections: 0, upload: 0, download: 0, upload_rate: 0, download_rate: 0, identity_source: 'gateway_local', transport: 'tun' }, devices: [], totals: { devices: 0, active_connections: 0, upload: 0, download: 0, upload_rate: 0, download_rate: 0 }, gateway_rates: { upload: 0, download: 0 }, unidentified_device_connections: 0, unclassified_connections: 0, unmatched_connections: 0 })
  })
  afterEach(() => { cleanup(); vi.clearAllMocks(); vi.unstubAllGlobals(); setBrowserSession({ mode: 'local' }); document.querySelector('meta[name="opensurge-desktop-session"]')?.remove() })
  afterEach(() => {
    if (originalShowModal) Object.defineProperty(HTMLDialogElement.prototype, 'showModal', originalShowModal)
    else Reflect.deleteProperty(HTMLDialogElement.prototype, 'showModal')
    if (originalClose) Object.defineProperty(HTMLDialogElement.prototype, 'close', originalClose)
    else Reflect.deleteProperty(HTMLDialogElement.prototype, 'close')
  })

  it('keeps the sidebar running when saved configuration is pending', async () => {
    vi.mocked(api.overview).mockResolvedValue({ ...overview, drift: true, doctor_healthy: false,
      status: { ...overview.status, gateway: 'running' },
      presentation: { state: 'running', busy: false, config_pending: true, diagnosis_warning: true },
    })
    render(<App />)
    const summary = await screen.findByRole('button', { name: '快捷设置：正在运行' })
    expect(within(summary).getByText('有配置待应用，当前仍使用原配置')).toBeTruthy()
    expect(summary.textContent).not.toContain('运行异常')
  })

  it('uses lifecycle progress in the sidebar even when raw components are incomplete', async () => {
    vi.mocked(api.overview).mockResolvedValue({ ...overview, drift: true,
      status: { ...overview.status, gateway: 'degraded', ipv4_takeover: 'failed' },
      presentation: { state: 'starting', phase: 'starting_mihomo', busy: true, config_pending: true, diagnosis_warning: false },
    })
    render(<App />)
    const summary = await screen.findByRole('button', { name: '快捷设置：正在启动' })
    expect(within(summary).getByText('启动 Mihomo 并等待就绪')).toBeTruthy()
    expect(summary.querySelector('.status-dot.transition')).toBeTruthy()
    expect(summary.textContent).not.toContain('运行异常')
    const card = screen.getByRole('article', { name: '网关状态' })
    expect(within(card).getByText('正在应用…')).toBeTruthy()
    expect(within(card).getByText('尚未就绪')).toBeTruthy()
    expect(card.textContent).not.toContain('运行异常')
  })

  it('cannot replace a completed operation snapshot with a delayed partial sample', async () => {
    let release!: (value: Overview) => void
    vi.mocked(api.overview).mockImplementationOnce(() => new Promise(resolve => { release = resolve }))
      .mockResolvedValueOnce({ ...overview, status: { ...overview.status, gateway: 'running' }, presentation: { state: 'running', busy: false, config_pending: false, diagnosis_warning: false } })
    render(<App />)
    expect(screen.getByRole('button', { name: '快捷设置：正在连接…' })).toBeTruthy()
    act(() => recordOperation({ id: 'status-race', kind: 'start', state: 'succeeded', created_at: new Date().toISOString() }))
    await screen.findByRole('button', { name: '快捷设置：正在运行' })
    await act(async () => release({ ...overview, status: { ...overview.status, gateway: 'degraded' } }))
    expect(screen.getByRole('button', { name: '快捷设置：正在运行' })).toBeTruthy()
    expect(screen.queryByRole('button', { name: '快捷设置：运行异常' })).toBeNull()
  })

  it('marks a failed fresh read unavailable while retaining the page content', async () => {
    render(<App />)
    await screen.findByRole('button', { name: '快捷设置：已停止' })
    vi.mocked(api.overview).mockRejectedValueOnce(new Error('service offline'))
    act(() => recordOperation({ id: 'offline-status', kind: 'stop', state: 'succeeded' }))
    await screen.findByRole('button', { name: '快捷设置：无法连接后台服务' })
    expect(screen.getByRole('heading', { name: '全屋网关，一眼可见' })).toBeTruthy()
  })

  it('stops background updates and explains how to reconnect when authentication expires', async () => {
    const close = vi.fn()
    class TestEventSource {
      constructor(_url: string) {}
      addEventListener() {}
      close() { close() }
    }
    vi.stubGlobal('EventSource', TestEventSource)
    vi.mocked(api.overview).mockRejectedValueOnce(new RequestError(401, 'authentication_required', 'expired'))

    render(<App />)

    expect(await screen.findByRole('heading', { name: 'Web GUI 与 OpenSurge 的安全连接已过期' })).toBeTruthy()
    expect(screen.getByText('请点击 macOS 菜单栏中的 OpenSurge 图标，然后选择“打开 OpenSurge 面板”。')).toBeTruthy()
    expect(screen.queryByRole('button', { name: '重试' })).toBeNull()
    await waitFor(() => expect(close).toHaveBeenCalled())
  })

  it('keeps flat status visible and exposes quick controls only when expanded', async () => {
    render(<App />)
    const disclosure = await screen.findByRole('button', { name: /^快捷设置：/ })
    expect(disclosure.getAttribute('aria-expanded')).toBe('false')
    expect(disclosure.textContent).toContain(`${import.meta.env.VITE_OPENSURGE_RELEASE_TAG} Verdilion`)
    expect(screen.queryByRole('checkbox', { name: /合盖保持运行/ })).toBeNull()
    expect(screen.queryByRole('combobox')).toBeNull()
    disclosure.focus()
    await userEvent.keyboard('{Enter}')
    expect(disclosure.getAttribute('aria-expanded')).toBe('true')
    expect(screen.getByRole('checkbox', { name: /合盖保持运行/ })).toBeTruthy()
    expect(screen.getByRole('combobox', { name: '选择 OpenSurge Web GUI 和菜单栏使用的语言' })).toBeTruthy()
    expect(screen.getByRole('checkbox', { name: '深色模式' })).toBeTruthy()
    await userEvent.click(disclosure)
    expect(disclosure.getAttribute('aria-expanded')).toBe('false')
    expect(screen.queryByRole('checkbox', { name: /合盖保持运行/ })).toBeNull()
    expect(api.setSleepPrevention).not.toHaveBeenCalled()
    expect(api.setUIPreferences).not.toHaveBeenCalled()
  })

  it('changes the shared interface language from the polished Web GUI selector', async () => {
    render(<App />)
    await screen.findByRole('heading', { name: '全屋网关，一眼可见' })

    await userEvent.click(screen.getByRole('button', { name: /^快捷设置：/ }))
    const selector = screen.getByRole('combobox', { name: '选择 OpenSurge Web GUI 和菜单栏使用的语言' })
    await selectOption(selector, 'en')

    await screen.findByRole('heading', { name: 'Your whole-home gateway at a glance' })
    expect(api.setUIPreferences).toHaveBeenCalledWith({ language: 'en' })
    expect(document.documentElement.lang).toBe('en')
    await waitFor(() => expect(window.localStorage.getItem('opensurge-ui-language')).toBe('en'))
  })

  it('shows remote LAN session actions only inside the expanded quick settings', async () => {
    setBrowserSession({ mode: 'lan', authenticated: true, local_client: false })
    render(<App />)
    const disclosure = await screen.findByRole('button', { name: /^快捷设置：/ })
    expect(screen.queryByRole('button', { name: '修改管理密码' })).toBeNull()
    expect(screen.queryByRole('button', { name: '退出登录' })).toBeNull()
    await userEvent.click(disclosure)
    const menu = document.getElementById(disclosure.getAttribute('aria-controls')!)!
    expect(within(menu).getByRole('button', { name: '修改管理密码' })).toBeTruthy()
    expect(within(menu).getByRole('button', { name: '退出登录' })).toBeTruthy()
    await userEvent.click(disclosure)
    expect(screen.queryByRole('button', { name: '修改管理密码' })).toBeNull()
    expect(screen.queryByRole('button', { name: '退出登录' })).toBeNull()
  })

  it('uses a dismissible mobile navigation drawer and closes it after choosing a page', async () => {
    vi.stubGlobal('matchMedia', (query: string) => ({ matches: query === '(max-width: 900px)', addEventListener: vi.fn(), removeEventListener: vi.fn() }))
    render(<App />)
    await screen.findByRole('heading', { name: '全屋网关，一眼可见' })
    const toggle = screen.getByRole('button', { name: '打开导航' })
    expect(screen.queryByRole('navigation')).toBeNull()
    await userEvent.click(toggle)
    const drawer = screen.getByRole('dialog', { name: '页面导航' })
    expect(document.body.style.overflow).toBe('hidden')
    expect(within(drawer).getByRole('button', { name: '总览' }).getAttribute('aria-current')).toBe('page')
    const close = within(drawer).getByRole('button', { name: '关闭导航' })
    close.focus()
    await userEvent.tab({ shift: true })
    expect(document.activeElement).toBe(within(drawer).getByRole('button', { name: /^快捷设置：/ }))
    await userEvent.tab()
    expect(document.activeElement).toBe(close)
    await userEvent.keyboard('{Escape}')
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(document.body.style.overflow).toBe('')
    expect(document.activeElement).toBe(toggle)
    await userEvent.click(toggle)
    await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: '网络设置' }))
    expect(window.location.pathname).toBe('/network')
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(toggle.getAttribute('aria-expanded')).toBe('false')
  })

  it('keeps mobile quick settings and LAN session actions inside the navigation drawer', async () => {
    vi.stubGlobal('matchMedia', (query: string) => ({ matches: query === '(max-width: 900px)', addEventListener: vi.fn(), removeEventListener: vi.fn() }))
    setBrowserSession({ mode: 'lan', authenticated: true, local_client: false })
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: '打开导航' }))
    const drawer = screen.getByRole('dialog', { name: '页面导航' })
    await userEvent.click(within(drawer).getByRole('button', { name: /^快捷设置：/ }))
    expect(within(drawer).getByRole('button', { name: '修改管理密码' })).toBeTruthy()
    expect(within(drawer).getByRole('button', { name: '退出登录' })).toBeTruthy()
    await userEvent.click(within(drawer).getByRole('button', { name: '关闭导航' }))
    expect(screen.queryByRole('button', { name: '退出登录' })).toBeNull()
  })

  it.each(['local browser', 'LAN URL on gateway Mac', 'desktop app'])('hides LAN session actions in the %s', async entry => {
    setBrowserSession({ mode: entry === 'local browser' ? 'local' : 'lan', authenticated: true, local_client: entry === 'LAN URL on gateway Mac' })
    if (entry === 'desktop app') {
      const marker = document.createElement('meta')
      marker.name = 'opensurge-desktop-session'
      marker.content = 'local-ui-test'
      document.head.append(marker)
    }
    const { container } = render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: /^快捷设置：/ }))
    expect(container.querySelector('.lan-session-controls')).toBeNull()
    expect(screen.queryByRole('button', { name: '修改管理密码' })).toBeNull()
    expect(screen.queryByRole('button', { name: '退出登录' })).toBeNull()
  })

  it('does not restore a stale language while a language save is pending', async () => {
    let stateListener: EventListener | undefined
    class TestEventSource {
      addEventListener(type: string, listener: EventListener) { if (type === 'state') stateListener = listener }
      close() {}
    }
    vi.stubGlobal('EventSource', TestEventSource)
    vi.mocked(api.overview).mockResolvedValue({ ...overview, ui_preferences: { schema_version: 1, language: 'zh-Hans' } })
    let saved!: (value: { schema_version: number; language: 'en' }) => void
    vi.mocked(api.setUIPreferences).mockImplementationOnce(() => new Promise(resolve => { saved = resolve }))
    render(<App />)
    await screen.findByRole('heading', { name: '全屋网关，一眼可见' })
    await userEvent.click(screen.getByRole('button', { name: /^快捷设置：/ }))
    await selectOption(screen.getByRole('combobox', { name: '选择 OpenSurge Web GUI 和菜单栏使用的语言' }), 'en')
    await screen.findByRole('heading', { name: 'Your whole-home gateway at a glance' })
    await act(async () => stateListener?.(new Event('state')))
    expect(screen.getByRole('heading', { name: 'Your whole-home gateway at a glance' })).toBeTruthy()
    vi.mocked(api.overview).mockResolvedValue({ ...overview, ui_preferences: { schema_version: 1, language: 'en' } })
    await act(async () => saved({ schema_version: 1, language: 'en' }))
    await waitFor(() => expect(screen.getByRole('combobox').hasAttribute('disabled')).toBe(false))
    expect(document.documentElement.lang).toBe('en')
  })

  it('keeps network drafts mounted through desktop service loss and reconnect', async () => {
    let stateListener: EventListener | undefined
    class TestEventSource {
      addEventListener(type: string, listener: EventListener) {
        if (type === 'state') stateListener = listener
      }
      close() {}
    }
    vi.stubGlobal('EventSource', TestEventSource)
    window.history.replaceState({}, '', '/network')
    render(<App />)
    const input = await screen.findByLabelText('下游 LAN 接口') as HTMLInputElement
    fireEvent.change(input, { target: { value: 'en99-draft' } })
    vi.mocked(api.overview).mockRejectedValueOnce(new RequestError(503, 'desktop_service_unavailable', 'Reconnecting'))
    await act(async () => stateListener?.(new Event('state')))
    expect(await screen.findByText('Reconnecting')).toBeTruthy()
    expect(screen.getByLabelText('下游 LAN 接口')).toBe(input)
    expect(input.value).toBe('en99-draft')
    await act(async () => stateListener?.(new Event('state')))
    await waitFor(() => expect(screen.queryByText('Reconnecting')).toBeNull())
    expect(screen.getByLabelText('下游 LAN 接口')).toBe(input)
    expect(input.value).toBe('en99-draft')
    expect(api.saveConfig).not.toHaveBeenCalled()
  })

  it('does not present a saved recovery card as an unfinished network recovery', async () => {
    render(<App />)
    const brandIcon = document.querySelector<HTMLImageElement>('img.brand-mark')
    expect(brandIcon?.getAttribute('src')).toBe('/opensurge-icon.png')
    const brand = document.querySelector('.brand')
    expect(brand?.textContent).toBe('OpenSurgefor Mac')
    expect(brand?.querySelector('.brand-series')).toBeNull()
    const sidebarStatus = document.querySelector('.sidebar-status')
    expect(sidebarStatus?.querySelector('small')?.textContent).toBe(`${import.meta.env.VITE_OPENSURGE_RELEASE_TAG} Verdilion`)
    expect(sidebarStatus?.querySelectorAll('small')).toHaveLength(1)
    expect(sidebarStatus?.textContent).not.toContain('192.168.1.20')
    expect(document.querySelector('.sidebar-release')).toBeNull()
    expect(await screen.findByRole('heading', { name: '全屋网关，一眼可见' })).toBeTruthy()
    const gateway = screen.getByRole('article', { name: '网关状态' })
    expect(within(gateway).getByText('en0 · 192.168.1.20')).toBeTruthy()
    expect(within(gateway).getByText('接管模式')).toBeTruthy()
    expect(within(gateway).getByText('配置状态')).toBeTruthy()
    const ipv4Takeover = within(gateway).getByText('IPv4 接管').closest('.gateway-service-state')
    const ipv6Takeover = within(gateway).getByText('IPv6 接管').closest('.gateway-service-state')
    expect(ipv4Takeover?.textContent).toContain('已停止')
    expect(ipv6Takeover?.textContent).toContain('已关闭')
    expect(within(gateway).queryByText('IPv4 转发')).toBeNull()
    expect(screen.getByRole('img', { name: '上传最近 60 秒趋势' }).querySelector('.rate-line')?.getAttribute('d')).toContain(' C ')
    expect(screen.queryByRole('alert')).toBeNull()
    expect(screen.getByRole('button', { name: '启动网关' }).hasAttribute('disabled')).toBe(false)
  })

  it('controls non-persistent lid-closed sleep prevention independently of gateway state', async () => {
    const enabled = { ...overview, sleep_prevention: { enabled: true, active: true } }
    let finishRefresh!: (value: Overview) => void
    vi.mocked(api.setSleepPrevention).mockResolvedValue(enabled.sleep_prevention)
    vi.mocked(api.overview).mockResolvedValueOnce(overview).mockImplementation(() => new Promise(resolve => { finishRefresh = resolve }))
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: /^快捷设置：/ }))
    const toggle = await screen.findByRole('checkbox', { name: /合盖保持运行/ })
    expect((toggle as HTMLInputElement).checked).toBe(false)
    await userEvent.click(toggle)
    await waitFor(() => expect(api.setSleepPrevention).toHaveBeenCalledWith(true))
    await waitFor(() => expect((toggle as HTMLInputElement).checked).toBe(true))
    expect(screen.getByText('系统睡眠已临时禁用')).toBeTruthy()
    await act(async () => finishRefresh(enabled))
    await waitFor(() => expect((toggle as HTMLInputElement).disabled).toBe(false))
  })

  it('does not let a refresh started during sleep-prevention mutation overwrite its result', async () => {
    const enabled = { ...overview, sleep_prevention: { enabled: true, active: true } }
    let stateListener: EventListener | undefined
    let finishMutation!: (value: NonNullable<Overview['sleep_prevention']>) => void
    let finishStaleRefresh!: (value: Overview) => void
    class TestEventSource {
      constructor(_url: string) {}
      addEventListener(type: string, listener: EventListener) {
        if (type === 'state') stateListener = listener
      }
      close() {}
    }
    vi.stubGlobal('EventSource', TestEventSource)
    vi.mocked(api.setSleepPrevention).mockImplementation(() => new Promise(resolve => { finishMutation = resolve }))
    vi.mocked(api.overview)
      .mockResolvedValueOnce(overview)
      .mockImplementationOnce(() => new Promise(resolve => { finishStaleRefresh = resolve }))
      .mockResolvedValue(enabled)

    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: /^快捷设置：/ }))
    const toggle = await screen.findByRole('checkbox', { name: /合盖保持运行/ })
    await userEvent.click(toggle)
    await waitFor(() => expect(api.setSleepPrevention).toHaveBeenCalledWith(true))
    await act(async () => stateListener?.(new Event('state')))
    await waitFor(() => expect(api.overview).toHaveBeenCalledTimes(2))

    await act(async () => finishMutation(enabled.sleep_prevention))
    await waitFor(() => expect((toggle as HTMLInputElement).checked).toBe(true))
    await act(async () => finishStaleRefresh(overview))

    await waitFor(() => expect((toggle as HTMLInputElement).disabled).toBe(false))
    expect((toggle as HTMLInputElement).checked).toBe(true)
  })

  it('routes the dashboard start button to network settings without starting the gateway', async () => {
    render(<App />)
    const start = await screen.findByRole('button', { name: '启动网关' })
    await waitFor(() => expect(start.hasAttribute('disabled')).toBe(false))
    await userEvent.click(start)
    expect(await screen.findByRole('heading', { name: '网络与 DHCP 接管' })).toBeTruthy()
    expect(window.location.pathname).toBe('/network')
    expect(window.location.hash).toBe('')
    expect(scrollIntoView).not.toHaveBeenCalled()
    expect(scrollTo).not.toHaveBeenCalled()
    expect(api.gateway).not.toHaveBeenCalled()
  })

  it('routes the dashboard stop button to the bottom of network settings without stopping the gateway', async () => {
    let resolvePlan!: (value: GatewayPlan) => void
    vi.mocked(api.gatewayPlan).mockImplementationOnce(() => new Promise(resolve => { resolvePlan = resolve }))
    vi.mocked(api.overview).mockResolvedValue({
      ...overviewFor('same_wifi_dhcp', 'running'),
      recovery: { ...overview.recovery, stage: 'client_validated', required: true },
    })
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: '停止网关' }))
    expect(await screen.findByRole('heading', { name: '网络与 DHCP 接管' })).toBeTruthy()
    expect(window.location.pathname).toBe('/network')
    expect(window.location.hash).toBe('#gateway-control-bottom')
    const control = await screen.findByRole('button', { name: '停止 OpenSurge' })
    await waitFor(() => expect(api.gatewayPlan).toHaveBeenCalled())
    expect(scrollTo).not.toHaveBeenCalled()
    await act(async () => resolvePlan(gatewayPlanForTest()))
    await waitFor(() => expect(scrollTo).toHaveBeenCalledWith({ top: 2400, behavior: 'smooth' }))
    expect(scrollIntoView).not.toHaveBeenCalled()
    expect(document.activeElement).toBe(control)
    expect(api.gateway).not.toHaveBeenCalled()
  })

  it.each(['', 'read DHCP leases: invalid line'])('offers reboot cleanup even with device observation error %s', async devicesError => {
    const interrupted = {
      ...overviewFor('same_lan', 'degraded'),
      warnings: ['gateway runtime was interrupted by a system reboot; stop to clean stale state before starting again'],
      status: {
        ...overview.status,
        gateway: 'degraded',
        runtime_state: 'interrupted' as const,
        devices_error: devicesError,
        dhcp_enabled: false,
        mihomo: 'stopped',
      },
    }
    vi.mocked(api.overview).mockResolvedValueOnce(interrupted).mockResolvedValue(overviewFor('same_lan', 'stopped'))
    vi.mocked(api.config).mockResolvedValue(configFor('same_lan'))
    vi.mocked(api.gateway).mockResolvedValue({ id: 'cleanup-interrupted', kind: 'stop', state: 'running' })
    vi.spyOn(window, 'confirm').mockReturnValue(true)
    render(<App />)

    expect(await screen.findByRole('button', { name: '快捷设置：重启后待清理' })).toBeTruthy()
    expect(screen.queryByText(/gateway runtime was interrupted by a system reboot/)).toBeNull()
    const dashboardCleanup = screen.getByRole('button', { name: '安全清理旧状态' })
    expect(dashboardCleanup.classList.contains('primary')).toBe(true)
    expect(dashboardCleanup.classList.contains('danger')).toBe(false)
    await userEvent.click(dashboardCleanup)

    expect(await screen.findByRole('heading', { name: '安全清理旧状态' })).toBeTruthy()
    expect(window.location.hash).toBe('#gateway-control')
    const cleanup = screen.getByRole('button', { name: '安全清理旧状态' })
    await waitFor(() => expect(scrollIntoView).toHaveBeenCalledWith({ behavior: 'smooth', block: 'center' }))
    expect(document.activeElement).toBe(cleanup)
    await userEvent.click(cleanup)

    expect(window.confirm).toHaveBeenCalledWith(expect.stringContaining('不会向旧 PID 发送信号'))
    expect(api.gateway).toHaveBeenCalledWith('stop')
    expect(waitForOperation).toHaveBeenCalledWith('cleanup-interrupted')
    expect(await screen.findByText('旧状态已安全清理。现在可以重新启动旁路由模式。')).toBeTruthy()
    expect(screen.getByRole('button', { name: '启动旁路由模式' })).toBeTruthy()
  })

  it('bypasses client acceptance when a DHCP takeover runtime only needs reboot cleanup', async () => {
    window.history.replaceState({}, '', '/network')
    const interrupted = {
      ...overviewFor('same_wifi_dhcp', 'degraded'),
      status: { ...overview.status, gateway: 'degraded', runtime_state: 'interrupted' as const, mihomo: 'stopped' },
      recovery: { ...overview.recovery, stage: 'gateway_active', required: true },
    }
    const stopped = {
      ...overviewFor('same_wifi_dhcp', 'stopped'),
      recovery: { ...overview.recovery, stage: 'gateway_stopped_waiting_router_dhcp', required: true },
    }
    vi.mocked(api.overview).mockResolvedValueOnce(interrupted).mockResolvedValue(stopped)
    vi.mocked(api.config).mockResolvedValue(configFor('same_wifi_dhcp'))
    vi.mocked(api.gateway).mockResolvedValue({ id: 'cleanup-takeover', kind: 'stop', state: 'running' })
    vi.spyOn(window, 'confirm').mockReturnValue(true)
    render(<App />)

    const cleanup = await screen.findByRole('button', { name: '安全清理旧状态' })
    expect(screen.queryByRole('button', { name: '验证客户端 DHCP、DNS 与 TUN 证据' })).toBeNull()
    expect(screen.queryByRole('button', { name: '跳过客户端验收' })).toBeNull()
    await userEvent.click(cleanup)

    expect(api.gateway).toHaveBeenCalledWith('stop')
    expect(waitForOperation).toHaveBeenCalledWith('cleanup-takeover')
    expect(await screen.findByText('旧状态已安全清理。请继续完成路由器 DHCP 与 Mac 网络恢复。')).toBeTruthy()
  })

  it('scrolls to the recovery action when already on Network Settings', async () => {
    window.history.replaceState({}, '', '/network')
    vi.mocked(api.overview).mockResolvedValue({
      ...overview,
      recovery: { ...overview.recovery, stage: 'mac_static', required: true },
    })
    render(<App />)

    const control = await screen.findByRole('button', { name: '已关闭路由器 DHCP，执行 OFFER 探测' })
    scrollIntoView.mockReset()
    await userEvent.click(screen.getByRole('button', { name: '继续恢复' }))

    expect(window.location.hash).toBe('#gateway-control')
    expect(scrollIntoView).toHaveBeenCalledWith({ behavior: 'smooth', block: 'center' })
    expect(document.activeElement).toBe(control)
  })

  it('starts bypass-router mode from Network Settings and disables the DHCP field group', async () => {
    vi.mocked(api.overview).mockResolvedValue(overviewFor('same_lan', 'stopped'))
    vi.mocked(api.config).mockResolvedValue(configFor('same_lan'))
    vi.mocked(api.gateway).mockResolvedValue({ id: 'start-same-lan', kind: 'start', state: 'running' })
    let completeStart!: () => void
    vi.mocked(waitForOperation).mockImplementationOnce(() => new Promise(resolve => { completeStart = () => resolve({ id: 'start-same-lan', kind: 'start', state: 'succeeded' }) }))
    vi.spyOn(window, 'confirm').mockReturnValue(true)
    render(<App />)

    await userEvent.click(await screen.findByRole('button', { name: '启动网关' }))
    expect(await screen.findByRole('heading', { name: '网关运行控制' })).toBeTruthy()
    const manualMode = within(document.querySelector('.mode-grid')!).getByRole('button', { name: /旁路由模式/ })
    expect(manualMode.getAttribute('aria-expanded')).toBe('true')
    expect(screen.getByText(/旁路由模式运行时不使用/)).toBeTruthy()
    expect(screen.getByLabelText('DHCP 地址池起点').closest('fieldset')?.hasAttribute('disabled')).toBe(true)
    const downstream = screen.getByLabelText('下游 LAN 接口') as HTMLInputElement
    expect(downstream.getAttribute('list')).toBe('network-interface-options')
    await waitFor(() => expect(document.querySelectorAll('#network-interface-options option')).toHaveLength(2))
    expect(document.querySelector<HTMLOptionElement>('#network-interface-options option[value="en7"]')?.label).toBe('USB LAN · en7')
    await userEvent.click(screen.getByRole('button', { name: '启动旁路由模式' }))

    expect(window.confirm).toHaveBeenCalledWith(expect.stringContaining('路由器 DHCP 不会被关闭'))
    expect(api.gateway).toHaveBeenCalledWith('start')
    expect(waitForOperation).toHaveBeenCalledWith('start-same-lan')
    expect((screen.getByRole('button', { name: '保存网络配置' }) as HTMLButtonElement).disabled).toBe(true)
    expect(screen.queryByRole('button', { name: '正在保存…' })).toBeNull()
    await act(async () => completeStart())
    expect(await screen.findByText('OpenSurge 已完成旁路由模式启动。')).toBeTruthy()
    expect(screen.getByText('启动网关成功')).toBeTruthy()
  })

  it('shows a failure notification when gateway startup does not complete', async () => {
    vi.mocked(api.overview).mockResolvedValue(overviewFor('same_lan', 'stopped'))
    vi.mocked(api.config).mockResolvedValue(configFor('same_lan'))
    vi.mocked(api.gateway).mockResolvedValue({ id: 'start-failed', kind: 'start', state: 'running' })
    vi.mocked(waitForOperation).mockRejectedValueOnce(new Error('TUN readiness check failed'))
    vi.spyOn(window, 'confirm').mockReturnValue(true)
    render(<App />)

    await userEvent.click(await screen.findByRole('button', { name: '启动网关' }))
    await userEvent.click(await screen.findByRole('button', { name: '启动旁路由模式' }))

    expect(await screen.findByText('启动网关失败')).toBeTruthy()
    expect(screen.getAllByText('TUN readiness check failed')).toHaveLength(1)
    expect(within(screen.getByRole('complementary', { name: '操作结果通知' })).getByText('TUN readiness check failed')).toBeTruthy()
  })

  it('shows a result notification after stopping a directly controlled gateway', async () => {
    vi.mocked(api.overview).mockResolvedValue(overviewFor('same_lan', 'running'))
    vi.mocked(api.config).mockResolvedValue(configFor('same_lan'))
    vi.mocked(api.gateway).mockResolvedValue({ id: 'stop-same-lan', kind: 'stop', state: 'running' })
    vi.spyOn(window, 'confirm').mockReturnValue(true)
    render(<App />)

    await userEvent.click(await screen.findByRole('button', { name: '停止网关' }))
    await userEvent.click(await screen.findByRole('button', { name: '停止旁路由模式' }))

    expect(api.gateway).toHaveBeenCalledWith('stop')
    expect(waitForOperation).toHaveBeenCalledWith('stop-same-lan')
    expect(await screen.findByText('停止网关成功')).toBeTruthy()
  })

  it('reports network save success in the shared notification area', async () => {
    vi.mocked(api.overview).mockResolvedValue(overviewFor('isolated_lan', 'stopped'))
    vi.mocked(api.config).mockResolvedValue(configFor('isolated_lan'))
    vi.mocked(api.saveConfig).mockImplementationOnce(async config => ({ ...config, revision: 'saved-network' }))
    window.history.replaceState({}, '', '/network')
    render(<App />)

    const address = await screen.findByLabelText('Mac 网关 IPv4')
    fireEvent.change(address, { target: { value: '192.168.1.21' } })
    await userEvent.click(screen.getByRole('button', { name: '保存网络配置' }))

    const notifications = await screen.findByRole('complementary', { name: '操作结果通知' })
    expect(await within(notifications).findByText('网络配置已保存，将在下次启动网关时使用。')).toBeTruthy()
    expect(screen.getAllByText('网络配置已保存，将在下次启动网关时使用。')).toHaveLength(1)
    expect(screen.getByText('当前配置已保存')).toBeTruthy()
    expect(api.gateway).not.toHaveBeenCalled()
  })

  it('keeps rejected network edits while showing one dismissible validation error', async () => {
    vi.mocked(api.overview).mockResolvedValue(overviewFor('isolated_lan', 'stopped'))
    vi.mocked(api.config).mockResolvedValue(configFor('isolated_lan'))
    vi.mocked(api.saveConfig).mockRejectedValueOnce(new Error('DHCP pool must exclude the gateway address'))
    window.history.replaceState({}, '', '/network')
    render(<App />)

    const address = await screen.findByLabelText('Mac 网关 IPv4')
    fireEvent.change(address, { target: { value: '192.168.1.101' } })
    await userEvent.click(screen.getByRole('button', { name: '保存网络配置' }))

    const notifications = await screen.findByRole('complementary', { name: '操作结果通知' })
    expect(await within(notifications).findByText('DHCP pool must exclude the gateway address')).toBeTruthy()
    expect(screen.getAllByText('DHCP pool must exclude the gateway address')).toHaveLength(1)
    expect((address as HTMLInputElement).value).toBe('192.168.1.101')
    expect(screen.getByText('有未保存的修改')).toBeTruthy()
    await userEvent.click(within(notifications).getByRole('button', { name: '关闭通知：保存网络配置失败' }))
    expect(screen.queryByText('DHCP pool must exclude the gateway address')).toBeNull()
  })

  it('distinguishes a saved config from a failed follow-up network check', async () => {
    vi.mocked(api.overview).mockResolvedValue(overviewFor('same_wifi_dhcp', 'stopped'))
    vi.mocked(api.saveConfig).mockImplementationOnce(async config => ({ ...config, revision: 'saved-network' }))
    window.history.replaceState({}, '', '/network')
    render(<App />)
    await screen.findByText('当前网络快照')
    vi.mocked(api.gatewayPlan).mockRejectedValueOnce(new Error('Network snapshot unavailable'))
    fireEvent.change(screen.getByLabelText('Mac 网关 IPv4'), { target: { value: '192.168.1.21' } })
    await userEvent.click(screen.getByRole('button', { name: '保存网络配置' }))

    const notifications = await screen.findByRole('complementary', { name: '操作结果通知' })
    expect(await within(notifications).findByText('网络配置已保存，检查未完成')).toBeTruthy()
    expect(screen.queryByText('保存网络配置失败')).toBeNull()
    expect(screen.getByText('当前配置已保存')).toBeTruthy()
  })

  it('keeps network refill progress on its button and reports failure outside the form', async () => {
    vi.mocked(api.overview).mockResolvedValue(overviewFor('same_lan', 'stopped'))
    vi.mocked(api.config).mockResolvedValue(configFor('same_lan'))
    let rejectDefaults!: (reason: Error) => void
    vi.mocked(api.networkDefaults).mockImplementationOnce(() => new Promise((_resolve, reject) => { rejectDefaults = reject }))
    window.history.replaceState({}, '', '/network')
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: '根据当前网络重新填入' }))

    const loading = screen.getByRole('button', { name: '正在读取当前主网络…' })
    expect(loading.getAttribute('aria-busy')).toBe('true')
    expect(screen.getAllByText('正在读取当前主网络…')).toHaveLength(1)
    await act(async () => rejectDefaults(new Error('No active interface')))

    const notifications = await screen.findByRole('complementary', { name: '操作结果通知' })
    expect(within(notifications).getByText(/无法自动填写当前网络：No active interface/)).toBeTruthy()
    expect((screen.getByLabelText('Mac 网关 IPv4') as HTMLInputElement).value).toBe('192.168.1.20')
    expect(screen.getByRole('button', { name: '根据当前网络重新填入' }).getAttribute('aria-busy')).toBe('false')
  })

  it('groups network plan checks while retaining the takeover blocker', async () => {
    vi.mocked(api.overview).mockResolvedValue(overviewFor('same_wifi_dhcp', 'stopped'))
    vi.mocked(api.gatewayPlan).mockResolvedValueOnce({
      schema_version: 1, revision: 'config-revision', topology: 'same_wifi_dhcp',
      snapshot: { network_service: 'Wi-Fi', interface: 'en0', ipv4: '192.168.1.20', subnet_mask: '255.255.255.0', router: '192.168.1.1', dns: [], ipv6_default: false },
      protected_ipv4: [], dhcp_servers: [], warnings: ['Verify the router settings'], blockers: ['Resolve the conflicting DHCP server'],
    })
    window.history.replaceState({}, '', '/network')
    render(<App />)

    const title = await screen.findByText('当前网络检查')
    const checks = title.closest('details')!
    expect(checks.open).toBe(false)
    expect(within(checks).getByText('1 项需处理')).toBeTruthy()
    expect(within(checks).getByText('1 项提醒')).toBeTruthy()
    expect(screen.getByRole('button', { name: '保存网络快照与离线恢复卡' }).hasAttribute('disabled')).toBe(true)
    await userEvent.click(title.closest('summary')!)
    expect(checks.open).toBe(true)
    expect(within(checks).getByText('Resolve the conflicting DHCP server')).toBeTruthy()
    expect(within(checks).getByText('Verify the router settings')).toBeTruthy()
  })

  it.each(['same_wifi_dhcp', 'same_lan'] as const)('blocks %s takeover and links to custom DNS without locking recovery', async mode => {
    const status = overviewFor(mode, 'stopped')
    if (mode === 'same_wifi_dhcp') status.recovery = { stage: 'mac_static', required: true }
    vi.mocked(api.overview).mockResolvedValue(status)
    vi.mocked(api.config).mockResolvedValue(configFor(mode))
    vi.mocked(api.gatewayPlan).mockResolvedValueOnce({ ...gatewayPlanForTest(), topology: mode, dns_conflict: true, blockers: ['dns.nameserver[0]'] })
    window.history.replaceState({}, '', '/network')
    render(<App />)
    const fix = await screen.findByRole('button', { name: '解决 DNS 冲突' })
    expect(document.querySelector('#gateway-control')?.hasAttribute('disabled')).toBe(true)
    if (mode === 'same_wifi_dhcp') {
      expect(screen.queryByText('关闭路由器 DHCP')).toBeNull()
      expect(screen.getByRole('button', { name: '放弃 DHCP 接管' }).hasAttribute('disabled')).toBe(false)
    }
    await userEvent.click(fix)
    expect(window.location.pathname + window.location.hash).toBe('/sources#custom-dns')
    await userEvent.click(await screen.findByRole('button', { name: '返回网络设置重新检查' }))
    await waitFor(() => expect(api.gatewayPlan).toHaveBeenCalledTimes(2))
    await waitFor(() => expect(document.querySelector('#gateway-control')?.hasAttribute('disabled')).toBe(false))
    expect(api.gateway).not.toHaveBeenCalled()
    expect(api.applyStatic).not.toHaveBeenCalled()
  })

  it('shows bound Mac DNS and limits the DHCP snapshot suggestion to IPv4', async () => {
    vi.mocked(api.overview).mockResolvedValue(overviewFor('same_wifi_dhcp', 'stopped'))
    vi.mocked(api.config).mockResolvedValue(configFor('same_wifi_dhcp'))
    const plan = gatewayPlanForTest()
    plan.snapshot.dns = ['2606:4700:4700::1111', '192.168.1.9']
    plan.system_dns_adaptations = [{ field: 'dns.nameserver[0]', original: 'system', action: 'bound_captured', effective: '192.168.1.9' }]
    vi.mocked(api.gatewayPlan).mockResolvedValueOnce(plan)
    window.history.replaceState({}, '', '/network')
    render(<App />)
    expect(await screen.findByText(/主 DNS 沿用接管前的 Mac DNS 192.168.1.9/)).toBeTruthy()
    expect(screen.getByRole('button', { name: '保存网络快照与离线恢复卡' }).hasAttribute('disabled')).toBe(false)
    await userEvent.click(screen.getByRole('button', { name: '使用当前网络快照中的路由器与 DNS' }))
    expect((screen.getByLabelText('直连主路由 DNS') as HTMLInputElement).value).toBe('192.168.1.9')
  })

  it('offers DHCP takeover abandonment after the Mac becomes static', async () => {
    window.history.replaceState({}, '', '/network')
    vi.mocked(api.overview).mockResolvedValue({
      ...overview,
      recovery: { ...overview.recovery, stage: 'mac_static', required: true },
    })
    vi.mocked(api.abandonTakeover).mockResolvedValue({} as never)
    vi.spyOn(window, 'confirm').mockReturnValue(true)
    render(<App />)

    await userEvent.click(await screen.findByRole('button', { name: '放弃 DHCP 接管' }))

    expect(window.confirm).toHaveBeenCalledWith(expect.stringContaining('放弃本次局域网 DHCP 接管'))
    expect(api.abandonTakeover).toHaveBeenCalledOnce()
    expect(await screen.findByText(/已放弃 DHCP 接管/)).toBeTruthy()
  })

  it('starts isolated downstream LAN while keeping DHCP fields editable', async () => {
    vi.mocked(api.overview).mockResolvedValue(overviewFor('isolated_lan', 'stopped'))
    vi.mocked(api.config).mockResolvedValue(configFor('isolated_lan'))
    vi.mocked(api.gateway).mockResolvedValue({ id: 'start-isolated', kind: 'start', state: 'running' })
    vi.spyOn(window, 'confirm').mockReturnValue(true)
    render(<App />)

    await userEvent.click(await screen.findByRole('button', { name: '启动网关' }))
    expect((await screen.findByLabelText('DHCP 地址池起点')).closest('fieldset')?.hasAttribute('disabled')).toBe(false)
    await userEvent.click(screen.getByRole('button', { name: '启动独立下游 LAN' }))

    expect(window.confirm).toHaveBeenCalledWith(expect.stringContaining('独立下游 LAN 的 DHCP/DNS'))
    expect(api.gateway).toHaveBeenCalledWith('start')
    expect(waitForOperation).toHaveBeenCalledWith('start-isolated')
  })

  it('fills current IPv4 and a safe DHCP pool when first-time setup selects takeover', async () => {
    vi.mocked(api.overview).mockResolvedValue(overviewFor('isolated_lan', 'stopped'))
    vi.mocked(api.config).mockResolvedValue(installerSeedConfig())
    vi.mocked(api.networkDefaults).mockResolvedValue({
      schema_version: 1,
      mode: 'same_wifi_dhcp',
      snapshot: { network_service: 'USB LAN', interface: 'en7', ipv4: '192.168.1.190', subnet_mask: '255.255.255.0', router: '192.168.1.1', dns: ['192.168.1.1'], ipv6_default: false },
      gateway_ipv4: '192.168.1.190',
      dhcp_range_start: '192.168.1.100',
      dhcp_range_end: '192.168.1.189',
      bypass_gateway: '192.168.1.1',
      bypass_dns: ['192.168.1.1', '2606:4700:4700::1111'],
      warnings: [], blockers: [],
    })
    render(<App />)

    await userEvent.click(await screen.findByRole('button', { name: '网络设置' }))
    expect(await screen.findByText(/首次设置：选择旁路由模式或局域网 DHCP 接管/)).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: /局域网 DHCP 接管/ }))

    await waitFor(() => expect(api.networkDefaults).toHaveBeenCalledWith('same_wifi_dhcp'))
    await waitFor(() => expect((screen.getByLabelText('Mac 网关 IPv4') as HTMLInputElement).value).toBe('192.168.1.190'))
    expect((screen.getByLabelText('下游 LAN 接口') as HTMLInputElement).value).toBe('en7')
    expect((screen.getByLabelText('上游网络接口') as HTMLInputElement).value).toBe('en7')
    expect((screen.getByLabelText('DHCP 地址池起点') as HTMLInputElement).value).toBe('192.168.1.100')
    expect((screen.getByLabelText('DHCP 地址池终点') as HTMLInputElement).value).toBe('192.168.1.189')
    expect((screen.getByLabelText('直连主路由网关') as HTMLInputElement).value).toBe('192.168.1.1')
    expect((screen.getByLabelText('直连主路由 DNS') as HTMLInputElement).value).toBe('192.168.1.1')
    expect(screen.getByText(/已根据当前 USB LAN（en7）填入 IPv4、子网前缀、地址池和主路由建议值，尚未保存/)).toBeTruthy()
    expect(screen.getByText('有未保存的修改')).toBeTruthy()
    expect(api.saveConfig).not.toHaveBeenCalled()
  })

  it('refills the desired configuration from the current network on demand', async () => {
    vi.mocked(api.overview).mockResolvedValue(overviewFor('same_wifi_dhcp', 'stopped'))
    vi.mocked(api.config).mockResolvedValue(configFor('same_wifi_dhcp'))
    vi.mocked(api.networkDefaults).mockResolvedValue({
      schema_version: 1,
      mode: 'same_wifi_dhcp',
      snapshot: { network_service: 'USB LAN', interface: 'en7', ipv4: '10.0.8.20', subnet_mask: '255.255.252.0', router: '10.0.8.1', dns: ['10.0.8.1'], ipv6_default: false },
      gateway_ipv4: '10.0.8.20',
      lan_prefix_len: 22,
      dhcp_range_start: '10.0.8.100',
      dhcp_range_end: '10.0.8.200',
      bypass_gateway: '10.0.8.1',
      bypass_dns: ['10.0.8.1'],
      warnings: [], blockers: [],
    })
    render(<App />)

    await userEvent.click(await screen.findByRole('button', { name: '网络设置' }))
    expect((await screen.findByLabelText('Mac 网关 IPv4') as HTMLInputElement).value).toBe('192.168.1.20')
    const prefixSelect = screen.getByLabelText('下游 LAN 子网前缀') as HTMLButtonElement
    await userEvent.click(prefixSelect)
    expect(screen.getAllByRole('option').map(option => Number(option.dataset.value))).toEqual(Array.from({ length: 23 }, (_, index) => index + 8))
    expect(screen.getByRole('option', { name: '/19（255.255.224.0）' })).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: '根据当前网络重新填入' }))

    await waitFor(() => expect(api.networkDefaults).toHaveBeenCalledWith('same_wifi_dhcp'))
    await waitFor(() => expect((screen.getByLabelText('Mac 网关 IPv4') as HTMLInputElement).value).toBe('10.0.8.20'))
    expect((screen.getByLabelText('下游 LAN 子网前缀') as HTMLButtonElement).value).toBe('22')
    expect((screen.getByLabelText('DHCP 地址池起点') as HTMLInputElement).value).toBe('10.0.8.100')
    expect(api.saveConfig).not.toHaveBeenCalled()
  })

  it('keeps isolated downstream LAN manual during first-time setup', async () => {
    vi.mocked(api.overview).mockResolvedValue(overviewFor('isolated_lan', 'stopped'))
    vi.mocked(api.config).mockResolvedValue(installerSeedConfig())
    vi.mocked(api.networkDefaults).mockResolvedValue({
      schema_version: 1,
      mode: 'same_lan',
      snapshot: { network_service: 'Wi-Fi', interface: 'en0', ipv4: '192.168.1.20', subnet_mask: '255.255.255.0', router: '192.168.1.1', dns: ['192.168.1.1'], ipv6_default: false },
      gateway_ipv4: '192.168.1.20', bypass_dns: [], warnings: [], blockers: [],
    })
    render(<App />)

    await userEvent.click(await screen.findByRole('button', { name: '网络设置' }))
    await userEvent.click(screen.getByRole('button', { name: /旁路由模式/ }))
    await waitFor(() => expect(api.networkDefaults).toHaveBeenCalledWith('same_lan'))
    await waitFor(() => expect((screen.getByLabelText('Mac 网关 IPv4') as HTMLInputElement).value).toBe('192.168.1.20'))
    expect((screen.getByLabelText('DHCP 地址池起点') as HTMLInputElement).value).toBe('192.168.50.100')
    expect(screen.getByLabelText('DHCP 地址池起点').closest('fieldset')?.hasAttribute('disabled')).toBe(true)
    vi.mocked(api.networkDefaults).mockClear()
    await userEvent.click(screen.getByRole('button', { name: /独立下游 LAN/ }))

    expect(api.networkDefaults).not.toHaveBeenCalled()
  })

  it('stops a degraded same-LAN gateway and keeps configuration locked while active', async () => {
    vi.mocked(api.overview).mockResolvedValue(overviewFor('same_lan', 'degraded'))
    vi.mocked(api.config).mockResolvedValue(configFor('same_lan'))
    vi.mocked(api.gateway).mockResolvedValue({ id: 'stop-same-lan', kind: 'stop', state: 'running' })
    vi.spyOn(window, 'confirm').mockReturnValue(true)
    render(<App />)

    await userEvent.click(await screen.findByRole('button', { name: '停止网关' }))
    expect((await screen.findByLabelText('Mac 网关 IPv4')).closest('fieldset')?.hasAttribute('disabled')).toBe(true)
    await userEvent.click(screen.getByRole('button', { name: '停止旁路由模式' }))

    expect(window.confirm).toHaveBeenCalledWith(expect.stringContaining('设备可能立即断网'))
    expect(api.gateway).toHaveBeenCalledWith('stop')
    expect(waitForOperation).toHaveBeenCalledWith('stop-same-lan')
  })

  it('blocks direct gateway start until edited network configuration is saved', async () => {
    vi.mocked(api.overview).mockResolvedValue(overviewFor('isolated_lan', 'stopped'))
    vi.mocked(api.config).mockResolvedValue(configFor('isolated_lan'))
    render(<App />)

    await userEvent.click(await screen.findByRole('button', { name: '启动网关' }))
    const gatewayIPv4 = await screen.findByLabelText('Mac 网关 IPv4')
    await userEvent.clear(gatewayIPv4)
    await userEvent.type(gatewayIPv4, '192.168.50.1')

    expect(screen.getByText('网络配置有未保存的修改。保存后才能启动网关。')).toBeTruthy()
    expect(screen.getByRole('button', { name: '启动独立下游 LAN' }).hasAttribute('disabled')).toBe(true)
    expect(api.gateway).not.toHaveBeenCalled()
  })

  it('joins managed DHCP devices with active mihomo session traffic', async () => {
    vi.mocked(api.overview).mockResolvedValue({ ...overview, status: { ...overview.status, gateway: 'running' } })
    vi.mocked(api.deviceTraffic).mockResolvedValue({
      schema_version: 1, revision: 'r', sampled_at: '2026-07-13T00:00:00Z', scope: 'active_sessions',
      gateway_local: { ip: '192.168.1.20', mac: '', online: true, active_connections: 4, upload: 2048, download: 4096, upload_rate: 1000, download_rate: 2000, primary_egress: '代理组 → 日本-01', identity_source: 'gateway_local', transport: 'tun' },
      devices: [
        { hostname: 'Apple-TV', ip: '192.168.1.88', mac: 'aa:bb:cc:dd:ee:88', online: true, active_connections: 3, upload: 96 * 1024, download: 412 * 1024 * 1024, upload_rate: 123_000, download_rate: 2_400_000, primary_egress: '流媒体组 → 美国-02', identity_source: 'dhcp_lease' },
        { ip: '192.168.1.110', mac: '', online: true, active_connections: 1, upload: 100, download: 200, upload_rate: 10, download_rate: 20, identity_source: 'observed_traffic' },
      ],
      totals: { devices: 2, active_connections: 4, upload: 96 * 1024 + 100, download: 412 * 1024 * 1024 + 200, upload_rate: 123_010, download_rate: 2_400_020 },
      gateway_rates: { upload: 125_000, download: 2_500_000 },
      unidentified_device_connections: 1, unclassified_connections: 1, unmatched_connections: 5,
    })
    render(<App />)
    expect(await screen.findByRole('heading', { name: '活跃设备' })).toBeTruthy()
    expect(await screen.findByText('本机 Mac')).toBeTruthy()
    expect(screen.getByText('网关本机 · TUN')).toBeTruthy()
    expect(await screen.findByText('Apple-TV')).toBeTruthy()
    expect(screen.getAllByText('流媒体组 → 美国-02').length).toBeGreaterThan(0)
    expect(screen.getByText('当前设备 192.168.1.110')).toBeTruthy()
    expect(screen.getByText('累计 96 KB')).toBeTruthy()
    expect(screen.getByText('累计 412 MB')).toBeTruthy()
    expect(screen.getAllByText('123 kB/s').length).toBeGreaterThan(0)
    expect(screen.getByText(/下游设备 2 台 · 4 个连接/)).toBeTruthy()
    expect(screen.getByText(/1 个待识别设备连接/)).toBeTruthy()
    expect(screen.getByText(/1 个连接无法判断来源/)).toBeTruthy()
    expect(screen.getByText('本机连接')).toBeTruthy()
    expect(screen.getByText('已归属设备连接')).toBeTruthy()
    expect(screen.getByText('待识别设备连接')).toBeTruthy()
    expect(screen.getByText('192.168.1.88')).toBeTruthy()
    const trafficRows = screen.getAllByRole('button', { name: /流量趋势/ })
    expect(trafficRows[0].getAttribute('aria-label')).toContain('本机 Mac 192.168.1.20')

    const deviceButton = screen.getByRole('button', { name: '查看 Apple-TV 192.168.1.88 流量趋势' })
    await userEvent.click(deviceButton)
    expect(deviceButton.getAttribute('aria-expanded')).toBe('true')
    expect(screen.getByRole('heading', { name: 'Apple-TV 流量趋势' })).toBeTruthy()
  })

  it('describes gateway-local traffic without assuming TUN', async () => {
    vi.mocked(api.overview).mockResolvedValue({ ...overview, status: { ...overview.status, gateway: 'running' } })
    vi.mocked(api.deviceTraffic).mockResolvedValue({
      schema_version: 1, revision: 'r', sampled_at: '2026-07-13T00:00:00Z', scope: 'active_sessions',
      gateway_local: { ip: '192.168.1.20', mac: '', online: true, active_connections: 1, upload: 1, download: 2, upload_rate: 0, download_rate: 0, identity_source: 'gateway_local', transport: 'explicit_proxy' },
      devices: [],
      totals: { devices: 0, active_connections: 0, upload: 0, download: 0, upload_rate: 0, download_rate: 0 },
      gateway_rates: { upload: 0, download: 0 },
      unidentified_device_connections: 0, unclassified_connections: 0, unmatched_connections: 1,
    })

    render(<App />)

    expect(await screen.findByText('本机 Mac')).toBeTruthy()
    expect(screen.getByText('网关本机 · 显式代理')).toBeTruthy()
  })

  it('prefers registered device names in traffic and recent lease summaries', async () => {
    vi.mocked(api.overview).mockResolvedValue({
      ...overview,
      leases: [{ ip: '192.168.1.190', mac: '90:47:48:c8:f9:1b', registered_name: 'PlayStation 5', expires_at: '2099-01-01T00:00:00Z', online: true }],
    })
    vi.mocked(api.deviceTraffic).mockResolvedValue({
      schema_version: 1, revision: 'r', sampled_at: '2026-07-13T00:00:00Z', scope: 'active_sessions',
      gateway_local: { ip: '192.168.1.20', mac: '', online: false, active_connections: 0, upload: 0, download: 0, upload_rate: 0, download_rate: 0, identity_source: 'gateway_local', transport: 'tun' },
      devices: [{ name: 'PlayStation 5', ip: '192.168.1.190', mac: '90:47:48:c8:f9:1b', online: true, active_connections: 1, upload: 1, download: 2, upload_rate: 0, download_rate: 0 }],
      totals: { devices: 1, active_connections: 1, upload: 1, download: 2, upload_rate: 0, download_rate: 0 },
      gateway_rates: { upload: 0, download: 0 },
      unidentified_device_connections: 0, unclassified_connections: 0, unmatched_connections: 0,
    })
    render(<App />)
    expect((await screen.findAllByText('PlayStation 5')).length).toBe(1)
    expect(screen.queryByText(/未知设备 90:47:48/)).toBeNull()
    expect(screen.queryByText('未命名设备')).toBeNull()
  })

  it('warns on every page only after the recovery flow changes network state', async () => {
    vi.mocked(api.overview).mockResolvedValue({ ...overview, recovery: { ...overview.recovery, stage: 'mac_static' } })
    render(<App />)
    expect(await screen.findByRole('heading', { name: '全屋网关，一眼可见' })).toBeTruthy()
    expect(screen.getByRole('alert').textContent).toContain('网络恢复尚未完成')
  })

  it('does not label an active takeover as unfinished network recovery', async () => {
    vi.mocked(api.overview).mockResolvedValue({ ...overview, status: { ...overview.status, gateway: 'running' }, recovery: { ...overview.recovery, stage: 'gateway_active' } })
    render(<App />)
    expect(await screen.findByRole('heading', { name: '全屋网关，一眼可见' })).toBeTruthy()
    expect(screen.queryByRole('alert')).toBeNull()
    expect(screen.getAllByText('正在运行').length).toBeGreaterThan(0)
  })

  it.each(['gateway_active', 'client_validated', 'client_validation_skipped'])('stops DHCP takeover directly from %s and shows network recovery', async stage => {
    let currentOverview = { ...overview, status: { ...overview.status, gateway: 'running' }, recovery: { ...overview.recovery, stage } }
    vi.mocked(api.overview).mockImplementation(async () => currentOverview)
    vi.mocked(api.gateway).mockImplementationOnce(async () => {
      currentOverview = { ...overview, recovery: { ...overview.recovery, stage: 'gateway_stopped_waiting_router_dhcp' } }
      return { id: 'stop-takeover', kind: 'stop', state: 'running' }
    })
    vi.spyOn(window, 'confirm').mockReturnValue(true)
    window.history.replaceState({}, '', '/network#gateway-control')
    render(<App />)
    const stop = await screen.findByRole('button', { name: '停止 OpenSurge' })
    await waitFor(() => expect(document.activeElement).toBe(stop))
    expect(screen.getByText('下一步：检查设备接入').closest('details')?.open).toBe(false)
    expect(screen.getByText('接管与恢复步骤').closest('details')?.open).toBe(false)
    expect(screen.queryByRole('button', { name: '跳过客户端验收' })).toBeNull()

    await userEvent.click(stop)
    expect(window.confirm).toHaveBeenCalledWith(expect.stringContaining('局域网设备可能立即断网'))
    expect(api.gateway).toHaveBeenCalledWith('stop')
    expect(waitForOperation).toHaveBeenCalledWith('stop-takeover')
    expect(api.validateClient).not.toHaveBeenCalled()
    expect(api.skipClientValidation).not.toHaveBeenCalled()
    expect(await screen.findByRole('button', { name: '路由器 DHCP 已恢复，执行 OFFER 探测' })).toBeTruthy()
    expect(screen.getByText('接管与恢复步骤').closest('details')?.open).toBe(true)
    expect(screen.getByText('停止网关成功')).toBeTruthy()
  })

  it('keeps takeover running when stop is cancelled or fails', async () => {
    vi.mocked(api.overview).mockResolvedValue({ ...overview, status: { ...overview.status, gateway: 'running' }, recovery: { ...overview.recovery, stage: 'gateway_active' } })
    vi.mocked(api.gateway).mockResolvedValueOnce({ id: 'stop-takeover-failed', kind: 'stop', state: 'running' })
    vi.mocked(waitForOperation).mockRejectedValueOnce(new Error('Network cleanup failed'))
    vi.spyOn(window, 'confirm').mockReturnValueOnce(false).mockReturnValueOnce(true)
    window.history.replaceState({}, '', '/network')
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: '停止 OpenSurge' }))
    expect(api.gateway).not.toHaveBeenCalled()
    await userEvent.click(screen.getByRole('button', { name: '停止 OpenSurge' }))
    expect(await screen.findByText('停止网关失败')).toBeTruthy()
    expect((screen.getByRole('button', { name: '停止 OpenSurge' }) as HTMLButtonElement).disabled).toBe(false)
    expect(screen.queryByRole('button', { name: '路由器 DHCP 已恢复，执行 OFFER 探测' })).toBeNull()
  })

  it('checks a device only on request, keeps confirmations, and allows stopping after a failed check', async () => {
    let currentOverview = { ...overview, status: { ...overview.status, gateway: 'running' }, recovery: { ...overview.recovery, stage: 'gateway_active' } }
    vi.mocked(api.overview).mockImplementation(async () => currentOverview)
    const plan = await api.gatewayPlan(false)
    vi.mocked(api.gatewayPlan).mockResolvedValueOnce({ ...plan, snapshot: { ...plan.snapshot, ipv6_default: true } })
    vi.mocked(api.validateClient).mockRejectedValueOnce(new Error('No device DNS query observed')).mockImplementationOnce(async () => {
      currentOverview = { ...currentOverview, recovery: { ...currentOverview.recovery, stage: 'client_validated' } }
    })
    window.history.replaceState({}, '', '/network')
    render(<App />)
    await userEvent.click(await screen.findByText('下一步：检查设备接入'))
    expect(api.validateClient).not.toHaveBeenCalled()
    const check = screen.getByRole('button', { name: '检查设备接入' }) as HTMLButtonElement
    await userEvent.type(screen.getByRole('textbox', { name: '设备 IPv4' }), '192.168.1.120')
    expect(check.disabled).toBe(true)
    await userEvent.click(screen.getByRole('checkbox', { name: '已在客户端确认默认网关/DNS 为 Mac，且没有显式代理' }))
    expect(check.disabled).toBe(true)
    await userEvent.click(screen.getByRole('checkbox', { name: '已知 IPv6 默认路由可能绕过 IPv4 设备策略' }))
    await userEvent.click(check)
    expect(api.validateClient).toHaveBeenCalledWith('192.168.1.120', true)
    expect(await screen.findByRole('alert')).toHaveProperty('textContent', 'No device DNS query observed')
    expect((screen.getByRole('button', { name: '停止 OpenSurge' }) as HTMLButtonElement).disabled).toBe(false)
    expect(screen.queryByText('已检查')).toBeNull()

    await userEvent.click(check)
    expect(await screen.findByText('已检查')).toBeTruthy()
    expect(screen.getByText('下一步：检查设备接入').closest('details')?.open).toBe(false)
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('navigates to the cooperative same-LAN DHCP recovery flow', async () => {
    render(<App />)
    await screen.findByRole('heading', { name: '全屋网关，一眼可见' })
    await userEvent.click(screen.getByRole('button', { name: '网络设置' }))
    expect(screen.getByRole('heading', { name: '网络与 DHCP 接管' })).toBeTruthy()
    expect(screen.getByText('合作式 IPv4 模式')).toBeTruthy()
    expect(window.location.pathname).toBe('/network')
  })

  it('navigates to the native applied-path connectivity page', async () => {
    render(<App />)
    await screen.findByRole('heading', { name: '全屋网关，一眼可见' })
    await userEvent.click(screen.getByRole('button', { name: '连通性' }))
    expect(screen.getByRole('heading', { name: '分流与网络连通性' })).toBeTruthy()
    expect(window.location.pathname).toBe('/connectivity')
  })

  it('opens network settings from the stopped Connections page without starting the gateway', async () => {
    const traffic = await api.deviceTraffic()
    vi.mocked(api.connections).mockResolvedValue({ ...traffic, gateway_totals: traffic.totals, unclassified: { ...traffic.gateway_local, key: 'unclassified', identity_source: 'unclassified' }, connections: [], connection_error: 'connection refused' })
    window.history.replaceState({}, '', '/connections')
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: '前往网络设置' }))
    expect(window.location.pathname).toBe('/network')
    expect(await screen.findByRole('heading', { name: '网络与 DHCP 接管' })).toBeTruthy()
    expect(api.gateway).not.toHaveBeenCalled()
  })

  it('targets active devices from the tray, including repeated navigation, while retaining per-device connection links', async () => {
    vi.mocked(api.overview).mockResolvedValue({ ...overview, status: { ...overview.status, gateway: 'running' } })
    const traffic = await api.deviceTraffic()
    vi.mocked(api.connections).mockResolvedValue({ ...traffic, gateway_totals: traffic.totals, unclassified: { ...traffic.gateway_local, key: 'unclassified', identity_source: 'unclassified' }, connections: [] })
    window.history.replaceState({}, '', '/diagnostics')
    render(<App />)
    await screen.findByRole('heading', { name: '诊断与 Provider' })

    fireEvent(window, new CustomEvent('opensurge:navigate', { detail: 'dashboard#active-devices' }))
    const devices = await screen.findByRole('region', { name: '活跃设备' })
    await waitFor(() => expect(document.activeElement).toBe(devices))
    expect(window.location.pathname + window.location.hash).toBe('/dashboard#active-devices')
    expect(scrollIntoView).toHaveBeenLastCalledWith({ behavior: 'smooth', block: 'start' })

    scrollIntoView.mockClear()
    fireEvent(window, new CustomEvent('opensurge:navigate', { detail: 'dashboard#active-devices' }))
    await waitFor(() => expect(scrollIntoView).toHaveBeenCalledOnce())
    expect(document.activeElement).toBe(devices)

    fireEvent(window, new CustomEvent('opensurge:navigate', { detail: 'connections?owner=gateway-local' }))
    await waitFor(() => expect(window.location.pathname).toBe('/connections'))
    expect(new URLSearchParams(window.location.search).get('owner')).toBe('gateway-local')
    expect((await screen.findByRole('button', { name: '查看 本机 Mac 的连接' })).getAttribute('aria-pressed')).toBe('true')
  })

  it('opens Connections from the dashboard and preserves its device, filters and scroll when returning', async () => {
    vi.mocked(api.overview).mockResolvedValue({ ...overview, status: { ...overview.status, gateway: 'running' } })
    const traffic = await api.deviceTraffic()
    vi.mocked(api.connections).mockResolvedValue({ ...traffic, gateway_totals: traffic.totals, unclassified: { ...traffic.gateway_local, key: 'unclassified', identity_source: 'unclassified' }, connections: [] })
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: '查看全部连接' }))
    expect(window.location.pathname).toBe('/connections')
    await userEvent.click(await screen.findByRole('button', { name: '查看 本机 Mac 的连接' }))
    await userEvent.type(screen.getByRole('searchbox'), 'example')
    await selectOption(screen.getByLabelText('来源地址族'), 'ipv6')
    Object.defineProperty(window, 'scrollY', { configurable: true, value: 420 })
    await userEvent.click(screen.getByRole('button', { name: '总览' }))
    await userEvent.click(screen.getByRole('button', { name: '连接' }))
    expect((await screen.findByRole('searchbox') as HTMLInputElement).value).toBe('example')
    expect((screen.getByLabelText('来源地址族') as HTMLButtonElement).value).toBe('ipv6')
    expect(screen.getByRole('button', { name: '查看 本机 Mac 的连接' }).getAttribute('aria-pressed')).toBe('true')
    expect(new URLSearchParams(window.location.search).get('owner')).toBe('gateway-local')
    await waitFor(() => expect(scrollTo).toHaveBeenLastCalledWith({ top: 420, behavior: 'instant' }))
    Object.defineProperty(window, 'scrollY', { configurable: true, value: 0 })
  })

  it.each(['applying_static', 'review_required'])('requires explicit review for %s without losing the old network data', async stage => {
    vi.mocked(api.overview).mockResolvedValue({ ...overview, recovery: { ...overview.recovery, stage } })
    vi.spyOn(window, 'confirm').mockReturnValueOnce(false).mockReturnValueOnce(true)
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: '网络设置' }))
    const archive = await screen.findByRole('button', { name: '已手动核对，归档恢复资料' })
    expect(screen.queryByRole('button', { name: '放弃恢复并销毁资料' })).toBeNull()
    if (stage === 'applying_static') expect(await screen.findByRole('button', { name: '重新设置并核对固定 IPv4' })).toBeTruthy()
    await userEvent.click(archive)
    expect(api.archiveRecovery).not.toHaveBeenCalled()
    await userEvent.click(archive)
    expect(api.archiveRecovery).toHaveBeenCalledOnce()
    expect(api.restoreMacDHCP).not.toHaveBeenCalled()
    expect(api.applyStatic).not.toHaveBeenCalled()
  })

  it('shows, links, downloads, and can discard the prepared recovery card', async () => {
    vi.spyOn(window, 'confirm').mockReturnValue(true)
    render(<App />)
    await screen.findByRole('heading', { name: '全屋网关，一眼可见' })
    await userEvent.click(screen.getByRole('button', { name: '网络设置' }))
    const card = (await screen.findByText('已保存的恢复资料')).closest('section')!
    expect(within(card).getByText('192.168.1.10')).toBeTruthy()
    expect(within(card).getByText('192.168.1.1, 1.1.1.1')).toBeTruthy()
    expect(within(card).getByText('Wi-Fi')).toBeTruthy()
    expect(within(card).getByText('en0')).toBeTruthy()
    const routerLinks = screen.getAllByRole('link', { name: '192.168.1.1' })
    expect(routerLinks.some(link => link.getAttribute('href') === 'http://192.168.1.1')).toBe(true)
    expect(screen.getAllByText('打不开?试试 https 或路由器专属域名').length).toBeGreaterThan(0)
    expect(screen.getByRole('link', { name: '查看恢复卡' }).getAttribute('href')).toBe('/api/v1/recovery/card')
    expect(screen.getByRole('link', { name: '下载恢复卡' }).getAttribute('href')).toBe('/api/v1/recovery/card?download=1')
    await userEvent.click(screen.getByRole('button', { name: '放弃恢复并销毁资料' }))
    expect(api.discardRecovery).toHaveBeenCalledOnce()
  })

  it('shows router shutdown guidance with the detected administration link', async () => {
    vi.mocked(api.overview).mockResolvedValue({ ...overview, recovery: { ...overview.recovery, stage: 'mac_static' } })
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: '网络设置' }))
    expect(await screen.findByText('关闭路由器 DHCP')).toBeTruthy()
    expect(screen.getByText('关闭 DHCP → 保存；保留路由器 LAN IP 不变')).toBeTruthy()
    expect(screen.getAllByRole('link', { name: '192.168.1.1' }).some(link => link.getAttribute('href') === 'http://192.168.1.1')).toBe(true)
  })

  it('shows fallback router discovery guidance when no IPv4 router was found', async () => {
    vi.mocked(api.overview).mockResolvedValue({ ...overview, recovery: { ...overview.recovery, stage: 'gateway_stopped_waiting_router_dhcp', network_snapshot: { ...overview.recovery.network_snapshot!, router: '' } } })
    vi.mocked(api.gatewayPlan).mockResolvedValue({
      schema_version: 1, revision: 'config-revision', topology: 'same_wifi_dhcp',
      snapshot: { network_service: 'Wi-Fi', interface: 'en0', ipv4: '192.168.1.20', subnet_mask: '255.255.255.0', router: '', dns: [], ipv6_default: false },
      protected_ipv4: [], dhcp_servers: [], warnings: [], blockers: [],
    })
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: '网络设置' }))
    expect(await screen.findByText('恢复路由器 DHCP')).toBeTruthy()
    expect(screen.getByText(/未能自动获取路由器地址/).textContent).toContain("networksetup -getinfo 'Wi-Fi'")
  })

  it('does not let takeover plan blockers lock post-stop recovery actions', async () => {
    vi.mocked(api.overview).mockResolvedValue({ ...overview, recovery: { ...overview.recovery, stage: 'gateway_stopped_waiting_router_dhcp' } })
    vi.mocked(api.gatewayPlan).mockResolvedValue({
      schema_version: 1, revision: 'config-revision', topology: 'same_wifi_dhcp',
      snapshot: { network_service: 'Wi-Fi', interface: 'en0', ipv4: '192.168.1.103', subnet_mask: '255.255.255.0', router: '192.168.1.1', dns: [], ipv6_default: false },
      protected_ipv4: [], dhcp_servers: [], warnings: [], blockers: ['Mac IPv4 192.168.1.103 differs from configured gateway.lan_ip 192.168.1.20'],
    })
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: '网络设置' }))
    expect((await screen.findByRole('button', { name: '路由器 DHCP 已恢复，执行 OFFER 探测' })).hasAttribute('disabled')).toBe(false)
    expect(screen.getByRole('button', { name: '跳过 OFFER 探测并恢复 Mac 自动 DHCP' }).hasAttribute('disabled')).toBe(false)
    expect(screen.getByRole('button', { name: '保留静态 IP 并结束' }).hasAttribute('disabled')).toBe(false)
    await userEvent.click(screen.getByRole('button', { name: '路由器 DHCP 已恢复，执行 OFFER 探测' }))
    expect(api.confirmRouterRestored).toHaveBeenCalledOnce()
  })

  it('manually finishes post-stop recovery only after explicit confirmation', async () => {
    vi.mocked(api.overview).mockResolvedValue({ ...overview, recovery: { ...overview.recovery, stage: 'gateway_stopped_waiting_router_dhcp' } })
    vi.spyOn(window, 'confirm').mockReturnValue(true)
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: '网络设置' }))
    await userEvent.click(await screen.findByRole('button', { name: '跳过 OFFER 探测并恢复 Mac 自动 DHCP' }))
    expect(window.confirm).toHaveBeenCalledWith(expect.stringContaining('如果路由器 DHCP 实际未恢复，Mac 可能断网'))
    expect(api.finishRecoveryManually).toHaveBeenCalledOnce()
  })

  it('can finish the post-stop flow while keeping the Mac static', async () => {
    vi.mocked(api.overview).mockResolvedValue({ ...overview, recovery: { ...overview.recovery, stage: 'gateway_stopped_waiting_router_dhcp' } })
    vi.spyOn(window, 'confirm').mockReturnValue(true)
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: '网络设置' }))
    await userEvent.click(await screen.findByRole('button', { name: '保留静态 IP 并结束' }))
    expect(window.confirm).toHaveBeenCalledWith(expect.stringContaining('不会探测路由器 DHCP，也不会把 Mac 切回自动 DHCP'))
    expect(api.finishRecoveryKeepingStatic).toHaveBeenCalledOnce()
    expect(api.restoreMacDHCP).not.toHaveBeenCalled()
    expect(api.confirmRouterRestored).not.toHaveBeenCalled()
  })

  it('does not immediately re-run IPv4 discovery after restoring Mac DHCP', async () => {
    vi.mocked(api.overview).mockResolvedValue({ ...overview, recovery: { ...overview.recovery, stage: 'router_dhcp_restored' } })
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: '网络设置' }))
    await screen.findByRole('button', { name: '将 Mac 恢复为自动 DHCP' })
    await waitFor(() => expect(api.gatewayPlan).toHaveBeenCalled())
    vi.mocked(api.gatewayPlan).mockClear()
    await userEvent.click(screen.getByRole('button', { name: '将 Mac 恢复为自动 DHCP' }))
    await waitFor(() => expect(api.restoreMacDHCP).toHaveBeenCalled())
    expect(api.gatewayPlan).not.toHaveBeenCalled()
    expect(screen.queryByText(/does not expose a complete IPv4 configuration/)).toBeNull()
  })

  it('switches between dark and light backgrounds and remembers the choice', async () => {
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: /^快捷设置：/ }))
    const toggle = await screen.findByRole('checkbox', { name: '深色模式' }) as HTMLInputElement
    expect(toggle.checked).toBe(true)
    await userEvent.click(toggle)
    expect(document.documentElement.dataset.theme).toBe('light')
    expect(window.localStorage.getItem('opensurge-theme')).toBe('light')
    expect(toggle.checked).toBe(false)
  })

  it('requires saving corrected configuration before the prepared recovery can advance', async () => {
    render(<App />)
    await screen.findByRole('heading', { name: '全屋网关，一眼可见' })
    await userEvent.click(screen.getByRole('button', { name: '网络设置' }))
    const save = await screen.findByRole('button', { name: '保存网络配置' })
    expect(save.hasAttribute('disabled')).toBe(false)
    await userEvent.clear(screen.getByLabelText('Mac 网关 IPv4'))
    await userEvent.type(screen.getByLabelText('Mac 网关 IPv4'), '192.168.1.21')
    expect(screen.getByText('网络配置有未保存的修改。先保存配置，再保存恢复资料或继续第 2 步。')).toBeTruthy()
    expect(screen.getByRole('button', { name: '将 Mac 切换为固定 IPv4' }).hasAttribute('disabled')).toBe(true)
  })

  it('saves the opt-in macOS HTTP and HTTPS system proxy coordination mode', async () => {
    vi.mocked(api.saveConfig).mockImplementation(async config => ({ ...config, revision: 'updated-revision' }))
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: '网络设置' }))
    const systemProxy = await screen.findByRole('checkbox', { name: '同时启用 macOS HTTP/HTTPS 系统代理' })
    expect(systemProxy.hasAttribute('disabled')).toBe(false)
    expect(screen.getByText(/SafeDNS、DNS Proxy、内容过滤/)).toBeTruthy()
    expect(screen.getAllByText('已关闭').length).toBeGreaterThanOrEqual(1)
    await userEvent.click(systemProxy)
    expect(systemProxy.closest('label')?.classList.contains('is-on')).toBe(true)
    expect(screen.queryByRole('checkbox', { name: '启用每设备策略' })).toBeNull()
    expect(screen.queryByText('device_policy.file')).toBeNull()
    await userEvent.click(screen.getByRole('button', { name: '保存网络配置' }))
    await waitFor(() => expect(api.saveConfig).toHaveBeenCalledWith(expect.objectContaining({ local_system_proxy: { enabled: true }, device_policy: { enabled: true, protected_ipv4: [] } })))
  })

  it('always enables device policy when saving a legacy config and keeps protected addresses editable', async () => {
    vi.mocked(api.saveConfig).mockImplementation(async config => ({ ...config, revision: 'updated-revision' }))
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: '网络设置' }))
    const protectedAddresses = await screen.findByLabelText('受保护的 IPv4')
    expect(protectedAddresses.hasAttribute('disabled')).toBe(false)
    expect(screen.queryByRole('checkbox', { name: '启用每设备策略' })).toBeNull()
    await userEvent.type(protectedAddresses, '192.168.1.2, 192.168.1.3')
    await userEvent.click(screen.getByRole('button', { name: '保存网络配置' }))
    await waitFor(() => expect(api.saveConfig).toHaveBeenCalledWith(expect.objectContaining({ device_policy: { enabled: true, protected_ipv4: ['192.168.1.2', '192.168.1.3'] } })))
  })

  it('guides a legacy device configuration to network settings without a policy toggle', async () => {
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: '设备' }))
    expect(await screen.findByText('请先在网络设置中保存一次配置，设备管理会自动完成初始化。')).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: '前往网络设置' }))
    expect(await screen.findByRole('button', { name: '保存网络配置' })).toBeTruthy()
    expect(screen.queryByRole('checkbox', { name: '启用每设备策略' })).toBeNull()
  })

  it('keeps Mihomo and DNS controls in a collapsed advanced group and saves fake-IP persistence', async () => {
    vi.mocked(api.saveConfig).mockImplementation(async config => ({ ...config, revision: 'updated-revision' }))
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: '网络设置' }))

    const summary = screen.getByText('高级 Mihomo / DNS 设置').closest('summary')!
    const advanced = summary.closest('details') as HTMLDetailsElement
    expect(advanced.open).toBe(false)
    await userEvent.click(summary)
    expect(advanced.open).toBe(true)
    expect(within(advanced).getByLabelText('上游 DNS')).toBeTruthy()
    expect(within(advanced).getByLabelText('透明代理模式')).toBeTruthy()
    expect(within(advanced).getByLabelText('TUN 协议栈').hasAttribute('disabled')).toBe(true)
    expect(within(advanced).getByText(/当前后台服务未提供协议栈/)).toBeTruthy()
    expect(within(advanced).getByText('OpenSurge 会保留并合并：')).toBeTruthy()
    expect(within(advanced).getByText('OpenSurge 自主管理，不保留导入值：')).toBeTruthy()
    const persistence = within(advanced).getByRole('checkbox', { name: '重启后保留 fake-IP 映射' })
    expect((persistence as HTMLInputElement).checked).toBe(true)
    await userEvent.click(persistence)
    await userEvent.click(screen.getByRole('button', { name: '保存网络配置' }))

    await waitFor(() => expect(api.saveConfig).toHaveBeenCalledWith(expect.objectContaining({ mihomo: { store_fake_ip: false, sniffer_enabled: false } })))
    expect(vi.mocked(api.saveConfig).mock.calls[0][0].transparent).not.toHaveProperty('tun_stack')
  })

  it('opens the locked advanced TUN field from failed recovery without triggering a network action', async () => {
    const active = overviewFor('same_lan', 'degraded')
    vi.mocked(api.overview).mockResolvedValue({
      ...active, status: { ...active.status, runtime_state: 'active', tun: 'unknown' },
      mihomo_recovery: { state: 'failed', reason: 'process_missing' },
    })
    const config = configFor('same_lan')
    config.transparent.tun_stack = 'mixed'
    vi.mocked(api.config).mockResolvedValue(config)
    window.history.replaceState({}, '', '/connectivity')
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: '查看 TUN 协议栈设置' }))
    expect(window.location.pathname + window.location.hash).toBe('/network#tun-stack')
    const stack = await screen.findByRole('combobox', { name: 'TUN 协议栈' })
    expect(stack.closest('details')?.open).toBe(true)
    expect(stack.hasAttribute('disabled')).toBe(true)
    expect(document.activeElement).toBe(stack.closest('#tun-stack'))
    expect(screen.getByText('已保存 mixed · 运行栈未确认')).toBeTruthy()
    expect(screen.getByText(/停止网关会中断现有连接/)).toBeTruthy()
    expect(screen.getByRole('button', { name: '停止旁路由模式' }).hasAttribute('disabled')).toBe(false)
    expect(api.gateway).not.toHaveBeenCalled()
    expect(api.saveConfig).not.toHaveBeenCalled()
  })

  it('only updates the saved stack on save and waits for an explicit gateway start', async () => {
    const config = configFor('same_lan')
    config.transparent.tun_stack = 'mixed'
    vi.mocked(api.config).mockResolvedValue(config)
    vi.mocked(api.overview).mockResolvedValue(overviewFor('same_lan', 'stopped'))
    vi.mocked(api.saveConfig).mockImplementationOnce(async value => ({ ...value, revision: 'new-stack' }))
    window.history.replaceState({}, '', '/network#tun-stack')
    render(<App />)
    const stack = await screen.findByRole('combobox', { name: 'TUN 协议栈' })
    expect(document.activeElement).toBe(stack)
    await userEvent.click(stack)
    expect(screen.getAllByRole('option').map(item => item.dataset.value)).toEqual(['mixed', 'gvisor'])
    await userEvent.click(screen.getByRole('option', { name: 'gVisor' }))
    expect(screen.getByText('已保存 mixed · TUN 未运行')).toBeTruthy()
    const start = screen.getByRole('button', { name: '启动旁路由模式' })
    expect(start.hasAttribute('disabled')).toBe(true)
    expect(api.saveConfig).not.toHaveBeenCalled()
    await userEvent.click(screen.getByRole('button', { name: '保存网络配置' }))
    expect(api.saveConfig).toHaveBeenCalledWith(expect.objectContaining({ transparent: { ...config.transparent, tun_stack: 'gvisor' } }))
    expect(await screen.findByText('已保存 gvisor · TUN 未运行')).toBeTruthy()
    expect(start.hasAttribute('disabled')).toBe(false)
    expect(api.gateway).not.toHaveBeenCalled()
  })

  it('keeps system when TUN is disabled, then offers it again when re-enabled', async () => {
    const config = configFor('isolated_lan')
    config.transparent.tun_stack = 'system'
    vi.mocked(api.config).mockResolvedValue(config)
    vi.mocked(api.overview).mockResolvedValue(overviewFor('isolated_lan', 'stopped'))
    vi.mocked(api.saveConfig).mockImplementationOnce(async value => ({ ...value, revision: 'tun-off' }))
    window.history.replaceState({}, '', '/network#tun-stack')
    render(<App />)
    const stack = await screen.findByRole('combobox', { name: 'TUN 协议栈' })
    expect(stack.textContent).toContain('system')
    const mode = screen.getByRole('combobox', { name: '透明代理模式' })
    await selectOption(mode, 'off')
    expect(stack.hasAttribute('disabled')).toBe(true)
    await userEvent.click(screen.getByRole('button', { name: '保存网络配置' }))
    expect(api.saveConfig).toHaveBeenCalledWith(expect.objectContaining({ transparent: expect.objectContaining({ mode: 'off', tun_stack: 'system' }) }))
    await selectOption(mode, 'tun')
    await selectOption(stack, 'gvisor')
    await selectOption(stack, 'system')
    expect(stack.textContent).toContain('system')
  })

  it('keeps the TUN stack locked until DHCP restoration is complete', async () => {
    const config = configFor('same_wifi_dhcp')
    config.transparent.tun_stack = 'mixed'
    vi.mocked(api.config).mockResolvedValue(config)
    vi.mocked(api.overview).mockResolvedValue({ ...overview, recovery: { ...overview.recovery, stage: 'router_dhcp_restored' } })
    window.history.replaceState({}, '', '/network#tun-stack')
    render(<App />)
    const stack = await screen.findByRole('combobox', { name: 'TUN 协议栈' })
    expect(stack.hasAttribute('disabled')).toBe(true)
    expect(screen.getByText(/完成 DHCP 恢复/)).toBeTruthy()
    expect(screen.getByRole('button', { name: '保存网络配置' }).hasAttribute('disabled')).toBe(true)
    vi.mocked(api.overview).mockResolvedValue(overviewFor('same_wifi_dhcp', 'stopped'))
    await userEvent.click(screen.getByRole('button', { name: '将 Mac 恢复为自动 DHCP' }))
    await waitFor(() => expect(stack.hasAttribute('disabled')).toBe(false))
    expect(api.gateway).not.toHaveBeenCalled()
    expect(api.saveConfig).not.toHaveBeenCalled()
  })

  it('distinguishes saved and observed TUN stacks in English', async () => {
    const config = configFor('same_lan')
    config.transparent.tun_stack = 'gvisor'
    vi.mocked(api.config).mockResolvedValue(config)
    const active = overviewFor('same_lan', 'running')
    vi.mocked(api.overview).mockResolvedValue({
      ...active, ui_preferences: { schema_version: 1, language: 'en' },
      status: { ...active.status, tun: 'ready', tun_stack: 'mixed', mihomo: 'running' },
    })
    window.history.replaceState({}, '', '/network#tun-stack')
    render(<App />)
    const stack = await screen.findByRole('combobox', { name: 'TUN stack' })
    expect(stack.hasAttribute('disabled')).toBe(true)
    expect(screen.getByText('Saved gvisor · Active mixed')).toBeTruthy()
    expect(stack.closest('details')?.textContent).not.toMatch(/[\u3400-\u9fff]/)
  })

  it.each([false, true])('saves the Sniffer master switch from enabled=%s and retains fake-IP persistence', async enabled => {
    const saved = await api.config()
    vi.mocked(api.config).mockResolvedValue({ ...saved, mihomo: { ...saved.mihomo, sniffer_enabled: enabled } })
    vi.mocked(api.saveConfig).mockImplementation(async config => ({ ...config, revision: 'updated-revision' }))
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: '网络设置' }))
    await userEvent.click(screen.getByText('高级 Mihomo / DNS 设置').closest('summary')!)
    const sniffer = screen.getByRole('checkbox', { name: '启用 Sniffer' })
    expect((sniffer as HTMLInputElement).checked).toBe(enabled)
    await userEvent.click(sniffer)
    await userEvent.click(screen.getByRole('button', { name: '保存网络配置' }))
    await waitFor(() => expect(api.saveConfig).toHaveBeenCalledWith(expect.objectContaining({ mihomo: { store_fake_ip: true, sniffer_enabled: !enabled } })))
    expect((sniffer as HTMLInputElement).checked).toBe(!enabled)
  })

  it('shows the fixed IPv4 readback warning during recovery step 2', async () => {
    vi.mocked(api.gatewayPlan).mockResolvedValue({
      schema_version: 1, revision: 'config-revision', topology: 'same_wifi_dhcp',
      snapshot: { network_service: 'Wi-Fi', interface: 'en0', ipv4: '192.168.1.20', subnet_mask: '255.255.255.0', router: '192.168.1.1', dns: ['192.168.1.1'], ipv6_default: false },
      protected_ipv4: ['192.168.1.1', '192.168.1.20'], dhcp_servers: [], warnings: [], blockers: [],
    })
    vi.mocked(api.applyStatic).mockRejectedValue(new RequestError(502, 'static_ipv4_not_applied', 'Mac 仍未使用预期的固定 IPv4 192.168.1.20。请在系统设置中确认“配置 IPv4”为“手动”后重试。'))
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: '网络设置' }))
    await userEvent.click(await screen.findByRole('button', { name: '将 Mac 切换为固定 IPv4' }))

    const warning = await screen.findByRole('alert')
    expect(warning.textContent).toContain('Mac 仍未使用预期的固定 IPv4 192.168.1.20')
    expect(api.applyStatic).toHaveBeenCalledOnce()
  })

  it('expands the DHCP takeover explanation by default and switches mode details', async () => {
    render(<App />)
    await screen.findByRole('heading', { name: '全屋网关，一眼可见' })
    await userEvent.click(screen.getByRole('button', { name: '网络设置' }))

    const takeover = await screen.findByRole('button', { name: /局域网 DHCP 接管/ })
    const manual = screen.getByRole('button', { name: /旁路由模式/ })
    const detail = document.getElementById('network-mode-detail')
    expect(takeover.getAttribute('aria-expanded')).toBe('true')
    expect(detail?.getAttribute('aria-hidden')).toBe('false')
    expect(detail?.classList.contains('open')).toBe(true)
    expect(within(detail!).getByText('让现有局域网设备自动接入 OpenSurge')).toBeTruthy()
    expect(within(detail!).getByText('OpenSurge 会通过引导流程，协助你逐步完成网络设置、启动确认和停止后的网络恢复。')).toBeTruthy()
    expect(within(detail!).getByRole('img', { name: /主路由关闭 DHCP/ })).toBeTruthy()

    await userEvent.click(manual)
    expect(manual.getAttribute('aria-expanded')).toBe('true')
    expect(manual.getAttribute('aria-pressed')).toBe('true')
    expect(takeover.getAttribute('aria-expanded')).toBe('false')
    expect(within(detail!).getByText('仅让局域网内的部分设备通过 OpenSurge 上网')).toBeTruthy()
    expect(within(detail!).getByText('手工设置为使用 OpenSurge 的设备')).toBeTruthy()

    await userEvent.click(manual)
    expect(manual.getAttribute('aria-expanded')).toBe('false')
    expect(detail?.getAttribute('aria-hidden')).toBe('true')
    expect(detail?.classList.contains('open')).toBe(false)
  })

  it('switches DHCP takeover to same-LAN while retaining main-router devices', async () => {
    const current = { ...configFor('same_wifi_dhcp'), device_policy: { enabled: true, protected_ipv4: [] } }
    vi.mocked(api.overview).mockResolvedValue(overviewFor('same_wifi_dhcp', 'stopped'))
    vi.mocked(api.config).mockResolvedValue(current)
    vi.mocked(api.devicePolicy).mockResolvedValue({ schema_version: 1, revision: 'policy-r', policy: {
      devices: [{ id: 'console', mac: 'aa:bb:cc:dd:ee:05', ipv4: '192.168.1.190', profile: 'home', gateway_target: 'upstream_router', egress_mode: 'dedicated' }],
      profiles: [{ id: 'home', default_policies: ['DIRECT'], rules: [] }], templates: [], rule_sets: [],
    } })
    vi.mocked(api.saveConfig).mockImplementation(async config => ({ ...config, revision: 'updated-revision' }))
    render(<App />)

    await userEvent.click(await screen.findByRole('button', { name: '网络设置' }))
    await userEvent.click(screen.getByRole('button', { name: /旁路由模式/ }))
    await userEvent.click(screen.getByRole('button', { name: '保存网络配置' }))

    await waitFor(() => expect(api.saveConfig).toHaveBeenCalledWith(expect.objectContaining({
      gateway: expect.objectContaining({ mode: 'same_lan' }),
      dhcp: expect.objectContaining({ enabled: false }),
    })))
    expect(api.saveDevicePolicy).not.toHaveBeenCalled()
    expect(screen.queryByText(/请先在设备页将这些设备切回 OpenSurge/)).toBeNull()
  })

  it('switches from same-LAN to DHCP without a migration dialog when every device already has a MAC', async () => {
    const current = { ...configFor('same_lan'), device_policy: { enabled: true, protected_ipv4: [] } }
    vi.mocked(api.overview).mockResolvedValue(overviewFor('same_lan', 'stopped'))
    vi.mocked(api.config).mockResolvedValue(current)
    vi.mocked(api.devicePolicy).mockResolvedValue({ schema_version: 1, revision: 'policy-r', policy: {
      devices: [{ id: 'phone', mac: 'aa:bb:cc:dd:ee:01', ipv4: '192.168.1.137', profile: 'home', egress_mode: 'inherit_global' }],
      profiles: [{ id: 'home', default_policies: ['DIRECT'], rules: [] }], templates: [], rule_sets: [],
    } })
    vi.mocked(api.saveConfig).mockImplementation(async config => ({ ...config, revision: 'updated-revision' }))
    render(<App />)

    await userEvent.click(await screen.findByRole('button', { name: '网络设置' }))
    await userEvent.click(screen.getByRole('button', { name: /局域网 DHCP 接管/ }))
    expect(api.networkDefaults).not.toHaveBeenCalled()
    await userEvent.click(screen.getByRole('button', { name: '保存网络配置' }))

    await waitFor(() => expect(api.saveConfig).toHaveBeenCalled())
    expect(screen.queryByRole('dialog', { name: /确认设备身份/ })).toBeNull()
    expect(api.saveDevicePolicy).not.toHaveBeenCalled()
  })

  it('prefills an observed MAC and asks for confirmation before switching to DHCP', async () => {
    const current = { ...configFor('same_lan'), device_policy: { enabled: true, protected_ipv4: [] } }
    const policy = {
      devices: [{ id: 'speaker', name: 'Speaker', mac: '', ipv4: '192.168.1.137', profile: 'home', egress_mode: 'inherit_global' as const }],
      profiles: [{ id: 'home', default_policies: ['DIRECT'], rules: [] }], templates: [], rule_sets: [],
    }
    vi.mocked(api.overview).mockResolvedValue(overviewFor('same_lan', 'stopped'))
    vi.mocked(api.config).mockResolvedValue(current)
    vi.mocked(api.devicePolicy).mockResolvedValue({ schema_version: 1, revision: 'policy-r', policy })
    vi.mocked(api.devices).mockResolvedValue({ drift: false, applied: false, devices: [], leases: [], observed_devices: [{ ip: '192.168.1.137', mac: 'AA:BB:CC:DD:EE:37', active_connections: 0, neighbor_observed: true }] })
    vi.mocked(api.saveDevicePolicy).mockImplementation(async next => ({ schema_version: 1, revision: 'policy-next', policy: next }))
    vi.mocked(api.saveConfig).mockImplementation(async config => ({ ...config, revision: 'updated-revision' }))
    render(<App />)

    await userEvent.click(await screen.findByRole('button', { name: '网络设置' }))
    await userEvent.click(screen.getByRole('button', { name: /局域网 DHCP 接管/ }))
    await userEvent.click(screen.getByRole('button', { name: '保存网络配置' }))

    const dialog = await screen.findByRole('dialog', { name: '确认设备身份后切换 DHCP 模式' })
    expect(dialog.textContent).toContain('Speaker')
    expect(dialog.textContent).toContain('aa:bb:cc:dd:ee:37')
    expect(api.saveConfig).not.toHaveBeenCalled()
    await userEvent.click(within(dialog).getByRole('button', { name: '确认 MAC 并切换' }))
    await waitFor(() => expect(api.saveDevicePolicy).toHaveBeenCalledWith(expect.objectContaining({ devices: [expect.objectContaining({ id: 'speaker', mac: 'aa:bb:cc:dd:ee:37' })] }), 'policy-r'))
    expect(api.saveConfig).toHaveBeenCalled()
  })

  it('offers inspection or an explicit paused-policy switch when an IP-only device has no observed MAC', async () => {
    const current = { ...configFor('same_lan'), device_policy: { enabled: true, protected_ipv4: [] } }
    vi.mocked(api.overview).mockResolvedValue(overviewFor('same_lan', 'stopped'))
    vi.mocked(api.config).mockResolvedValue(current)
    vi.mocked(api.devicePolicy).mockResolvedValue({ schema_version: 1, revision: 'policy-r', policy: {
      devices: [{ id: 'speaker', name: 'Speaker', mac: '', ipv4: '192.168.1.137', profile: 'home', egress_mode: 'inherit_global' }],
      profiles: [{ id: 'home', default_policies: ['DIRECT'], rules: [] }], templates: [], rule_sets: [],
    } })
    vi.mocked(api.devices).mockResolvedValue({ drift: false, applied: false, devices: [], leases: [], observed_devices: [{ ip: '192.168.1.137', active_connections: 1, neighbor_observed: false }] })
    vi.mocked(api.saveConfig).mockImplementation(async config => ({ ...config, revision: 'updated-revision' }))
    render(<App />)

    await userEvent.click(await screen.findByRole('button', { name: '网络设置' }))
    await userEvent.click(screen.getByRole('button', { name: /局域网 DHCP 接管/ }))
    await userEvent.click(screen.getByRole('button', { name: '保存网络配置' }))

    const dialog = await screen.findByRole('dialog', { name: '确认设备身份后切换 DHCP 模式' })
    expect(dialog.textContent).toContain('这些设备的策略将在 DHCP 模式下暂停，补充 MAC 后恢复。')
    expect(within(dialog).getByRole('button', { name: '检查设备' })).toBeTruthy()
    expect(within(dialog).getByRole('button', { name: '取消' })).toBeTruthy()
    await userEvent.click(within(dialog).getByRole('button', { name: '仍然切换并暂停这些策略' }))
    await waitFor(() => expect(api.saveConfig).toHaveBeenCalled())
    expect(api.saveDevicePolicy).not.toHaveBeenCalled()
  })

  it('selects an isolated topology in the revisioned network editor', async () => {
    render(<App />)
    await screen.findByRole('heading', { name: '全屋网关，一眼可见' })
    await userEvent.click(screen.getByRole('button', { name: '网络设置' }))
    expect(screen.getByRole('button', { name: /局域网 DHCP 接管/ })).toBeTruthy()
    const isolated = await screen.findByRole('button', { name: /独立下游 LAN/ })
    await userEvent.click(isolated)
    expect(isolated.getAttribute('aria-pressed')).toBe('true')
    expect(isolated.getAttribute('aria-expanded')).toBe('true')
    expect(within(document.getElementById('network-mode-detail')!).getByText('通过独立 AP、SSID 或 VLAN 接入 OpenSurge')).toBeTruthy()
    expect(screen.getByLabelText('下游 LAN 接口')).toBeTruthy()
    expect(screen.getByLabelText('上游 DNS')).toBeTruthy()
    const ipv6Card = screen.getByRole('article', { name: '下游 IPv6' })
    const ipv6DNS = within(ipv6Card).getByRole('checkbox', { name: '解析 IPv6 域名' })
    await userEvent.click(ipv6DNS)
    expect(ipv6DNS.closest('label')?.classList.contains('is-on')).toBe(true)
    const always = within(ipv6Card).getByRole('button', { name: /总是开启/ })
    await userEvent.click(always)
    expect(always.getAttribute('aria-pressed')).toBe('true')
    expect(within(ipv6Card).getByText('OpenSurge ULA · 自动')).toBeTruthy()
    expect(within(ipv6Card).getByText('经此 Mac · 自动')).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: 'mihomo DNS（推荐）' }))
    expect((screen.getByLabelText('上游 DNS') as HTMLInputElement).value).toBe('127.0.0.1#1053')
    await userEvent.click(screen.getByRole('button', { name: '公共 DNS（调试）' }))
    expect((screen.getByLabelText('上游 DNS') as HTMLInputElement).value).toBe('1.1.1.1')
    expect(screen.getByText('填写顺序')).toBeTruthy()
    expect(screen.getByText(/保存不会立即改动网络/)).toBeTruthy()
    expect(screen.getByText('有未保存的修改')).toBeTruthy()
    expect(screen.getByRole('button', { name: '保存网络配置' })).toBeTruthy()
  })

  it('saves the Mac IPv6 opt-out independently of DNS and downstream IPv6', async () => {
    const base = configFor('isolated_lan')
    const current = { ...base, transparent: { ...base.transparent, tun_ipv6: 'always' as const }, dns: { ...base.dns, ipv6: true } }
    vi.mocked(api.overview).mockResolvedValue(overviewFor('isolated_lan', 'stopped'))
    vi.mocked(api.config).mockResolvedValue(current)
    vi.mocked(api.saveConfig).mockImplementation(async config => ({ ...config, revision: 'updated-revision' }))
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: '网络设置' }))
    const toggle = await screen.findByRole('checkbox', { name: '接管 Mac 本机 IPv6' })
    expect((toggle as HTMLInputElement).checked).toBe(true)
    await userEvent.click(toggle)
    await userEvent.click(screen.getByRole('button', { name: '保存网络配置' }))
    await waitFor(() => expect(api.saveConfig).toHaveBeenCalled())
    const saved = vi.mocked(api.saveConfig).mock.calls[0][0]
    expect(saved.transparent.mac_tun_ipv6).toBe(false)
    expect(saved.transparent.tun_ipv6).toBe('always')
    expect(saved.dns).toEqual(current.dns)
  })

  it('saves the downstream IPv6 card without changing IPv4 settings', async () => {
    const current = {
      ...configFor('isolated_lan'),
      gateway: { ...configFor('isolated_lan').gateway, interface: 'en7', upstream_interface: 'en0' },
    }
    vi.mocked(api.overview).mockResolvedValue(overviewFor('isolated_lan', 'stopped'))
    vi.mocked(api.config).mockResolvedValue(current)
    vi.mocked(api.saveConfig).mockImplementation(async config => ({ ...config, revision: 'updated-revision' }))
    render(<App />)

    await userEvent.click(await screen.findByRole('button', { name: '网络设置' }))
    const ipv6Card = await screen.findByRole('article', { name: '下游 IPv6' })
    await userEvent.click(within(ipv6Card).getByRole('button', { name: /自动.*推荐/ }))
    await userEvent.click(within(ipv6Card).getByRole('checkbox', { name: '解析 IPv6 域名' }))
    await userEvent.click(screen.getByRole('button', { name: '保存网络配置' }))

    await waitFor(() => expect(api.saveConfig).toHaveBeenCalled())
    const saved = vi.mocked(api.saveConfig).mock.calls[0][0]
    expect(saved.transparent.tun_ipv6).toBe('auto')
    expect(saved.dns.ipv6).toBe(true)
    expect(saved.gateway).toEqual(current.gateway)
    expect(saved.dhcp).toEqual(current.dhcp)
    expect(saved.dns.listen).toBe(current.dns.listen)
    expect(saved.dns.upstream).toBe(current.dns.upstream)
  })

  it('opens selective manual IPv6 in bypass-router mode without advertising RA', async () => {
    const base = configFor('isolated_lan')
    const current = {
      ...base,
      gateway: { ...base.gateway, interface: 'en7', upstream_interface: 'en0' },
      dns: { ...base.dns, ipv6: true },
      transparent: { ...base.transparent, tun_ipv6: 'always' as const },
    }
    vi.mocked(api.overview).mockResolvedValue(overviewFor('isolated_lan', 'stopped'))
    vi.mocked(api.config).mockResolvedValue(current)
    vi.mocked(api.saveConfig).mockImplementation(async config => ({ ...config, revision: 'updated-revision' }))
    render(<App />)

    await userEvent.click(await screen.findByRole('button', { name: '网络设置' }))
    await userEvent.click(screen.getByRole('button', { name: /旁路由模式/ }))
    const ipv6Card = screen.getByRole('article', { name: '下游 IPv6' })
    expect(within(ipv6Card).getByText('只接入手工配置的设备')).toBeTruthy()
    expect(within(ipv6Card).getByText('OpenSurge 不会广播 RA')).toBeTruthy()
    expect(within(ipv6Card).getByText('OpenSurge ULA · 手工')).toBeTruthy()
    expect(ipv6Card.textContent).toContain('默认网关与 DNS 均使用 fe80::700%en7')
    const clientGuide = screen.getByRole('complementary', { name: '旁路由设备填写速查' })
    expect(clientGuide.textContent).toContain('192.168.1.x/24')
    expect(clientGuide.textContent).toContain('默认网关192.168.1.20')
    expect(clientGuide.textContent).toContain('fe80::700%en7')
    expect(clientGuide.textContent).toContain('DNSfe80::700%en7')
    const readiness = within(ipv6Card).getByRole('checkbox', { name: '我已知晓共享局域网 IPv6 前置条件' })
    expect((readiness as HTMLInputElement).checked).toBe(false)
    await userEvent.click(readiness)
    await userEvent.click(screen.getByRole('button', { name: '保存网络配置' }))

    await waitFor(() => expect(api.saveConfig).toHaveBeenCalled())
    const saved = vi.mocked(api.saveConfig).mock.calls[0][0]
    expect(saved.transparent.tun_ipv6).toBe('always')
    expect(saved.transparent.ipv6_shared_l2_ready).toBe(true)
    expect(saved.dns.ipv6).toBe(true)
    expect(saved.gateway.interface).toBe(current.gateway.interface)
    expect(saved.gateway.lan_ip).toBe(current.gateway.lan_ip)
    expect(saved.dhcp.range_start).toBe(current.dhcp.range_start)
  })

  it('opens LAN-wide automatic IPv6 in DHCP takeover mode after readiness confirmation', async () => {
    const current = configFor('same_wifi_dhcp')
    vi.mocked(api.overview).mockResolvedValue(overviewFor('same_wifi_dhcp', 'stopped'))
    vi.mocked(api.config).mockResolvedValue(current)
    vi.mocked(api.saveConfig).mockImplementation(async config => ({ ...config, revision: 'updated-revision' }))
    render(<App />)

    await userEvent.click(await screen.findByRole('button', { name: '网络设置' }))
    const ipv6Card = await screen.findByRole('article', { name: '下游 IPv6' })
    expect(within(ipv6Card).getByText('确认 OpenSurge 是唯一 IPv6 路由提供者')).toBeTruthy()
    const readiness = within(ipv6Card).getByRole('checkbox', { name: '我已知晓共享局域网 IPv6 前置条件' })
    expect(readiness.closest('label')?.classList.contains('ipv6-readiness-ack')).toBe(true)
    expect(within(ipv6Card).getByText('我已知晓上述前置条件')).toBeTruthy()
    await userEvent.click(readiness)
    await userEvent.click(within(ipv6Card).getByRole('button', { name: /总是开启/ }))
    await userEvent.click(within(ipv6Card).getByRole('checkbox', { name: '解析 IPv6 域名' }))
    expect(within(ipv6Card).getByText('OpenSurge ULA · 自动')).toBeTruthy()
    expect(within(ipv6Card).getByText('全 LAN IPv6 都会经 Mac')).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: '保存网络配置' }))

    await waitFor(() => expect(api.saveConfig).toHaveBeenCalled())
    const saved = vi.mocked(api.saveConfig).mock.calls[0][0]
    expect(saved.transparent.tun_ipv6).toBe('always')
    expect(saved.transparent.ipv6_shared_l2_ready).toBe(true)
    expect(saved.dns.ipv6).toBe(true)
    expect(saved.gateway.mode).toBe('same_wifi_dhcp')
    expect(saved.dhcp.enabled).toBe(true)
  })

  it('shows the active IPv6 provider path in user-facing runtime terms', async () => {
    const base = configFor('isolated_lan')
    vi.mocked(api.config).mockResolvedValue({
      ...base,
      gateway: { ...base.gateway, interface: 'en7', upstream_interface: 'en0' },
      dns: { ...base.dns, ipv6: true },
      transparent: { ...base.transparent, tun_ipv6: 'auto' },
    })
    vi.mocked(api.overview).mockResolvedValue({
      ...overviewFor('isolated_lan', 'running'),
      status: {
        ...overviewFor('isolated_lan', 'running').status,
        dns_ipv6: true,
        tun_ipv6_requested: 'auto',
        ipv6_packet: 'ready',
        native_ipv6_available: true,
        ipv6_reason: 'native_ipv6_available',
      },
    })
    render(<App />)

    await userEvent.click(await screen.findByRole('button', { name: '网络设置' }))
    const ipv6Card = await screen.findByRole('article', { name: '下游 IPv6' })
    expect(within(ipv6Card).getAllByText('正在接管').length).toBeGreaterThan(0)
    expect(within(ipv6Card).getByText('已检测到上游原生 IPv6')).toBeTruthy()
    expect(within(ipv6Card).getByText('已接管')).toBeTruthy()
  })

  it('confirms source deletion, supports cancellation, and removes the deleted card', async () => {
    const source = { ...sourceForDNS(), desired: false, applied: false }
    vi.mocked(api.sources).mockResolvedValue({ revision: 'sources-r1', sources: [source] })
    vi.mocked(api.deleteSource).mockImplementation(async () => {
      vi.mocked(api.sources).mockResolvedValue({ revision: 'sources-r1', sources: [] })
      return { deleted: source.id }
    })
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: '代理与规则源' }))
    await userEvent.click(await screen.findByRole('button', { name: '删除来源 Home' }))
    let dialog = screen.getByRole('dialog', { name: '删除来源“Home”？' })
    expect(within(dialog).getByText(/全部历史快照及保存的订阅地址/)).toBeTruthy()
    await userEvent.click(within(dialog).getByRole('button', { name: '取消' }))
    expect(api.deleteSource).not.toHaveBeenCalled()
    await userEvent.click(screen.getByRole('button', { name: '删除来源 Home' }))
    fireEvent(screen.getByRole('dialog'), new Event('cancel', { cancelable: true }))
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(api.deleteSource).not.toHaveBeenCalled()
    await userEvent.click(screen.getByRole('button', { name: '删除来源 Home' }))
    dialog = screen.getByRole('dialog', { name: '删除来源“Home”？' })
    await userEvent.click(within(dialog).getByRole('button', { name: '确认删除来源' }))
    expect(api.deleteSource).toHaveBeenCalledExactlyOnceWith('home', 'sources-r1')
    expect(await screen.findByText('尚未导入任何来源')).toBeTruthy()
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(screen.getByText('已删除来源“Home”及其历史快照。')).toBeTruthy()
    const notifications = screen.getByRole('complementary', { name: '操作结果通知' })
    expect(within(notifications).getByText('来源已删除')).toBeTruthy()
    expect(within(notifications).queryByText('草稿已导入')).toBeNull()
    expect(api.applySource).not.toHaveBeenCalled()
  })

  it('keeps deletion successful when the source list cannot be refreshed', async () => {
    const source = { ...sourceForDNS(), desired: false, applied: false }
    vi.mocked(api.sources).mockResolvedValue({ revision: 'sources-r1', sources: [source] })
    vi.mocked(api.deleteSource).mockResolvedValue({ deleted: source.id })
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: '代理与规则源' }))
    await userEvent.click(await screen.findByRole('button', { name: '删除来源 Home' }))
    vi.mocked(api.sources).mockRejectedValue(new Error('source list unavailable'))
    await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: '确认删除来源' }))
    expect(await screen.findByText('来源列表未能更新')).toBeTruthy()
    expect(screen.getByText('source list unavailable')).toBeTruthy()
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(screen.queryByRole('heading', { name: 'Home' })).toBeNull()
    const notifications = screen.getByRole('complementary', { name: '操作结果通知' })
    expect(within(notifications).getByText('来源已删除')).toBeTruthy()
    expect(within(notifications).queryByRole('alert')).toBeNull()
    expect(api.deleteSource).toHaveBeenCalledTimes(1)
  })

  it('keeps a failed deletion available for retry and prevents repeated submission', async () => {
    vi.mocked(api.sources).mockResolvedValue({ revision: 'sources-r1', sources: [{ ...sourceForDNS(), desired: false, applied: false, valid: false }] })
    let rejectDelete!: (error: Error) => void
    vi.mocked(api.deleteSource).mockImplementationOnce(() => new Promise((_, reject) => { rejectDelete = reject }))
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: '代理与规则源' }))
    await userEvent.click(await screen.findByRole('button', { name: '删除来源 Home' }))
    const dialog = screen.getByRole('dialog', { name: '删除来源“Home”？' })
    await userEvent.click(within(dialog).getByRole('button', { name: '确认删除来源' }))
    const deleting = within(dialog).getByRole('button', { name: '正在删除…' }) as HTMLButtonElement
    expect(deleting.disabled).toBe(true)
    fireEvent(dialog, new Event('cancel', { cancelable: true }))
    expect(screen.getByRole('dialog')).toBe(dialog)
    await userEvent.click(deleting)
    expect(api.deleteSource).toHaveBeenCalledTimes(1)
    await act(async () => rejectDelete(new Error('source cleanup failed')))
    expect(within(dialog).getByRole('alert').textContent).toContain('source cleanup failed')
    expect((within(dialog).getByRole('button', { name: '确认删除来源' }) as HTMLButtonElement).disabled).toBe(false)
    expect(screen.getByRole('heading', { name: 'Home' })).toBeTruthy()
    vi.mocked(api.deleteSource).mockImplementationOnce(async () => {
      vi.mocked(api.sources).mockResolvedValue({ revision: 'sources-r1', sources: [] })
      return { deleted: 'home' }
    })
    await userEvent.click(within(dialog).getByRole('button', { name: '确认删除来源' }))
    expect(await screen.findByText('尚未导入任何来源')).toBeTruthy()
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(screen.queryByText('source cleanup failed')).toBeNull()
    expect(screen.getByText('来源已删除')).toBeTruthy()
    expect(api.deleteSource).toHaveBeenCalledTimes(2)
  })

  it.each(['desired', 'applied', 'historical desired', 'historical applied'])('protects the %s source version from deletion', async state => {
    const source = { ...sourceForDNS(), desired: state === 'desired', applied: state === 'applied' }
    if (state.startsWith('historical')) source.versions = [{ digest: 'old', size: 50, valid: true, imported_at: source.imported_at, desired: state === 'historical desired', applied: state === 'historical applied' }]
    vi.mocked(api.sources).mockResolvedValue({ revision: 'sources-r1', sources: [source] })
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: '代理与规则源' }))
    const button = await screen.findByRole('button', { name: '删除来源 Home' }) as HTMLButtonElement
    expect(button.disabled).toBe(true)
    expect(screen.getByText('此来源或历史版本正在使用，请先应用其他来源再删除。')).toBeTruthy()
  })

  it('imports an HTTPS source as a draft', async () => {
    vi.mocked(api.importURL).mockImplementationOnce(() => new Promise<Source>(() => {}))
    render(<App />)
    await screen.findByRole('heading', { name: '全屋网关，一眼可见' })
    await userEvent.click(screen.getByRole('button', { name: '代理与规则源' }))
    await userEvent.type(screen.getByLabelText('来源名称'), 'Home')
    await userEvent.type(screen.getByLabelText('HTTPS 订阅 URL'), 'https://example.com/profile')
    await userEvent.click(screen.getByRole('button', { name: '导入为草稿' }))
    expect(api.importURL).toHaveBeenCalledWith('Home', 'https://example.com/profile')
    expect(await screen.findByRole('button', { name: '正在导入并校验…' })).toBeTruthy()
  })

  it('imports one YAML file by dropping it onto the existing local source area', async () => {
    vi.mocked(api.importFile).mockImplementationOnce(() => new Promise<Source>(() => {}))
    render(<App />)
    await screen.findByRole('heading', { name: '全屋网关，一眼可见' })
    await userEvent.click(screen.getByRole('button', { name: '代理与规则源' }))

    const input = screen.getByLabelText('本地 mihomo YAML')
    const dropzone = input.closest('label')
    if (!dropzone) throw new Error('missing local YAML dropzone')
    const sourceLibrary = document.querySelector('.source-library')
    const overlayPanel = document.querySelector('.profile-overlay-panel')
    expect(sourceLibrary && overlayPanel && Boolean(sourceLibrary.compareDocumentPosition(overlayPanel) & Node.DOCUMENT_POSITION_FOLLOWING)).toBe(true)
    const file = new File(['proxies: []\nrules:\n  - MATCH,DIRECT\n'], 'home.yaml', { type: 'text/yaml' })

    // Wails' document-level listeners reject file drops when native file drop
    // is disabled. Reproduce that bubbling before dispatching the drop itself.
    const rejectNativeDrop = (event: DragEvent) => { if (event.dataTransfer) event.dataTransfer.dropEffect = 'none' }
    const dragListeners = new AbortController()
    document.documentElement.addEventListener('dragenter', rejectNativeDrop, { signal: dragListeners.signal })
    document.documentElement.addEventListener('dragover', rejectNativeDrop, { signal: dragListeners.signal })
    const dataTransfer = { types: ['Files'], dropEffect: 'none', files: [] }
    try {
      fireEvent.dragEnter(dropzone, { dataTransfer })
      expect(dataTransfer.dropEffect).toBe('copy')
      dataTransfer.dropEffect = 'none'
      fireEvent.dragOver(dropzone, { dataTransfer })
      expect(dataTransfer.dropEffect).toBe('copy')
    } finally {
      dragListeners.abort()
    }
    expect(dropzone.classList.contains('drag-active')).toBe(true)
    expect(screen.getByText('松开即可导入')).toBeTruthy()
    fireEvent.drop(dropzone, { dataTransfer: { files: [file] } })

    expect(dropzone.classList.contains('drag-active')).toBe(false)
    expect(api.importFile).toHaveBeenCalledWith(file)
    expect(await screen.findByText('正在读取并校验…')).toBeTruthy()
  })

  it('rejects a non-YAML file dropped onto the local source area', async () => {
    render(<App />)
    await screen.findByRole('heading', { name: '全屋网关，一眼可见' })
    await userEvent.click(screen.getByRole('button', { name: '代理与规则源' }))

    const dropzone = screen.getByLabelText('本地 mihomo YAML').closest('label')
    if (!dropzone) throw new Error('missing local YAML dropzone')
    fireEvent.drop(dropzone, { dataTransfer: { files: [new File(['hello'], 'notes.txt', { type: 'text/plain' })] } })

    expect(await screen.findByText('只能导入 .yaml 或 .yml 文件。')).toBeTruthy()
    expect(api.importFile).not.toHaveBeenCalled()
  })

  it('renders an invalid Base64 source draft when API collections are null', async () => {
    const source = {
      id: 'base64', name: 'Base64 nodes', kind: 'mihomo_profile', origin: 'https://example.com/subscription', digest: 'invalid', size: 24,
      valid: false, validation: 'top-level YAML must be a mapping', desired: false, applied: false, versions: null, imported_at: '2026-07-26T00:00:00Z',
      diff: { previous_digest: 'previous', proxies_added: null, proxies_removed: null, groups_added: null, groups_removed: null, proxy_providers_added: null, proxy_providers_removed: null, rule_providers_added: null, rule_providers_removed: null, rule_count_delta: 0 },
      inventory: { proxies: null, proxy_providers: null, proxy_groups: null, rule_providers: null, rule_count: 0, terminal_match: false, warnings: null },
    } as unknown as Source
    vi.mocked(api.sources).mockResolvedValue({ revision: 'config-revision', sources: [source] })

    render(<App />)
    await screen.findByRole('heading', { name: '全屋网关，一眼可见' })
    await userEvent.click(screen.getByRole('button', { name: '代理与规则源' }))

    const heading = await screen.findByRole('heading', { name: 'Base64 nodes' })
    const card = heading.closest('article')
    expect(card).toBeTruthy()
    expect(within(card!).getByText('结构校验失败')).toBeTruthy()
    expect(within(card!).getByText('top-level YAML must be a mapping')).toBeTruthy()
    expect(within(card!).getByText('proxy +0/-0')).toBeTruthy()
    expect((within(card!).getByRole('button', { name: '设为下次启动版本' }) as HTMLButtonElement).disabled).toBe(true)
  })

  it('shows explicit feedback after refreshing a source draft', async () => {
    const source: Source = {
      id: 'remote', name: 'Home', kind: 'mihomo_profile', origin: 'https://example.com/profile', digest: 'next', size: 100,
      valid: true, validation: 'valid', desired: false, applied: false, versions: [], imported_at: '2026-07-15T00:00:00Z',
      diff: { proxies_added: [], proxies_removed: [], groups_added: [], groups_removed: [], proxy_providers_added: [], proxy_providers_removed: [], rule_providers_added: [], rule_providers_removed: [], rule_count_delta: 0 },
      inventory: { proxies: ['edge'], proxy_providers: [], proxy_groups: ['Main'], rule_providers: [], rule_count: 1, terminal_match: true, warnings: [] },
    }
    vi.mocked(api.sources).mockResolvedValue({ revision: 'config-revision', sources: [source] })
    vi.mocked(api.refreshSource).mockResolvedValue(source)
    render(<App />)
    await screen.findByRole('heading', { name: '全屋网关，一眼可见' })
    await userEvent.click(screen.getByRole('button', { name: '代理与规则源' }))
    await userEvent.click(await screen.findByRole('button', { name: '刷新草稿' }))
    const notifications = await screen.findByRole('complementary', { name: '操作结果通知' })
    expect(within(notifications).getByText('Home 已刷新；新内容已保存为草稿。')).toBeTruthy()
    expect(document.querySelector('.source-feedback')).toBeNull()
    expect(api.applySource).not.toHaveBeenCalled()
  })

  it('shows managed snapshot actions and reveals an exported editable copy in Finder', async () => {
    const source: Source = {
      id: 'home', name: 'Home', kind: 'mihomo_profile', origin: 'https://example.com/profile', digest: '1234567890abcdef', size: 100,
      snapshot_display_path: '~/Library/Application Support/OpenSurge/sources/home/12345678….yaml',
      valid: true, validation: 'valid', desired: false, applied: false, versions: [], imported_at: '2026-07-15T00:00:00Z',
      diff: { proxies_added: [], proxies_removed: [], groups_added: [], groups_removed: [], proxy_providers_added: [], proxy_providers_removed: [], rule_providers_added: [], rule_providers_removed: [], rule_count_delta: 0 },
      inventory: { proxies: ['edge'], proxy_providers: [], proxy_groups: ['Main'], rule_providers: [], rule_count: 1, terminal_match: true, warnings: [] },
    }
    const managed = { schema_version: 1, source_id: 'home', kind: 'managed_snapshot' as const, path: '/Users/tester/Library/Application Support/OpenSurge/sources/home/1234567890abcdef.yaml', display_path: source.snapshot_display_path! }
    const exported = { schema_version: 1, source_id: 'home', kind: 'editable_export' as const, path: '/Users/tester/Library/Application Support/OpenSurge/exports/Home-12345678.yaml', display_path: '~/Library/Application Support/OpenSurge/exports/Home-12345678.yaml' }
    const writeText = vi.fn(async () => undefined)
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } })
    vi.mocked(api.sources).mockResolvedValue({ revision: 'config-revision', sources: [source] })
    vi.mocked(api.sourceSnapshotLocation).mockResolvedValue(managed)
    vi.mocked(api.revealSourceSnapshot).mockResolvedValue(managed)
    vi.mocked(api.exportSourceSnapshot).mockResolvedValue(exported)

    render(<App />)
    await screen.findByRole('heading', { name: '全屋网关，一眼可见' })
    await userEvent.click(screen.getByRole('button', { name: '代理与规则源' }))

    expect(await screen.findByText(source.snapshot_display_path!)).toBeTruthy()
    expect(screen.getByText('OpenSurge 管理 · 请勿直接编辑')).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: '复制 Home 本地快照路径' }))
    await waitFor(() => expect(writeText).toHaveBeenCalledWith(managed.path))
    expect(await screen.findByText('Home 的本地快照路径已复制。')).toBeTruthy()

    await userEvent.click(screen.getByRole('button', { name: '在 Finder 中显示 Home 本地快照' }))
    await waitFor(() => expect(api.revealSourceSnapshot).toHaveBeenCalledWith('home'))
    expect(await screen.findByText('Home 的本地快照已在 Finder 中选中。')).toBeTruthy()

    await userEvent.click(screen.getByRole('button', { name: '导出 Home 可编辑副本' }))
    await waitFor(() => expect(api.exportSourceSnapshot).toHaveBeenCalledWith('home'))
    expect(await screen.findByText(`Home 已导出为可编辑副本，并在 Finder 中选中：${exported.display_path}`)).toBeTruthy()
  })

  it('confirms and applies a source through a running gateway reload', async () => {
    vi.mocked(api.overview).mockResolvedValue({ ...overview, drift: true, status: { ...overview.status, gateway: 'running', dhcp: 'running', mihomo: 'running', pf_anchor: 'loaded', forwarding: 'enabled' } })
    const source: Source = {
      id: 'home', name: 'Home', kind: 'mihomo_profile', origin: 'file:home.yaml', digest: 'next', size: 100,
      valid: true, validation: 'valid', desired: false, applied: false, versions: [], imported_at: '2026-07-15T00:00:00Z',
      diff: { proxies_added: [], proxies_removed: [], groups_added: [], groups_removed: [], proxy_providers_added: [], proxy_providers_removed: [], rule_providers_added: [], rule_providers_removed: [], rule_count_delta: 0 },
      inventory: { proxies: ['edge'], proxy_providers: [], proxy_groups: ['Main'], rule_providers: [], rule_count: 1, terminal_match: true, warnings: [] },
    }
    vi.mocked(api.sources).mockResolvedValue({ revision: 'config-revision', sources: [source] })
    let resolveApply!: (value: Source) => void
    vi.mocked(api.applySource).mockImplementationOnce(() => new Promise<Source>(resolve => { resolveApply = resolve }))
    render(<App />)
    await screen.findByRole('heading', { name: '全屋网关，一眼可见' })
    await userEvent.click(screen.getByRole('button', { name: '代理与规则源' }))
    await userEvent.click(await screen.findByRole('button', { name: '校验、应用并重载' }))
    const dialog = screen.getByRole('dialog', { name: '应用订阅并重载网关？' })
    expect(within(dialog).getByText(/只有重载成功后才会标记为运行版本/)).toBeTruthy()
    await userEvent.click(within(dialog).getByRole('button', { name: '确认应用并重载' }))
    await waitFor(() => expect(api.applySource).toHaveBeenCalledWith('home', 'config-revision'))
    expect(within(dialog).getByRole('button', { name: '正在验证并应用…' })).toBeTruthy()
    resolveApply({ ...source, desired: true, applied: true })
    expect(await screen.findByText('订阅已应用，网关已使用新的运行配置。')).toBeTruthy()
    expect(screen.getByText('应用并重载网关成功')).toBeTruthy()
  })

  it('keeps only DNS status in Network and opens the independent editor in Sources', async () => {
    vi.mocked(api.customDNS).mockResolvedValue(dnsForApp({ desired: false, hosts: 1 }))
    window.history.replaceState({}, '', '/network')
    render(<App />)
    const summary = await screen.findByRole('region', { name: '自定义 DNS 状态' })
    await within(summary).findByText('未应用修改')
    expect(screen.queryByLabelText('自定义 DNS YAML')).toBeNull()
    await userEvent.click(within(summary).getByRole('button', { name: '管理自定义 DNS' }))
    expect(window.location.pathname + window.location.hash).toBe('/sources#custom-dns')
    const editor = await screen.findByRole('textbox', { name: '自定义 DNS YAML' })
    expect(editor.closest('details')?.open).toBe(true)
    const overlayCard = screen.getByRole('heading', { name: '高级：全局附加配置' }).closest('details')
    expect(overlayCard?.contains(editor)).toBe(false)
    expect(document.activeElement).toBe(document.querySelector('#custom-dns summary'))
    expect(api.applySource).not.toHaveBeenCalled()
    expect(api.gateway).not.toHaveBeenCalled()
  })

  it('keeps the conflicting subscription as a preview target without applying another source', async () => {
    const target = { ...sourceForDNS(), id: 'other', name: 'Other', digest: 'other-digest', applied: false, desired: false, overlay_compatible: false, overlay_validation: 'local_system_dns cannot use system' }
    const active = { ...sourceForDNS(), system_dns_adaptations: [{ field: 'dns.fallback[0]', action: 'removed_fallback' as const, original: 'system' }] }
    vi.mocked(api.sources).mockResolvedValue({ revision: 'config-revision', sources: [active, target] })
    vi.mocked(api.customDNS).mockResolvedValue(dnsForApp({ desired: false }))
    vi.mocked(api.previewCustomDNS).mockResolvedValue({
      changes: [], managed_changes: [], warnings: [], blockers: [], dns_references: [],
      final_yaml: 'nameserver: [9.9.9.9]', base_yaml: '', overlay_yaml: '', custom_yaml: '', mac_ready: true, downstream_ready: true,
    })
    window.history.replaceState({}, '', '/sources')
    render(<App />)
    await screen.findByText('DNS 配置冲突')
    expect(screen.queryByText('附加配置冲突')).toBeNull()
    await userEvent.click(screen.getByText('查看 DNS 冲突详情'))
    expect(screen.getByText(target.overlay_validation)).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: '前往自定义 DNS 处理' }))
    expect(screen.getByText(/已移除仅含系统解析器的 fallback/)).toBeTruthy()
    expect(screen.getByText('正在预览「Other」的 DNS')).toBeTruthy()
    expect(screen.queryByText('校验并保存到下次启动')).toBeNull()
    await userEvent.click(screen.getByRole('button', { name: '完全替代订阅 DNS' }))
    expect(screen.getByRole('note').textContent).toContain('对所有订阅生效')
    expect(screen.getByText(/省略 dns.nameserver 时将使用 1.1.1.1 和 8.8.8.8/)).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: '预览' }))
    await screen.findByText('最终 DNS 配置 · Other')
    expect(api.previewCustomDNS).toHaveBeenCalledWith(expect.objectContaining({ mode: 'replace' }), { id: target.id, name: target.name, digest: target.digest })
    await userEvent.click(screen.getByRole('button', { name: '返回来源列表' }))
    expect(document.activeElement?.id).toBe('source-other')
    expect(screen.queryByText('最终 DNS 配置 · Other')).toBeNull()
    expect(api.applySource).not.toHaveBeenCalled()
    expect(api.saveCustomDNS).not.toHaveBeenCalled()
  })

  it.each([true, false])('shows replacement default upstreams before applying only if omitted=%s', async omitted => {
    vi.mocked(api.sources).mockResolvedValue({ revision: 'config-revision', sources: [{ ...sourceForDNS(), applied: false }] })
    vi.mocked(api.customDNS).mockResolvedValue(dnsForApp({
      desired: false, uses_default_upstreams: omitted,
      document: { schema_version: 1, enabled: true, mode: 'replace', yaml: omitted ? 'dns: {}' : 'dns: {nameserver: [9.9.9.9]}' },
    }))
    window.history.replaceState({}, '', '/sources#custom-dns')
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: '校验并保存到下次启动' }))
    const warning = within(screen.getByRole('dialog')).queryByText(/未指定 dns.nameserver，将使用 1.1.1.1 和 8.8.8.8/)
    expect(Boolean(warning)).toBe(omitted)
    expect(api.applySource).not.toHaveBeenCalled()
  })

  it.each([true, false])('reapplies an active source for pending DNS enabled=%s and refreshes both states', async enabled => {
    const source = sourceForDNS()
    let dns = dnsForApp({ desired: false, document: { schema_version: 1, enabled, yaml: 'hosts: {}\ndns: {}\n' } })
    vi.mocked(api.customDNS).mockImplementation(async () => dns)
    vi.mocked(api.sources).mockResolvedValue({ revision: 'config-revision', sources: [source] })
    vi.mocked(api.overview).mockResolvedValue({ ...overview, status: { ...overview.status, gateway: 'running' } })
    vi.mocked(api.applySource).mockImplementation(async () => { dns = { ...dns, desired: true, applied: true }; return source })
    window.history.replaceState({}, '', '/sources')
    render(<App />)
    const apply = await screen.findByRole('button', { name: '应用配置与 DNS 并重载' })
    expect((apply as HTMLButtonElement).disabled).toBe(false)
    expect(screen.getByText('自定义 DNS 待应用')).toBeTruthy()
    await userEvent.click(apply)
    expect(api.applySource).not.toHaveBeenCalled()
    const dialog = screen.getByRole('dialog', { name: '应用来源、附加配置与自定义 DNS 并重载网关？' })
    await userEvent.click(within(dialog).getByRole('button', { name: '确认应用并重载' }))
    await waitFor(() => expect(api.applySource).toHaveBeenCalledWith('home', 'config-revision'))
    await waitFor(() => expect(screen.queryByText('自定义 DNS 待应用')).toBeNull())
    expect((await screen.findByRole('button', { name: '已运行' }) as HTMLButtonElement).disabled).toBe(true)
    expect(document.querySelector('#custom-dns summary')?.textContent).toContain('已应用')
  })

  it('saves pending DNS to the next start without starting a stopped gateway', async () => {
    const source = { ...sourceForDNS(), applied: false }
    let dns = dnsForApp({ desired: false, document: { schema_version: 1, enabled: true, yaml: 'dns: {}' } })
    vi.mocked(api.customDNS).mockImplementation(async () => dns)
    vi.mocked(api.sources).mockResolvedValue({ revision: 'config-revision', sources: [source] })
    vi.mocked(api.applySource).mockImplementation(async () => { dns = { ...dns, desired: true }; return source })
    window.history.replaceState({}, '', '/sources#custom-dns')
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: '校验并保存到下次启动' }))
    await userEvent.click(screen.getByRole('button', { name: '确认设为下次启动版本' }))
    await waitFor(() => expect(screen.getByText('已保存，待启动')).toBeTruthy())
    expect(api.gateway).not.toHaveBeenCalled()
    expect(await screen.findByRole('button', { name: '前往网络设置启动' })).toBeTruthy()
  })

  it('marks a saved DNS edit pending and preserves it when applying fails', async () => {
    vi.mocked(api.sources).mockResolvedValue({ revision: 'config-revision', sources: [sourceForDNS()] })
    vi.mocked(api.overview).mockResolvedValue({ ...overview, status: { ...overview.status, gateway: 'running' } })
    vi.mocked(api.customDNS).mockResolvedValue(dnsForApp({ applied: true }))
    vi.mocked(api.saveCustomDNS).mockImplementation(async document => dnsForApp({ document, revision: 'dns-next', desired: false }))
    vi.mocked(api.applySource).mockRejectedValue(new Error('candidate validation failed'))
    window.history.replaceState({}, '', '/sources#custom-dns')
    render(<App />)
    const editor = await screen.findByRole('textbox', { name: '自定义 DNS YAML' })
    await userEvent.click(screen.getByLabelText('启用自定义 DNS'))
    fireEvent.change(editor, { target: { value: 'hosts: {nas.home.arpa: 192.0.2.10}' } })
    await userEvent.click(screen.getByRole('button', { name: '保存草稿' }))
    await screen.findByText('自定义 DNS 待应用')
    expect(api.applySource).not.toHaveBeenCalled()
    await userEvent.click(screen.getByRole('button', { name: '校验并应用自定义 DNS' }))
    await userEvent.click(screen.getByRole('button', { name: '确认应用并重载' }))
    await within(screen.getByRole('complementary', { name: '操作结果通知' })).findByText('candidate validation failed')
    expect((editor as HTMLTextAreaElement).value).toBe('hosts: {nas.home.arpa: 192.0.2.10}')
    expect(screen.getByText('自定义 DNS 待应用')).toBeTruthy()
  })

  it.each([false, true])('uses network startup without selecting an unrelated source (refreshed=%s)', async refreshed => {
    const source = sourceForDNS()
    vi.mocked(api.sources).mockResolvedValue({ revision: 'config-revision', sources: refreshed ? [{ ...source, digest: 'new-draft', desired: false, applied: false, versions: [{ digest: source.digest, size: 100, valid: true, validation: 'valid', imported_at: source.imported_at, desired: true, applied: true }] }] : [] })
    vi.mocked(api.customDNS).mockResolvedValue(dnsForApp({ desired: false }))
    window.history.replaceState({}, '', '/sources#custom-dns')
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: '前往网络设置启动' }))
    expect(window.location.pathname + window.location.hash).toBe('/network#gateway-control')
    expect(api.applySource).not.toHaveBeenCalled()
    expect(api.gateway).not.toHaveBeenCalled()
  })

  it('protects unsaved DNS edits when navigating away and keeps application disabled', async () => {
    vi.mocked(api.sources).mockResolvedValue({ revision: 'config-revision', sources: [sourceForDNS()] })
    vi.mocked(api.customDNS).mockResolvedValue(dnsForApp({ desired: false }))
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false)
    window.history.replaceState({}, '', '/sources#custom-dns')
    render(<App />)
    const editor = await screen.findByRole('textbox', { name: '自定义 DNS YAML' })
    fireEvent.change(editor, { target: { value: 'hosts: {nas.home.arpa: 192.0.2.20}' } })
    expect((screen.getByRole('button', { name: '保存配置与 DNS 到下次启动' }) as HTMLButtonElement).disabled).toBe(true)
    await userEvent.click(screen.getByRole('button', { name: '网络设置' }))
    expect(confirm).toHaveBeenCalledWith('自定义 DNS 还有未保存的修改，确定离开并放弃这些修改吗？')
    expect(window.location.pathname).toBe('/sources')
    expect((editor as HTMLTextAreaElement).value).toContain('192.0.2.20')
    confirm.mockRestore()
  })

  it('keeps Sources available when DNS loading fails and can retry in place', async () => {
    vi.mocked(api.sources).mockResolvedValue({ revision: 'config-revision', sources: [{ ...sourceForDNS(), desired: false, applied: false }] })
    vi.mocked(api.customDNS).mockRejectedValue(new Error('DNS draft temporarily unavailable'))
    window.history.replaceState({}, '', '/sources#custom-dns')
    render(<App />)
    await screen.findByText('DNS draft temporarily unavailable')
    expect(screen.getByRole('heading', { name: 'Home' })).toBeTruthy()
    expect(await screen.findByRole('heading', { name: '高级：全局附加配置' })).toBeTruthy()
    expect((screen.getByRole('button', { name: '设为下次启动版本' }) as HTMLButtonElement).disabled).toBe(true)
    vi.mocked(api.customDNS).mockResolvedValue(dnsForApp())
    await userEvent.click(screen.getByRole('button', { name: '重新载入草稿' }))
    await screen.findByRole('textbox', { name: '自定义 DNS YAML' })
    expect(screen.queryByText('DNS draft temporarily unavailable')).toBeNull()
    expect((screen.getByRole('button', { name: '设为下次启动版本' }) as HTMLButtonElement).disabled).toBe(false)
  })

  it('allows a pending global overlay to be applied to a stopped desired source', async () => {
    const source: Source = {
      id: 'home', name: 'Home', kind: 'mihomo_profile', origin: 'file:home.yaml', digest: 'next', size: 100,
      valid: true, validation: 'valid', desired: true, applied: false, versions: [], imported_at: '2026-08-24T00:00:00Z',
      diff: { proxies_added: [], proxies_removed: [], groups_added: [], groups_removed: [], proxy_providers_added: [], proxy_providers_removed: [], rule_providers_added: [], rule_providers_removed: [], rule_count_delta: 0 },
      inventory: { proxies: ['edge'], proxy_providers: [], proxy_groups: ['Main'], rule_providers: [], rule_count: 1, terminal_match: true, warnings: [] },
      overlay_compatible: true,
      overlay_validation: 'compatible',
    }
    vi.mocked(api.sources).mockResolvedValue({ revision: 'config-revision', sources: [source] })
    vi.mocked(api.profileOverlay).mockResolvedValue(overlayForApp({
      desired: false,
      document: { ...overlayForApp().document, enabled: true },
    }))

    render(<App />)
    await screen.findByRole('heading', { name: '全屋网关，一眼可见' })
    await userEvent.click(screen.getByRole('button', { name: '代理与规则源' }))

    const applyButton = await screen.findByRole('button', { name: '保存附加配置到下次启动' })
    expect((applyButton as HTMLButtonElement).disabled).toBe(false)
    expect(screen.getByText('附加配置待应用')).toBeTruthy()
  })

  it('offers applied overlay proxies as device outlet candidates', async () => {
    vi.mocked(api.config).mockResolvedValue({
      ...configFor('same_wifi_dhcp'),
      device_policy: { enabled: true, protected_ipv4: [] },
    })
    vi.mocked(api.devicePolicy).mockResolvedValue({ schema_version: 1, revision: 'policy-r', policy: { devices: [], profiles: [], templates: [], rule_sets: [] } })
    vi.mocked(api.profileOverlay).mockResolvedValue(overlayForApp({ applied: true, document: { ...overlayForApp().document, enabled: true } }))
    vi.mocked(api.sources).mockResolvedValue({
      revision: 'config-revision',
      sources: [{
        id: 'home', name: 'Home', kind: 'mihomo_profile', origin: 'file:home.yaml', digest: 'source', size: 100,
        valid: true, validation: 'valid', desired: true, applied: true, versions: [], imported_at: '2026-08-24T00:00:00Z',
        diff: { proxies_added: [], proxies_removed: [], groups_added: [], groups_removed: [], proxy_providers_added: [], proxy_providers_removed: [], rule_providers_added: [], rule_providers_removed: [], rule_count_delta: 0 },
        inventory: { proxies: ['edge'], proxy_providers: [], proxy_groups: ['Main'], rule_providers: [], rule_count: 1, terminal_match: true, warnings: [] },
        effective_inventory: { proxies: ['edge', 'Personal'], proxy_providers: [], proxy_groups: ['Main'], rule_providers: [], rule_count: 1, terminal_match: true, warnings: [] },
      }],
    })

    render(<App />)
    await screen.findByRole('heading', { name: '全屋网关，一眼可见' })
    await userEvent.click(screen.getByRole('button', { name: '设备' }))
    await userEvent.click(await screen.findByRole('radio', { name: /独立设备出口/ }))

    await waitFor(() => expect(document.querySelector('datalist option[value="Personal"]')).toBeTruthy())
  })

  it('edits templates in the structured device policy editor', async () => {
    vi.mocked(api.config).mockResolvedValue({
      schema_version: 1, revision: 'config-revision',
      gateway: { mode: 'same_wifi_dhcp', interface: 'en0', lan_ip: '192.168.1.20', lan_prefix_len: 24, upstream_interface: 'en0' },
      dhcp: { enabled: true, range_start: '192.168.1.120', range_end: '192.168.1.199', lease_time: '12h', domain: 'lan', bypass_gateway: '192.168.1.1', bypass_dns: ['192.168.1.1'] },
      dns: { listen: '192.168.1.20', upstream: '1.1.1.1', ipv6: false }, mihomo: { store_fake_ip: true, sniffer_enabled: false }, transparent: { mode: 'tun', strict_route: false, tun_ipv6: 'off' }, local_system_proxy: { enabled: false },
      device_policy: { enabled: true, protected_ipv4: [] },
    })
    vi.mocked(api.devicePolicy).mockResolvedValue({ schema_version: 1, revision: 'policy-r', policy: { devices: [], profiles: [], templates: [], rule_sets: [] } })
    render(<App />)
    await screen.findByRole('heading', { name: '全屋网关，一眼可见' })
    await userEvent.click(screen.getByRole('button', { name: '设备' }))
    await userEvent.click(await screen.findByRole('tab', { name: /规则集/ }))
    await userEvent.click(screen.getByRole('button', { name: '＋ 新建规则集' }))
    await userEvent.type(screen.getByLabelText('规则集名称'), 'home-domains')
    await userEvent.type(screen.getByLabelText('规则集内容'), 'home.example')
    await userEvent.click(screen.getByRole('button', { name: '保存到草稿' }))
    await userEvent.click(screen.getByRole('tab', { name: /分流模版/ }))
    await userEvent.click(screen.getByRole('button', { name: '＋ 新建分流模版' }))
    await userEvent.type(screen.getByLabelText('分流模版名称'), 'home')
    await userEvent.click(screen.getByRole('checkbox', { name: /home-domains/ }))
    await userEvent.click(screen.getByRole('button', { name: '保存到草稿' }))
    expect(screen.getByText('home')).toBeTruthy()
  })

  it('prefills a device policy registration from a current DHCP lease', async () => {
    const lease = { ip: '192.168.1.123', mac: 'AA:BB:CC:DD:EE:12', hostname: 'Pixel-10', expires_at: '2026-07-13T12:00:00Z', online: true }
    vi.mocked(api.overview).mockResolvedValue({ ...overview, leases: [lease] })
    vi.mocked(api.config).mockResolvedValue({
      schema_version: 1, revision: 'config-revision',
      gateway: { mode: 'same_wifi_dhcp', interface: 'en0', lan_ip: '192.168.1.20', lan_prefix_len: 24, upstream_interface: 'en0' },
      dhcp: { enabled: true, range_start: '192.168.1.120', range_end: '192.168.1.199', lease_time: '12h', domain: 'lan', bypass_gateway: '192.168.1.1', bypass_dns: ['192.168.1.1'] },
      dns: { listen: '192.168.1.20', upstream: '1.1.1.1', ipv6: false }, mihomo: { store_fake_ip: true, sniffer_enabled: false }, transparent: { mode: 'tun', strict_route: false, tun_ipv6: 'off' }, local_system_proxy: { enabled: false },
      device_policy: { enabled: true, protected_ipv4: [] },
    })
    vi.mocked(api.devicePolicy).mockResolvedValue({ schema_version: 1, revision: 'policy-r', policy: { devices: [], profiles: [{ id: 'home', default_policies: ['DIRECT'], rules: [] }], templates: [], rule_sets: [] } })
    render(<App />)
    await screen.findByRole('heading', { name: '全屋网关，一眼可见' })
    await userEvent.click(screen.getByRole('button', { name: '设备' }))
    expect(await screen.findByText('当前已接管设备')).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: '配置设备 192.168.1.123' }))
    expect((screen.getByLabelText('设备名称') as HTMLInputElement).value).toBe('Pixel-10')
    expect((screen.getByLabelText('设备 MAC') as HTMLInputElement).value).toBe(lease.mac)
    expect((screen.getByLabelText('固定 IPv4') as HTMLInputElement).value).toBe(lease.ip)
    await userEvent.click(screen.getByRole('button', { name: '登记或更新设备' }))
    await userEvent.click(screen.getByRole('button', { name: '保存设备配置' }))
    expect(api.saveDevicePolicy).toHaveBeenCalledWith(expect.objectContaining({
      devices: [{ id: 'pixel-10', name: 'Pixel-10', mac: lease.mac.toLowerCase(), ipv4: lease.ip, profile: 'pixel-10-policy', egress_mode: 'inherit_global' }],
      profiles: expect.arrayContaining([expect.objectContaining({ id: 'pixel-10-policy', default_policies: ['DIRECT'] })]),
    }), 'policy-r')
  })

  it.each([false, true])('protects unsaved device edits before sidebar navigation (compact: %s)', async compact => {
    if (compact) vi.stubGlobal('matchMedia', (query: string) => ({ matches: query === '(max-width: 900px)', addEventListener: vi.fn(), removeEventListener: vi.fn() }))
    vi.mocked(api.config).mockResolvedValue({
      schema_version: 1, revision: 'config-revision',
      gateway: { mode: 'same_wifi_dhcp', interface: 'en0', lan_ip: '192.168.1.20', lan_prefix_len: 24, upstream_interface: 'en0' },
      dhcp: { enabled: true, range_start: '192.168.1.120', range_end: '192.168.1.199', lease_time: '12h', domain: 'lan', bypass_gateway: '192.168.1.1', bypass_dns: ['192.168.1.1'] },
      dns: { listen: '192.168.1.20', upstream: '1.1.1.1', ipv6: false }, mihomo: { store_fake_ip: true, sniffer_enabled: false }, transparent: { mode: 'tun', strict_route: false, tun_ipv6: 'off' }, local_system_proxy: { enabled: false },
      device_policy: { enabled: true, protected_ipv4: [] },
    })
    vi.mocked(api.devicePolicy).mockResolvedValue({ schema_version: 1, revision: 'policy-r', policy: { devices: [], profiles: [], templates: [], rule_sets: [] } })
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false)
    render(<App />)
    await screen.findByRole('heading', { name: '全屋网关，一眼可见' })
    if (compact) await userEvent.click(screen.getByRole('button', { name: '打开导航' }))
    await userEvent.click(screen.getByRole('button', { name: '设备' }))
    await userEvent.click(await screen.findByRole('tab', { name: /规则集/ }))
    await userEvent.click(screen.getByRole('button', { name: '＋ 新建规则集' }))
    await userEvent.type(screen.getByLabelText('规则集名称'), 'draft-rule-set')
    await userEvent.type(screen.getByLabelText('规则集内容'), 'draft.example')
    await userEvent.click(screen.getByRole('button', { name: '保存到草稿' }))
    if (compact) await userEvent.click(screen.getByRole('button', { name: '打开导航' }))
    await userEvent.click(screen.getByRole('button', { name: '策略' }))
    expect(window.location.pathname).toBe('/devices')
    expect(screen.getByText('draft-rule-set')).toBeTruthy()
    if (compact) expect(screen.getByRole('dialog', { name: '页面导航' })).toBeTruthy()
    confirm.mockReturnValue(true)
    await userEvent.click(screen.getByRole('button', { name: '策略' }))
    expect(window.location.pathname).toBe('/policies')
  })
})
