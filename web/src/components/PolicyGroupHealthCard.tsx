import { useMemo, useState } from 'react'
import { type GroupMember, testedAgo } from '../proxyHealth'
import type { ProxyGroup, ProxyHealthEntry } from '../types'
import { Empty } from './Common'
import { ProxyHealthBadge } from './ProxyHealthBadge'
import { policyDisplayName, policyMemberLabel } from '../policyDisplay'
import { t } from '../i18n'

type PolicyGroupHealthCardProps = {
  group: ProxyGroup
  members: GroupMember[]
  options: GroupMember[]
  healthByName: Map<string, ProxyHealthEntry>
  testing: Set<string>
  onTest: (names: string[]) => Promise<void>
  onSelect: (policy: string) => Promise<void>
  articleRef?: (node: HTMLElement | null) => void
  navigationActive?: boolean
}

export function PolicyGroupHealthCard({ group, members, options, healthByName, testing, onTest, onSelect, articleRef, navigationActive = false }: PolicyGroupHealthCardProps) {
  const [switching, setSwitching] = useState('')
  const [error, setError] = useState('')
  const groupDisplayName = policyDisplayName(group.name, healthByName.get(group.name))
  const probeable = useMemo(() => members.map(member => member.key).filter(key => healthByName.get(key)?.probeable), [members, healthByName])
  const reachable = probeable.filter(key => healthByName.get(key)?.status === 'reachable').length
  const manual = ['selector', 'select'].includes(group.type.toLowerCase())

  const select = async (policy: string) => {
    if (!manual || policy === group.selected) return
    setSwitching(policy); setError('')
    try { await onSelect(policy) }
    catch (cause) { setError(cause instanceof Error ? cause.message : String(cause)) }
    finally { setSwitching('') }
  }

  return <article className={`policy-health-group ${navigationActive ? 'is-nav-active' : ''}`} ref={articleRef}>
    <header className="policy-group-head"><div><span className="group-kicker"><span>{group.type}</span>{group.name.startsWith('device/') && <span>{t('设备策略')}</span>}</span><h2 title={groupDisplayName === group.name ? undefined : group.name}>{groupDisplayName}</h2><p>{t('当前出口')} <strong>{group.selected ? policyMemberLabel(group.selected, healthByName.get(group.selected_probe_id || group.selected)) : t('未选择')}</strong>{!manual && t(' · 自动策略组')}</p></div><div className="group-health-summary"><span><strong>{reachable}</strong> / {probeable.length} {t('可达')}</span><button type="button" disabled={!probeable.length || probeable.some(name => testing.has(name))} onClick={() => void onTest(probeable)}>{t('检测本组')}</button></div></header>
    {manual && members.some(member => member.shadowed) && <p className="dialog-footnote">{t('同名节点可分别检测。此策略组按名称切换，只能选择同名的第一项。')}</p>}
    {error && <div className="notice warn" role="alert">{error}</div>}
    <div className="proxy-node-grid">{options.map(({ name: option, key, selected, shadowed }) => {
      const health = healthByName.get(key)
      const label = policyDisplayName(option, health)
      const provider = health?.probe_id && health.provider
      return <button className={`proxy-node ${selected ? 'selected' : ''}`} type="button" key={key} aria-label={t('{{group}} 选择 {{option}}', { group: groupDisplayName, option: policyMemberLabel(option, health) })} aria-pressed={selected} disabled={!manual || shadowed || Boolean(switching)} onClick={() => void select(option)}>
        <span className="node-select-mark" aria-hidden="true">{selected ? '✓' : ''}</span>
        <span className="node-copy"><strong>{label}</strong><small>{provider && `${provider} · `}{health?.selected && health.selected !== option ? `${t('当前链路')} → ${policyMemberLabel(health.selected, healthByName.get(health.selected_probe_id || health.selected))}` : testedAgo(health?.tested_at)}</small></span>
        <span className="node-tags">{health?.type && <span className="protocol-chip">{health.type}</span>}{health?.udp && <span className="protocol-chip">UDP</span>}</span>
        <ProxyHealthBadge health={health} testing={testing.has(key)} />
        {!shadowed && switching === option && <span className="switch-overlay">{t('切换中…')}</span>}
      </button>
    })}</div>
    {!options.length && <Empty text={t('这个策略组中没有匹配的节点')} />}
  </article>
}
