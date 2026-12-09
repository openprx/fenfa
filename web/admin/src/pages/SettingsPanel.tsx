import { useEffect, useState, type FormEvent } from 'react'
import { useFeedback } from '../components/Feedback'
import { getAppleStatus, getSettings, translateApiMessage, updateSettings, type AppleStatus } from '../lib/api'
import { joinClasses } from '../lib/format'

export function SettingsPanel() {
  const { notify } = useFeedback()
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')

  const [organization, setOrganization] = useState('')
  const [primaryDomain, setPrimaryDomain] = useState('')
  const [downloadDomain, setDownloadDomain] = useState('')
  const [uploadDomain, setUploadDomain] = useState('')
  const [storageType, setStorageType] = useState<'local' | 's3'>('local')

  const [s3Endpoint, setS3Endpoint] = useState('')
  const [s3Bucket, setS3Bucket] = useState('')
  const [s3AccessKey, setS3AccessKey] = useState('')
  const [s3SecretKey, setS3SecretKey] = useState('')
  const [s3PublicURL, setS3PublicURL] = useState('')
  const [s3Configured, setS3Configured] = useState(false)
  const [s3AccessKeySet, setS3AccessKeySet] = useState(false)

  const [appleKeyID, setAppleKeyID] = useState('')
  const [appleIssuerID, setAppleIssuerID] = useState('')
  const [appleTeamID, setAppleTeamID] = useState('')
  const [applePrivateKey, setApplePrivateKey] = useState('')
  const [applePrivateKeySet, setApplePrivateKeySet] = useState(false)
  const [appleStatus, setAppleStatus] = useState<AppleStatus | null>(null)
  const [testingApple, setTestingApple] = useState(false)
  const [saveMessage, setSaveMessage] = useState('')

  useEffect(() => {
    getSettings()
      .then((settings) => {
        setOrganization(settings.organization || '')
        setPrimaryDomain(settings.primary_domain || '')
        setDownloadDomain(settings.secondary_domains?.[0] || '')
        setUploadDomain(settings.upload_domain || '')
        setStorageType(settings.storage_type === 's3' ? 's3' : 'local')
        setS3Endpoint(settings.s3_endpoint || '')
        setS3Bucket(settings.s3_bucket || '')
        setS3PublicURL(settings.s3_public_url || '')
        setS3Configured(settings.s3_configured)
        setS3AccessKeySet(settings.s3_access_key_set)
        setAppleKeyID(settings.apple_key_id || '')
        setAppleIssuerID(settings.apple_issuer_id || '')
        setAppleTeamID(settings.apple_team_id || '')
        setApplePrivateKeySet(settings.apple_private_key_set)
        setError('')
      })
      .catch((err: unknown) => setError(err instanceof Error ? err.message : '加载设置失败'))
      .finally(() => setLoading(false))
  }, [])

  async function save(event: FormEvent) {
    event.preventDefault()
    if (!organization.trim() || !primaryDomain.trim()) {
      setError('组织名称与主域名不能为空')
      return
    }
    setSaving(true)
    setError('')
    setSaveMessage('')
    const payload: Record<string, unknown> = {
      organization: organization.trim(),
      primary_domain: primaryDomain.trim(),
      secondary_domains: downloadDomain.trim() ? [downloadDomain.trim()] : [],
      storage_type: storageType,
      upload_domain: uploadDomain.trim(),
      s3_endpoint: s3Endpoint.trim(),
      s3_bucket: s3Bucket.trim(),
      s3_public_url: s3PublicURL.trim(),
    }
    if (s3AccessKey.trim()) payload.s3_access_key = s3AccessKey.trim()
    if (s3SecretKey.trim()) payload.s3_secret_key = s3SecretKey.trim()
    if (appleKeyID.trim()) payload.apple_key_id = appleKeyID.trim()
    if (appleIssuerID.trim()) payload.apple_issuer_id = appleIssuerID.trim()
    if (appleTeamID.trim()) payload.apple_team_id = appleTeamID.trim()
    if (applePrivateKey.trim()) payload.apple_private_key = applePrivateKey.trim()

    try {
      const updated = await updateSettings(payload)
      setS3Configured(updated.s3_configured)
      setS3AccessKeySet(updated.s3_access_key_set)
      setApplePrivateKeySet(updated.apple_private_key_set)
      setS3AccessKey('')
      setS3SecretKey('')
      setApplePrivateKey('')
      setSaveMessage('已保存')
      notify('设置已保存', 'success')
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存失败')
    } finally {
      setSaving(false)
    }
  }

  async function testApple() {
    setTestingApple(true)
    setAppleStatus(null)
    try {
      const status = await getAppleStatus()
      const message = status.connected
        ? 'Apple API 已连通'
        : translateApiMessage(status.message)
      setAppleStatus({ ...status, message })
    } catch (err) {
      setAppleStatus({ configured: false, connected: false, message: err instanceof Error ? err.message : '连接测试失败' })
    } finally {
      setTestingApple(false)
    }
  }

  if (loading) return <p className="empty-line">正在加载设置…</p>

  return (
    <form className="settings-form" onSubmit={save}>
      <div className="settings-grid">
        <section className="settings-sec">
          <h2 className="sec-title">域名与组织</h2>
          <label className="field">
            <span>组织名称</span>
            <input className="input" value={organization} onChange={(event) => setOrganization(event.target.value)} />
          </label>
          <label className="field">
            <span>主域名</span>
            <input className="input" value={primaryDomain} onChange={(event) => setPrimaryDomain(event.target.value)} placeholder="https://dist.example.com" />
          </label>
          <label className="field">
            <span>分发下载域名</span>
            <input className="input" value={downloadDomain} onChange={(event) => setDownloadDomain(event.target.value)} placeholder="留空则使用主域名" />
          </label>
          <label className="field">
            <span>上传直连域名</span>
            <input className="input" value={uploadDomain} onChange={(event) => setUploadDomain(event.target.value)} placeholder="https://up.example.com" />
          </label>
        </section>

        <section className="settings-sec">
          <h2 className="sec-title">对象存储 (S3 / R2)</h2>
          <div className="seg seg--start" role="tablist" aria-label="存储类型">
            <button type="button" role="tab" className={joinClasses('seg-btn', storageType === 'local' && 'seg-btn--on')} onClick={() => setStorageType('local')}>
              Local
            </button>
            <button type="button" role="tab" className={joinClasses('seg-btn', storageType === 's3' && 'seg-btn--on')} onClick={() => setStorageType('s3')}>
              S3 / R2
            </button>
          </div>
          <label className="field">
            <span>Endpoint</span>
            <input className="input" value={s3Endpoint} onChange={(event) => setS3Endpoint(event.target.value)} placeholder="https://r2.cloudflarestorage.com" />
          </label>
          <label className="field">
            <span>Bucket</span>
            <input className="input" value={s3Bucket} onChange={(event) => setS3Bucket(event.target.value)} placeholder="fenfa-releases" />
          </label>
          <div className="field-row">
            <label className="field">
              <span>Access Key ID</span>
              <input
                className="input"
                value={s3AccessKey}
                onChange={(event) => setS3AccessKey(event.target.value)}
                placeholder={s3AccessKeySet ? '已配置，留空保持不变' : 'Access Key ID'}
              />
            </label>
            <label className="field">
              <span>Secret Access Key</span>
              <input
                className="input"
                type="password"
                value={s3SecretKey}
                onChange={(event) => setS3SecretKey(event.target.value)}
                placeholder={s3Configured ? '已配置，留空保持不变' : 'Secret Access Key'}
                autoComplete="new-password"
              />
            </label>
          </div>
          <label className="field">
            <span>Public URL</span>
            <input className="input" value={s3PublicURL} onChange={(event) => setS3PublicURL(event.target.value)} placeholder="https://cdn.example.com" />
          </label>
          <p className="hint-line">{storageType === 's3' ? '安装包将上传至 S3 / R2。' : '当前使用本地磁盘存储，S3 配置会保留备用。'}</p>
        </section>

        <section className="settings-sec settings-sec--wide">
          <h2 className="sec-title">Apple Developer API</h2>
          <div className="settings-grid settings-grid--inner">
            <label className="field">
              <span>Key ID</span>
              <input className="input" value={appleKeyID} onChange={(event) => setAppleKeyID(event.target.value)} placeholder="ABC123DEF4" />
            </label>
            <label className="field">
              <span>Issuer ID</span>
              <input className="input" value={appleIssuerID} onChange={(event) => setAppleIssuerID(event.target.value)} placeholder="00000000-0000-0000-0000-000000000000" />
            </label>
            <label className="field">
              <span>Team ID</span>
              <input className="input" value={appleTeamID} onChange={(event) => setAppleTeamID(event.target.value)} placeholder="9X4V7K8M2P" />
            </label>
            <label className="field field--wide">
              <span>Private Key (.p8)</span>
              <textarea
                className="input textarea"
                value={applePrivateKey}
                onChange={(event) => setApplePrivateKey(event.target.value)}
                rows={4}
                placeholder={applePrivateKeySet ? '已配置，留空保持不变' : '-----BEGIN PRIVATE KEY-----'}
              />
            </label>
          </div>
          <div className="settings-actions">
            <span className={joinClasses('notice-line', appleStatus && !appleStatus.connected && 'notice-line--danger')}>
              {appleStatus
                ? appleStatus.message
                : applePrivateKeySet
                  ? '凭据已配置，可测试连接'
                  : '尚未配置凭据'}
            </span>
            <button type="button" className="btn btn--soft" onClick={testApple} disabled={testingApple}>
              {testingApple ? '正在测试…' : '测试连接'}
            </button>
          </div>
        </section>
      </div>

      {error ? <p className="form-error" role="alert">{error}</p> : null}

      <div className="settings-save">
        <span className="notice-line">{saveMessage}</span>
        <button type="submit" className="btn btn--primary" disabled={saving}>
          {saving ? '正在保存…' : '保存设置'}
        </button>
      </div>
    </form>
  )
}
