import { NavLink, Route, Routes } from 'react-router-dom'
import { useAuth } from './auth'
import { useLive } from './live'
import OverviewPage from './pages/OverviewPage'
import StationsPage from './pages/StationsPage'
import StationPage from './pages/StationPage'
import SessionsPage from './pages/SessionsPage'
import SessionPage from './pages/SessionPage'
import AlertsPage from './pages/AlertsPage'
import PowerPage from './pages/PowerPage'
import ReservationsPage from './pages/ReservationsPage'
import SimulatorPage from './pages/SimulatorPage'
import SettingsPage from './pages/SettingsPage'

function LiveBadge() {
  const { connected, live } = useLive()
  if (live) return <span className="live ok">● Live</span>
  return (
    <span className="live bad">
      ● {connected ? 'Stream stalled' : 'Reconnecting'} — data may be stale
    </span>
  )
}

const links: [string, string][] = [
  ['/', 'Overview'],
  ['/stations', 'Stations'],
  ['/sessions', 'Sessions'],
  ['/alerts', 'Alerts'],
  ['/power', 'Power'],
  ['/reservations', 'Reservations'],
  ['/simulator', 'Simulator'],
]

export default function App() {
  const { me, logout, can } = useAuth()
  return (
    <div className="shell">
      <header className="top">
        <div className="brand">⚡ GridPulse</div>
        <nav>
          {links.map(([to, label]) => (
            <NavLink key={to} to={to} end={to === '/'} className={({ isActive }) => (isActive ? 'active' : '')}>
              {label}
            </NavLink>
          ))}
          {(can('user.manage') || can('audit.read')) && (
            <NavLink to="/settings" className={({ isActive }) => (isActive ? 'active' : '')}>
              Settings
            </NavLink>
          )}
        </nav>
        <LiveBadge />
        <span className="who">
          {me?.user.email} · {me?.user.role}
        </span>
        <button onClick={() => logout()}>Log out</button>
      </header>
      <main>
        <Routes>
          <Route path="/" element={<OverviewPage />} />
          <Route path="/stations" element={<StationsPage />} />
          <Route path="/stations/:code" element={<StationPage />} />
          <Route path="/sessions" element={<SessionsPage />} />
          <Route path="/sessions/:tx" element={<SessionPage />} />
          <Route path="/alerts" element={<AlertsPage />} />
          <Route path="/power" element={<PowerPage />} />
          <Route path="/reservations" element={<ReservationsPage />} />
          <Route path="/simulator" element={<SimulatorPage />} />
          <Route path="/settings" element={<SettingsPage />} />
          <Route path="*" element={<p>Page not found</p>} />
        </Routes>
      </main>
    </div>
  )
}