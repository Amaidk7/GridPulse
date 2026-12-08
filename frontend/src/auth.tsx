import { ReactNode, createContext, useContext, useEffect, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { api } from './api'

export interface Me {
  user: { id: string; tenant_id: string; email: string; role: string }
  permissions: string[]
}

interface AuthState {
  me: Me | null
  loading: boolean
  login: (email: string, password: string) => Promise<void>
  logout: () => Promise<void>
  can: (permission: string) => boolean
}

const AuthContext = createContext<AuthState>({
  me: null,
  loading: true,
  login: async () => {},
  logout: async () => {},
  can: () => false,
})
export const useAuth = () => useContext(AuthContext)

export function AuthProvider({ children }: { children: ReactNode }) {
  const qc = useQueryClient()
  const [me, setMe] = useState<Me | null>(null)
  const [loading, setLoading] = useState(true)

  useEffect(() => {
    api
      .get<Me>('/api/v1/auth/me')
      .then(setMe)
      .catch(() => setMe(null))
      .finally(() => setLoading(false))

    // Koi bhi request 401 de to (session expire/revoke) login page dikhao
    const onUnauth = () => {
      setMe(null)
      qc.clear()
    }
    window.addEventListener('gp-unauthenticated', onUnauth)
    return () => window.removeEventListener('gp-unauthenticated', onUnauth)
  }, [qc])

  const login = async (email: string, password: string) => {
    const m = await api.post<Me>('/api/v1/auth/login', { email, password })
    qc.clear() // pichhle user ka cached data nahi dikhna chahiye
    setMe(m)
  }

  const logout = async () => {
    try {
      await api.post('/api/v1/auth/logout')
    } finally {
      setMe(null)
      qc.clear()
    }
  }

  const can = (permission: string) => !!me && me.permissions.includes(permission)

  return <AuthContext.Provider value={{ me, loading, login, logout, can }}>{children}</AuthContext.Provider>
}