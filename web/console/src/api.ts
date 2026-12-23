import type { Messages } from './i18n'
import { createContext, useContext, useEffect, useState } from 'react'
import type { Actions } from '../../../sdk/typescript/src/types.ts'
import type { AdminActions } from '../../../sdk/typescript/src/admin-types.ts'
import type { IdentityActions } from '../../../sdk/typescript/src/identity-types.ts'

import type { VodActions } from '../../../sdk/typescript/src/vod-types.ts'

export const isVod = document.documentElement.dataset.service === 'VOD'
export const service = isVod ? 'VOD' : 'MPS'
export type Row = Record<string, any>
export type Session = {
  Name: string
  UserId: number
  Role: 'root' | 'user'
  AccessKeyId: string
  Scope: 'full' | 'readonly'
  Expires: string
  Audit: boolean
}
type API = Actions &
  Omit<VodActions, keyof Actions> &
  IdentityActions &
  Omit<AdminActions, keyof IdentityActions>
export type Action = keyof API | 'ListStorageEndpoints' | 'ListAllJobs' | 'DescribeOperationLogs'
export type Call = <A extends Action>(
  action: A,
  params?: Row,
) => Promise<A extends keyof API ? API[A]['response'] : Row>

export async function post<T>(op: string, data: Row = {}, t?: Messages): Promise<T> {
  const response = await fetch('/console/api/' + op, {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json', 'X-OpenVaaS-Console': '1' },
    body: JSON.stringify(data),
  })
  const value = await response.json()
  if (!response.ok) {
    if (response.status === 401 && op === 'call') window.dispatchEvent(new Event('expired'))
    const gateway: Record<string, string> = t?.gateway ?? {}
    const message = Object.hasOwn(gateway, value.Reason) ? gateway[value.Reason] : value.Message
    throw new Error(
      [value.Code, message || t?.requestFailed || response.statusText, value.RequestId]
        .filter(Boolean)
        .join(' · '),
    )
  }
  return value
}

export const Context = createContext<{
  session: Session
  call: Call
  writable: boolean
  refresh: () => void
  revision: number
  selectUser: (user: Row) => void
  open: (action: Action, title: string, row?: Row) => void
  inspect: (title: string, row: Row) => void
}>(null!)
export const useConsole = () => useContext(Context)

// Discard out-of-order responses, including those from a previous account.
export function useQuery<T>(fetcher: () => Promise<T>, key = '') {
  const { revision, call } = useConsole()
  const [state, set] = useState<{ data?: T; error?: string; loading: boolean }>({ loading: true })
  useEffect(() => {
    let active = true
    set((prev) => ({ data: prev.data, loading: true }))
    fetcher()
      .then((data) => {
        if (active) set({ data, loading: false })
      })
      .catch((error) => {
        if (active) set({ error: error.message, loading: false })
      })
    return () => {
      active = false
    }
  }, [revision, call, key])
  return state
}
export const pretty = (v: unknown) => JSON.stringify(v, null, 2)
