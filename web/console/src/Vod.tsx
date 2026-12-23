import { useLocale, type TextKey } from './i18n'
import { useState } from 'react'
import {
  Alert,
  App,
  Button,
  Descriptions,
  Empty,
  Input,
  Progress,
  Space,
  Spin,
  Table,
  Tabs,
  Tag,
  Typography,
} from 'antd'
import {
  ApiOutlined,
  AppstoreOutlined,
  AuditOutlined,
  BarChartOutlined,
  CloudOutlined,
  CloudUploadOutlined,
  DashboardOutlined,
  DatabaseOutlined,
  FileImageOutlined,
  FolderOpenOutlined,
  GlobalOutlined,
  KeyOutlined,
  LinkOutlined,
  NotificationOutlined,
  PlaySquareOutlined,
  PlusOutlined,
  ProfileOutlined,
  SyncOutlined,
  TeamOutlined,
} from '@ant-design/icons'
import { useConsole, useQuery, type Action, type Row } from './api'
import { VodUpload, type UploadKind } from './VodUpload'
import { duration, State, useAutoRefresh, VideoLibrary } from './VodMedia'
import './vod.css'

export const vodNav = [
  { title: 'platform', items: [['users', 'users', TeamOutlined]] },
  {
    title: 'vod',
    items: [
      ['overview', 'overview', DashboardOutlined],
      ['videos', 'videos', PlaySquareOutlined],
      ['assets', 'assets', FileImageOutlined],
      ['categories', 'categories', FolderOpenOutlined],
    ],
  },
  {
    title: 'delivery',
    items: [
      ['tasks', 'tasks', ProfileOutlined],
      ['groups', 'groups', AppstoreOutlined],
      ['domains', 'domains', GlobalOutlined],
      ['cache', 'cache', CloudOutlined],
      ['usage', 'usage', BarChartOutlined],
    ],
  },
  {
    title: 'devOps',
    items: [
      ['callbacks', 'callbacks', NotificationOutlined],
      ['keys', 'keys', KeyOutlined],
      ['audit', 'audit', AuditOutlined],
      ['explorer', 'explorer', ApiOutlined],
    ],
  },
] as const

const pages: Record<string, [string, TextKey][]> = {
  assets: [
    ['images', 'images'],
    ['files', 'files'],
  ],
  tasks: [
    ['transcodes', 'transcodeJobs'],
    ['snapshots', 'snapshotJobs'],
    ['pull', 'urlJobs'],
  ],
  groups: [
    ['templates', 'templateGroup'],
    ['watermarks', 'watermarkTemplates'],
  ],
  cache: [
    ['refresh', 'purges'],
    ['preload', 'preloads'],
  ],
}
type ResourceInfo = {
  action: Action
  list: string
  id: string
  fields: string[]
  create?: [Action, TextKey]
  edit?: Action
  remove?: Action
  local?: boolean
}
const resources: Record<string, ResourceInfo> = {
  categories: {
    action: 'GetCategories',
    list: 'CategoryList',
    id: 'CategoryId',
    fields: ['CategoryName', 'CategoryId', 'Level', 'SortValue', 'CreationTime'],
    local: true,
    create: ['AddCategory', 'newCategory'],
    edit: 'UpdateCategory',
    remove: 'DeleteCategory',
  },
  images: {
    action: 'ListImages',
    list: 'ImageList',
    id: 'ImageId',
    fields: ['URL', 'Title', 'Format', 'Size', 'CreationTime'],
    edit: 'UpdateImageInfo',
    remove: 'DeleteImage',
  },
  files: {
    action: 'ListAttachedFiles',
    list: 'AttachedFileList',
    id: 'FileId',
    fields: ['FileName', 'VideoId', 'Size', 'Status', 'CreationTime'],
    edit: 'UpdateAttachedFileInfo',
    remove: 'DeleteAttachedFiles',
  },
  pull: {
    action: 'ListURLUploadJobs',
    list: 'URLUploadInfoList',
    id: 'UploadJobId',
    fields: ['UploadJobId', 'Title', 'VideoId', 'Status', 'CreationTime', 'ErrorMessage'],
  },
  deliveries: {
    action: 'ListVodCallbacks',
    list: 'CallbackList',
    id: 'CallbackId',
    fields: ['EventType', 'EventId', 'VideoId', 'Status', 'Attempts', 'ErrorMessage', 'ModificationTime'],
  },
  templates: {
    action: 'ListTranscodeTemplateGroups',
    list: 'TranscodeTemplateGroupList',
    id: 'TranscodeTemplateGroupId',
    fields: ['Name', 'TranscodeTemplateGroupId', 'TranscodeTemplateList', 'IsDefault', 'CreationTime'],
    create: ['CreateTranscodeTemplateGroup', 'newGroup'],
    edit: 'UpdateTranscodeTemplateGroup',
    remove: 'DeleteTranscodeTemplateGroup',
  },
  watermarks: {
    action: 'ListWatermark',
    list: 'WatermarkList',
    id: 'WatermarkId',
    fields: ['Name', 'WatermarkId', 'WatermarkConfig', 'CreationTime'],
    create: ['AddWatermark', 'addWatermark'],
    edit: 'UpdateWatermark',
    remove: 'DeleteWatermark',
  },
  transcodes: {
    action: 'ListTranscodeTask',
    list: 'TranscodeTaskList',
    id: 'TaskId',
    fields: ['TaskId', 'VideoId', 'TemplateGroupId', 'Status', 'CreationTime', 'ErrorMessage'],
  },
  snapshots: {
    action: 'ListSnapshotJob',
    list: 'SnapshotJobList',
    id: 'JobId',
    fields: ['JobId', 'VideoId', 'SnapshotType', 'Status', 'CreationTime', 'ErrorMessage'],
  },
  domains: {
    action: 'ListVodDomain',
    list: 'DomainList',
    id: 'DomainName',
    fields: ['DomainName', 'DomainStatus', 'SourceType', 'Cname', 'GmtCreated'],
    create: ['AddVodDomain', 'addDomain'],
    edit: 'UpdateVodDomain',
    remove: 'DeleteVodDomain',
  },
  refresh: {
    action: 'DescribeVodRefreshTasks',
    list: 'RefreshTaskList',
    id: 'TaskId',
    fields: ['ObjectPath', 'DomainName', 'ObjectType', 'Status', 'CreationTime'],
    create: ['RefreshVodObjectCaches', 'purge'],
  },
  preload: {
    action: 'DescribeVodPreloadTasks',
    list: 'PreloadTaskList',
    id: 'TaskId',
    fields: ['ObjectPath', 'DomainName', 'Status', 'CreationTime'],
    create: ['PreloadVodObjectCaches', 'preload'],
  },
  usage: {
    action: 'DescribeVodUsageData',
    list: 'UsageDataList',
    id: 'Date',
    fields: ['Date', 'StorageBytes', 'TranscodeSeconds', 'CDNTrafficBytes', 'CDNRequests'],
    local: true,
  },
}
const fieldNames: Record<string, TextKey> = {
  UploadJobId: 'importId',
  EventType: 'events',
  EventId: 'eventId',
  Attempts: 'deliveries',
  ModificationTime: 'updated',
  CategoryName: 'categoryName',
  CategoryId: 'categoryId',
  Level: 'level',
  SortValue: 'sortOrder',
  CreationTime: 'created',
  Title: 'title',
  URL: 'preview',
  Format: 'format',
  Size: 'fileSize',
  FileName: 'fileName',
  VideoId: 'videoId',
  Status: 'status',
  Name: 'name',
  TranscodeTemplateGroupId: 'groupId',
  TranscodeTemplateList: 'outputs',
  IsDefault: 'default',
  WatermarkId: 'watermarkId',
  WatermarkConfig: 'type',
  TaskId: 'taskId',
  JobId: 'jobId',
  SnapshotType: 'snapshotType',
  TemplateGroupId: 'groupId',
  ErrorMessage: 'errorMessage',
  DomainName: 'domain',
  DomainStatus: 'status',
  SourceType: 'origin',
  Cname: 'cname',
  GmtCreated: 'created',
  ObjectPath: 'path',
  ObjectType: 'objectType',
  Date: 'utcDate',
  StorageBytes: 'storageSpace',
  TranscodeSeconds: 'transcodeSeconds',
  CDNTrafficBytes: 'traffic',
  CDNRequests: 'requests',
}
function renderField({ t, date, size, label, locale }: ReturnType<typeof useLocale>, key: string, v: any) {
  if (v == null || v === '') return '—'
  if (['Status', 'DomainStatus'].includes(key)) return <State value={v} />
  if (['CreationTime', 'GmtCreated', 'ModificationTime'].includes(key)) return date(v)
  if (['Size', 'StorageBytes', 'CDNTrafficBytes'].includes(key)) return size(v)
  if (key === 'TranscodeSeconds')
    return Number(v).toLocaleString(locale, { minimumFractionDigits: 1, maximumFractionDigits: 1 })
  if (key === 'SnapshotType' && v === 'Normal') return t.normalSnapshot
  if (key === 'IsDefault') return v ? <Tag color="blue">{t.default}</Tag> : '—'
  if (key === 'TranscodeTemplateList')
    return v.map((t: Row) => (
      <Tag key={t.Definition}>
        {t.Definition} · {t.Container.toUpperCase()}
      </Tag>
    ))
  if (key === 'WatermarkConfig') return label(v.Type)
  if (key === 'URL')
    return (
      <a href={v} target="_blank" rel="noreferrer">
        <img alt={t.imagePreview} className="vod-image" src={v} />
      </a>
    )
  if (key.endsWith('Id') && typeof v === 'string' && v.length > 15)
    return (
      <Typography.Text ellipsis copyable>
        {v}
      </Typography.Text>
    )
  return ['SourceType', 'SnapshotType', 'EventType', 'ObjectType'].includes(key) ? label(v) : v
}
function ResourceTable({ tab, compact = false }: { tab: string; compact?: boolean }) {
  const i18n = useLocale()
  const { t } = i18n
  const { call, inspect, open, writable, refresh } = useConsole()
  const { message, modal } = App.useApp()
  const def = resources[tab]
  const [page, setPage] = useState(1)
  const [search, filter] = useState('')
  const key =
    tab === 'domains'
      ? 'DomainName'
      : tab === 'pull'
        ? 'UploadJobId'
        : tab === 'deliveries'
          ? 'Status'
          : 'VideoId'
  const params = {
    ...(!def.local && { PageNo: page, PageSize: compact ? 5 : 10 }),
    ...(search && { [key]: search }),
  }
  const { data, loading, error } = useQuery(
    async (): Promise<Row> => call(def.action, params),
    JSON.stringify(params),
  )
  const rows: Row[] = data?.[def.list] || []
  useAutoRefresh(rows.some((r) => ['processing', 'submitted', 'pending', 'Pending'].includes(r.Status)))
  const remove = (row: Row) =>
    modal.confirm({
      title: t.confirmDelete,
      content: row.Name || row.CategoryName || row.Title || row[def.id],
      okButtonProps: { danger: true },
      onOk: async () => {
        try {
          await call(def.remove!, tab === 'files' ? { FileIds: [row.FileId] } : { [def.id]: row[def.id] })
          if (rows.length === 1 && page > 1) setPage(page - 1)
          refresh()
          message.success(t.deleted)
        } catch (e) {
          message.error((e as Error).message)
          throw e
        }
      },
    })
  const details = async (row: Row) => {
    try {
      if (tab === 'domains') {
        const args = { DomainName: row.DomainName }
        const cfg = await call('DescribeVodDomainConfigs', args)
        const usage = await call('DescribeVodDomainUsageData', args)
        inspect(t.domainDetails, { ...row, ...cfg, ...usage })
      } else inspect(t.detailTitle, row)
    } catch (e) {
      message.error((e as Error).message)
    }
  }
  const retry = (row: Row) =>
    modal.confirm({
      title: t.retryEvent,
      content: t.retryEventTip,
      okText: t.redeliver,
      onOk: async () => {
        try {
          await call('RetryVodCallback', { CallbackId: row.CallbackId })
          if (rows.length === 1 && search && page > 1) setPage(page - 1)
          refresh()
          message.success(t.requeued)
        } catch (e) {
          message.error((e as Error).message)
          throw e
        }
      },
    })
  const ops = (row: Row) => (
    <Space wrap size={0}>
      <Button type="link" onClick={() => details(row)}>
        {t.details}
      </Button>
      {writable && !compact && (
        <>
          {tab === 'deliveries' && row.Status === 'Failed' && (
            <Button type="link" onClick={() => retry(row)}>
              {t.retry}
            </Button>
          )}
          {def.edit && (
            <Button type="link" onClick={() => open(def.edit!, t.edit, row)}>
              {t.edit}
            </Button>
          )}
          {tab === 'domains' && (
            <Button
              type="link"
              onClick={() =>
                open('BatchSetVodDomainConfigs', t.domainConfig, { DomainNames: [row.DomainName] })
              }
            >
              {t.configure}
            </Button>
          )}
          {def.remove && (
            <Button type="link" danger onClick={() => remove(row)}>
              {t.remove}
            </Button>
          )}
        </>
      )}
    </Space>
  )
  const fields = compact ? ['VideoId', 'TemplateGroupId', 'Status', 'CreationTime'] : def.fields
  return (
    <>
      {error && <Alert type="error" showIcon title={error} />}
      {!compact && ['transcodes', 'snapshots', 'domains', 'files', 'pull'].includes(tab) && (
        <div className="vod-filters">
          <Input.Search
            allowClear
            style={{ width: 320 }}
            placeholder={
              key === 'DomainName' ? t.searchDomain : key === 'UploadJobId' ? t.searchImport : t.searchVideo
            }
            onSearch={(v) => {
              filter(v.trim())
              setPage(1)
            }}
          />
        </div>
      )}
      {tab === 'deliveries' && (
        <div className="panel-head">
          <h2>{t.eventLog}</h2>
          <Button
            type="link"
            onClick={() => {
              filter(search ? '' : 'Failed')
              setPage(1)
            }}
          >
            {search ? t.allRecords : t.failuresOnly}
          </Button>
        </div>
      )}
      {tab === 'usage' && <p className="vod-note">{t.usageNote}</p>}
      <Table<Row>
        size={compact ? 'small' : 'middle'}
        rowKey={def.id}
        dataSource={rows}
        loading={loading && !data}
        scroll={{ x: compact ? 660 : Math.max(780, fields.length * 160 + 160) }}
        expandable={{ childrenColumnName: 'SubCategories', defaultExpandAllRows: true }}
        pagination={
          compact || tab === 'categories'
            ? false
            : {
                current: page,
                total: def.local ? rows.length : data?.Total,
                pageSize: 10,
                showSizeChanger: false,
                onChange: setPage,
                hideOnSinglePage: true,
              }
        }
        columns={[
          ...fields.map((f) => ({
            title: t[fieldNames[f]],
            dataIndex: f,
            ellipsis: true,
            width: ['CreationTime', 'GmtCreated', 'ModificationTime'].includes(f)
              ? 184
              : ['VideoId', 'TaskId', 'JobId'].includes(f)
                ? 170
                : undefined,
            render: (v: any) => renderField(i18n, f, v),
          })),
          ...(tab === 'usage'
            ? []
            : [
                {
                  title: t.actions,
                  width:
                    writable && (def.edit || tab === 'deliveries')
                      ? tab === 'domains'
                        ? 272
                        : 200
                      : writable && def.remove && !compact
                        ? 146
                        : 92,
                  render: (_: unknown, r: Row) => ops(r),
                },
              ]),
        ]}
      />
    </>
  )
}

function Overview({ resume }: { resume: (id: string) => void }) {
  const { t, size } = useLocale()
  const { call } = useConsole()
  const { data, error, loading } = useQuery(() => call('GetVodOverview'))
  const metrics = [
    [PlaySquareOutlined, t.totalVideos, data?.VideoCount, 'videos'],
    [DatabaseOutlined, t.storageUsed, size(data?.StorageBytes), 'usage'],
    [SyncOutlined, t.activeJobs, data?.ActiveJobs, 'tasks'],
    [GlobalOutlined, t.activeDomains, data?.EnabledDomains, 'domains'],
  ] as const
  return (
    <>
      {error && <Alert type="error" title={error} />}
      <Spin spinning={loading && !data}>
        <div className="metrics">
          {metrics.map(([Icon, label, value, path], i) => (
            <a href={'#' + path} key={label} className="panel metric">
              <span className={'metric-icon vod-tone-' + i}>
                <Icon />
              </span>
              <div>
                {label}
                <strong>{data ? value : '—'}</strong>
              </div>
            </a>
          ))}
        </div>
      </Spin>
      <div className="vod-recent">
        <VideoLibrary recent resume={resume} />
      </div>
      <div className="vod-bottom">
        <section className="panel">
          <div className="panel-head">
            <h2>{t.recentTranscodes}</h2>
            <Button type="link" href="#tasks">
              {t.allJobs} →
            </Button>
          </div>
          <ResourceTable tab="transcodes" compact />
        </section>
        <section className="panel">
          <div className="panel-head">
            <h2>{t.quotas}</h2>
            <Button type="link" href="#usage">
              {t.usageDetails} →
            </Button>
          </div>
          {data && (
            <>
              {[
                [data.StorageBytes, data.StorageQuotaBytes, t.storageSpace],
                [data.TranscodeSeconds, data.TranscodeQuotaSeconds, t.monthlyTranscoding],
              ].map(([used, quota, label], i) => {
                const unit = i === 0 ? size : (v: number) => (v ? duration(v) : '00:00')
                return (
                  <div key={label} className="vod-quota">
                    <div>
                      {label}
                      <strong>
                        {unit(+used)} / {quota ? unit(+quota) : t.unlimited}
                      </strong>
                    </div>
                    {!!quota && <Progress percent={Math.min(100, (+used / +quota) * 100)} showInfo={false} />}
                  </div>
                )
              })}
              <div className="vod-quota">
                <div>
                  {t.pendingUploads}
                  <a href="#videos">{data.PendingUploads}</a>
                </div>
              </div>
              <div className="vod-quota">
                <div>
                  {t.failedEvents}
                  <a href="#callbacks">{data.FailedCallbacks}</a>
                </div>
              </div>
            </>
          )}
        </section>
      </div>
    </>
  )
}

function Callbacks() {
  const { t, locale, label } = useLocale()
  const { call, writable, open, refresh } = useConsole()
  const { modal, message } = App.useApp()
  const { data, error, loading } = useQuery(async () => (await call('GetMessageCallback')).MessageCallback)
  const disable = () =>
    modal.confirm({
      title: t.stopCallbacks,
      onOk: async () => {
        try {
          await call('SetMessageCallback', { CallbackURL: '' })
          refresh()
        } catch (e) {
          message.error((e as Error).message)
          throw e
        }
      },
    })
  return (
    <section className="panel">
      <div className="panel-head">
        <h2>{t.webhook}</h2>
        {writable && (
          <Space wrap>
            {data?.CallbackURL && (
              <Button danger onClick={disable}>
                {t.disableCallback}
              </Button>
            )}
            <Button type="primary" onClick={() => open('SetMessageCallback', t.setCallback, data)}>
              {t.setCallback}
            </Button>
          </Space>
        )}
      </div>
      {error && <Alert type="error" title={error} />}
      <Spin spinning={loading}>
        {data?.CallbackURL ? (
          <Descriptions
            column={1}
            items={[
              { label: t.callbackUrl, children: data.CallbackURL },
              { label: t.signingKey, children: data.AuthKey ? t.configured : t.notSet },
              {
                label: t.events,
                children: data.EventTypes?.length
                  ? new Intl.ListFormat(locale).format(data.EventTypes.map(label))
                  : t.allEvents,
              },
            ]}
          />
        ) : (
          <Empty description={t.noCallbacks} />
        )}
      </Spin>
      <p className="vod-note">{t.callbackHelp}</p>
    </section>
  )
}

export function VodPage({ page, title }: { page: string; title: string }) {
  const { t } = useLocale()
  const { writable, open } = useConsole()
  const tabs = pages[page] || []
  const [tab, select] = useState(tabs[0]?.[0] || page)
  const [upload, setUpload] = useState<{ kind: UploadKind; videoId?: string }>()
  const resume = (id: string) => setUpload({ kind: 'video', videoId: id })
  const videos = ['overview', 'videos'].includes(page)
  const kind = tab === 'images' ? 'image' : tab === 'files' ? 'attached' : 'video'
  const create = resources[tab]?.create
  return (
    <>
      <div className="title">
        <h1>{page === 'overview' ? t.vodOverview : title}</h1>
        {writable && (
          <Space wrap>
            {(videos || tab === 'pull') && (
              <Button icon={<LinkOutlined />} onClick={() => open('UploadMediaByURL', t.importUrl)}>
                {t.urlImport}
              </Button>
            )}
            {(videos || page === 'assets') && (
              <Button type="primary" icon={<CloudUploadOutlined />} onClick={() => setUpload({ kind })}>
                {t.upload[kind]}
              </Button>
            )}
            {tab === 'domains' && (
              <Button onClick={() => open('SetVodPlayerAccessKey', t.rotateKey)}>{t.rotateKey}</Button>
            )}
            {create && (
              <Button type="primary" icon={<PlusOutlined />} onClick={() => open(create[0], t[create[1]])}>
                {t[create[1]]}
              </Button>
            )}
          </Space>
        )}
      </div>
      {page === 'overview' ? (
        <Overview resume={resume} />
      ) : page === 'videos' ? (
        <VideoLibrary resume={resume} />
      ) : page === 'callbacks' ? (
        <>
          <Callbacks />
          <section className="panel" style={{ marginTop: 18 }}>
            <ResourceTable tab="deliveries" />
          </section>
        </>
      ) : (
        <section className="panel">
          {!!tabs.length && (
            <Tabs
              activeKey={tab}
              onChange={select}
              items={tabs.map(([key, label]) => ({ key, label: t[label] }))}
            />
          )}
          <ResourceTable key={tab} tab={tab} />
        </section>
      )}
      {upload && <VodUpload {...upload} close={() => setUpload(undefined)} />}
    </>
  )
}
