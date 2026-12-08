import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { ApiError, Availability, Reservation, Station, api, errText } from '../api'
import { useAuth } from '../auth'
import { Card, ErrorBox, Loading, StatusPill, Updated } from '../ui'


function toLocalInput(d: Date): string {
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`
}

export default function ReservationsPage() {
  const { can } = useAuth()
  const qc = useQueryClient()
  const stations = useQuery({ queryKey: ['stations'], queryFn: () => api.get<Station[]>('/api/v1/stations') })

  const [station, setStation] = useState('CP-DEL-001')
  const [connector, setConnector] = useState(1)
  const [tag, setTag] = useState('TAG-DRIVER-1')
  const [start, setStart] = useState(() => toLocalInput(new Date(Date.now() + 60 * 60 * 1000)))
  const [end, setEnd] = useState(() => toLocalInput(new Date(Date.now() + 2 * 60 * 60 * 1000)))
  const [status, setStatus] = useState('active')
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null)

  // Reservations ke events Kafka par nahi jaate, isliye ye page har 5s poll karta hai
  const list = useQuery({
    queryKey: ['reservations', status],
    queryFn: () => api.get<Reservation[]>(`/api/v1/reservations?status=${status}`),
    refetchInterval: 5000,
  })
  const avail = useQuery({
    queryKey: ['availability', station, connector],
    queryFn: () => {
      const from = new Date()
      const to = new Date(from.getTime() + 24 * 60 * 60 * 1000)
      return api.get<Availability>(
        `/api/v1/connectors/availability?station_code=${encodeURIComponent(station)}&connector_no=${connector}` +
          `&from=${from.toISOString()}&to=${to.toISOString()}`,
      )
    },
    refetchInterval: 15000,
  })

  const create = useMutation({
    mutationFn: () =>
      api.post<Reservation>('/api/v1/reservations', {
        station_code: station,
        connector_no: connector,
        id_tag: tag,
        start_at: new Date(start).toISOString(),
        end_at: new Date(end).toISOString(),
        requested_by: 'dashboard',
      }),
    onSuccess: () => {
      setMsg({ ok: true, text: 'Reservation created.' })
      qc.invalidateQueries({ queryKey: ['reservations'] })
      qc.invalidateQueries({ queryKey: ['availability'] })
    },
    onError: (e) => {
      if (e instanceof ApiError && e.code === 'reservation_conflict' && e.body?.conflicts_with) {
        const c = e.body.conflicts_with
        setMsg({ ok: false, text: `Conflict: this connector is already reserved ${c.start_local} → ${c.end_local}` })
      } else {
        setMsg({ ok: false, text: errText(e) })
      }
    },
  })

  const cancel = useMutation({
    mutationFn: (id: string) => api.del(`/api/v1/reservations/${id}?by=dashboard`),
    onSuccess: () => {
      setMsg({ ok: true, text: 'Reservation cancelled.' })
      qc.invalidateQueries({ queryKey: ['reservations'] })
      qc.invalidateQueries({ queryKey: ['availability'] })
    },
    onError: (e) => setMsg({ ok: false, text: errText(e) }),
  })

  if (stations.isLoading) return <Loading />

  return (
    <>
      <div className="page-head">
        <h1>Reservations</h1>
        <Updated at={list.dataUpdatedAt} />
      </div>

      <Card title="New reservation">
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
            Driver tag
            <input value={tag} onChange={(e) => setTag(e.target.value)} style={{ width: 130 }} />
          </label>
          <label>
            Start (your local time)
            <input type="datetime-local" value={start} onChange={(e) => setStart(e.target.value)} />
          </label>
          <label>
            End
            <input type="datetime-local" value={end} onChange={(e) => setEnd(e.target.value)} />
          </label>
          <button className="primary" disabled={create.isPending || !can('reservation.write')} onClick={() => create.mutate()}>
            Reserve
          </button>
        </div>
        {msg && <div className={`notice ${msg.ok ? 'ok' : 'bad'}`}>{msg.text}</div>}
      </Card>

      <div className="grid2">
        <Card title={`Next 24h: ${station} / ${connector}`} right={<Updated at={avail.dataUpdatedAt} />}>
          {avail.error && <ErrorBox error={avail.error} />}
          {avail.data && (
            <>
              <div className="muted">times in {avail.data.timezone}</div>
              <h2 style={{ marginTop: 8 }}>Busy</h2>
              {avail.data.busy.length === 0 && <p className="muted">Nothing booked.</p>}
              {avail.data.busy.map((w, i) => (
                <div key={i} className="row">
                  <StatusPill status={w.status ?? 'active'} /> {w.start_local.slice(11, 16)} → {w.end_local.slice(11, 16)}
                  <span className="muted">{w.start_local.slice(0, 10)}</span>
                </div>
              ))}
              <h2 style={{ marginTop: 8 }}>Free</h2>
              {avail.data.free.map((w, i) => (
                <div key={i} className="row">
                  <span className="pill green">free</span> {w.start_local.slice(11, 16)} → {w.end_local.slice(11, 16)}
                  <span className="muted">{w.start_local.slice(0, 10)}</span>
                </div>
              ))}
            </>
          )}
        </Card>

        <Card
          title="Reservations"
          right={
            <select value={status} onChange={(e) => setStatus(e.target.value)}>
              {['active', 'fulfilled', 'cancelled', 'expired', 'all'].map((s) => (
                <option key={s} value={s}>
                  {s}
                </option>
              ))}
            </select>
          }
        >
          {list.error && <ErrorBox error={list.error} />}
          {list.data && list.data.length === 0 && <p className="muted">None.</p>}
          <table>
            <tbody>
              {(list.data ?? []).map((r) => (
                <tr key={r.id}>
                  <td>
                    <Link to={`/stations/${r.station_code}`}>{r.station_code}</Link> / {r.connector_no}
                  </td>
                  <td>
                    {r.start_local.slice(0, 16).replace('T', ' ')} → {r.end_local.slice(11, 16)}
                    <div className="muted">{r.timezone}</div>
                  </td>
                  <td>
                    <StatusPill status={r.status} />
                    {r.status_reason && <div className="muted">{r.status_reason}</div>}
                  </td>
                  <td>
                    {r.status === 'active' && (
                      <button disabled={cancel.isPending || !can('reservation.write')} onClick={() => cancel.mutate(r.id)}>
                        Cancel
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </Card>
      </div>
    </>
  )
}