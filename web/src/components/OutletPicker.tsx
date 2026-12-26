import { useEffect, useId, useMemo, useState } from 'react'
import { groupMembers, testedAgo } from '../proxyHealth'
import type { ProxyGroup, ProxyHealthEntry } from '../types'
import { Empty } from './Common'
import { ProxyHealthBadge } from './ProxyHealthBadge'
import { policyDisplayName, policyMemberLabel } from '../policyDisplay'
import { t } from '../i18n'

type OutletPickerProps = {
  id?: string
  inline?: boolean
  open: boolean
  title: string
  group: ProxyGroup
  healthByName: Map<string, ProxyHealthEntry>
  testing: Set<string>
  onTest: (names: string[]) => Promise<void>
  onSelect: (policy: string) => Promise<void>
  onClose: () => void
  onEditCandidates?: () => void
}

export function OutletPicker({ id, inline = false, open, title, group, healthByName, testing, onTest, onSelect, onClose, onEditCandidates }: OutletPickerProps) {
  const titleID = useId()
  const [search, setSearch] = useState('')
  const [switching, setSwitching] = useState('')
  const [error, setError] = useState('')
  const members = useMemo(() => groupMembers(group), [group])
  const options = useMemo(() => {
    const query = search.trim().toLowerCase()
    return members.filter(({ name, key }) => name.toLowerCase().includes(query) || policyMemberLabel(name, healthByName.get(key)).toLowerCase().includes(query))
  }, [members, healthByName, search])
  const probeable = useMemo(() => members.map(member => member.key).filter(key => healthByName.get(key)?.probeable), [members, healthByName])
  const selectable = ['selector', 'select'].includes(group.type.toLowerCase())

  useEffect(() => {
    if (!open) return
    setSearch('')
    setError('')
  }, [open])

  useEffect(() => {
    if (!open || inline) return
    const closeOnEscape = (event: KeyboardEvent) => { if (event.key === 'Escape' && !switching) onClose() }
    window.addEventListener('keydown', closeOnEscape)
    return () => window.removeEventListener('keydown', closeOnEscape)
  }, [open, inline, onClose, switching])

  if (!open) return null

  const select = async (policy: string) => {
    setSwitching(policy); setError('')
    try {
      await onSelect(policy)
      onClose()
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause))
    } finally {
      setSwitching('')
    }
  }

  const content = <>
    <div className="outlet-dialog-head"><div>{!inline && <small>{group.type}</small>}<h2 id={titleID}>{inline ? t('选择出口') : t(title)}</h2><p>{!inline && `${group.name} · `}{t('当前')} {group.selected ? policyMemberLabel(group.selected, healthByName.get(group.selected_probe_id || group.selected)) : t('未选择')}</p></div><button className="icon-button" type="button" aria-label={t('关闭出口选择')} disabled={Boolean(switching)} onClick={onClose}>×</button></div>
    <div className="outlet-toolbar"><label><span className="sr-only">{t('搜索出口')}</span><input type="search" value={search} placeholder={t('搜索节点或策略组')} onChange={event => setSearch(event.target.value)} /></label><button type="button" disabled={!probeable.length || probeable.some(name => testing.has(name))} onClick={() => void onTest(probeable)}>{t('检测候选')}</button></div>
    {selectable && members.some(member => member.shadowed) && <p className="dialog-footnote">{t('同名节点可分别检测。此策略组按名称切换，只能选择同名的第一项。')}</p>}
    {error && <div className="notice warn" role="alert">{error}</div>}
    <div className="outlet-options">{options.map(({ name: option, key, selected, shadowed }) => {
      const health = healthByName.get(key)
      return <button className={`outlet-option ${selected ? 'selected' : ''}`} type="button" key={key} aria-pressed={selected} disabled={!selectable || shadowed || Boolean(switching)} onClick={() => void select(option)}>
        <span className="option-check" aria-hidden="true">{selected ? '✓' : ''}</span>
        <span className="outlet-option-main"><strong>{policyDisplayName(option, health)}</strong><span>{health?.selected && health.selected !== option ? t('当前链路 → {{selected}}', { selected: policyMemberLabel(health.selected, healthByName.get(health.selected_probe_id || health.selected)) }) : health?.role === 'exit_node' ? t('Tailscale 出口节点') : health?.provider || health?.type || t('策略候选')}</span><small>{testedAgo(health?.tested_at)}</small></span>
        <span className="option-meta">{health?.type && <span className="protocol-chip">{health.type}</span>}{health?.udp && <span className="protocol-chip">UDP</span>}<ProxyHealthBadge health={health} testing={testing.has(key)} /></span>
        {!shadowed && switching === option && <span className="switch-overlay">{t('正在切换…')}</span>}
      </button>
    })}</div>
    {!options.length && <Empty text={t('没有匹配的出口')} />}
    {onEditCandidates && <div className="outlet-candidates-link"><button className="text-link" type="button" disabled={Boolean(switching)} onClick={onEditCandidates}><span aria-hidden="true">＋ </span>{t('新增出口候选')}<span aria-hidden="true"> →</span></button><small>{t('前往下方候选编辑区，修改后保存并重载。')}</small></div>}
    <p className="dialog-footnote">{t(selectable ? '选择 Selector 候选会即时生效。' : '这是自动策略组，候选仅供查看，不能手动选择。')} {t('延迟由网关 Mac 上的 mihomo 发起探测，只表示节点到检测地址的可达性。')}</p>
  </>
  return inline
    ? <section id={id} className="outlet-inline" aria-label={t('选择出口：{{title}}', { title })} onKeyDown={event => {
      if (event.key === 'Escape' && !switching) { event.stopPropagation(); onClose() }
    }}>{content}</section>
    : <dialog id={id} className="outlet-dialog" open aria-modal="true" aria-labelledby={titleID}>{content}</dialog>
}
