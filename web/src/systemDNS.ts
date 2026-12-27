import { t } from './i18n'
import type { SystemDNSAdaptation } from './types'

export function systemDNSAction(item: SystemDNSAdaptation): string {
  switch (item.action) {
    case 'bound_captured': return item.field.startsWith('dns.nameserver[') && item.effective
      ? t('主 DNS 沿用接管前的 Mac DNS {{servers}}', { servers: item.effective })
      : t('已绑定接管前的 Mac 系统 DNS')
    case 'deferred_to_start': return t('当前省略此项，启动时尝试绑定原 Mac DNS')
    case 'temporary_bootstrap': return t('暂用显式上游解析节点，启动时优先绑定原 Mac DNS')
    case 'fallback_bootstrap': return t('原 Mac DNS 不可用，改用显式上游解析节点')
    case 'kept_explicit': return t('原 Mac DNS 不可用，仅保留显式上游')
    case 'engine_default': return t('原 Mac DNS 不可用，使用 mihomo 内置的 default-nameserver')
    case 'unavailable': return t('原 Mac DNS 不可用，已省略此项')
    case 'removed_fallback': return t('已移除仅含系统解析器的 fallback')
    case 'omitted': return t('已移除系统解析器，保留显式上游')
    default: return item.action
  }
}

export function systemDNSSummary(items: SystemDNSAdaptation[]): string {
  const counts = new Map<string, number>()
  for (const item of items) {
    const label = systemDNSAction(item)
    counts.set(label, (counts.get(label) ?? 0) + 1)
  }
  return Array.from(counts, ([label, count]) => t('{{action}}（{{count}} 项）', { action: label, count })).join(' · ')
}
