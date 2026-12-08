import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { AlertItem, api, errText } from '../api'
import { useAuth } from '../auth'
import { Card, ErrorBox, Loading, StatusPill, Updated, ago, useNow } from '../ui'

export default function AlertsPage() {
  const { can } = useAuth()
  const qc = useQueryClient()
  const now = useNow()
  const [state, setState] = useState<'open' | 'all'>('open')
  const q = useQuery({
    queryKey: ['alerts', state],
    queryFn: () => api.get<AlertItem[]>(`/api/v1/alerts?state=${state}`),
  })
  const ack = useMutation({
    mutationFn: (id: string) => api.post(`/api/v1/alerts/${id}/acknowledge`, { by: 'dashboard' }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['alerts'] }),
  })

  return (
    <>
      <div className="page-head">
        <h1>Alerts</h1>
        <Updated at={q.dataUpdatedAt} />
      </div>
      <Card
        right={
          <select value={state} onChange={(e) => setState(e.target.value as 'open' | 'all')}>
            <option value="open">Open</option>
            <option value="all">Open + history</option>
          </select>
        }
      >
        {q.isLoading && <Loading />}
        {q.error && <ErrorBox error={q.error} />}
        {ack.error && <div className="notice bad">{errText(ack.error)}</div>}
        {q.data && q.data.length === 0 && <p className="muted">Nothing here.</p>}
        <table>
          <thead>
            <tr>
              <th>Severity</th>
              <th>Station</th>
              <th>Alert</th>
              <th>×</th>
              <th>Opened</th>
              <th>State</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {(q.data ?? []).map((a) => (
              <tr key={a.id}>
                <td>
                  <StatusPill status={a.severity} />
                </td>
                <td>
                  <Link to={`/stations/${a.station_code}`}>{a.station_code}</Link>
                  {a.connector_no !== null && ` / ${a.connector_no}`}
                </td>
                <td>
                  <b>{a.code}</b>
                  <div className="muted">{a.message}</div>
                </td>
                <td>{a.occurrences}</td>
                <td className="muted">{ago(a.opened_at, now)}</td>
                <td>
                  {a.resolved_at ? (
                    <span className="muted">resolved {ago(a.resolved_at, now)}</span>
                  ) : a.acknowledged_at ? (
                    <span className="muted">acknowledged by {a.acknowledged_by}</span>
                  ) : (
                    <span className="warn">new</span>
                  )}
                </td>
                <td>
                  {!a.acknowledged_at && !a.resolved_at && (
                    <button disabled={ack.isPending || !can('alert.ack')} onClick={() => ack.mutate(a.id)}>
                      Acknowledge
                    </button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </Card>
    </>
  )
}