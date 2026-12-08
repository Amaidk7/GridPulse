import { useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { Link, useParams } from 'react-router-dom'
import { useAuth } from '../auth'
import { CommandStatus, StationDetail, TimelineEvent, api, errText } from '../api'
import { Card, ErrorBox, Loading, StatusPill, Updated, ago, fmtKW, fmtTime, isStale, useNow } from '../ui'

const FINAL = ['accepted', 'rejected', 'failed', 'timed_out']

// Command bhejne ke baad uska status tab tak poll hota hai jab tak final na ho
function CommandTracker({ id }: { id: string }) {
  const q = useQuery({
    queryKey: ['command', id],
    queryFn: () => api.get<CommandStatus>(`/api/v1/commands/${id}`),
    refetchInterval: (query) => {
      const s = query.state.data?.status
      return s && FINAL.includes(s) ? false : 1000
    },
  })
  if (!q.data) return <p className="muted">Command sent…</p>
  const c = q.data
  return (
    <div className="notice ok">
      {c.type}: <StatusPill status={c.status} />
      {c.error && <span> · {c.error}</span>}
      {c.status === 'accepted' && (
        <span>
          {' '}
          · {c.confirmed_at ? 'effect confirmed by the station ✓' : 'station accepted; effect not confirmed yet'}
        </span>
      )}
    </div>
  )
}

export default function StationPage() {
  const { can } = useAuth()
  const { code = '' } = useParams()
  const now = useNow()
  const [tag, setTag] = useState('TAG-DRIVER-1')
  const [commandId, setCommandId] = useState<string | null>(null)
  const [cmdError, setCmdError] = useState<string | null>(null)

  const q = useQuery({
    queryKey: ['station', code],
    queryFn: () => api.get<StationDetail>(`/api/v1/stations/${encodeURIComponent(code)}`),
  })
  const tl = useQuery({
    queryKey: ['timeline', code],
    queryFn: () => api.get<TimelineEvent[]>(`/api/v1/stations/${encodeURIComponent(code)}/events?limit=40`),
  })

  const send = useMutation({
    mutationFn: (body: object) =>
      api.post<{ command_id: string }>(`/api/v1/stations/${encodeURIComponent(code)}/commands`, body),
    onSuccess: (r) => {
      setCommandId(r.command_id)
      setCmdError(null)
    },
    onError: (e) => {
      setCommandId(null)
      setCmdError(errText(e))
    },
  })

  if (q.isLoading) return <Loading />
  if (q.error || !q.data) return <ErrorBox error={q.error} />
  const st = q.data
  const stale = isStale(st.connection_status, st.last_seen_at, now)

  return (
    <>
      <div className="page-head">
        <h1>{st.station_code}</h1>
        <Updated at={q.dataUpdatedAt} />
      </div>

      <Card>
        <div className="row">
          <StatusPill status={st.connection_status} />
          {stale && <StatusPill status="stale" />}
          <span className={stale ? 'warn' : 'muted'}>last heartbeat {ago(st.last_seen_at, now)}</span>
          <span className="muted">
            · {st.vendor ?? '–'} {st.model ?? ''} · fw {st.firmware ?? '–'} · {st.site_name}
          </span>
        </div>
        {stale && (
          <div className="notice bad">
            No heartbeat for over 90s. The status shown above may no longer be true.
          </div>
        )}
      </Card>

      <div className="grid2">
        {st.connectors.map((c) => (
          <Card key={c.connector_no} title={`Connector ${c.connector_no}`} right={<StatusPill status={c.status} />}>
            {c.error_code !== 'NoError' && <div className="warn">error: {c.error_code}</div>}
            <div className="muted">max {fmtKW(c.max_power_kw)}</div>
            {c.transaction_id !== null ? (
              <>
                <p>
                  Session <Link to={`/sessions/${c.transaction_id}`}>#{c.transaction_id}</Link> · drawing{' '}
                  <b>{fmtKW(c.power_kw)}</b>
                  {c.allocated_kw !== null && (
                    <span className={c.constrained ? 'warn' : ''}>
                      {' '}
                      · allocated {fmtKW(c.allocated_kw)}
                      {c.constrained ? ' (limited by site)' : ''}
                    </span>
                  )}
                </p>
                <button
                  className="danger"
                  disabled={send.isPending || !can('command.send')}
                  onClick={() =>
                    send.mutate({
                      type: 'RemoteStopTransaction',
                      transaction_id: c.transaction_id,
                      requested_by: 'dashboard',
                    })
                  }
                >
                  Remote stop
                </button>
              </>
            ) : (
              <div className="row">
                <input value={tag} onChange={(e) => setTag(e.target.value)} style={{ width: 140 }} />
                <button
                  className="primary"
                  disabled={send.isPending || !can('command.send')}
                  onClick={() =>
                    send.mutate({
                      type: 'RemoteStartTransaction',
                      connector_id: c.connector_no,
                      id_tag: tag,
                      requested_by: 'dashboard',
                    })
                  }
                >
                  Remote start
                </button>
              </div>
            )}
          </Card>
        ))}
      </div>

      {cmdError && <div className="notice bad">{cmdError}</div>}
      {commandId && <CommandTracker id={commandId} />}

      <Card title="Timeline" right={<Updated at={tl.dataUpdatedAt} />}>
        {tl.error && <ErrorBox error={tl.error} />}
        <table>
          <thead>
            <tr>
              <th>When</th>
              <th>Source</th>
              <th>Type</th>
              <th>Detail</th>
            </tr>
          </thead>
          <tbody>
            {(tl.data ?? []).map((e, i) => (
              <tr key={i}>
                <td className="muted">{fmtTime(e.at)}</td>
                <td>{e.source}</td>
                <td>{e.type}</td>
                <td>{e.detail}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </Card>
    </>
  )
}