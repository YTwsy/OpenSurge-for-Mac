export const networkHashes = {
  none: '',
  control: '#gateway-control',
  bottom: '#gateway-control-bottom',
  tunStack: '#tun-stack',
} as const

export type NetworkNavigationTarget = keyof typeof networkHashes

// Used both after the network form loads and for navigation within that page.
export function focusNetworkTarget(hash: string) {
  const stack = hash === networkHashes.tunStack
  if (!stack && hash !== networkHashes.control && hash !== networkHashes.bottom) return false
  const target = document.getElementById(stack ? 'tun-stack' : 'gateway-control')
  if (!target) return false
  const details = stack && target.closest('details')
  if (details) details.open = true
  const reducedMotion = typeof window.matchMedia === 'function' && window.matchMedia('(prefers-reduced-motion: reduce)').matches
  const behavior = reducedMotion ? 'auto' : 'smooth'
  if (hash === networkHashes.bottom) {
    window.scrollTo?.({ top: document.documentElement.scrollHeight, behavior })
  } else {
    target.scrollIntoView?.({ behavior, block: 'center' })
  }
  // A locked stack still has readable status and next steps.
  const focus = target.querySelector<HTMLElement>('[role="combobox"]:enabled') ?? target
  if (!focus.matches(':disabled')) focus.focus({ preventScroll: true })
  return true
}
