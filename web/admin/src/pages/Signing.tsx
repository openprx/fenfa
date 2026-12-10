import { useCallback, useEffect, useState, type FormEvent } from 'react'
import { Field, Modal, useFeedback } from '../components/Feedback'
import { createIOSCertificate, deleteSigningSecret, disableVariantSigning, getVariantSigning, listSigningSecrets, putSigningSecret, saveVariantSigning } from '../lib/api'
import { formatDateTime, joinClasses, platformLabel } from '../lib/format'
import type { AdminVariant, SigningSecret } from '../types'

const IOS_P12 = 'ios-distribution.p12', IOS_PASSWORD = 'ios-distribution.password', IOS_PEM = 'ios-distribution.pem'
const MAC_P12 = 'developer-id.p12', MAC_PASSWORD = 'developer-id.password'
const KEY_HELP = '签名材料加密保存在数据库里，服务器需要先设置 FENFA_SECRET_KEY：用 openssl rand -base64 32 生成一个值，加到容器的环境变量后重启 Fenfa。设置之前无法上传签名材料。'
const IDENTITIES = {
  ios: { title: 'iOS 分发证书', p12: IOS_P12, password: IOS_PASSWORD, hint: '用于把 iOS 安装包重签为 Ad Hoc，全团队共用一个。从钥匙串导出 Apple Distribution 证书（含私钥）为 .p12。' },
  macos: { title: 'macOS Developer ID 证书', p12: MAC_P12, password: MAC_PASSWORD, hint: '用于 macOS 签名与公证。从钥匙串导出 Developer ID Application 证书（含私钥）为 .p12；公证还会用到「系统设置」里的 Apple Developer API 密钥。' },
}
type IdentityKind = keyof typeof IDENTITIES

type Secrets = Map<string, SigningSecret>
const secretsIn = (items: SigningSecret[], scope: string): Secrets => new Map(items.filter((s) => s.scope === scope).map((s) => [s.name, s]))
const updatedAt = (s?: SigningSecret) => (s ? `更新于 ${formatDateTime(s.updated_at)}` : '')
const hasIOSIdentity = (team: Secrets) => team.has(IOS_PEM) || (team.has(IOS_P12) && team.has(IOS_PASSWORD))
const hasMacIdentity = (team: Secrets) => team.has(MAC_P12) && team.has(MAC_PASSWORD)
/** Platforms Fenfa can sign on the server. */
export const canSignPlatform = (platform: string) => platform === 'ios' || platform === 'android' || platform === 'macos'

function useSigningSecrets() {
  const [items, setItems] = useState<SigningSecret[] | null>(null)
  const [keyOK, setKeyOK] = useState(true)
  const [error, setError] = useState('')
  const load = useCallback(async () => {
    try { const r = await listSigningSecrets(); setItems(r.items || []); setKeyOK(r.secret_key_configured); setError('') }
    catch (e) { setError(e instanceof Error ? e.message : '加载失败') }
  }, [])
  useEffect(() => { void load() }, [load])
  return { items, keyOK, error, load }
}

export function SigningPanel() {
  const { notify, confirm } = useFeedback()
  const { items, keyOK, error, load } = useSigningSecrets()
  const [uploading, setUploading] = useState<IdentityKind | null>(null)
  const [busy, setBusy] = useState(false)
  if (!items) return error ? <p className="form-error">{error}</p> : <p className="empty-line">正在加载签名身份…</p>
  const team = secretsIn(items, 'team')

  async function run(fn: () => Promise<void>) {
    setBusy(true)
    try { await fn() } catch (e) { notify(e instanceof Error ? e.message : '操作失败', 'danger') } finally { setBusy(false); await load() }
  }
  async function requestCertificate() {
    if (!await confirm({ title: '向 Apple 申请证书', message: 'Fenfa 会用「系统设置」里的 Apple Developer API 密钥申请一张 Apple Distribution 证书，私钥只保存在 Fenfa。每个团队的证书名额有限，申请会占用一个。', confirmText: '申请证书' })) return
    await run(async () => { const r = await createIOSCertificate(); notify(`证书已申请，有效期至 ${formatDateTime(r.expires_at)}`, 'success') })
  }
  async function remove(kind: IdentityKind) {
    const message = kind === 'ios'
      ? '删除后，iOS 安装包无法在服务器上重签，直到重新添加证书。证书本身不会在 Apple 吊销，不再使用时请到 Apple 开发者网站手动吊销。'
      : '删除后，macOS 安装包无法在服务器上签名和公证，直到重新添加证书。'
    if (!await confirm({ title: `删除${IDENTITIES[kind].title}`, message, confirmText: '删除', danger: true })) return
    const names = kind === 'ios' ? [IOS_P12, IOS_PASSWORD, IOS_PEM] : [MAC_P12, MAC_PASSWORD]
    await run(async () => { for (const n of names.filter((n) => team.has(n))) await deleteSigningSecret('team', n); notify('证书已删除', 'success') })
  }

  const iosState = team.has(IOS_PEM) ? { text: '由 Fenfa 向 Apple 申请', on: true, at: team.get(IOS_PEM) }
    : team.has(IOS_P12) ? { text: team.has(IOS_PASSWORD) ? '已上传 .p12' : '已上传 .p12，缺少证书密码', on: team.has(IOS_PASSWORD), at: team.get(IOS_P12) }
    : { text: '未配置', on: false, at: undefined }
  const macState = team.has(MAC_P12) ? { text: team.has(MAC_PASSWORD) ? '已上传 .p12' : '已上传 .p12，缺少证书密码', on: team.has(MAC_PASSWORD), at: team.get(MAC_P12) }
    : { text: '未配置', on: false, at: undefined }
  const cards: [IdentityKind, typeof iosState][] = [['ios', iosState], ['macos', macState]]

  return (
    <>
      {!keyOK ? <p className="warn-box">{KEY_HELP}</p> : null}
      <p className="hint-line">这里是全团队共用的证书。每个平台是否签名、Android 密钥库等，在产品页对应平台的「签名」里设置。</p>
      <div className="settings-grid">
        {cards.map(([kind, st]) => {
          const configured = kind === 'ios' ? team.has(IOS_P12) || team.has(IOS_PEM) : team.has(MAC_P12) || team.has(MAC_PASSWORD)
          return (
            <section className="settings-sec" key={kind}>
              <h2 className="sec-title">{IDENTITIES[kind].title}</h2>
              <p className="secret-state">
                <span className={joinClasses('state-text', st.on ? 'state-text--on' : configured ? 'state-text--wait' : 'state-text--off')}>{st.text}</span>
                {st.at ? <span className="device-date">{updatedAt(st.at)}</span> : null}
              </p>
              <p className="hint-line">{IDENTITIES[kind].hint}</p>
              <div className="row-actions">
                {configured ? <button type="button" className="btn btn--soft text-danger" disabled={busy} onClick={() => void remove(kind)}>删除</button> : (
                  <>
                    <button type="button" className="btn btn--soft" disabled={busy || !keyOK} onClick={() => setUploading(kind)}>上传 .p12</button>
                    {kind === 'ios' ? <button type="button" className="btn btn--soft" disabled={busy || !keyOK} onClick={() => void requestCertificate()}>向 Apple 申请证书</button> : null}
                  </>
                )}
              </div>
            </section>
          )
        })}
      </div>
      {uploading ? <UploadIdentityModal kind={uploading} onClose={() => setUploading(null)} onSaved={async () => { setUploading(null); await load() }} /> : null}
    </>
  )
}

function UploadIdentityModal({ kind, onClose, onSaved }: { kind: IdentityKind; onClose: () => void; onSaved: () => Promise<void> }) {
  const { notify } = useFeedback()
  const id = IDENTITIES[kind]
  const [file, setFile] = useState<File | null>(null)
  const [password, setPassword] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  async function submit(e: FormEvent) {
    e.preventDefault()
    if (!file) { setError('请选择 .p12 文件'); return }
    if (!password) { setError('请填写证书密码'); return }
    setBusy(true); setError('')
    try {
      await putSigningSecret('team', id.p12, file)
      await putSigningSecret('team', id.password, password)
      notify('证书已保存', 'success'); await onSaved()
    } catch (err) { setError(err instanceof Error ? err.message : '保存失败') } finally { setBusy(false) }
  }
  return (
    <Modal title={`上传${id.title}`} onClose={() => { if (!busy) onClose() }}>
      <form className="form-stack" onSubmit={submit}>
        <p className="hint-line">{id.hint}</p>
        <Field label="证书文件 (.p12)"><input className="input input--file" type="file" accept=".p12,.pfx" onChange={(e) => setFile(e.target.files?.[0] || null)} disabled={busy} /></Field>
        <Field label="证书密码"><input className="input" type="password" value={password} onChange={(e) => setPassword(e.target.value)} placeholder="导出 .p12 时设置的密码" autoComplete="new-password" disabled={busy} /></Field>
        {error ? <p className="form-error" role="alert">{error}</p> : null}
        <div className="modal-actions">
          <button type="button" className="btn btn--soft" disabled={busy} onClick={onClose}>取消</button>
          <button type="submit" className="btn btn--primary" disabled={busy}>{busy ? '正在保存…' : '保存'}</button>
        </div>
      </form>
    </Modal>
  )
}

/** Per-variant signing: turns automatic signing on or off and holds the variant's own materials. */
export function SigningModal({ variant, onClose, onChanged }: { variant: AdminVariant; onClose: () => void; onChanged: (enabled: boolean) => void }) {
  const { notify, confirm } = useFeedback()
  const { items, keyOK, error: loadError } = useSigningSecrets()
  const [enabled, setEnabled] = useState<boolean | null>(null)
  const [f, setF] = useState({ identifier: variant.identifier || '', keyAlias: '', storePassword: '', keyPassword: '' })
  const [keystore, setKeystore] = useState<File | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  useEffect(() => {
    getVariantSigning(variant.id).then((r) => {
      setEnabled(r.enabled)
      const p = r.policy
      if (p) setF((c) => ({ ...c, identifier: p.identifier || c.identifier, keyAlias: p.key_alias || '' }))
    }).catch((e: unknown) => setError(e instanceof Error ? e.message : '加载失败'))
  }, [variant.id])

  const platform = variant.platform
  const team = secretsIn(items || [], 'team')
  const own = secretsIn(items || [], variant.id)
  const profiles = [...own.values()].filter((s) => s.name.startsWith('profiles/'))
  const stored = (name: string) => (own.has(name) ? `已配置 · ${updatedAt(own.get(name))}` : '未配置')

  async function save(e: FormEvent) {
    e.preventDefault()
    const identifier = platform === 'macos' ? '' : f.identifier.trim(), keyAlias = f.keyAlias.trim()
    const missing = platform !== 'macos' && !identifier ? (platform === 'ios' ? '请填写 Bundle ID' : '请填写包名')
      : platform !== 'android' ? ''
      : !keyAlias ? '请填写密钥别名'
      : !keystore && !own.has('android.keystore') ? '请上传 keystore 文件'
      : !f.storePassword && !own.has('store-password') ? '请填写 keystore 密码'
      : !f.keyPassword && !own.has('key-password') ? '请填写密钥密码' : ''
    if (missing) { setError(missing); return }
    setBusy(true); setError('')
    try {
      if (platform === 'android') {
        if (keystore) await putSigningSecret(variant.id, 'android.keystore', keystore)
        if (f.storePassword) await putSigningSecret(variant.id, 'store-password', f.storePassword)
        if (f.keyPassword) await putSigningSecret(variant.id, 'key-password', f.keyPassword)
      }
      await saveVariantSigning(variant.id, { identifier, key_alias: platform === 'android' ? keyAlias : '' })
      notify(enabled ? '签名设置已保存' : '签名已开启', 'success'); onChanged(true); onClose()
    } catch (err) { setError(err instanceof Error ? err.message : '保存失败') } finally { setBusy(false) }
  }
  async function disable() {
    if (!await confirm({ title: '关闭签名', message: '关闭后，之后上传的安装包不再自动签名。已保存的密钥和描述文件会保留，重新开启即可继续使用。', confirmText: '关闭签名', danger: true })) return
    setBusy(true); setError('')
    try { await disableVariantSigning(variant.id); notify('签名已关闭', 'success'); onChanged(false); onClose() }
    catch (err) { setError(err instanceof Error ? err.message : '操作失败') } finally { setBusy(false) }
  }

  const loading = enabled === null || !items
  return (
    <Modal title={`${platformLabel(platform)} 签名`} size="wide" onClose={() => { if (!busy) onClose() }}>
      {loading ? (error || loadError ? <p className="form-error" role="alert">{error || loadError}</p> : <p className="empty-line">正在加载…</p>) : (
        <form className="form-stack" onSubmit={save}>
          <p className="secret-state">
            <span className={joinClasses('state-text', enabled ? 'state-text--on' : 'state-text--off')}>{enabled ? '已开启' : '未开启'}</span>
            <span className="hint-line">开启后，之后上传的安装包会在服务器上自动签名；已发布的版本不受影响。</span>
          </p>
          {!keyOK ? <p className="warn-box">{KEY_HELP}</p> : null}
          {platform === 'ios' ? (
            <>
              <Field label="Bundle ID"><input className="input" value={f.identifier} onChange={(e) => setF({ ...f, identifier: e.target.value })} placeholder="com.example.app" disabled={busy} /></Field>
              <p className="hint-line">Fenfa 会用团队的 iOS 分发证书把安装包重签为 Ad Hoc，并通过 Apple Developer API 自动生成描述文件，包含所有已在 Apple 登记的设备。</p>
              {!hasIOSIdentity(team) ? <p className="warn-line">还没有可用的团队 iOS 分发证书，签名会失败。请先到 <a href="#/signing">设备与设置 → 签名</a> 添加。</p> : null}
              <div className="secret-list">
                <span className="field-label">已生成的描述文件</span>
                {profiles.length === 0 ? <p className="hint-line">还没有，首次签名时会自动生成。</p> : profiles.map((s) => (
                  <p className="secret-row" key={s.name}><span>{s.name.replace(/^profiles\//, '')}</span><span className="device-date">{updatedAt(s)}</span></p>
                ))}
              </div>
            </>
          ) : platform === 'android' ? (
            <>
              <div className="field-row">
                <Field label="包名"><input className="input" value={f.identifier} onChange={(e) => setF({ ...f, identifier: e.target.value })} placeholder="com.example.app" disabled={busy} /></Field>
                <Field label="密钥别名"><input className="input" value={f.keyAlias} onChange={(e) => setF({ ...f, keyAlias: e.target.value })} placeholder="release" disabled={busy} /></Field>
              </div>
              <Field label="Keystore 文件">
                <input className="input input--file" type="file" onChange={(e) => setKeystore(e.target.files?.[0] || null)} disabled={busy || !keyOK} />
                <span className="hint-line">{stored('android.keystore')}{own.has('android.keystore') ? '，重新选择会替换' : ''}</span>
              </Field>
              <div className="field-row">
                <Field label="Keystore 密码">
                  <input className="input" type="password" value={f.storePassword} onChange={(e) => setF({ ...f, storePassword: e.target.value })} placeholder={own.has('store-password') ? '已配置，留空保持不变' : 'Keystore 密码'} autoComplete="new-password" disabled={busy || !keyOK} />
                  <span className="hint-line">{stored('store-password')}</span>
                </Field>
                <Field label="密钥密码">
                  <input className="input" type="password" value={f.keyPassword} onChange={(e) => setF({ ...f, keyPassword: e.target.value })} placeholder={own.has('key-password') ? '已配置，留空保持不变' : '密钥密码'} autoComplete="new-password" disabled={busy || !keyOK} />
                  <span className="hint-line">{stored('key-password')}</span>
                </Field>
              </div>
              <p className="hint-line">只接受未签名的 APK，已签名的安装包会被拒绝。请妥善保留 keystore 的备份：换了密钥，已安装的用户就无法直接升级。</p>
            </>
          ) : (
            <>
              <p className="hint-line">开启后，Fenfa 会用团队的 Developer ID 证书签名，再用「系统设置」里的 Apple Developer API 密钥提交 Apple 公证。</p>
              {!hasMacIdentity(team) ? <p className="warn-line">还没有可用的团队 Developer ID 证书，签名会失败。请先到 <a href="#/signing">设备与设置 → 签名</a> 添加。</p> : null}
            </>
          )}
          {error ? <p className="form-error" role="alert">{error}</p> : null}
          <div className="modal-actions">
            {enabled ? <button type="button" className="btn btn--soft text-danger" disabled={busy} onClick={() => void disable()}>关闭签名</button> : null}
            <button type="button" className="btn btn--soft" disabled={busy} onClick={onClose}>取消</button>
            <button type="submit" className="btn btn--primary" disabled={busy || !keyOK}>{busy ? '正在保存…' : enabled ? '保存' : '保存并开启'}</button>
          </div>
        </form>
      )}
    </Modal>
  )
}
