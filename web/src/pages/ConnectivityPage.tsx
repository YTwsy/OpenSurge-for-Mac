import { useCallback, useEffect, useMemo, useState } from 'react'
import { api, waitForOperation } from '../api'
import { ConnectivityCategory } from '../components/ConnectivityCategory'
import { Empty, PageHeader } from '../components/Common'
import { connectivityCategories, median } from '../connectivity'
import type { ConnectivityResponse, ConnectivityResult, Overview } from '../types'
import { t } from '../i18n'

const baselineKey = 'opensurge-connectivity-baseline'

export function ConnectivityPage({ overview, onChanged, onOpenTunStack }: { overview: Overview | null; onChanged: () => Promise<void>; onOpenTunStack?: () => void }) {
  const [catalog, setCatalog] = useState<ConnectivityResponse | null>(null)
  const [results, setResults] = useState<Map<string, ConnectivityResult>>(new Map())
  const [testing, setTesting] = useState<Set<string>>(new Set())
  const [recovering, setRecovering] = useState(false)
  const [error, setError] = useState('')
  const [enforceBaseline, setEnforceBaseline] = useState(() => window.localStorage.getItem(baselineKey) !== 'observe')
  // The status API appends the live engine version when available, for example
  // "running (v1.19.27)". Keep that display detail from disabling probes.
  const mihomoRunning = overview?.status.mihomo.startsWith('running') ?? false
  const running = overview?.status.gateway === 'running' && mihomoRunning
  const runtimeInterrupted = overview?.status.runtime_state === 'interrupted'
  const runtimeActive = !runtimeInterrupted && (overview?.status.gateway === 'running' || overview?.status.gateway === 'degraded')
  const mihomoControllerRefused = Boolean(overview?.status.mihomo_error?.includes('connection refused') || overview?.status.tun_error?.includes('connection refused') || overview?.warnings?.some(warning =>
    (warning.startsWith('mihomo policies unavailable:') || warning.startsWith('mihomo providers unavailable:') || warning.startsWith('mihomo TUN:')) &&
    warning.includes('connection refused')))
  const mihomoFailureDetected = runtimeActive && (!mihomoRunning || mihomoControllerRefused)
  const automaticMihomoRecoveryState = overview?.mihomo_recovery?.state
  // Older Control Service builds do not expose mihomo_recovery. Preserve the
  // manual fallback for that compatibility case, while current builds suppress
  // the action until the service reports that automatic recovery has failed.
  const manualMihomoRecoveryNeeded = mihomoFailureDetected && (overview?.mihomo_recovery?.state ?? 'failed') === 'failed'
  const showStackSettings = onOpenTunStack && overview?.status.tun !== 'disabled'
  const canProbe = running && !mihomoFailureDetected

  const loadCatalog = useCallback(async () => {
    try {
      setCatalog(await api.connectivity())
      setError('')
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause))
    }
  }, [])

  useEffect(() => { void loadCatalog() }, [loadCatalog])

  const run = async (targetIDs: string[]) => {
    if (!canProbe || !targetIDs.length) return
    setTesting(current => new Set([...current, ...targetIDs])); setError('')
    try {
      const response = await api.testConnectivity(targetIDs)
      setResults(current => {
        const next = new Map(current)
        response.results.forEach(result => next.set(result.target_id, result))
        return next
      })
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause))
    } finally {
      setTesting(current => {
        const next = new Set(current)
        targetIDs.forEach(id => next.delete(id))
        return next
      })
    }
  }

  const targets = catalog?.targets ?? []
  const tested = [...results.values()]
  const reachable = tested.filter(result => result.status === 'reachable' || result.status === 'degraded').length
  const mismatches = enforceBaseline ? tested.filter(result => result.route_match === false).length : 0
  const overallMedian = median(tested.map(result => result.median_ms ?? 0).filter(Boolean))
  const categories = useMemo(() => Object.keys(connectivityCategories) as Array<keyof typeof connectivityCategories>, [])

  const setBaseline = (enabled: boolean) => {
    setEnforceBaseline(enabled)
    window.localStorage.setItem(baselineKey, enabled ? 'split' : 'observe')
  }

  const recoverMihomo = async () => {
    if (!manualMihomoRecoveryNeeded || recovering) return
    if (!window.confirm(t('重启 Mihomo 会中断现有代理连接。若 OpenSurge 管理 Mac 系统 DNS，会尝试先恢复 DNS 再重新接管。若重启失败，会尝试还原由 OpenSurge 管理的系统代理。继续吗？'))) return
    setRecovering(true); setError('')
    try {
      const operation = await api.gateway('restart-mihomo')
      await waitForOperation(operation.id)
      await onChanged()
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause))
    } finally {
      setRecovering(false)
    }
  }

  return <>
    <PageHeader eyebrow="CONNECTIVITY" title="分流与网络连通性" description="通过当前 applied 配置与 Mac 本机运行模式访问真实服务，展示三轮中位延迟、命中规则和实际出口链。" action={<button className="primary" type="button" disabled={!canProbe || !targets.length || testing.size > 0} onClick={() => void run(targets.map(target => target.id))}>{testing.size ? t('正在检测 {{count}} 项…', { count: testing.size }) : t('检测全部')}</button>} />
    <section className="probe-scope" aria-label={t('检测来源')}><button className="active" type="button" aria-pressed="true"><span>◉</span><strong>{t('Mac 本机运行路径')}</strong><small>opensurge-control → mihomo</small></button><a href="https://ip.net.coffee/link/" target="_blank" rel="noreferrer"><span>↗</span><strong>{t('本机浏览器线路')}</strong><small>{t('在 Net.Coffee 中打开')}</small></a><button type="button" disabled title={t('需要真实下游设备发起探测')}><span>◇</span><strong>{t('设备端检测')}</strong><small>{t('后续：真实 DHCP / DNS / TUN')}</small></button></section>
    {overview?.drift && <div className="notice warn" role="status">{t('当前存在未应用修改。本页只检测正在运行的 applied 配置；保存但未重载的规则不会反映在结果中。')}</div>}
    {!canProbe && !mihomoFailureDetected && !runtimeInterrupted && <div className="notice warn" role="status">{t('启动网关和 mihomo 后才能执行策略路径检测。浏览器线路测试仍可通过上方 Net.Coffee 打开。')}</div>}
    {runtimeInterrupted && <div className="notice warn" role="status">{t('上一次网关运行已被系统重启中断。请先到“网络设置”安全清理旧 runtime，再重新启动完整网关；此时不能只重启 Mihomo。')}</div>}
    {mihomoFailureDetected && automaticMihomoRecoveryState === 'observing' && <div className="notice warn" role="status"><strong>{t('正在确认 Mihomo 本地服务状态')}</strong><p>{t('连续两次检测到本地控制器拒绝连接后，OpenSurge 会自动重启 Mihomo。')}</p></div>}
    {mihomoFailureDetected && automaticMihomoRecoveryState === 'recovering' && <div className="notice actionable" role="status"><div><strong>{t('正在自动恢复 Mihomo')}</strong><p>{t('每次故障最多自动重启三次。若仍有故障，第二次和第三次尝试前会分别等待至少 10 秒和 30 秒。停止网关会取消后续重试。')}</p></div></div>}
    {manualMihomoRecoveryNeeded && <div className="notice actionable" role="status">
      <div>
        <strong>{t('Mihomo 自动恢复未成功')}</strong>
        <p>{t('手动恢复会验证并沿用已生效的配置，归档旧日志并重启 Mihomo。DHCP/DNS 服务、PF、IPv4 转发和 Mac 的 IPv4 地址与路由器设置保持不变。')}</p>
        {showStackSettings && <p>{t('若反复失败，可在网络设置中手动切换 TUN 协议栈排查。切换前需停止网关，现有连接会中断。')}</p>}
      </div>
      <div className="actions recovery-actions">
        <button className="primary" type="button" disabled={recovering || testing.size > 0} onClick={() => void recoverMihomo()}>{t(recovering ? '正在恢复…' : '恢复 Mihomo')}</button>
        {showStackSettings && <button type="button" disabled={recovering} onClick={onOpenTunStack}>{t('查看 TUN 协议栈设置')}</button>}
      </div>
    </div>}
    {error && <div className="error-banner" role="alert"><span>!</span><p>{error}</p><button type="button" onClick={() => void loadCatalog()}>{t('重试')}</button></div>}
    <section className="connectivity-overview"><div className="connectivity-score"><span className={`score-orb ${tested.length ? mismatches || reachable < tested.length ? 'mixed' : 'healthy' : ''}`}><strong>{tested.length ? `${reachable}/${tested.length}` : '—'}</strong><small>{t('可达')}</small></span><div><small>APPLIED ROUTING</small><h2>{tested.length ? mismatches ? t('{{count}} 项路径需要关注', { count: mismatches }) : t('当前分流符合所选基线') : t('等待首次检测')}</h2><p>{tested.length ? t('三轮探测 · 整体中位 {{median}} ms', { median: overallMedian || '—' }) : t('不会在打开页面时自动访问第三方服务')}</p></div></div><div className="connectivity-metrics"><span><small>{t('已检测')}</small><strong>{tested.length}</strong></span><span><small>{t('路径不符')}</small><strong className={mismatches ? 'attention' : ''}>{mismatches}</strong></span><span><small>{t('中位延迟')}</small><strong>{overallMedian ? `${overallMedian} ms` : '—'}</strong></span></div><div className="baseline-control"><span><strong>{t('分流判断基线')}</strong><small>{t('只影响界面判断，不修改 mihomo 配置')}</small></span><div className="segmented"><button type="button" aria-pressed={enforceBaseline} onClick={() => setBaseline(true)}>{t('国内直连 / 海外代理')}</button><button type="button" aria-pressed={!enforceBaseline} onClick={() => setBaseline(false)}>{t('仅观察')}</button></div></div></section>
    {targets.length ? categories.map(category => {
      const items = targets.filter(target => target.category === category)
      return items.length ? <ConnectivityCategory key={category} category={category} targets={items} results={results} testing={testing} enforceBaseline={enforceBaseline} onTest={run} /> : null
    }) : !error && <Empty text={t('正在加载检测目录…')} />}
    <p className="evidence-note"><strong>{t('证据范围：')}</strong>{t('这里的请求由 Mac 上的 Control Service 经 mihomo mixed-port 发起，会经过当前 Mac 本机规则 / 全局 / 直连模式。它不证明下游设备的网关规则、设备级 SRC-IP、DHCP、DNS 或 TUN；选择全局或直连时，分流判断基线出现差异可能正是当前模式的结果。HTTP 响应表示网络可达，不等同于已登录后的完整产品功能可用。')}</p>
  </>
}
