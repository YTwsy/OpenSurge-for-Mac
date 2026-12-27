import { isLANBrowser } from '../lanAccess'
import { useCallback, useEffect, useRef, useState } from 'react'
import { api } from '../api'
import { copyText } from '../desktop'
import { Empty, PageHeader, SectionTitle } from '../components/Common'
import type { OperationNotification } from '../components/OperationNotifications'
import { TailscaleCard } from '../components/TailscaleCard'
import { ProfileOverlayPanel } from '../components/ProfileOverlayPanel'
import { CustomDNSCard, DefaultUpstreamsWarning } from '../components/CustomDNSCard'
import type { CustomDNSDraft, DNSPreviewSource, Overview, ProfileOverlay, Source } from '../types'
import { t } from '../i18n'
import { systemDNSSummary } from '../systemDNS'

type SourceAction =
  | { kind: 'import-url' | 'import-file' | 'apply'; sourceID?: string }
  | { kind: 'refresh' | 'copy-path' | 'reveal' | 'export' | 'delete'; sourceID: string }
  | null

export function SourcesPage({ overview, onChanged, onNotify, onOpenNetwork, onDirtyChange, navigationRequest = 0 }: { overview: Overview | null; onChanged: () => void | Promise<void>; onNotify: (notification: OperationNotification) => void; onOpenNetwork: (target: 'none' | 'control') => void; onDirtyChange?: (dirty: boolean) => void; navigationRequest?: number }) {
  const [sources, setSources] = useState<Source[]>([])
  const [overlay, setOverlay] = useState<ProfileOverlay | null>(null)
  const [customDNS, setCustomDNS] = useState<CustomDNSDraft | null>(null)
  const [dnsLoadError, setDNSLoadError] = useState('')
  const [dnsDirty, setDNSDirty] = useState(false)
  const [revision, setRevision] = useState('')
  const [name, setName] = useState('')
  const [url, setURL] = useState('')
  const [loadError, setLoadError] = useState('')
  const [activeAction, setActiveAction] = useState<SourceAction>(null)
  const [pending, setPending] = useState<Source | null>(null)
  const [pendingDelete, setPendingDelete] = useState<Source | null>(null)
  const [deleteError, setDeleteError] = useState('')
  const deleteDialog = useRef<HTMLDialogElement>(null)
  const [fileDragActive, setFileDragActive] = useState(false)
  const fileDragDepth = useRef(0)
  const [customDNSFocus, setCustomDNSFocus] = useState(0)
  const [dnsTarget, setDNSTarget] = useState<DNSPreviewSource>()
  const openCustomDNS = ({ id, name, digest }: Source) => {
    setDNSTarget({ id, name, digest })
    window.history.replaceState({}, '', '/sources#custom-dns')
    setCustomDNSFocus(count => count + 1)
  }
  const returnToSource = () => {
    const card = document.getElementById('source-' + dnsTarget?.id)
    setDNSTarget(undefined)
    window.history.replaceState({}, '', '/sources')
    card?.scrollIntoView?.({ block: 'center' })
    card?.focus({ preventScroll: true })
  }
  const running = overview?.status.gateway === 'running'
  const busy = activeAction !== null
  const overlayNeedsApply = Boolean(overlay && !overlay.desired)
  const dnsNeedsApply = Boolean(customDNS && !customDNS.desired)
  const draftsNeedApply = overlayNeedsApply || dnsNeedsApply
  // A refreshed source can contain a newer, unselected version. Applying DNS
  // must not silently switch to that version; only reuse an exact current row.
  const currentSource = sources.find(source => source.applied || source.desired)

  const refresh = useCallback(async () => {
    try {
      const [response, profileOverlay, dns] = await Promise.all([
        api.sources(), api.profileOverlay(),
        api.customDNS().then(value => ({ value, error: '' }), cause => ({ value: null, error: cause instanceof Error ? cause.message : String(cause) })),
      ])
      setSources(response.sources ?? [])
      setOverlay(current => JSON.stringify(current) === JSON.stringify(profileOverlay) ? current : profileOverlay)
      if (dns.value) setCustomDNS(dns.value)
      setDNSLoadError(dns.error)
      setRevision(response.revision)
      setLoadError('')
    } catch (cause) {
      setLoadError(cause instanceof Error ? cause.message : String(cause))
    }
  }, [])

  useEffect(() => { void refresh() }, [refresh, overview?.status.gateway, overview?.revision])
  useEffect(() => { onDirtyChange?.(dnsDirty) }, [dnsDirty, onDirtyChange])
  useEffect(() => { if (pendingDelete) deleteDialog.current?.showModal() }, [pendingDelete])

  const dnsSaved = async (value: CustomDNSDraft) => {
    setCustomDNS(value)
    setDNSLoadError('')
    await refreshSourceList()
  }

  // A failed read after a successful save must not be reported as a failed save.
  const refreshSourceList = async () => {
    try {
      const response = await api.sources()
      setSources(response.sources ?? [])
      setRevision(response.revision)
      setLoadError('')
    } catch (cause) {
      setLoadError(cause instanceof Error ? cause.message : String(cause))
    }
  }

  const run = async (action: Exclude<SourceAction, null>, operation: () => Promise<unknown>, successMessage: string) => {
    setActiveAction(action)
    try {
      await operation()
      await refresh()
      onNotify({ tone: 'success', title: t(action.kind === 'refresh' ? '草稿已刷新' : '草稿已导入'), message: successMessage })
    } catch (cause) {
      onNotify({ tone: 'error', title: t('操作未完成'), message: cause instanceof Error ? cause.message : String(cause) })
    } finally {
      setActiveAction(null)
    }
  }

  const openApply = (source: Source) => {
    setPending(source)
  }

  const apply = async () => {
    if (!pending) return
    const selected = pending
    setActiveAction({ kind: 'apply', sourceID: selected.id })
    try {
      const applied = await api.applySource(selected.id, revision)
      setPending(null)
      const result = t(applied.applied ? '订阅已应用，网关已使用新的运行配置。' : '订阅已保存，将在下次启动网关时应用。')
      onNotify({ tone: 'success', title: t(applied.applied ? '应用并重载网关成功' : '已设为下次启动版本'), message: result })
      await Promise.all([refresh(), Promise.resolve(onChanged()).catch(cause => setLoadError(cause instanceof Error ? cause.message : String(cause)))])
    } catch (cause) {
      const failure = cause instanceof Error ? cause.message : String(cause)
      onNotify({ tone: 'error', title: t(running ? '应用并重载网关失败' : '配置应用失败'), message: failure })
    } finally {
      setActiveAction(null)
    }
  }

  const runFileAction = async (source: Source, kind: 'copy-path' | 'reveal' | 'export') => {
    setActiveAction({ kind, sourceID: source.id })
    try {
      if (kind === 'copy-path') {
        const location = await api.sourceSnapshotLocation(source.id)
        await copyText(location.path)
        onNotify({ tone: 'success', title: t('操作已确认'), message: t('{{name}} 的本地快照路径已复制。', { name: source.name }) })
      } else if (kind === 'reveal') {
        await api.revealSourceSnapshot(source.id)
        onNotify({ tone: 'success', title: t('操作已确认'), message: t('{{name}} 的本地快照已在 Finder 中选中。', { name: source.name }) })
      } else {
        const exported = await api.exportSourceSnapshot(source.id)
        onNotify({ tone: 'success', title: t('操作已确认'), message: t('{{name}} 已导出为可编辑副本，并在 Finder 中选中：{{path}}', { name: source.name, path: exported.display_path }) })
      }
    } catch (cause) {
      onNotify({ tone: 'error', title: t('操作未完成'), message: cause instanceof Error ? cause.message : String(cause) })
    } finally {
      setActiveAction(null)
    }
  }

  const closeDelete = () => {
    deleteDialog.current?.close()
    setPendingDelete(null)
    setDeleteError('')
  }

  const deleteSource = async () => {
    if (!pendingDelete || busy) return
    const selected = pendingDelete
    setActiveAction({ kind: 'delete', sourceID: selected.id })
    setDeleteError('')
    try {
      await api.deleteSource(selected.id, revision)
      setSources(current => current.filter(source => source.id !== selected.id))
      setPendingDelete(null)
      onNotify({ tone: 'success', title: t('来源已删除'), message: t('已删除来源“{{name}}”及其历史快照。', { name: selected.name }) })
      await refreshSourceList()
    } catch (cause) {
      // The modal stays open for retry; feedback outside it is obscured.
      setDeleteError(cause instanceof Error ? cause.message : String(cause))
    } finally {
      setActiveAction(null)
    }
  }

  const importLocalFile = (file: File) => {
    if (!/\.ya?ml$/i.test(file.name)) {
      onNotify({ tone: 'error', title: t('导入未完成'), message: t('只能导入 .yaml 或 .yml 文件。') })
      return
    }
    void run({ kind: 'import-file' }, () => api.importFile(file), t('{{name}} 已导入为草稿并完成结构校验。', { name: file.name }))
  }

  return <>
    <PageHeader eyebrow="SOURCES" title="代理与规则源" description="导入、校验、应用各自有明确状态；运行配置只会在完整校验成功后切换。" />
    {loadError && <div className="notice warn source-load-error" role="alert"><div><strong>{t('来源列表未能更新')}</strong><p>{loadError}</p></div><button type="button" disabled={busy} onClick={() => void refresh()}>{t('重试')}</button></div>}
    <TailscaleCard onChanged={onChanged} onNotify={onNotify} />
    <section className="section source-import-panel" aria-busy={activeAction?.kind === 'import-url' || activeAction?.kind === 'import-file'}>
      <SectionTitle title="添加配置来源" subtitle="导入只产生草稿，不会立即改变正在运行的 DHCP、DNS、TUN 或策略。" />
      <div className="source-import-grid">
        <article className="source-import-card">
          <div className="source-import-head"><span aria-hidden="true">↗</span><div><small>REMOTE PROFILE</small><h3>{t('HTTPS 订阅')}</h3></div></div>
          <label><span>{t('来源名称')}</span><input aria-label={t('来源名称')} placeholder={t('例如 Home')} value={name} onChange={event => setName(event.target.value)} /></label>
          <label><span>{t('订阅地址')}</span><input aria-label={t('HTTPS 订阅 URL')} placeholder="https://…" value={url} onChange={event => setURL(event.target.value)} /></label>
          <button className="primary source-action-button" type="button" disabled={busy || !url} onClick={() => void run({ kind: 'import-url' }, () => api.importURL(name, url), t('{{name}} 已导入为草稿并完成结构校验。', { name: name || t('HTTPS 来源') }))}>
            <ActionLabel active={activeAction?.kind === 'import-url'} idle="导入为草稿" pending="正在导入并校验…" />
          </button>
        </article>
        <article className="source-import-card local">
          <div className="source-import-head"><span aria-hidden="true">⇧</span><div><small>LOCAL PROFILE</small><h3>{t('本地 mihomo YAML')}</h3></div></div>
          <label
            className={`dropzone source-dropzone ${activeAction?.kind === 'import-file' ? 'busy' : ''} ${fileDragActive ? 'drag-active' : ''}`}
            aria-disabled={busy}
            onDragEnter={event => {
              event.preventDefault()
              // This zone imports DOM Files. Wails' global drag listeners would
              // override its drop effect because native path drops are disabled.
              event.stopPropagation()
              event.dataTransfer.dropEffect = busy ? 'none' : 'copy'
              if (busy) return
              fileDragDepth.current += 1
              setFileDragActive(true)
            }}
            onDragOver={event => {
              event.preventDefault()
              event.stopPropagation()
              event.dataTransfer.dropEffect = busy ? 'none' : 'copy'
            }}
            onDragLeave={event => {
              event.preventDefault()
              if (busy) return
              fileDragDepth.current = Math.max(0, fileDragDepth.current - 1)
              if (!fileDragDepth.current) setFileDragActive(false)
            }}
            onDrop={event => {
              event.preventDefault()
              fileDragDepth.current = 0
              setFileDragActive(false)
              if (busy) return
              const files = Array.from(event.dataTransfer.files)
              if (files.length !== 1) {
                onNotify({ tone: 'error', title: t('导入未完成'), message: t('一次只能拖入一个 YAML 文件。') })
                return
              }
              importLocalFile(files[0])
            }}
          >
            <span className="dropzone-icon" aria-hidden="true">＋</span>
            <strong>{t(activeAction?.kind === 'import-file' ? '正在读取并校验…' : fileDragActive ? '松开即可导入' : '选择或拖入 YAML')}</strong>
            <small>{t('.yaml / .yml · 仅创建草稿')}</small>
            <input aria-label={t('本地 mihomo YAML')} type="file" accept=".yaml,.yml,text/yaml" disabled={busy} onChange={event => {
              const file = event.target.files?.[0]
              if (file) importLocalFile(file)
              event.currentTarget.value = ''
            }} />
          </label>
          <p className="source-guard-note"><span aria-hidden="true">⌁</span>{t('DNS、TUN、Controller 与 LAN binding 始终由 OpenSurge 管理。')}</p>
        </article>
      </div>
    </section>
    <section className="section source-library">
      <SectionTitle title="已导入快照" subtitle="刷新只产生新草稿；应用到运行中的网关需要再次完整校验。" />
      {sources.length ? <div className="source-grid">{sources.map(source => {
        const versions = source.versions ?? []
        const inventory = source.effective_inventory ?? source.inventory
        const proxyGroups = inventory?.proxy_groups ?? []
        const proxyProviders = inventory?.proxy_providers ?? []
        const diff = source.diff
        const origin = source.origin ?? ''
        const previousApplied = versions.some(version => version.applied)
        const inUse = source.desired || source.applied || versions.some(version => version.desired || version.applied)
        const changed = diff?.previous_digest && diff.previous_digest !== source.digest
		const overlayCompatible = source.overlay_compatible !== false
		const sourceNeedsDrafts = (source.applied || source.desired) && draftsNeedApply
		const state = t(sourceNeedsDrafts ? dnsNeedsApply ? overlayNeedsApply ? '附加配置与 DNS 待应用' : '自定义 DNS 待应用' : '附加配置待应用' : source.applied ? '运行版本' : source.desired ? running ? '待重载' : '下次启动版本' : previousApplied ? '新草稿' : source.valid && overlayCompatible ? '结构有效' : '存在冲突')
		const action = t(sourceNeedsDrafts ? dnsNeedsApply ? running ? '应用配置与 DNS 并重载' : '保存配置与 DNS 到下次启动' : running ? '应用附加配置并重载' : '保存附加配置到下次启动' : source.applied ? '已运行' : source.desired ? running ? '应用并重载网关' : '等待下次启动' : running ? '校验、应用并重载' : '设为下次启动版本')
        const refreshing = activeAction?.kind === 'refresh' && activeAction.sourceID === source.id
        const copyingPath = activeAction?.kind === 'copy-path' && activeAction.sourceID === source.id
        const revealing = activeAction?.kind === 'reveal' && activeAction.sourceID === source.id
        const exporting = activeAction?.kind === 'export' && activeAction.sourceID === source.id
        return <article className="source-card" key={source.id} id={'source-' + source.id} tabIndex={-1}>
          <div className="source-head"><div><small>{source.kind}</small><h3>{source.name}</h3></div><span className={sourceNeedsDrafts ? 'pill' : source.applied ? 'pill ok' : source.desired ? 'pill' : source.valid && overlayCompatible ? 'pill ok' : 'pill bad'}>{state}</span></div>
          <p className="source-origin" title={origin}><span aria-hidden="true">⌁</span>{origin}</p>
          {!isLANBrowser() && source.snapshot_display_path && <div className="source-location">
            <span className="source-location-icon" aria-hidden="true">▤</span>
            <div className="source-location-copy">
              <small>{t('本地快照')}</small>
              <code title={source.snapshot_display_path} dir="ltr">{source.snapshot_display_path}</code>
              <span>{t('OpenSurge 管理 · 请勿直接编辑')}</span>
            </div>
            <div className="source-location-actions" aria-label={t('{{name}} 本地快照操作', { name: source.name })}>
              <button type="button" disabled={busy} aria-label={t('复制 {{name}} 本地快照路径', { name: source.name })} onClick={() => void runFileAction(source, 'copy-path')}><ActionLabel active={copyingPath} idle="复制路径" pending="复制中…" /></button>
              <button type="button" disabled={busy} aria-label={t('在 Finder 中显示 {{name}} 本地快照', { name: source.name })} onClick={() => void runFileAction(source, 'reveal')}><ActionLabel active={revealing} idle="Finder 中显示" pending="正在打开…" /></button>
              <button type="button" disabled={busy} aria-label={t('导出 {{name}} 可编辑副本', { name: source.name })} onClick={() => void runFileAction(source, 'export')}><ActionLabel active={exporting} idle="导出副本" pending="正在导出…" /></button>
            </div>
          </div>}
          <div className="source-inventory">
            <SourceMetric value={proxyGroups.length} label="策略组" />
            <SourceMetric value={proxyProviders.length} label="Provider" />
            <SourceMetric value={inventory?.rule_count ?? 0} label="规则" />
            <SourceMetric value={versions.length + 1} label="版本" />
          </div>
		  {changed && <div className="source-diff"><strong>{t('本次变化')}</strong><span>proxy +{diff?.proxies_added?.length ?? 0}/-{diff?.proxies_removed?.length ?? 0}</span><span>group +{diff?.groups_added?.length ?? 0}/-{diff?.groups_removed?.length ?? 0}</span><span>rules {(diff?.rule_count_delta ?? 0) >= 0 ? '+' : ''}{diff?.rule_count_delta ?? 0}</span></div>}
		  <div className={`source-validation ${source.valid ? 'valid' : 'invalid'}`}><span aria-hidden="true">{source.valid ? '✓' : '!'}</span><div><strong>{t(source.valid ? '结构校验通过' : '结构校验失败')}</strong><small>{source.validation || t(source.valid ? '可以进入完整候选配置校验' : '请修正来源后重新导入')}</small></div></div>
          <SourceCompatibility source={source} onResolveDNS={() => openCustomDNS(source)} />
		  {versions.length > 0 && <small className="source-history">{t('历史：')}{versions.slice(-3).map(version => `${version.digest.slice(0, 8)}${version.applied ? ` (${t('运行')})` : version.desired ? ` (${t('待应用')})` : ''}`).join(' · ')}</small>}
		  <div className="source-actions">
			<button className="danger" type="button" disabled={busy || inUse || !revision} aria-label={t('删除来源 {{name}}', { name: source.name })} onClick={() => { setPending(null); setPendingDelete(source); setDeleteError('') }}>{t('删除来源')}</button>
			{origin.startsWith('https://') && <button type="button" disabled={busy} onClick={() => void run({ kind: 'refresh', sourceID: source.id }, () => api.refreshSource(source.id), t('{{name}} 已刷新；新内容已保存为草稿。', { name: source.name }))}><ActionLabel active={refreshing} idle="刷新草稿" pending="正在刷新…" /></button>}
			<button className="primary" type="button" disabled={busy || dnsDirty || Boolean(dnsLoadError) || !customDNS || !revision || !source.valid || !overlayCompatible || (source.applied && !sourceNeedsDrafts) || (source.desired && !running && !sourceNeedsDrafts)} onClick={() => openApply(source)}>{action}</button>
            {dnsDirty && <small>{t('请先保存自定义 DNS 草稿，再应用配置。')}</small>}
          </div>
          {inUse && <small className="source-delete-hint">{t('此来源或历史版本正在使用，请先应用其他来源再删除。')}</small>}
        </article>
      })}</div> : <Empty text={t('尚未导入任何来源')} />}
    </section>
    <ProfileOverlayPanel onNotify={onNotify} overlay={overlay} sources={sources} onSaved={async saved => { setOverlay(saved); await refreshSourceList() }} />
    <CustomDNSCard onNotify={onNotify} saved={customDNS} onSaved={dnsSaved} running={running} navigationRequest={navigationRequest + customDNSFocus} loadError={dnsLoadError}
      previewSource={dnsTarget} onReturnToSource={returnToSource}
      previewSourceStale={Boolean(dnsTarget && !sources.some(source => source.id === dnsTarget.id && source.digest === dnsTarget.digest))}
      onDirtyChange={setDNSDirty} applying={busy || Boolean(pending)}
      onOpenNetwork={() => onOpenNetwork('control')} onCheckNetwork={() => onOpenNetwork('none')}
      applyDisabled={Boolean(dnsLoadError) || !revision || !currentSource?.valid || currentSource.overlay_compatible === false}
      onApply={currentSource && (dnsNeedsApply || (customDNS?.document.enabled && running && currentSource.desired && !currentSource.applied)) ? () => openApply(currentSource) : undefined} />
    {pending && <dialog className="reload-dialog" open aria-modal="true" aria-labelledby="source-apply-title">
	  <h2 id="source-apply-title">{t(running ? customDNS?.document.enabled || dnsNeedsApply ? '应用来源、附加配置与自定义 DNS 并重载网关？' : overlay?.document.enabled ? '应用来源与附加配置并重载网关？' : '应用订阅并重载网关？' : '设为下次启动版本？')}</h2>
	  <p>{t('本次选择的来源为「{{name}}」。', { name: pending.name })}</p>
          {customDNS?.document.enabled && customDNS.document.mode === 'replace' && <p className="notice warn">{t('完全替代对所有订阅生效，切换或刷新订阅后仍将使用自定义 DNS。')}</p>}
          {customDNS?.document.enabled && customDNS.uses_default_upstreams && <DefaultUpstreamsWarning />}
          {(customDNS?.document.enabled || dnsNeedsApply) && <p>{t('本次会组合所选来源、已保存的全局附加配置和自定义 DNS 草稿；校验失败时保留现有配置。')}</p>}
	  <p>{t(running ? overlay?.document.enabled ? 'OpenSurge 会组合订阅、全局附加配置和网关规则，验证完整候选配置后再短暂重启 DHCP/DNS、mihomo、PF 与 IPv4 forwarding。只有重载成功后才会标记为运行版本。' : 'OpenSurge 会验证完整候选配置后再短暂重启 DHCP/DNS、mihomo、PF 与 IPv4 forwarding。只有重载成功后才会标记为运行版本。' : overlay?.document.enabled ? '当前网关未运行。来源与全局附加配置的组合结果会保存为 desired 配置，并在下次启动成功后成为运行版本。' : '当前网关未运行。来源会保存为 desired 配置，并在下次启动成功后成为运行版本。')}</p>
	  {running && <ul><li>{t('当前连接会中断并重新建立。')}</li><li>{t('验证失败不会停止现有网关。')}</li><li>{t('重载失败会恢复旧配置，并尽力恢复原网关。')}</li></ul>}
	  <div className="dialog-actions"><button type="button" disabled={busy} onClick={() => setPending(null)}>{t('取消')}</button><button className="primary" type="button" autoFocus disabled={busy || dnsDirty || Boolean(dnsLoadError)} onClick={() => void apply()}><ActionLabel active={activeAction?.kind === 'apply'} idle={running ? '确认应用并重载' : '确认设为下次启动版本'} pending="正在验证并应用…" /></button></div>
    </dialog>}
    {pendingDelete && <dialog ref={deleteDialog} className="reload-dialog source-delete-dialog" aria-labelledby="source-delete-title" onCancel={event => { event.preventDefault(); if (!busy) closeDelete() }}>
      <h2 id="source-delete-title">{t('删除来源“{{name}}”？', { name: pendingDelete.name })}</h2>
      <p>{t('将删除此来源的列表记录、全部历史快照及保存的订阅地址。需要时可重新导入。')}</p>
      <p>{t('原始 YAML 文件、已导出的副本和全局附加配置会保留，当前网关不会重载。')}</p>
      {deleteError && <div className="notice warn" role="alert">{deleteError}</div>}
      <div className="dialog-actions">
        <button type="button" autoFocus disabled={busy} onClick={closeDelete}>{t('取消')}</button>
        <button className="danger" type="button" disabled={busy} onClick={() => void deleteSource()}><ActionLabel active={activeAction?.kind === 'delete'} idle="确认删除来源" pending="正在删除…" /></button>
      </div>
    </dialog>}
  </>
}

function SourceCompatibility({ source, onResolveDNS }: { source: Source; onResolveDNS: () => void }) {
  const compatible = source.overlay_compatible !== false
  // Older services only return the diagnostic text.
  const dnsConflict = !compatible && (source.dns_conflict ?? source.overlay_validation?.startsWith('local_system_dns'))
  return <div className={`source-validation ${compatible ? 'valid' : 'invalid'} overlay`}>
    <span aria-hidden="true">{compatible ? '✓' : '!'}</span>
    {dnsConflict ? <div>
      <strong>{t('DNS 配置冲突')}</strong>
      <small>{t('此来源的 DNS 无法与当前设置一起使用。请检查冲突字段，或在自定义 DNS 中指定可用的上游。')}</small>
      {source.overlay_validation && <details><summary>{t('查看 DNS 冲突详情')}</summary><small>{source.overlay_validation}</small></details>}
      <button type="button" className="text-button source-jump-link" onClick={onResolveDNS}>{t('前往自定义 DNS 处理')}</button>
    </div> : <div>
      <strong>{t(compatible ? '附加配置兼容' : '附加配置冲突')}</strong>
      <small>{source.overlay_validation || t(compatible ? '当前来源可与附加配置组合' : '等待附加配置检查')}</small>
      {compatible && source.system_dns_adaptations && source.system_dns_adaptations.length > 0 && <small className="source-dns-note">{systemDNSSummary(source.system_dns_adaptations)}</small>}
    </div>}
  </div>
}

function SourceMetric({ value, label }: { value: number; label: string }) {
  return <span><strong>{value}</strong><small>{t(label)}</small></span>
}

function ActionLabel({ active, idle, pending }: { active: boolean; idle: string; pending: string }) {
  return <>{active && <span className="button-spinner" aria-hidden="true" />}{t(active ? pending : idle)}</>
}
