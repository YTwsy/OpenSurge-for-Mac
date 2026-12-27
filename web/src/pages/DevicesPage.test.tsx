// @vitest-environment jsdom
import { selectOption } from '../test/select'
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { DevicePolicyDocument, DevicesResponse, LocalRouting, LocalRoutingMode, Overview, PolicySet } from '../types'

vi.mock('../api', () => {
  class RequestError extends Error {
    constructor(public status: number, public code: string, message: string) { super(message) }
  }
  return {
    RequestError,
    waitForOperation: vi.fn(async () => ({ id: 'reload-1', kind: 'reload', state: 'succeeded' })),
    api: {
      devices: vi.fn(), config: vi.fn(), sources: vi.fn(), tailscale: vi.fn(), tailscaleDiscovery: vi.fn(), profileOverlay: vi.fn(), devicePolicy: vi.fn(), saveDevicePolicy: vi.fn(), rebindDeviceIdentity: vi.fn(),
      selectPolicy: vi.fn(), selectDevicePolicy: vi.fn(), gateway: vi.fn(),
      localRouting: vi.fn(), setLocalRouting: vi.fn(),
      refreshLocalConnections: vi.fn(), refreshDeviceConnections: vi.fn(),
      proxyHealth: vi.fn(), testProxyHealth: vi.fn(),
    },
  }
})

import { activateLanguage, prepareLanguage } from '../i18n'
import { api, RequestError, waitForOperation } from '../api'
import { DevicesPage } from './DevicesPage'

const basePolicy: PolicySet = {
  devices: [], profiles: [], templates: [], rule_sets: [],
}

const overview = {
  status: { gateway: 'running', interface: 'en0', lan_ip: '192.168.1.20' },
  policies: [
    { name: 'Main', type: 'Selector', selected: 'DIRECT', options: ['DIRECT', 'Proxy-A'] },
    { name: 'device/alice/default', type: 'Selector', selected: 'DIRECT', options: ['DIRECT', 'Proxy-A'] },
  ],
  leases: [],
} as unknown as Overview

function localRouting(mode: LocalRoutingMode = 'rule', selected = 'Proxy-A'): LocalRouting {
  return {
    schema_version: 1,
    mode,
    available_modes: ['rule', 'direct', 'global'],
    global_group: { name: 'open-surge/mac-global', type: 'Selector', selected, options: ['Proxy-A', 'Proxy-B'] },
    udp_behavior: mode === 'global' ? 'proxy' : mode === 'direct' ? 'direct' : 'rules',
    transports: ['tun', 'loopback_explicit_proxy'],
    new_connections_only: true,
    consistent: true,
  }
}

function documentFor(policy: PolicySet, revision = 'policy-r1'): DevicePolicyDocument {
  return { schema_version: 1, revision, policy }
}

function devicesResponse(overrides: Partial<DevicesResponse> = {}): DevicesResponse {
  return { drift: false, applied: false, devices: [], desired_devices: [], applied_devices: [], changed_devices: [], leases: [], observed_devices: [], ...overrides }
}

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>(complete => { resolve = complete })
  return { promise, resolve }
}

function renderPage(customOverview = overview) {
  const onChanged = vi.fn(async () => {})
  const onNavigate = vi.fn()
  const onDirtyChange = vi.fn()
  const onNotify = vi.fn()
  const onSuggestConnectionRefresh = vi.fn()
  render(<DevicesPage overview={customOverview} onChanged={onChanged} onNavigate={onNavigate} onDirtyChange={onDirtyChange} onNotify={onNotify} onSuggestConnectionRefresh={onSuggestConnectionRefresh} />)
  return { onChanged, onNavigate, onDirtyChange, onNotify, onSuggestConnectionRefresh }
}

describe('DevicesPage', () => {
  beforeEach(() => {
    vi.mocked(api.config).mockResolvedValue({
      gateway: { mode: 'same_wifi_dhcp' },
      dhcp: { bypass_gateway: '192.168.1.1', bypass_dns: ['192.168.1.1'] },
      device_policy: { enabled: true },
    } as never)
    vi.mocked(api.sources).mockResolvedValue({ revision: 'sources-r1', sources: [] })
    vi.mocked(api.tailscale).mockResolvedValue({ selectable_exit: false } as never)
    vi.mocked(api.profileOverlay).mockResolvedValue({ applied: false } as never)
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(basePolicy))
    vi.mocked(api.devices).mockResolvedValue(devicesResponse())
    vi.mocked(api.selectPolicy).mockResolvedValue({} as never)
    vi.mocked(api.selectDevicePolicy).mockResolvedValue({} as never)
    vi.mocked(api.localRouting).mockResolvedValue(localRouting())
    vi.mocked(api.setLocalRouting).mockImplementation(async (mode, policy) => localRouting(mode, policy ?? 'Proxy-A'))
    vi.mocked(api.refreshLocalConnections).mockResolvedValue({ schema_version: 1, scope: 'gateway_local', matched_connections: 2, closed_connections: 2 })
    vi.mocked(api.refreshDeviceConnections).mockImplementation(async device => ({ schema_version: 1, scope: 'device', device_id: device, matched_connections: 1, closed_connections: 1 }))
    vi.mocked(api.gateway).mockResolvedValue({ id: 'reload-1', kind: 'reload', state: 'running' })
    vi.mocked(api.proxyHealth).mockResolvedValue({ schema_version: 1, test_url: 'https://www.gstatic.com/generate_204', proxies: [
      { name: 'DIRECT', type: 'Direct', selected: '', provider: '', udp: true, status: 'not_applicable', probeable: false },
      { name: 'Proxy-A', type: 'Hysteria2', selected: '', provider: 'demo', udp: true, status: 'reachable', delay_ms: 88, tested_at: '2026-07-15T10:00:00Z', probeable: true },
    ] })
    vi.mocked(api.testProxyHealth).mockResolvedValue({ schema_version: 1, test_url: 'https://www.gstatic.com/generate_204', results: [] })
    vi.mocked(api.saveDevicePolicy).mockImplementation(async (policy, revision) => documentFor(policy, `${revision}-next`))
    vi.mocked(api.rebindDeviceIdentity).mockImplementation(async (update, revision) => {
      const previous = await api.devicePolicy()
      return documentFor({ ...previous.policy, devices: previous.policy.devices.map(device => device.id === update.device_id ? { ...device, mac: update.to_mac, ipv4: update.to_ipv4 } : device) }, `${revision}-next`)
    })
  })

  afterEach(() => { cleanup(); vi.clearAllMocks(); activateLanguage('zh-Hans') })

  it('shows loading feedback until device settings arrive and loads Mac settings independently', async () => {
    const policyLoad = deferred<DevicePolicyDocument>()
    const routingLoad = deferred<LocalRouting>()
    vi.mocked(api.devicePolicy).mockReturnValueOnce(policyLoad.promise)
    vi.mocked(api.localRouting).mockReturnValueOnce(routingLoad.promise)
    renderPage()

    expect(screen.getByText('正在加载设备与规则…').closest('[role="status"]')).toBeTruthy()
    expect(screen.getByText('正在读取本机设置…').closest('[role="status"]')).toBeTruthy()
    expect((screen.getByRole('button', { name: '按规则' }) as HTMLButtonElement).disabled).toBe(true)
    expect(screen.queryByText('请先在网络设置中保存一次配置，设备管理会自动完成初始化。')).toBeNull()
    expect(screen.queryByRole('button', { name: '前往网络设置' })).toBeNull()

    await act(async () => { policyLoad.resolve(documentFor(basePolicy)) })
    expect(await screen.findByRole('tablist', { name: '设备与规则' })).toBeTruthy()
    expect(screen.queryByText('正在加载设备与规则…')).toBeNull()
    expect(screen.getByText('正在读取本机设置…')).toBeTruthy()

    await act(async () => { routingLoad.resolve(localRouting()) })
    expect(screen.queryByText('正在读取本机设置…')).toBeNull()
    expect((screen.getByRole('button', { name: '按规则' }) as HTMLButtonElement).disabled).toBe(false)
  })

  it('shows initialization guidance only after configuration confirms device management is disabled', async () => {
    const configLoad = deferred<Awaited<ReturnType<typeof api.config>>>()
    vi.mocked(api.config).mockReturnValueOnce(configLoad.promise)
    renderPage()

    expect(screen.getByText('正在加载设备与规则…')).toBeTruthy()
    expect(screen.queryByText('请先在网络设置中保存一次配置，设备管理会自动完成初始化。')).toBeNull()

    await act(async () => { configLoad.resolve({ device_policy: { enabled: false }, dhcp: { bypass_gateway: '', bypass_dns: [] } } as never) })
    expect(await screen.findByText('请先在网络设置中保存一次配置，设备管理会自动完成初始化。')).toBeTruthy()
    expect(screen.queryByText('正在加载设备与规则…')).toBeNull()
    expect(api.devicePolicy).not.toHaveBeenCalled()
  })

  it('shows a retryable read failure without initialization guidance and recovers after retry', async () => {
    const retryLoad = deferred<DevicePolicyDocument>()
    vi.mocked(api.devicePolicy).mockRejectedValueOnce(new Error('连接暂时中断')).mockReturnValueOnce(retryLoad.promise)
    renderPage()

    const failure = await screen.findByRole('alert')
    expect(within(failure).getByText('设备与规则加载失败')).toBeTruthy()
    expect(within(failure).getByText('连接暂时中断')).toBeTruthy()
    expect(screen.queryByText('请先在网络设置中保存一次配置，设备管理会自动完成初始化。')).toBeNull()

    await userEvent.click(within(failure).getByRole('button', { name: '重试' }))
    expect(screen.getByText('正在加载设备与规则…')).toBeTruthy()
    expect(screen.queryByRole('alert')).toBeNull()

    await act(async () => { retryLoad.resolve(documentFor(basePolicy)) })
    expect(await screen.findByRole('tablist', { name: '设备与规则' })).toBeTruthy()
    expect(screen.queryByText('正在加载设备与规则…')).toBeNull()
  })

  it('starts reading device policy while auxiliary source information is still pending', async () => {
    const sourcesLoad = deferred<Awaited<ReturnType<typeof api.sources>>>()
    vi.mocked(api.sources).mockReturnValueOnce(sourcesLoad.promise)
    renderPage()

    await waitFor(() => expect(api.devicePolicy).toHaveBeenCalledTimes(1))
    expect(screen.getByText('正在加载设备与规则…')).toBeTruthy()
    expect(screen.queryByText('请先在网络设置中保存一次配置，设备管理会自动完成初始化。')).toBeNull()

    await act(async () => { sourcesLoad.resolve({ revision: 'sources-r1', sources: [] }) })
    expect(await screen.findByRole('tablist', { name: '设备与规则' })).toBeTruthy()
  })

  it('shows applied egress fallback and skipped ruleset and template routes without marking settings as unsaved', async () => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [{ id: 'alice', name: 'Alice', mac: 'aa:bb:cc:dd:ee:01', ipv4: '192.168.1.121', profile: 'alice-policy', egress_mode: 'dedicated' }],
      profiles: [{ id: 'alice-policy', default_policies: ['Gone'], rules: [] }],
    }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    vi.mocked(api.devices).mockResolvedValue(devicesResponse({
      applied: true, drift: false,
      applied_devices: [{ ...policy.devices[0], egress_mode: 'inherit_global', configured_egress_mode: 'dedicated', groups: {}, policy_adjustments: [
        { slot: 'default', effect: 'inherit_global', missing_targets: ['Gone'] },
        { slot: 'ruleset-route', effect: 'skip_rule', missing_targets: ['Missing-Ruleset-Exit'] },
        { slot: 'template-route', effect: 'skip_rule', missing_targets: ['Missing-Template-Exit'] },
        { slot: 'valid-route', effect: 'filter_candidates', missing_targets: ['Unused-Exit'] },
      ] }],
    }))
    renderPage()
    expect(await screen.findByText('设备默认出口 Gone 不存在，当前跟随网关规则。')).toBeTruthy()
    expect(screen.getByText('设备分流 ruleset-route 的出口 Missing-Ruleset-Exit 不存在，当前已跳过这条分流。')).toBeTruthy()
    expect(screen.getByText('设备分流 template-route 的出口 Missing-Template-Exit 不存在，当前已跳过这条分流。')).toBeTruthy()
    expect(screen.getByText('valid-route 已忽略失效候选 Unused-Exit，保留当前有效出口。')).toBeTruthy()
    expect(screen.getByText('原始设置已保留；出口恢复后，下次启动或重载会重新应用。')).toBeTruthy()
    const card = screen.getByRole('article', { name: '设备详情：Alice' })
    expect(within(card).getAllByText('已应用').length).toBeGreaterThan(0)
    expect(within(card).queryByText('待重载')).toBeNull()
    expect(within(card).queryByText(/草稿将改为/)).toBeNull()
    expect(api.saveDevicePolicy).not.toHaveBeenCalled()
  })

  it('refreshes only Mac-local connections from the Mac card', async () => {
    const { onChanged } = renderPage()

    await userEvent.click(await screen.findByText('连接与详情'))
    const button = await screen.findByRole('button', { name: '刷新 Mac 本机连接' })
    await userEvent.click(button)

    expect(api.refreshLocalConnections).toHaveBeenCalledTimes(1)
    expect(await screen.findByText('已关闭 2 个连接，等待客户端建立新连接。')).toBeTruthy()
    await waitFor(() => expect(onChanged).toHaveBeenCalled())
  })

  it('refreshes an applied device by its runtime device ID', async () => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [{ id: 'alice', name: 'Alice iPhone', mac: 'aa:bb:cc:dd:ee:01', ipv4: '192.168.1.121', profile: 'alice-policy', egress_mode: 'inherit_global' }],
      profiles: [{ id: 'alice-policy', default_policies: ['DIRECT'], rules: [] }],
    }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    vi.mocked(api.devices).mockResolvedValue(devicesResponse({
      applied: true,
      devices: [{ id: 'alice', mac: 'aa:bb:cc:dd:ee:01', ipv4: '192.168.1.121', profile: 'alice-policy', gateway_target: 'opensurge', egress_mode: 'inherit_global', groups: {} }],
      applied_devices: [{ id: 'alice', mac: 'aa:bb:cc:dd:ee:01', ipv4: '192.168.1.121', profile: 'alice-policy', gateway_target: 'opensurge', egress_mode: 'inherit_global', groups: {} }],
      leases: [{ hostname: 'Alice-iPhone', mac: 'aa:bb:cc:dd:ee:01', ip: '192.168.1.121', online: true, expires_at: '2099-01-01T00:00:00Z' }],
    }))
    const { onChanged } = renderPage()

    const button = await screen.findByRole('button', { name: '刷新 Alice iPhone 连接' })
    await userEvent.click(button)

    expect(api.refreshDeviceConnections).toHaveBeenCalledWith('alice')
    expect(await screen.findByText('已关闭 1 个连接，等待客户端建立新连接。')).toBeTruthy()
    await waitFor(() => expect(onChanged).toHaveBeenCalled())
  })

  it('edits only the selected device and preserves its draft across device switches', async () => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [
        { id: 'alice', mac: 'aa:bb:cc:dd:ee:01', ipv4: '192.168.1.121', profile: 'alice-policy', egress_mode: 'inherit_global' },
        { id: 'bob', mac: 'aa:bb:cc:dd:ee:02', ipv4: '192.168.1.122', profile: 'bob-policy', egress_mode: 'inherit_global' },
      ],
      profiles: [
        { id: 'alice-policy', default_policies: ['DIRECT'], rules: [] },
        { id: 'bob-policy', default_policies: ['DIRECT'], rules: [] },
      ],
    }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    renderPage()

    await screen.findByRole('article', { name: '设备详情：alice' })
    expect(screen.getByRole('heading', { name: '当前 Mac 的设备设置' })).toBeTruthy()
    expect(screen.getAllByRole('button', { name: /^选择设备 / })).toHaveLength(2)
    expect(screen.queryByRole('article', { name: '设备详情：bob' })).toBeNull()

    const saveBar = document.querySelector('.sticky-save') as HTMLElement
    expect(saveBar.classList.contains('is-saved')).toBe(true)
    await userEvent.click(screen.getByRole('button', { name: '选择设备 bob' }))
    const secondCard = screen.getByRole('article', { name: '设备详情：bob' })
    expect(screen.queryByRole('article', { name: '设备详情：alice' })).toBeNull()
    expect(within(secondCard).getByRole('heading', { name: '设备分流' })).toBeTruthy()
    const dedicatedRadio = within(secondCard).getByRole('radio', { name: /独立设备出口/ })
    await userEvent.click(dedicatedRadio)
    expect(document.activeElement).toBe(dedicatedRadio)
    expect(saveBar.classList.contains('has-changes')).toBe(true)
    await userEvent.click(screen.getByRole('button', { name: '选择设备 alice' }))
    expect((screen.getByRole('radio', { name: /跟随网关规则/ }) as HTMLInputElement).checked).toBe(true)
    await userEvent.click(screen.getByRole('button', { name: '选择设备 bob' }))
    expect((screen.getByRole('radio', { name: /独立设备出口/ }) as HTMLInputElement).checked).toBe(true)
    expect(api.saveDevicePolicy).not.toHaveBeenCalled()
    await userEvent.click(screen.getByRole('button', { name: '保存设备配置' }))
    expect(vi.mocked(api.saveDevicePolicy).mock.calls[0][0].devices.map(device => device.egress_mode)).toEqual(['inherit_global', 'dedicated'])
  })

  it('searches both desired and applied identities without changing the wrong device', async () => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [
        { id: 'alice', name: 'Alice', mac: 'aa:bb:cc:dd:ee:01', ipv4: '192.168.1.121', profile: 'alice-policy', egress_mode: 'inherit_global' },
        { id: 'bob', name: 'Bob', mac: 'aa:bb:cc:dd:ee:02', ipv4: '192.168.1.142', profile: 'bob-policy', egress_mode: 'inherit_global' },
      ],
      profiles: ['alice', 'bob'].map(id => ({ id: `${id}-policy`, default_policies: ['DIRECT'], rules: [] })),
    }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    vi.mocked(api.devices).mockResolvedValue(devicesResponse({ applied: true, applied_devices: [
      { ...policy.devices[0], groups: {} },
      { ...policy.devices[1], ipv4: '192.168.1.122', groups: {} },
    ] }))
    renderPage()
    const search = await screen.findByRole('searchbox', { name: '搜索设备、IP 或 MAC' })
    await userEvent.type(search, '192.168.1.122')
    expect(screen.getByRole('button', { name: '选择设备 Bob' }).getAttribute('aria-pressed')).toBe('true')
    expect(screen.queryByRole('button', { name: '选择设备 Alice' })).toBeNull()
    expect(screen.getByRole('article', { name: '设备详情：Bob' })).toBeTruthy()
    await userEvent.click(screen.getByRole('radio', { name: /独立设备出口/ }))
    await userEvent.clear(search)
    await userEvent.type(search, 'missing-device')
    expect(screen.getByText('没有符合条件的设备')).toBeTruthy()
    expect(screen.queryByRole('article', { name: '设备详情：Bob' })).toBeNull()
    await userEvent.clear(search)
    await userEvent.type(search, 'AA:BB:CC:DD:EE:02')
    expect(screen.getByRole('article', { name: '设备详情：Bob' })).toBeTruthy()
    expect((screen.getByRole('radio', { name: /独立设备出口/ }) as HTMLInputElement).checked).toBe(true)
    expect(api.saveDevicePolicy).not.toHaveBeenCalled()
    await userEvent.click(screen.getByRole('button', { name: '保存设备配置' }))
    expect(vi.mocked(api.saveDevicePolicy).mock.calls[0][0].devices.map(device => device.egress_mode)).toEqual(['inherit_global', 'dedicated'])
  })

  it('filters attention states while preserving dormant and applied-only devices', async () => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [
        { id: 'ready', mac: 'aa:bb:cc:dd:ee:01', ipv4: '192.168.1.121', profile: 'home', egress_mode: 'inherit_global' },
        { id: 'off-lan', mac: 'aa:bb:cc:dd:ee:02', ipv4: '10.0.0.122', profile: 'home', egress_mode: 'inherit_global' },
      ],
      profiles: [{ id: 'home', default_policies: ['DIRECT'], rules: [] }],
    }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    vi.mocked(api.devices).mockResolvedValue(devicesResponse({ applied: true, out_of_lan_devices: ['off-lan'], applied_devices: [
      { ...policy.devices[0], groups: {} },
      { id: 'removing', mac: 'aa:bb:cc:dd:ee:03', ipv4: '192.168.1.123', profile: 'home', egress_mode: 'inherit_global', groups: {} },
    ] }))
    renderPage({ ...overview, topology: 'same_lan' })
    await userEvent.click(await screen.findByRole('button', { name: '需关注 2' }))
    expect(screen.queryByRole('button', { name: '选择设备 ready' })).toBeNull()
    expect(screen.getByRole('article', { name: '设备详情：off-lan' })).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: '选择设备 removing' }))
    expect(screen.getByRole('article', { name: '设备详情：removing' })).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: '需关注 2' }))
    expect(screen.getByRole('button', { name: '选择设备 ready' })).toBeTruthy()
    expect(screen.getByRole('article', { name: '设备详情：removing' })).toBeTruthy()
    expect(api.saveDevicePolicy).not.toHaveBeenCalled()
  })

  it('supports keyboard tab navigation and applies a template to the selected device', async () => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: ['alice', 'bob'].map((id, index) => ({ id, mac: `aa:bb:cc:dd:ee:0${index + 1}`, ipv4: `192.168.1.${121 + index}`, profile: `${id}-policy`, egress_mode: 'inherit_global' })),
      profiles: ['alice', 'bob'].map(id => ({ id: `${id}-policy`, default_policies: ['DIRECT'], rules: [] })),
    }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    renderPage()
    await userEvent.click(await screen.findByRole('button', { name: '选择设备 bob' }))
    const search = screen.getByRole('searchbox', { name: '搜索设备、IP 或 MAC' })
    await userEvent.type(search, 'bob')
    const tab = screen.getByRole('tab', { name: /^设备/ })
    tab.focus()
    await userEvent.keyboard('{End}')
    expect(screen.getByRole('tab', { name: /分流模版/ })).toBe(document.activeElement)
    await userEvent.click(screen.getByRole('button', { name: '用于设备' }))
    expect(screen.getByRole('article', { name: '设备详情：bob' })).toBeTruthy()
    expect(screen.getAllByRole('button', { name: /^选择设备 / })).toHaveLength(2)
    expect((screen.getByLabelText('设备分流匹配对象') as HTMLButtonElement).value).toBe('claude-code')
    await userEvent.click(screen.getByRole('button', { name: '添加到草稿' }))
    await userEvent.click(screen.getByRole('button', { name: '保存设备配置' }))
    const saved = vi.mocked(api.saveDevicePolicy).mock.calls[0][0]
    expect(saved.profiles.find(profile => profile.id === 'alice-policy')?.rules).toHaveLength(0)
    expect(saved.profiles.find(profile => profile.id === 'bob-policy')?.rules).toHaveLength(1)
  })

  it('replaces the dirty save bar with a floating reload bar after saving', async () => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [{ id: 'alice', mac: 'aa:bb:cc:dd:ee:01', ipv4: '192.168.1.121', profile: 'alice-policy', egress_mode: 'inherit_global' }],
      profiles: [{ id: 'alice-policy', default_policies: ['DIRECT', 'Proxy-A'], rules: [] }],
    }
    let saved = false
    let savedDocument = documentFor(policy)
    vi.mocked(api.devicePolicy).mockImplementation(async () => savedDocument)
    vi.mocked(api.devices).mockImplementation(async () => devicesResponse(saved
      ? { drift: true, applied: true, desired_digest: 'desired123', applied_digest: 'applied123' }
      : { applied: true, desired_digest: 'applied123', applied_digest: 'applied123' }))
    vi.mocked(api.saveDevicePolicy).mockImplementation(async next => {
      saved = true
      savedDocument = documentFor(next, 'policy-r2')
      return savedDocument
    })
    renderPage()

    await userEvent.click(await screen.findByRole('radio', { name: /独立设备出口/ }))
    expect((document.querySelector('.sticky-save') as HTMLElement).classList.contains('has-changes')).toBe(true)
    await userEvent.click(screen.getByRole('button', { name: '保存设备配置' }))

    const reloadBar = (await screen.findByText('设备配置已保存，但尚未应用')).closest('.sticky-save') as HTMLElement
    expect(reloadBar.classList.contains('needs-reload')).toBe(true)
    expect(reloadBar.classList.contains('has-changes')).toBe(false)
    expect(screen.queryByText(/请使用上方按钮应用并重载/)).toBeNull()
    expect(within(reloadBar).getByRole('button', { name: '应用并重载网关' })).toBeTruthy()
  })

  it('tests both providers from the outlet picker and sends the unmodified name for selection', async () => {
    const name = ' HK / % '
    const routing = localRouting('global', name)
    routing.global_group = { ...routing.global_group!, options: [name, name], option_probe_ids: ['a', 'b'], selected_probe_id: 'a' }
    vi.mocked(api.localRouting).mockResolvedValue(routing)
    vi.mocked(api.proxyHealth).mockResolvedValue({ schema_version: 1, test_url: 'https://example.org/', proxies: [
      { name, probe_id: 'a', provider: 'Home', type: 'Http', udp: false, status: 'reachable', delay_ms: 22, probeable: true },
      { name, probe_id: 'b', provider: 'Work', type: 'Http', udp: false, status: 'timeout', probeable: true },
    ] })
    renderPage()
    const summary = await screen.findByRole('button', { name: /本机全局策略组 当前策略 HK/ })
    expect(await within(summary).findByText('22 ms')).toBeTruthy()
    await userEvent.click(summary)
    const panel = within(screen.getByRole('region', { name: '选择出口：本机全局出口' }))
    const other = panel.getByRole('button', { name: /Work/ })
    expect(other).toHaveProperty('disabled', true)
    expect(within(other).getByText('超时')).toBeTruthy()
    await userEvent.click(panel.getByRole('button', { name: '检测候选' }))
    expect(api.testProxyHealth).toHaveBeenCalledWith(['a', 'b'])
    await userEvent.click(panel.getByRole('button', { name: /Home/ }))
    expect(api.setLocalRouting).toHaveBeenCalledWith('global', name)
  })

  it('shows the local global outlet only for fixed routing and keeps the policy-page shortcut', async () => {
    const { onNavigate, onSuggestConnectionRefresh } = renderPage()
    await screen.findByRole('group', { name: '这台 Mac 的出口方式' })
    expect(screen.getByText('根据网站和网关规则自动分流')).toBeTruthy()
    expect(screen.queryByLabelText(/本机全局策略组/)).toBeNull()

    await userEvent.click(screen.getByRole('button', { name: '固定出口' }))
    await waitFor(() => expect(api.setLocalRouting).toHaveBeenCalledWith('global', undefined))
    expect(await screen.findByText('本机公网流量统一使用当前全局策略')).toBeTruthy()
    await userEvent.click(screen.getByLabelText('本机全局策略组 当前策略 Proxy-A'))
    await userEvent.click(within(screen.getByRole('region', { name: '选择出口：本机全局出口' })).getByRole('button', { name: /Proxy-B/ }))
    await waitFor(() => expect(api.setLocalRouting).toHaveBeenCalledWith('global', 'Proxy-B'))
    expect(await screen.findByLabelText('本机全局策略组 当前策略 Proxy-B')).toBeTruthy()

    await userEvent.click(screen.getByRole('button', { name: '本机直连' }))
    await waitFor(() => expect(api.setLocalRouting).toHaveBeenCalledWith('direct', undefined))
    expect(await screen.findByText('本机公网流量不使用代理')).toBeTruthy()
    expect(screen.queryByLabelText(/本机全局策略组/)).toBeNull()
    expect(onSuggestConnectionRefresh).toHaveBeenNthCalledWith(1, expect.objectContaining({ key: 'gateway_local', scope: 'gateway_local', selection: 'Proxy-A' }))
    expect(onSuggestConnectionRefresh).toHaveBeenNthCalledWith(2, expect.objectContaining({ key: 'gateway_local', scope: 'gateway_local', selection: 'Proxy-B' }))
    expect(onSuggestConnectionRefresh).toHaveBeenNthCalledWith(3, expect.objectContaining({ key: 'gateway_local', scope: 'gateway_local', selection: '本机直连' }))

    await userEvent.click(screen.getByText('连接与详情'))
    await userEvent.click(screen.getByRole('button', { name: '前往策略与节点健康 →' }))
    expect(onNavigate).toHaveBeenCalledWith('policies')
  })

  it('merges desired and applied devices into four states and separates identity readiness', async () => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [
        { id: 'ready', mac: 'aa:bb:cc:dd:ee:01', ipv4: '192.168.1.121', profile: 'ready-policy', egress_mode: 'dedicated' },
        { id: 'updated', mac: 'aa:bb:cc:dd:ee:02', ipv4: '192.168.1.122', profile: 'updated-policy', egress_mode: 'dedicated' },
        { id: 'pending', mac: 'aa:bb:cc:dd:ee:03', ipv4: '192.168.1.123', profile: 'pending-policy', egress_mode: 'dedicated' },
      ],
      profiles: ['ready', 'updated', 'pending'].map(id => ({ id: `${id}-policy`, default_policies: ['DIRECT'], rules: [] })),
    }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    vi.mocked(api.devices).mockResolvedValue(devicesResponse({
      applied: true,
      applied_devices: [
        { id: 'ready', mac: 'aa:bb:cc:dd:ee:01', ipv4: '192.168.1.121', profile: 'ready-policy', egress_mode: 'dedicated', groups: { default: 'device/ready/default' } },
        { id: 'updated', mac: 'aa:bb:cc:dd:ee:02', ipv4: '192.168.1.122', profile: 'updated-policy', egress_mode: 'dedicated', groups: { default: 'device/updated/default' } },
        { id: 'removing', mac: 'aa:bb:cc:dd:ee:04', ipv4: '192.168.1.124', profile: 'old-policy', egress_mode: 'dedicated', groups: { default: 'device/removing/default' } },
      ],
      changed_devices: ['updated'],
      leases: [{ ip: '192.168.1.121', mac: 'aa:bb:cc:dd:ee:01', hostname: 'Ready', expires_at: '2099-01-01T00:00:00Z', online: true }],
    }))
    renderPage()
    await screen.findByRole('button', { name: '选择设备 ready' })
    const navigation = screen.getByRole('navigation', { name: '下游设备' })
    expect(navigation.textContent).toContain('已应用')
    expect(navigation.textContent).toContain('待更新')
    expect(navigation.textContent).toContain('待应用')
    expect(navigation.textContent).toContain('待移除')
    expect(screen.getByText('DHCP 身份已验证')).toBeTruthy()
    expect(screen.getByLabelText('ready 独立出口 当前摘要')).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: '选择设备 updated' }))
    expect(screen.getByText(/身份待确认/)).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: '选择设备 removing' }))
    expect(screen.getByText(/身份待确认/)).toBeTruthy()
    expect(screen.queryByRole('heading', { name: '设备分流' })).toBeNull()
    expect(screen.queryByRole('button', { name: '删除设备' })).toBeNull()
    await userEvent.click(screen.getByRole('button', { name: '选择设备 pending' }))
    expect(screen.getByText('重载后应用')).toBeTruthy()
  })

  it('keeps the default outlet primary, exposes rule outlets explicitly, and reports switching progress', async () => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [{ id: 'alice', mac: 'aa:bb:cc:dd:ee:01', ipv4: '192.168.1.121', profile: 'alice-policy', egress_mode: 'dedicated' }],
      profiles: [{ id: 'alice-policy', default_policies: ['DIRECT', 'Proxy-A'], rules: [{ id: 'video', match: { domains: ['video.example'] }, policies: ['DIRECT', 'Proxy-A'] }] }],
    }
    const deviceOverview = {
      ...overview,
      policies: [
        ...overview.policies,
        { name: 'device/alice/rule/video', type: 'Selector', selected: 'DIRECT', options: ['DIRECT', 'Proxy-A'] },
      ],
    } as unknown as Overview
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    vi.mocked(api.devices).mockResolvedValue(devicesResponse({
      applied: true,
      desired_devices: [{ id: 'alice', mac: 'aa:bb:cc:dd:ee:01', ipv4: '192.168.1.121', profile: 'alice-policy', egress_mode: 'dedicated', groups: { default: 'device/alice/default', 'rule/video': 'device/alice/rule/video' } }],
      applied_devices: [{ id: 'alice', mac: 'aa:bb:cc:dd:ee:01', ipv4: '192.168.1.121', profile: 'alice-policy', egress_mode: 'dedicated', groups: { default: 'device/alice/default', 'rule/video': 'device/alice/rule/video' } }],
    }))
    let finishSwitch!: () => void
    vi.mocked(api.selectDevicePolicy).mockReturnValueOnce(new Promise(resolve => { finishSwitch = () => resolve({} as never) }))
    const { onSuggestConnectionRefresh } = renderPage(deviceOverview)
    const defaultOutlet = await screen.findByLabelText('alice 独立出口 当前摘要')
    const ruleToggle = screen.getByRole('button', { name: /规则出口（1）/ })
    expect(ruleToggle.getAttribute('aria-expanded')).toBe('false')
    expect(screen.queryByLabelText('alice rule/video 出口当前摘要')).toBeNull()
    await userEvent.click(ruleToggle)
    expect(ruleToggle.getAttribute('aria-expanded')).toBe('true')
    expect(screen.getByLabelText('alice rule/video 出口当前摘要')).toBeTruthy()
    await userEvent.click(defaultOutlet)
    const proxyOption = within(screen.getByRole('region', { name: /选择出口：独立出口/ })).getByRole('button', { name: /Proxy-A/ })
    await userEvent.click(proxyOption)
    expect(await screen.findByText('正在切换…')).toBeTruthy()
    expect((proxyOption as HTMLButtonElement).disabled).toBe(true)
    finishSwitch()
    await waitFor(() => expect(api.selectDevicePolicy).toHaveBeenCalledWith('alice', 'default', 'Proxy-A'))
    expect(onSuggestConnectionRefresh).toHaveBeenCalledWith({ key: 'device:alice', scope: 'device', deviceID: 'alice', subject: 'alice', selection: 'Proxy-A' })
  })

  it('uses applied rule names and opens default candidate editing without a modal or an API write', async () => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [{ id: 'alice', mac: 'aa:bb:cc:dd:ee:01', ipv4: '192.168.1.121', profile: 'alice-policy', egress_mode: 'dedicated' }],
      profiles: [{ id: 'alice-policy', default_policies: ['DIRECT'], rules: [{ id: 'rule-1', match: { rule_sets: ['draft-video'] }, policies: ['DIRECT'] }] }],
      rule_sets: [{ id: 'draft-video', behavior: 'domain', payload: ['video.example'] }],
    }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    vi.mocked(api.devices).mockResolvedValue(devicesResponse({ applied: true, applied_devices: [{ ...policy.devices[0],
      groups: { default: 'device/alice/default', 'rule-1': 'device/alice/rule-1' },
      rule_matches: { 'rule-1': { template: 'claude-code' } },
    }] }))
    renderPage()
    await userEvent.click(await screen.findByRole('button', { name: /规则出口（1）/ }))
    expect(screen.getByLabelText('alice 模版 Claude Code 出口当前摘要').textContent).toContain('模版 Claude Code · 预设')
    expect(screen.queryByLabelText('alice 规则集 draft-video 出口当前摘要')).toBeNull()
    const trigger = screen.getByLabelText('alice 独立出口 当前摘要')
    await userEvent.click(trigger)
    expect(trigger.getAttribute('aria-expanded')).toBe('true')
    expect(screen.queryByRole('dialog')).toBeNull()
    const picker = screen.getByRole('region', { name: /选择出口：独立出口/ })
    await userEvent.type(within(picker).getByRole('searchbox'), 'missing-outlet')
    expect(within(picker).getByText('没有匹配的出口')).toBeTruthy()
    await userEvent.click(within(picker).getByRole('button', { name: '新增出口候选' }))
    expect(trigger.getAttribute('aria-expanded')).toBe('false')
    const input = screen.getByLabelText('独立设备出口候选')
    expect(document.activeElement).toBe(input)
    expect(api.selectDevicePolicy).not.toHaveBeenCalled()
    expect(api.saveDevicePolicy).not.toHaveBeenCalled()
    await userEvent.type(input, 'Main{Enter}')
    await userEvent.click(screen.getByRole('button', { name: '保存设备配置' }))
    expect(vi.mocked(api.saveDevicePolicy).mock.calls[0][0].profiles[0].default_policies).toEqual(['DIRECT', 'Main'])
    expect(api.gateway).not.toHaveBeenCalled()
  })

  it('opens the matching rule candidate editor and preserves compound conditions and other rules', async () => {
    const match = { rule_sets: ['video', 'music'], protocols: ['tcp'], ports: ['443'] }
    const policy: PolicySet = {
      ...basePolicy,
      devices: [{ id: 'alice', mac: 'aa:bb:cc:dd:ee:01', ipv4: '192.168.1.121', profile: 'alice-policy', egress_mode: 'dedicated' }],
      profiles: [{ id: 'alice-policy', default_policies: ['DIRECT'], rules: [
        { id: 'rule-1', match: { domains: ['first.example'] }, action: 'DIRECT' },
        { id: 'rule-2', match, policies: ['DIRECT', 'Main'] },
      ] }],
      rule_sets: ['video', 'music'].map(id => ({ id, behavior: 'domain', payload: [`${id}.example`] })),
    }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    vi.mocked(api.devices).mockResolvedValue(devicesResponse({ applied: true, applied_devices: [{ ...policy.devices[0],
      groups: { 'rule-2': 'device/alice/rule-2' }, rule_matches: { 'rule-2': match },
    }] }))
    renderPage({ ...overview, policies: [...overview.policies, { name: 'device/alice/rule-2', type: 'Selector', selected: 'DIRECT', options: ['DIRECT', 'Main'] }] })
    await userEvent.click(await screen.findByRole('button', { name: /规则出口（1）/ }))
    await userEvent.click(screen.getByLabelText('alice 规则集 video · 规则集 music · TCP · 端口 443 出口当前摘要'))
    await userEvent.click(screen.getByRole('button', { name: '新增出口候选' }))
    const input = screen.getByLabelText('设备分流出口候选')
    expect(document.activeElement).toBe(input)
    await userEvent.type(input, 'REJECT{Enter}')
    await userEvent.click(screen.getByRole('button', { name: '添加到草稿' }))
    expect(api.saveDevicePolicy).not.toHaveBeenCalled()
    await userEvent.click(screen.getByRole('button', { name: '保存设备配置' }))
    const saved = vi.mocked(api.saveDevicePolicy).mock.calls[0][0]
    expect(saved.profiles[0].rules?.[0]).toEqual(policy.profiles[0].rules?.[0])
    expect(saved.profiles[0].rules?.[1]).toEqual({ id: 'rule-2', match, policies: ['DIRECT', 'Main', 'REJECT'], on_unsupported: undefined })
    expect(saved.profiles[0].default_policies).toEqual(['DIRECT'])
    expect(api.selectDevicePolicy).not.toHaveBeenCalled()
    expect(api.gateway).not.toHaveBeenCalled()
  })

  it('keeps inline selection errors visible and restores trigger focus on Escape', async () => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [{ id: 'alice', mac: 'aa:bb:cc:dd:ee:01', ipv4: '192.168.1.121', profile: 'alice-policy', egress_mode: 'dedicated' }],
      profiles: [{ id: 'alice-policy', default_policies: ['DIRECT', 'Proxy-A'], rules: [] }],
    }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    vi.mocked(api.devices).mockResolvedValue(devicesResponse({ applied: true, applied_devices: [{ ...policy.devices[0], groups: { default: 'device/alice/default' } }] }))
    vi.mocked(api.selectDevicePolicy).mockRejectedValueOnce(new Error('切换失败，请重试'))
    renderPage()
    const trigger = await screen.findByLabelText('alice 独立出口 当前摘要')
    await userEvent.click(trigger)
    const picker = screen.getByRole('region', { name: /选择出口：独立出口/ })
    await userEvent.click(within(picker).getByRole('button', { name: /Proxy-A/ }))
    expect((await within(picker).findByRole('alert')).textContent).toBe('切换失败，请重试')
    expect(trigger.textContent).toContain('DIRECT')
    await userEvent.click(within(picker).getByRole('searchbox'))
    await userEvent.keyboard('{Escape}')
    expect(screen.queryByRole('region', { name: /选择出口：独立出口/ })).toBeNull()
    expect(document.activeElement).toBe(trigger)
    await userEvent.click(trigger)
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('separates an applied inherited route from a draft dedicated route', async () => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [{ id: 'alice', mac: 'aa:bb:cc:dd:ee:01', ipv4: '192.168.1.121', profile: 'alice-policy', egress_mode: 'inherit_global' }],
      profiles: [{ id: 'alice-policy', default_policies: ['DIRECT', 'Proxy-A'], rules: [] }],
    }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    vi.mocked(api.devices).mockResolvedValue(devicesResponse({
      applied: true,
      applied_devices: [{ id: 'alice', mac: 'aa:bb:cc:dd:ee:01', ipv4: '192.168.1.121', profile: 'alice-policy', egress_mode: 'inherit_global', groups: {} }],
    }))
    renderPage()
    await userEvent.click(await screen.findByRole('tab', { name: /^设备/ }))
    expect(await screen.findByText('设备出口跟随网关规则')).toBeTruthy()
    expect(screen.queryByLabelText('alice 独立出口 当前摘要')).toBeNull()
    await userEvent.click(screen.getByRole('radio', { name: /独立设备出口/ }))
    expect(screen.getByText(/草稿将改为“独立设备出口”/)).toBeTruthy()
    expect(screen.getByLabelText('独立设备出口候选')).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: '保存设备配置' }))
    await waitFor(() => expect(api.saveDevicePolicy).toHaveBeenCalled())
    expect(vi.mocked(api.saveDevicePolicy).mock.calls[0][0].devices[0].egress_mode).toBe('dedicated')
  })

  it('offers a configured Tailscale Exit Node as a friendly device outlet candidate', async () => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [{ id: 'alice', mac: 'aa:bb:cc:dd:ee:01', ipv4: '192.168.1.121', profile: 'alice-policy', egress_mode: 'dedicated' }],
      profiles: [{ id: 'alice-policy', default_policies: ['DIRECT'], rules: [] }],
    }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    vi.mocked(api.tailscale).mockResolvedValue({ selectable_exit: true, settings: { display_name: 'Home Tailnet' } } as never)
    renderPage()

    await userEvent.click(await screen.findByRole('tab', { name: /^设备/ }))
    const input = screen.getByLabelText('独立设备出口候选')
    await userEvent.type(input, 'open-surge/tailscale-exit')
    await userEvent.click(screen.getByRole('button', { name: '添加' }))

    expect(screen.getByText('Home Tailnet · Exit Node')).toBeTruthy()
  })

  it('keeps legacy routing readable and requires an explicit migration choice', async () => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [{ id: 'alice', mac: 'aa:bb:cc:dd:ee:01', ipv4: '192.168.1.121', profile: 'alice-policy' }],
      profiles: [{ id: 'alice-policy', default_policies: ['DIRECT', 'Proxy-A'], rules: [] }],
    }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    vi.mocked(api.devices).mockResolvedValue(devicesResponse({
      applied: true,
      applied_devices: [{ id: 'alice', mac: 'aa:bb:cc:dd:ee:01', ipv4: '192.168.1.121', profile: 'alice-policy', egress_mode: '', groups: { default: 'device/alice/default' } }],
    }))
    renderPage()
    expect(await screen.findByText('需要选择新的路由方式')).toBeTruthy()
    expect(screen.getByLabelText('alice 兼容兜底出口 当前摘要')).toBeTruthy()
    expect((screen.getByRole('radio', { name: /跟随网关/ }) as HTMLInputElement).checked).toBe(false)
    expect((screen.getByRole('radio', { name: /独立设备出口/ }) as HTMLInputElement).checked).toBe(false)
    await userEvent.click(screen.getByRole('radio', { name: /跟随网关/ }))
    await userEvent.click(screen.getByRole('button', { name: '保存设备配置' }))
    await waitFor(() => expect(api.saveDevicePolicy).toHaveBeenCalled())
    expect(vi.mocked(api.saveDevicePolicy).mock.calls[0][0].devices[0].egress_mode).toBe('inherit_global')
  })

  it('defaults newly registered devices to following global rules and reveals candidates only for dedicated routing', async () => {
    renderPage()
    const follow = await screen.findByRole('radio', { name: /跟随网关/ })
    const registration = follow.closest('.registration') as HTMLElement
    expect(registration.classList.contains('device-tools-section')).toBe(true)
    expect(within(registration).getByRole('heading', { name: '设备身份与路由' })).toBeTruthy()
    expect(within(registration).getByText(/确认设备名称、固定身份和路由方式/)).toBeTruthy()
    expect((follow as HTMLInputElement).checked).toBe(true)
    expect(screen.queryByLabelText('独立出口候选')).toBeNull()
    await userEvent.click(screen.getByRole('radio', { name: /独立设备出口/ }))
    expect(screen.getByLabelText('独立出口候选')).toBeTruthy()
    await userEvent.type(screen.getByLabelText('设备名称'), 'Pixel Living Room')
    await userEvent.type(screen.getByLabelText('设备 MAC'), 'aa:bb:cc:dd:ee:ff')
    await userEvent.type(screen.getByLabelText('固定 IPv4'), '192.168.1.137')
    await userEvent.click(screen.getByRole('button', { name: '登记或更新设备' }))
    await userEvent.click(screen.getByRole('button', { name: '保存设备配置' }))
    await waitFor(() => expect(api.saveDevicePolicy).toHaveBeenCalled())
    expect(vi.mocked(api.saveDevicePolicy).mock.calls[0][0].devices[0]).toEqual(expect.objectContaining({ id: 'pixel-living-room', name: 'Pixel Living Room', egress_mode: 'dedicated' }))
  })

  it('removes a device with its private profile and keeps the other devices intact', async () => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [
        { id: 'alice', name: 'Alice', mac: 'aa:bb:cc:dd:ee:01', ipv4: '192.168.1.121', profile: 'alice-policy', egress_mode: 'inherit_global' },
        { id: 'bob', mac: 'aa:bb:cc:dd:ee:02', ipv4: '192.168.1.122', profile: 'bob-policy', egress_mode: 'inherit_global' },
      ],
      profiles: [
        { id: 'alice-policy', default_policies: ['DIRECT'], rules: [{ id: 'rule-1', match: { domains: ['alice.example'] }, action: 'DIRECT' }] },
        { id: 'bob-policy', default_policies: ['DIRECT'], rules: [] },
      ],
    }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    vi.spyOn(window, 'confirm').mockReturnValue(true)
    renderPage()

    const card = await screen.findByRole('article', { name: '设备详情：Alice' })
    await userEvent.click(within(card).getByRole('button', { name: '删除设备' }))
    expect(window.confirm).toHaveBeenCalledWith(expect.stringContaining('删除设备“Alice”吗？'))
    expect(screen.queryByText('Alice')).toBeNull()
    expect(screen.getByText(/Alice 已从本地草稿移除/)).toBeTruthy()
    expect(document.querySelectorAll('.device-card')).toHaveLength(1)

    await userEvent.click(screen.getByRole('button', { name: '保存设备配置' }))
    await waitFor(() => expect(api.saveDevicePolicy).toHaveBeenCalled())
    const saved = vi.mocked(api.saveDevicePolicy).mock.calls[0][0]
    expect(saved.devices.map(device => device.id)).toEqual(['bob'])
    expect(saved.profiles.map(profile => profile.id)).toEqual(['bob-policy'])
  })

  it.each([
    ['same_wifi_dhcp', 'opensurge'],
    ['same_wifi_dhcp', 'upstream_router'],
    ['same_lan', 'opensurge'],
    ['same_lan', 'upstream_router'],
  ] as const)('marks registrations from another LAN instead of hiding them (%s, %s)', async (topology, gatewayTarget) => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [
        { id: 'alice', name: 'Alice', mac: 'aa:bb:cc:dd:ee:01', ipv4: '192.168.1.121', profile: 'shared', egress_mode: 'inherit_global' },
        { id: 'bob', name: 'Bob', mac: 'aa:bb:cc:dd:ee:02', ipv4: '192.168.50.122', profile: 'shared', egress_mode: 'inherit_global', gateway_target: gatewayTarget },
      ],
      profiles: [{ id: 'shared', default_policies: ['DIRECT'], rules: [] }],
    }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    vi.mocked(api.devices).mockResolvedValue(devicesResponse({ out_of_lan_devices: ['bob'], lan_prefix: '192.168.1.0/24' }))
    renderPage({ ...overview, topology } as Overview)

    await userEvent.click(await screen.findByRole('button', { name: '选择设备 Bob' }))
    const card = screen.getByRole('article', { name: '设备详情：Bob' })
    expect((card.querySelector('.pill') as HTMLElement).textContent).toBe('不在当前网段')
    expect(within(card).getByText(/192\.168\.50\.122 不属于当前网关网段 192\.168\.1\.0\/24/)).toBeTruthy()
    expect(within(card).getByRole('button', { name: '编辑身份与路由' })).toBeTruthy()
    expect(within(card).getByRole('button', { name: '删除设备' })).toBeTruthy()

    await userEvent.click(screen.getByRole('button', { name: '选择设备 Alice' }))
    const healthy = screen.getByRole('article', { name: '设备详情：Alice' })
    expect(healthy.querySelector('.device-out-of-lan')).toBeNull()
  })

  it('reopens the registration form to re-register an existing device identity and routing', async () => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [{ id: 'pixel', name: 'Pixel', mac: 'aa:bb:cc:dd:ee:37', ipv4: '192.168.1.137', profile: 'pixel-policy', egress_mode: 'inherit_global' }],
      profiles: [{ id: 'pixel-policy', default_policies: ['DIRECT'], rules: [{ id: 'rule-1', match: { domains: ['video.example'] }, action: 'DIRECT' }] }],
    }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    renderPage()

    const card = await screen.findByRole('article', { name: '设备详情：Pixel' })
    expect(screen.queryByLabelText('设备名称')).toBeNull()
    await userEvent.click(within(card).getByRole('button', { name: '编辑身份与路由' }))

    expect(screen.getByRole('button', { name: /编辑设备身份与路由/ }).getAttribute('aria-expanded')).toBe('true')
    const panel = document.querySelector('.registration') as HTMLElement
    expect((within(panel).getByLabelText('设备名称') as HTMLInputElement).value).toBe('Pixel')
    expect((within(panel).getByLabelText('设备 MAC') as HTMLInputElement).value).toBe('aa:bb:cc:dd:ee:37')
    expect((within(panel).getByLabelText('固定 IPv4') as HTMLInputElement).value).toBe('192.168.1.137')
    expect((panel.querySelector('.registration-id-hint') as HTMLElement).textContent).toContain('pixel')
    expect((panel.querySelector('.registration-id-hint') as HTMLElement).textContent).toContain('保持不变')

    await userEvent.clear(within(panel).getByLabelText('固定 IPv4'))
    await userEvent.type(within(panel).getByLabelText('固定 IPv4'), '192.168.1.150')
    await userEvent.click(within(panel).getByRole('radio', { name: /独立设备出口/ }))
    await userEvent.click(within(panel).getByRole('button', { name: '更新设备身份与路由' }))
    await userEvent.click(screen.getByRole('button', { name: '保存设备配置' }))

    await waitFor(() => expect(api.saveDevicePolicy).toHaveBeenCalled())
    const saved = vi.mocked(api.saveDevicePolicy).mock.calls[0][0]
    expect(saved.devices).toEqual([{ id: 'pixel', name: 'Pixel', mac: 'aa:bb:cc:dd:ee:37', ipv4: '192.168.1.150', profile: 'pixel-policy', egress_mode: 'dedicated' }])
    expect(saved.profiles).toEqual(policy.profiles)
  })

  it('lists a same-LAN source currently passing through Mac and prefills its observed identity', async () => {
    vi.mocked(api.devices).mockResolvedValue(devicesResponse({
      observed_devices: [
        { ip: '192.168.1.137', mac: 'aa:bb:cc:dd:ee:37', active_connections: 3, neighbor_observed: true },
        { ip: '192.168.1.138', active_connections: 1, neighbor_observed: false },
      ],
    }))
    renderPage({ ...overview, topology: 'same_lan' } as unknown as Overview)

    expect(await screen.findByText('当前经过 Mac 的设备')).toBeTruthy()
    expect(screen.getByText('未登记设备 192.168.1.137')).toBeTruthy()
    expect(screen.getByText(/3 个活跃连接/)).toBeTruthy()
    expect(screen.getByText(/MAC 尚未从邻居表解析/)).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: '刷新当前设备' }))
    await waitFor(() => expect(api.devices).toHaveBeenCalledTimes(2))
    expect(api.devicePolicy).toHaveBeenCalledTimes(1)
    await userEvent.click(screen.getByRole('button', { name: '配置设备 192.168.1.137' }))
    expect((screen.getByLabelText('设备 MAC') as HTMLInputElement).value).toBe('aa:bb:cc:dd:ee:37')
    expect((screen.getByLabelText('固定 IPv4') as HTMLInputElement).value).toBe('192.168.1.137')
  })

  it('registers multiple same-LAN devices by fixed IPv4 without inventing a MAC', async () => {
    renderPage({ ...overview, topology: 'same_lan' } as unknown as Overview)

    await screen.findByText('当前经过 Mac 的设备')
    expect(screen.getByText('MAC 地址（可选身份信息）')).toBeTruthy()
    await userEvent.type(screen.getByLabelText('设备名称'), 'IP Only One')
    await userEvent.type(screen.getByLabelText('固定 IPv4'), '192.168.1.137')
    expect(screen.getByText(/只按固定 IPv4 匹配/)).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: '按固定 IPv4 登记' }))

    await userEvent.click(screen.getByRole('button', { name: /登记新设备/ }))
    await userEvent.type(screen.getByLabelText('设备名称'), 'IP Only Two')
    await userEvent.type(screen.getByLabelText('固定 IPv4'), '192.168.1.138')
    await userEvent.click(screen.getByRole('button', { name: '按固定 IPv4 登记' }))
    await userEvent.click(screen.getByRole('button', { name: '保存设备配置' }))

    await waitFor(() => expect(api.saveDevicePolicy).toHaveBeenCalled())
    expect(vi.mocked(api.saveDevicePolicy).mock.calls[0][0].devices).toEqual([
      expect.objectContaining({ id: 'ip-only-one', mac: '', ipv4: '192.168.1.137' }),
      expect.objectContaining({ id: 'ip-only-two', mac: '', ipv4: '192.168.1.138' }),
    ])
  })

  it('shows an IP-only device as active by fixed IPv4 in same-LAN mode', async () => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [{ id: 'speaker', name: 'Speaker', mac: '', ipv4: '192.168.1.137', profile: 'speaker-policy', egress_mode: 'inherit_global' }],
      profiles: [{ id: 'speaker-policy', default_policies: ['DIRECT'], rules: [] }],
    }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    vi.mocked(api.devices).mockResolvedValue(devicesResponse({
      applied: true,
      applied_devices: [{ id: 'speaker', mac: '', ipv4: '192.168.1.137', profile: 'speaker-policy', egress_mode: 'inherit_global', groups: {} }],
      observed_devices: [{ ip: '192.168.1.137', mac: 'aa:bb:cc:dd:ee:37', active_connections: 1, neighbor_observed: true }],
    }))
    renderPage({ ...overview, topology: 'same_lan' } as unknown as Overview)

    expect(await screen.findByText(/固定 IPv4 已生效/)).toBeTruthy()
    await userEvent.click(screen.getByText('身份与接入'))
    expect(screen.getByText('MAC')).toBeTruthy()
    expect(screen.getByText('未登记 · 当前按固定 IPv4 匹配')).toBeTruthy()
    expect(screen.queryByText(/身份冲突/)).toBeNull()
  })

  it('keeps an IP-only device visible but paused in DHCP mode', async () => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [{ id: 'speaker', name: 'Speaker', mac: '', ipv4: '192.168.1.137', profile: 'speaker-policy', egress_mode: 'dedicated' }],
      profiles: [{ id: 'speaker-policy', default_policies: ['DIRECT'], rules: [] }],
    }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    renderPage({ ...overview, topology: 'same_wifi_dhcp' } as unknown as Overview)

    await userEvent.click(await screen.findByText('身份与接入'))
    expect(screen.getByText('设备 ID')).toBeTruthy()
    expect(screen.getByText('speaker')).toBeTruthy()
    expect(screen.getByText('IPv4')).toBeTruthy()
    expect(within(document.querySelector('.device-metadata') as HTMLElement).getByText('192.168.1.137')).toBeTruthy()
    expect(screen.getByText('MAC')).toBeTruthy()
    expect(within(screen.getByRole('article', { name: '设备详情：Speaker' })).getByText('等待 MAC')).toBeTruthy()
    expect(screen.getByText('未登记 · 策略已暂停，补充后恢复')).toBeTruthy()
    expect(screen.queryByText('部分设备策略已暂停')).toBeNull()
    expect(screen.queryByText('DHCP 模式下策略已暂停')).toBeNull()
    expect(screen.queryByText('重载后应用')).toBeNull()

    await userEvent.click(screen.getByRole('button', { name: /登记新设备/ }))
    await userEvent.type(screen.getByLabelText('设备名称'), 'Speaker')
    await userEvent.type(screen.getByLabelText('设备 MAC'), 'aa:bb:cc:dd:ee:37')
    await userEvent.type(screen.getByLabelText('固定 IPv4'), '192.168.1.137')
    await userEvent.click(screen.getByRole('button', { name: '登记或更新设备' }))
    await userEvent.click(screen.getByRole('button', { name: '保存设备配置' }))
    await waitFor(() => expect(api.saveDevicePolicy).toHaveBeenCalled())
    expect(vi.mocked(api.saveDevicePolicy).mock.calls[0][0].devices).toEqual([
      expect.objectContaining({ id: 'speaker', mac: 'aa:bb:cc:dd:ee:37', ipv4: '192.168.1.137', profile: 'speaker-policy' }),
    ])
  })

  it('shows observation evidence instead of requiring a DHCP lease in same-LAN mode', async () => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [{ id: 'pixel', name: 'Pixel', mac: 'aa:bb:cc:dd:ee:37', ipv4: '192.168.1.137', profile: 'pixel-policy', egress_mode: 'inherit_global' }],
      profiles: [{ id: 'pixel-policy', default_policies: ['DIRECT'], rules: [] }],
    }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    vi.mocked(api.devices).mockResolvedValue(devicesResponse({
      applied: true,
      applied_devices: [{ id: 'pixel', mac: 'aa:bb:cc:dd:ee:37', ipv4: '192.168.1.137', profile: 'pixel-policy', egress_mode: 'inherit_global', groups: {} }],
      observed_devices: [{ ip: '192.168.1.137', mac: 'aa:bb:cc:dd:ee:37', active_connections: 1, neighbor_observed: true }],
    }))
    renderPage({ ...overview, topology: 'same_lan' } as unknown as Overview)

    expect(await screen.findByText('流量与邻居已观察：MAC / IPv4 匹配')).toBeTruthy()
    const card = screen.getByRole('article', { name: '设备详情：Pixel' })
    expect(within(card).getByText('设备 ID')).toBeTruthy()
    expect(within(card).getByText('pixel')).toBeTruthy()
    expect(within(card).getAllByText('192.168.1.137')).toHaveLength(2)
    expect(within(card).getByText('aa:bb:cc:dd:ee:37')).toBeTruthy()
    expect(screen.queryByText(/需要在线且未过期的精确/)).toBeNull()
  })

  it('rebinds a known same-LAN device to its observed IPv4 and blocks misleading outlet switches until reload', async () => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [{ id: 'pixel', name: 'Pixel', mac: 'aa:bb:cc:dd:ee:37', ipv4: '192.168.1.101', profile: 'pixel-policy', egress_mode: 'dedicated' }],
      profiles: [{ id: 'pixel-policy', default_policies: ['DIRECT', 'Proxy-A'], rules: [] }],
    }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    vi.mocked(api.devices).mockResolvedValue(devicesResponse({
      applied: true,
      applied_devices: [{ id: 'pixel', mac: 'aa:bb:cc:dd:ee:37', ipv4: '192.168.1.101', profile: 'pixel-policy', egress_mode: 'dedicated', groups: { default: 'device/pixel/default' } }],
      observed_devices: [{ ip: '192.168.1.137', mac: 'aa:bb:cc:dd:ee:37', active_connections: 2, neighbor_observed: true }],
    }))
    const sameLANOverview = {
      ...overview,
      topology: 'same_lan',
      policies: [...overview.policies, { name: 'device/pixel/default', type: 'Selector', selected: 'DIRECT', options: ['DIRECT', 'Proxy-A'] }],
    } as unknown as Overview
    renderPage(sameLANOverview)

    expect(await screen.findByText('发现设备的当前 IP 已变化')).toBeTruthy()
    expect(screen.getByRole('region', { name: '设备地址确认' }).textContent).toContain('当前地址 192.168.1.137')
    const outlet = screen.getByLabelText('pixel 独立出口 当前摘要') as HTMLButtonElement
    expect(outlet.disabled).toBe(true)
    expect(outlet.textContent).toContain('先更新 IP 绑定')
    const card = outlet.closest('.device-card') as HTMLElement
    expect((within(card).getByRole('group', { name: /设备路由方式/ }) as HTMLFieldSetElement).disabled).toBe(false)
    expect(api.selectDevicePolicy).not.toHaveBeenCalled()

    expect(screen.getByText(/确认后会保存并应用/)).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: '更新地址并应用' }))
    expect(screen.queryByRole('dialog')).toBeNull()
    await waitFor(() => expect(api.rebindDeviceIdentity).toHaveBeenCalledWith({
      device_id: 'pixel', from_ipv4: '192.168.1.101', from_mac: 'aa:bb:cc:dd:ee:37', to_ipv4: '192.168.1.137', to_mac: 'aa:bb:cc:dd:ee:37',
    }, 'policy-r1'))
    expect(api.saveDevicePolicy).not.toHaveBeenCalled()
    await screen.findByText('已更新“Pixel”，原有规则和出口设置已保留。')
    expect(api.gateway).toHaveBeenCalledWith('reload')
    expect(waitForOperation).toHaveBeenCalledWith('reload-1')
  })

  it('saves an observed IPv4 without trying to reload a stopped gateway', async () => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [{ id: 'pixel', name: 'Pixel', mac: 'aa:bb:cc:dd:ee:37', ipv4: '192.168.1.101', profile: 'pixel-policy', egress_mode: 'inherit_global' }],
      profiles: [{ id: 'pixel-policy', default_policies: ['DIRECT'], rules: [] }],
    }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    vi.mocked(api.devices).mockResolvedValue(devicesResponse({
      applied: true,
      applied_devices: [{ id: 'pixel', mac: 'aa:bb:cc:dd:ee:37', ipv4: '192.168.1.101', profile: 'pixel-policy', egress_mode: 'inherit_global', groups: {} }],
      observed_devices: [{ ip: '192.168.1.137', mac: 'aa:bb:cc:dd:ee:37', active_connections: 1, neighbor_observed: true }],
    }))
    renderPage({ ...overview, topology: 'same_lan', status: { ...overview.status, gateway: 'stopped' } } as unknown as Overview)

    const update = await screen.findByRole('button', { name: '更新地址并应用' })
    expect(screen.getByText(/确认后保存，下次启动时应用/)).toBeTruthy()
    await userEvent.click(update)
    await screen.findByText('已更新“Pixel”，原有规则和出口设置已保留，下次启动时应用。')
    expect(api.rebindDeviceIdentity).toHaveBeenCalled()
    expect(api.gateway).not.toHaveBeenCalled()
    expect(waitForOperation).not.toHaveBeenCalled()
  })

  it('does not guess a new IPv4 when the same MAC has multiple active observations', async () => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [{ id: 'pixel', name: 'Pixel', mac: 'aa:bb:cc:dd:ee:37', ipv4: '192.168.1.101', profile: 'pixel-policy', egress_mode: 'inherit_global' }],
      profiles: [{ id: 'pixel-policy', default_policies: ['DIRECT'], rules: [] }],
    }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    vi.mocked(api.devices).mockResolvedValue(devicesResponse({
      applied: true,
      applied_devices: [{ id: 'pixel', mac: 'aa:bb:cc:dd:ee:37', ipv4: '192.168.1.101', profile: 'pixel-policy', egress_mode: 'inherit_global', groups: {} }],
      observed_devices: [
        { ip: '192.168.1.137', mac: 'aa:bb:cc:dd:ee:37', active_connections: 1, neighbor_observed: true },
        { ip: '192.168.1.138', mac: 'aa:bb:cc:dd:ee:37', active_connections: 1, neighbor_observed: true },
      ],
    }))
    renderPage({ ...overview, topology: 'same_lan' } as unknown as Overview)

    expect(await screen.findByText('同一设备地址出现在多个 IP，暂时无法确定当前地址。请核对设备后重新检测。')).toBeTruthy()
    expect(screen.queryByRole('button', { name: '更新地址并应用' })).toBeNull()
    expect(document.querySelector('.outlet-activation-note')).toBeNull()
  })

  it('allows an offline same-LAN device outlet to be preset with an explicit activation boundary', async () => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [{ id: 'alice', mac: 'aa:bb:cc:dd:ee:01', ipv4: '192.168.1.121', profile: 'alice-policy', egress_mode: 'dedicated' }],
      profiles: [{ id: 'alice-policy', default_policies: ['DIRECT', 'Proxy-A'], rules: [] }],
    }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    vi.mocked(api.devices).mockResolvedValue(devicesResponse({
      applied: true,
      applied_devices: [{ id: 'alice', mac: 'aa:bb:cc:dd:ee:01', ipv4: '192.168.1.121', profile: 'alice-policy', egress_mode: 'dedicated', groups: { default: 'device/alice/default' } }],
    }))
    renderPage({ ...overview, topology: 'same_lan' } as unknown as Overview)

    expect(await screen.findByText('静态配置身份：等待该 IPv4 经过 Mac')).toBeTruthy()
    expect(screen.getByText('设备按登记 IP 接入后生效')).toBeTruthy()
    const outlet = screen.getByLabelText('alice 独立出口 当前摘要') as HTMLButtonElement
    expect(outlet.disabled).toBe(false)
    expect(outlet.textContent).toContain('独立出口 · 预设')
    await userEvent.click(outlet)
    await userEvent.click(within(screen.getByRole('region', { name: /选择出口：独立出口/ })).getByRole('button', { name: /Proxy-A/ }))
    await waitFor(() => expect(api.selectDevicePolicy).toHaveBeenCalledWith('alice', 'default', 'Proxy-A'))
  })

  it('installs the inactive Claude Code example only when it is assigned to a device', async () => {
    const policy: PolicySet = {
      devices: [{ id: 'alice', mac: 'aa:bb:cc:dd:ee:01', ipv4: '192.168.1.121', profile: 'alice-policy', egress_mode: 'dedicated' }],
      profiles: [{ id: 'alice-policy', default_policies: ['DIRECT'], rules: [] }],
      templates: [],
      rule_sets: [],
    }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    renderPage()
    await userEvent.click(await screen.findByRole('tab', { name: /规则集/ }))
    expect(screen.getByText('Claude Code 核心域名')).toBeTruthy()
    expect(screen.getByText('Claude Code 扩展服务')).toBeTruthy()
    expect(screen.getByText('Claude Code IP / ASN 兜底')).toBeTruthy()
    expect(screen.getByText('NTP 通用规则')).toBeTruthy()
    expect((document.querySelector('.sticky-save') as HTMLElement).classList.contains('is-saved')).toBe(true)
    await userEvent.click(await screen.findByRole('tab', { name: /分流模版/ }))
    expect(screen.getByText('内置示例 · 未启用')).toBeTruthy()
    expect(screen.getByRole('heading', { name: 'Claude Code' })).toBeTruthy()
    expect(screen.getByRole('link', { name: /Net\.Coffee/ }).getAttribute('href')).toBe('https://ip.net.coffee/claude/site.html')
    expect(policy.templates).toHaveLength(0)
    expect(policy.rule_sets).toHaveLength(0)

    await userEvent.click(screen.getByRole('button', { name: '用于设备' }))
    expect(screen.getByRole('tab', { name: /^设备/ }).getAttribute('aria-selected')).toBe('true')
    expect((screen.getByLabelText('设备分流匹配对象') as HTMLButtonElement).value).toBe('claude-code')
    await userEvent.click(screen.getByRole('button', { name: '添加到草稿' }))
    await userEvent.click(screen.getByRole('button', { name: '保存设备配置' }))
    await waitFor(() => expect(api.saveDevicePolicy).toHaveBeenCalled())
    const saved = vi.mocked(api.saveDevicePolicy).mock.calls[0][0]
    expect(saved.templates.find(template => template.id === 'claude-code')?.rule_sets).toHaveLength(4)
    expect(saved.rule_sets.map(ruleSet => ruleSet.id)).toEqual(expect.arrayContaining(['claude-code-domains', 'claude-code-extra', 'claude-code-network', 'ntp-common']))
    expect(saved.profiles.find(profile => profile.id === 'alice-policy')?.rules).toContainEqual(expect.objectContaining({ match: { template: 'claude-code' }, action: 'DIRECT' }))
  })

  it('creates a rule set and uses it in an ordered device route selector', async () => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [{ id: 'alice', mac: 'aa:bb:cc:dd:ee:01', ipv4: '192.168.1.121', profile: 'alice-policy', egress_mode: 'inherit_global' }],
      profiles: [{ id: 'alice-policy', default_policies: ['DIRECT'], rules: [] }],
    }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    renderPage()
    await userEvent.click(await screen.findByRole('tab', { name: /规则集/ }))
    await userEvent.click(screen.getByRole('button', { name: '＋ 新建规则集' }))
    await userEvent.type(screen.getByLabelText('规则集名称'), 'work-domains')
    await userEvent.type(screen.getByLabelText('规则集内容'), 'example.com\nexample.net')
    await userEvent.click(screen.getByRole('button', { name: '保存到草稿' }))
    await userEvent.click(screen.getByRole('tab', { name: /^设备/ }))
    await userEvent.click(screen.getByRole('button', { name: '＋ 添加设备分流' }))
    await userEvent.click(screen.getByRole('radio', { name: '单个规则集' }))
    await selectOption(screen.getByLabelText('设备分流匹配对象'), 'work-domains')
    await userEvent.click(screen.getByRole('radio', { name: '独立即时切换' }))
    await userEvent.type(screen.getByLabelText('设备分流出口候选'), 'Main{Enter}')
    await userEvent.click(screen.getByRole('button', { name: '添加到草稿' }))
    await userEvent.click(screen.getByRole('button', { name: '保存设备配置' }))
    await waitFor(() => expect(api.saveDevicePolicy).toHaveBeenCalled())
    const saved = vi.mocked(api.saveDevicePolicy).mock.calls[0][0]
    expect(saved.rule_sets.find(ruleSet => ruleSet.id === 'work-domains')?.payload).toEqual(['example.com', 'example.net'])
    const added = saved.profiles.find(profile => profile.id === 'alice-policy')?.rules?.find(rule => rule.match.rule_sets?.includes('work-domains'))
    expect(added?.policies).toEqual(['DIRECT', 'Main'])
    expect(added?.action).toBeUndefined()
  })

  it('keeps the rule library expanded and makes the Claude Code rules inspectable', async () => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [{ id: 'alice', mac: 'aa:bb:cc:dd:ee:01', ipv4: '192.168.1.121', profile: 'home', egress_mode: 'inherit_global' }],
      profiles: [{ id: 'home', default_policies: ['DIRECT'], rules: [] }],
    }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    renderPage()
    expect(await screen.findByRole('tablist', { name: '设备与规则' })).toBeTruthy()
    expect(screen.getByRole('tab', { name: /^设备/ }).getAttribute('aria-selected')).toBe('true')
    await userEvent.click(screen.getByRole('tab', { name: /规则集/ }))
    expect(screen.getByRole('tab', { name: /规则集/ }).getAttribute('aria-selected')).toBe('true')
    expect(screen.getByText('Claude Code 核心域名')).toBeTruthy()
    expect(screen.queryByText('高级 / 复用机制')).toBeNull()
    await userEvent.click(screen.getByRole('tab', { name: /分流模版/ }))
    await userEvent.click(screen.getByRole('button', { name: '查看规则' }))
    expect(screen.getByText(/DOMAIN-SUFFIX,anthropic\.com/)).toBeTruthy()
    expect(screen.getByText(/IP-ASN,399358,no-resolve/)).toBeTruthy()
    expect(screen.getByText(/DST-PORT,123/)).toBeTruthy()
  })

  it('lets the operator inspect catalog rule sets without writing desired state', async () => {
    renderPage()
    await userEvent.click(await screen.findByRole('tab', { name: /规则集/ }))
    const item = screen.getByText('Claude Code 核心域名').closest('.library-item') as HTMLElement
    expect(within(item).getByText(/内置示例 · 未启用/)).toBeTruthy()
    expect(within(item).queryByRole('button', { name: '移除' })).toBeNull()
    await userEvent.click(within(item).getByRole('button', { name: '查看规则' }))
    expect(within(item).getByText(/DOMAIN-SUFFIX,anthropic\.com/)).toBeTruthy()
    expect((document.querySelector('.sticky-save') as HTMLElement).classList.contains('is-saved')).toBe(true)
    expect(api.saveDevicePolicy).not.toHaveBeenCalled()
  })

  it('writes a catalog rule set only after the operator saves an edit to the draft', async () => {
    renderPage()
    await userEvent.click(await screen.findByRole('tab', { name: /规则集/ }))
    const item = screen.getByText('Claude Code 核心域名').closest('.library-item') as HTMLElement
    await userEvent.click(within(item).getByRole('button', { name: '编辑' }))
    expect((document.querySelector('.sticky-save') as HTMLElement).classList.contains('is-saved')).toBe(true)
    await userEvent.click(within(item).getByRole('button', { name: '保存到草稿' }))
    expect((document.querySelector('.sticky-save') as HTMLElement).classList.contains('has-changes')).toBe(true)
    await userEvent.click(screen.getByRole('button', { name: '保存设备配置' }))
    await waitFor(() => expect(api.saveDevicePolicy).toHaveBeenCalled())
    const saved = vi.mocked(api.saveDevicePolicy).mock.calls[0][0]
    expect(saved.rule_sets.map(ruleSet => ruleSet.id)).toEqual(['claude-code-domains'])
    expect(saved.templates).toEqual([])
  })

  it('installs a catalog rule set when a device route selects it', async () => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [{ id: 'alice', mac: 'aa:bb:cc:dd:ee:01', ipv4: '192.168.1.121', profile: 'alice-policy', egress_mode: 'inherit_global' }],
      profiles: [{ id: 'alice-policy', default_policies: ['DIRECT'], rules: [] }],
    }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    renderPage()
    await userEvent.click(await screen.findByRole('tab', { name: /^设备/ }))
    await userEvent.click(screen.getByRole('button', { name: '＋ 添加设备分流' }))
    await userEvent.click(screen.getByRole('radio', { name: '单个规则集' }))
    await selectOption(screen.getByLabelText('设备分流匹配对象'), 'claude-code-domains')
    await userEvent.click(screen.getByRole('button', { name: '添加到草稿' }))
    await userEvent.click(screen.getByRole('button', { name: '保存设备配置' }))
    await waitFor(() => expect(api.saveDevicePolicy).toHaveBeenCalled())
    const saved = vi.mocked(api.saveDevicePolicy).mock.calls[0][0]
    expect(saved.rule_sets.map(ruleSet => ruleSet.id)).toEqual(['claude-code-domains'])
    expect(saved.templates).toEqual([])
    expect(saved.profiles.find(profile => profile.id === 'alice-policy')?.rules).toContainEqual(expect.objectContaining({ match: { rule_sets: ['claude-code-domains'] }, action: 'DIRECT' }))
  })

  it('persists selected catalog rule sets when saving a custom template', async () => {
    renderPage()
    await userEvent.click(await screen.findByRole('tab', { name: /分流模版/ }))
    await userEvent.click(screen.getByRole('button', { name: '＋ 新建分流模版' }))
    await userEvent.type(screen.getByLabelText('分流模版名称'), 'core-only')
    await userEvent.click(screen.getByRole('checkbox', { name: /Claude Code 核心域名/ }))
    await userEvent.click(screen.getByRole('button', { name: '保存到草稿' }))
    await userEvent.click(screen.getByRole('button', { name: '保存设备配置' }))
    await waitFor(() => expect(api.saveDevicePolicy).toHaveBeenCalled())
    const saved = vi.mocked(api.saveDevicePolicy).mock.calls[0][0]
    expect(saved.templates.find(template => template.id === 'core-only')?.rule_sets).toEqual(['claude-code-domains'])
    expect(saved.rule_sets.map(ruleSet => ruleSet.id)).toEqual(['claude-code-domains'])
  })

  it('renders the catalog rule library in English without leftover CJK', async () => {
    await prepareLanguage('en')
    activateLanguage('en')
    renderPage()
    await userEvent.click(await screen.findByRole('tab', { name: /Rule Sets/ }))
    expect(screen.getByText('Claude Code core domains')).toBeTruthy()
    expect(screen.getByText('Claude Code extended services')).toBeTruthy()
    const library = document.querySelector('.rule-library') as HTMLElement
    const item = within(library).getByText('Claude Code core domains').closest('.library-item') as HTMLElement
    await userEvent.click(within(item).getByRole('button', { name: 'View rules' }))
    expect(within(item).getByText(/DOMAIN-SUFFIX,anthropic\.com/)).toBeTruthy()
    expect(library.textContent).not.toMatch(/[\u3400-\u9fff]/)
  })

  it('uses a custom interruption warning before reload and waits for the operation', async () => {
    vi.mocked(api.devices).mockResolvedValue(devicesResponse({ drift: true, applied: true, desired_digest: 'desired123', applied_digest: 'applied123' }))
    const { onNotify } = renderPage()
    await userEvent.click(await screen.findByRole('button', { name: '应用并重载网关' }))
    const dialog = screen.getByRole('dialog', { name: '应用设备配置并重载网关？' })
    expect(dialog.textContent).toContain('DHCP/DNS、mihomo、PF 与 IPv4 forwarding')
    expect(dialog.textContent).toContain('当前连接会中断')
    await userEvent.click(within(dialog).getByRole('button', { name: '确认应用并重载' }))
    await waitFor(() => expect(api.gateway).toHaveBeenCalledWith('reload'))
    expect(waitForOperation).toHaveBeenCalledWith('reload-1')
    expect(await screen.findByText(/网关已使用最新设备配置重新启动/)).toBeTruthy()
    expect(onNotify).toHaveBeenCalledWith(expect.objectContaining({ tone: 'success', title: '应用并重载网关成功' }))
  })

  it('offers router bypass only in DHCP takeover and names the device in renewal guidance', async () => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [{ id: 'playstation-5', name: 'PlayStation 5', mac: 'aa:bb:cc:dd:ee:05', ipv4: '192.168.1.190', profile: 'console-policy', gateway_target: 'upstream_router', egress_mode: 'dedicated' }],
      profiles: [{ id: 'console-policy', default_policies: ['DIRECT', 'Proxy-A'], rules: [{ id: 'video', match: { domains: ['video.example'] }, action: 'DIRECT' }] }],
    }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    vi.mocked(api.devices).mockResolvedValue(devicesResponse({
      drift: true,
      applied: true,
      desired_digest: 'desired123',
      applied_digest: 'applied123',
      applied_devices: [{ id: 'playstation-5', mac: 'aa:bb:cc:dd:ee:05', ipv4: '192.168.1.190', profile: 'console-policy', gateway_target: 'opensurge', egress_mode: 'dedicated', groups: { default: 'device/playstation-5/default' } }],
    }))
    renderPage({ ...overview, topology: 'same_wifi_dhcp' } as unknown as Overview)

    const routerBypass = await screen.findByRole('radio', { name: /直连主路由/ })
    expect((routerBypass as HTMLInputElement).checked).toBe(true)
    expect(screen.getByText(/启用下游 IPv6 时，该设备的 IPv6 出站会被阻止；设备仍可能保留 SLAAC 地址或 RDNSS/)).toBeTruthy()
    expect(screen.getByText(/直连主路由期间，设备分流和出口设置会保留但不生效/)).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: '应用并重载网关' }))
    expect(within(screen.getByRole('dialog')).getByText('应用后，请重新连接 PlayStation 5 的网络，使新的主路由网关和 DNS 生效。')).toBeTruthy()
  })

  it('shows the applied IPv6 block without claiming the device has no IPv6 address', async () => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [{ id: 'console', mac: 'aa:bb:cc:dd:ee:05', ipv4: '192.168.1.190', profile: 'console-policy', gateway_target: 'upstream_router', egress_mode: 'inherit_global' }],
      profiles: [{ id: 'console-policy', default_policies: ['DIRECT'], rules: [] }],
    }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    vi.mocked(api.devices).mockResolvedValue(devicesResponse({
      applied: true,
      devices: [{ id: 'console', mac: 'aa:bb:cc:dd:ee:05', ipv4: '192.168.1.190', profile: 'console-policy', gateway_target: 'upstream_router', egress_mode: 'inherit_global', ipv6_blocked: true, groups: {} }],
      applied_devices: [{ id: 'console', mac: 'aa:bb:cc:dd:ee:05', ipv4: '192.168.1.190', profile: 'console-policy', gateway_target: 'upstream_router', egress_mode: 'inherit_global', ipv6_blocked: true, groups: {} }],
    }))
    renderPage({ ...overview, topology: 'same_wifi_dhcp' } as unknown as Overview)

    expect(await screen.findByText('IPv4 直连主路由 · IPv6 出站已阻止')).toBeTruthy()
    expect(screen.queryByText(/没有 IPv6 地址/)).toBeNull()
  })

  it('keeps a retained main-router device editable in same-LAN without DHCP settings', async () => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [{ id: 'console', name: 'Console', mac: 'aa:bb:cc:dd:ee:05', ipv4: '192.168.1.190', profile: 'console-policy', gateway_target: 'upstream_router', egress_mode: 'dedicated' }],
      profiles: [{ id: 'console-policy', default_policies: ['DIRECT', 'Proxy-A'], rules: [] }],
    }
    vi.mocked(api.config).mockResolvedValue({ gateway: { mode: 'same_lan' }, dhcp: { bypass_gateway: '', bypass_dns: [] }, device_policy: { enabled: true } } as never)
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    vi.mocked(api.devices).mockResolvedValue(devicesResponse({
      applied: true,
      applied_devices: [{ ...policy.devices[0], groups: {} }],
    }))
    renderPage({ ...overview, topology: 'same_lan' } as Overview)

    const card = await screen.findByRole('article', { name: '设备详情：Console' })
    const retained = within(card).getByRole('radio', { name: /直连主路由/ }) as HTMLInputElement
    expect(retained.checked).toBe(true)
    expect(retained.disabled).toBe(true)
    expect(within(card).getByText(/已保留直连主路由设置；旁路由模式不分配 DHCP/)).toBeTruthy()
    expect(within(card).queryByText(/仍由 OpenSurge 分配 IPv4|续租后生效/)).toBeNull()

    await userEvent.click(within(card).getByRole('button', { name: '编辑身份与路由' }))
    await userEvent.clear(screen.getByLabelText('设备名称'))
    await userEvent.type(screen.getByLabelText('设备名称'), 'Living room console')
    await userEvent.click(screen.getByRole('button', { name: '更新设备身份与路由' }))
    await userEvent.click(screen.getByRole('button', { name: '保存设备配置' }))

    await waitFor(() => expect(api.saveDevicePolicy).toHaveBeenCalledWith(expect.objectContaining({
      devices: [{ ...policy.devices[0], name: 'Living room console' }],
      profiles: policy.profiles,
    }), 'policy-r1'))
  })

  it.each(['opensurge', 'upstream_router'] as const)('omits DHCP renewal guidance for a same-LAN change to %s', async target => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [{ id: 'console', mac: 'aa:bb:cc:dd:ee:05', ipv4: '192.168.1.190', profile: 'home', gateway_target: target, egress_mode: 'inherit_global' }],
      profiles: [{ id: 'home', default_policies: ['DIRECT'], rules: [] }],
    }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    vi.mocked(api.devices).mockResolvedValue(devicesResponse({
      applied: true, drift: true,
      applied_devices: [{ ...policy.devices[0], gateway_target: target === 'opensurge' ? 'upstream_router' : 'opensurge', groups: {} }],
    }))
    renderPage({ ...overview, topology: 'same_lan' } as Overview)
    await userEvent.click(await screen.findByRole('button', { name: '应用并重载网关' }))
    expect(within(screen.getByRole('dialog')).queryByText(/应用后，请重新连接/)).toBeNull()
  })

  it('does not expose router bypass outside DHCP takeover', async () => {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [{ id: 'console', mac: 'aa:bb:cc:dd:ee:05', ipv4: '192.168.1.190', profile: 'console-policy', egress_mode: 'inherit_global' }],
      profiles: [{ id: 'console-policy', default_policies: ['DIRECT'], rules: [] }],
    }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    renderPage({ ...overview, topology: 'same_lan' } as unknown as Overview)
    await screen.findByRole('button', { name: '选择设备 console' })
    expect(screen.queryByRole('radio', { name: /直连主路由/ })).toBeNull()
  })

  it('keeps drift retryable and shows a readable error when reload fails', async () => {
    vi.mocked(api.devices).mockResolvedValue(devicesResponse({ drift: true, applied: true, desired_digest: 'desired123', applied_digest: 'applied123' }))
    vi.mocked(waitForOperation).mockRejectedValueOnce(new Error('候选配置校验失败；现有网关仍在运行'))
    const { onNotify } = renderPage()
    await userEvent.click(await screen.findByRole('button', { name: '应用并重载网关' }))
    await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: '确认应用并重载' }))
    expect((await screen.findByRole('alert')).textContent).toContain('候选配置校验失败；现有网关仍在运行')
    expect((screen.getByRole('button', { name: '应用并重载网关' }) as HTMLButtonElement).disabled).toBe(false)
    expect(onNotify).toHaveBeenCalledWith({ tone: 'error', title: '应用并重载网关失败', message: '候选配置校验失败；现有网关仍在运行' })
  })

  it('keeps the local form on revision conflict and offers an explicit reload choice', async () => {
    const policy: PolicySet = { ...basePolicy, profiles: [{ id: 'home', default_policies: ['DIRECT'], rules: [] }] }
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    vi.mocked(api.saveDevicePolicy).mockRejectedValue(new RequestError(409, 'revision_conflict', 'conflict'))
    renderPage()
    await userEvent.click(await screen.findByRole('tab', { name: /规则集/ }))
    await userEvent.click(screen.getByRole('button', { name: '＋ 新建规则集' }))
    await userEvent.type(screen.getByLabelText('规则集名称'), 'new-rule-set')
    await userEvent.type(screen.getByLabelText('规则集内容'), 'example.com')
    await userEvent.click(screen.getByRole('button', { name: '保存到草稿' }))
    await userEvent.click(screen.getByRole('button', { name: '保存设备配置' }))
    expect(await screen.findByText(/配置已被其他操作更新/)).toBeTruthy()
    expect(screen.getByText('new-rule-set')).toBeTruthy()
    expect(screen.getByRole('button', { name: '放弃本地修改并加载最新版本' })).toBeTruthy()
  })
  function prepareMACChange(mac = 'ee:f7:1b:ec:bc:a5', extras: Partial<DevicesResponse> = {}) {
    const policy: PolicySet = {
      ...basePolicy,
      devices: [{ id: 'pixel', name: 'Pixel', mac: 'aa:bb:cc:dd:ee:37', ipv4: '192.168.1.101', profile: 'pixel-policy', egress_mode: 'dedicated' }],
      profiles: [{ id: 'pixel-policy', default_policies: ['DIRECT', 'Proxy-A'], rules: [{ id: 'web', match: { domains: ['example.org'] }, policies: ['DIRECT', 'Proxy-A'] }] }],
    }
    const response = devicesResponse({ applied: true,
      applied_devices: [{ id: 'pixel', mac: policy.devices[0].mac, ipv4: policy.devices[0].ipv4, profile: 'pixel-policy', egress_mode: 'dedicated', groups: { default: 'device/pixel/default', web: 'device/pixel/web' } }],
      observed_devices: [{ ip: '192.168.1.101', mac, active_connections: 2, neighbor_observed: true }], ...extras,
    })
    vi.mocked(api.devicePolicy).mockResolvedValue(documentFor(policy))
    vi.mocked(api.devices).mockResolvedValue(response)
    return { policy, response }
  }

  it.each(['00:11:22:33:44:55', 'ee:f7:1b:ec:bc:a5'])('confirms a MAC change in one click and retains unsaved route edits: %s', async mac => {
    const { policy } = prepareMACChange(mac)
    renderPage({ ...overview, topology: 'same_lan' } as Overview)
    const update = await screen.findByRole('button', { name: '确认是这台设备并更新' })
    expect(Boolean(screen.queryByText('可能是设备的私有 Wi-Fi 地址发生了变化。', { exact: false }))).toBe(mac.startsWith('ee'))
    expect((screen.getByLabelText('pixel 独立出口 当前摘要') as HTMLButtonElement).disabled).toBe(true)
    await userEvent.click(screen.getByRole('radio', { name: /跟随网关规则/ }))
    expect(screen.getByText('未保存的修改会保留在草稿，不随本次地址更新应用。')).toBeTruthy()
    await userEvent.click(update)
    await screen.findByText('已更新“Pixel”，原有规则和出口设置已保留。')
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(api.rebindDeviceIdentity).toHaveBeenCalledTimes(1)
    expect(api.rebindDeviceIdentity).toHaveBeenCalledWith({device_id: 'pixel', from_ipv4: '192.168.1.101', from_mac: policy.devices[0].mac, to_ipv4: '192.168.1.101', to_mac: mac}, 'policy-r1')
    expect(api.saveDevicePolicy).not.toHaveBeenCalled()
    expect(api.selectDevicePolicy).not.toHaveBeenCalled()
    expect(api.gateway).toHaveBeenCalledTimes(1)
    await userEvent.click(screen.getByRole('button', { name: '保存设备配置' }))
    await waitFor(() => expect(api.saveDevicePolicy).toHaveBeenCalled())
    const draft = vi.mocked(api.saveDevicePolicy).mock.calls[0][0]
    expect(draft.profiles).toEqual(policy.profiles)
    expect(draft.devices[0]).toEqual({ ...policy.devices[0], mac, egress_mode: 'inherit_global' })
  })

  it('names the other registered device and offers help instead of overwriting its MAC', async () => {
    const { policy } = prepareMACChange()
    policy.devices.push({ id: 'tv', name: '客厅电视', mac: 'ee:f7:1b:ec:bc:a5', ipv4: '192.168.1.102', profile: 'pixel-policy', egress_mode: 'inherit_global' })
    renderPage({ ...overview, topology: 'same_lan' } as Overview)
    expect(await screen.findByText('当前地址已登记给“客厅电视”。请检查两台设备的登记信息后再更新。')).toBeTruthy()
    expect(screen.queryByRole('button', { name: '确认是这台设备并更新' })).toBeNull()
    await userEvent.click(screen.getByRole('button', { name: '地址与核对方法' }))
    expect(screen.getByRole('button', { name: '查看或编辑设备登记' })).toBeTruthy()
    expect(api.rebindDeviceIdentity).not.toHaveBeenCalled()
  })

  it('keeps flapping addresses in the ownership-check state even when the latest MAC matches', async () => {
    prepareMACChange('aa:bb:cc:dd:ee:37', { observed_devices: [{ ip: '192.168.1.101', mac: 'aa:bb:cc:dd:ee:37', active_connections: 2, neighbor_observed: true, mac_conflict: true, observed_macs: ['aa:bb:cc:dd:ee:37', 'ee:f7:1b:ec:bc:a5'] }] })
    renderPage({ ...overview, topology: 'same_lan' } as Overview)
    expect(await screen.findByText(/检测到同一 IP 的多个设备地址交替出现/)).toBeTruthy()
    expect(screen.queryByRole('button', { name: '确认是这台设备并更新' })).toBeNull()
    expect((screen.getByLabelText('pixel 独立出口 当前摘要') as HTMLButtonElement).disabled).toBe(true)
  })

  it('rechecks before saving and refuses an observation that changed after the card was shown', async () => {
    const { response } = prepareMACChange()
    renderPage({ ...overview, topology: 'same_lan' } as Overview)
    const update = await screen.findByRole('button', { name: '确认是这台设备并更新' })
    vi.mocked(api.devices).mockResolvedValue({ ...response, observed_devices: [] })
    await userEvent.click(update)
    expect(await screen.findByText('设备观察结果已变化或暂时不可用，已重新检测。请核对设备提示后再试。')).toBeTruthy()
    expect(api.rebindDeviceIdentity).not.toHaveBeenCalled()
    expect(api.gateway).not.toHaveBeenCalled()
  })

  it('offers one retry after a saved update fails to reload without saving or confirming twice', async () => {
    prepareMACChange()
    vi.mocked(api.gateway).mockRejectedValueOnce(new Error('reload failed'))
    renderPage({ ...overview, topology: 'same_lan' } as Overview)
    await userEvent.click(await screen.findByRole('button', { name: '确认是这台设备并更新' }))
    await userEvent.click(await screen.findByRole('button', { name: '重试应用' }))
    await screen.findByText('已更新“Pixel”，原有规则和出口设置已保留。')
    expect(api.rebindDeviceIdentity).toHaveBeenCalledTimes(1)
    expect(api.gateway).toHaveBeenCalledTimes(2)
    expect(screen.queryByRole('dialog')).toBeNull()
  })

  it('requires a successful recheck after observation errors', async () => {
    const { response } = prepareMACChange('ee:f7:1b:ec:bc:a5', { observation_error: 'neighbor lookup failed' })
    renderPage({ ...overview, topology: 'same_lan' } as Overview)
    const update = await screen.findByRole('button', { name: '确认是这台设备并更新' }) as HTMLButtonElement
    expect(update.disabled).toBe(true)
    vi.mocked(api.devices).mockResolvedValue({ ...response, observation_error: '' })
    await userEvent.click(screen.getByRole('button', { name: '重新检测' }))
    await waitFor(() => expect(update.disabled).toBe(false))
  })

})
