import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { Session, api } from '../api'
import { useAuth } from '../auth'
import { Card, ErrorBox, Loading, StatusPill, Updated, fmtKWh, fmtTime } from '../ui'

export default function SessionsPage() {
  const { can } = useAuth()
  const [status, setStatus] = useState('')
  const q = useQuery({
    queryKey: ['sessions', status],
    queryFn: () => api.get<Session[]>(`/api/v1/sessions${status ? `?status=${status}` : ''}`),
  })

  return (
    <>
      <div className="page-head">
        <h1>Sessions</h1>
        <Updated at={q.dataUpdatedAt} />
      </div>
      <Card
        right={
          <select value={status} onChange={(e) => setStatus(e.target.value)}>
            <option value="">All (latest 100)</option>
            <option value="Metering">Metering</option>
            <option value="Started">Started</option>
            <option value="Stopped">Stopped</option>
          </select>
        }
      >
        {q.isLoading && <Loading />}
        {q.error && <ErrorBox error={q.error} />}
        <table>
          <thead>
            <tr>
              <th>#</th>
              <th>Station</th>
              <th>Status</th>
              <th>Started</th>
              <th>Energy</th>
              <th>Stop reason</th>
            </tr>
          </thead>
          <tbody>
            {(q.data ?? []).map((s) => (
              <tr key={s.transaction_id}>
                <td>
                  <Link to={`/sessions/${s.transaction_id}`}>#{s.transaction_id}</Link>
                </td>
                <td>
                  <Link to={`/stations/${s.station_code}`}>{s.station_code}</Link> / {s.connector_no}
                </td>
                <td>
                  <StatusPill status={s.status} /> {s.meter_anomaly && <span className="warn">meter anomaly</span>}
                </td>
                <td className="muted">{fmtTime(s.started_at)}</td>
                <td>{fmtKWh(s.energy_wh)}</td>
                <td>{s.stop_reason ?? '–'}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </Card>
    </>
  )
}