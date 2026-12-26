import type { ProxyGroup, ProxyHealthEntry } from './types'
import { t } from './i18n'

export function probeKey(node: { name: string; probe_id?: string }) {
  return node.probe_id || node.name
}

export type GroupMember = { name: string; key: string; selected: boolean; shadowed: boolean }

// Keep the controller's exact name for selection and its provider-scoped ID
// for tests. A selector always chooses the first occurrence of a given name.
export function groupMembers(group: ProxyGroup) {
  const keys = new Set<string>()
  const names = new Set<string>()
  const members: GroupMember[] = []
  for (const [index, name] of group.options.entries()) {
    const key = group.option_probe_ids?.[index] || name
    if (keys.has(key)) continue
    members.push({ name, key, shadowed: names.has(name), selected: key === (group.selected_probe_id || group.selected) })
    keys.add(key)
    names.add(name)
  }
  return members
}

export function healthLabel(health: ProxyHealthEntry | undefined, testing = false) {
  if (testing) return t('检测中…')
  if (!health) return t('未检测')
  if (health.status === 'available_on_demand') return t('按需连接')
  if (health.status === 'reachable') return health.delay_ms ? `${health.delay_ms} ms` : t('可达')
  if (health.status === 'timeout') return t('超时')
  if (health.status === 'unreachable') return t('不可达')
  if (health.status === 'error') return t('失败')
  if (health.status === 'not_applicable') return t('不适用')
  return t('未检测')
}

export function healthTone(health: ProxyHealthEntry | undefined, testing = false) {
  if (testing) return 'testing'
  if (!health) return 'untested'
  if (health.status === 'available_on_demand') return 'on-demand'
  if (health.status !== 'reachable') return health.status
  const delay = health.delay_ms ?? 0
  if (!delay || delay <= 250) return 'excellent'
  if (delay <= 650) return 'good'
  if (delay <= 1500) return 'slow'
  return 'very-slow'
}

export function testedAgo(value?: string) {
  if (!value) return t('尚未检测')
  const elapsed = Date.now() - Date.parse(value)
  if (!Number.isFinite(elapsed) || elapsed < 0) return t('刚刚检测')
  const minutes = Math.floor(elapsed / 60_000)
  if (minutes < 1) return t('刚刚检测')
  if (minutes < 60) return t('{{count}} 分钟前', { count: minutes })
  const hours = Math.floor(minutes / 60)
  if (hours < 24) return t('{{count}} 小时前', { count: hours })
  return t('{{count}} 天前', { count: Math.floor(hours / 24) })
}
