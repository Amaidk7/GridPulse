import { ReactNode, useEffect, useState } from 'react'
import { errText } from './api'
import { useLive } from './live'

// Backend (httpapi.staleAfter) ke saath same rakho
export const STALE_AFTER_S = 90

export function useNow(ms = 5000): number {
  const [now, setNow] = useState(Date.now())
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), ms)
    return () => clearInterval(t)
  }, [ms])
  return now
}

export function ageSeconds(iso: string | null | undefined, now: number): number | null {
  if (!iso) return null
  const t = Date.parse(iso)
  if (Number.isNaN(t)) return null
  return Math.max(0, Math.round((now - t) / 1000))
}

export function ago(iso: string | null | undefined, now: number): string {
  const s = ageSeconds(iso, now)
  if (s === null) return '–'
  if (s < 60) return `${s}s ago`
  if (s < 3600) return `${Math.floor(s / 60)}m ago`
  if (s < 86400) return `${Math.floor(s / 3600)}h ago`
  return `${Math.floor(s / 86400)}d ago`
}

// 'online' dikh raha station jiska heartbeat bahut purana hai: ise "current" mat dikhao
export function isStale(status: string, lastSeen: string | null, now: number): boolean {
  if (status !== 'online') return false
  const s = ageSeconds(lastSeen, now)
  return s === null || s > STALE_AFTER_S
}

export const fmtKW = (n: number | null | undefined) => (n == null ? '–' : `${n.toFixed(1)} kW`)
export const fmtKWh = (wh: number | null | undefined) => (wh == null ? '–' : `${(wh / 1000).toFixed(1)} kWh`)
export const fmtTime = (iso: string | null | undefined) => (iso ? new Date(iso).toLocaleString() : '–')

const PILL: Record<string, string> = {
  Available: 'green', Charging: 'blue', Preparing: 'teal', Finishing: 'teal',
  SuspendedEV: 'amber', SuspendedEVSE: 'amber', Reserved: 'purple', Unavailable: 'gray', Faulted: 'red',
  online: 'green', offline: 'gray', stale: 'amber',
  Started: 'blue', Metering: 'blue', Stopped: 'gray',
  active: 'blue', fulfilled: 'green', cancelled: 'gray', expired: 'gray',
  pending: 'amber', sent: 'amber', accepted: 'green', rejected: 'red', failed: 'red', timed_out: 'red',
  critical: 'red', major: 'amber', warning: 'yellow',
}

export function StatusPill({ status }: { status: string }) {
  return <span className={`pill ${PILL[status] ?? 'gray'}`}>{status}</span>
}

export function Loading() {
  return <p className="muted">Loading…</p>
}

export function ErrorBox({ error }: { error: unknown }) {
  return <div className="notice bad">Could not load data: {error ? errText(error) : 'unknown error'}</div>
}

// "updated Xs ago": 30s se purana ya live stream band ho to peela warning
export function Updated({ at }: { at: number }) {
  const now = useNow(5000)
  const { live } = useLive()
  if (!at) return null
  const secs = Math.max(0, Math.round((now - at) / 1000))
  const stale = !live || secs > 30
  return (
    <span className={stale ? 'muted warn' : 'muted'}>
      {stale ? '⚠ ' : ''}updated {secs}s ago{!live ? ' · live updates paused' : ''}
    </span>
  )
}

export function Card({ title, right, children }: { title?: string; right?: ReactNode; children: ReactNode }) {
  return (
    <section className="card">
      {(title || right) && (
        <div className="card-head">
          <h2>{title}</h2>
          {right}
        </div>
      )}
      {children}
    </section>
  )
}

export function Kpi({ label, value, sub, tone }: { label: string; value: ReactNode; sub?: string; tone?: 'good' | 'warn' | 'bad' }) {
  return (
    <div className={`kpi ${tone ?? ''}`}>
      <div className="kpi-label">{label}</div>
      <div className="kpi-value">{value}</div>
      {sub && <div className="kpi-sub">{sub}</div>}
    </div>
  )
}