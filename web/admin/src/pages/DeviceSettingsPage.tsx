import { joinClasses } from '../lib/format'
import { navigate } from '../lib/router'
import { DevicesPanel } from './DevicesPanel'
import { RecordsPanel } from './RecordsPanel'
import { SettingsPanel } from './SettingsPanel'

export type DeviceSettingsView = 'devices' | 'records' | 'settings'

const TITLES: Record<DeviceSettingsView, string> = {
  devices: 'iOS 设备',
  records: '分发记录',
  settings: '系统设置',
}

export function DeviceSettingsPage({ view }: { view: DeviceSettingsView }) {
  return (
    <>
      <div className="page-head page-head--devices">
        <h1 className="page-title">{TITLES[view]}</h1>
        <div className="seg" role="tablist" aria-label="切换页面">
          <button type="button" role="tab" className={joinClasses('seg-btn', view === 'devices' && 'seg-btn--on')} onClick={() => navigate('/devices')}>
            iOS 设备
          </button>
          <button type="button" role="tab" className={joinClasses('seg-btn', view === 'records' && 'seg-btn--on')} onClick={() => navigate('/records')}>
            分发记录
          </button>
          <button type="button" role="tab" className={joinClasses('seg-btn', view === 'settings' && 'seg-btn--on')} onClick={() => navigate('/settings')}>
            系统设置
          </button>
        </div>
      </div>

      {view === 'devices' ? <DevicesPanel /> : null}
      {view === 'records' ? <RecordsPanel /> : null}
      {view === 'settings' ? <SettingsPanel /> : null}
    </>
  )
}
