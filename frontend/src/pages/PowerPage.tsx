import { useEffect, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { useAuth } from '../auth'
import { PowerView, Site, api, errText } from '../api'
import { Card, ErrorBox, Kpi, Loading, StatusPill, Updated, ago, fmtKW, useNow } from '../ui'

const REASONS: Record<string, string> = {
  site_capacity_shared: 'Sharing the site limit with other sessions',
  site_capacity_below_minimum_rate: 'Not enough capacity for the minimum rate: paused',
}

export default function PowerPage() {
  const { can } = useAuth()
  const qc = useQueryClient()
  const now = useNow()
  const sites = useQuery({ queryKey: ['sites'], queryFn: () => api.get<Site[]>('/api/v1/sites') })
  const [siteId, setSiteId] = useState('')
  const sid = siteId || sites.data?.[0]?.id || ''

  const power = useQuery({
    queryKey: ['power', sid],
    queryFn: () => api.get<PowerView>(`/api/v1/sites/${sid}/power`),
    enabled: sid !== '',
  })

  const [policy, setPolicy] = useState('equal_share')
  const [limit, setLimit] = useState('')
  const [nonEV, setNonEV] = useState('')
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null)

  useEffect(() => {
    if (power.data) {
      setPolicy(power.data.policy)
      setLimit(String(power.data.limit_kw))
      setNonEV(String(power.data.non_ev_load_kw))
    }
  }, [power.data?.policy, power.data?.limit_kw, power.data?.non_ev_load_kw])

  const save = useMutation({
    mutationFn: () =>
      api.put(`/api/v1/sites/${sid}/power-policy`, {
        policy,
        site_limit_kw: Number(limit),
        non_ev_load_kw: Number(nonEV),
        updated_by: 'dashboard',
      }),
    onSuccess: () => {
      setMsg({ ok: true, text: 'Saved. The worker applies it within ~5 seconds.' })
      qc.invalidateQueries({ queryKey: ['power'] })
      qc.invalidateQueries({ queryKey: ['sites'] })
    },
    onError: (e) => setMsg({ ok: false, text: errText(e) }),
  })

  if (sites.isLoading) return <Loading />
  if (sites.error) return <ErrorBox error={sites.error} />
  const p = power.data
  const age = p?.calculated_at ? (now - Date.parse(p.calculated_at)) / 1000 : null
  const workerStale = p !== undefined && (age === null || age > 30)
  const pct = p && p.available_kw > 0 ? Math.min(100, (p.allocated_kw / p.available_kw) * 100) : 0

  return (
    <>
      <div className="page-head">
        <h1>Site power</h1>
        <Updated at={power.dataUpdatedAt} />
      </div>

      {(sites.data?.length ?? 0) > 1 && (
        <select value={sid} onChange={(e) => setSiteId(e.target.value)}>
          {sites.data!.map((s) => (
            <option key={s.id} value={s.id}>
              {s.name}
            </option>
          ))}
        </select>
      )}
      {power.error && <ErrorBox error={power.error} />}

      {p && (
        <>
          {workerStale && (
            <div className="notice bad">
              Allocation last calculated {ago(p.calculated_at, now)}. These numbers may be out of date; is the
              smart-charging worker running?
            </div>
          )}
          <div className="kpis">
            <Kpi label="Site limit" value={fmtKW(p.limit_kw)} sub={`non-EV load ${fmtKW(p.non_ev_load_kw)}`} />
            <Kpi label="Available for EVs" value={fmtKW(p.available_kw)} />
            <Kpi label="Allocated" value={fmtKW(p.allocated_kw)} sub={`headroom ${fmtKW(p.headroom_kw)}`} />
            <Kpi
              label="Constrained sessions"
              value={`${p.constrained_sessions} / ${p.active_sessions}`}
              tone={p.constrained_sessions > 0 ? 'warn' : 'good'}
            />
          </div>
          <div className="bar" style={{ marginBottom: 16 }}>
            <div className={`fill ${pct > 90 ? 'hot' : ''}`} style={{ width: `${pct}%` }} />
          </div>

          <Card title={`Allocations (${p.policy})`}>
            {p.allocations.length === 0 && <p className="muted">No active sessions.</p>}
            <table>
              <thead>
                <tr>
                  <th>Session</th>
                  <th>Station</th>
                  <th>Requested</th>
                  <th>Allocated</th>
                  <th>Why</th>
                  <th>Profile</th>
                </tr>
              </thead>
              <tbody>
                {p.allocations.map((a) => (
                  <tr key={a.transaction_id}>
                    <td>
                      <Link to={`/sessions/${a.transaction_id}`}>#{a.transaction_id}</Link>
                    </td>
                    <td>
                      <Link to={`/stations/${a.station_code}`}>{a.station_code}</Link> / {a.connector_no}
                    </td>
                    <td>{fmtKW(a.requested_kw)}</td>
                    <td className={a.constrained ? 'warn' : ''}>
                      <b>{fmtKW(a.allocated_kw)}</b>
                    </td>
                    <td className="muted">{a.constrained ? (REASONS[a.reason] ?? a.reason) : '–'}</td>
                    <td>{a.profile_command_status ? <StatusPill status={a.profile_command_status} /> : '–'}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </Card>
        </>
      )}

      <Card title="Policy">
        <div className="row">
          <label>
            Policy
            <select value={policy} onChange={(e) => setPolicy(e.target.value)}>
              <option value="equal_share">equal_share</option>
              <option value="priority">priority</option>
            </select>
          </label>
          <label>
            Site limit (kW)
            <input value={limit} onChange={(e) => setLimit(e.target.value)} style={{ width: 100 }} />
          </label>
          <label>
            Non-EV load (kW)
            <input value={nonEV} onChange={(e) => setNonEV(e.target.value)} style={{ width: 100 }} />
          </label>
          <button className="primary" disabled={save.isPending || sid === '' || !can('power.policy.write')} onClick={() => save.mutate()}>
            Save policy
          </button>
        </div>
        {msg && <div className={`notice ${msg.ok ? 'ok' : 'bad'}`}>{msg.text}</div>}
      </Card>
    </>
  )
}