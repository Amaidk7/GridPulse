import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { AlertItem, OverviewData, api } from '../api'
import { useAuth } from '../auth'
import { useLive } from '../live'
import { Card, ErrorBox, Kpi, Loading, StatusPill, Updated, ago, fmtKW, fmtKWh, useNow } from '../ui'

export default function OverviewPage() {
  const { can } = useAuth()
  const q = useQuery({ queryKey: ['overview'], queryFn: () => api.get<OverviewData>('/api/v1/overview') })
  const alerts = useQuery({
    queryKey: ['alerts', 'open'],
    queryFn: () => api.get<AlertItem[]>('/api/v1/alerts?state=open'),
  })
  const { recent } = useLive()
  const now = useNow()

  if (q.isLoading) return <Loading />
  if (q.error || !q.data) return <ErrorBox error={q.error} />
  const o = q.data
  const openAlerts = o.alerts_open.critical + o.alerts_open.major + o.alerts_open.warning
  const faulted = o.connectors['Faulted'] ?? 0

  return (
    <>
      <div className="page-head">
        <h1>Overview</h1>
        <Updated at={q.dataUpdatedAt} />
      </div>

      <div className="kpis">
        <Kpi
          label="Stations online"
          value={`${o.stations.online} / ${o.stations.total}`}
          sub={o.stations.stale > 0 ? `${o.stations.stale} with a stale heartbeat` : 'all heartbeats fresh'}
          tone={o.stations.stale > 0 ? 'warn' : 'good'}
        />
        <Kpi label="Active sessions" value={o.active_sessions} />
        <Kpi label="Energy delivered today (UTC)" value={fmtKWh(o.energy_today_wh)} />
        <Kpi
          label="Open alerts"
          value={openAlerts}
          sub={`${o.alerts_open.critical} critical · ${o.alerts_open.major} major · ${o.alerts_open.warning} warning`}
          tone={o.alerts_open.critical > 0 ? 'bad' : openAlerts > 0 ? 'warn' : 'good'}
        />
        <Kpi label="Faulted connectors" value={faulted} tone={faulted > 0 ? 'bad' : 'good'} />
      </div>

      <div className="grid2">
        <Card title="Site power">
          {o.sites.length === 0 && <p className="muted">No sites.</p>}
          {o.sites.map((s) => {
            const pct = s.available_kw > 0 ? Math.min(100, (s.allocated_kw / s.available_kw) * 100) : 0
            const age = s.calculated_at ? (now - Date.parse(s.calculated_at)) / 1000 : null
            const workerStale = age === null || age > 30
            return (
              <div key={s.id} style={{ marginBottom: 12 }}>
                <div className="row between">
                  <b>{s.name}</b>
                  <span>
                    {fmtKW(s.allocated_kw)} of {fmtKW(s.available_kw)} (limit {fmtKW(s.limit_kw)})
                  </span>
                </div>
                <div className="bar">
                  <div className={`fill ${pct > 90 ? 'hot' : ''}`} style={{ width: `${pct}%` }} />
                </div>
                <div className={workerStale ? 'muted warn' : 'muted'}>
                  {s.active_sessions} sessions · calculated {ago(s.calculated_at, now)}
                  {workerStale ? ' — is the smart-charging worker running?' : ''}
                </div>
              </div>
            )
          })}
          <p>
            <Link to="/power">Open power controls →</Link>
          </p>
        </Card>

        <Card title="Connector status">
          <div className="chips">
            {Object.entries(o.connectors).map(([status, n]) => (
              <span key={status}>
                <StatusPill status={status} /> {n}
              </span>
            ))}
          </div>
        </Card>
      </div>

      <div className="grid2">
        <Card title="Open alerts" right={<Link to="/alerts">all alerts →</Link>}>
          {(alerts.data ?? []).length === 0 && <p className="muted">No open alerts.</p>}
          <table>
            <tbody>
              {(alerts.data ?? []).slice(0, 5).map((a) => (
                <tr key={a.id}>
                  <td>
                    <StatusPill status={a.severity} />
                  </td>
                  <td>
                    <Link to={`/stations/${a.station_code}`}>{a.station_code}</Link>
                  </td>
                  <td>{a.message}</td>
                  <td className="muted">{ago(a.opened_at, now)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </Card>

        <Card title="Live activity">
          {recent.length === 0 && <p className="muted">Waiting for events… (start the simulator)</p>}
          <ul className="feed">
            {recent.map((e, i) => (
              <li key={i}>
                <span className="muted">{ago(e.at, now)}</span>
                <span>{e.summary}</span>
              </li>
            ))}
          </ul>
        </Card>
      </div>
    </>
  )
}