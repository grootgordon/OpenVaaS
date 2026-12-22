import { createContext, useContext, useEffect, useState } from 'react'
import type { Actions } from '../../../sdk/typescript/src/types.ts'
import type { AdminActions } from '../../../sdk/typescript/src/admin-types.ts'
import type { IdentityActions } from '../../../sdk/typescript/src/identity-types.ts'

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
type API = Actions & IdentityActions & Omit<AdminActions, keyof IdentityActions>
export type Action = keyof API | 'ListStorageEndpoints' | 'ListAllJobs' | 'DescribeOperationLogs'
export type Call = <A extends Action>(
  action: A,
  params?: Row,
) => Promise<A extends keyof API ? API[A]['response'] : Row>

export async function post<T>(op: string, data: Row = {}): Promise<T> {
  const response = await fetch('/console/api/' + op, {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json', 'X-OpenVaaS-Console': '1' },
    body: JSON.stringify(data),
  })
  const value = await response.json()
  if (!response.ok) {
    if (response.status === 401 && op === 'call') window.dispatchEvent(new Event('expired'))
    throw new Error([value.Code, value.Message || '请求失败', value.RequestId].filter(Boolean).join(' · '))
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
export function date(value?: string) {
  if (!value || value.startsWith('0001')) return '—'
  return new Date(value).toLocaleString('sv-SE')
}
export const labels: Record<string, string> = {
  Active: '已启用',
  Inactive: '未启用',
  Disabled: '已禁用',
  Paused: '已暂停',
  Submitted: '排队中',
  Transcoding: '处理中',
  Success: '成功',
  Fail: '失败',
  Canceled: '已取消',
  Failed: '失败',
  Skipped: '已跳过',
  Pending: '待发送',
  Running: '执行中',
  Transcode: '转码',
  Snapshot: '截图',
  MediaInfo: '媒体信息',
  Analysis: '媒体分析',
  Normal: '在线',
  Draining: '排空中',
  Drained: '已排空',
  full: '读写',
  readonly: '只读',
  user: '普通用户',
  root: '管理员',
  service: '服务账号',
  own: '自有存储',
  platform: '平台存储',
  Text: '文字',
  Image: '图片',
}
export const options = (items: string[]) => items.map((value) => ({ value, label: labels[value] || value }))
export const pretty = (v: unknown) => JSON.stringify(v, null, 2)
