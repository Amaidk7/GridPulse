import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { Station, api } from '../api'
import { useAuth } from '../auth'
import { Card, ErrorBox, Loading, StatusPill, Updated, ago, isStale, useNow } from '../ui'

export default function StationsPage() {
  const { can } = useAuth()
  const q = useQuery({ queryKey: ['stations'], queryFn: () => api.get<Station[]>('/api/v1/stations') })
  const now = useNow()
  if (q.isLoading) return <Loading />
  if (q.error || !q.data) return <ErrorBox error={q.error} />

  return (
    <>
      <div className="page-head">
        <h1>Stations</h1>
        <Updated at={q.dataUpdatedAt} />
      </div>
      <Card title={`${q.data.length} stations`}>
        <table>
          <thead>
            <tr>
              <th>Station</th>
              <th>Status</th>
              <th>Last heartbeat</th>
              <th>Vendor / model</th>
              <th>Connectors</th>
            </tr>
          </thead>
          <tbody>
            {q.data.map((s) => {
              const stale = isStale(s.connection_status, s.last_seen_at, now)
              return (
                <tr key={s.station_code}>
                  <td>
                    <Link to={`/stations/${s.station_code}`}>{s.station_code}</Link>
                  </td>
                  <td>
                    <StatusPill status={s.connection_status} /> {stale && <StatusPill status="stale" />}
                  </td>
                  <td className={stale ? 'warn' : 'muted'}>{ago(s.last_seen_at, now)}</td>
                  <td>
                    {s.vendor ?? '–'} {s.model ?? ''}
                  </td>
                  <td>{s.connector_count}</td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </Card>
    </>
  )
}