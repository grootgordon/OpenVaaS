import { createContext, useContext, useLayoutEffect, useState, type ReactNode } from 'react'
import { Button, ConfigProvider, Dropdown } from 'antd'
import { GlobalOutlined } from '@ant-design/icons'
import zh from 'antd/locale/zh_CN'
import en from 'antd/locale/en_US'
import 'dayjs/locale/zh-cn'
import { zhCN, type Messages } from './locales/zh-CN'
import { enUS } from './locales/en-US'

export type { Messages }
export type TextKey = { [K in keyof Messages]: Messages[K] extends string ? K : never }[keyof Messages]

const languages = {
  'zh-CN': { name: '简体中文', antd: zh, messages: zhCN },
  'en-US': { name: 'English', antd: en, messages: enUS },
}
type Locale = keyof typeof languages
const storageKey = 'openvaas.console.locale'
function isLocale(value: string | null): value is Locale {
  return !!value && Object.hasOwn(languages, value)
}
function initialLocale(): Locale {
  try {
    const saved = localStorage.getItem(storageKey)
    if (isLocale(saved)) return saved
  } catch {
    // Storage can be disabled in private browsing.
  }
  return 'zh-CN'
}

function formatters(locale: Locale) {
  const t = languages[locale].messages
  const labels: Record<string, string> = t.labels
  const label = (key: string) => (Object.hasOwn(labels, key) ? labels[key] : key)
  const timestamp = new Intl.DateTimeFormat(locale, {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hourCycle: 'h23',
  })
  const shortTime = new Intl.DateTimeFormat(locale, {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hourCycle: 'h23',
  })
  const format = (formatter: Intl.DateTimeFormat) => (value?: string) => {
    if (!value || value.startsWith('0001')) return '—'
    const date = new Date(value)
    return Number.isNaN(date.getTime()) ? '—' : formatter.format(date)
  }
  const number = new Intl.NumberFormat(locale, { maximumFractionDigits: 1 })
  function size(bytes = 0) {
    if (!bytes) return '0 B'
    const power = Math.min(4, Math.floor(Math.log(bytes) / Math.log(1024)))
    return number.format(bytes / 1024 ** power) + ' ' + ['B', 'KB', 'MB', 'GB', 'TB'][power]
  }
  return {
    t,
    locale,
    label,
    size,
    date: format(timestamp),
    shortDate: format(shortTime),
    options: (items: string[]) => items.map((value) => ({ value, label: label(value) })),
    required: [{ required: true, message: t.required }],
  }
}
const LocaleContext = createContext<ReturnType<typeof formatters> & { select: (key: string) => void }>(null!)
export const useLocale = () => useContext(LocaleContext)

export function LocaleProvider({ children, vod }: { children: ReactNode; vod: boolean }) {
  const [locale, setLocale] = useState(initialLocale)
  const value = formatters(locale)
  useLayoutEffect(() => {
    document.documentElement.lang = locale
    document.title = (vod ? value.t.vodTitle : value.t.mpsTitle) + ' · OpenVaaS'
  }, [locale, vod, value.t])
  const select = (key: string) => {
    if (!isLocale(key)) return
    setLocale(key)
    try {
      localStorage.setItem(storageKey, key)
    } catch {
      // Keep the in-memory selection even if persistence is unavailable.
    }
  }
  return (
    <LocaleContext.Provider value={{ ...value, select }}>
      <ConfigProvider locale={languages[locale].antd}>{children}</ConfigProvider>
    </LocaleContext.Provider>
  )
}

export function LanguageMenu() {
  const { locale, select, t } = useLocale()
  return (
    <Dropdown
      trigger={['click']}
      menu={{
        selectable: true,
        selectedKeys: [locale],
        items: Object.entries(languages).map(([key, { name }]) => ({
          key,
          label: <span lang={key}>{name}</span>,
        })),
        onClick: ({ key }) => select(key),
      }}
    >
      <Button type="text" icon={<GlobalOutlined />} aria-label={t.language} className="language">
        {languages[locale].name}
      </Button>
    </Dropdown>
  )
}
