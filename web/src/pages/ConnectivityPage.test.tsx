// @vitest-environment jsdom
import { cleanup, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ConnectivityResponse, Overview } from '../types'

vi.mock('../api', () => ({ api: { connectivity: vi.fn(), testConnectivity: vi.fn(), gateway: vi.fn() }, waitForOperation: vi.fn() }))

import { api, waitForOperation } from '../api'
import { activateLanguage, prepareLanguage } from '../i18n'
import { ConnectivityPage } from './ConnectivityPage'

const catalog: ConnectivityResponse = {
  schema_version: 1,
  source: 'gateway_mihomo',
  scope: 'local_mac_runtime',
  rounds: 3,
  targets: [
    { id: 'baidu', name: '百度', category: 'china', symbol: 'BD', url: 'https://www.baidu.com/favicon.ico', expected_route: 'direct' },
    { id: 'github', name: 'GitHub', category: 'developer', symbol: 'GH', url: 'https://github.com/favicon.ico', expected_route: 'proxy' },
  ],
  results: [],
}

const running = {
  drift: false,
  warnings: [],
  status: { gateway: 'running', mihomo: 'running' },
} as unknown as Overview

const onChanged = vi.fn(async () => {})

describe('ConnectivityPage', () => {
  beforeEach(() => {
    window.localStorage.clear()
    vi.mocked(api.connectivity).mockResolvedValue(catalog)
    vi.mocked(api.testConnectivity).mockResolvedValue({
      ...catalog,
      started_at: '2026-07-16T08:00:00Z',
      completed_at: '2026-07-16T08:00:02Z',
      results: [
        { target_id: 'baidu', status: 'reachable', grade: 'excellent', median_ms: 28, http_status: 200, chain: ['DIRECT'], rule: 'DomainSuffix', rule_payload: 'baidu.com', route: 'direct', route_match: true, tested_at: '2026-07-16T08:00:01Z', samples: [{ status: 'reachable', delay_ms: 27, http_status: 200 }, { status: 'reachable', delay_ms: 28, http_status: 200 }, { status: 'reachable', delay_ms: 31, http_status: 200 }] },
        { target_id: 'github', status: 'reachable', grade: 'good', median_ms: 188, http_status: 200, chain: ['DIRECT'], rule: 'MATCH', rule_payload: 'DIRECT', route: 'direct', route_match: false, tested_at: '2026-07-16T08:00:02Z', samples: [{ status: 'reachable', delay_ms: 188, http_status: 200 }] },
      ],
    })
    vi.mocked(api.gateway).mockResolvedValue({ id: 'restart-1', kind: 'restart-mihomo', state: 'running' } as never)
    vi.mocked(waitForOperation).mockResolvedValue({ id: 'restart-1', kind: 'restart-mihomo', state: 'succeeded' } as never)
  })

  afterEach(() => { cleanup(); vi.clearAllMocks(); vi.restoreAllMocks(); activateLanguage('zh-Hans') })

  it('runs the applied-path catalog and exposes reachability plus route evidence', async () => {
    render(<ConnectivityPage overview={running} onChanged={onChanged} />)
    expect(await screen.findByText('百度')).toBeTruthy()
    expect(api.testConnectivity).not.toHaveBeenCalled()
    expect(document.querySelector('.mismatch-badge')).toBeNull()
    expect(screen.queryByRole('button', { name: '恢复 Mihomo' })).toBeNull()

    await userEvent.click(screen.getByRole('button', { name: '检测全部' }))
    await waitFor(() => expect(api.testConnectivity).toHaveBeenCalledWith(['baidu', 'github']))
    expect(await screen.findByText('2/2')).toBeTruthy()
    expect(screen.getByText('1 项路径需要关注')).toBeTruthy()
    expect(screen.getAllByText('路径不符').length).toBe(2)

    const github = screen.getByText('GitHub').closest('article')!
    expect(within(github).getAllByText('DIRECT').length).toBeGreaterThan(0)
    await userEvent.click(within(github).getByText('查看检测证据'))
    expect(within(github).getByText('MATCH · DIRECT')).toBeTruthy()
  })

  it('permits probes when the running mihomo status includes its live version', async () => {
    render(<ConnectivityPage overview={{ ...running, status: { ...running.status, mihomo: 'running (v1.19.27)' } }} onChanged={onChanged} />)
    await screen.findByText('百度')

    expect((screen.getByRole('button', { name: '检测全部' }) as HTMLButtonElement).disabled).toBe(false)
    expect(screen.queryByText(/启动网关和 mihomo/)).toBeNull()
    await userEvent.click(screen.getByRole('button', { name: '检测全部' }))
    await waitFor(() => expect(api.testConnectivity).toHaveBeenCalledWith(['baidu', 'github']))
  })

  it('keeps external browser testing available while the gateway is stopped', async () => {
    render(<ConnectivityPage overview={{ ...running, status: { ...running.status, gateway: 'stopped', mihomo: 'stopped' } }} onChanged={onChanged} />)
    await screen.findByText('百度')
    expect((screen.getByRole('button', { name: '检测全部' }) as HTMLButtonElement).disabled).toBe(true)
    expect(screen.getByRole('link', { name: /本机浏览器线路/ }).getAttribute('href')).toBe('https://ip.net.coffee/link/')
    expect(screen.getByText(/启动网关和 mihomo/)).toBeTruthy()
  })

  it('offers manual mihomo-only recovery after automatic recovery failed for an active runtime', async () => {
    vi.spyOn(window, 'confirm').mockReturnValue(true)
    const degraded = {
      ...running,
      status: { ...running.status, gateway: 'degraded', mihomo: 'stopped', runtime_state: 'active' },
      mihomo_recovery: { state: 'failed', reason: 'process_missing', error: 'replacement did not become ready' },
    } as Overview
    render(<ConnectivityPage overview={degraded} onChanged={onChanged} />)
    await screen.findByText('百度')
    const restart = screen.getByRole('button', { name: '恢复 Mihomo' })
    expect(screen.getByText(/手动恢复会验证并沿用已生效的配置/).textContent).toContain('Mac 的 IPv4 地址与路由器设置保持不变')
    expect(restart.classList.contains('primary')).toBe(true)
    await userEvent.click(restart)
    expect(window.confirm).toHaveBeenCalledWith(expect.stringContaining('尝试先恢复 DNS 再重新接管'))
    await waitFor(() => expect(api.gateway).toHaveBeenCalledWith('restart-mihomo'))
    expect(waitForOperation).toHaveBeenCalledWith('restart-1')
    await waitFor(() => expect(onChanged).toHaveBeenCalled())
    expect(api.testConnectivity).not.toHaveBeenCalled()
  })

  it('explains managed DNS and proxy recovery in English and respects cancellation', async () => {
    await prepareLanguage('en')
    activateLanguage('en')
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false)
    const openStack = vi.fn()
    render(<ConnectivityPage overview={{
      ...running,
      status: { ...running.status, gateway: 'degraded', mihomo: 'stopped', runtime_state: 'active', tun: 'stopped' },
      mihomo_recovery: { state: 'failed', reason: 'process_missing' },
    }} onChanged={onChanged} onOpenTunStack={openStack} />)
    const retry = await screen.findByRole('button', { name: 'Recover Mihomo' })
    const notice = retry.closest('[role="status"]')!
    expect(notice.textContent).toContain('IPv4 address and router settings unchanged')
    expect(notice.textContent).not.toMatch(/[\u3400-\u9fff]/)
    await userEvent.click(retry)
    expect(confirm).toHaveBeenCalledWith(expect.stringContaining('restore DNS before taking it over again'))
    expect(confirm).toHaveBeenCalledWith(expect.stringContaining('restore any system proxy settings it manages'))
    expect(api.gateway).not.toHaveBeenCalled()
    expect(openStack).not.toHaveBeenCalled()
    await userEvent.click(screen.getByRole('button', { name: 'View TUN stack settings' }))
    expect(openStack).toHaveBeenCalledOnce()
    expect(api.gateway).not.toHaveBeenCalled()
  })

  it('offers recovery when the local mihomo controller refuses connections even if the PID is still alive', async () => {
    render(<ConnectivityPage overview={{
      ...running,
      warnings: ['mihomo policies unavailable: Get "http://127.0.0.1:9090/proxies": dial tcp 127.0.0.1:9090: connect: connection refused'],
      status: { ...running.status, runtime_state: 'active', mihomo_error: 'dial tcp 127.0.0.1:9090: connect: connection refused' },
      mihomo_recovery: { state: 'failed', reason: 'controller_refused' },
    } as Overview} onChanged={onChanged} />)
    await screen.findByText('百度')
    expect(screen.getByRole('button', { name: '恢复 Mihomo' })).toBeTruthy()
    expect((screen.getByRole('button', { name: '检测全部' }) as HTMLButtonElement).disabled).toBe(true)
  })

  it('shows the retry policy during automatic recovery and clears the notice when stopped', async () => {
    const automatic = {
      ...running,
      status: { ...running.status, gateway: 'degraded', mihomo: 'stopped', runtime_state: 'active' },
      mihomo_recovery: { state: 'recovering', reason: 'process_missing' },
    } as Overview
    const { rerender } = render(<ConnectivityPage overview={automatic} onChanged={onChanged} onOpenTunStack={vi.fn()} />)
    await screen.findByText('百度')
    expect(screen.queryByRole('button', { name: '恢复 Mihomo' })).toBeNull()
    expect(screen.queryByRole('button', { name: '查看 TUN 协议栈设置' })).toBeNull()
    expect(screen.getByText('正在自动恢复 Mihomo')).toBeTruthy()
    expect(screen.getByText(/10 秒和 30 秒/)).toBeTruthy()
    expect((screen.getByRole('button', { name: '检测全部' }) as HTMLButtonElement).disabled).toBe(true)

    rerender(<ConnectivityPage overview={{
      ...automatic,
      status: { ...automatic.status, gateway: 'stopped', runtime_state: 'none' },
    }} onChanged={onChanged} />)
    expect(screen.queryByText('正在自动恢复 Mihomo')).toBeNull()
    expect(screen.queryByRole('button', { name: '恢复 Mihomo' })).toBeNull()
  })

  it('keeps the existing recovery action without suggesting a stack change when TUN is off', async () => {
    render(<ConnectivityPage overview={{
      ...running,
      status: { ...running.status, gateway: 'degraded', mihomo: 'stopped', runtime_state: 'active', tun: 'disabled' },
      mihomo_recovery: { state: 'failed', reason: 'process_missing' },
    }} onChanged={onChanged} onOpenTunStack={vi.fn()} />)
    await screen.findByText('百度')
    expect(screen.getByRole('button', { name: '恢复 Mihomo' })).toBeTruthy()
    expect(screen.queryByText(/TUN 协议栈/)).toBeNull()
    expect(api.gateway).not.toHaveBeenCalled()
  })

  it('blocks mihomo-only recovery for a runtime interrupted by system reboot', async () => {
    const interrupted = {
      ...running,
      status: { ...running.status, gateway: 'degraded', mihomo: 'stopped', runtime_state: 'interrupted' },
    } as Overview
    render(<ConnectivityPage overview={interrupted} onChanged={onChanged} />)
    await screen.findByText('百度')
    expect(screen.getByText(/系统重启中断/)).toBeTruthy()
    expect(screen.queryByRole('button', { name: '恢复 Mihomo' })).toBeNull()
    expect(api.gateway).not.toHaveBeenCalled()
  })
})
