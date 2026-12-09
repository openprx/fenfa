import { useCallback, useEffect, useMemo, useState, type FormEvent } from 'react'
import { Modal, useFeedback } from '../components/Feedback'
import {
  downloadWithToken,
  listIOSDevices,
  listIOSVariants,
  registerDeviceToApple,
  registerDevicesBatch,
  renameIOSDevice,
} from '../lib/api'
import { formatShortDate, joinClasses } from '../lib/format'
import type { IOSDevice, IOSVariantOption } from '../types'

export function DevicesPanel() {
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

  useEffect(() => {
    listIOSVariants()
      .then(setVariants)
      .catch(() => setVariants([]))
  }, [])

  const load = useCallback(async () => {
    setLoading(true)
    setError('')
    try {
      const data = await listIOSDevices({ q: query.trim(), variantID: variantFilter })
      setDevices(data.items || [])
      setTotal(data.total || 0)
      setSelected((current) => {
        const valid = new Set((data.items || []).filter((device) => !device.apple_registered).map((device) => device.id))
        return new Set([...current].filter((id) => valid.has(id)))
      })
    } catch (err) {
      setError(err instanceof Error ? err.message : '加载失败')
    } finally {
      setLoading(false)
    }
  }, [query, variantFilter])

  useEffect(() => {
    const timer = window.setTimeout(() => {
      void load()
    }, query ? 260 : 0)
    return () => window.clearTimeout(timer)
  }, [load, query])

  const variantNames = useMemo(() => {
    const map = new Map<string, string>()
    for (const variant of variants) {
      map.set(variant.id, variant.display_name && variant.display_name !== variant.product_name
        ? `${variant.product_name} · ${variant.display_name}`
        : variant.product_name)
    }
    return map
  }, [variants])

  const selectable = devices.filter((device) => !device.apple_registered)
  const allSelected = selectable.length > 0 && selectable.every((device) => selected.has(device.id))

  function toggle(id: string) {
    setSelected((current) => {
      const next = new Set(current)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }

  function toggleAll() {
    if (allSelected) {
      setSelected(new Set())
      return
    }
    setSelected(new Set(selectable.map((device) => device.id)))
  }

  async function registerOne(device: IOSDevice) {
    setBusy(true)
    try {
      await registerDeviceToApple(device.id)
      setDevices((current) => current.map((item) => (item.id === device.id ? { ...item, apple_registered: true } : item)))
      setSelected((current) => {
        const next = new Set(current)
        next.delete(device.id)
        return next
      })
      notify(`已登记 ${device.device_name || device.udid}`, 'success')
    } catch (err) {
      notify(err instanceof Error ? err.message : '登记失败', 'danger')
    } finally {
      setBusy(false)
    }
  }

  async function registerSelected() {
    const ids = [...selected]
    if (!ids.length) return
    setBusy(true)
    setNotice('')
    try {
      const result = await registerDevicesBatch(ids)
      const failed = result.results.filter((item) => !item.success).map((item) => item.device_id)
      setSelected(new Set(failed))
      const summary = `成功 ${result.success_count} 台，失败 ${result.fail_count} 台`
      setNotice(failed.length ? `${summary}。失败项已保留勾选，可一键重试。` : `${summary}。`)
      if (failed.length) notify(`${result.fail_count} 台登记失败，可重试`, 'danger')
      else notify('批量登记完成', 'success')
      await load()
    } catch (err) {
      notify(err instanceof Error ? err.message : '批量登记失败', 'danger')
    } finally {
      setBusy(false)
    }
  }

  async function saveName(event: FormEvent) {
    event.preventDefault()
    if (!renaming || busy) return
    const nextName = name.trim()
    if (!nextName || [...nextName].length > 128) {
      setRenameError('设备名称须为 1 至 128 个字符')
      return
    }
    setBusy(true)
    setRenameError('')
    try {
      const updated = await renameIOSDevice(renaming.id, nextName)
      setDevices((current) => current.map((item) => item.id === renaming.id ? { ...item, ...updated } : item))
      setRenaming(null)
      notify('设备名称已更新', 'success')
      if (query.trim()) await load()
    } catch (err) {
      setRenameError(err instanceof Error ? err.message : '设备名称保存失败')
    } finally {
      setBusy(false)
    }
  }

  async function exportCSV() {
    try {
      const suffix = variantFilter ? `?variant_id=${encodeURIComponent(variantFilter)}` : ''
      await downloadWithToken(`/admin/exports/ios_devices.csv${suffix}`, 'ios_devices.csv')
      notify('CSV 已导出', 'success')
    } catch (err) {
      notify(err instanceof Error ? err.message : '导出失败', 'danger')
    }
  }

  return (
    <>
      <div className="toolbar toolbar--spread">
        <div className="toolbar-group">
          <input
            className="input search"
            type="search"
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            placeholder="搜索设备或 UDID"
            aria-label="搜索设备"
          />
          <select className="input input--compact" value={variantFilter} onChange={(event) => setVariantFilter(event.target.value)} aria-label="按变体筛选">
            <option value="">全部变体</option>
            {variants.map((variant) => (
              <option key={variant.id} value={variant.id}>
                {variantNames.get(variant.id)}
              </option>
            ))}
          </select>
        </div>
        <div className="toolbar-group">
          <button type="button" className="btn btn--soft" onClick={exportCSV}>
            导出 CSV
          </button>
          <button type="button" className="btn btn--primary" disabled={!selected.size || busy} onClick={registerSelected}>
            {selected.size ? `批量登记 Apple (${selected.size})` : '批量登记 Apple'}
          </button>
        </div>
      </div>

      {notice ? (
        <p className="notice-line" role="status">
          {notice}
        </p>
      ) : null}

      {error ? <p className="form-error">{error}</p> : null}

      <div className="list-head">
        <label className="check-line check-line--compact">
          <input type="checkbox" checked={allSelected} onChange={toggleAll} disabled={!selectable.length} />
          <span>全选待登记 · {selectable.length} 台待登记 / 共 {total} 台</span>
        </label>
      </div>

      {loading ? (
        <p className="empty-line">正在加载设备…</p>
      ) : devices.length === 0 ? (
        <p className="empty-line">没有匹配的设备。</p>
      ) : (
        <div className="device-list">
          {devices.map((device) => {
            const checked = selected.has(device.id)
            return (
              <div className="device-row" key={device.id}>
                <div className="device-left">
                  <input
                    type="checkbox"
                    checked={checked}
                    disabled={device.apple_registered}
                    onChange={() => toggle(device.id)}
                    aria-label={device.device_name || device.udid}
                  />
                  <div>
                    <span className="device-name">{device.device_name || '未命名设备'}</span>
                    <span className="device-udid">
                      {device.udid} · {device.os_version || device.model || 'iOS'}
                    </span>
                  </div>
                </div>
                <div className="device-right">
                  <span className={joinClasses('state-text', device.apple_registered ? 'state-text--on' : 'state-text--wait')}>
                    {device.apple_registered ? '已登记' : '待登记'}
                  </span>
                  <span className="device-date">{formatShortDate(device.apple_registered_at || device.created_at)}</span>
                  <button
                    type="button"
                    className="btn btn--soft btn--small"
                    disabled={busy}
                    onClick={() => {
                      setName(device.device_name)
                      setRenameError('')
                      setRenaming(device)
                    }}
                  >
                    重命名
                  </button>
                  {!device.apple_registered ? (
                    <button type="button" className="btn btn--soft btn--small" disabled={busy} onClick={() => registerOne(device)}>
                      登记 Apple
                    </button>
                  ) : null}
                </div>
              </div>
            )
          })}
        </div>
      )}
      {renaming ? (
        <Modal title="重命名设备" onClose={() => { if (!busy) setRenaming(null) }}>
          <form className="form-stack" onSubmit={saveName}>
            <label className="field">
              <span>Fenfa 中的设备名称</span>
              <input
                className="input"
                value={name}
                onChange={(event) => setName(event.target.value)}
                autoFocus
                required
                disabled={busy}
              />
            </label>
            {renameError ? <p className="form-error" role="alert">{renameError}</p> : null}
            <div className="modal-actions">
              <button type="button" className="btn btn--soft" disabled={busy} onClick={() => setRenaming(null)}>
                取消
              </button>
              <button type="submit" className="btn btn--primary" disabled={busy || !name.trim()}>
                {busy ? '正在保存…' : '保存'}
              </button>
            </div>
          </form>
        </Modal>
      ) : null}
    </>
  )
}
