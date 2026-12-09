import { useCallback, useEffect, useMemo, useState } from 'react'
import { useFeedback } from '../components/Feedback'
import { downloadWithToken, listEvents, listVariants } from '../lib/api'
import { eventTypeLabel, formatDateTime, joinClasses, platformLabel } from '../lib/format'
import type { EventItem, VariantOption } from '../types'

const EVENT_TYPES = ['visit', 'click', 'download', 'install', 'bind', 'upload']

interface Stats {
  visit: number
  click: number
  download: number
  upload: number
}

export function RecordsPanel() {
  const { notify } = useFeedback()
  const [variants, setVariants] = useState<VariantOption[]>([])
  const [type, setType] = useState('')
  const [variantID, setVariantID] = useState('')
  const [from, setFrom] = useState('')
  const [to, setTo] = useState('')
  const [events, setEvents] = useState<EventItem[]>([])
  const [total, setTotal] = useState(0)
  const [stats, setStats] = useState<Stats>({ visit: 0, click: 0, download: 0, upload: 0 })
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')

  useEffect(() => {
    listVariants()
      .then(setVariants)
      .catch(() => setVariants([]))
    Promise.all([
      listEvents({ type: 'visit', limit: 1 }),
      listEvents({ type: 'click', limit: 1 }),
      listEvents({ type: 'download', limit: 1 }),
      listEvents({ type: 'upload', limit: 1 }),
    ])
      .then(([visit, click, download, upload]) => {
        setStats({
          visit: visit.total || 0,
          click: click.total || 0,
          download: download.total || 0,
          upload: upload.total || 0,
        })
      })
      .catch(() => undefined)
  }, [])

  const load = useCallback(async () => {
    setLoading(true)
    setError('')
    try {
      const data = await listEvents({ type: type || undefined, variantID: variantID || undefined, from: from || undefined, to: to || undefined, limit: 200 })
      setEvents(data.items || [])
      setTotal(data.total || 0)
    } catch (err) {
      setError(err instanceof Error ? err.message : '加载失败')
    } finally {
      setLoading(false)
    }
  }, [type, variantID, from, to])

  useEffect(() => {
    void load()
  }, [load])

  const variantNames = useMemo(() => {
    const map = new Map<string, string>()
    for (const variant of variants) {
      const platform = [
        platformLabel(variant.platform),
        variant.arch,
        variant.installer_type ? `.${variant.installer_type}` : '',
      ]
        .filter(Boolean)
        .join(' ')
      map.set(variant.id, `${variant.product_name} · ${platform}`)
    }
    return map
  }, [variants])

  async function exportCSV() {
    const query = new URLSearchParams()
    if (type) query.set('type', type)
    if (variantID) query.set('variant_id', variantID)
    if (from) query.set('from', from)
    if (to) query.set('to', to)
    try {
      await downloadWithToken(`/admin/exports/events.csv?${query.toString()}`, 'events.csv')
      notify('CSV 已导出', 'success')
    } catch (err) {
      notify(err instanceof Error ? err.message : '导出失败', 'danger')
    }
  }

  return (
    <>
      <div className="stat-grid">
        <div className="stat-cell">
          <span className="stat-value">{stats.visit}</span>
          <span className="stat-label">访问</span>
        </div>
        <div className="stat-cell">
          <span className="stat-value">{stats.click}</span>
          <span className="stat-label">点击</span>
        </div>
        <div className="stat-cell">
          <span className="stat-value">{stats.download}</span>
          <span className="stat-label">下载</span>
        </div>
        <div className="stat-cell">
          <span className="stat-value">{stats.upload}</span>
          <span className="stat-label">上传</span>
        </div>
      </div>

      <div className="toolbar toolbar--spread">
        <div className="toolbar-group toolbar-group--wrap">
          <select className="input input--compact" value={type} onChange={(event) => setType(event.target.value)} aria-label="筛选事件类型">
            <option value="">全部类型</option>
            {EVENT_TYPES.map((item) => (
              <option key={item} value={item}>
                {eventTypeLabel(item)}
              </option>
            ))}
          </select>
          <select className="input input--compact" value={variantID} onChange={(event) => setVariantID(event.target.value)} aria-label="筛选变体">
            <option value="">全部变体</option>
            {variants.map((variant) => (
              <option key={variant.id} value={variant.id}>
                {variantNames.get(variant.id)}
              </option>
            ))}
          </select>
          <input className="input input--compact" type="date" value={from} onChange={(event) => setFrom(event.target.value)} aria-label="开始日期" />
          <input className="input input--compact" type="date" value={to} onChange={(event) => setTo(event.target.value)} aria-label="结束日期" />
        </div>
        <button type="button" className="btn btn--soft" onClick={exportCSV}>
          导出 CSV
        </button>
      </div>

      {error ? <p className="form-error">{error}</p> : null}

      {loading ? (
        <p className="empty-line">正在加载记录…</p>
      ) : events.length === 0 ? (
        <p className="empty-line">没有匹配的分发记录。</p>
      ) : (
        <>
          <p className="list-summary">共 {total} 条记录，显示最近 {events.length} 条</p>
          <div className="event-list">
            {events.map((event, index) => (
              <div className="event-row" key={`${event.ts}-${event.release_id}-${index}`}>
                <span className="event-time">{formatDateTime(event.ts)}</span>
                <span className={joinClasses('event-type', `event-type--${event.type}`)}>{eventTypeLabel(event.type)}</span>
                <span className="event-target">{variantNames.get(event.variant_id) || event.variant_id || event.release_id || '—'}</span>
                <span className="event-ip">{event.ip || '—'}</span>
                <span className="event-ua" title={event.ua}>
                  {event.ua || '—'}
                </span>
              </div>
            ))}
          </div>
        </>
      )}
    </>
  )
}
