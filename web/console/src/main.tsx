import { useCallback, useEffect, useState } from 'react'
import { createRoot } from 'react-dom/client'
import {
  App,
  Avatar,
  Breadcrumb,
  Button,
  ConfigProvider,
  Descriptions,
  Drawer,
  Dropdown,
  Menu,
  Spin,
  Tag,
  Tooltip,
} from 'antd'
import { LanguageMenu, LocaleProvider, useLocale } from './i18n'
import {
  ApiOutlined,
  AppstoreOutlined,
  AuditOutlined,
  CloudServerOutlined,
  ClusterOutlined,
  DashboardOutlined,
  DownOutlined,
  KeyOutlined,
  LogoutOutlined,
  MenuOutlined,
  NotificationOutlined,
  PartitionOutlined,
  ProfileOutlined,
  ReloadOutlined,
  TeamOutlined,
  UserOutlined,
} from '@ant-design/icons'
import Login, { Brand } from './Login'
import { Context, isVod, service, post, type Session, type Action, type Row, type Call } from './api'
import { Resource, Details, Dashboard } from './Resources'
import { Editor, Explorer, type Edit } from './Forms'
import './style.css'
import { VodPage, vodNav } from './Vod'

const nav = [
  {
    title: 'platform',
    items: [
      ['users', 'users', TeamOutlined],
      ['all', 'allJobs', ProfileOutlined],
      ['endpoints', 'endpoints', CloudServerOutlined],
    ],
  },
  {
    title: 'mps',
    items: [
      ['overview', 'overview', DashboardOutlined],
      ['jobs', 'jobs', ProfileOutlined],
      ['pipes', 'pipelines', ClusterOutlined],
      ['templates', 'templates', AppstoreOutlined],
      ['flows', 'workflows', PartitionOutlined],
    ],
  },
  {
    title: 'operations',
    items: [
      ['buckets', 'storage', CloudServerOutlined],
      ['notices', 'notifications', NotificationOutlined],
      ['audit', 'audit', AuditOutlined],
    ],
  },
  {
    title: 'developer',
    items: [
      ['keys', 'keys', KeyOutlined],
      ['explorer', 'explorer', ApiOutlined],
    ],
  },
] as const

function Workspace({ session, logout }: { session: Session; logout: () => void }) {
  const { t, date, label } = useLocale()
  const { modal, message } = App.useApp()
  const root = session.Role === 'root'
  const [target, setTarget] = useState<Row>()
  const [mobile, setMobile] = useState(false)
  const [edit, setEdit] = useState<Edit>()
  const [details, inspect] = useState<{ title: string; row: Row }>()
  const [revision, update] = useState(0)
  const [hash, setHash] = useState(location.hash.slice(1))
  useEffect(() => {
    const change = () => {
      setHash(location.hash.slice(1))
      setMobile(false)
      setEdit(undefined)
      inspect(undefined)
    }
    window.addEventListener('hashchange', change)
    return () => window.removeEventListener('hashchange', change)
  }, [])
  const items = (isVod ? vodNav : nav)
    .map(({ title, items }) => ({
      type: 'group' as const,
      label: t[title],
      children: items
        .filter(([key]) => {
          if (key === 'audit') return session.Audit
          if (['users', 'all', 'endpoints'].includes(key)) return root
          return !root || !!target
        })
        .map(([key, label, Icon]) => ({ key, label: t[label], icon: <Icon /> })),
    }))
    .filter((group) => group.children.length)
  const group = items.find((g) => g.children.some((i) => i.key === hash)) || items[0]
  const current = group.children.find((i) => i.key === hash) || group.children[0]
  const call: Call = useCallback(
    (action: Action, params: Row = {}) => {
      const scoped =
        root &&
        ![
          'CreateUser',
          'GetUser',
          'ListUsers',
          'UpdateUser',
          'DeleteUser',
          'ListAllJobs',
          'ListStorageEndpoints',
          'DescribeOperationLogs',
        ].includes(action)
      return post<any>(
        'call',
        {
          Action: action,
          Params: scoped ? { UserId: target?.UserId, ...params } : params,
        },
        t,
      )
    },
    [root, target, t],
  )
  const sidebar = (
    <>
      <div className="mast">
        <Brand />
        {isVod && <span className="vod-label">VOD</span>}
      </div>
      <Menu
        mode="inline"
        selectedKeys={[current.key]}
        items={items}
        onClick={({ key }) => {
          location.hash = key
          setMobile(false)
        }}
      />
    </>
  )
  const account = () =>
    modal.info({
      title: t.accountInfo,
      width: 480,
      content: (
        <Descriptions
          column={1}
          items={Object.entries({
            [t.account]: session.Name,
            [t.role]: label(session.Role),
            [t.keys]: session.AccessKeyId,
            [t.permissions]: label(session.Scope),
            [t.expires]: date(session.Expires),
          }).map(([label, children]) => ({ label, children, key: label }))}
        />
      ),
    })
  const username = session.Name || session.AccessKeyId
  return (
    <Context.Provider
      value={{
        session,
        call,
        writable: session.Scope === 'full',
        revision,
        refresh: () => update((x) => x + 1),
        selectUser: (user) => {
          setTarget(user)
          location.hash = 'overview'
        },
        open: (action, title, row) => setEdit({ action, title, row }),
        inspect: (title, row) => inspect({ title, row }),
      }}
    >
      <aside>{sidebar}</aside>
      <Drawer
        placement="left"
        size="var(--sidebar-width)"
        open={mobile}
        onClose={() => setMobile(false)}
        closable={false}
        styles={{ body: { padding: 0 } }}
      >
        {sidebar}
      </Drawer>
      <div className="shell">
        <header>
          <Button
            className="mobile"
            aria-label={t.menu}
            type="text"
            icon={<MenuOutlined />}
            onClick={() => setMobile(true)}
          />
          <Breadcrumb items={[{ title: service }, { title: group.label }, { title: current.label }]} />
          <div className="account">
            <LanguageMenu />
            <Tooltip title={t.refresh}>
              <Button
                aria-label={t.refresh}
                icon={<ReloadOutlined />}
                type="text"
                onClick={() => update((x) => x + 1)}
              />
            </Tooltip>
            {session.Scope === 'readonly' && <Tag color="blue">{t.readOnly}</Tag>}
            <Dropdown
              trigger={['click']}
              menu={{
                items: [
                  { label: t.accountInfo, key: 'me', icon: <UserOutlined /> },
                  { label: t.logout, key: 'exit', icon: <LogoutOutlined /> },
                ],
                onClick: async ({ key }) => {
                  if (key === 'me') return account()
                  try {
                    await post('logout', {}, t)
                    location.hash = ''
                    logout()
                  } catch (e) {
                    message.error((e as Error).message)
                  }
                },
              }}
            >
              <button className="profile">
                <Avatar size={30}>{username[0].toUpperCase()}</Avatar>
                <span>{username}</span>
                <DownOutlined />
              </button>
            </Dropdown>
          </div>
        </header>
        <main className="content" key={String(target?.UserId)}>
          {root && target && !['all', 'endpoints', 'audit', 'users'].includes(current.key) && (
            <div className="target">
              {t.managing(target.UserName, target.UserId)}
              <Button
                type="link"
                onClick={() => {
                  setTarget(undefined)
                  location.hash = 'users'
                }}
              >
                {t.switchUser}
              </Button>
            </div>
          )}
          {isVod && !['users', 'keys', 'explorer', 'audit'].includes(current.key) ? (
            <VodPage key={current.key} page={current.key} title={current.label} />
          ) : current.key === 'overview' ? (
            <Dashboard />
          ) : current.key === 'explorer' ? (
            <Explorer />
          ) : (
            <Resource key={current.key} page={current.key} title={current.label} />
          )}
        </main>
      </div>
      {edit && <Editor edit={edit} close={() => setEdit(undefined)} />}
      {details && <Details {...details} close={() => inspect(undefined)} />}
    </Context.Provider>
  )
}

function Root() {
  const [session, setSession] = useState<Session | null>()
  useEffect(() => {
    post<Session>('session')
      .then(setSession)
      .catch(() => setSession(null))
    const clear = () => setSession(null)
    window.addEventListener('expired', clear)
    return () => window.removeEventListener('expired', clear)
  }, [])
  return session === undefined ? (
    <Spin fullscreen />
  ) : session ? (
    <Workspace session={session} logout={() => setSession(null)} />
  ) : (
    <Login onLogin={setSession} />
  )
}
createRoot(document.getElementById('root')!).render(
  <ConfigProvider
    theme={{
      token: {
        colorPrimary: '#345ef3',
        colorText: '#16243c',
        colorTextSecondary: '#68778e',
        colorBorder: '#dbe1eb',
        colorBorderSecondary: '#e9edf4',
        borderRadius: 8,
        controlHeight: 36,
        fontFamily: 'Inter, -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", sans-serif',
      },
      components: {
        Menu: { itemHeight: 41, itemSelectedBg: '#edf2ff' },
        Table: { headerBg: '#f7f9fc', headerColor: '#526279' },
      },
    }}
  >
    <LocaleProvider vod={isVod}>
      <App>
        <Root />
      </App>
    </LocaleProvider>
  </ConfigProvider>,
)
