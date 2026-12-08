import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Station, api } from '../api'
import { Card } from '../ui'
import { useAuth } from '../auth'
const CODES = [
  'GroundFailure', 'OverCurrentFailure', 'OverVoltage', 'UnderVoltage', 'HighTemperature',
  'PowerSwitchFailure', 'ConnectorLockFailure', 'EVCommunicationError', 'PowerMeterFailure',
  'ReaderFailure', 'InternalError', 'ResetFailure', 'WeakSignal', 'OtherError',
]

async function simCall(path: string): Promise<string> {
  let res: Response
  try {
    res = await fetch(path, { method: 'POST' })
  } catch {
    throw new Error('Simulator control is not reachable')
  }
  const text = (await res.text()).trim()
  if (!res.ok) {
    throw new Error(text || 'Simulator control is not reachable. Start the simulator with -control 127.0.0.1:9100')
  }
  return text
}

export default function SimulatorPage() {
  const { can } = useAuth()
  const stations = useQuery({ queryKey: ['stations'], queryFn: () => api.get<Station[]>('/api/v1/stations') })
  const [station, setStation] = useState('CP-DEL-001')
  const [connector, setConnector] = useState(2)
  const [code, setCode] = useState('GroundFailure')
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null)

  const run = async (path: string) => {
    try {
      setMsg({ ok: true, text: await simCall(path) })
    } catch (e) {
      setMsg({ ok: false, text: e instanceof Error ? e.message : String(e) })
    }
  }
  const base = `station=${encodeURIComponent(station)}`

  return (
    <>
      <div className="page-head">
        <h1>Simulator control</h1>
      </div>
      <Card>
        <p className="muted">
          Works only while the simulator runs with <code>-control 127.0.0.1:9100</code>. Use connector 2 for faults so a
          running charge on connector 1 is not disturbed.
        </p>
        <div className="row">
          <label>
            Station
            <select value={station} onChange={(e) => setStation(e.target.value)}>
              {(stations.data ?? []).map((s) => (
                <option key={s.station_code} value={s.station_code}>
                  {s.station_code}
                </option>
              ))}
            </select>
          </label>
          <label>
            Connector
            <input type="number" min={1} value={connector} onChange={(e) => setConnector(Number(e.target.value))} style={{ width: 70 }} />
          </label>
          <label>
            Fault code
            <select value={code} onChange={(e) => setCode(e.target.value)}>
              {CODES.map((c) => (
                <option key={c}>{c}</option>
              ))}
            </select>
          </label>
        </div>
        <div className="row" style={{ marginTop: 12 }}>
          <button className="danger" onClick={() => run(`/sim/fault?${base}&connector=${connector}&code=${code}`)}>
            Inject fault
          </button>
          <button onClick={() => run(`/sim/clear?${base}&connector=${connector}`)}>Clear fault</button>
          <button onClick={() => run(`/sim/disconnect?${base}`)}>Drop connection</button>
        </div>
        {msg && <div className={`notice ${msg.ok ? 'ok' : 'bad'}`}>{msg.text}</div>}
      </Card>
    </>
  )
}