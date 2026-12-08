import React from 'react'
import ReactDOM from 'react-dom/client'
import { BrowserRouter } from 'react-router-dom'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import App from './App'
import { AuthProvider, useAuth } from './auth'
import { LiveProvider } from './live'
import LoginPage from './pages/LoginPage'
import './styles.css'

const queryClient = new QueryClient({
  defaultOptions: { queries: { staleTime: 5_000, retry: 1, refetchOnWindowFocus: true } },
})

// Login ke bina na dashboard dikhta hai, na live stream shuru hoti hai
function Gate() {
  const { me, loading } = useAuth()
  if (loading) return <p className="muted" style={{ padding: 24 }}>Loading…</p>
  if (!me) return <LoginPage />
  return (
    <LiveProvider>
      <App />
    </LiveProvider>
  )
}

ReactDOM.createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    <QueryClientProvider client={queryClient}>
      <BrowserRouter>
        <AuthProvider>
          <Gate />
        </AuthProvider>
      </BrowserRouter>
    </QueryClientProvider>
  </React.StrictMode>,
)