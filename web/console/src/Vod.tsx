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
import { date, labels, useConsole, useQuery, type Action, type Row } from './api'
import { VodUpload, type UploadKind } from './VodUpload'
import { duration, size, State, useAutoRefresh, VideoLibrary } from './VodMedia'
import './vod.css'

export const vodNav = [
  { title: '平台管理', items: [['users', '用户管理', TeamOutlined]] },
  {
    title: '视频点播',
    items: [
      ['overview', '概览', DashboardOutlined],
      ['videos', '视频管理', PlaySquareOutlined],
      ['assets', '图片与辅助文件', FileImageOutlined],
      ['categories', '分类管理', FolderOpenOutlined],
    ],
  },
  {
    title: '处理与分发',
    items: [
      ['tasks', '处理任务', ProfileOutlined],
      ['groups', '模板与水印', AppstoreOutlined],
      ['domains', '播放域名', GlobalOutlined],
      ['cache', '刷新与预热', CloudOutlined],
      ['usage', '用量统计', BarChartOutlined],
    ],
  },
  {
    title: '开发与运维',
    items: [
      ['callbacks', '事件回调', NotificationOutlined],
      ['keys', '访问密钥', KeyOutlined],
      ['audit', '操作审计', AuditOutlined],
      ['explorer', '接口调试台', ApiOutlined],
    ],
  },
] as const

const pages: Record<string, string[][]> = {
  assets: [
    ['images', '图片'],
    ['files', '辅助文件'],
  ],
  tasks: [
    ['transcodes', '转码任务'],
    ['snapshots', '截图任务'],
    ['pull', 'URL 拉取查询'],
  ],
  groups: [
    ['templates', '转码模板组'],
    ['watermarks', '水印模板'],
  ],
  cache: [
    ['refresh', '刷新任务'],
    ['preload', '预热任务'],
  ],
}
type ResourceInfo = {
  action: Action
  list: string
  id: string
  fields: string[]
  create?: [Action, string]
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
    create: ['AddCategory', '新建分类'],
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
    create: ['CreateTranscodeTemplateGroup', '新建模板组'],
    edit: 'UpdateTranscodeTemplateGroup',
    remove: 'DeleteTranscodeTemplateGroup',
  },
  watermarks: {
    action: 'ListWatermark',
    list: 'WatermarkList',
    id: 'WatermarkId',
    fields: ['Name', 'WatermarkId', 'WatermarkConfig', 'CreationTime'],
    create: ['AddWatermark', '新增水印'],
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
    create: ['AddVodDomain', '添加域名'],
    edit: 'UpdateVodDomain',
    remove: 'DeleteVodDomain',
  },
  refresh: {
    action: 'DescribeVodRefreshTasks',
    list: 'RefreshTaskList',
    id: 'TaskId',
    fields: ['ObjectPath', 'DomainName', 'ObjectType', 'Status', 'CreationTime'],
    create: ['RefreshVodObjectCaches', '刷新缓存'],
  },
  preload: {
    action: 'DescribeVodPreloadTasks',
    list: 'PreloadTaskList',
    id: 'TaskId',
    fields: ['ObjectPath', 'DomainName', 'Status', 'CreationTime'],
    create: ['PreloadVodObjectCaches', '预热缓存'],
  },
  usage: {
    action: 'DescribeVodUsageData',
    list: 'UsageDataList',
    id: 'Date',
    fields: ['Date', 'StorageBytes', 'TranscodeSeconds', 'CDNTrafficBytes', 'CDNRequests'],
    local: true,
  },
}
const fieldNames: Record<string, string> = {
  UploadJobId: '拉取任务 ID',
  EventType: '订阅事件',
  EventId: '事件 ID',
  Attempts: '投递次数',
  ModificationTime: '更新时间',
  CategoryName: '分类名称',
  CategoryId: '分类 ID',
  Level: '层级',
  SortValue: '排序值',
  CreationTime: '创建时间',
  Title: '标题',
  URL: '预览',
  Format: '格式',
  Size: '文件大小',
  FileName: '文件名',
  VideoId: '视频 ID',
  Status: '状态',
  Name: '名称',
  TranscodeTemplateGroupId: '模板组 ID',
  TranscodeTemplateList: '输出规格',
  IsDefault: '默认',
  WatermarkId: '水印 ID',
  WatermarkConfig: '类型',
  TaskId: '任务 ID',
  JobId: '作业 ID',
  SnapshotType: '截图类型',
  TemplateGroupId: '模板组 ID',
  ErrorMessage: '错误信息',
  DomainName: '域名',
  DomainStatus: '状态',
  SourceType: '回源方式',
  Cname: 'CNAME',
  GmtCreated: '创建时间',
  ObjectPath: '对象路径',
  ObjectType: '刷新类型',
  Date: '日期（UTC）',
  StorageBytes: '存储空间',
  TranscodeSeconds: '转码时长（秒）',
  CDNTrafficBytes: 'CDN 流量',
  CDNRequests: 'CDN 请求数',
}
function renderField(key: string, v: any) {
  if (v == null || v === '') return '—'
  if (['Status', 'DomainStatus'].includes(key)) return <State value={v} />
  if (['CreationTime', 'GmtCreated', 'ModificationTime'].includes(key)) return date(v)
  if (['Size', 'StorageBytes', 'CDNTrafficBytes'].includes(key)) return size(v)
  if (key === 'TranscodeSeconds') return Number(v).toFixed(1)
  if (key === 'IsDefault') return v ? <Tag color="blue">默认</Tag> : '—'
  if (key === 'TranscodeTemplateList')
    return v.map((t: Row) => (
      <Tag key={t.Definition}>
        {t.Definition} · {t.Container.toUpperCase()}
      </Tag>
    ))
  if (key === 'WatermarkConfig') return labels[v.Type] || v.Type
  if (key === 'URL')
    return (
      <a href={v} target="_blank" rel="noreferrer">
        <img alt="图片预览" className="vod-image" src={v} />
      </a>
    )
  if (key.endsWith('Id') && typeof v === 'string' && v.length > 15)
    return (
      <Typography.Text ellipsis copyable>
        {v}
      </Typography.Text>
    )
  return ['SourceType', 'SnapshotType', 'EventType', 'ObjectType'].includes(key) ? labels[v] || v : v
}
function ResourceTable({ tab, compact = false }: { tab: string; compact?: boolean }) {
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
      title: '确认删除？',
      content: row.Name || row.CategoryName || row.Title || row[def.id],
      okButtonProps: { danger: true },
      onOk: async () => {
        try {
          await call(def.remove!, tab === 'files' ? { FileIds: [row.FileId] } : { [def.id]: row[def.id] })
          if (rows.length === 1 && page > 1) setPage(page - 1)
          refresh()
          message.success('已删除')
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
        inspect('域名配置与近 24 小时用量', { ...row, ...cfg, ...usage })
      } else inspect('详细信息', row)
    } catch (e) {
      message.error((e as Error).message)
    }
  }
  const retry = (row: Row) =>
    modal.confirm({
      title: '重新投递失败事件？',
      content: '将向当前回调地址发送原始事件，接收端可按事件 ID 去重。',
      okText: '重新投递',
      onOk: async () => {
        try {
          await call('RetryVodCallback', { CallbackId: row.CallbackId })
          if (rows.length === 1 && search && page > 1) setPage(page - 1)
          refresh()
          message.success('已重新加入投递队列')
        } catch (e) {
          message.error((e as Error).message)
          throw e
        }
      },
    })
  const ops = (row: Row) => (
    <Space size={0}>
      <Button type="link" onClick={() => details(row)}>
        详情
      </Button>
      {writable && !compact && (
        <>
          {tab === 'deliveries' && row.Status === 'Failed' && (
            <Button type="link" onClick={() => retry(row)}>
              重试
            </Button>
          )}
          {def.edit && (
            <Button type="link" onClick={() => open(def.edit!, '编辑', row)}>
              编辑
            </Button>
          )}
          {tab === 'domains' && (
            <Button
              type="link"
              onClick={() => open('BatchSetVodDomainConfigs', '域名配置', { DomainNames: [row.DomainName] })}
            >
              配置
            </Button>
          )}
          {def.remove && (
            <Button type="link" danger onClick={() => remove(row)}>
              删除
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
              key === 'DomainName'
                ? '按域名搜索'
                : key === 'UploadJobId'
                  ? '按完整拉取任务 ID 筛选'
                  : '按完整视频 ID 筛选'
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
          <h2>事件投递记录</h2>
          <Button
            type="link"
            onClick={() => {
              filter(search ? '' : 'Failed')
              setPage(1)
            }}
          >
            {search ? '全部记录' : '仅看失败'}
          </Button>
        </div>
      )}
      {tab === 'usage' && <p className="vod-note">近 30 天按 UTC 汇总，存储和流量由后台定期更新。</p>}
      <Table<Row>
        size={compact ? 'small' : 'middle'}
        rowKey={def.id}
        dataSource={rows}
        loading={loading && !data}
        scroll={{ x: compact ? 610 : Math.max(780, fields.length * 155) }}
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
            title: fieldNames[f],
            dataIndex: f,
            ellipsis: true,
            width: ['CreationTime', 'GmtCreated', 'ModificationTime'].includes(f)
              ? 184
              : ['VideoId', 'TaskId', 'JobId'].includes(f)
                ? 170
                : undefined,
            render: (v: any) => renderField(f, v),
          })),
          ...(tab === 'usage'
            ? []
            : [
                {
                  title: '操作',
                  width:
                    writable && (def.edit || tab === 'deliveries')
                      ? tab === 'domains'
                        ? 200
                        : 152
                      : writable && def.remove && !compact
                        ? 112
                        : 74,
                  render: (_: unknown, r: Row) => ops(r),
                },
              ]),
        ]}
      />
    </>
  )
}

function Overview({ resume }: { resume: (id: string) => void }) {
  const { call } = useConsole()
  const { data, error, loading } = useQuery(() => call('GetVodOverview'))
  const metrics = [
    [PlaySquareOutlined, '视频总数', data?.VideoCount, 'videos'],
    [DatabaseOutlined, '存储用量', size(data?.StorageBytes), 'usage'],
    [SyncOutlined, '处理中任务', data?.ActiveJobs, 'tasks'],
    [GlobalOutlined, '可用播放域名', data?.EnabledDomains, 'domains'],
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
            <h2>最近转码任务</h2>
            <Button type="link" href="#tasks">
              全部任务 →
            </Button>
          </div>
          <ResourceTable tab="transcodes" compact />
        </section>
        <section className="panel">
          <div className="panel-head">
            <h2>资源与配额</h2>
            <Button type="link" href="#usage">
              用量明细 →
            </Button>
          </div>
          {data && (
            <>
              {[
                [data.StorageBytes, data.StorageQuotaBytes, '存储空间'],
                [data.TranscodeSeconds, data.TranscodeQuotaSeconds, '本月转码'],
              ].map(([used, quota, label], i) => {
                const unit = i === 0 ? size : (v: number) => (v ? duration(v) : '00:00')
                return (
                  <div key={label} className="vod-quota">
                    <div>
                      {label}
                      <strong>
                        {unit(+used)} / {quota ? unit(+quota) : '不限'}
                      </strong>
                    </div>
                    {!!quota && <Progress percent={Math.min(100, (+used / +quota) * 100)} showInfo={false} />}
                  </div>
                )
              })}
              <div className="vod-quota">
                <div>
                  待上传视频<a href="#videos">{data.PendingUploads}</a>
                </div>
              </div>
              <div className="vod-quota">
                <div>
                  投递失败事件<a href="#callbacks">{data.FailedCallbacks}</a>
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
  const { call, writable, open, refresh } = useConsole()
  const { modal, message } = App.useApp()
  const { data, error, loading } = useQuery(async () => (await call('GetMessageCallback')).MessageCallback)
  const disable = () =>
    modal.confirm({
      title: '停止发送事件回调？',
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
        <h2>Webhook 通知</h2>
        {writable && (
          <Space>
            {data?.CallbackURL && (
              <Button danger onClick={disable}>
                关闭回调
              </Button>
            )}
            <Button type="primary" onClick={() => open('SetMessageCallback', '设置回调', data)}>
              设置回调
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
              { label: '回调地址', children: data.CallbackURL },
              { label: '签名密钥', children: data.AuthKey ? '已配置' : '未设置' },
              {
                label: '订阅事件',
                children: data.EventTypes?.length ? data.EventTypes.join('、') : '全部事件',
              },
            ]}
          />
        ) : (
          <Empty description="尚未配置事件回调" />
        )}
      </Spin>
      <p className="vod-note">
        订阅上传、转码和截图完成事件。接收端请使用原始请求体验证签名，按 RequestId 去重并返回 2xx。
      </p>
    </section>
  )
}

export function VodPage({ page, title }: { page: string; title: string }) {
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
        <h1>{page === 'overview' ? '视频点播概览' : title}</h1>
        {writable && (
          <Space wrap>
            {(videos || tab === 'pull') && (
              <Button icon={<LinkOutlined />} onClick={() => open('UploadMediaByURL', '从 URL 拉取')}>
                URL 拉取
              </Button>
            )}
            {(videos || page === 'assets') && (
              <Button type="primary" icon={<CloudUploadOutlined />} onClick={() => setUpload({ kind })}>
                上传{kind === 'video' ? '视频' : kind === 'image' ? '图片' : '辅助文件'}
              </Button>
            )}
            {tab === 'domains' && (
              <Button onClick={() => open('SetVodPlayerAccessKey', '轮换播放密钥')}>轮换播放密钥</Button>
            )}
            {create && (
              <Button type="primary" icon={<PlusOutlined />} onClick={() => open(...create)}>
                {create[1]}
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
            <Tabs activeKey={tab} onChange={select} items={tabs.map(([key, label]) => ({ key, label }))} />
          )}
          <ResourceTable key={tab} tab={tab} />
        </section>
      )}
      {upload && <VodUpload {...upload} close={() => setUpload(undefined)} />}
    </>
  )
}
