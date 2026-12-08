export class ApiError extends Error {
  status: number
  code: string
  detail: string
  body: any
  constructor(status: number, code: string, detail: string, body: any) {
    super(detail || code)
    this.status = status
    this.code = code
    this.detail = detail
    this.body = body
  }
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    ...init,
    credentials: 'same-origin',
    // X-Requested-With: backend ka CSRF check isi header ko dekhta hai
    headers: { 'Content-Type': 'application/json', 'X-Requested-With': 'gridpulse' },
  })
  const text = await res.text()
  let body: any = null
  if (text) {
    try {
      body = JSON.parse(text)
    } catch {
      body = text
    }
  }
  if (!res.ok) {
    // Session khatam ho gaya: AuthProvider sunta hai aur login page dikhata hai
    if (res.status === 401 && !path.startsWith('/api/v1/auth/')) {
      window.dispatchEvent(new Event('gp-unauthenticated'))
    }
    const isObj = body !== null && typeof body === 'object'
    const code = isObj ? String(body.error ?? 'http_error') : 'http_error'
    const detail = isObj ? String(body.detail ?? res.statusText) : String(body ?? res.statusText)
    throw new ApiError(res.status, code, detail, body)
  }
  return body as T
}

export const api = {
  get: <T>(path: string) => request<T>(path),
  post: <T>(path: string, data?: unknown) =>
    request<T>(path, { method: 'POST', body: data === undefined ? undefined : JSON.stringify(data) }),
  put: <T>(path: string, data?: unknown) =>
    request<T>(path, { method: 'PUT', body: data === undefined ? undefined : JSON.stringify(data) }),
  del: <T>(path: string) => request<T>(path, { method: 'DELETE' }),
}

export function errText(e: unknown): string {
  if (e instanceof ApiError) {
    const b = e.body
    if (b && typeof b === 'object') {
      if (b.detail) return String(b.detail)
      if (b.error) return String(b.error)
    }
    return e.message
  }
  return e instanceof Error ? e.message : String(e)
}

// ---------- Types ----------

export interface OverviewData {
  generated_at: string
  stale_after_seconds: number
  stations: { total: number; online: number; offline: number; stale: number }
  connectors: Record<string, number>
  active_sessions: number
  energy_today_wh: number
  alerts_open: { critical: number; major: number; warning: number }
  sites: {
    id: string
    name: string
    limit_kw: number
    available_kw: number
    allocated_kw: number
    active_sessions: number
    calculated_at: string | null
  }[]
}

export interface Station {
  station_code: string
  vendor: string | null
  model: string | null
  firmware: string | null
  connection_status: string
  last_seen_at: string | null
  connector_count: number
}

export interface Connector {
  connector_no: number
  status: string
  error_code: string
  status_updated_at: string | null
  max_power_kw: number
  transaction_id: number | null
  power_kw: number | null
  allocated_kw: number | null
  constrained: boolean | null
}

export interface StationDetail extends Station {
  site_name: string
  connectors: Connector[]
}

export interface Session {
  transaction_id: number
  station_code: string
  connector_no: number
  status: string
  started_at: string
  stopped_at: string | null
  start_wh: number
  stop_wh: number | null
  energy_wh: number | null
  meter_anomaly: boolean
  stop_reason: string | null
}

export interface Sample {
  sampled_at: string
  measurand: string
  value: number
  unit: string
  anomaly: boolean
}

export interface SessionDetail extends Session {
  samples: Sample[]
}

export interface AlertItem {
  id: string
  station_code: string
  connector_no: number | null
  kind: string
  code: string
  severity: string
  message: string
  occurrences: number
  opened_at: string
  last_occurred_at: string
  acknowledged_at: string | null
  acknowledged_by: string | null
  resolved_at: string | null
}

export interface Site {
  id: string
  name: string
  max_power_kw: number
  timezone: string
}

export interface PowerAllocation {
  transaction_id: number
  station_code: string
  connector_no: number
  requested_kw: number
  allocated_kw: number
  constrained: boolean
  reason: string
  profile_sent_kw: number | null
  profile_command_status: string | null
}

export interface PowerView {
  site_id: string
  site_name: string
  policy: string
  limit_kw: number
  non_ev_load_kw: number
  available_kw: number
  allocated_kw: number
  headroom_kw: number
  active_sessions: number
  constrained_sessions: number
  calculated_at: string | null
  allocations: PowerAllocation[]
}

export interface Reservation {
  id: string
  station_code: string
  connector_no: number
  status: string
  status_reason: string
  requested_by: string
  start_at: string
  end_at: string
  start_local: string
  end_local: string
  timezone: string
  created_at: string
  session_id: string | null
}

export interface TimeWindow {
  start_at: string
  end_at: string
  start_local: string
  end_local: string
  status?: string
}

export interface Availability {
  station_code: string
  connector_no: number
  timezone: string
  from: string
  to: string
  busy: TimeWindow[]
  free: TimeWindow[]
}

export interface TimelineEvent {
  at: string
  source: string
  type: string
  detail: string
}

export interface CommandStatus {
  id: string
  station_code: string
  type: string
  status: string
  requested_by: string
  transaction_id: number | null
  connector_id: number | null
  error: string | null
  created_at: string
  sent_at: string | null
  response_at: string | null
  finished_at: string | null
  confirmed_at: string | null
  timeout_at: string
}



export interface UserItem {
  id: string
  email: string
  role: string
  status: string
  last_login_at: string | null
  created_at: string
}

export interface AuditItem {
  id: string
  actor: string
  action: string
  resource_type: string
  resource_id: string
  metadata: unknown
  created_at: string
}