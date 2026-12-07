import { ReactNode, createContext, useContext, useEffect, useRef, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'

export interface LiveEvent {
  type: string
  at: string
  summary: string
}

interface LiveState {
  connected: boolean // EventSource khula hai
  live: boolean // khula hai AUR haal hi mein (ping/event) kuch aaya
  lastMessageAt: number | null
  recent: LiveEvent[]
}

const LiveContext = createContext<LiveState>({ connected: false, live: false, lastMessageAt: null, recent: [] })
export const useLive = () => useContext(LiveContext)

// Server har 10s ping bhejta hai; 25s tak kuch na aaye to stream "stalled" maana jata hai.
const STALL_MS = 25_000

const ALL_KEYS = [
  'overview', 'stations', 'station', 'sessions', 'session', 'alerts', 'power',
  'sites', 'timeline', 'command', 'reservations', 'availability',
]

// Kaun sa event aaye to kaun si queries dobara fetch honi chahiye
const INVALIDATE: Record<string, string[]> = {
  StationBootAccepted: ['overview', 'stations', 'station', 'timeline'],
  StationConnectionChanged: ['overview', 'stations', 'station', 'timeline'],
  ConnectorStatusChanged: ['overview', 'station', 'timeline'],
  SessionStarted: ['overview', 'sessions', 'session', 'station', 'power', 'timeline'],
  SessionStopped: ['overview', 'sessions', 'session', 'station', 'power', 'timeline'],
  MeterSampleRecorded: ['session', 'station'],
  StationFaultDetected: ['overview', 'alerts', 'station', 'timeline'],
  FaultResolved: ['overview', 'alerts', 'station', 'timeline'],
  RemoteCommandAccepted: ['command', 'timeline', 'sessions', 'station'],
  RemoteCommandRejected: ['command', 'timeline'],
  RemoteCommandTimedOut: ['command', 'timeline'],
  RemoteCommandFailed: ['command', 'timeline'],
  PowerAllocationCalculated: ['power', 'overview', 'station'],
}

function summarize(type: string, env: any): string {
  const p = env?.payload ?? {}
  switch (type) {
    case 'ConnectorStatusChanged':
      return `connector ${p.connector_no}: ${p.old_status} → ${p.new_status}`
    case 'SessionStarted':
      return `session #${p.transaction_id} started (connector ${p.connector_no})`
    case 'SessionStopped':
      return `session #${p.transaction_id} stopped${p.energy_wh != null ? ` · ${(p.energy_wh / 1000).toFixed(1)} kWh` : ''}`
    case 'StationFaultDetected':
      return `${p.severity}: ${p.message}`
    case 'FaultResolved':
      return `alert resolved: ${p.code}`
    case 'StationConnectionChanged':
      return `a station went ${p.status}`
    case 'StationBootAccepted':
      return `${p.station_code} booted`
    case 'PowerAllocationCalculated':
      return `power re-allocated: ${(p.allocated_w / 1000).toFixed(1)} of ${(p.available_w / 1000).toFixed(1)} kW`
    default:
      return type.startsWith('RemoteCommand') ? `${p.command_type}: ${p.status}` : type
  }
}

export function LiveProvider({ children }: { children: ReactNode }) {
  const qc = useQueryClient()
  const [connected, setConnected] = useState(false)
  const [lastMessageAt, setLastMessageAt] = useState<number | null>(null)
  const [recent, setRecent] = useState<LiveEvent[]>([])
  const [, setTick] = useState(0) // har 5s re-render, taaki "stalled" apne aap pata chale
  const pending = useRef<Set<string>>(new Set())
  const timer = useRef<number | null>(null)

  useEffect(() => {
    const flush = () => {
      timer.current = null
      const keys = Array.from(pending.current)
      pending.current.clear()
      keys.forEach((k) => qc.invalidateQueries({ queryKey: [k] }))
    }
    // Debounce: bahut saare events ek saath aayein to bhi refetch ek hi baar
    const schedule = (keys: string[]) => {
      keys.forEach((k) => pending.current.add(k))
      if (timer.current === null) timer.current = window.setTimeout(flush, 800)
    }

    const es = new EventSource('/stream')
    es.onopen = () => {
      setConnected(true)
      setLastMessageAt(Date.now())
      schedule(ALL_KEYS) // (re)connect ke baad sab kuch dobara fetch: miss hue events ka bharosa nahi
    }
    es.onerror = () => setConnected(false) // browser khud dobara try karta hai

    const handler = (type: string) => (e: Event) => {
      setLastMessageAt(Date.now())
      const keys = INVALIDATE[type]
      if (keys) schedule(keys)
      if (type === 'hello' || type === 'ping' || type === 'MeterSampleRecorded') return
      let summary = type
      try {
        summary = summarize(type, JSON.parse((e as MessageEvent).data))
      } catch {
        /* ignore */
      }
      setRecent((prev) => [{ type, at: new Date().toISOString(), summary }, ...prev].slice(0, 25))
    }
    const types = ['hello', 'ping', ...Object.keys(INVALIDATE)]
    types.forEach((t) => es.addEventListener(t, handler(t)))

    const tick = window.setInterval(() => setTick((n) => n + 1), 5000)
    return () => {
      es.close()
      window.clearInterval(tick)
      if (timer.current !== null) window.clearTimeout(timer.current)
    }
  }, [qc])

  const live = connected && lastMessageAt !== null && Date.now() - lastMessageAt < STALL_MS

  return (
    <LiveContext.Provider value={{ connected, live, lastMessageAt, recent }}>{children}</LiveContext.Provider>
  )
}