import { FormEvent, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { AuditItem, Station, UserItem, api, errText } from '../api'
import { useAuth } from '../auth'
import { Card, ErrorBox, StatusPill, Updated, fmtTime } from '../ui'

const ROLES = ['operator', 'site_manager', 'support_engineer', 'tenant_admin']

function UsersSection() {
  const qc = useQueryClient()
  const q = useQuery({ queryKey: ['users'], queryFn: () => api.get<UserItem[]>('/api/v1/users') })
  const [email, setEmail] = useState('')
  const [role, setRole] = useState('operator')
  const [password, setPassword] = useState('')
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null)

  const create = useMutation({
    mutationFn: () => api.post('/api/v1/users', { email, role, password }),
    onSuccess: () => {
      setMsg({ ok: true, text: 'User created.' })
      setEmail('')
      setPassword('')
      qc.invalidateQueries({ queryKey: ['users'] })
    },
    onError: (e) => setMsg({ ok: false, text: errText(e) }),
  })
  const toggle = useMutation({
    mutationFn: (u: UserItem) => api.post(`/api/v1/users/${u.id}/${u.status === 'active' ? 'disable' : 'enable'}`),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['users'] }),
    onError: (e) => setMsg({ ok: false, text: errText(e) }),
  })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    create.mutate()
  }

  return (
    <Card title="Users" right={<Updated at={q.dataUpdatedAt} />}>
      {q.error && <ErrorBox error={q.error} />}
      <table>
        <thead>
          <tr>
            <th>Email</th>
            <th>Role</th>
            <th>Status</th>
            <th>Last login</th>
            <th />
          </tr>
        </thead>
        <tbody>
          {(q.data ?? []).map((u) => (
            <tr key={u.id}>
              <td>{u.email}</td>
              <td>{u.role}</td>
              <td>
                <StatusPill status={u.status === 'active' ? 'online' : 'offline'} /> {u.status}
              </td>
              <td className="muted">{fmtTime(u.last_login_at)}</td>
              <td>
                <button disabled={toggle.isPending} onClick={() => toggle.mutate(u)}>
                  {u.status === 'active' ? 'Disable' : 'Enable'}
                </button>
              </td>
            </tr>
          ))}
        </tbody>
      </table>

      <form className="row" style={{ marginTop: 12 }} onSubmit={submit}>
        <label>
          Email
          <input type="email" value={email} onChange={(e) => setEmail(e.target.value)} required />
        </label>
        <label>
          Role
          <select value={role} onChange={(e) => setRole(e.target.value)}>
            {ROLES.map((r) => (
              <option key={r}>{r}</option>
            ))}
          </select>
        </label>
        <label>
          Password (10+ chars)
          <input type="password" value={password} onChange={(e) => setPassword(e.target.value)} required />
        </label>
        <button className="primary" type="submit" disabled={create.isPending}>
          Create user
        </button>
      </form>
      {msg && <div className={`notice ${msg.ok ? 'ok' : 'bad'}`}>{msg.text}</div>}
    </Card>
  )
}

function CredentialsSection() {
  const stations = useQuery({ queryKey: ['stations'], queryFn: () => api.get<Station[]>('/api/v1/stations') })
  const [code, setCode] = useState('')
  const sel = code || stations.data?.[0]?.station_code || ''
  const [secret, setSecret] = useState<string | null>(null)
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null)

  const rotate = useMutation({
    mutationFn: () => api.post<{ password: string }>(`/api/v1/stations/${encodeURIComponent(sel)}/credentials/rotate`),
    onSuccess: (r) => {
      setSecret(r.password)
      setMsg(null)
    },
    onError: (e) => {
      setSecret(null)
      setMsg({ ok: false, text: errText(e) })
    },
  })
  const revoke = useMutation({
    mutationFn: () => api.post(`/api/v1/stations/${encodeURIComponent(sel)}/credentials/revoke`),
    onSuccess: () => {
      setSecret(null)
      setMsg({ ok: true, text: `Credentials of ${sel} revoked. It cannot connect until you rotate them.` })
    },
    onError: (e) => setMsg({ ok: false, text: errText(e) }),
  })

  return (
    <Card title="Station credentials">
      <p className="muted">
        Rotating gives a new password (shown only once) and disconnects the station within ~10 seconds. Revoking blocks
        the station until you rotate.
      </p>
      <div className="row">
        <select value={sel} onChange={(e) => setCode(e.target.value)}>
          {(stations.data ?? []).map((s) => (
            <option key={s.station_code} value={s.station_code}>
              {s.station_code}
            </option>
          ))}
        </select>
        <button
          disabled={rotate.isPending || sel === ''}
          onClick={() => window.confirm(`Rotate credentials of ${sel}? The current password stops working.`) && rotate.mutate()}
        >
          Rotate
        </button>
        <button
          className="danger"
          disabled={revoke.isPending || sel === ''}
          onClick={() => window.confirm(`Revoke credentials of ${sel}? It will be disconnected.`) && revoke.mutate()}
        >
          Revoke
        </button>
      </div>
      {secret && (
        <div className="notice ok">
          New password for <b>{sel}</b> (copy it now, it is not stored anywhere):
          <div>
            <code>{secret}</code>
          </div>
        </div>
      )}
      {msg && <div className={`notice ${msg.ok ? 'ok' : 'bad'}`}>{msg.text}</div>}
    </Card>
  )
}

function AuditSection() {
  const q = useQuery({ queryKey: ['audit'], queryFn: () => api.get<AuditItem[]>('/api/v1/audit-logs?limit=100') })
  return (
    <Card title="Audit log" right={<Updated at={q.dataUpdatedAt} />}>
      {q.error && <ErrorBox error={q.error} />}
      <table>
        <thead>
          <tr>
            <th>When</th>
            <th>Who</th>
            <th>Action</th>
            <th>Resource</th>
          </tr>
        </thead>
        <tbody>
          {(q.data ?? []).map((a) => (
            <tr key={a.id}>
              <td className="muted">{fmtTime(a.created_at)}</td>
              <td>{a.actor}</td>
              <td>{a.action}</td>
              <td className="muted">
                {a.resource_type} {a.resource_id.slice(0, 8)}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </Card>
  )
}

export default function SettingsPage() {
  const { can } = useAuth()
  return (
    <>
      <div className="page-head">
        <h1>Settings</h1>
      </div>
      {can('user.manage') && <UsersSection />}
      {can('station.credentials') && <CredentialsSection />}
      {can('audit.read') && <AuditSection />}
      {!can('user.manage') && !can('audit.read') && <p className="muted">Your role has no settings to manage.</p>}
    </>
  )
}