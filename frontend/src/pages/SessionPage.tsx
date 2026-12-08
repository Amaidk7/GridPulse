import { useQuery } from '@tanstack/react-query'
import { Link, useParams } from 'react-router-dom'
import { useAuth } from '../auth'
import { CartesianGrid, Line, LineChart, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'
import { SessionDetail, api } from '../api'
import { Card, ErrorBox, Loading, StatusPill, Updated, fmtKWh, fmtTime } from '../ui'

const clock = (v: number) => new Date(v).toLocaleTimeString()

function Chart({ data, unit, color }: { data: { t: number; v: number }[]; unit: string; color: string }) {
  if (data.length === 0) return <p className="muted">No samples yet.</p>
  return (
    <ResponsiveContainer width="100%" height={220}>
      <LineChart data={data}>
        <CartesianGrid strokeDasharray="3 3" />
        <XAxis dataKey="t" type="number" domain={['dataMin', 'dataMax']} tickFormatter={clock} />
        <YAxis unit={` ${unit}`} width={80} />
        <Tooltip labelFormatter={(v) => clock(Number(v))} />
        <Line type="stepAfter" dataKey="v" stroke={color} dot={false} isAnimationActive={false} />
      </LineChart>
    </ResponsiveContainer>
  )
}

export default function SessionPage() {
  const { can } = useAuth()
  const { tx = '' } = useParams()
  const q = useQuery({
    queryKey: ['session', tx],
    queryFn: () => api.get<SessionDetail>(`/api/v1/sessions/${tx}`),
  })
  if (q.isLoading) return <Loading />
  if (q.error || !q.data) return <ErrorBox error={q.error} />
  const s = q.data

  const power = s.samples
    .filter((x) => x.measurand === 'Power.Active.Import')
    .map((x) => ({ t: Date.parse(x.sampled_at), v: x.value / 1000 }))
  const energy = s.samples
    .filter((x) => x.measurand === 'Energy.Active.Import.Register')
    .map((x) => ({ t: Date.parse(x.sampled_at), v: x.value / 1000 }))

  return (
    <>
      <div className="page-head">
        <h1>Session #{s.transaction_id}</h1>
        <Updated at={q.dataUpdatedAt} />
      </div>
      <Card>
        <div className="row">
          <StatusPill status={s.status} />
          <Link to={`/stations/${s.station_code}`}>{s.station_code}</Link> / connector {s.connector_no}
          <span className="muted">started {fmtTime(s.started_at)}</span>
          {s.stopped_at && <span className="muted">· stopped {fmtTime(s.stopped_at)} ({s.stop_reason})</span>}
          <b>{fmtKWh(s.energy_wh)}</b>
        </div>
        {s.meter_anomaly && <div className="notice bad">Meter anomaly: the meter went backwards. Energy not computed.</div>}
      </Card>
      <div className="grid2">
        <Card title="Power (kW)">
          <Chart data={power} unit="kW" color="#2563eb" />
        </Card>
        <Card title="Energy register (kWh)">
          <Chart data={energy} unit="kWh" color="#1a9e5c" />
        </Card>
      </div>
    </>
  )
}