import { useCallback, useEffect, useMemo, useState, type FormEvent } from 'react'
import { Field, Modal, useFeedback } from '../components/Feedback'
import {
  downloadWithToken, getAppleStatus, getSettings, listEvents, listIOSDevices, listIOSVariants, listVariants,
  registerDevicesBatch, registerDeviceToApple, renameIOSDevice, runBackup, translateApiMessage, updateSettings, type AppleStatus,
} from '../lib/api'
import { eventTypeLabel, formatDateTime, formatShortDate, joinClasses, platformLabel } from '../lib/format'
import { navigate } from '../lib/router'
import { SigningPanel } from './Signing'
import type { EventItem, IOSDevice, IOSVariantOption, SystemSettings, VariantOption } from '../types'

export type DeviceSettingsView = 'devices' | 'records' | 'settings' | 'signing'
const VIEWS: [DeviceSettingsView, string][] = [['devices', 'iOS 设备'], ['records', '分发记录'], ['settings', '系统设置'], ['signing', '签名']]
const EVENT_TYPES = ['visit', 'click', 'download', 'install', 'bind', 'upload', 'resign', 'resign_failed']
const resigningNote = (n?: number) => (n ? `正在后台重签 ${n} 个 iOS 版本，结果见「分发记录」。` : '')
const STAT_META = [['visit', '访问'], ['click', '点击'], ['download', '下载'], ['upload', '上传']] as const
const EMPTY_SETTINGS = {
  organization: '', primaryDomain: '', downloadDomain: '', uploadDomain: '', storageType: 'local' as 'local' | 's3',
  s3Endpoint: '', s3Bucket: '', s3AccessKey: '', s3SecretKey: '', s3PublicURL: '',
  appleKeyID: '', appleIssuerID: '', appleTeamID: '', applePrivateKey: '',
  backupEnabled: false, backupHours: '24', backupKeep: '7',
}
type BackupStatus = Pick<SystemSettings, 'last_backup_at' | 'last_backup_key' | 'last_backup_error'>

export function DeviceSettingsPage({ view }: { view: DeviceSettingsView }) {
  return (
    <>
      <div className="page-head page-head--devices">
        <h1 className="page-title">{VIEWS.find(([k]) => k === view)?.[1]}</h1>
        <div className="seg" role="tablist" aria-label="切换页面">
          {VIEWS.map(([k, label]) => <button key={k} type="button" role="tab" className={joinClasses('seg-btn', view === k && 'seg-btn--on')} onClick={() => navigate(`/${k}`)}>{label}</button>)}
        </div>
      </div>
      {view === 'devices' ? <DevicesPanel /> : view === 'records' ? <RecordsPanel /> : view === 'signing' ? <SigningPanel /> : <SettingsPanel />}
    </>
  )
}

function DevicesPanel() {
  const { notify } = useFeedback()
  const [devices, setDevices] = useState<IOSDevice[]>([])
  const [total, setTotal] = useState(0)
  const [variants, setVariants] = useState<IOSVariantOption[]>([])
  const [query, setQuery] = useState('')
  const [variantFilter, setVariantFilter] = useState('')
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [notice, setNotice] = useState('')
  const [renaming, setRenaming] = useState<IOSDevice | null>(null)
  const [name, setName] = useState('')
  const [renameError, setRenameError] = useState('')

  useEffect(() => { listIOSVariants().then(setVariants).catch(() => setVariants([])) }, [])
  const load = useCallback(async () => {
    setLoading(true); setError('')
    try {
      const data = await listIOSDevices({ q: query.trim(), variantID: variantFilter })
      const items = data.items || []
      setDevices(items); setTotal(data.total || 0)
      setSelected((cur) => { const ok = new Set(items.filter((d) => !d.apple_registered).map((d) => d.id)); return new Set([...cur].filter((id) => ok.has(id))) })
    } catch (e) { setError(e instanceof Error ? e.message : '加载失败') } finally { setLoading(false) }
  }, [query, variantFilter])
  useEffect(() => { const t = window.setTimeout(() => void load(), query ? 260 : 0); return () => window.clearTimeout(t) }, [load, query])

  const variantNames = useMemo(() => new Map(variants.map((v) => [v.id, v.display_name && v.display_name !== v.product_name ? `${v.product_name} · ${v.display_name}` : v.product_name])), [variants])
  const selectable = devices.filter((d) => !d.apple_registered)
  const allSelected = selectable.length > 0 && selectable.every((d) => selected.has(d.id))
  const toggle = (id: string) => setSelected((cur) => { const n = new Set(cur); n.has(id) ? n.delete(id) : n.add(id); return n })

  async function registerOne(d: IOSDevice) {
    setBusy(true)
    try {
      const r = await registerDeviceToApple(d.id)
      setDevices((cur) => cur.map((x) => (x.id === d.id ? { ...x, apple_registered: true } : x)))
      setSelected((cur) => { const n = new Set(cur); n.delete(d.id); return n })
      notify(r.resigning ? `已登记 ${d.device_name || d.udid}。${resigningNote(r.resigning)}` : `已登记 ${d.device_name || d.udid}`, 'success')
    } catch (e) { notify(e instanceof Error ? e.message : '登记失败', 'danger') } finally { setBusy(false) }
  }
  async function registerSelected() {
    const ids = [...selected]; if (!ids.length) return
    setBusy(true); setNotice('')
    try {
      const r = await registerDevicesBatch(ids)
      const failed = r.results.filter((x) => !x.success).map((x) => x.device_id)
      setSelected(new Set(failed))
      setNotice(`成功 ${r.success_count} 台，失败 ${r.fail_count} 台。${failed.length ? '失败项已保留勾选，可一键重试。' : ''}${resigningNote(r.resigning)}`)
      notify(failed.length ? `${r.fail_count} 台登记失败，可重试` : '批量登记完成', failed.length ? 'danger' : 'success')
      await load()
    } catch (e) { notify(e instanceof Error ? e.message : '批量登记失败', 'danger') } finally { setBusy(false) }
  }
  async function saveName(e: FormEvent) {
    e.preventDefault(); if (!renaming || busy) return
    const next = name.trim()
    if (!next || [...next].length > 128) { setRenameError('设备名称须为 1 至 128 个字符'); return }
    setBusy(true); setRenameError('')
    try {
      const u = await renameIOSDevice(renaming.id, next)
      setDevices((cur) => cur.map((x) => (x.id === renaming.id ? { ...x, ...u } : x)))
      setRenaming(null); notify('设备名称已更新', 'success'); if (query.trim()) await load()
    } catch (err) { setRenameError(err instanceof Error ? err.message : '设备名称保存失败') } finally { setBusy(false) }
  }

  return (
    <>
      <div className="toolbar toolbar--spread">
        <div className="toolbar-group">
          <input className="input search" type="search" value={query} onChange={(e) => setQuery(e.target.value)} placeholder="搜索设备或 UDID" aria-label="搜索设备" />
          <select className="input input--compact" value={variantFilter} onChange={(e) => setVariantFilter(e.target.value)} aria-label="按变体筛选">
            <option value="">全部变体</option>
            {variants.map((v) => <option key={v.id} value={v.id}>{variantNames.get(v.id)}</option>)}
          </select>
        </div>
        <div className="toolbar-group">
          <button type="button" className="btn btn--soft" onClick={async () => { try { await downloadWithToken(`/admin/exports/ios_devices.csv${variantFilter ? `?variant_id=${encodeURIComponent(variantFilter)}` : ''}`, 'ios_devices.csv'); notify('CSV 已导出', 'success') } catch (e) { notify(e instanceof Error ? e.message : '导出失败', 'danger') } }}>导出 CSV</button>
          <button type="button" className="btn btn--primary" disabled={!selected.size || busy} onClick={registerSelected}>{selected.size ? `批量登记 Apple (${selected.size})` : '批量登记 Apple'}</button>
        </div>
      </div>
      {notice ? <p className="notice-line" role="status">{notice}</p> : null}
      {error ? <p className="form-error">{error}</p> : null}
      <div className="list-head"><label className="check-line check-line--compact"><input type="checkbox" checked={allSelected} onChange={() => setSelected(allSelected ? new Set() : new Set(selectable.map((d) => d.id)))} disabled={!selectable.length} /><span>全选待登记 · {selectable.length} 台待登记 / 共 {total} 台</span></label></div>
      {loading ? <p className="empty-line">正在加载设备…</p> : devices.length === 0 ? <p className="empty-line">没有匹配的设备。</p> : (
        <div className="device-list">
          {devices.map((d) => (
            <div className="device-row" key={d.id}>
              <div className="device-left">
                <input type="checkbox" checked={selected.has(d.id)} disabled={d.apple_registered} onChange={() => toggle(d.id)} aria-label={d.device_name || d.udid} />
                <div><span className="device-name">{d.device_name || '未命名设备'}</span><span className="device-udid">{d.udid} · {d.os_version || d.model || 'iOS'}</span></div>
              </div>
              <div className="device-right">
                <span className={joinClasses('state-text', d.apple_registered ? 'state-text--on' : 'state-text--wait')}>{d.apple_registered ? '已登记' : '待登记'}</span>
                <span className="device-date">{formatShortDate(d.apple_registered_at || d.created_at)}</span>
                <button type="button" className="btn btn--soft btn--small" disabled={busy} onClick={() => { setName(d.device_name); setRenameError(''); setRenaming(d) }}>重命名</button>
                {!d.apple_registered ? <button type="button" className="btn btn--soft btn--small" disabled={busy} onClick={() => registerOne(d)}>登记 Apple</button> : null}
              </div>
            </div>
          ))}
        </div>
      )}
      {renaming ? (
        <Modal title="重命名设备" onClose={() => { if (!busy) setRenaming(null) }}>
          <form className="form-stack" onSubmit={saveName}>
            <Field label="Fenfa 中的设备名称"><input className="input" value={name} onChange={(e) => setName(e.target.value)} autoFocus required disabled={busy} /></Field>
            {renameError ? <p className="form-error" role="alert">{renameError}</p> : null}
            <div className="modal-actions">
              <button type="button" className="btn btn--soft" disabled={busy} onClick={() => setRenaming(null)}>取消</button>
              <button type="submit" className="btn btn--primary" disabled={busy || !name.trim()}>{busy ? '正在保存…' : '保存'}</button>
            </div>
          </form>
        </Modal>
      ) : null}
    </>
  )
}

function RecordsPanel() {
  const { notify } = useFeedback()
  const [variants, setVariants] = useState<VariantOption[]>([])
  const [f, setF] = useState({ type: '', variantID: '', from: '', to: '' })
  const [events, setEvents] = useState<EventItem[]>([])
  const [total, setTotal] = useState(0)
  const [stats, setStats] = useState<Record<string, number>>({ visit: 0, click: 0, download: 0, upload: 0 })
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')

  useEffect(() => {
    listVariants().then(setVariants).catch(() => setVariants([]))
    Promise.all(STAT_META.map(([k]) => listEvents({ type: k, limit: 1 }))).then((res) => setStats(Object.fromEntries(STAT_META.map(([k], i) => [k, res[i].total || 0])))).catch(() => undefined)
  }, [])
  useEffect(() => {
    setLoading(true); setError('')
    listEvents({ type: f.type || undefined, variantID: f.variantID || undefined, from: f.from || undefined, to: f.to || undefined, limit: 200 })
      .then((d) => { setEvents(d.items || []); setTotal(d.total || 0) }).catch((e: unknown) => setError(e instanceof Error ? e.message : '加载失败')).finally(() => setLoading(false))
  }, [f])

  const variantNames = useMemo(() => new Map(variants.map((v) => [v.id, `${v.product_name} · ${[platformLabel(v.platform), v.arch, v.installer_type ? `.${v.installer_type}` : ''].filter(Boolean).join(' ')}`])), [variants])
  async function exportCSV() {
    const q = new URLSearchParams()
    if (f.type) q.set('type', f.type); if (f.variantID) q.set('variant_id', f.variantID); if (f.from) q.set('from', f.from); if (f.to) q.set('to', f.to)
    try { await downloadWithToken(`/admin/exports/events.csv?${q}`, 'events.csv'); notify('CSV 已导出', 'success') } catch (e) { notify(e instanceof Error ? e.message : '导出失败', 'danger') }
  }

  return (
    <>
      <div className="stat-grid">{STAT_META.map(([k, label]) => <div className="stat-cell" key={k}><span className="stat-value">{stats[k] || 0}</span><span className="stat-label">{label}</span></div>)}</div>
      <div className="toolbar toolbar--spread">
        <div className="toolbar-group toolbar-group--wrap">
          <select className="input input--compact" value={f.type} onChange={(e) => setF({ ...f, type: e.target.value })} aria-label="筛选事件类型"><option value="">全部类型</option>{EVENT_TYPES.map((t) => <option key={t} value={t}>{eventTypeLabel(t)}</option>)}</select>
          <select className="input input--compact" value={f.variantID} onChange={(e) => setF({ ...f, variantID: e.target.value })} aria-label="筛选变体"><option value="">全部变体</option>{variants.map((v) => <option key={v.id} value={v.id}>{variantNames.get(v.id)}</option>)}</select>
          <input className="input input--compact" type="date" value={f.from} onChange={(e) => setF({ ...f, from: e.target.value })} aria-label="开始日期" />
          <input className="input input--compact" type="date" value={f.to} onChange={(e) => setF({ ...f, to: e.target.value })} aria-label="结束日期" />
        </div>
        <button type="button" className="btn btn--soft" onClick={exportCSV}>导出 CSV</button>
      </div>
      {error ? <p className="form-error">{error}</p> : null}
      {loading ? <p className="empty-line">正在加载记录…</p> : events.length === 0 ? <p className="empty-line">没有匹配的分发记录。</p> : (
        <>
          <p className="list-summary">共 {total} 条记录，显示最近 {events.length} 条</p>
          <div className="event-list">
            {events.map((ev, i) => (
              <div className="event-row" key={`${ev.ts}-${ev.release_id}-${i}`}>
                <span className="event-time">{formatDateTime(ev.ts)}</span>
                <span className={joinClasses('event-type', `event-type--${ev.type}`)}>{eventTypeLabel(ev.type)}</span>
                <span className="event-target">{variantNames.get(ev.variant_id) || ev.variant_id || ev.release_id || '—'}</span>
                <span className="event-ip">{ev.ip || '—'}</span>
                {ev.type === 'resign_failed'
                  ? <span className="event-ua" title={ev.extra}>{ev.extra}</span>
                  : <span className="event-ua" title={ev.ua}>{ev.ua || '—'}</span>}
              </div>
            ))}
          </div>
        </>
      )}
    </>
  )
}

function SettingsPanel() {
  const { notify } = useFeedback()
  const [f, setF] = useState(EMPTY_SETTINGS)
  const [flags, setFlags] = useState({ s3Configured: false, s3AccessKeySet: false, applePrivateKeySet: false })
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [saveMessage, setSaveMessage] = useState('')
  const [appleStatus, setAppleStatus] = useState<AppleStatus | null>(null)
  const [testingApple, setTestingApple] = useState(false)
  const [backup, setBackup] = useState<BackupStatus>({})
  const [backingUp, setBackingUp] = useState(false)
  const set = <K extends keyof typeof EMPTY_SETTINGS>(k: K, v: (typeof EMPTY_SETTINGS)[K]) => setF((c) => ({ ...c, [k]: v }))
  const pickBackup = (s: SystemSettings) => setBackup({ last_backup_at: s.last_backup_at, last_backup_key: s.last_backup_key, last_backup_error: s.last_backup_error })

  useEffect(() => {
    getSettings().then((s) => {
      setF({
        ...EMPTY_SETTINGS, organization: s.organization || '', primaryDomain: s.primary_domain || '', downloadDomain: s.secondary_domains?.[0] || '',
        uploadDomain: s.upload_domain || '', storageType: s.storage_type === 's3' ? 's3' : 'local', s3Endpoint: s.s3_endpoint || '',
        s3Bucket: s.s3_bucket || '', s3PublicURL: s.s3_public_url || '', appleKeyID: s.apple_key_id || '', appleIssuerID: s.apple_issuer_id || '', appleTeamID: s.apple_team_id || '',
        backupEnabled: s.backup_enabled, backupHours: String(s.backup_interval_hours), backupKeep: String(s.backup_keep),
      })
      setFlags({ s3Configured: s.s3_configured, s3AccessKeySet: s.s3_access_key_set, applePrivateKeySet: s.apple_private_key_set })
      pickBackup(s)
    }).catch((e: unknown) => setError(e instanceof Error ? e.message : '加载设置失败')).finally(() => setLoading(false))
  }, [])

  async function save(e: FormEvent) {
    e.preventDefault()
    if (!f.organization.trim() || !f.primaryDomain.trim()) { setError('组织名称与主域名不能为空'); return }
    const hours = Number(f.backupHours), keep = Number(f.backupKeep)
    if (!Number.isInteger(hours) || hours < 1 || hours > 168) { setError('备份间隔须为 1 至 168 小时'); return }
    if (!Number.isInteger(keep) || keep < 1 || keep > 365) { setError('保留份数须为 1 至 365'); return }
    setSaving(true); setError(''); setSaveMessage('')
    const payload: Record<string, unknown> = {
      organization: f.organization.trim(), primary_domain: f.primaryDomain.trim(),
      secondary_domains: f.downloadDomain.trim() ? [f.downloadDomain.trim()] : [],
      storage_type: f.storageType, upload_domain: f.uploadDomain.trim(), s3_endpoint: f.s3Endpoint.trim(), s3_bucket: f.s3Bucket.trim(), s3_public_url: f.s3PublicURL.trim(),
      backup_enabled: f.backupEnabled, backup_interval_hours: hours, backup_keep: keep,
    }
    for (const [k, w] of [['s3AccessKey', 's3_access_key'], ['s3SecretKey', 's3_secret_key'], ['appleKeyID', 'apple_key_id'], ['appleIssuerID', 'apple_issuer_id'], ['appleTeamID', 'apple_team_id'], ['applePrivateKey', 'apple_private_key']] as const) {
      const v = String(f[k]).trim(); if (v) payload[w] = v
    }
    try {
      const u = await updateSettings(payload)
      setFlags({ s3Configured: u.s3_configured, s3AccessKeySet: u.s3_access_key_set, applePrivateKeySet: u.apple_private_key_set })
      setF((c) => ({ ...c, s3AccessKey: '', s3SecretKey: '', applePrivateKey: '' }))
      setSaveMessage('已保存'); notify('设置已保存', 'success')
    } catch (err) { setError(err instanceof Error ? err.message : '保存失败') } finally { setSaving(false) }
  }
  async function testApple() {
    setTestingApple(true); setAppleStatus(null)
    try { const s = await getAppleStatus(); setAppleStatus({ ...s, message: s.connected ? 'Apple API 已连通' : translateApiMessage(s.message) }) }
    catch (e) { setAppleStatus({ configured: false, connected: false, message: e instanceof Error ? e.message : '连接测试失败' }) } finally { setTestingApple(false) }
  }
  async function backupNow() {
    setBackingUp(true)
    try { const r = await runBackup(); notify(`备份已上传：${r.key}`, 'success') }
    catch (e) { notify(e instanceof Error ? e.message : '备份失败', 'danger') }
    finally { setBackingUp(false); getSettings().then(pickBackup).catch(() => undefined) }
  }

  if (loading) return <p className="empty-line">正在加载设置…</p>
  return (
    <form className="settings-form" onSubmit={save}>
      <div className="settings-grid">
        <section className="settings-sec">
          <h2 className="sec-title">域名与组织</h2>
          {([['组织名称', 'organization', ''], ['主域名', 'primaryDomain', 'https://dist.example.com'], ['分发下载域名', 'downloadDomain', '留空则使用主域名'], ['上传直连域名', 'uploadDomain', 'https://up.example.com']] as const).map(([l, k, ph]) => (
            <Field key={k} label={l}><input className="input" value={f[k]} onChange={(e) => set(k, e.target.value)} placeholder={ph || undefined} /></Field>
          ))}
        </section>
        <section className="settings-sec">
          <h2 className="sec-title">对象存储 (S3 / R2)</h2>
          <div className="seg seg--start" role="tablist" aria-label="存储类型">
            {(['local', 's3'] as const).map((st) => <button key={st} type="button" role="tab" className={joinClasses('seg-btn', f.storageType === st && 'seg-btn--on')} onClick={() => set('storageType', st)}>{st === 'local' ? 'Local' : 'S3 / R2'}</button>)}
          </div>
          <Field label="Endpoint"><input className="input" value={f.s3Endpoint} onChange={(e) => set('s3Endpoint', e.target.value)} placeholder="https://r2.cloudflarestorage.com" /></Field>
          <Field label="Bucket"><input className="input" value={f.s3Bucket} onChange={(e) => set('s3Bucket', e.target.value)} placeholder="fenfa-releases" /></Field>
          <div className="field-row">
            <Field label="Access Key ID"><input className="input" value={f.s3AccessKey} onChange={(e) => set('s3AccessKey', e.target.value)} placeholder={flags.s3AccessKeySet ? '已配置，留空保持不变' : 'Access Key ID'} /></Field>
            <Field label="Secret Access Key"><input className="input" type="password" value={f.s3SecretKey} onChange={(e) => set('s3SecretKey', e.target.value)} placeholder={flags.s3Configured ? '已配置，留空保持不变' : 'Secret Access Key'} autoComplete="new-password" /></Field>
          </div>
          <Field label="Public URL"><input className="input" value={f.s3PublicURL} onChange={(e) => set('s3PublicURL', e.target.value)} placeholder="https://cdn.example.com" /></Field>
          <p className="hint-line">{f.storageType === 's3' ? '安装包将上传至 S3 / R2。' : '当前使用本地磁盘存储，S3 配置会保留备用。'}</p>
        </section>
        <section className="settings-sec settings-sec--wide">
          <h2 className="sec-title">Apple Developer API</h2>
          <div className="settings-grid settings-grid--inner">
            {([['Key ID', 'appleKeyID', 'ABC123DEF4'], ['Issuer ID', 'appleIssuerID', '00000000-0000-0000-0000-000000000000'], ['Team ID', 'appleTeamID', '9X4V7K8M2P']] as const).map(([l, k, ph]) => (
              <Field key={k} label={l}><input className="input" value={f[k]} onChange={(e) => set(k, e.target.value)} placeholder={ph} /></Field>
            ))}
            <Field label="Private Key (.p8)" className="field--wide">
              <textarea className="input textarea" value={f.applePrivateKey} onChange={(e) => set('applePrivateKey', e.target.value)} rows={4} placeholder={flags.applePrivateKeySet ? '已配置，留空保持不变' : '-----BEGIN PRIVATE KEY-----'} />
            </Field>
          </div>
          <div className="settings-actions">
            <span className={joinClasses('notice-line', appleStatus && !appleStatus.connected && 'notice-line--danger')}>{appleStatus ? appleStatus.message : flags.applePrivateKeySet ? '凭据已配置，可测试连接' : '尚未配置凭据'}</span>
            <button type="button" className="btn btn--soft" onClick={testApple} disabled={testingApple}>{testingApple ? '正在测试…' : '测试连接'}</button>
          </div>
        </section>
        <section className="settings-sec settings-sec--wide">
          <h2 className="sec-title">定时备份</h2>
          <label className="check-line"><input type="checkbox" checked={f.backupEnabled} onChange={(e) => set('backupEnabled', e.target.checked)} /><span>启用定时备份到 S3 / R2</span></label>
          <div className="field-row">
            <Field label="间隔（小时）"><input className="input" type="number" min={1} max={168} value={f.backupHours} onChange={(e) => set('backupHours', e.target.value)} /></Field>
            <Field label="保留份数"><input className="input" type="number" min={1} max={365} value={f.backupKeep} onChange={(e) => set('backupKeep', e.target.value)} /></Field>
          </div>
          <p className="hint-line">备份数据库（产品、版本记录、设备、设置和加密的签名材料），不含本地存储的安装包文件。使用上方的 S3 / R2 凭据，即使存储类型为 Local 也需要填写。恢复签名材料需要相同的 FENFA_SECRET_KEY。备份里含 S3 密钥和 Apple 私钥，存储桶请勿公开。</p>
          <div className="settings-actions">
            <span className={joinClasses('notice-line', backup.last_backup_error && 'notice-line--danger')}>
              {backup.last_backup_error ? `上次备份失败：${backup.last_backup_error}` : backup.last_backup_at ? `上次备份 ${formatDateTime(backup.last_backup_at)} · ${backup.last_backup_key}` : '尚未备份'}
            </span>
            <button type="button" className="btn btn--soft" onClick={backupNow} disabled={backingUp || !flags.s3Configured}>{backingUp ? '正在备份…' : '立即备份'}</button>
          </div>
        </section>
      </div>
      {error ? <p className="form-error" role="alert">{error}</p> : null}
      <div className="settings-save">
        <span className="notice-line">{saveMessage}</span>
        <button type="submit" className="btn btn--primary" disabled={saving}>{saving ? '正在保存…' : '保存设置'}</button>
      </div>
    </form>
  )
}
